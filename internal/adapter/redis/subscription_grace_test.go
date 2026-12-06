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
