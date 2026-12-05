package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

func (s *Store) loadTrackedGroupMembersSet(ctx context.Context, chatID int64, gen uint64) (map[int64]struct{}, error) {
	rawIDs, err := s.rdb.SMembers(ctx, keyTrackedGroupMembers(chatID)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis smembers tracked group members: %w", err)
	}
	set := make(map[int64]struct{}, len(rawIDs))
	for _, raw := range rawIDs {
		telegramUserID, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil {
			s.log().Warn("loadTrackedGroupMembersSet invalid telegram user id, skipping", "chat_id", chatID, "telegram_user_id_raw", raw, "error", parseErr)
			continue
		}
		set[telegramUserID] = struct{}{}
	}
	s.reads.trackedMembers.store(chatID, gen, set, s.reads.clock())
	return set, nil
}

// AddTrackedGroupMember records telegramUserID as a tracked member of chatID,
// clearing any untracked membership and untracked metadata hash in the same
// pipeline.
func (s *Store) AddTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64, _ string, _ time.Time) error {
	now := s.reads.clock()
	trackedPresent, _, trackedCached, _ := s.reads.trackedMembers.contains(chatID, telegramUserID, now)
	untrackedPresent, _, untrackedCached, _ := s.reads.untrackedMembers.contains(chatID, telegramUserID, now)
	if trackedCached && trackedPresent && untrackedCached && !untrackedPresent {
		return nil
	}

	tgStr := strconv.FormatInt(telegramUserID, 10)
	chatStr := strconv.FormatInt(chatID, 10)
	writeCtx := skipReadCacheInvalidation(ctx)

	pipe := s.rdb.Pipeline()
	pipe.SAdd(writeCtx, keyTrackedGroupMembers(chatID), tgStr)
	if !untrackedCached || untrackedPresent {
		pipe.SRem(writeCtx, keyUntrackedGroupMembers(chatID), tgStr)
	}
	pipe.SAdd(writeCtx, keyUserTrackedGroups(telegramUserID), chatStr)
	if !untrackedCached || untrackedPresent {
		pipe.Del(writeCtx, keyTrackedGroupMemberMeta(chatID, telegramUserID))
	}
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.trackedMembers.invalidate(chatID)
		s.reads.untrackedMembers.invalidate(chatID)
		return fmt.Errorf("redis exec add tracked group member: %w", err)
	}
	after := s.reads.clock()
	s.reads.trackedMembers.add(chatID, telegramUserID, after)
	s.reads.untrackedMembers.remove(chatID, telegramUserID, after)
	return nil
}

// RemoveTrackedGroupMember removes telegramUserID from the tracked set for chatID.
func (s *Store) RemoveTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) error {
	present, gen, cached, oversized := s.reads.trackedMembers.contains(chatID, telegramUserID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "tracked_members", "hit")
		if !present {
			return nil
		}
	} else if !oversized {
		s.emitReadCache(ctx, "tracked_members", "miss")
		set, err := s.loadTrackedGroupMembersSet(ctx, chatID, gen)
		if err != nil {
			return err
		}
		if _, exists := set[telegramUserID]; !exists {
			return nil
		}
	}

	tgStr := strconv.FormatInt(telegramUserID, 10)
	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.SRem(writeCtx, keyTrackedGroupMembers(chatID), tgStr)
	pipe.SRem(writeCtx, keyUserTrackedGroups(telegramUserID), strconv.FormatInt(chatID, 10))
	pipe.Del(writeCtx, keyTrackedGroupMemberMeta(chatID, telegramUserID))
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.trackedMembers.invalidate(chatID)
		return fmt.Errorf("redis exec remove tracked group member: %w", err)
	}
	s.reads.trackedMembers.remove(chatID, telegramUserID, s.reads.clock())
	return nil
}

// IsTrackedGroupMember reports whether telegramUserID is tracked in chatID.
func (s *Store) IsTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) (bool, error) {
	present, gen, cached, oversized := s.reads.trackedMembers.contains(chatID, telegramUserID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "tracked_members", "hit")
		return present, nil
	}
	s.emitReadCache(ctx, "tracked_members", "miss")
	if oversized {
		res, err := s.rdb.SIsMember(ctx, keyTrackedGroupMembers(chatID), strconv.FormatInt(telegramUserID, 10)).Result()
		if err != nil {
			return false, fmt.Errorf("redis sismember tracked group member: %w", err)
		}
		return res, nil
	}
	set, err := s.loadTrackedGroupMembersSet(ctx, chatID, gen)
	if err != nil {
		return false, err
	}
	_, ok := set[telegramUserID]
	return ok, nil
}

// AreTrackedGroupMembers reports which of telegramUserIDs are currently in the
// tracked set for chatID.
func (s *Store) AreTrackedGroupMembers(ctx context.Context, chatID int64, telegramUserIDs []int64) (map[int64]bool, error) {
	if len(telegramUserIDs) == 0 {
		return map[int64]bool{}, nil
	}
	hits, gen, cached, oversized := s.reads.trackedMembers.containsMany(chatID, telegramUserIDs, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "tracked_members", "hit")
		return hits, nil
	}
	s.emitReadCache(ctx, "tracked_members", "miss")
	if !oversized {
		set, err := s.loadTrackedGroupMembersSet(ctx, chatID, gen)
		if err != nil {
			return nil, err
		}
		tracked := make(map[int64]bool, len(telegramUserIDs))
		for _, uid := range telegramUserIDs {
			if _, ok := set[uid]; ok {
				tracked[uid] = true
			}
		}
		return tracked, nil
	}
	tracked := make(map[int64]bool, len(telegramUserIDs))
	key := keyTrackedGroupMembers(chatID)
	for start := 0; start < len(telegramUserIDs); start += blocklistBatchSize {
		end := min(start+blocklistBatchSize, len(telegramUserIDs))
		chunk := telegramUserIDs[start:end]
		members := make([]any, len(chunk))
		for i, uid := range chunk {
			members[i] = strconv.FormatInt(uid, 10)
		}
		flags, err := s.rdb.SMIsMember(ctx, key, members...).Result()
		if err != nil {
			return nil, fmt.Errorf("redis smismember tracked group members: %w", err)
		}
		for i, ok := range flags {
			if ok {
				tracked[chunk[i]] = true
			}
		}
	}
	return tracked, nil
}

// IsTrackedGroupMembers reports which of chatIDs currently have telegramUserID
// in their authoritative tracked member set.
func (s *Store) IsTrackedGroupMembers(ctx context.Context, chatIDs []int64, telegramUserID int64) (map[int64]bool, error) {
	if len(chatIDs) == 0 {
		return map[int64]bool{}, nil
	}
	tracked := make(map[int64]bool, len(chatIDs))
	var oversizedChatIDs []int64
	for _, chatID := range chatIDs {
		present, gen, cached, oversized := s.reads.trackedMembers.contains(chatID, telegramUserID, s.reads.clock())
		if cached {
			s.emitReadCache(ctx, "tracked_members", "hit")
			if present {
				tracked[chatID] = true
			}
			continue
		}
		s.emitReadCache(ctx, "tracked_members", "miss")
		if oversized {
			oversizedChatIDs = append(oversizedChatIDs, chatID)
			continue
		}
		set, err := s.loadTrackedGroupMembersSet(ctx, chatID, gen)
		if err != nil {
			return nil, err
		}
		if _, ok := set[telegramUserID]; ok {
			tracked[chatID] = true
		}
	}
	if len(oversizedChatIDs) == 0 {
		return tracked, nil
	}
	tgStr := strconv.FormatInt(telegramUserID, 10)
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.BoolCmd, len(oversizedChatIDs))
	for i, chatID := range oversizedChatIDs {
		cmds[i] = pipe.SIsMember(ctx, keyTrackedGroupMembers(chatID), tgStr)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("redis exec sismember tracked group members: %w", err)
	}
	for i, chatID := range oversizedChatIDs {
		ok, err := cmds[i].Result()
		if err != nil {
			return nil, fmt.Errorf("redis sismember tracked group %d: %w", chatID, err)
		}
		if ok {
			tracked[chatID] = true
		}
	}
	return tracked, nil
}

// CountTrackedGroupMembers returns the number of tracked members in chatID.
func (s *Store) CountTrackedGroupMembers(ctx context.Context, chatID int64) (int, error) {
	n, gen, cached, oversized := s.reads.trackedMembers.count(chatID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "tracked_members", "hit")
		return n, nil
	}
	s.emitReadCache(ctx, "tracked_members", "miss")
	if oversized {
		count, err := s.rdb.SCard(ctx, keyTrackedGroupMembers(chatID)).Result()
		if err != nil {
			return 0, fmt.Errorf("redis scard tracked group members: %w", err)
		}
		return int(count), nil
	}
	set, err := s.loadTrackedGroupMembersSet(ctx, chatID, gen)
	if err != nil {
		return 0, err
	}
	return len(set), nil
}
