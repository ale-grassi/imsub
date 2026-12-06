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

func (s *Store) loadUntrackedGroupMembersSet(ctx context.Context, chatID int64, gen uint64) (map[int64]struct{}, error) {
	flightKey := "untracked:" + strconv.FormatInt(chatID, 10) + ":" + strconv.FormatUint(gen, 10)
	return singleflightLoad(ctx, &s.reads.loadFlight, flightKey, func(loadCtx context.Context) (map[int64]struct{}, error) {
		loadGen := s.reads.untrackedMembers.loadGen(chatID)
		rawIDs, err := s.rdb.SMembers(loadCtx, keyUntrackedGroupMembers(chatID)).Result()
		if err != nil {
			return nil, fmt.Errorf("redis smembers untracked group members: %w", err)
		}
		set := s.parseGroupMemberIDSet("loadUntrackedGroupMembersSet", chatID, rawIDs)
		s.reads.untrackedMembers.store(chatID, loadGen, set, s.reads.clock())
		return set, nil
	})
}

// UpsertUntrackedGroupMember records telegramUserID as observed but untracked in chatID.
func (s *Store) UpsertUntrackedGroupMember(ctx context.Context, chatID, telegramUserID int64, source, status string, at time.Time) error {
	unlock := s.reads.writeLocks.lockInt64(writeLockGroupMembership, chatID)
	defer unlock()

	if at.IsZero() {
		at = clock.Now()
	}
	tgStr := strconv.FormatInt(telegramUserID, 10)
	metaKey := keyTrackedGroupMemberMeta(chatID, telegramUserID)
	writeCtx := skipReadCacheInvalidation(ctx)

	pipe := s.rdb.Pipeline()
	pipe.SAdd(writeCtx, keyUntrackedGroupMembers(chatID), tgStr)
	// HSETNX keeps the original first_seen_at without a read round trip and
	// without a read-modify-write race between concurrent upserts.
	pipe.HSetNX(writeCtx, metaKey, "first_seen_at", at.UTC().Format(time.RFC3339))
	pipe.HSet(writeCtx, metaKey, map[string]string{
		"state":         "untracked",
		"source":        source,
		"last_seen_at":  at.UTC().Format(time.RFC3339),
		"last_status":   status,
		"telegram_user": tgStr,
		"group_chat_id": strconv.FormatInt(chatID, 10),
	})
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.untrackedMembers.invalidate(chatID)
		return fmt.Errorf("redis exec upsert untracked group member: %w", err)
	}
	s.reads.untrackedMembers.add(chatID, telegramUserID, s.reads.clock())
	return nil
}

// RemoveUntrackedGroupMember removes telegramUserID from the untracked set for chatID.
func (s *Store) RemoveUntrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) error {
	unlock := s.reads.writeLocks.lockInt64(writeLockGroupMembership, chatID)
	defer unlock()

	present, gen, cached, oversized := s.reads.untrackedMembers.contains(chatID, telegramUserID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "untracked_members", "hit")
		if !present {
			return nil
		}
	} else if !oversized {
		s.emitReadCache(ctx, "untracked_members", "miss")
		set, err := s.loadUntrackedGroupMembersSet(ctx, chatID, gen)
		if err != nil {
			return err
		}
		if _, exists := set[telegramUserID]; !exists {
			return nil
		}
	}

	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.SRem(writeCtx, keyUntrackedGroupMembers(chatID), strconv.FormatInt(telegramUserID, 10))
	pipe.Del(writeCtx, keyTrackedGroupMemberMeta(chatID, telegramUserID))
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.untrackedMembers.invalidate(chatID)
		return fmt.Errorf("redis exec remove untracked group member: %w", err)
	}
	s.reads.untrackedMembers.remove(chatID, telegramUserID, s.reads.clock())
	return nil
}

// CountUntrackedGroupMembers returns the number of untracked users seen in chatID.
func (s *Store) CountUntrackedGroupMembers(ctx context.Context, chatID int64) (int, error) {
	n, gen, cached, oversized := s.reads.untrackedMembers.count(chatID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "untracked_members", "hit")
		return n, nil
	}
	s.emitReadCache(ctx, "untracked_members", "miss")
	if oversized {
		count, err := s.rdb.SCard(ctx, keyUntrackedGroupMembers(chatID)).Result()
		if err != nil {
			return 0, fmt.Errorf("redis scard untracked group members: %w", err)
		}
		return int(count), nil
	}
	set, err := s.loadUntrackedGroupMembersSet(ctx, chatID, gen)
	if err != nil {
		return 0, err
	}
	return len(set), nil
}

// ListUntrackedGroupMemberIDs returns untracked Telegram user IDs for chatID
// without fetching per-member metadata hashes.
func (s *Store) ListUntrackedGroupMemberIDs(ctx context.Context, chatID int64) ([]int64, error) {
	items, gen, cached, _ := s.reads.untrackedMembers.list(chatID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "untracked_members", "hit")
		return items, nil
	}
	s.emitReadCache(ctx, "untracked_members", "miss")
	set, err := s.loadUntrackedGroupMembersSet(ctx, chatID, gen)
	if err != nil {
		return nil, err
	}
	if len(set) == 0 {
		return nil, nil
	}
	out := make([]int64, 0, len(set))
	for telegramUserID := range set {
		out = append(out, telegramUserID)
	}
	return out, nil
}

// ListUntrackedGroupMembers returns the observed-but-untracked users for chatID.
func (s *Store) ListUntrackedGroupMembers(ctx context.Context, chatID int64) ([]core.UntrackedGroupMember, error) {
	telegramUserIDs, err := s.ListUntrackedGroupMemberIDs(ctx, chatID)
	if err != nil {
		return nil, err
	}
	if len(telegramUserIDs) == 0 {
		return nil, nil
	}

	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.MapStringStringCmd, len(telegramUserIDs))
	for i, telegramUserID := range telegramUserIDs {
		cmds[i] = pipe.HGetAll(ctx, keyTrackedGroupMemberMeta(chatID, telegramUserID))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("redis exec untracked group member meta: %w", err)
	}

	out := make([]core.UntrackedGroupMember, 0, len(telegramUserIDs))
	for i, telegramUserID := range telegramUserIDs {
		vals, getErr := cmds[i].Result()
		if getErr != nil {
			return nil, fmt.Errorf("redis hgetall untracked group member meta: %w", getErr)
		}
		if len(vals) == 0 || vals["state"] != "untracked" {
			continue
		}

		out = append(out, core.UntrackedGroupMember{
			ChatID:         chatID,
			TelegramUserID: telegramUserID,
			Source:         vals["source"],
			FirstSeenAt:    parseGroupTime(vals["first_seen_at"]),
			LastSeenAt:     parseGroupTime(vals["last_seen_at"]),
			LastStatus:     vals["last_status"],
		})
	}
	return out, nil
}
