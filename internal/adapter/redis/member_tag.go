package redis

import (
	"context"
	"fmt"
	"imsub/internal/platform/clock"
	"strconv"
	"time"

	"imsub/internal/core"

	"github.com/redis/go-redis/v9"
)

// UpsertManagedMemberTag records a Telegram member tag currently owned by ImSub.
func (s *Store) UpsertManagedMemberTag(ctx context.Context, item core.ManagedMemberTag) error {
	if item.ChatID == 0 || item.TelegramUserID == 0 {
		return nil
	}
	unlock := s.reads.writeLocks.lockInt64(writeLockMemberTags, item.ChatID)
	defer unlock()

	if item.UpdatedAt.IsZero() {
		item.UpdatedAt = clock.Now()
	}
	item.UpdatedAt = item.UpdatedAt.UTC().Truncate(time.Second)
	tgStr := strconv.FormatInt(item.TelegramUserID, 10)
	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.SAdd(writeCtx, keyManagedMemberTags(item.ChatID), tgStr)
	pipe.HSet(writeCtx, keyManagedMemberTag(item.ChatID, item.TelegramUserID), map[string]string{
		"chat_id":          strconv.FormatInt(item.ChatID, 10),
		"telegram_user_id": tgStr,
		"tag":              item.Tag,
		"updated_at":       item.UpdatedAt.Format(time.RFC3339),
	})
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.invalidateMemberTags(item.ChatID)
		return fmt.Errorf("redis exec upsert managed member tag: %w", err)
	}
	s.reads.upsertMemberTag(item)
	return nil
}

// RemoveManagedMemberTag removes ImSub ownership metadata for a member tag.
func (s *Store) RemoveManagedMemberTag(ctx context.Context, chatID, telegramUserID int64) error {
	unlock := s.reads.writeLocks.lockInt64(writeLockMemberTags, chatID)
	defer unlock()

	tags, gen, ok := s.reads.cachedMemberTags(chatID)
	if ok {
		s.emitReadCache(ctx, "member_tags", "hit")
		found := false
		for _, tag := range tags {
			if tag.TelegramUserID == telegramUserID {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	} else {
		// On a cold cache, check O(1) SCARD rather than loading every tag hash:
		// empty groups warm immediately into the 6h cache, while non-empty or
		// oversized groups issue the O(1) SREM+DEL directly.
		card, err := s.rdb.SCard(ctx, keyManagedMemberTags(chatID)).Result()
		if err != nil {
			return fmt.Errorf("redis scard managed member tags: %w", err)
		}
		if card == 0 {
			s.reads.storeMemberTags(gen, chatID, nil)
			return nil
		}
	}
	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.SRem(writeCtx, keyManagedMemberTags(chatID), strconv.FormatInt(telegramUserID, 10))
	pipe.Del(writeCtx, keyManagedMemberTag(chatID, telegramUserID))
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.invalidateMemberTags(chatID)
		return fmt.Errorf("redis exec remove managed member tag: %w", err)
	}
	s.reads.removeMemberTag(chatID, telegramUserID)
	return nil
}

// RemoveManagedMemberTagsForGroup removes all ImSub ownership metadata for member tags in a group.
func (s *Store) RemoveManagedMemberTagsForGroup(ctx context.Context, chatID int64) error {
	rawIDs, err := s.rdb.SMembers(ctx, keyManagedMemberTags(chatID)).Result()
	if err != nil {
		return fmt.Errorf("redis smembers managed member tags: %w", err)
	}
	pipe := s.rdb.Pipeline()
	for _, rawID := range rawIDs {
		telegramUserID, parseErr := strconv.ParseInt(rawID, 10, 64)
		if parseErr != nil {
			s.log().Warn("RemoveManagedMemberTagsForGroup invalid telegram user id, skipping", "chat_id", chatID, "telegram_user_id_raw", rawID, "error", parseErr)
			continue
		}
		pipe.Del(ctx, keyManagedMemberTag(chatID, telegramUserID))
	}
	pipe.Del(ctx, keyManagedMemberTags(chatID))
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis exec remove managed member tags for group: %w", err)
	}
	return nil
}

// ListManagedMemberTags returns all member tags currently managed by ImSub for a group.
func (s *Store) ListManagedMemberTags(ctx context.Context, chatID int64) ([]core.ManagedMemberTag, error) {
	cached, gen, ok := s.reads.cachedMemberTags(chatID)
	if ok {
		s.emitReadCache(ctx, "member_tags", "hit")
		return cached, nil
	}
	s.emitReadCache(ctx, "member_tags", "miss")

	rawIDs, err := s.rdb.SMembers(ctx, keyManagedMemberTags(chatID)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis smembers managed member tags: %w", err)
	}
	if len(rawIDs) == 0 {
		s.reads.storeMemberTags(gen, chatID, nil)
		return nil, nil
	}

	telegramUserIDs := make([]int64, 0, len(rawIDs))
	for _, rawID := range rawIDs {
		telegramUserID, parseErr := strconv.ParseInt(rawID, 10, 64)
		if parseErr != nil {
			s.log().Warn("ListManagedMemberTags invalid telegram user id, skipping", "chat_id", chatID, "telegram_user_id_raw", rawID, "error", parseErr)
			continue
		}
		telegramUserIDs = append(telegramUserIDs, telegramUserID)
	}
	if len(telegramUserIDs) == 0 {
		s.reads.storeMemberTags(gen, chatID, nil)
		return nil, nil
	}

	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.MapStringStringCmd, len(telegramUserIDs))
	for i, telegramUserID := range telegramUserIDs {
		cmds[i] = pipe.HGetAll(ctx, keyManagedMemberTag(chatID, telegramUserID))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("redis exec managed member tags: %w", err)
	}

	out := make([]core.ManagedMemberTag, 0, len(telegramUserIDs))
	for i, telegramUserID := range telegramUserIDs {
		vals, getErr := cmds[i].Result()
		if getErr != nil {
			return nil, fmt.Errorf("redis hgetall managed member tag: %w", getErr)
		}
		if len(vals) == 0 {
			continue
		}
		out = append(out, core.ManagedMemberTag{
			ChatID:         chatID,
			TelegramUserID: telegramUserID,
			Tag:            vals["tag"],
			UpdatedAt:      parseGroupTime(vals["updated_at"]),
		})
	}
	s.reads.storeMemberTags(gen, chatID, out)
	return out, nil
}
