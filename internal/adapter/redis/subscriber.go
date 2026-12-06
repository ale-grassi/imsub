package redis

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// --- Subscriber cache ---

func (s *Store) loadCreatorSubscribersSet(ctx context.Context, creatorID string, gen uint64) (map[string]struct{}, error) {
	flightKey := "creator_subs:" + creatorID + ":" + strconv.FormatUint(gen, 10)
	return singleflightLoad(ctx, &s.reads.loadFlight, flightKey, func(loadCtx context.Context) (map[string]struct{}, error) {
		loadGen := s.reads.creatorSubscribers.loadGen(creatorID)
		rawIDs, err := s.rdb.SMembers(loadCtx, keyCreatorSubscribers(creatorID)).Result()
		if err != nil {
			return nil, fmt.Errorf("redis smembers subscriber cache: %w", err)
		}
		set := make(map[string]struct{}, len(rawIDs))
		for _, id := range rawIDs {
			set[id] = struct{}{}
		}
		s.reads.creatorSubscribers.store(creatorID, loadGen, set, s.reads.clock())
		return set, nil
	})
}

// IsCreatorSubscriber reports whether a Twitch user is in the creator's subscriber set.
func (s *Store) IsCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) (bool, error) {
	present, gen, cached, oversized := s.reads.creatorSubscribers.contains(creatorID, twitchUserID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "creator_subscribers", "hit")
		return present, nil
	}
	s.emitReadCache(ctx, "creator_subscribers", "miss")
	if oversized {
		res, err := s.rdb.SIsMember(ctx, keyCreatorSubscribers(creatorID), twitchUserID).Result()
		if err != nil {
			return false, fmt.Errorf("redis sismember subscriber cache: %w", err)
		}
		return res, nil
	}
	set, err := s.loadCreatorSubscribersSet(ctx, creatorID, gen)
	if err != nil {
		return false, err
	}
	_, ok := set[twitchUserID]
	return ok, nil
}

// AddCreatorSubscriber adds a Twitch user to the creator's subscriber set.
func (s *Store) AddCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) error {
	unlock := s.reads.writeLocks.lockString(writeLockCreatorSubscribers, creatorID)
	defer unlock()

	destKey := keyCreatorSubscribers(creatorID)
	if !s.dumps.hasActive(destKey) {
		if present, _, cached, oversized := s.reads.creatorSubscribers.contains(creatorID, twitchUserID, s.reads.clock()); cached && !oversized && present {
			return nil
		}
	}
	if err := s.rdb.SAdd(skipReadCacheInvalidation(ctx), destKey, twitchUserID).Err(); err != nil {
		s.reads.invalidateSubscriberDigest(creatorID)
		s.reads.creatorSubscribers.invalidate(creatorID)
		return fmt.Errorf("redis sadd creator subscriber: %w", err)
	}
	s.reads.invalidateSubscriberDigest(creatorID)
	s.reads.creatorSubscribers.add(creatorID, twitchUserID, s.reads.clock())
	s.dumps.record(destKey, twitchUserID, true)
	return nil
}

// RemoveCreatorSubscriber removes a Twitch user from the creator's subscriber set.
func (s *Store) RemoveCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) error {
	unlock := s.reads.writeLocks.lockString(writeLockCreatorSubscribers, creatorID)
	defer unlock()

	destKey := keyCreatorSubscribers(creatorID)
	if !s.dumps.hasActive(destKey) {
		if present, _, cached, oversized := s.reads.creatorSubscribers.contains(creatorID, twitchUserID, s.reads.clock()); cached && !oversized && !present {
			return nil
		}
	}
	if err := s.rdb.SRem(skipReadCacheInvalidation(ctx), destKey, twitchUserID).Err(); err != nil {
		s.reads.invalidateSubscriberDigest(creatorID)
		s.reads.creatorSubscribers.invalidate(creatorID)
		return fmt.Errorf("redis srem creator subscriber: %w", err)
	}
	s.reads.invalidateSubscriberDigest(creatorID)
	s.reads.creatorSubscribers.remove(creatorID, twitchUserID, s.reads.clock())
	s.dumps.record(destKey, twitchUserID, false)
	return nil
}

// CreatorSubscriberCount returns the number of cached subscribers for a creator.
func (s *Store) CreatorSubscriberCount(ctx context.Context, creatorID string) (int64, error) {
	n, gen, cached, oversized := s.reads.creatorSubscribers.count(creatorID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "creator_subscribers", "hit")
		return int64(n), nil
	}
	s.emitReadCache(ctx, "creator_subscribers", "miss")
	if oversized {
		count, err := s.rdb.SCard(ctx, keyCreatorSubscribers(creatorID)).Result()
		if err != nil {
			return 0, fmt.Errorf("redis scard subscriber cache: %w", err)
		}
		return count, nil
	}
	set, err := s.loadCreatorSubscribersSet(ctx, creatorID, gen)
	if err != nil {
		return 0, err
	}
	return int64(len(set)), nil
}

// --- Subscriber dump ---

// NewSubscriberDumpKey returns a unique temporary Redis key for a subscriber
// dump and starts journaling live subscriber events so ones racing the dump
// survive the finalize RENAME.
func (s *Store) NewSubscriberDumpKey(creatorID string) string {
	tmpKey := fmt.Sprintf("%s:tmp:%d", keyCreatorSubscribers(creatorID), time.Now().UnixNano()) //nolint:forbidigo // Unique temporary key nonce.
	s.dumps.beginWithGen(keyCreatorSubscribers(creatorID), tmpKey, s.reads.subscriberDigestGen(creatorID))
	return tmpKey
}

// MatchSubscriberDumpDigest reports whether the creator's subscriber set in
// Redis is already known to have the exact same canonical digest and expected
// cardinality with zero intervening mutations during the active dump. Checking
// SCARD ensures external key loss (eviction, flush, or manual DEL) heals on the
// next reconcile rather than waiting for the 6h digest TTL. On a match it
// discards the empty dump journal so the caller can skip writing to Redis.
func (s *Store) MatchSubscriberDumpDigest(ctx context.Context, creatorID, tmpKey string, digest [32]byte, expectedCount int) bool {
	startGen, unmodified := s.dumps.peekUnmodified(tmpKey)
	if !unmodified || !s.reads.matchesSubscriberDigest(creatorID, startGen, digest) {
		s.emitReadCache(ctx, "subscriber_dump", "miss")
		return false
	}
	card, err := s.rdb.SCard(ctx, keyCreatorSubscribers(creatorID)).Result()
	if err != nil || card != int64(expectedCount) {
		s.reads.invalidateSubscriberDigest(creatorID)
		s.reads.creatorSubscribers.invalidate(creatorID)
		s.emitReadCache(ctx, "subscriber_dump", "miss")
		return false
	}
	// Re-check local journal and digest generation after the SCARD round-trip
	// so a concurrent EventSub mutation racing SCARD cannot be missed.
	if currentGen, stillUnmodified := s.dumps.peekUnmodified(tmpKey); !stillUnmodified || currentGen != startGen || !s.reads.matchesSubscriberDigest(creatorID, startGen, digest) {
		s.emitReadCache(ctx, "subscriber_dump", "miss")
		return false
	}
	s.dumps.discard(tmpKey)
	s.emitReadCache(ctx, "subscriber_dump", "hit")
	return true
}

// AddToSubscriberDump appends user IDs to a temporary subscriber dump set.
func (s *Store) AddToSubscriberDump(ctx context.Context, tmpKey string, userIDs []string) error {
	args := make([]any, 0, len(userIDs))
	for _, id := range userIDs {
		args = append(args, id)
	}
	if err := s.rdb.SAdd(skipBackupTracking(ctx), tmpKey, args...).Err(); err != nil {
		return fmt.Errorf("redis sadd subscriber dump: %w", err)
	}
	return nil
}

// FinalizeSubscriberDump atomically replaces the creator's subscriber set with
// the dump, then replays subscriber events that arrived while it was built.
func (s *Store) FinalizeSubscriberDump(ctx context.Context, creatorID, tmpKey string, hasData bool) error {
	unlock := s.reads.writeLocks.lockString(writeLockCreatorSubscribers, creatorID)
	defer unlock()

	destKey := keyCreatorSubscribers(creatorID)
	if !hasData {
		if err := s.rdb.Del(ctx, destKey).Err(); err != nil {
			return fmt.Errorf("redis del subscriber dest: %w", err)
		}
		_ = s.replayDumpJournal(ctx, tmpKey)
		return nil
	}
	if err := s.rdb.Rename(ctx, tmpKey, destKey).Err(); err != nil {
		return fmt.Errorf("redis rename subscriber tmp to dest: %w", err)
	}
	_ = s.replayDumpJournal(ctx, tmpKey)
	return nil
}

// FinalizeSubscriberDumpWithDigest replaces the creator's subscriber set and
// records its canonical digest when no concurrent mutations raced the swap,
// allowing subsequent unchanged reconciles to skip Redis writes completely.
func (s *Store) FinalizeSubscriberDumpWithDigest(ctx context.Context, creatorID, tmpKey string, hasData bool, digest [32]byte) error {
	unlock := s.reads.writeLocks.lockString(writeLockCreatorSubscribers, creatorID)
	defer unlock()

	destKey := keyCreatorSubscribers(creatorID)
	beforeGen := s.reads.subscriberDigestGen(creatorID)
	writeCtx := skipReadCacheInvalidation(ctx)
	if !hasData {
		if err := s.rdb.Del(writeCtx, destKey).Err(); err != nil {
			s.reads.invalidateSubscriberDigest(creatorID)
			s.reads.creatorSubscribers.invalidate(creatorID)
			return fmt.Errorf("redis del subscriber dest: %w", err)
		}
	} else {
		if err := s.rdb.Rename(writeCtx, tmpKey, destKey).Err(); err != nil {
			s.reads.invalidateSubscriberDigest(creatorID)
			s.reads.creatorSubscribers.invalidate(creatorID)
			return fmt.Errorf("redis rename subscriber tmp to dest: %w", err)
		}
	}
	s.reads.creatorSubscribers.invalidate(creatorID)
	if replayed := s.replayDumpJournal(ctx, tmpKey); replayed == 0 {
		s.reads.storeSubscriberDigest(beforeGen, creatorID, digest)
	} else {
		s.reads.invalidateSubscriberDigest(creatorID)
	}
	return nil
}

// CleanupSubscriberDump removes a temporary subscriber dump key.
func (s *Store) CleanupSubscriberDump(ctx context.Context, tmpKey string) {
	s.dumps.discard(tmpKey)
	if err := s.rdb.Del(skipBackupTracking(ctx), tmpKey).Err(); err != nil {
		s.log().Warn("cleanup subscriber dump failed", "tmp_key", tmpKey, "error", err)
	}
}
