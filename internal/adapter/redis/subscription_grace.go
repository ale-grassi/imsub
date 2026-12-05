package redis

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"imsub/internal/core"

	"github.com/redis/go-redis/v9"
)

func (s *Store) loadGraceDue(ctx context.Context, gen uint64) (map[string]int64, error) {
	zs, err := s.rdb.ZRangeWithScores(ctx, keySubscriptionEndGraceDue(), 0, -1).Result()
	if err != nil {
		return nil, fmt.Errorf("redis zrange due subscription-end grace: %w", err)
	}
	entries := make(map[string]int64, len(zs))
	for _, item := range zs {
		id, ok := item.Member.(string)
		if !ok || id == "" {
			continue
		}
		entries[id] = int64(item.Score)
	}
	s.reads.storeGraceDue(gen, entries)
	return entries, nil
}

func selectDueGraceIDs(entries map[string]int64, now time.Time, limit int64) []string {
	cutoff := now.UTC().Unix()
	due := make([]graceDuePair, 0, len(entries))
	for id, dueUnix := range entries {
		if dueUnix <= cutoff {
			due = append(due, graceDuePair{id: id, dueUnix: dueUnix})
		}
	}
	if len(due) == 0 {
		return nil
	}
	slices.SortFunc(due, func(a, b graceDuePair) int {
		if d := cmp.Compare(a.dueUnix, b.dueUnix); d != 0 {
			return d
		}
		return cmp.Compare(a.id, b.id)
	})
	if limit > 0 && int64(len(due)) > limit {
		due = due[:limit]
	}
	ids := make([]string, len(due))
	for i, item := range due {
		ids[i] = item.id
	}
	return ids
}

// SubscriptionEndGraceJobID returns the deterministic pending grace job ID for
// one creator/viewer pair.
func (s *Store) SubscriptionEndGraceJobID(creatorID, twitchUserID string) string {
	return creatorID + ":" + twitchUserID
}

// UpsertSubscriptionEndGrace stores or refreshes a pending delayed sub-end job.
func (s *Store) UpsertSubscriptionEndGrace(ctx context.Context, job core.PendingSubscriptionEndGrace) (core.PendingSubscriptionEndGrace, error) {
	now := time.Now().UTC()
	if job.ID == "" {
		job.ID = s.SubscriptionEndGraceJobID(job.CreatorID, job.TwitchUserID)
	}
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	job.UpdatedAt = now
	blob, err := json.Marshal(job)
	if err != nil {
		return core.PendingSubscriptionEndGrace{}, fmt.Errorf("marshal pending subscription-end grace: %w", err)
	}
	dueUnix := job.DueAt.UTC().Unix()
	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.Set(writeCtx, keySubscriptionEndGraceJob(job.ID), blob, 0)
	pipe.ZAdd(writeCtx, keySubscriptionEndGraceDue(), redis.Z{
		Score:  float64(dueUnix),
		Member: job.ID,
	})
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.invalidateGraceDue()
		return core.PendingSubscriptionEndGrace{}, fmt.Errorf("redis exec upsert subscription-end grace: %w", err)
	}
	s.reads.upsertGraceDue(job.ID, dueUnix)
	return job, nil
}

// DeleteSubscriptionEndGrace deletes a pending delayed sub-end job.
func (s *Store) DeleteSubscriptionEndGrace(ctx context.Context, creatorID, twitchUserID string) error {
	jobID := s.SubscriptionEndGraceJobID(creatorID, twitchUserID)
	present, ok := s.reads.hasGraceDue(jobID)
	if ok {
		s.emitReadCache(ctx, "grace_due", "hit")
		if !present {
			return nil
		}
	} else {
		s.emitReadCache(ctx, "grace_due", "miss")
		gen := s.reads.graceDueLoadGen()
		entries, err := s.loadGraceDue(ctx, gen)
		if err != nil {
			return err
		}
		if _, exists := entries[jobID]; !exists {
			return nil
		}
	}

	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.Del(writeCtx, keySubscriptionEndGraceJob(jobID))
	pipe.ZRem(writeCtx, keySubscriptionEndGraceDue(), jobID)
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.invalidateGraceDue()
		return fmt.Errorf("redis exec delete subscription-end grace: %w", err)
	}
	s.reads.removeGraceDue(jobID)
	return nil
}

// ListDueSubscriptionEndGrace returns due delayed sub-end jobs up to limit.
func (s *Store) ListDueSubscriptionEndGrace(ctx context.Context, now time.Time, limit int64) ([]core.PendingSubscriptionEndGrace, error) {
	ids, gen, ok := s.reads.dueGraceIDs(now, limit)
	if ok {
		s.emitReadCache(ctx, "grace_due", "hit")
	} else {
		s.emitReadCache(ctx, "grace_due", "miss")
		entries, err := s.loadGraceDue(ctx, gen)
		if err != nil {
			return nil, err
		}
		ids = selectDueGraceIDs(entries, now, limit)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	keys := make([]string, len(ids))
	for i, id := range ids {
		keys[i] = keySubscriptionEndGraceJob(id)
	}
	blobs, err := s.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("redis mget subscription-end grace jobs: %w", err)
	}

	out := make([]core.PendingSubscriptionEndGrace, 0, len(ids))
	var stale []any
	for i, id := range ids {
		raw, ok := blobs[i].(string)
		if !ok {
			// Due entry without a job blob: drop it so the sweep does not
			// re-read it forever.
			stale = append(stale, id)
			continue
		}
		var job core.PendingSubscriptionEndGrace
		if err := json.Unmarshal([]byte(raw), &job); err != nil {
			return nil, fmt.Errorf("unmarshal subscription-end grace job %s: %w", id, err)
		}
		out = append(out, job)
	}
	if len(stale) > 0 {
		if err := s.rdb.ZRem(ctx, keySubscriptionEndGraceDue(), stale...).Err(); err != nil {
			s.log().Warn("prune stale subscription-end grace due entries failed", "count", len(stale), "error", err)
		}
	}
	return out, nil
}

// ClaimSubscriptionEndGrace acquires a short-lived processing lock for a due
// delayed sub-end job.
func (s *Store) ClaimSubscriptionEndGrace(ctx context.Context, jobID string, ttl time.Duration) (bool, error) {
	err := s.rdb.SetArgs(ctx, keySubscriptionEndGraceLock(jobID), "1", redis.SetArgs{
		Mode: "NX",
		TTL:  ttl,
	}).Err()
	// SET NX replies null when the lock is already held; go-redis surfaces
	// that as redis.Nil, which is contention rather than an error.
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("redis set nx subscription-end grace lock: %w", err)
	}
	return true, nil
}
