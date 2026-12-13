package redis

import (
	"testing"
	"time"

	"imsub/internal/core"
)

func TestDeleteCreatorDataDeletesBlockedUsersSet(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{
		ID:                "c1",
		TwitchLogin:       "alpha",
		TwitchDisplayName: "Alpha",
		OwnerTelegramID:   100,
	}); err != nil {
		t.Fatalf("UpsertCreator failed: %v", err)
	}
	if err := s.AddCreatorBlockedUser(ctx, "c1", "banned-1"); err != nil {
		t.Fatalf("AddCreatorBlockedUser failed: %v", err)
	}
	// Warm the read cache before deletion so we also verify cache invalidation.
	if blocked, err := s.IsCreatorBlocked(ctx, "c1", "banned-1"); err != nil || !blocked {
		t.Fatalf("IsCreatorBlocked(before) = (%v, %v), want (true, nil)", blocked, err)
	}

	deleted, _, err := s.DeleteCreatorData(ctx, 100)
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteCreatorData() = (%d, %v), want (1, nil)", deleted, err)
	}

	exists, err := s.rdb.Exists(ctx, keyCreatorBlockedUsers("c1")).Result()
	if err != nil || exists != 0 {
		t.Fatalf("Exists(blocked set) = (%d, %v), want (0, nil)", exists, err)
	}
	if blocked, err := s.IsCreatorBlocked(ctx, "c1", "banned-1"); err != nil || blocked {
		t.Fatalf("IsCreatorBlocked(after) = (%v, %v), want (false, nil)", blocked, err)
	}
}

func TestClearCreatorRuntimeCachesClearsSetsGraceAndBumpsUpdatedAt(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	oldTime := time.Now().UTC().Add(-45 * 24 * time.Hour).Truncate(time.Second)

	for _, id := range []struct {
		creatorID string
		ownerID   int64
	}{
		{creatorID: "c1", ownerID: 101},
		{creatorID: "c2", ownerID: 102},
	} {
		if err := s.UpsertCreator(ctx, core.Creator{
			ID:                id.creatorID,
			TwitchLogin:       id.creatorID,
			TwitchDisplayName: id.creatorID,
			OwnerTelegramID:   id.ownerID,
			LastSyncAt:        oldTime,
			LastBanSyncAt:     oldTime,
		}); err != nil {
			t.Fatalf("UpsertCreator(%s) failed: %v", id.creatorID, err)
		}
		// Force an old updated_at to verify ClearCreatorRuntimeCaches refreshes it.
		if err := s.rdb.HSet(ctx, keyCreator(id.creatorID), "updated_at", oldTime.Format(time.RFC3339)).Err(); err != nil {
			t.Fatalf("seed old updated_at(%s): %v", id.creatorID, err)
		}
		if err := s.AddCreatorSubscriber(ctx, id.creatorID, "sub-1"); err != nil {
			t.Fatalf("AddCreatorSubscriber(%s): %v", id.creatorID, err)
		}
		if err := s.AddCreatorBlockedUser(ctx, id.creatorID, "ban-1"); err != nil {
			t.Fatalf("AddCreatorBlockedUser(%s): %v", id.creatorID, err)
		}
		if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
			CreatorID:    id.creatorID,
			TwitchUserID: "sub-1",
			Grace:        core.SubscriptionEndGrace24h,
			DueAt:        time.Now().UTC().Add(time.Hour),
		}); err != nil {
			t.Fatalf("UpsertSubscriptionEndGrace(%s): %v", id.creatorID, err)
		}
	}

	if err := s.ClearCreatorRuntimeCaches(ctx, "c1"); err != nil {
		t.Fatalf("ClearCreatorRuntimeCaches(c1) error = %v", err)
	}

	if subCount, err := s.CreatorSubscriberCount(ctx, "c1"); err != nil || subCount != 0 {
		t.Fatalf("c1 subscriber count = (%d, %v), want (0, nil)", subCount, err)
	}
	if banCount, err := s.CreatorBlockedUserCount(ctx, "c1"); err != nil || banCount != 0 {
		t.Fatalf("c1 blocked count = (%d, %v), want (0, nil)", banCount, err)
	}
	if hasGrace, err := s.HasPendingSubscriptionEndGrace(ctx, "c1", "sub-1"); err != nil || hasGrace {
		t.Fatalf("c1 pending grace = (%v, %v), want (false, nil)", hasGrace, err)
	}
	c1, ok, err := s.Creator(ctx, "c1")
	if err != nil || !ok {
		t.Fatalf("Creator(c1) = (%+v, %v, %v), want found", c1, ok, err)
	}
	if !c1.LastSyncAt.IsZero() || !c1.LastBanSyncAt.IsZero() {
		t.Fatalf("c1 sync timestamps not cleared: LastSyncAt=%v LastBanSyncAt=%v", c1.LastSyncAt, c1.LastBanSyncAt)
	}
	if !c1.UpdatedAt.After(oldTime.Add(24 * time.Hour)) {
		t.Fatalf("c1.UpdatedAt = %v, want refreshed after %v", c1.UpdatedAt, oldTime)
	}

	// Verify c2 was untouched.
	if subCount, err := s.CreatorSubscriberCount(ctx, "c2"); err != nil || subCount != 1 {
		t.Fatalf("c2 subscriber count = (%d, %v), want (1, nil)", subCount, err)
	}
	if banCount, err := s.CreatorBlockedUserCount(ctx, "c2"); err != nil || banCount != 1 {
		t.Fatalf("c2 blocked count = (%d, %v), want (1, nil)", banCount, err)
	}
	if hasGrace, err := s.HasPendingSubscriptionEndGrace(ctx, "c2", "sub-1"); err != nil || !hasGrace {
		t.Fatalf("c2 pending grace = (%v, %v), want (true, nil)", hasGrace, err)
	}
}

func TestPurgeExpiredPrivacyDataPurgesUntrackedOrphanConsentsAndStaleReceipts(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// 1. Seed a managed group with one old and one recent untracked member.
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{
		ChatID:    -100500,
		CreatorID: "c-active",
		GroupName: "VIP",
		Policy:    core.GroupPolicyObserve,
	}); err != nil {
		t.Fatalf("UpsertManagedGroup: %v", err)
	}
	if err := s.UpsertUntrackedGroupMember(ctx, -100500, 1001, "join", "member", now.Add(-100*24*time.Hour)); err != nil {
		t.Fatalf("seed old untracked: %v", err)
	}
	if err := s.UpsertUntrackedGroupMember(ctx, -100500, 1002, "join", "member", now.Add(-2*24*time.Hour)); err != nil {
		t.Fatalf("seed recent untracked: %v", err)
	}

	// 2. Seed consent records:
	// - 2001: old orphan (should be purged)
	// - 2002: recent orphan (should be kept)
	// - 2003: old consent with linked viewer identity (should be kept)
	// - 2004: old consent with owned creator (should be kept)
	for _, rec := range []core.ConsentRecord{
		{TelegramUserID: 2001, Language: "en", PolicyVersion: "v1", GrantedAt: now.Add(-40 * 24 * time.Hour)},
		{TelegramUserID: 2002, Language: "en", PolicyVersion: "v1", GrantedAt: now.Add(-5 * 24 * time.Hour)},
		{TelegramUserID: 2003, Language: "en", PolicyVersion: "v1", GrantedAt: now.Add(-40 * 24 * time.Hour)},
		{TelegramUserID: 2004, Language: "en", PolicyVersion: "v1", GrantedAt: now.Add(-40 * 24 * time.Hour)},
	} {
		if err := s.SaveConsentRecord(ctx, rec); err != nil {
			t.Fatalf("SaveConsentRecord(%d): %v", rec.TelegramUserID, err)
		}
	}
	if _, err := s.SaveUserIdentityOnly(ctx, 2003, "tw-2003", "viewer2003", "Viewer2003", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly: %v", err)
	}
	if err := s.UpsertCreator(ctx, core.Creator{
		ID:                "c-active",
		TwitchLogin:       "creator2004",
		TwitchDisplayName: "Creator2004",
		OwnerTelegramID:   2004,
	}); err != nil {
		t.Fatalf("UpsertCreator: %v", err)
	}

	// 3. Seed receipt index entries:
	// - User 3001: 1 live receipt + 1 stale reference
	// - User 3002: 1 stale reference only (set should disappear completely)
	if err := s.SavePrivacyReceipt(ctx, core.PrivacyReceipt{
		ID:             "live-1",
		TelegramUserID: 3001,
		Kind:           "export",
		RequestedAt:    now,
		CompletedAt:    now,
	}, 24*time.Hour); err != nil {
		t.Fatalf("SavePrivacyReceipt: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyPrivacyReceipts(3001), "expired-1").Err(); err != nil {
		t.Fatalf("seed stale receipt ref 3001: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyPrivacyReceipts(3002), "expired-2").Err(); err != nil {
		t.Fatalf("seed stale receipt ref 3002: %v", err)
	}

	counts, err := s.PurgeExpiredPrivacyData(ctx, 90*24*time.Hour, 30*24*time.Hour)
	if err != nil {
		t.Fatalf("PurgeExpiredPrivacyData() error = %v", err)
	}
	if counts.UntrackedMembers != 1 || counts.OrphanedConsents != 1 || counts.StaleReceiptRefs != 2 {
		t.Fatalf("counts = %+v, want {UntrackedMembers:1 OrphanedConsents:1 StaleReceiptRefs:2}", counts)
	}

	// Verify consent outcomes.
	if _, ok, _ := s.ConsentRecord(ctx, 2001); ok {
		t.Error("old orphan consent 2001 still exists, want deleted")
	}
	for _, keepUID := range []int64{2002, 2003, 2004} {
		if _, ok, _ := s.ConsentRecord(ctx, keepUID); !ok {
			t.Errorf("consent %d deleted unexpectedly", keepUID)
		}
	}

	// Verify receipt index outcomes.
	refs3001, err := s.rdb.SMembers(ctx, keyPrivacyReceipts(3001)).Result()
	if err != nil || len(refs3001) != 1 || refs3001[0] != "live-1" {
		t.Fatalf("receipts(3001) = (%v, %v), want [live-1]", refs3001, err)
	}
	exists3002, err := s.rdb.Exists(ctx, keyPrivacyReceipts(3002)).Result()
	if err != nil || exists3002 != 0 {
		t.Fatalf("Exists(receipts 3002) = (%d, %v), want (0, nil)", exists3002, err)
	}
}
