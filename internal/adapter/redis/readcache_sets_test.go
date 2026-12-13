package redis

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"

	goredis "github.com/redis/go-redis/v9"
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

	// 3b. Negative twitch_to_tg cache avoids repeated Redis misses for unlinked
	// Twitch users on the single-ID path and invalidates immediately when the
	// user later links. Batch lookups honor cached negatives without populating
	// new negatives (so large hourly blocklists cannot thrash the cache).
	obsNeg := &countingObserver{}
	s.SetCommandObserver(obsNeg)
	if _, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-42"); err != nil || ok {
		t.Fatalf("cached negative ResolveTelegramUserIDByTwitch = (%t, %v), want false", ok, err)
	}
	if resolved, err := s.ResolveTelegramUserIDsByTwitch(ctx, []string{"tw-42"}); err != nil || len(resolved) != 0 {
		t.Fatalf("cached negative ResolveTelegramUserIDsByTwitch = (%+v, %v), want empty", resolved, err)
	}
	if total := obsNeg.total(); total != 0 {
		t.Fatalf("redis commands on cached negative twitch_to_tg = %d (%v), want 0", total, obsNeg.counts)
	}
	// Batch lookup does NOT populate the negative cache for unlinked IDs.
	if resolved, err := s.ResolveTelegramUserIDsByTwitch(ctx, []string{"tw-unlinked-batch"}); err != nil || len(resolved) != 0 {
		t.Fatalf("cold negative batch = (%+v, %v), want empty", resolved, err)
	}
	obsNegBatch := &countingObserver{}
	s.SetCommandObserver(obsNegBatch)
	if _, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-unlinked-batch"); err != nil || ok {
		t.Fatalf("single lookup after batch miss = (%t, %v), want false", ok, err)
	}
	if obsNegBatch.counts["get"] != 1 {
		t.Fatalf("redis get commands after batch miss = %d (%v), want 1 (batch must not cache negatives)", obsNegBatch.counts["get"], obsNegBatch.counts)
	}
	// Linking immediately invalidates the negative cache entry.
	if _, err := s.SaveUserIdentityOnly(ctx, 42, "tw-42", "alice", "Alice", "en"); err != nil {
		t.Fatalf("re-link SaveUserIdentityOnly failed: %v", err)
	}
	if tgID, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-42"); err != nil || !ok || tgID != 42 {
		t.Fatalf("ResolveTelegramUserIDByTwitch after re-link = (%d, %t, %v), want (42, true, nil)", tgID, ok, err)
	}
	if err := s.DeleteAllUserData(ctx, 42); err != nil {
		t.Fatalf("cleanup DeleteAllUserData failed: %v", err)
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

func TestConcurrentMembershipAndSubscriberWritesMatchRedis(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	// Warm caches first so no-op skips and write-through paths are both exercised.
	if _, err := s.IsTrackedGroupMember(ctx, -2001, 1); err != nil {
		t.Fatalf("warm tracked failed: %v", err)
	}
	if _, err := s.CountUntrackedGroupMembers(ctx, -2001); err != nil {
		t.Fatalf("warm untracked failed: %v", err)
	}
	if _, err := s.CreatorSubscriberCount(ctx, "c-race"); err != nil {
		t.Fatalf("warm creator_subscribers failed: %v", err)
	}

	const workers = 12
	const iters = 25
	var wg sync.WaitGroup
	errCh := make(chan error, workers*iters*3)
	for worker := range workers {
		wg.Go(func() {
			now := time.Now().UTC()
			for i := range iters {
				uid := int64((worker+i)%3 + 1)
				switch (worker + i) % 4 {
				case 0:
					if err := s.AddTrackedGroupMember(ctx, -2001, uid, "race", now); err != nil {
						errCh <- err
					}
				case 1:
					if err := s.RemoveTrackedGroupMember(ctx, -2001, uid); err != nil {
						errCh <- err
					}
				case 2:
					if err := s.UpsertUntrackedGroupMember(ctx, -2001, uid, "race", "member", now); err != nil {
						errCh <- err
					}
				case 3:
					if err := s.RemoveUntrackedGroupMember(ctx, -2001, uid); err != nil {
						errCh <- err
					}
				}
				subID := "sub-" + string(rune('a'+(worker+i)%3))
				if (worker+i)%2 == 0 {
					if err := s.AddCreatorSubscriber(ctx, "c-race", subID); err != nil {
						errCh <- err
					}
				} else {
					if err := s.RemoveCreatorSubscriber(ctx, "c-race", subID); err != nil {
						errCh <- err
					}
				}
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent write error: %v", err)
	}

	// Assert cached membership matches Redis truth for every user and subscriber.
	untrackedIDs, err := s.ListUntrackedGroupMemberIDs(ctx, -2001)
	if err != nil {
		t.Fatalf("cached untracked list: %v", err)
	}
	cachedUntrackedSet := make(map[int64]bool, len(untrackedIDs))
	for _, uid := range untrackedIDs {
		cachedUntrackedSet[uid] = true
	}
	for _, uid := range []int64{1, 2, 3} {
		uidStr := string(rune('0' + uid))
		redisTracked, err := s.rdb.SIsMember(ctx, keyTrackedGroupMembers(-2001), uidStr).Result()
		if err != nil {
			t.Fatalf("redis tracked sismember: %v", err)
		}
		cachedTracked, err := s.IsTrackedGroupMember(ctx, -2001, uid)
		if err != nil {
			t.Fatalf("cached tracked lookup: %v", err)
		}
		if cachedTracked != redisTracked {
			t.Fatalf("user %d tracked mismatch: cache=%t redis=%t", uid, cachedTracked, redisTracked)
		}
		redisUntrackedMember, err := s.rdb.SIsMember(ctx, keyUntrackedGroupMembers(-2001), uidStr).Result()
		if err != nil {
			t.Fatalf("redis untracked sismember: %v", err)
		}
		if cachedUntrackedSet[uid] != redisUntrackedMember {
			t.Fatalf("user %d untracked mismatch: cache=%t redis=%t", uid, cachedUntrackedSet[uid], redisUntrackedMember)
		}
	}
	// Promoting each user via AddTrackedGroupMember must enforce tracked/untracked
	// mutual exclusion in both Redis and the in-process cache.
	var promoteWG sync.WaitGroup
	for _, uid := range []int64{1, 2, 3} {
		promoteWG.Go(func() {
			_ = s.AddTrackedGroupMember(ctx, -2001, uid, "promote", time.Now().UTC())
		})
	}
	promoteWG.Wait()
	untrackedAfterPromote, err := s.ListUntrackedGroupMemberIDs(ctx, -2001)
	if err != nil {
		t.Fatalf("untracked list after promote: %v", err)
	}
	for _, uid := range []int64{1, 2, 3} {
		tracked, err := s.IsTrackedGroupMember(ctx, -2001, uid)
		if err != nil || !tracked {
			t.Fatalf("user %d after promote tracked = (%t, %v), want true", uid, tracked, err)
		}
		if slices.Contains(untrackedAfterPromote, uid) {
			t.Fatalf("user %d is both tracked and untracked in cache after promote", uid)
		}
		redisUntrackedMember, err := s.rdb.SIsMember(ctx, keyUntrackedGroupMembers(-2001), string(rune('0'+uid))).Result()
		if err != nil || redisUntrackedMember {
			t.Fatalf("user %d is both tracked and untracked in redis after promote (%t, %v)", uid, redisUntrackedMember, err)
		}
	}
	redisUntracked, err := s.rdb.SCard(ctx, keyUntrackedGroupMembers(-2001)).Result()
	if err != nil {
		t.Fatalf("redis untracked scard: %v", err)
	}
	cachedUntracked, err := s.CountUntrackedGroupMembers(ctx, -2001)
	if err != nil {
		t.Fatalf("cached untracked count: %v", err)
	}
	if int64(cachedUntracked) != redisUntracked {
		t.Fatalf("untracked count mismatch: cache=%d redis=%d", cachedUntracked, redisUntracked)
	}
	for _, subID := range []string{"sub-a", "sub-b", "sub-c"} {
		redisSub, err := s.rdb.SIsMember(ctx, keyCreatorSubscribers("c-race"), subID).Result()
		if err != nil {
			t.Fatalf("redis subscriber sismember: %v", err)
		}
		cachedSub, err := s.IsCreatorSubscriber(ctx, "c-race", subID)
		if err != nil {
			t.Fatalf("cached subscriber lookup: %v", err)
		}
		if cachedSub != redisSub {
			t.Fatalf("subscriber %s mismatch: cache=%t redis=%t", subID, cachedSub, redisSub)
		}
	}
}

func TestGraceDueOversizedFallsBackWithoutFullScan(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	s.reads.graceDueMaxEntries = 2
	ctx := t.Context()
	base := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	for i, uid := range []string{"u1", "u2", "u3"} {
		if _, err := s.UpsertSubscriptionEndGrace(ctx, core.PendingSubscriptionEndGrace{
			CreatorID:    "c1",
			TwitchUserID: uid,
			DueAt:        base.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("UpsertSubscriptionEndGrace(%s) failed: %v", uid, err)
		}
	}

	// First list sees 3 > max(2) and marks grace_due oversized.
	due, err := s.ListDueSubscriptionEndGrace(ctx, base.Add(10*time.Minute), 1)
	if err != nil || len(due) != 1 || due[0].TwitchUserID != "u1" {
		t.Fatalf("initial oversized ListDueSubscriptionEndGrace = (%+v, %v), want [u1]", due, err)
	}

	// Subsequent delete must run DEL+ZREM directly without any ZRANGE scan.
	obsDel := &countingObserver{}
	s.SetCommandObserver(obsDel)
	if err := s.DeleteSubscriptionEndGrace(ctx, "c1", "u1"); err != nil {
		t.Fatalf("oversized DeleteSubscriptionEndGrace failed: %v", err)
	}
	if obsDel.counts["zrange"] != 0 || obsDel.counts["del"] != 1 || obsDel.counts["zrem"] != 1 {
		t.Fatalf("oversized delete commands = %v, want 0 zrange, 1 del, 1 zrem", obsDel.counts)
	}

	// Subsequent list while oversized must use bounded ZRANGEBYSCORE LIMIT, still returning u2.
	dueNext, err := s.ListDueSubscriptionEndGrace(ctx, base.Add(10*time.Minute), 1)
	if err != nil || len(dueNext) != 1 || dueNext[0].TwitchUserID != "u2" {
		t.Fatalf("oversized fallback ListDueSubscriptionEndGrace = (%+v, %v), want [u2]", dueNext, err)
	}
}

func TestMemberTagColdRemoveUsesSCardWithoutHGetAll(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("warm connection ping failed: %v", err)
	}

	// Empty group: cold remove runs 1 SCARD, warms empty cache, next remove takes 0 cmds.
	obsEmpty := &countingObserver{}
	s.SetCommandObserver(obsEmpty)
	if err := s.RemoveManagedMemberTag(ctx, -3001, 10); err != nil {
		t.Fatalf("cold empty RemoveManagedMemberTag failed: %v", err)
	}
	if obsEmpty.total() != 1 || obsEmpty.counts["scard"] != 1 {
		t.Fatalf("cold empty RemoveManagedMemberTag cmds = %v, want 1 scard", obsEmpty.counts)
	}
	obsWarmEmpty := &countingObserver{}
	s.SetCommandObserver(obsWarmEmpty)
	if err := s.RemoveManagedMemberTag(ctx, -3001, 11); err != nil {
		t.Fatalf("warm empty RemoveManagedMemberTag failed: %v", err)
	}
	if obsWarmEmpty.total() != 0 {
		t.Fatalf("warm empty RemoveManagedMemberTag cmds = %v, want 0", obsWarmEmpty.counts)
	}

	// Non-empty group on cold cache: must run SCARD + SREM + DEL (0 SMEMBERS / 0 HGETALL).
	if err := s.UpsertManagedMemberTag(ctx, core.ManagedMemberTag{ChatID: -3002, TelegramUserID: 20, Tag: "VIP"}); err != nil {
		t.Fatalf("UpsertManagedMemberTag failed: %v", err)
	}
	obsColdNonEmpty := &countingObserver{}
	s.SetCommandObserver(obsColdNonEmpty)
	if err := s.RemoveManagedMemberTag(ctx, -3002, 20); err != nil {
		t.Fatalf("cold non-empty RemoveManagedMemberTag failed: %v", err)
	}
	if obsColdNonEmpty.counts["hgetall"] != 0 || obsColdNonEmpty.counts["smembers"] != 0 || obsColdNonEmpty.counts["scard"] != 1 {
		t.Fatalf("cold non-empty RemoveManagedMemberTag cmds = %v, want 0 hgetall, 0 smembers, 1 scard", obsColdNonEmpty.counts)
	}
}

func TestSetCachePerKeyCapAndOldestFirstEviction(t *testing.T) {
	t.Parallel()

	var cache setCache[int64, int64]
	cache.maxEntries = 8
	cache.maxKeyEntries = 4
	base := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	cache.store(1, 0, map[int64]struct{}{1: {}, 2: {}, 3: {}, 4: {}}, base)
	cache.store(2, 0, map[int64]struct{}{1: {}, 2: {}, 3: {}, 4: {}}, base.Add(time.Minute))
	// Adding key 3 (3 items) exceeds aggregate cap 8; only oldest key 1 should evict.
	cache.store(3, 0, map[int64]struct{}{1: {}, 2: {}, 3: {}}, base.Add(2*time.Minute))

	if _, _, cached1, _ := cache.count(1, base.Add(3*time.Minute)); cached1 {
		t.Fatal("oldest key 1 should have been evicted")
	}
	if n2, _, cached2, _ := cache.count(2, base.Add(3*time.Minute)); !cached2 || n2 != 4 {
		t.Fatalf("key 2 = (cached=%t, n=%d), want (true, 4)", cached2, n2)
	}
	if n3, _, cached3, _ := cache.count(3, base.Add(3*time.Minute)); !cached3 || n3 != 3 {
		t.Fatalf("key 3 = (cached=%t, n=%d), want (true, 3)", cached3, n3)
	}

	// Key 4 exceeding per-key cap (5 > 4) must be marked oversized without evicting 2 or 3.
	cache.store(4, 0, map[int64]struct{}{1: {}, 2: {}, 3: {}, 4: {}, 5: {}}, base.Add(3*time.Minute))
	if _, _, cached4, oversized4 := cache.count(4, base.Add(4*time.Minute)); cached4 || !oversized4 {
		t.Fatalf("key 4 = (cached=%t, oversized=%t), want (false, true)", cached4, oversized4)
	}
	if _, _, cached2, _ := cache.count(2, base.Add(4*time.Minute)); !cached2 {
		t.Fatal("oversized key 4 must not evict key 2")
	}
}

func TestIsTrackedGroupMembersPipelinesColdAndOversizedGroups(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	now := time.Now().UTC()
	s.reads.trackedMembers.maxEntries = 10
	s.reads.trackedMembers.maxKeyEntries = 2
	ctx := t.Context()

	for _, uid := range []int64{10} {
		if err := s.AddTrackedGroupMember(ctx, -4001, uid, "test", now); err != nil {
			t.Fatalf("seed -4001: %v", err)
		}
		if err := s.AddTrackedGroupMember(ctx, -4002, uid, "test", now); err != nil {
			t.Fatalf("seed -4002: %v", err)
		}
	}
	for _, uid := range []int64{10, 11, 12} {
		if err := s.AddTrackedGroupMember(ctx, -4003, uid, "test", now); err != nil {
			t.Fatalf("seed -4003: %v", err)
		}
	}
	// Warm -4001 and mark -4003 oversized; leave -4002 cold.
	if _, err := s.IsTrackedGroupMember(ctx, -4001, 10); err != nil {
		t.Fatalf("warm -4001: %v", err)
	}
	if _, err := s.IsTrackedGroupMember(ctx, -4003, 10); err != nil {
		t.Fatalf("oversize -4003: %v", err)
	}

	obs := &countingObserver{}
	s.SetCommandObserver(obs)
	got, err := s.IsTrackedGroupMembers(ctx, []int64{-4001, -4002, -4003}, 10)
	if err != nil {
		t.Fatalf("IsTrackedGroupMembers failed: %v", err)
	}
	if !got[-4001] || !got[-4002] || !got[-4003] {
		t.Fatalf("IsTrackedGroupMembers = %+v, want all three true", got)
	}
	if obs.counts["smembers"] != 1 || obs.counts["sismember"] != 1 {
		t.Fatalf("pipelined batch commands = %v, want 1 smembers (-4002) and 1 sismember (-4003)", obs.counts)
	}
}

func TestTwitchToTgBatchAndNegativesDoNotEvictPositive(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if _, err := s.SaveUserIdentityOnly(ctx, 777, "tw-pos", "pos", "Pos", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly failed: %v", err)
	}
	if tgID, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-pos"); err != nil || !ok || tgID != 777 {
		t.Fatalf("warm positive = (%d, %t, %v), want (777, true, nil)", tgID, ok, err)
	}

	// Overflow >maxCachedTwitchToTgEntries unlinked IDs via the batch path.
	batchIDs := make([]string, maxCachedTwitchToTgEntries+500)
	for i := range batchIDs {
		batchIDs[i] = "tw-batch-missing-" + strconv.Itoa(i)
	}
	resolved, err := s.ResolveTelegramUserIDsByTwitch(ctx, batchIDs)
	if err != nil {
		t.Fatalf("ResolveTelegramUserIDsByTwitch failed: %v", err)
	}
	if len(resolved) != 0 {
		t.Fatalf("batch resolved = %d, want 0", len(resolved))
	}

	// Also overflow the separate negative map via single-ID lookups.
	gen := s.reads.twitchToTgLoadGen()
	for i := range maxCachedTwitchToTgNegEntries + 500 {
		s.reads.storeTwitchToTgNegative(gen, "tw-neg-flood-"+strconv.Itoa(i))
	}

	// The cached positive entry MUST still be served from memory with 0 Redis commands.
	obs := &countingObserver{}
	s.SetCommandObserver(obs)
	if tgID, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-pos"); err != nil || !ok || tgID != 777 {
		t.Fatalf("positive lookup after flood = (%d, %t, %v), want (777, true, nil)", tgID, ok, err)
	}
	if total := obs.total(); total != 0 {
		t.Fatalf("redis commands for surviving positive = %d (%v), want 0", total, obs.counts)
	}
}

type delayGetHook struct {
	targetKey string
	entered   chan struct{}
	release   chan struct{}
	tripped   atomic.Bool
}

func (h *delayGetHook) DialHook(next goredis.DialHook) goredis.DialHook { return next }

func (h *delayGetHook) ProcessHook(next goredis.ProcessHook) goredis.ProcessHook {
	return func(ctx context.Context, cmd goredis.Cmder) error {
		args := cmd.Args()
		if len(args) >= 2 && strings.EqualFold(fmt.Sprint(args[0]), "get") && fmt.Sprint(args[1]) == h.targetKey {
			// Execute GET against Redis FIRST (so it sees redis.Nil before SaveUserIdentityOnly runs),
			// then pause ONLY the first GET before returning so SaveUserIdentityOnly bumps twitchToTgGen mid-flight.
			err := next(ctx, cmd)
			if h.tripped.CompareAndSwap(false, true) {
				close(h.entered)
				<-h.release
			}
			return err
		}
		return next(ctx, cmd)
	}
}

func (h *delayGetHook) ProcessPipelineHook(next goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return next
}

func TestTwitchToTgConcurrentReadRacingSaveDoesNotLeaveStaleNegative(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	hook := &delayGetHook{
		targetKey: keyTwitchToTelegram("tw-race"),
		entered:   make(chan struct{}),
		release:   make(chan struct{}),
	}
	s.rdb.AddHook(hook)

	type res struct {
		id  int64
		ok  bool
		err error
	}
	done := make(chan res, 1)
	go func() {
		id, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-race")
		done <- res{id: id, ok: ok, err: err}
	}()

	<-hook.entered
	if _, err := s.SaveUserIdentityOnly(ctx, 909, "tw-race", "racer", "Racer", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly during race failed: %v", err)
	}
	close(hook.release)

	first := <-done
	if first.err != nil {
		t.Fatalf("racing ResolveTelegramUserIDByTwitch error = %v", first.err)
	}
	// The racing GET returned redis.Nil from before SaveUserIdentityOnly,
	// but its stale negative store MUST have been dropped due to generation bump.
	if tgID, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-race"); err != nil || !ok || tgID != 909 {
		t.Fatalf("post-race ResolveTelegramUserIDByTwitch = (%d, %t, %v), want (909, true, nil)", tgID, ok, err)
	}
}

type readCacheEventSink struct {
	mu   sync.Mutex
	evts []events.Event
}

func (s *readCacheEventSink) Emit(_ context.Context, evt events.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evts = append(s.evts, evt)
}

func (s *readCacheEventSink) outcomes(cache string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, e := range s.evts {
		if e.Name == events.NameRedisReadCache && e.Fields["cache"] == cache {
			out = append(out, e.Outcome)
		}
	}
	return out
}

func TestTwitchToTgNegativeCacheExpiryAndErasure(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	s.reads.now = func() time.Time { return now }
	sink := &readCacheEventSink{}
	s.SetEventSink(sink)

	// Cold miss stores a negative entry.
	if _, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-exp"); err != nil || ok {
		t.Fatalf("cold miss = (%t, %v), want (false, nil)", ok, err)
	}

	// At 9m59s the negative entry is still valid (0 Redis commands, hit_negative outcome).
	now = now.Add(twitchToTgNegativeCacheTTL - time.Second)
	obs := &countingObserver{}
	s.SetCommandObserver(obs)
	if _, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-exp"); err != nil || ok {
		t.Fatalf("before expiry = (%t, %v), want (false, nil)", ok, err)
	}
	if obs.total() != 0 {
		t.Fatalf("redis commands before 10m expiry = %d, want 0", obs.total())
	}

	// At exactly 10m00s the negative entry expires and hits Redis again.
	now = now.Add(time.Second)
	if _, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-exp"); err != nil || ok {
		t.Fatalf("at 10m expiry = (%t, %v), want (false, nil)", ok, err)
	}
	if obs.counts["get"] != 1 {
		t.Fatalf("redis get commands at 10m expiry = %d, want 1", obs.counts["get"])
	}

	// Link, warm positive, erase via DeleteAllUserData, then verify lookup gives a fresh negative.
	if _, err := s.SaveUserIdentityOnly(ctx, 505, "tw-exp", "exp", "Exp", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly failed: %v", err)
	}
	if tgID, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-exp"); err != nil || !ok || tgID != 505 {
		t.Fatalf("after link = (%d, %t, %v), want (505, true, nil)", tgID, ok, err)
	}
	if err := s.DeleteAllUserData(ctx, 505); err != nil {
		t.Fatalf("DeleteAllUserData failed: %v", err)
	}
	obsErase := &countingObserver{}
	s.SetCommandObserver(obsErase)
	if _, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-exp"); err != nil || ok {
		t.Fatalf("after erase = (%t, %v), want (false, nil)", ok, err)
	}
	if obsErase.counts["get"] != 1 {
		t.Fatalf("redis get after erase = %d, want 1", obsErase.counts["get"])
	}
	if _, ok, err := s.ResolveTelegramUserIDByTwitch(ctx, "tw-exp"); err != nil || ok {
		t.Fatalf("fresh negative repeat = (%t, %v), want (false, nil)", ok, err)
	}
	if obsErase.counts["get"] != 1 {
		t.Fatalf("redis get after fresh negative cached = %d, want 1", obsErase.counts["get"])
	}

	outcomes := sink.outcomes("twitch_to_tg")
	if !slices.Contains(outcomes, "hit_negative") {
		t.Fatalf("twitch_to_tg read cache outcomes = %v, want hit_negative recorded", outcomes)
	}
}
