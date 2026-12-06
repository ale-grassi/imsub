package redis

import (
	"strconv"
	"testing"
	"time"

	"imsub/internal/core"
)

func TestMigrateManagedGroupMovesGroupAndAllIndices(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	oldChatID := int64(-42)
	newChatID := int64(-1000000000042)
	now := time.Date(2026, 3, 11, 10, 0, 0, 0, time.UTC)

	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{
		ChatID:                       oldChatID,
		CreatorID:                    "creator-1",
		GroupName:                    "Basic VIP",
		Language:                     "it",
		Policy:                       core.GroupPolicyGraceWeek,
		MemberTagSyncEnabled:         true,
		SubscriptionEndGraceOverride: core.SubscriptionEndGrace48h,
		RegisteredAt:                 now,
	}); err != nil {
		t.Fatalf("UpsertManagedGroup() error = %v", err)
	}
	if err := s.AddTrackedGroupMember(ctx, oldChatID, 200, "join_approval", now); err != nil {
		t.Fatalf("AddTrackedGroupMember() error = %v", err)
	}
	if err := s.UpsertUntrackedGroupMember(ctx, oldChatID, 300, "chat_member", "member", now); err != nil {
		t.Fatalf("UpsertUntrackedGroupMember() error = %v", err)
	}
	if err := s.UpsertManagedMemberTag(ctx, core.ManagedMemberTag{
		ChatID:         oldChatID,
		TelegramUserID: 200,
		Tag:            "BobSub",
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("UpsertManagedMemberTag() error = %v", err)
	}

	// Warm caches before migration to verify invalidation.
	if _, err := s.ListManagedGroups(ctx); err != nil {
		t.Fatalf("ListManagedGroups() error = %v", err)
	}

	migrated, ok, err := s.MigrateManagedGroup(ctx, oldChatID, newChatID)
	if err != nil {
		t.Fatalf("MigrateManagedGroup() error = %v", err)
	}
	if !ok {
		t.Fatal("MigrateManagedGroup() ok = false, want true")
	}
	if migrated.ChatID != newChatID || migrated.CreatorID != "creator-1" || migrated.Policy != core.GroupPolicyGraceWeek || migrated.Language != "it" || !migrated.MemberTagSyncEnabled || migrated.SubscriptionEndGraceOverride != core.SubscriptionEndGrace48h {
		t.Fatalf("migrated group = %+v, unexpected fields", migrated)
	}

	if _, found, err := s.ManagedGroupByChatID(ctx, oldChatID); err != nil || found {
		t.Fatalf("old chat still managed: found=%v err=%v", found, err)
	}
	got, found, err := s.ManagedGroupByChatID(ctx, newChatID)
	if err != nil || !found || got.ChatID != newChatID || got.SubscriptionEndGraceOverride != core.SubscriptionEndGrace48h {
		t.Fatalf("new chat lookup = (%+v, %v, %v), want found with 48h grace override", got, found, err)
	}

	tracked, err := s.IsTrackedGroupMember(ctx, newChatID, 200)
	if err != nil || !tracked {
		t.Fatalf("new chat tracked(200) = (%v, %v), want true", tracked, err)
	}
	oldTracked, err := s.IsTrackedGroupMember(ctx, oldChatID, 200)
	if err != nil || oldTracked {
		t.Fatalf("old chat tracked(200) = (%v, %v), want false", oldTracked, err)
	}

	userGroups, err := s.ListTrackedGroupIDsForUser(ctx, 200)
	if err != nil || len(userGroups) != 1 || userGroups[0] != newChatID {
		t.Fatalf("ListTrackedGroupIDsForUser(200) = (%v, %v), want [%d]", userGroups, err, newChatID)
	}

	untracked, err := s.ListUntrackedGroupMembers(ctx, newChatID)
	if err != nil || len(untracked) != 1 || untracked[0].TelegramUserID != 300 || untracked[0].ChatID != newChatID {
		t.Fatalf("ListUntrackedGroupMembers(new) = (%+v, %v), want user 300 with chat_id=%d", untracked, err, newChatID)
	}
	rawMetaChatID, err := s.rdb.HGet(ctx, keyTrackedGroupMemberMeta(newChatID, 300), "group_chat_id").Result()
	if err != nil || rawMetaChatID != strconv.FormatInt(newChatID, 10) {
		t.Fatalf("migrated meta group_chat_id = (%q, %v), want %d", rawMetaChatID, err, newChatID)
	}

	tags, err := s.ListManagedMemberTags(ctx, newChatID)
	if err != nil || len(tags) != 1 || tags[0].TelegramUserID != 200 || tags[0].Tag != "BobSub" || tags[0].ChatID != newChatID {
		t.Fatalf("ListManagedMemberTags(new) = (%+v, %v), want BobSub for 200 with chat_id=%d", tags, err, newChatID)
	}
	rawTagChatID, err := s.rdb.HGet(ctx, keyManagedMemberTag(newChatID, 200), "chat_id").Result()
	if err != nil || rawTagChatID != strconv.FormatInt(newChatID, 10) {
		t.Fatalf("migrated tag chat_id = (%q, %v), want %d", rawTagChatID, err, newChatID)
	}

	// Second call (e.g. paired migrate_from_chat_id) must be an idempotent no-op.
	if _, ok, err := s.MigrateManagedGroup(ctx, oldChatID, newChatID); err != nil || ok {
		t.Fatalf("second MigrateManagedGroup() = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
}
