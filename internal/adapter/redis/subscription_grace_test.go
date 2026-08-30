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

func TestUpsertSubscriptionEndGraceMultipleBucketsCoexist(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	now := time.Now().UTC()

	job24h, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
		CreatorID:    "c1",
		TwitchUserID: "u1",
		Grace:        core.SubscriptionEndGrace24h,
		DueAt:        now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("UpsertSubscriptionEndGrace(24h) failed: %v", err)
	}
	job72h, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
		CreatorID:    "c1",
		TwitchUserID: "u1",
		Grace:        core.SubscriptionEndGrace72h,
		DueAt:        now.Add(-time.Minute),
	})
	if err != nil {
		t.Fatalf("UpsertSubscriptionEndGrace(72h) failed: %v", err)
	}
	if job24h.ID == job72h.ID {
		t.Fatalf("job IDs collided: %q", job24h.ID)
	}

	due, err := s.ListDueSubscriptionEndGrace(ctx, now, 10)
	if err != nil {
		t.Fatalf("ListDueSubscriptionEndGrace failed: %v", err)
	}
	if len(due) != 2 {
		t.Fatalf("due = %+v, want 2 coexisting bucket jobs", due)
	}
}

func TestDeleteSubscriptionEndGraceRemovesAllBuckets(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	now := time.Now().UTC()

	for _, grace := range []core.SubscriptionEndGrace{core.SubscriptionEndGrace24h, core.SubscriptionEndGrace48h, core.SubscriptionEndGrace72h} {
		if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
			CreatorID:    "c1",
			TwitchUserID: "u1",
			Grace:        grace,
			DueAt:        now.Add(-time.Minute),
		}); err != nil {
			t.Fatalf("UpsertSubscriptionEndGrace(%s) failed: %v", grace, err)
		}
	}

	if err := s.DeleteSubscriptionEndGrace(ctx, "c1", "u1"); err != nil {
		t.Fatalf("DeleteSubscriptionEndGrace failed: %v", err)
	}

	due, err := s.ListDueSubscriptionEndGrace(ctx, now, 10)
	if err != nil {
		t.Fatalf("ListDueSubscriptionEndGrace failed: %v", err)
	}
	if len(due) != 0 {
		t.Fatalf("due = %+v, want all buckets deleted", due)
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
