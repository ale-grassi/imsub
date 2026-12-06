package redis

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"imsub/internal/platform/clock"
	"slices"
	"strconv"
	"strings"
	"time"

	"imsub/internal/core"

	"github.com/redis/go-redis/v9"
)

func (s *Store) loadGraceDue(ctx context.Context, gen uint64) (map[string]int64, error) {
	flightKey := "grace_due:" + strconv.FormatUint(gen, 10)
	return singleflightLoad(ctx, &s.reads.loadFlight, flightKey, func(loadCtx context.Context) (map[string]int64, error) {
		loadGen := s.reads.graceDueLoadGen()
		zs, err := s.rdb.ZRangeWithScores(loadCtx, keySubscriptionEndGraceDue(), 0, -1).Result()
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
		s.reads.storeGraceDue(loadGen, entries)
		return entries, nil
	})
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
// one creator/viewer pair and grace bucket. When grace is empty it returns the
// legacy unbucketed canonical ID.
func (s *Store) SubscriptionEndGraceJobID(creatorID, twitchUserID string, grace core.SubscriptionEndGrace) string {
	if grace == "" {
		return creatorID + ":" + twitchUserID
	}
	return creatorID + ":" + twitchUserID + ":" + string(grace)
}

func canonicalSubscriptionEndGraceID(creatorID, twitchUserID string) string {
	return creatorID + ":" + twitchUserID
}

// UpsertSubscriptionEndGrace stores or refreshes a pending delayed sub-end job.
func (s *Store) UpsertSubscriptionEndGrace(ctx context.Context, job core.PendingSubscriptionEndGrace) (core.PendingSubscriptionEndGrace, error) {
	unlock := s.reads.writeLocks.lockInt64(writeLockGraceDue, 0)
	defer unlock()

	now := clock.Now()
	if job.ID == "" {
		job.ID = s.SubscriptionEndGraceJobID(job.CreatorID, job.TwitchUserID, job.Grace)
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
	// TxPipeline keeps the job blob and its due-set index atomic so a failed
	// write cannot strand an unindexed blob.
	pipe := s.rdb.TxPipeline()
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

func legacySubscriptionEndGraceIDs(canonical string) []string {
	return []string{
		canonical,
		canonical + ":" + string(core.SubscriptionEndGrace24h),
		canonical + ":" + string(core.SubscriptionEndGrace48h),
		canonical + ":" + string(core.SubscriptionEndGrace72h),
	}
}

// HasPendingSubscriptionEndGrace reports whether creatorID/twitchUserID has an
// unexpired delayed subscription-end removal job (matching both canonical and
// bucketed grace-suffixed job IDs).
func (s *Store) HasPendingSubscriptionEndGrace(ctx context.Context, creatorID, twitchUserID string) (bool, error) {
	canonical := canonicalSubscriptionEndGraceID(creatorID, twitchUserID)
	nowUnix := clock.Now().Unix()
	if dueUnix, present, ok := s.reads.graceDueUnix(canonical); ok {
		s.emitReadCache(ctx, "grace_due", "hit")
		return present && dueUnix > nowUnix, nil
	}
	s.emitReadCache(ctx, "grace_due", "miss")
	candidates := legacySubscriptionEndGraceIDs(canonical)
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.FloatCmd, len(candidates))
	for i, id := range candidates {
		cmds[i] = pipe.ZScore(ctx, keySubscriptionEndGraceDue(), id)
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return false, fmt.Errorf("redis zscore subscription-end grace: %w", err)
	}
	for _, cmd := range cmds {
		score, err := cmd.Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("redis zscore subscription-end grace: %w", err)
		}
		if int64(score) > nowUnix {
			return true, nil
		}
	}
	return false, nil
}

// HasPendingSubscriptionEndGraceForBucket reports whether creatorID/twitchUserID
// has an unexpired delayed subscription-end removal job covering grace.
// When grace is disabled ("off"/""), no delayed grace covers the group.
func (s *Store) HasPendingSubscriptionEndGraceForBucket(ctx context.Context, creatorID, twitchUserID string, grace core.SubscriptionEndGrace) (bool, error) {
	if !grace.Enabled() {
		return false, nil
	}
	canonical := canonicalSubscriptionEndGraceID(creatorID, twitchUserID)
	nowUnix := clock.Now().Unix()
	if dueUnix, present, ok := s.reads.graceDueUnixForBucket(canonical, string(grace)); ok {
		s.emitReadCache(ctx, "grace_due", "hit")
		return present && dueUnix > nowUnix, nil
	}
	s.emitReadCache(ctx, "grace_due", "miss")
	candidates := []string{canonical, canonical + ":" + string(grace)}
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.FloatCmd, len(candidates))
	for i, id := range candidates {
		cmds[i] = pipe.ZScore(ctx, keySubscriptionEndGraceDue(), id)
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return false, fmt.Errorf("redis zscore subscription-end grace bucket: %w", err)
	}
	for _, cmd := range cmds {
		score, err := cmd.Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("redis zscore subscription-end grace bucket: %w", err)
		}
		if int64(score) > nowUnix {
			return true, nil
		}
	}
	return false, nil
}

// HasSubscriptionEndGraceJobForBucket reports whether creatorID/twitchUserID
// currently has a queued delayed subscription-end removal job (unexpired or due)
// covering grace. When grace is disabled ("off"/""), returns false so immediate
// groups are never suppressed by another group's grace bucket.
func (s *Store) HasSubscriptionEndGraceJobForBucket(ctx context.Context, creatorID, twitchUserID string, grace core.SubscriptionEndGrace) (bool, error) {
	if !grace.Enabled() {
		return false, nil
	}
	canonical := canonicalSubscriptionEndGraceID(creatorID, twitchUserID)
	if _, present, ok := s.reads.graceDueUnixForBucket(canonical, string(grace)); ok {
		s.emitReadCache(ctx, "grace_due", "hit")
		return present, nil
	}
	s.emitReadCache(ctx, "grace_due", "miss")
	candidates := []string{canonical, canonical + ":" + string(grace)}
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.FloatCmd, len(candidates))
	for i, id := range candidates {
		cmds[i] = pipe.ZScore(ctx, keySubscriptionEndGraceDue(), id)
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return false, fmt.Errorf("redis zscore subscription-end grace bucket job: %w", err)
	}
	for _, cmd := range cmds {
		_, err := cmd.Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("redis zscore subscription-end grace bucket job: %w", err)
		}
		return true, nil
	}
	return false, nil
}

// HasSubscriptionEndGraceJob reports whether creatorID/twitchUserID currently
// has any queued delayed subscription-end removal job (whether unexpired or due).
func (s *Store) HasSubscriptionEndGraceJob(ctx context.Context, creatorID, twitchUserID string) (bool, error) {
	canonical := canonicalSubscriptionEndGraceID(creatorID, twitchUserID)
	if matched, ok := s.reads.matchingGraceDueIDs(canonical); ok {
		s.emitReadCache(ctx, "grace_due", "hit")
		return len(matched) > 0, nil
	}
	s.emitReadCache(ctx, "grace_due", "miss")
	candidates := legacySubscriptionEndGraceIDs(canonical)
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.FloatCmd, len(candidates))
	for i, id := range candidates {
		cmds[i] = pipe.ZScore(ctx, keySubscriptionEndGraceDue(), id)
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return false, fmt.Errorf("redis zscore subscription-end grace job: %w", err)
	}
	for _, cmd := range cmds {
		_, err := cmd.Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("redis zscore subscription-end grace job: %w", err)
		}
		return true, nil
	}
	return false, nil
}

// DeleteSubscriptionEndGrace deletes a pending delayed sub-end job, including
// legacy "<creatorID>:<twitchUserID>:<grace>" IDs created by earlier releases.
// When the due-set cache is warm and contains no matching IDs, the no-op Redis
// delete is skipped; when cold or oversized, DEL+ZREM covers both canonical and
// legacy suffixed IDs in a single pipeline.
func (s *Store) DeleteSubscriptionEndGrace(ctx context.Context, creatorID, twitchUserID string) error {
	unlock := s.reads.writeLocks.lockInt64(writeLockGraceDue, 0)
	defer unlock()

	canonical := canonicalSubscriptionEndGraceID(creatorID, twitchUserID)
	var idsToDelete []string
	if matched, ok := s.reads.matchingGraceDueIDs(canonical); ok {
		s.emitReadCache(ctx, "grace_due", "hit")
		if len(matched) == 0 {
			return nil
		}
		idsToDelete = matched
	} else {
		idsToDelete = legacySubscriptionEndGraceIDs(canonical)
	}

	jobKeys := make([]string, len(idsToDelete))
	members := make([]any, len(idsToDelete))
	for i, id := range idsToDelete {
		jobKeys[i] = keySubscriptionEndGraceJob(id)
		members[i] = id
	}
	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.Del(writeCtx, jobKeys...)
	pipe.ZRem(writeCtx, keySubscriptionEndGraceDue(), members...)
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.invalidateGraceDue()
		return fmt.Errorf("redis exec delete subscription-end grace: %w", err)
	}
	s.reads.removeGraceDue(idsToDelete...)
	return nil
}

// DeleteSubscriptionEndGraceByID deletes one exact pending delayed sub-end job
// ID from Redis and the due-set cache (preserving other buckets and handling
// pre-#43 suffixed IDs whose JSON blob lacks a "grace" field).
func (s *Store) DeleteSubscriptionEndGraceByID(ctx context.Context, jobID string) error {
	if strings.TrimSpace(jobID) == "" {
		return nil
	}
	unlock := s.reads.writeLocks.lockInt64(writeLockGraceDue, 0)
	defer unlock()

	if present, ok := s.reads.hasExactGraceDueID(jobID); ok {
		s.emitReadCache(ctx, "grace_due", "hit")
		if !present {
			return nil
		}
	}
	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.Del(writeCtx, keySubscriptionEndGraceJob(jobID))
	pipe.ZRem(writeCtx, keySubscriptionEndGraceDue(), jobID)
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.invalidateGraceDue()
		return fmt.Errorf("redis exec delete subscription-end grace by id: %w", err)
	}
	s.reads.removeGraceDue(jobID)
	return nil
}

// DeleteSubscriptionEndGraceBucket deletes one pending delayed sub-end job
// bucket, leaving any other grace buckets for the same creator/viewer pair
// untouched. When grace is empty it deletes the legacy unbucketed canonical ID.
func (s *Store) DeleteSubscriptionEndGraceBucket(ctx context.Context, creatorID, twitchUserID string, grace core.SubscriptionEndGrace) error {
	return s.DeleteSubscriptionEndGraceByID(ctx, s.SubscriptionEndGraceJobID(creatorID, twitchUserID, grace))
}

// DeleteSubscriptionEndGraceForCreator deletes all pending delayed sub-end jobs
// belonging to creatorID so deleting a creator does not leave orphaned viewer PII.
func (s *Store) DeleteSubscriptionEndGraceForCreator(ctx context.Context, creatorID string) error {
	if strings.TrimSpace(creatorID) == "" {
		return nil
	}
	unlock := s.reads.writeLocks.lockInt64(writeLockGraceDue, 0)
	defer unlock()

	prefix := creatorID + ":"
	var idsToDelete []string
	if matched, ok := s.reads.matchingGraceDuePrefix(prefix); ok {
		s.emitReadCache(ctx, "grace_due", "hit")
		if len(matched) == 0 {
			return nil
		}
		idsToDelete = matched
	} else {
		allIDs, err := s.rdb.ZRange(ctx, keySubscriptionEndGraceDue(), 0, -1).Result()
		if err != nil {
			return fmt.Errorf("redis zrange subscription-end grace for creator: %w", err)
		}
		for _, id := range allIDs {
			if strings.HasPrefix(id, prefix) {
				idsToDelete = append(idsToDelete, id)
			}
		}
		if len(idsToDelete) == 0 {
			return nil
		}
	}

	jobKeys := make([]string, len(idsToDelete))
	members := make([]any, len(idsToDelete))
	for i, id := range idsToDelete {
		jobKeys[i] = keySubscriptionEndGraceJob(id)
		members[i] = id
	}
	writeCtx := skipReadCacheInvalidation(ctx)
	pipe := s.rdb.Pipeline()
	pipe.Del(writeCtx, jobKeys...)
	pipe.ZRem(writeCtx, keySubscriptionEndGraceDue(), members...)
	if _, err := pipe.Exec(writeCtx); err != nil {
		s.reads.invalidateGraceDue()
		return fmt.Errorf("redis exec delete creator subscription-end grace: %w", err)
	}
	s.reads.removeGraceDue(idsToDelete...)
	return nil
}

// ListDueSubscriptionEndGrace returns due delayed sub-end jobs up to limit.
func (s *Store) ListDueSubscriptionEndGrace(ctx context.Context, now time.Time, limit int64) ([]core.PendingSubscriptionEndGrace, error) {
	ids, gen, ok, oversized := s.reads.dueGraceIDs(now, limit)
	switch {
	case ok:
		s.emitReadCache(ctx, "grace_due", "hit")
	case oversized:
		s.emitReadCache(ctx, "grace_due", "miss")
		args := redis.ZRangeArgs{
			Key:     keySubscriptionEndGraceDue(),
			ByScore: true,
			Start:   "-inf",
			Stop:    strconv.FormatInt(now.UTC().Unix(), 10),
		}
		if limit > 0 {
			args.Offset = 0
			args.Count = limit
		}
		var err error
		ids, err = s.rdb.ZRangeArgs(ctx, args).Result()
		if err != nil {
			return nil, fmt.Errorf("redis zrangebyscore due subscription-end grace: %w", err)
		}
	default:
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
		job.ID = id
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
