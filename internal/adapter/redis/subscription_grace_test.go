package redis

import (
	"testing"
	"time"

	"imsub/internal/core"

	goredis "github.com/redis/go-redis/v9"
)

func TestListDueSubscriptionEndGracePrunesStaleDueEntries(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	now := time.Now().UTC()

	job, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
		CreatorID:    "c1",
		TwitchUserID: "u1",
		DueAt:        now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("UpsertSubscriptionEndGrace failed: %v", err)
	}
	// Simulate a due entry whose job blob was lost (e.g. partial delete).
	if err := s.rdb.ZAdd(ctx, keySubscriptionEndGraceDue(), goredis.Z{
		Score:  float64(now.Add(-time.Hour).Unix()),
		Member: "c1:ghost",
	}).Err(); err != nil {
		t.Fatalf("seed stale due entry: %v", err)
	}

	due, err := s.ListDueSubscriptionEndGrace(ctx, now, 10)
	if err != nil {
		t.Fatalf("ListDueSubscriptionEndGrace failed: %v", err)
	}
	if len(due) != 1 || due[0].ID != job.ID {
		t.Fatalf("due = %+v, want only job %s", due, job.ID)
	}
	if ok, err := s.rdb.ZScore(ctx, keySubscriptionEndGraceDue(), "c1:ghost").Result(); err == nil {
		t.Fatalf("stale due entry still present with score %v, want pruned", ok)
	}
}

func TestDeleteSubscriptionEndGraceRemovesLegacyGraceSuffixedIDs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		warmCache bool
	}{
		{name: "warm_cache", warmCache: true},
		{name: "cold_cache", warmCache: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := newTestStore(t)
			ctx := t.Context()
			now := time.Now().UTC()

			legacyID := "creator1:viewer1:72h"
			if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
				ID:             legacyID,
				CreatorID:      "creator1",
				TwitchUserID:   "viewer1",
				TelegramUserID: 42,
				DueAt:          now.Add(-time.Minute),
			}); err != nil {
				t.Fatalf("UpsertSubscriptionEndGrace(legacy) failed: %v", err)
			}

			if tc.warmCache {
				due, err := s.ListDueSubscriptionEndGrace(ctx, now, 10)
				if err != nil || len(due) != 1 || due[0].ID != legacyID {
					t.Fatalf("ListDueSubscriptionEndGrace() = (%+v, %v), want [%s]", due, err, legacyID)
				}
			} else {
				s.reads.invalidateGraceDue()
			}

			if err := s.DeleteSubscriptionEndGrace(ctx, "creator1", "viewer1"); err != nil {
				t.Fatalf("DeleteSubscriptionEndGrace() error = %v", err)
			}
			if due, err := s.ListDueSubscriptionEndGrace(ctx, now, 10); err != nil || len(due) != 0 {
				t.Fatalf("ListDueSubscriptionEndGrace() after delete = (%+v, %v), want empty", due, err)
			}
			if _, err := s.rdb.ZScore(ctx, keySubscriptionEndGraceDue(), legacyID).Result(); err == nil {
				t.Fatalf("legacy due member %q still present in Redis ZSET", legacyID)
			}
			if exists, err := s.rdb.Exists(ctx, keySubscriptionEndGraceJob(legacyID)).Result(); err != nil || exists != 0 {
				t.Fatalf("legacy job key exists = (%d, %v), want 0", exists, err)
			}
		})
	}
}

func TestDeleteSubscriptionEndGraceBucketPreservesOtherBuckets(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	now := time.Now().UTC()

	for _, grace := range []core.SubscriptionEndGrace{core.SubscriptionEndGrace24h, core.SubscriptionEndGrace72h} {
		if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
			CreatorID:      "c1",
			TwitchUserID:   "u1",
			TelegramUserID: 7,
			Grace:          grace,
			DueAt:          now.Add(grace.Duration()),
		}); err != nil {
			t.Fatalf("UpsertSubscriptionEndGrace(%s) error = %v", grace, err)
		}
	}
	if _, err := s.ListDueSubscriptionEndGrace(ctx, now, 10); err != nil {
		t.Fatalf("ListDueSubscriptionEndGrace() error = %v", err)
	}
	if err := s.DeleteSubscriptionEndGraceBucket(ctx, "c1", "u1", core.SubscriptionEndGrace24h); err != nil {
		t.Fatalf("DeleteSubscriptionEndGraceBucket(24h) error = %v", err)
	}
	pending, err := s.HasPendingSubscriptionEndGrace(ctx, "c1", "u1")
	if err != nil || !pending {
		t.Fatalf("HasPendingSubscriptionEndGrace() = (%t, %v), want (true, nil) for remaining 72h bucket", pending, err)
	}
	if _, err := s.rdb.ZScore(ctx, keySubscriptionEndGraceDue(), s.SubscriptionEndGraceJobID("c1", "u1", core.SubscriptionEndGrace24h)).Result(); err == nil {
		t.Fatal("24h bucket still present in due zset after DeleteSubscriptionEndGraceBucket")
	}
	if _, err := s.rdb.ZScore(ctx, keySubscriptionEndGraceDue(), s.SubscriptionEndGraceJobID("c1", "u1", core.SubscriptionEndGrace72h)).Result(); err != nil {
		t.Fatalf("72h bucket missing from due zset: %v", err)
	}
}

func TestListPendingMemberCleanupJobsSkipsMissingBlobs(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	created, err := s.CreateMemberCleanupJob(ctx, core.MemberCleanupJob{
		Kind:            core.MemberCleanupKindGroupUnregistration,
		OwnerTelegramID: 1,
		Targets:         []core.MemberCleanupTarget{{ChatID: 100, TelegramUserID: 10, MaxAttempts: 3}},
	})
	if err != nil {
		t.Fatalf("CreateMemberCleanupJob failed: %v", err)
	}
	// Simulate a pending-set entry whose job blob expired or was lost.
	if err := s.rdb.SAdd(ctx, keyPendingMemberCleanupJobs(), "ghost").Err(); err != nil {
		t.Fatalf("seed ghost pending id: %v", err)
	}

	jobs, err := s.ListPendingMemberCleanupJobs(ctx)
	if err != nil {
		t.Fatalf("ListPendingMemberCleanupJobs failed: %v", err)
	}
	if len(jobs) != 1 || jobs[0].ID != created.ID {
		t.Fatalf("jobs = %+v, want only job %s", jobs, created.ID)
	}
}

func TestHasPendingSubscriptionEndGraceForBucketIsolatesOffAndOtherBuckets(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	due := time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second)
	if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
		CreatorID:      "c1",
		TwitchUserID:   "u1",
		TelegramUserID: 10,
		Grace:          core.SubscriptionEndGrace72h,
		DueAt:          due,
	}); err != nil {
		t.Fatalf("UpsertSubscriptionEndGrace(72h) failed: %v", err)
	}

	// Warm the grace_due cache and verify both cold and warm behavior.
	for _, pass := range []string{"cold", "warm"} {
		if pass == "warm" {
			if _, err := s.ListDueSubscriptionEndGrace(ctx, time.Now().Add(-time.Hour), 10); err != nil {
				t.Fatalf("warm ListDueSubscriptionEndGrace failed: %v", err)
			}
		}
		if got, err := s.HasPendingSubscriptionEndGraceForBucket(ctx, "c1", "u1", core.SubscriptionEndGraceOff); err != nil || got {
			t.Fatalf("[%s] HasPendingSubscriptionEndGraceForBucket(off) = (%v, %v), want (false, nil)", pass, got, err)
		}
		if got, err := s.HasPendingSubscriptionEndGraceForBucket(ctx, "c1", "u1", core.SubscriptionEndGrace24h); err != nil || got {
			t.Fatalf("[%s] HasPendingSubscriptionEndGraceForBucket(24h) = (%v, %v), want (false, nil)", pass, got, err)
		}
		if got, err := s.HasPendingSubscriptionEndGraceForBucket(ctx, "c1", "u1", core.SubscriptionEndGrace72h); err != nil || !got {
			t.Fatalf("[%s] HasPendingSubscriptionEndGraceForBucket(72h) = (%v, %v), want (true, nil)", pass, got, err)
		}
		if got, err := s.HasSubscriptionEndGraceJobForBucket(ctx, "c1", "u1", core.SubscriptionEndGraceOff); err != nil || got {
			t.Fatalf("[%s] HasSubscriptionEndGraceJobForBucket(off) = (%v, %v), want (false, nil)", pass, got, err)
		}
		if got, err := s.HasSubscriptionEndGraceJobForBucket(ctx, "c1", "u1", core.SubscriptionEndGrace72h); err != nil || !got {
			t.Fatalf("[%s] HasSubscriptionEndGraceJobForBucket(72h) = (%v, %v), want (true, nil)", pass, got, err)
		}
	}

	if err := s.DeleteSubscriptionEndGraceByID(ctx, "c1:u1:72h"); err != nil {
		t.Fatalf("DeleteSubscriptionEndGraceByID failed: %v", err)
	}
	if got, err := s.HasSubscriptionEndGraceJobForBucket(ctx, "c1", "u1", core.SubscriptionEndGrace72h); err != nil || got {
		t.Fatalf("after DeleteSubscriptionEndGraceByID, HasSubscriptionEndGraceJobForBucket(72h) = (%v, %v), want (false, nil)", got, err)
	}
}

func TestDeleteSubscriptionEndGraceForCreatorSweepsOnlyTargetCreator(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	due := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	for _, tc := range []struct{ creator, user string }{{"c1", "u1"}, {"c1", "u2"}, {"c2", "u1"}} {
		if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
			CreatorID:      tc.creator,
			TwitchUserID:   tc.user,
			TelegramUserID: 10,
			Grace:          core.SubscriptionEndGrace24h,
			DueAt:          due,
		}); err != nil {
			t.Fatalf("UpsertSubscriptionEndGrace(%s,%s) failed: %v", tc.creator, tc.user, err)
		}
	}

	if err := s.DeleteSubscriptionEndGraceForCreator(ctx, "c1"); err != nil {
		t.Fatalf("DeleteSubscriptionEndGraceForCreator(c1) failed: %v", err)
	}
	if got, err := s.HasPendingSubscriptionEndGrace(ctx, "c1", "u1"); err != nil || got {
		t.Fatalf("c1/u1 still pending after creator sweep: (%v, %v)", got, err)
	}
	if got, err := s.HasPendingSubscriptionEndGrace(ctx, "c2", "u1"); err != nil || !got {
		t.Fatalf("c2/u1 unexpectedly removed by c1 sweep: (%v, %v)", got, err)
	}
}
