package redis

import (
	"slices"
	"testing"
	"time"

	"imsub/internal/core"
)

func TestTrackedAndUntrackedMemberCachesServeReadsAndSkipNoOpWrites(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.AddTrackedGroupMember(ctx, -1001, 10, "test", time.Now().UTC()); err != nil {
		t.Fatalf("AddTrackedGroupMember(10) failed: %v", err)
	}
	if err := s.UpsertUntrackedGroupMember(ctx, -1001, 20, "test", "member", time.Now().UTC()); err != nil {
		t.Fatalf("UpsertUntrackedGroupMember(20) failed: %v", err)
	}

	// Warm both caches for group -1001 and an empty member_tags entry.
	if ok, err := s.IsTrackedGroupMember(ctx, -1001, 10); err != nil || !ok {
		t.Fatalf("warm IsTrackedGroupMember(10) = (%t, %v), want true", ok, err)
	}
	if n, err := s.CountUntrackedGroupMembers(ctx, -1001); err != nil || n != 1 {
		t.Fatalf("warm CountUntrackedGroupMembers = (%d, %v), want 1", n, err)
	}
	if tags, err := s.ListManagedMemberTags(ctx, -1001); err != nil || len(tags) != 0 {
		t.Fatalf("warm ListManagedMemberTags = (%+v, %v), want empty", tags, err)
	}

	observer := &countingObserver{}
	s.SetCommandObserver(observer)

	if ok, err := s.IsTrackedGroupMember(ctx, -1001, 10); err != nil || !ok {
		t.Fatalf("cached IsTrackedGroupMember(10) = (%t, %v), want true", ok, err)
	}
	if ok, err := s.IsTrackedGroupMember(ctx, -1001, 99); err != nil || ok {
		t.Fatalf("cached IsTrackedGroupMember(99) = (%t, %v), want false", ok, err)
	}
	if got, err := s.AreTrackedGroupMembers(ctx, -1001, []int64{10, 99}); err != nil || !got[10] || got[99] {
		t.Fatalf("cached AreTrackedGroupMembers = (%+v, %v), want {10:true}", got, err)
	}
	if got, err := s.IsTrackedGroupMembers(ctx, []int64{-1001}, 10); err != nil || !got[-1001] {
		t.Fatalf("cached IsTrackedGroupMembers = (%+v, %v), want {-1001:true}", got, err)
	}
	if n, err := s.CountTrackedGroupMembers(ctx, -1001); err != nil || n != 1 {
		t.Fatalf("cached CountTrackedGroupMembers = (%d, %v), want 1", n, err)
	}
	if ids, err := s.ListTrackedGroupMemberIDs(ctx, -1001); err != nil || !slices.Equal(ids, []int64{10}) {
		t.Fatalf("cached ListTrackedGroupMemberIDs = (%v, %v), want [10]", ids, err)
	}
	if n, err := s.CountUntrackedGroupMembers(ctx, -1001); err != nil || n != 1 {
		t.Fatalf("cached CountUntrackedGroupMembers = (%d, %v), want 1", n, err)
	}
	if ids, err := s.ListUntrackedGroupMemberIDs(ctx, -1001); err != nil || !slices.Equal(ids, []int64{20}) {
		t.Fatalf("cached ListUntrackedGroupMemberIDs = (%v, %v), want [20]", ids, err)
	}
	// No-op writes must hit 0 Redis commands.
	if err := s.AddTrackedGroupMember(ctx, -1001, 10, "refresh", time.Now().UTC()); err != nil {
		t.Fatalf("no-op AddTrackedGroupMember(10) failed: %v", err)
	}
	if err := s.RemoveTrackedGroupMember(ctx, -1001, 999); err != nil {
		t.Fatalf("no-op RemoveTrackedGroupMember(999) failed: %v", err)
	}
	if err := s.RemoveUntrackedGroupMember(ctx, -1001, 10); err != nil {
		t.Fatalf("no-op RemoveUntrackedGroupMember(10) failed: %v", err)
	}
	if err := s.RemoveManagedMemberTag(ctx, -1001, 10); err != nil {
		t.Fatalf("no-op RemoveManagedMemberTag(10) failed: %v", err)
	}
	if total := observer.total(); total != 0 {
		t.Fatalf("redis commands during warm membership reads & no-op writes = %d (%v), want 0", total, observer.counts)
	}

	// Promoting untracked user 20 to tracked must update both caches write-through.
	if err := s.AddTrackedGroupMember(ctx, -1001, 20, "promote", time.Now().UTC()); err != nil {
		t.Fatalf("promote AddTrackedGroupMember(20) failed: %v", err)
	}
	observerAfterPromote := &countingObserver{}
	s.SetCommandObserver(observerAfterPromote)
	if ok, err := s.IsTrackedGroupMember(ctx, -1001, 20); err != nil || !ok {
		t.Fatalf("promoted IsTrackedGroupMember(20) = (%t, %v), want true", ok, err)
	}
	if n, err := s.CountUntrackedGroupMembers(ctx, -1001); err != nil || n != 0 {
		t.Fatalf("promoted CountUntrackedGroupMembers = (%d, %v), want 0", n, err)
	}
	if untracked, err := s.ListUntrackedGroupMembers(ctx, -1001); err != nil || len(untracked) != 0 {
		t.Fatalf("empty ListUntrackedGroupMembers = (%+v, %v), want empty", untracked, err)
	}
	if total := observerAfterPromote.total(); total != 0 {
		t.Fatalf("redis commands after promote write-through = %d (%v), want 0", total, observerAfterPromote.counts)
	}

	// Removing tracked user 10 once writes to Redis; a duplicate echoed removal
	// (e.g. chat_member after subscription-grace kick) must take 0 commands.
	if err := s.RemoveTrackedGroupMember(ctx, -1001, 10); err != nil {
		t.Fatalf("RemoveTrackedGroupMember(10) failed: %v", err)
	}
	observerEcho := &countingObserver{}
	s.SetCommandObserver(observerEcho)
	if err := s.RemoveTrackedGroupMember(ctx, -1001, 10); err != nil {
		t.Fatalf("echoed RemoveTrackedGroupMember(10) failed: %v", err)
	}
	if err := s.RemoveUntrackedGroupMember(ctx, -1001, 10); err != nil {
		t.Fatalf("echoed RemoveUntrackedGroupMember(10) failed: %v", err)
	}
	if err := s.RemoveManagedMemberTag(ctx, -1001, 10); err != nil {
		t.Fatalf("echoed RemoveManagedMemberTag(10) failed: %v", err)
	}
	if total := observerEcho.total(); total != 0 {
		t.Fatalf("redis commands on echoed leave cleanup = %d (%v), want 0", total, observerEcho.counts)
	}

	// Direct Redis write must invalidate only the affected group via hook.
	if err := s.rdb.SAdd(ctx, keyTrackedGroupMembers(-1001), "77").Err(); err != nil {
		t.Fatalf("direct SAdd failed: %v", err)
	}
	if ok, err := s.IsTrackedGroupMember(ctx, -1001, 77); err != nil || !ok {
		t.Fatalf("IsTrackedGroupMember(77) after hook invalidation = (%t, %v), want true", ok, err)
	}
}

func TestCreatorSubscribersAndBlockedCachesServeReadsAndSkipNoOpWrites(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.AddCreatorSubscriber(ctx, "c1", "u1"); err != nil {
		t.Fatalf("AddCreatorSubscriber failed: %v", err)
	}
	if err := s.AddCreatorBlockedUser(ctx, "c1", "b1"); err != nil {
		t.Fatalf("AddCreatorBlockedUser failed: %v", err)
	}

	// Warm both set caches.
	if n, err := s.CreatorSubscriberCount(ctx, "c1"); err != nil || n != 1 {
		t.Fatalf("warm CreatorSubscriberCount = (%d, %v), want 1", n, err)
	}
	if n, err := s.CreatorBlockedUserCount(ctx, "c1"); err != nil || n != 1 {
		t.Fatalf("warm CreatorBlockedUserCount = (%d, %v), want 1", n, err)
	}

	observer := &countingObserver{}
	s.SetCommandObserver(observer)

	if ok, err := s.IsCreatorSubscriber(ctx, "c1", "u1"); err != nil || !ok {
		t.Fatalf("cached IsCreatorSubscriber(u1) = (%t, %v), want true", ok, err)
	}
	if n, err := s.CreatorSubscriberCount(ctx, "c1"); err != nil || n != 1 {
		t.Fatalf("cached CreatorSubscriberCount = (%d, %v), want 1", n, err)
	}
	if ok, err := s.IsCreatorBlocked(ctx, "c1", "b1"); err != nil || !ok {
		t.Fatalf("cached IsCreatorBlocked(b1) = (%t, %v), want true", ok, err)
	}
	if n, err := s.CreatorBlockedUserCount(ctx, "c1"); err != nil || n != 1 {
		t.Fatalf("cached CreatorBlockedUserCount = (%d, %v), want 1", n, err)
	}
	var scanned []string
	if err := s.ForEachCreatorBlockedUserBatch(ctx, "c1", func(ids []string) error {
		scanned = append(scanned, ids...)
		return nil
	}); err != nil || !slices.Equal(scanned, []string{"b1"}) {
		t.Fatalf("cached ForEachCreatorBlockedUserBatch = (%v, %v), want [b1]", scanned, err)
	}
	// No-op mutations when no dump is active take 0 commands.
	if err := s.AddCreatorSubscriber(ctx, "c1", "u1"); err != nil {
		t.Fatalf("no-op AddCreatorSubscriber failed: %v", err)
	}
	if err := s.RemoveCreatorSubscriber(ctx, "c1", "missing"); err != nil {
		t.Fatalf("no-op RemoveCreatorSubscriber failed: %v", err)
	}
	if err := s.AddCreatorBlockedUser(ctx, "c1", "b1"); err != nil {
		t.Fatalf("no-op AddCreatorBlockedUser failed: %v", err)
	}
	if err := s.RemoveCreatorBlockedUser(ctx, "c1", "missing"); err != nil {
		t.Fatalf("no-op RemoveCreatorBlockedUser failed: %v", err)
	}
	if total := observer.total(); total != 0 {
		t.Fatalf("redis commands during warm sub/block reads & no-op writes = %d (%v), want 0", total, observer.counts)
	}

	// Write-through add/remove keeps cache warm without reload.
	if err := s.AddCreatorSubscriber(ctx, "c1", "u2"); err != nil {
		t.Fatalf("AddCreatorSubscriber(u2) failed: %v", err)
	}
	if err := s.RemoveCreatorSubscriber(ctx, "c1", "u1"); err != nil {
		t.Fatalf("RemoveCreatorSubscriber(u1) failed: %v", err)
	}
	observerAfter := &countingObserver{}
	s.SetCommandObserver(observerAfter)
	if ok, err := s.IsCreatorSubscriber(ctx, "c1", "u2"); err != nil || !ok {
		t.Fatalf("write-through IsCreatorSubscriber(u2) = (%t, %v), want true", ok, err)
	}
	if ok, err := s.IsCreatorSubscriber(ctx, "c1", "u1"); err != nil || ok {
		t.Fatalf("write-through IsCreatorSubscriber(u1) = (%t, %v), want false", ok, err)
	}
	if total := observerAfter.total(); total != 0 {
		t.Fatalf("redis commands after write-through sub mutations = %d (%v), want 0", total, observerAfter.counts)
	}

	// During an active dump, even a subscriber already in the warm set must still
	// be journaled so it survives finalize RENAME if omitted from the snapshot.
	tmp := s.NewSubscriberDumpKey("c1")
	if err := s.AddToSubscriberDump(ctx, tmp, []string{"u-snap"}); err != nil {
		t.Fatalf("AddToSubscriberDump failed: %v", err)
	}
	if err := s.AddCreatorSubscriber(ctx, "c1", "u2"); err != nil {
		t.Fatalf("in-dump AddCreatorSubscriber(u2) failed: %v", err)
	}
	if err := s.FinalizeSubscriberDumpWithDigest(ctx, "c1", tmp, true, [32]byte{9}); err != nil {
		t.Fatalf("FinalizeSubscriberDumpWithDigest failed: %v", err)
	}
	if ok, err := s.IsCreatorSubscriber(ctx, "c1", "u2"); err != nil || !ok {
		t.Fatalf("IsCreatorSubscriber(u2) after active-dump replay = (%t, %v), want true", ok, err)
	}
	if ok, err := s.IsCreatorSubscriber(ctx, "c1", "u-snap"); err != nil || !ok {
		t.Fatalf("IsCreatorSubscriber(u-snap) after dump finalize = (%t, %v), want true", ok, err)
	}
}

func TestSetCacheOversizedFallbackAndGenerationGuard(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	s.reads.now = func() time.Time { return now }
	s.reads.trackedMembers.maxEntries = 2
	ctx := t.Context()

	for _, uid := range []int64{1, 2, 3} {
		if err := s.AddTrackedGroupMember(ctx, -1009, uid, "test", now); err != nil {
			t.Fatalf("AddTrackedGroupMember(%d) failed: %v", uid, err)
		}
	}

	// First read loads 3 > maxEntries(2) and marks -1009 oversized.
	if ok, err := s.IsTrackedGroupMember(ctx, -1009, 2); err != nil || !ok {
		t.Fatalf("initial IsTrackedGroupMember = (%t, %v), want true", ok, err)
	}

	// Subsequent reads must use direct SISMEMBER/SCARD instead of SMEMBERS.
	observer := &countingObserver{}
	s.SetCommandObserver(observer)
	if ok, err := s.IsTrackedGroupMember(ctx, -1009, 3); err != nil || !ok {
		t.Fatalf("oversized IsTrackedGroupMember = (%t, %v), want true", ok, err)
	}
	if n, err := s.CountTrackedGroupMembers(ctx, -1009); err != nil || n != 3 {
		t.Fatalf("oversized CountTrackedGroupMembers = (%d, %v), want 3", n, err)
	}
	if observer.counts["smembers"] != 0 || observer.counts["sismember"] != 1 || observer.counts["scard"] != 1 {
		t.Fatalf("oversized fallback commands = %v, want 0 smembers, 1 sismember, 1 scard", observer.counts)
	}

	// Stale concurrent loader holding an old generation must be rejected.
	s.reads.trackedMembers.maxEntries = 100
	_, gen1, _, _ := s.reads.trackedMembers.contains(-1010, 1, now)
	s.reads.trackedMembers.store(-1010, gen1, map[int64]struct{}{1: {}}, now)
	s.reads.trackedMembers.add(-1010, 2, now)
	s.reads.trackedMembers.store(-1010, gen1, map[int64]struct{}{1: {}}, now)
	if present, _, cached, _ := s.reads.trackedMembers.contains(-1010, 2, now); !cached || !present {
		t.Fatalf("trackedMembers(-1010, 2) after stale concurrent store = (cached=%t, present=%t), want true/true", cached, present)
	}

	// 6h TTL expiry drops entry and forces a fresh load.
	now = now.Add(setCacheTTL)
	if _, _, cached, _ := s.reads.trackedMembers.contains(-1010, 2, now); cached {
		t.Fatal("trackedMembers(-1010) still cached after TTL expiry")
	}
}

func TestCleanupJobsGraceDueUsersCountTokensAndTwitchToTgCaches(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	// 1. Pending cleanup jobs: empty queue stays cached at 0 commands until a write.
	if jobs, err := s.ListPendingMemberCleanupJobs(ctx); err != nil || len(jobs) != 0 {
		t.Fatalf("cold ListPendingMemberCleanupJobs = (%+v, %v), want empty", jobs, err)
	}
	obsCleanup := &countingObserver{}
	s.SetCommandObserver(obsCleanup)
	if jobs, err := s.ListPendingMemberCleanupJobs(ctx); err != nil || len(jobs) != 0 {
		t.Fatalf("warm ListPendingMemberCleanupJobs = (%+v, %v), want empty", jobs, err)
	}
	if total := obsCleanup.total(); total != 0 {
		t.Fatalf("redis commands on warm empty cleanup queue = %d (%v), want 0", total, obsCleanup.counts)
	}
	created, err := s.CreateMemberCleanupJob(ctx, core.MemberCleanupJob{
		Kind:            core.MemberCleanupKindGroupUnregistration,
		OwnerTelegramID: 1,
		Targets:         []core.MemberCleanupTarget{{ChatID: -1001, TelegramUserID: 10, MaxAttempts: 3}},
	})
	if err != nil {
		t.Fatalf("CreateMemberCleanupJob failed: %v", err)
	}
	if jobs, err := s.ListPendingMemberCleanupJobs(ctx); err != nil || len(jobs) != 1 || jobs[0].ID != created.ID {
		t.Fatalf("ListPendingMemberCleanupJobs after create = (%+v, %v), want [%s]", jobs, err, created.ID)
	}

	// 2. Grace due ZSET: empty/future poll & non-existent delete cost 0 commands.
	base := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
		CreatorID:    "c1",
		TwitchUserID: "u-later",
		DueAt:        base.Add(2 * time.Hour),
	}); err != nil {
		t.Fatalf("UpsertSubscriptionEndGrace(u-later) failed: %v", err)
	}
	if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
		CreatorID:    "c1",
		TwitchUserID: "u-soon",
		DueAt:        base.Add(1 * time.Hour),
	}); err != nil {
		t.Fatalf("UpsertSubscriptionEndGrace(u-soon) failed: %v", err)
	}
	// Warm grace_due cache when neither job is due yet.
	if due, err := s.ListDueSubscriptionEndGrace(ctx, base, 10); err != nil || len(due) != 0 {
		t.Fatalf("cold ListDueSubscriptionEndGrace = (%+v, %v), want empty", due, err)
	}
	obsGrace := &countingObserver{}
	s.SetCommandObserver(obsGrace)
	if due, err := s.ListDueSubscriptionEndGrace(ctx, base, 10); err != nil || len(due) != 0 {
		t.Fatalf("warm empty ListDueSubscriptionEndGrace = (%+v, %v), want empty", due, err)
	}
	if err := s.DeleteSubscriptionEndGrace(ctx, "c1", "never-existed"); err != nil {
		t.Fatalf("no-op DeleteSubscriptionEndGrace failed: %v", err)
	}
	if total := obsGrace.total(); total != 0 {
		t.Fatalf("redis commands on warm grace poll & no-op delete = %d (%v), want 0", total, obsGrace.counts)
	}
	// Verify score ordering and limit=1 when both are due.
	dueOne, err := s.ListDueSubscriptionEndGrace(ctx, base.Add(3*time.Hour), 1)
	if err != nil || len(dueOne) != 1 || dueOne[0].TwitchUserID != "u-soon" {
		t.Fatalf("ListDueSubscriptionEndGrace(limit=1) = (%+v, %v), want [u-soon]", dueOne, err)
	}
	if err := s.DeleteSubscriptionEndGrace(ctx, "c1", "u-soon"); err != nil {
		t.Fatalf("DeleteSubscriptionEndGrace(u-soon) failed: %v", err)
	}
	dueRest, err := s.ListDueSubscriptionEndGrace(ctx, base.Add(3*time.Hour), 10)
	if err != nil || len(dueRest) != 1 || dueRest[0].TwitchUserID != "u-later" {
		t.Fatalf("ListDueSubscriptionEndGrace after delete = (%+v, %v), want [u-later]", dueRest, err)
	}

	// 3. Users count & twitch_to_tg positive cache + invalidation on erasure.
	if _, err := s.SaveUserIdentityOnly(ctx, 42, "tw-42", "alice", "Alice", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly failed: %v", err)
	}
	if n, err := s.CountLinkedViewerAccounts(ctx); err != nil || n != 1 {
		t.Fatalf("warm CountLinkedViewerAccounts = (%d, %v), want 1", n, err)
	}
	if tgID, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-42"); err != nil || !ok || tgID != 42 {
		t.Fatalf("warm ResolveTelegramUserIDByTwitch = (%d, %t, %v), want (42, true, nil)", tgID, ok, err)
	}
	obsUser := &countingObserver{}
	s.SetCommandObserver(obsUser)
	if n, err := s.CountLinkedViewerAccounts(ctx); err != nil || n != 1 {
		t.Fatalf("cached CountLinkedViewerAccounts = (%d, %v), want 1", n, err)
	}
	if tgID, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-42"); err != nil || !ok || tgID != 42 {
		t.Fatalf("cached ResolveTelegramUserIDByTwitch = (%d, %t, %v), want (42, true, nil)", tgID, ok, err)
	}
	if resolved, err := s.ResolveTelegramUserIDsByTwitch(ctx, []string{"tw-42"}); err != nil || resolved["tw-42"] != 42 {
		t.Fatalf("cached ResolveTelegramUserIDsByTwitch = (%+v, %v), want {tw-42:42}", resolved, err)
	}
	if total := obsUser.total(); total != 0 {
		t.Fatalf("redis commands on cached users_count & twitch_to_tg = %d (%v), want 0", total, obsUser.counts)
	}
	if err := s.DeleteAllUserData(ctx, 42); err != nil {
		t.Fatalf("DeleteAllUserData failed: %v", err)
	}
	if n, err := s.CountLinkedViewerAccounts(ctx); err != nil || n != 0 {
		t.Fatalf("CountLinkedViewerAccounts after erasure = (%d, %v), want 0", n, err)
	}
	if _, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-42"); err != nil || ok {
		t.Fatalf("ResolveTelegramUserIDByTwitch after erasure = (%t, %v), want false", ok, err)
	}

	// 4. UpdateCreatorTokens patches creators cache write-through (0 reads after).
	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "one", OwnerTelegramID: 1}); err != nil {
		t.Fatalf("UpsertCreator failed: %v", err)
	}
	if _, err := s.ListCreators(ctx); err != nil {
		t.Fatalf("ListCreators warm failed: %v", err)
	}
	if err := s.UpdateCreatorTokens(ctx, "c1", "acc-2", "ref-2", []string{"channel:read:subscriptions"}); err != nil {
		t.Fatalf("UpdateCreatorTokens failed: %v", err)
	}
	obsCreator := &countingObserver{}
	s.SetCommandObserver(obsCreator)
	gotCreator, ok, err := s.Creator(ctx, "c1")
	if err != nil || !ok || gotCreator.AccessToken != "acc-2" || gotCreator.RefreshToken != "ref-2" || !slices.Equal(gotCreator.GrantedScopes, []string{"channel:read:subscriptions"}) {
		t.Fatalf("Creator after write-through token update = (%+v, %t, %v)", gotCreator, ok, err)
	}
	if total := obsCreator.total(); total != 0 {
		t.Fatalf("redis commands on Creator after write-through token update = %d (%v), want 0", total, obsCreator.counts)
	}
}
