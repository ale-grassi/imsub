package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// AddTrackedGroupMember records telegramUserID as a tracked member of chatID,
// clearing any untracked membership and untracked metadata hash in the same
// pipeline.
func (s *Store) AddTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64, _ string, _ time.Time) error {
	tgStr := strconv.FormatInt(telegramUserID, 10)
	chatStr := strconv.FormatInt(chatID, 10)

	pipe := s.rdb.Pipeline()
	pipe.SAdd(ctx, keyTrackedGroupMembers(chatID), tgStr)
	pipe.SRem(ctx, keyUntrackedGroupMembers(chatID), tgStr)
	pipe.SAdd(ctx, keyUserTrackedGroups(telegramUserID), chatStr)
	pipe.Del(ctx, keyTrackedGroupMemberMeta(chatID, telegramUserID))
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis exec add tracked group member: %w", err)
	}
	return nil
}

// RemoveTrackedGroupMember removes telegramUserID from the tracked set for chatID.
func (s *Store) RemoveTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) error {
	tgStr := strconv.FormatInt(telegramUserID, 10)
	pipe := s.rdb.Pipeline()
	pipe.SRem(ctx, keyTrackedGroupMembers(chatID), tgStr)
	pipe.SRem(ctx, keyUserTrackedGroups(telegramUserID), strconv.FormatInt(chatID, 10))
	pipe.Del(ctx, keyTrackedGroupMemberMeta(chatID, telegramUserID))
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis exec remove tracked group member: %w", err)
	}
	return nil
}

// IsTrackedGroupMember reports whether telegramUserID is tracked in chatID.
func (s *Store) IsTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) (bool, error) {
	res, err := s.rdb.SIsMember(ctx, keyTrackedGroupMembers(chatID), strconv.FormatInt(telegramUserID, 10)).Result()
	if err != nil {
		return false, fmt.Errorf("redis sismember tracked group member: %w", err)
	}
	return res, nil
}

// AreTrackedGroupMembers reports which of telegramUserIDs are currently in the
// tracked set for chatID using chunked SMISMEMBER calls.
func (s *Store) AreTrackedGroupMembers(ctx context.Context, chatID int64, telegramUserIDs []int64) (map[int64]bool, error) {
	if len(telegramUserIDs) == 0 {
		return map[int64]bool{}, nil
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
// in their authoritative tracked member set, using a single pipelined batch of
// SISMEMBER checks.
func (s *Store) IsTrackedGroupMembers(ctx context.Context, chatIDs []int64, telegramUserID int64) (map[int64]bool, error) {
	if len(chatIDs) == 0 {
		return map[int64]bool{}, nil
	}
	tgStr := strconv.FormatInt(telegramUserID, 10)
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.BoolCmd, len(chatIDs))
	for i, chatID := range chatIDs {
		cmds[i] = pipe.SIsMember(ctx, keyTrackedGroupMembers(chatID), tgStr)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("redis exec sismember tracked group members: %w", err)
	}
	tracked := make(map[int64]bool, len(chatIDs))
	for i, chatID := range chatIDs {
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
	count, err := s.rdb.SCard(ctx, keyTrackedGroupMembers(chatID)).Result()
	if err != nil {
		return 0, fmt.Errorf("redis scard tracked group members: %w", err)
	}
	return int(count), nil
}
