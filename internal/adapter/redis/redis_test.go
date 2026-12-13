package redis

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("failed to start miniredis: %v", err)
	}
	t.Cleanup(mr.Close)

	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	logger := slog.New(slog.DiscardHandler)
	store := &Store{rdb: client, logger: logger}
	client.AddHook(redisCommandMetricsHook{store: store})
	client.AddHook(backupTrackingHook{store: store})
	return store
}

func TestRemoveUserCreatorByTwitchRemovesTrackedGroupMembership(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if _, err := s.SaveUserIdentityOnly(ctx, 7, "tw-7", "login7", "Login7", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 111, CreatorID: "creator-1", GroupName: "VIP"}); err != nil {
		t.Fatalf("UpsertManagedGroup failed: %v", err)
	}
	if err := s.AddTrackedGroupMember(ctx, 111, 7, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember failed: %v", err)
	}

	telegramUserID, found, err := s.RemoveUserCreatorByTwitch(ctx, "tw-7", "creator-1")
	if err != nil {
		t.Fatalf("RemoveUserCreatorByTwitch failed: %v", err)
	}
	if !found || telegramUserID != 7 {
		t.Fatalf("RemoveUserCreatorByTwitch = (%d, %t), want (7, true)", telegramUserID, found)
	}

	tracked, err := s.IsTrackedGroupMember(ctx, 111, 7)
	if err != nil {
		t.Fatalf("IsTrackedGroupMember failed: %v", err)
	}
	if tracked {
		t.Fatal("expected tracked group membership to be removed")
	}
}

func TestListTrackedGroupIDsForUserRoundTrip(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.AddTrackedGroupMember(ctx, 222, 42, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember 222 failed: %v", err)
	}
	if err := s.AddTrackedGroupMember(ctx, 111, 42, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember 111 failed: %v", err)
	}

	got, err := s.ListTrackedGroupIDsForUser(ctx, 42)
	if err != nil {
		t.Fatalf("ListTrackedGroupIDsForUser failed: %v", err)
	}
	slices.Sort(got)
	want := []int64{111, 222}
	if !slices.Equal(got, want) {
		t.Fatalf("unexpected tracked groups: got %v want %v", got, want)
	}
}

func TestCountTrackedGroupMembers(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.AddTrackedGroupMember(ctx, 111, 7, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember(7) failed: %v", err)
	}
	if err := s.AddTrackedGroupMember(ctx, 111, 8, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember(8) failed: %v", err)
	}

	count, err := s.CountTrackedGroupMembers(ctx, 111)
	if err != nil {
		t.Fatalf("CountTrackedGroupMembers failed: %v", err)
	}
	if count != 2 {
		t.Fatalf("CountTrackedGroupMembers = %d, want 2", count)
	}
}

func TestProductMetricsSnapshotCounts(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)

	if _, err := s.SaveUserIdentityOnly(ctx, 7, "tw-7", "viewer7", "Viewer7", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly(7) failed: %v", err)
	}
	if _, err := s.SaveUserIdentityOnly(ctx, 8, "tw-8", "viewer8", "Viewer8", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly(8) failed: %v", err)
	}
	if err := s.UpsertCreator(ctx, core.Creator{ID: "creator-1", OwnerTelegramID: 42, TwitchLogin: "creator1", UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertCreator failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 1001, CreatorID: "creator-1", GroupName: "VIP"}); err != nil {
		t.Fatalf("UpsertManagedGroup failed: %v", err)
	}
	if err := s.TrackTelegramActiveUser(ctx, 7, now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("TrackTelegramActiveUser(7) failed: %v", err)
	}
	if err := s.TrackTelegramActiveUser(ctx, 8, now.Add(-26*time.Hour)); err != nil {
		t.Fatalf("TrackTelegramActiveUser(8) failed: %v", err)
	}

	dau, err := s.CountTelegramActiveUsersSince(ctx, now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("CountTelegramActiveUsersSince failed: %v", err)
	}
	if dau != 1 {
		t.Fatalf("CountTelegramActiveUsersSince = %d, want 1", dau)
	}

	viewers, err := s.CountLinkedViewerAccounts(ctx)
	if err != nil {
		t.Fatalf("CountLinkedViewerAccounts failed: %v", err)
	}
	if viewers != 2 {
		t.Fatalf("CountLinkedViewerAccounts = %d, want 2", viewers)
	}

	creators, err := s.CountLinkedCreatorAccounts(ctx)
	if err != nil {
		t.Fatalf("CountLinkedCreatorAccounts failed: %v", err)
	}
	if creators != 1 {
		t.Fatalf("CountLinkedCreatorAccounts = %d, want 1", creators)
	}

	groups, err := s.CountManagedGroups(ctx)
	if err != nil {
		t.Fatalf("CountManagedGroups failed: %v", err)
	}
	if groups != 1 {
		t.Fatalf("CountManagedGroups = %d, want 1", groups)
	}
}

func TestDeleteAllUserDataRemovesTrackedGroupLinks(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.rdb.HSet(ctx, keyUserIdentity(42), map[string]any{
		"twitch_user_id": "tw-42",
		"twitch_login":   "login42",
		"language":       "en",
		"verified_at":    "2026-01-01T00:00:00Z",
	}).Err(); err != nil {
		t.Fatalf("seed user identity failed: %v", err)
	}
	if err := s.rdb.Set(ctx, keyTwitchToTelegram("tw-42"), "42", 0).Err(); err != nil {
		t.Fatalf("seed twitch mapping failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyUsersSet(), "42").Err(); err != nil {
		t.Fatalf("seed users set failed: %v", err)
	}
	if err := s.UpsertCreator(ctx, core.Creator{ID: "creator-42", TwitchLogin: "creator42", OwnerTelegramID: 42}); err != nil {
		t.Fatalf("seed creator failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 501, CreatorID: "creator-42", GroupName: "Group 501"}); err != nil {
		t.Fatalf("seed managed group failed: %v", err)
	}
	if err := s.UpsertUntrackedGroupMember(ctx, 500, 42, "test", "member", time.Now().UTC()); err != nil {
		t.Fatalf("seed untracked before promote failed: %v", err)
	}
	if err := s.AddTrackedGroupMember(ctx, 500, 42, "test", time.Now().UTC()); err != nil {
		t.Fatalf("seed tracked group failed: %v", err)
	}
	if err := s.UpsertUntrackedGroupMember(ctx, 501, 42, "test", "member", time.Now().UTC()); err != nil {
		t.Fatalf("seed untracked group failed: %v", err)
	}
	metaKey := keyTrackedGroupMemberMeta(500, 42)
	untrackedMetaKey := keyTrackedGroupMemberMeta(501, 42)
	if exists, err := s.rdb.Exists(ctx, metaKey).Result(); err != nil || exists != 0 {
		t.Fatalf("tracked member meta key should be deleted on AddTrackedGroupMember, exists=%d err=%v", exists, err)
	}
	if isUntracked, err := s.rdb.SIsMember(ctx, keyUntrackedGroupMembers(500), "42").Result(); err != nil || isUntracked {
		t.Fatalf("promoted user should be cleared from untracked set, member=%t err=%v", isUntracked, err)
	}
	if exists, err := s.rdb.Exists(ctx, untrackedMetaKey).Result(); err != nil || exists != 1 {
		t.Fatalf("untracked member meta key should exist before delete, exists=%d err=%v", exists, err)
	}

	if err := s.DeleteAllUserData(ctx, 42); err != nil {
		t.Fatalf("DeleteAllUserData failed: %v", err)
	}

	if exists, err := s.rdb.Exists(ctx, keyUserIdentity(42)).Result(); err != nil || exists != 0 {
		t.Fatalf("identity key should be deleted, exists=%d err=%v", exists, err)
	}
	if exists, err := s.rdb.Exists(ctx, keyTwitchToTelegram("tw-42")).Result(); err != nil || exists != 0 {
		t.Fatalf("twitch mapping should be deleted, exists=%d err=%v", exists, err)
	}
	if groups, _ := s.rdb.SMembers(ctx, keyUserTrackedGroups(42)).Result(); len(groups) != 0 {
		t.Fatalf("tracked groups reverse index should be empty, got %v", groups)
	}
	if members, _ := s.rdb.SMembers(ctx, keyTrackedGroupMembers(500)).Result(); slices.Contains(members, "42") {
		t.Fatalf("tracked group members should not contain 42, got %v", members)
	}
	if exists, err := s.rdb.Exists(ctx, metaKey).Result(); err != nil || exists != 0 {
		t.Fatalf("tracked member meta key should be deleted, exists=%d err=%v", exists, err)
	}
	if members, _ := s.rdb.SMembers(ctx, keyUntrackedGroupMembers(501)).Result(); slices.Contains(members, "42") {
		t.Fatalf("untracked group members should not contain 42, got %v", members)
	}
	if exists, err := s.rdb.Exists(ctx, untrackedMetaKey).Result(); err != nil || exists != 0 {
		t.Fatalf("untracked member meta key should be deleted, exists=%d err=%v", exists, err)
	}
}

func TestRemoveMembershipCleanupDeletesMetaKey(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.AddTrackedGroupMember(ctx, 111, 7, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember failed: %v", err)
	}
	trackedMetaKey := keyTrackedGroupMemberMeta(111, 7)
	if err := s.RemoveTrackedGroupMember(ctx, 111, 7); err != nil {
		t.Fatalf("RemoveTrackedGroupMember failed: %v", err)
	}
	if exists, err := s.rdb.Exists(ctx, trackedMetaKey).Result(); err != nil || exists != 0 {
		t.Fatalf("tracked meta key should be deleted, exists=%d err=%v", exists, err)
	}

	if err := s.UpsertUntrackedGroupMember(ctx, 222, 8, "test", "member", time.Now().UTC()); err != nil {
		t.Fatalf("UpsertUntrackedGroupMember failed: %v", err)
	}
	untrackedMetaKey := keyTrackedGroupMemberMeta(222, 8)
	if err := s.RemoveUntrackedGroupMember(ctx, 222, 8); err != nil {
		t.Fatalf("RemoveUntrackedGroupMember failed: %v", err)
	}
	if exists, err := s.rdb.Exists(ctx, untrackedMetaKey).Result(); err != nil || exists != 0 {
		t.Fatalf("untracked meta key should be deleted, exists=%d err=%v", exists, err)
	}
}

func TestRepairTrackedGroupReverseIndex(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "c1", OwnerTelegramID: 900}); err != nil {
		t.Fatalf("UpsertCreator c1 failed: %v", err)
	}
	if err := s.UpsertCreator(ctx, core.Creator{ID: "c2", TwitchLogin: "c2", OwnerTelegramID: 901}); err != nil {
		t.Fatalf("UpsertCreator c2 failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 501, CreatorID: "c1", GroupName: "A"}); err != nil {
		t.Fatalf("UpsertManagedGroup 501 failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 502, CreatorID: "c2", GroupName: "B"}); err != nil {
		t.Fatalf("UpsertManagedGroup 502 failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyUsersSet(), "100", "101").Err(); err != nil {
		t.Fatalf("seed users set failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyTrackedGroupMembers(501), "100", "101").Err(); err != nil {
		t.Fatalf("seed group 501 members failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyTrackedGroupMembers(502), "100").Err(); err != nil {
		t.Fatalf("seed group 502 members failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyUserTrackedGroups(100), "502", "999").Err(); err != nil {
		t.Fatalf("seed user 100 tracked groups failed: %v", err)
	}

	indexUsers, repairedUsers, missingLinks, staleLinks, err := s.RepairTrackedGroupReverseIndex(ctx)
	if err != nil {
		t.Fatalf("RepairTrackedGroupReverseIndex failed: %v", err)
	}
	if indexUsers != 2 || repairedUsers != 2 || missingLinks != 2 || staleLinks != 1 {
		t.Fatalf("unexpected repair stats: users=%d repaired=%d missing=%d stale=%d", indexUsers, repairedUsers, missingLinks, staleLinks)
	}

	user100, _ := s.rdb.SMembers(ctx, keyUserTrackedGroups(100)).Result()
	slices.Sort(user100)
	if !slices.Equal(user100, []string{"501", "502"}) {
		t.Fatalf("unexpected user100 tracked groups: %v", user100)
	}
	user101, _ := s.rdb.SMembers(ctx, keyUserTrackedGroups(101)).Result()
	slices.Sort(user101)
	if !slices.Equal(user101, []string{"501"}) {
		t.Fatalf("unexpected user101 tracked groups: %v", user101)
	}
}

func TestRepairTrackedGroupReverseIndexAvoidsPerGroupMembershipChecks(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "c1", OwnerTelegramID: 900}); err != nil {
		t.Fatalf("UpsertCreator c1 failed: %v", err)
	}
	if err := s.UpsertCreator(ctx, core.Creator{ID: "c2", TwitchLogin: "c2", OwnerTelegramID: 901}); err != nil {
		t.Fatalf("UpsertCreator c2 failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 501, CreatorID: "c1", GroupName: "A"}); err != nil {
		t.Fatalf("UpsertManagedGroup 501 failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 502, CreatorID: "c2", GroupName: "B"}); err != nil {
		t.Fatalf("UpsertManagedGroup 502 failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyUsersSet(), "100", "101").Err(); err != nil {
		t.Fatalf("seed users set failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyTrackedGroupMembers(501), "100", "101").Err(); err != nil {
		t.Fatalf("seed group 501 members failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyTrackedGroupMembers(502), "100").Err(); err != nil {
		t.Fatalf("seed group 502 members failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyUserTrackedGroups(100), "501", "502").Err(); err != nil {
		t.Fatalf("seed user 100 tracked groups failed: %v", err)
	}
	if err := s.rdb.SAdd(ctx, keyUserTrackedGroups(101), "501").Err(); err != nil {
		t.Fatalf("seed user 101 tracked groups failed: %v", err)
	}

	observer := &redisCommandObserverStub{}
	s.SetCommandObserver(observer)
	ctx = events.WithBackgroundJobContext(ctx, "integrity_audit", "test-run")

	indexUsers, repairedUsers, missingLinks, staleLinks, err := s.RepairTrackedGroupReverseIndex(ctx)
	if err != nil {
		t.Fatalf("RepairTrackedGroupReverseIndex failed: %v", err)
	}
	if indexUsers != 2 || repairedUsers != 0 || missingLinks != 0 || staleLinks != 0 {
		t.Fatalf("unexpected repair stats: users=%d repaired=%d missing=%d stale=%d", indexUsers, repairedUsers, missingLinks, staleLinks)
	}

	for _, obs := range observer.observed {
		if obs.job != "integrity_audit" {
			continue
		}
		if obs.command == "sismember" {
			t.Fatal("integrity audit should not issue per-group SISMEMBER checks")
		}
		if obs.command == redisCommandSAdd {
			t.Fatal("clean integrity audit should not write temporary or repair SADD commands")
		}
	}
}

func TestListActiveCreatorGroups(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{ID: "c2", TwitchLogin: "beta", OwnerTelegramID: 902}); err != nil {
		t.Fatalf("UpsertCreator c2 failed: %v", err)
	}
	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "alpha", OwnerTelegramID: 901}); err != nil {
		t.Fatalf("UpsertCreator c1 failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 501, CreatorID: "c1", GroupName: "A"}); err != nil {
		t.Fatalf("UpsertManagedGroup 501 failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 502, CreatorID: "c1", GroupName: "B"}); err != nil {
		t.Fatalf("UpsertManagedGroup 502 failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 601, CreatorID: "c2", GroupName: "C"}); err != nil {
		t.Fatalf("UpsertManagedGroup 601 failed: %v", err)
	}

	got, err := s.ListActiveCreatorGroups(ctx)
	if err != nil {
		t.Fatalf("ListActiveCreatorGroups failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len(ListActiveCreatorGroups()) = %d, want 2", len(got))
	}
	if got[0].Creator.ID != "c1" || got[1].Creator.ID != "c2" {
		t.Fatalf("creator order = [%s %s], want [c1 c2]", got[0].Creator.ID, got[1].Creator.ID)
	}
	if len(got[0].Groups) != 2 || len(got[1].Groups) != 1 {
		t.Fatalf("group counts = [%d %d], want [2 1]", len(got[0].Groups), len(got[1].Groups))
	}
}

func TestDeleteCreatorData(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "c1", OwnerTelegramID: 900}); err != nil {
		t.Fatalf("UpsertCreator c1 failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 111, CreatorID: "c1", GroupName: "g-111"}); err != nil {
		t.Fatalf("UpsertManagedGroup c1 failed: %v", err)
	}

	count, names, err := s.DeleteCreatorData(ctx, 900)
	if err != nil {
		t.Fatalf("DeleteCreatorData failed: %v", err)
	}
	if count != 1 || !slices.Contains(names, "c1") {
		t.Fatalf("unexpected delete result: count=%d names=%v", count, names)
	}

	_, ok, err := s.Creator(ctx, "c1")
	if err != nil {
		t.Fatalf("Creator after delete failed: %v", err)
	}
	if ok {
		t.Fatal("expected creator to be deleted")
	}
}

func TestUpsertCreatorClearsZeroTimestampFields(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	authAt := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	syncAt := authAt.Add(5 * time.Minute)
	noticeAt := authAt.Add(10 * time.Minute)
	if err := s.UpsertCreator(ctx, core.Creator{
		ID:              "c1",
		TwitchLogin:     "c1",
		OwnerTelegramID: 900,
		AuthStatus:      core.CreatorAuthReconnectRequired,
		AuthErrorCode:   "token_refresh_failed",
		AuthStatusAt:    authAt,
		LastSyncAt:      syncAt,
		LastNoticeAt:    noticeAt,
	}); err != nil {
		t.Fatalf("UpsertCreator seeded timestamps failed: %v", err)
	}

	if err := s.UpsertCreator(ctx, core.Creator{
		ID:              "c1",
		TwitchLogin:     "c1",
		OwnerTelegramID: 900,
		AuthStatus:      core.CreatorAuthHealthy,
	}); err != nil {
		t.Fatalf("UpsertCreator clear timestamps failed: %v", err)
	}

	got, ok, err := s.Creator(ctx, "c1")
	if err != nil {
		t.Fatalf("Creator(c1) failed: %v", err)
	}
	if !ok {
		t.Fatal("Creator(c1) not found, want found")
	}
	if !got.AuthStatusAt.IsZero() {
		t.Fatalf("Creator(c1).AuthStatusAt = %v, want zero", got.AuthStatusAt)
	}
	if !got.LastSyncAt.IsZero() {
		t.Fatalf("Creator(c1).LastSyncAt = %v, want zero", got.LastSyncAt)
	}
	if !got.LastNoticeAt.IsZero() {
		t.Fatalf("Creator(c1).LastNoticeAt = %v, want zero", got.LastNoticeAt)
	}

	vals, err := s.rdb.HGetAll(ctx, keyCreator("c1")).Result()
	if err != nil {
		t.Fatalf("HGetAll(c1) failed: %v", err)
	}
	for _, field := range []string{"auth_status_changed_at", "last_subscriber_sync_at", "last_reconnect_notice_at"} {
		if _, ok := vals[field]; ok {
			t.Fatalf("persisted creator field %q still present after clear", field)
		}
	}
}

func TestCreatorLogsInvalidOptionalTimestampFields(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	var logBuf strings.Builder
	s.logger = slog.New(slog.NewTextHandler(&logBuf, nil))

	if err := s.rdb.HSet(ctx, keyCreator("c1"), map[string]any{
		"id":                       "c1",
		"twitch_login":             "c1",
		"owner_telegram_id":        "900",
		"updated_at":               "2026-03-07T12:00:00Z",
		"auth_status_changed_at":   "not-a-time",
		"last_subscriber_sync_at":  "also-not-a-time",
		"last_reconnect_notice_at": "still-not-a-time",
	}).Err(); err != nil {
		t.Fatalf("seed creator hash failed: %v", err)
	}

	got, ok, err := s.Creator(ctx, "c1")
	if err != nil {
		t.Fatalf("Creator(c1) failed: %v", err)
	}
	if !ok {
		t.Fatal("Creator(c1) not found, want found")
	}
	if !got.AuthStatusAt.IsZero() || !got.LastSyncAt.IsZero() || !got.LastNoticeAt.IsZero() {
		t.Fatalf("Creator(c1) optional timestamps = %+v, want zero values", got)
	}

	logOutput := logBuf.String()
	for _, field := range []string{"auth_status_changed_at", "last_subscriber_sync_at", "last_reconnect_notice_at"} {
		if !strings.Contains(logOutput, field) {
			t.Fatalf("log output %q does not mention invalid field %q", logOutput, field)
		}
	}
}

func TestCreatorRoundTripPersistsBlocklistFields(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	banSyncAt := time.Date(2026, 3, 8, 11, 30, 0, 0, time.UTC)
	if err := s.UpsertCreator(ctx, core.Creator{
		ID:                   "c1",
		TwitchLogin:          "creator",
		OwnerTelegramID:      900,
		GrantedScopes:        []string{core.ScopeChannelReadSubscriptions, core.ScopeModerationRead},
		BlocklistSyncEnabled: true,
		LastBanSyncAt:        banSyncAt,
	}); err != nil {
		t.Fatalf("UpsertCreator failed: %v", err)
	}

	got, ok, err := s.Creator(ctx, "c1")
	if err != nil {
		t.Fatalf("Creator(c1) failed: %v", err)
	}
	if !ok {
		t.Fatal("Creator(c1) not found, want found")
	}
	if !slices.Equal(got.GrantedScopes, []string{core.ScopeChannelReadSubscriptions, core.ScopeModerationRead}) {
		t.Fatalf("Creator(c1).GrantedScopes = %v, want both creator scopes", got.GrantedScopes)
	}
	if !got.BlocklistSyncEnabled {
		t.Fatal("Creator(c1).BlocklistSyncEnabled = false, want true")
	}
	if !got.LastBanSyncAt.Equal(banSyncAt) {
		t.Fatalf("Creator(c1).LastBanSyncAt = %v, want %v", got.LastBanSyncAt, banSyncAt)
	}
}

func TestCreatorBlocklistCacheHelpers(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	ok, err := s.IsCreatorBlocked(ctx, "c1", "tw-1")
	if err != nil {
		t.Fatalf("IsCreatorBlocked initial failed: %v", err)
	}
	if ok {
		t.Fatal("expected initial creator blocklist lookup to be false")
	}

	if err := s.AddCreatorBlockedUser(ctx, "c1", "tw-1"); err != nil {
		t.Fatalf("AddCreatorBlockedUser failed: %v", err)
	}
	ok, err = s.IsCreatorBlocked(ctx, "c1", "tw-1")
	if err != nil {
		t.Fatalf("IsCreatorBlocked after add failed: %v", err)
	}
	if !ok {
		t.Fatal("expected added blocked user to be present")
	}

	if err := s.RemoveCreatorBlockedUser(ctx, "c1", "tw-1"); err != nil {
		t.Fatalf("RemoveCreatorBlockedUser failed: %v", err)
	}
	ok, err = s.IsCreatorBlocked(ctx, "c1", "tw-1")
	if err != nil {
		t.Fatalf("IsCreatorBlocked after remove failed: %v", err)
	}
	if ok {
		t.Fatal("expected removed blocked user to be absent")
	}

	count, err := s.CreatorBlockedUserCount(ctx, "c1")
	if err != nil {
		t.Fatalf("CreatorBlockedUserCount failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("CreatorBlockedUserCount after remove = %d, want 0", count)
	}

	if err := s.AddCreatorBlockedUser(ctx, "c1", "tw-2"); err != nil {
		t.Fatalf("AddCreatorBlockedUser tw-2 failed: %v", err)
	}
	count, err = s.CreatorBlockedUserCount(ctx, "c1")
	if err != nil {
		t.Fatalf("CreatorBlockedUserCount after add failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("CreatorBlockedUserCount after add = %d, want 1", count)
	}
}

func TestCreatorBlocklistDumpFinalizeReplacesPreviousCache(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.AddCreatorBlockedUser(ctx, "c1", "stale"); err != nil {
		t.Fatalf("seed AddCreatorBlockedUser failed: %v", err)
	}

	tmpKey := s.NewCreatorBlocklistDumpKey("c1")
	if err := s.AddToCreatorBlocklistDump(ctx, tmpKey, []string{"tw-1", "tw-2"}); err != nil {
		t.Fatalf("AddToCreatorBlocklistDump failed: %v", err)
	}
	if err := s.FinalizeCreatorBlocklistDump(ctx, "c1", tmpKey, true); err != nil {
		t.Fatalf("FinalizeCreatorBlocklistDump failed: %v", err)
	}

	members, err := s.rdb.SMembers(ctx, keyCreatorBlockedUsers("c1")).Result()
	if err != nil {
		t.Fatalf("SMembers blocklist failed: %v", err)
	}
	slices.Sort(members)
	if !slices.Equal(members, []string{"tw-1", "tw-2"}) {
		t.Fatalf("creator blocklist members = %v, want [tw-1 tw-2]", members)
	}

	if err := s.FinalizeCreatorBlocklistDump(ctx, "c1", s.NewCreatorBlocklistDumpKey("c1"), false); err != nil {
		t.Fatalf("FinalizeCreatorBlocklistDump empty failed: %v", err)
	}
	members, err = s.rdb.SMembers(ctx, keyCreatorBlockedUsers("c1")).Result()
	if err != nil {
		t.Fatalf("SMembers blocklist after empty finalize failed: %v", err)
	}
	if len(members) != 0 {
		t.Fatalf("creator blocklist members after empty finalize = %v, want empty", members)
	}
}

func TestOAuthStateRoundTrip(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	payload := core.OAuthStatePayload{
		Mode:            core.OAuthModeViewer,
		TelegramUserID:  77,
		Language:        "en",
		PromptMessageID: 12,
	}

	if err := s.SaveOAuthState(ctx, "test-state", payload, 10*time.Minute); err != nil {
		t.Fatalf("SaveOAuthState failed: %v", err)
	}

	raw, err := s.rdb.Get(ctx, keyOAuthState("test-state")).Result()
	if err != nil {
		t.Fatalf("load oauth state failed: %v", err)
	}
	if raw == "" || !strings.Contains(raw, `"mode":"viewer"`) {
		t.Fatalf("unexpected persisted oauth payload: %q", raw)
	}

	got, err := s.DeleteOAuthState(ctx, "test-state")
	if err != nil {
		t.Fatalf("DeleteOAuthState failed: %v", err)
	}
	if got.Mode != core.OAuthModeViewer || got.TelegramUserID != 77 {
		t.Fatalf("unexpected payload: %+v", got)
	}

	_, err = s.rdb.Get(ctx, keyOAuthState("test-state")).Result()
	if err == nil {
		t.Fatal("expected state to be deleted after GetDel")
	}
}

func TestEnsureSchema(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("first EnsureSchema failed: %v", err)
	}

	if err := s.EnsureSchema(ctx); err != nil {
		t.Fatalf("second EnsureSchema failed: %v", err)
	}
}

func TestMarkEventProcessed(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	dup, err := s.EventProcessed(ctx, "msg-1")
	if err != nil {
		t.Fatalf("EventProcessed before mark failed: %v", err)
	}
	if dup {
		t.Fatal("expected unmarked event to not be duplicate")
	}

	dup, err = s.MarkEventProcessed(ctx, "msg-1", time.Hour)
	if err != nil {
		t.Fatalf("first MarkEventProcessed failed: %v", err)
	}
	if dup {
		t.Fatal("expected first call to not be duplicate")
	}

	dup, err = s.EventProcessed(ctx, "msg-1")
	if err != nil {
		t.Fatalf("EventProcessed after mark failed: %v", err)
	}
	if !dup {
		t.Fatal("expected marked event to be duplicate")
	}

	dup, err = s.MarkEventProcessed(ctx, "msg-1", time.Hour)
	if err != nil {
		t.Fatalf("second MarkEventProcessed failed: %v", err)
	}
	if !dup {
		t.Fatal("expected second call to be duplicate")
	}
}

func TestSubscriberCache(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.AddCreatorSubscriber(ctx, "c1", "tw-1"); err != nil {
		t.Fatalf("AddCreatorSubscriber failed: %v", err)
	}

	ok, err := s.IsCreatorSubscriber(ctx, "c1", "tw-1")
	if err != nil {
		t.Fatalf("IsCreatorSubscriber failed: %v", err)
	}
	if !ok {
		t.Fatal("expected subscriber to be present")
	}

	count, err := s.CreatorSubscriberCount(ctx, "c1")
	if err != nil {
		t.Fatalf("CreatorSubscriberCount failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected count 1, got %d", count)
	}

	if err := s.RemoveCreatorSubscriber(ctx, "c1", "tw-1"); err != nil {
		t.Fatalf("RemoveCreatorSubscriber failed: %v", err)
	}

	ok, err = s.IsCreatorSubscriber(ctx, "c1", "tw-1")
	if err != nil {
		t.Fatalf("IsCreatorSubscriber after remove failed: %v", err)
	}
	if ok {
		t.Fatal("expected subscriber to be absent after removal")
	}
}

type fakeRedisError string

func (e fakeRedisError) Error() string { return string(e) }

func (e fakeRedisError) RedisError() {}

func TestIsDifferentTwitchLinkError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "non redis error", err: context.DeadlineExceeded, want: false},
		{name: "redis exact code", err: fakeRedisError("DIFFERENT_TWITCH"), want: true},
		{name: "redis err prefix", err: fakeRedisError("ERR DIFFERENT_TWITCH"), want: true},
		{name: "redis other code", err: fakeRedisError("ERR SOME_OTHER"), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := isDifferentTwitchLinkError(tc.err)
			if got != tc.want {
				t.Fatalf("unexpected result: got=%v want=%v", got, tc.want)
			}
		})
	}
}

func TestBatchBlocklistAndMembershipHelpers(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if _, err := s.SaveUserIdentityOnly(ctx, 101, "tw-1", "u1", "U1", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly(101) error = %v", err)
	}
	if _, err := s.SaveUserIdentityOnly(ctx, 102, "tw-2", "u2", "U2", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly(102) error = %v", err)
	}

	resolved, err := s.ResolveTelegramUserIDsByTwitch(ctx, []string{"tw-1", "tw-missing", "tw-2"})
	if err != nil {
		t.Fatalf("ResolveTelegramUserIDsByTwitch() error = %v", err)
	}
	if len(resolved) != 2 || resolved["tw-1"] != 101 || resolved["tw-2"] != 102 {
		t.Fatalf("resolved = %v, want {tw-1:101, tw-2:102}", resolved)
	}

	if err := s.AddTrackedGroupMember(ctx, -1001, 101, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember() error = %v", err)
	}
	tracked, err := s.AreTrackedGroupMembers(ctx, -1001, []int64{101, 102, 103})
	if err != nil {
		t.Fatalf("AreTrackedGroupMembers() error = %v", err)
	}
	if len(tracked) != 1 || !tracked[101] || tracked[102] {
		t.Fatalf("tracked = %v, want {101:true}", tracked)
	}

	if err := s.UpsertUntrackedGroupMember(ctx, -1001, 201, "message", "member", time.Now().UTC()); err != nil {
		t.Fatalf("UpsertUntrackedGroupMember(201) error = %v", err)
	}
	if err := s.UpsertUntrackedGroupMember(ctx, -1001, 202, "message", "member", time.Now().UTC()); err != nil {
		t.Fatalf("UpsertUntrackedGroupMember(202) error = %v", err)
	}
	untrackedIDs, err := s.ListUntrackedGroupMemberIDs(ctx, -1001)
	if err != nil {
		t.Fatalf("ListUntrackedGroupMemberIDs() error = %v", err)
	}
	slices.Sort(untrackedIDs)
	if !slices.Equal(untrackedIDs, []int64{201, 202}) {
		t.Fatalf("untrackedIDs = %v, want [201 202]", untrackedIDs)
	}

	if err := s.AddCreatorBlockedUser(ctx, "creator-1", "tw-1"); err != nil {
		t.Fatalf("AddCreatorBlockedUser(tw-1) error = %v", err)
	}
	if err := s.AddCreatorBlockedUser(ctx, "creator-1", "tw-2"); err != nil {
		t.Fatalf("AddCreatorBlockedUser(tw-2) error = %v", err)
	}
	var scanned []string
	if err := s.ForEachCreatorBlockedUserBatch(ctx, "creator-1", func(ids []string) error {
		scanned = append(scanned, ids...)
		return nil
	}); err != nil {
		t.Fatalf("ForEachCreatorBlockedUserBatch() error = %v", err)
	}
	slices.Sort(scanned)
	if !slices.Equal(scanned, []string{"tw-1", "tw-2"}) {
		t.Fatalf("scanned blocked = %v, want [tw-1 tw-2]", scanned)
	}
}

func TestDeleteManagedGroupDeletesMemberMetaAndTagHashes(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: -10099, CreatorID: "c1", GroupName: "Temp"}); err != nil {
		t.Fatalf("UpsertManagedGroup failed: %v", err)
	}
	if err := s.AddTrackedGroupMember(ctx, -10099, 10, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember failed: %v", err)
	}
	if err := s.UpsertUntrackedGroupMember(ctx, -10099, 20, "message", "member", time.Now().UTC()); err != nil {
		t.Fatalf("UpsertUntrackedGroupMember failed: %v", err)
	}
	if err := s.UpsertManagedMemberTag(ctx, core.ManagedMemberTag{ChatID: -10099, TelegramUserID: 10, Tag: "ViewerTen"}); err != nil {
		t.Fatalf("UpsertManagedMemberTag failed: %v", err)
	}

	if err := s.DeleteManagedGroup(ctx, -10099); err != nil {
		t.Fatalf("DeleteManagedGroup failed: %v", err)
	}

	for _, key := range []string{
		keyManagedGroup(-10099),
		keyTrackedGroupMembers(-10099),
		keyUntrackedGroupMembers(-10099),
		keyTrackedGroupMemberMeta(-10099, 20),
		keyManagedMemberTags(-10099),
		keyManagedMemberTag(-10099, 10),
	} {
		if exists, err := s.rdb.Exists(ctx, key).Result(); err != nil || exists != 0 {
			t.Fatalf("key %q exists after DeleteManagedGroup = (%d, %v), want 0 nil", key, exists, err)
		}
	}
}

func TestDeleteAllUserDataSweepsDriftedTrackedTagsAndGraceJobs(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "streamer", OwnerTelegramID: 99}); err != nil {
		t.Fatalf("UpsertCreator failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: -10077, CreatorID: "c1", GroupName: "VIP"}); err != nil {
		t.Fatalf("UpsertManagedGroup failed: %v", err)
	}
	if _, err := s.SaveUserIdentityOnly(ctx, 42, "tw-42", "alice", "Alice", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly failed: %v", err)
	}
	if err := s.AddTrackedGroupMember(ctx, -10077, 42, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember failed: %v", err)
	}
	// Simulate reverse-index drift: remove the reverse index entry while the
	// user remains in imsub:group:tracked:-10077.
	if err := s.rdb.Del(ctx, keyUserTrackedGroups(42)).Err(); err != nil {
		t.Fatalf("simulate reverse-index drift: %v", err)
	}
	if err := s.UpsertManagedMemberTag(ctx, core.ManagedMemberTag{ChatID: -10077, TelegramUserID: 42, Tag: "Alice"}); err != nil {
		t.Fatalf("UpsertManagedMemberTag failed: %v", err)
	}
	if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
		CreatorID:      "c1",
		TwitchUserID:   "tw-42",
		TelegramUserID: 42,
		ViewerLogin:    "alice",
		DueAt:          time.Now().UTC().Add(time.Hour),
	}); err != nil {
		t.Fatalf("UpsertSubscriptionEndGrace failed: %v", err)
	}

	if err := s.DeleteAllUserData(ctx, 42); err != nil {
		t.Fatalf("DeleteAllUserData failed: %v", err)
	}

	if tracked, err := s.IsTrackedGroupMember(ctx, -10077, 42); err != nil || tracked {
		t.Fatalf("drifted tracked membership after erasure = (%t, %v), want false nil", tracked, err)
	}
	if exists, err := s.rdb.Exists(ctx, keyManagedMemberTag(-10077, 42)).Result(); err != nil || exists != 0 {
		t.Fatalf("managed member tag after erasure = (%d, %v), want 0 nil", exists, err)
	}
	if tags, err := s.ListManagedMemberTags(ctx, -10077); err != nil || len(tags) != 0 {
		t.Fatalf("managed member tags after erasure = (%+v, %v), want empty", tags, err)
	}
	jobID := s.SubscriptionEndGraceJobID("c1", "tw-42", "")
	if exists, err := s.rdb.Exists(ctx, keySubscriptionEndGraceJob(jobID)).Result(); err != nil || exists != 0 {
		t.Fatalf("grace job after erasure = (%d, %v), want 0 nil", exists, err)
	}
	if due, err := s.rdb.ZScore(ctx, keySubscriptionEndGraceDue(), jobID).Result(); err == nil {
		t.Fatalf("grace due entry still present after erasure: score=%v", due)
	}
}

func TestUpdateOAuthStateUsesXXAndDoesNotResurrectConsumedState(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	initial := core.OAuthStatePayload{Mode: core.OAuthModeViewer, TelegramUserID: 7, Language: "en"}
	if err := s.SaveOAuthState(ctx, "st-xx", initial, 5*time.Minute); err != nil {
		t.Fatalf("SaveOAuthState failed: %v", err)
	}
	updated := initial
	updated.PromptMessageID = 99
	if err := s.UpdateOAuthState(ctx, "st-xx", updated, 5*time.Minute); err != nil {
		t.Fatalf("UpdateOAuthState(existing) failed: %v", err)
	}
	got, err := s.OAuthState(ctx, "st-xx")
	if err != nil || got.PromptMessageID != 99 {
		t.Fatalf("OAuthState after UpdateOAuthState = (%+v, %v), want PromptMessageID=99", got, err)
	}

	// Consume state via DeleteOAuthState, then simulate a late prompt-ID update.
	if _, err := s.DeleteOAuthState(ctx, "st-xx"); err != nil {
		t.Fatalf("DeleteOAuthState failed: %v", err)
	}
	if err := s.UpdateOAuthState(ctx, "st-xx", updated, 5*time.Minute); err != nil {
		t.Fatalf("UpdateOAuthState(consumed) error = %v, want nil", err)
	}
	if exists, err := s.rdb.Exists(ctx, keyOAuthState("st-xx")).Result(); err != nil || exists != 0 {
		t.Fatalf("consumed OAuth state resurrected: exists=%d err=%v", exists, err)
	}
}

func TestDeleteManagedGroupChunksMoreThan500Keys(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	const chatID int64 = -100555
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: chatID, CreatorID: "c1", GroupName: "Large"}); err != nil {
		t.Fatalf("UpsertManagedGroup failed: %v", err)
	}
	now := time.Now().UTC()
	const total = 520
	for i := int64(1); i <= total; i++ {
		if err := s.UpsertUntrackedGroupMember(ctx, chatID, i, "message", "member", now); err != nil {
			t.Fatalf("UpsertUntrackedGroupMember(%d) failed: %v", i, err)
		}
	}

	if err := s.DeleteManagedGroup(ctx, chatID); err != nil {
		t.Fatalf("DeleteManagedGroup failed: %v", err)
	}

	for _, uid := range []int64{1, 250, 500, 501, total} {
		key := keyTrackedGroupMemberMeta(chatID, uid)
		if exists, err := s.rdb.Exists(ctx, key).Result(); err != nil || exists != 0 {
			t.Fatalf("meta key %q exists after chunked DeleteManagedGroup = (%d, %v), want 0 nil", key, exists, err)
		}
	}
}

func TestManagedGroupAdminJoinAlertsRoundTripAndMigrate(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	orig := core.ManagedGroup{
		ChatID:                  -10088,
		CreatorID:               "c1",
		GroupName:               "Quiet VIP",
		Policy:                  core.GroupPolicyObserve,
		Language:                "en",
		AdminJoinAlertsDisabled: true,
	}
	if err := s.UpsertManagedGroup(ctx, orig); err != nil {
		t.Fatalf("UpsertManagedGroup failed: %v", err)
	}
	loaded, ok, err := s.ManagedGroupByChatID(ctx, orig.ChatID)
	if err != nil || !ok {
		t.Fatalf("ManagedGroupByChatID = (%+v, %t, %v), want found", loaded, ok, err)
	}
	if !loaded.AdminJoinAlertsDisabled || loaded.AdminJoinAlertsEnabled() {
		t.Fatalf("loaded AdminJoinAlertsDisabled = %t, want true", loaded.AdminJoinAlertsDisabled)
	}

	migrated, ok, err := s.MigrateManagedGroup(ctx, orig.ChatID, -10089)
	if err != nil || !ok {
		t.Fatalf("MigrateManagedGroup = (%+v, %t, %v), want found", migrated, ok, err)
	}
	if !migrated.AdminJoinAlertsDisabled {
		t.Fatalf("migrated AdminJoinAlertsDisabled = false, want true")
	}

	// Single-field update must preserve concurrent changes to other fields like policy.
	migrated.Policy = core.GroupPolicyKick
	if err := s.UpsertManagedGroup(ctx, migrated); err != nil {
		t.Fatalf("UpsertManagedGroup(kick) failed: %v", err)
	}
	if err := s.UpdateManagedGroupAdminJoinAlertsDisabled(ctx, -10089, false); err != nil {
		t.Fatalf("UpdateManagedGroupAdminJoinAlertsDisabled failed: %v", err)
	}
	after, ok, err := s.ManagedGroupByChatID(ctx, -10089)
	if err != nil || !ok {
		t.Fatalf("ManagedGroupByChatID after single-field update = (%+v, %t, %v)", after, ok, err)
	}
	if after.AdminJoinAlertsDisabled || after.Policy != core.GroupPolicyKick {
		t.Fatalf("after = %+v, want AdminJoinAlertsDisabled=false and Policy=kick", after)
	}
}
