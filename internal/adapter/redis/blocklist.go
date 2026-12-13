package redis

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

func (s *Store) loadCreatorBlockedSet(ctx context.Context, creatorID string, gen uint64) (map[string]struct{}, error) {
	flightKey := "creator_blocked:" + creatorID + ":" + strconv.FormatUint(gen, 10)
	return singleflightLoad(ctx, &s.reads.loadFlight, flightKey, func(loadCtx context.Context) (map[string]struct{}, error) {
		loadGen := s.reads.creatorBlocked.loadGen(creatorID)
		rawIDs, err := s.rdb.SMembers(loadCtx, keyCreatorBlockedUsers(creatorID)).Result()
		if err != nil {
			return nil, fmt.Errorf("redis smembers creator blocked users: %w", err)
		}
		set := make(map[string]struct{}, len(rawIDs))
		for _, id := range rawIDs {
			set[id] = struct{}{}
		}
		s.reads.creatorBlocked.store(creatorID, loadGen, set, s.reads.clock())
		return set, nil
	})
}

// IsCreatorBlocked reports whether a Twitch user is in the creator's synced blocklist.
func (s *Store) IsCreatorBlocked(ctx context.Context, creatorID, twitchUserID string) (bool, error) {
	present, gen, cached, oversized := s.reads.creatorBlocked.contains(creatorID, twitchUserID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "creator_blocked", "hit")
		return present, nil
	}
	s.emitReadCache(ctx, "creator_blocked", "miss")
	if oversized {
		res, err := s.rdb.SIsMember(ctx, keyCreatorBlockedUsers(creatorID), twitchUserID).Result()
		if err != nil {
			return false, fmt.Errorf("redis sismember creator blocked user: %w", err)
		}
		return res, nil
	}
	set, err := s.loadCreatorBlockedSet(ctx, creatorID, gen)
	if err != nil {
		return false, err
	}
	_, ok := set[twitchUserID]
	return ok, nil
}

// AddCreatorBlockedUser adds a Twitch user to the creator's synced blocklist cache.
func (s *Store) AddCreatorBlockedUser(ctx context.Context, creatorID, twitchUserID string) error {
	unlock := s.reads.writeLocks.lockString(writeLockCreatorBlocked, creatorID)
	defer unlock()

	destKey := keyCreatorBlockedUsers(creatorID)
	if !s.dumps.hasActive(destKey) {
		if present, _, cached, oversized := s.reads.creatorBlocked.contains(creatorID, twitchUserID, s.reads.clock()); cached && !oversized && present {
			return nil
		}
	}
	if err := s.rdb.SAdd(skipReadCacheInvalidation(ctx), destKey, twitchUserID).Err(); err != nil {
		s.reads.creatorBlocked.invalidate(creatorID)
		return fmt.Errorf("redis sadd creator blocked user: %w", err)
	}
	s.reads.creatorBlocked.add(creatorID, twitchUserID, s.reads.clock())
	s.dumps.record(destKey, twitchUserID, true)
	return nil
}

// RemoveCreatorBlockedUser removes a Twitch user from the creator's synced blocklist cache.
func (s *Store) RemoveCreatorBlockedUser(ctx context.Context, creatorID, twitchUserID string) error {
	unlock := s.reads.writeLocks.lockString(writeLockCreatorBlocked, creatorID)
	defer unlock()

	destKey := keyCreatorBlockedUsers(creatorID)
	if !s.dumps.hasActive(destKey) {
		if present, _, cached, oversized := s.reads.creatorBlocked.contains(creatorID, twitchUserID, s.reads.clock()); cached && !oversized && !present {
			return nil
		}
	}
	if err := s.rdb.SRem(skipReadCacheInvalidation(ctx), destKey, twitchUserID).Err(); err != nil {
		s.reads.creatorBlocked.invalidate(creatorID)
		return fmt.Errorf("redis srem creator blocked user: %w", err)
	}
	s.reads.creatorBlocked.remove(creatorID, twitchUserID, s.reads.clock())
	s.dumps.record(destKey, twitchUserID, false)
	return nil
}

// CreatorBlockedUserCount returns the number of cached blocked Twitch users for a creator.
func (s *Store) CreatorBlockedUserCount(ctx context.Context, creatorID string) (int64, error) {
	n, gen, cached, oversized := s.reads.creatorBlocked.count(creatorID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "creator_blocked", "hit")
		return int64(n), nil
	}
	s.emitReadCache(ctx, "creator_blocked", "miss")
	if oversized {
		count, err := s.rdb.SCard(ctx, keyCreatorBlockedUsers(creatorID)).Result()
		if err != nil {
			return 0, fmt.Errorf("redis scard creator blocked user cache: %w", err)
		}
		return count, nil
	}
	set, err := s.loadCreatorBlockedSet(ctx, creatorID, gen)
	if err != nil {
		return 0, err
	}
	return int64(len(set)), nil
}

// NewCreatorBlocklistDumpKey returns a unique temporary Redis key for a
// blocklist dump and starts journaling live ban events so ones racing the
// dump survive the finalize RENAME.
func (s *Store) NewCreatorBlocklistDumpKey(creatorID string) string {
	tmpKey := fmt.Sprintf("%s:tmp:%d", keyCreatorBlockedUsers(creatorID), time.Now().UnixNano()) //nolint:forbidigo // Unique temporary key nonce.
	s.dumps.begin(keyCreatorBlockedUsers(creatorID), tmpKey)
	return tmpKey
}

// AddToCreatorBlocklistDump appends Twitch user IDs to a temporary blocklist dump set.
func (s *Store) AddToCreatorBlocklistDump(ctx context.Context, tmpKey string, userIDs []string) error {
	args := make([]any, 0, len(userIDs))
	for _, id := range userIDs {
		args = append(args, id)
	}
	if err := s.rdb.SAdd(skipBackupTracking(ctx), tmpKey, args...).Err(); err != nil {
		return fmt.Errorf("redis sadd creator blocklist dump: %w", err)
	}
	return nil
}

// FinalizeCreatorBlocklistDump atomically replaces the creator's blocklist
// cache with the dump, then replays ban events that arrived while it was built.
func (s *Store) FinalizeCreatorBlocklistDump(ctx context.Context, creatorID, tmpKey string, hasData bool) error {
	unlock := s.reads.writeLocks.lockString(writeLockCreatorBlocked, creatorID)
	defer unlock()

	destKey := keyCreatorBlockedUsers(creatorID)
	if !hasData {
		if err := s.rdb.Del(ctx, destKey).Err(); err != nil {
			return fmt.Errorf("redis del creator blocklist dest: %w", err)
		}
		s.replayDumpJournal(ctx, tmpKey)
		return nil
	}
	if err := s.rdb.Rename(ctx, tmpKey, destKey).Err(); err != nil {
		return fmt.Errorf("redis rename creator blocklist tmp to dest: %w", err)
	}
	s.replayDumpJournal(ctx, tmpKey)
	return nil
}

// CleanupCreatorBlocklistDump removes a temporary creator blocklist dump key.
func (s *Store) CleanupCreatorBlocklistDump(ctx context.Context, tmpKey string) {
	s.dumps.discard(tmpKey)
	if err := s.rdb.Del(skipBackupTracking(ctx), tmpKey).Err(); err != nil {
		s.log().Warn("cleanup creator blocklist dump failed", "tmp_key", tmpKey, "error", err)
	}
}

const blocklistBatchSize = 500

// ForEachCreatorBlockedUser scans the creator's synced blocklist without loading
// the complete set into memory.
func (s *Store) ForEachCreatorBlockedUser(ctx context.Context, creatorID string, fn func(twitchUserID string) error) error {
	return s.ForEachCreatorBlockedUserBatch(ctx, creatorID, func(userIDs []string) error {
		for _, userID := range userIDs {
			if err := fn(userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// ForEachCreatorBlockedUserBatch scans the creator's synced blocklist in pages
// so callers can batch downstream lookups per page. Warm sets are served from
// the in-process read cache; cold scans stream via SSCAN and populate the cache
// if bounded.
func (s *Store) ForEachCreatorBlockedUserBatch(ctx context.Context, creatorID string, fn func(twitchUserIDs []string) error) error {
	items, gen, cached, oversized := s.reads.creatorBlocked.list(creatorID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "creator_blocked", "hit")
		for start := 0; start < len(items); start += blocklistBatchSize {
			end := min(start+blocklistBatchSize, len(items))
			if err := fn(items[start:end]); err != nil {
				return err
			}
		}
		return nil
	}
	s.emitReadCache(ctx, "creator_blocked", "miss")

	key := keyCreatorBlockedUsers(creatorID)
	var cursor uint64
	maxKeyEntries := s.reads.creatorBlocked.effectiveMaxKey()
	collect := !oversized
	var collected map[string]struct{}
	if collect {
		collected = make(map[string]struct{})
	}
	for {
		userIDs, nextCursor, err := s.rdb.SScan(ctx, key, cursor, "*", blocklistBatchSize).Result()
		if err != nil {
			return fmt.Errorf("redis sscan creator blocked users: %w", err)
		}
		if collect {
			for _, id := range userIDs {
				collected[id] = struct{}{}
			}
			if len(collected) > maxKeyEntries {
				collect = false
				collected = nil
				s.reads.creatorBlocked.markOversized(creatorID, gen, s.reads.clock())
			}
		}
		if len(userIDs) > 0 {
			if err := fn(userIDs); err != nil {
				return err
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			if collect {
				s.reads.creatorBlocked.store(creatorID, gen, collected, s.reads.clock())
			}
			return nil
		}
	}
}

// ResolveTelegramUserIDByTwitch maps a Twitch user ID to a Telegram user ID if linked.
func (s *Store) ResolveTelegramUserIDByTwitch(ctx context.Context, twitchUserID string) (int64, bool, error) {
	cachedID, found, gen, cached := s.reads.cachedTwitchToTg(twitchUserID)
	if cached {
		if found {
			s.emitReadCache(ctx, "twitch_to_tg", "hit")
		} else {
			s.emitReadCache(ctx, "twitch_to_tg", "hit_negative")
		}
		return cachedID, found, nil
	}
	s.emitReadCache(ctx, "twitch_to_tg", "miss")
	raw, err := s.rdb.Get(ctx, keyTwitchToTelegram(twitchUserID)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			s.reads.storeTwitchToTgNegative(gen, twitchUserID)
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("redis get twitch mapping: %w", err)
	}
	id, parseErr := strconv.ParseInt(raw, 10, 64)
	if parseErr != nil {
		return 0, false, fmt.Errorf("parse telegram user id %q: %w", raw, parseErr)
	}
	s.reads.storeTwitchToTgPositive(gen, twitchUserID, id)
	return id, true, nil
}

// ResolveTelegramUserIDsByTwitch resolves a batch of Twitch user IDs to linked
// Telegram user IDs, serving cached positive and short-TTL negative entries from
// memory and using chunked MGET calls only for misses. Misses on the batch path
// do not populate the negative cache so large hourly blocklist sweeps cannot
// thrash short-lived negative entries or evict cached positives.
func (s *Store) ResolveTelegramUserIDsByTwitch(ctx context.Context, twitchUserIDs []string) (map[string]int64, error) {
	if len(twitchUserIDs) == 0 {
		return map[string]int64{}, nil
	}
	resolved := make(map[string]int64, len(twitchUserIDs))
	missed := make([]string, 0, len(twitchUserIDs))
	hits := 0
	negHits := 0
	for _, twitchUserID := range twitchUserIDs {
		cachedID, found, _, cached := s.reads.cachedTwitchToTg(twitchUserID)
		if cached {
			if found {
				hits++
				resolved[twitchUserID] = cachedID
			} else {
				negHits++
			}
			continue
		}
		missed = append(missed, twitchUserID)
	}
	s.emitReadCacheCount(ctx, "twitch_to_tg", "hit", hits)
	s.emitReadCacheCount(ctx, "twitch_to_tg", "hit_negative", negHits)
	s.emitReadCacheCount(ctx, "twitch_to_tg", "miss", len(missed))
	if len(missed) == 0 {
		return resolved, nil
	}
	loadGen := s.reads.twitchToTgLoadGen()
	for start := 0; start < len(missed); start += blocklistBatchSize {
		end := min(start+blocklistBatchSize, len(missed))
		chunk := missed[start:end]
		keys := make([]string, len(chunk))
		for i, id := range chunk {
			keys[i] = keyTwitchToTelegram(id)
		}
		vals, err := s.rdb.MGet(ctx, keys...).Result()
		if err != nil {
			return nil, fmt.Errorf("redis mget twitch mappings: %w", err)
		}
		for i, val := range vals {
			if val == nil {
				continue
			}
			raw, ok := val.(string)
			if !ok {
				raw = fmt.Sprint(val)
			}
			id, parseErr := strconv.ParseInt(raw, 10, 64)
			if parseErr != nil {
				return nil, fmt.Errorf("parse telegram user id %q: %w", raw, parseErr)
			}
			resolved[chunk[i]] = id
			s.reads.storeTwitchToTgPositive(loadGen, chunk[i], id)
		}
	}
	return resolved, nil
}
