package redis

import (
	"context"
	"sync"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
)

type countingObserver struct {
	mu     sync.Mutex
	counts map[string]int
}

func (o *countingObserver) ObserveRedisCommand(_ context.Context, _, command, _ string, count int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.counts == nil {
		o.counts = make(map[string]int)
	}
	o.counts[command] += count
}

func (o *countingObserver) total() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	sum := 0
	for _, n := range o.counts {
		sum += n
	}
	return sum
}

func TestManagedGroupReadsServedFromCacheUntilWrite(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	for _, group := range []core.ManagedGroup{
		{ChatID: 100, CreatorID: "c1", GroupName: "One"},
		{ChatID: 200, CreatorID: "c2", GroupName: "Two"},
	} {
		if err := s.UpsertManagedGroup(ctx, group); err != nil {
			t.Fatalf("UpsertManagedGroup(%d) failed: %v", group.ChatID, err)
		}
	}

	warm, err := s.ListManagedGroups(ctx)
	if err != nil {
		t.Fatalf("ListManagedGroups (warm-up) failed: %v", err)
	}
	if len(warm) != 2 {
		t.Fatalf("warm-up groups = %d, want 2", len(warm))
	}

	observer := &countingObserver{}
	s.SetCommandObserver(observer)

	cached, err := s.ListManagedGroups(ctx)
	if err != nil {
		t.Fatalf("ListManagedGroups (cached) failed: %v", err)
	}
	if len(cached) != 2 {
		t.Fatalf("cached groups = %d, want 2", len(cached))
	}
	byCreator, err := s.ListManagedGroupsByCreator(ctx, "c1")
	if err != nil {
		t.Fatalf("ListManagedGroupsByCreator (cached) failed: %v", err)
	}
	if len(byCreator) != 1 || byCreator[0].ChatID != 100 {
		t.Fatalf("cached groups by creator = %+v, want chat 100", byCreator)
	}
	if group, found, err := s.ManagedGroupByChatID(ctx, 200); err != nil || !found || group.GroupName != "Two" {
		t.Fatalf("cached ManagedGroupByChatID = (%+v, %t, %v), want group Two", group, found, err)
	}
	if _, found, err := s.ManagedGroupByChatID(ctx, 999); err != nil || found {
		t.Fatalf("cached negative lookup = (found=%t, %v), want miss without error", found, err)
	}
	if got := observer.total(); got != 0 {
		t.Fatalf("redis commands during cached reads = %d (%v), want 0", got, observer.counts)
	}

	// A write must invalidate so the next read observes the new group.
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 300, CreatorID: "c1", GroupName: "Three"}); err != nil {
		t.Fatalf("UpsertManagedGroup(300) failed: %v", err)
	}
	after, err := s.ListManagedGroups(ctx)
	if err != nil {
		t.Fatalf("ListManagedGroups (after write) failed: %v", err)
	}
	if len(after) != 3 {
		t.Fatalf("groups after write = %d, want 3", len(after))
	}
}

func TestCreatorReadsServedFromCacheUntilWrite(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "one", OwnerTelegramID: 1}); err != nil {
		t.Fatalf("UpsertCreator(c1) failed: %v", err)
	}
	if _, err := s.ListCreators(ctx); err != nil {
		t.Fatalf("ListCreators (warm-up) failed: %v", err)
	}

	observer := &countingObserver{}
	s.SetCommandObserver(observer)

	if creator, found, err := s.Creator(ctx, "c1"); err != nil || !found || creator.TwitchLogin != "one" {
		t.Fatalf("cached Creator = (%+v, %t, %v), want creator one", creator, found, err)
	}
	if _, found, err := s.Creator(ctx, "ghost"); err != nil || found {
		t.Fatalf("cached negative creator lookup = (found=%t, %v), want miss without error", found, err)
	}
	if got := observer.total(); got != 0 {
		t.Fatalf("redis commands during cached reads = %d (%v), want 0", got, observer.counts)
	}

	// Token updates must invalidate so reconcile flows never see stale tokens.
	if err := s.UpdateCreatorTokens(ctx, "c1", "fresh-access", "fresh-refresh", nil); err != nil {
		t.Fatalf("UpdateCreatorTokens failed: %v", err)
	}
	creator, found, err := s.Creator(ctx, "c1")
	if err != nil || !found {
		t.Fatalf("Creator after token update = (found=%t, %v), want hit", found, err)
	}
	if creator.AccessToken != "fresh-access" {
		t.Fatalf("creator access token = %q, want fresh-access", creator.AccessToken)
	}
}

type recordingSink struct {
	mu     sync.Mutex
	events []events.Event
}

func (r *recordingSink) Emit(_ context.Context, evt events.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, evt)
}

func (r *recordingSink) named(name string) []events.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]events.Event, 0, len(r.events))
	for _, evt := range r.events {
		if evt.Name == name {
			out = append(out, evt)
		}
	}
	return out
}

func TestReadCacheEmitsHitAndMissEvents(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: 100, CreatorID: "c1", GroupName: "One"}); err != nil {
		t.Fatalf("UpsertManagedGroup failed: %v", err)
	}
	sink := &recordingSink{}
	s.SetEventSink(sink)
	if _, err := s.ListManagedGroups(ctx); err != nil {
		t.Fatalf("ListManagedGroups (miss) failed: %v", err)
	}
	if _, err := s.ListManagedGroups(ctx); err != nil {
		t.Fatalf("ListManagedGroups (hit) failed: %v", err)
	}

	var hits, misses int
	for _, evt := range sink.named(events.NameRedisReadCache) {
		if evt.Fields["cache"] != "groups" {
			continue
		}
		switch evt.Outcome {
		case "hit":
			hits++
		case "miss":
			misses++
		}
	}
	if hits != 1 || misses != 1 {
		t.Fatalf("groups cache events = %d hits / %d misses, want 1/1", hits, misses)
	}
}

func TestDumpJournalReplayEmitsEvent(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	sink := &recordingSink{}
	s.SetEventSink(sink)

	tmpKey := s.NewSubscriberDumpKey("c1")
	if err := s.AddToSubscriberDump(ctx, tmpKey, []string{"u-snap"}); err != nil {
		t.Fatalf("AddToSubscriberDump failed: %v", err)
	}
	if err := s.AddCreatorSubscriber(ctx, "c1", "u-new"); err != nil {
		t.Fatalf("mid-dump AddCreatorSubscriber failed: %v", err)
	}
	if err := s.FinalizeSubscriberDump(ctx, "c1", tmpKey, true); err != nil {
		t.Fatalf("FinalizeSubscriberDump failed: %v", err)
	}

	replays := sink.named(events.NameDumpJournalReplay)
	if len(replays) != 1 {
		t.Fatalf("dump journal replay events = %d, want 1", len(replays))
	}
	evt := replays[0]
	if evt.Outcome != "applied" || evt.Fields["set"] != "subscribers" || evt.Count != 1 {
		t.Fatalf("replay event = outcome=%q set=%q count=%d, want applied/subscribers/1", evt.Outcome, evt.Fields["set"], evt.Count)
	}
}

func TestLoadCreatorsByIDsWarmsCacheAndServesOwnerAndCounts(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{ID: "c2", TwitchLogin: "two", OwnerTelegramID: 10}); err != nil {
		t.Fatalf("UpsertCreator(c2) failed: %v", err)
	}
	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "one", OwnerTelegramID: 10}); err != nil {
		t.Fatalf("UpsertCreator(c1) failed: %v", err)
	}
	if err := s.UpsertManagedGroup(ctx, core.ManagedGroup{ChatID: -1001, CreatorID: "c1", GroupName: "VIP"}); err != nil {
		t.Fatalf("UpsertManagedGroup failed: %v", err)
	}

	// Cold LoadCreatorsByIDs + ListManagedGroups warm both caches.
	got, err := s.LoadCreatorsByIDs(ctx, []string{"c2"}, nil)
	if err != nil || len(got) != 1 || got[0].ID != "c2" {
		t.Fatalf("LoadCreatorsByIDs = (%+v, %v), want [c2]", got, err)
	}
	if _, err := s.ListManagedGroups(ctx); err != nil {
		t.Fatalf("ListManagedGroups failed: %v", err)
	}

	observer := &countingObserver{}
	s.SetCommandObserver(observer)

	owned, found, err := s.OwnedCreatorForUser(ctx, 10)
	if err != nil || !found || owned.ID != "c1" {
		t.Fatalf("OwnedCreatorForUser(10) = (%+v, %t, %v), want deterministic c1", owned, found, err)
	}
	if _, foundGhost, err := s.OwnedCreatorForUser(ctx, 999); err != nil || foundGhost {
		t.Fatalf("OwnedCreatorForUser(999) = (found=%t, %v), want false nil", foundGhost, err)
	}
	if creatorsCount, err := s.CountLinkedCreatorAccounts(ctx); err != nil || creatorsCount != 2 {
		t.Fatalf("CountLinkedCreatorAccounts = (%d, %v), want (2, nil)", creatorsCount, err)
	}
	if groupsCount, err := s.CountManagedGroups(ctx); err != nil || groupsCount != 1 {
		t.Fatalf("CountManagedGroups = (%d, %v), want (1, nil)", groupsCount, err)
	}
	if total := observer.total(); total != 0 {
		t.Fatalf("redis commands during warm cache reads = %d (%v), want 0", total, observer.counts)
	}
}

func TestUpdateCreatorSyncTimestampsWriteThroughWithoutInvalidatingCache(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertCreator(ctx, core.Creator{ID: "c1", TwitchLogin: "one", OwnerTelegramID: 1}); err != nil {
		t.Fatalf("UpsertCreator failed: %v", err)
	}
	if _, err := s.ListCreators(ctx); err != nil {
		t.Fatalf("ListCreators warm-up failed: %v", err)
	}

	syncAt := time.Date(2026, 4, 1, 12, 30, 45, 0, time.UTC)
	banAt := time.Date(2026, 4, 1, 13, 0, 0, 0, time.UTC)
	if err := s.UpdateCreatorLastSync(ctx, "c1", syncAt); err != nil {
		t.Fatalf("UpdateCreatorLastSync failed: %v", err)
	}
	if err := s.UpdateCreatorLastBanSync(ctx, "c1", banAt); err != nil {
		t.Fatalf("UpdateCreatorLastBanSync failed: %v", err)
	}

	observer := &countingObserver{}
	s.SetCommandObserver(observer)

	got, found, err := s.Creator(ctx, "c1")
	if err != nil || !found {
		t.Fatalf("Creator(c1) = (%+v, %t, %v), want hit", got, found, err)
	}
	if !got.LastSyncAt.Equal(syncAt) || !got.LastBanSyncAt.Equal(banAt) {
		t.Fatalf("timestamps = (sync=%v, ban=%v), want (%v, %v)", got.LastSyncAt, got.LastBanSyncAt, syncAt, banAt)
	}
	if total := observer.total(); total != 0 {
		t.Fatalf("redis commands after write-through = %d (%v), want 0", total, observer.counts)
	}
}

func TestUserIdentityCachePositiveOnlyAndInvalidatesOnLinkAndErasure(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	// Negative lookups must never be cached.
	if _, ok, err := s.UserIdentity(ctx, 42); err != nil || ok {
		t.Fatalf("UserIdentity(42) before link = (%t, %v), want false nil", ok, err)
	}
	if _, err := s.SaveUserIdentityOnly(ctx, 42, "tw-42", "alice", "Alice", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly failed: %v", err)
	}

	got, ok, err := s.UserIdentity(ctx, 42)
	if err != nil || !ok || got.TwitchLogin != "alice" {
		t.Fatalf("UserIdentity(42) after link = (%+v, %t, %v), want alice", got, ok, err)
	}

	observer := &countingObserver{}
	s.SetCommandObserver(observer)
	gotCached, ok, err := s.UserIdentity(ctx, 42)
	if err != nil || !ok || gotCached.TwitchLogin != "alice" {
		t.Fatalf("cached UserIdentity(42) = (%+v, %t, %v), want alice", gotCached, ok, err)
	}
	if total := observer.total(); total != 0 {
		t.Fatalf("redis commands on cached UserIdentity = %d (%v), want 0", total, observer.counts)
	}

	// Updating display name via SaveUserIdentityOnly invalidates cached entry.
	if _, err := s.SaveUserIdentityOnly(ctx, 42, "tw-42", "alice_new", "AliceNew", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly update failed: %v", err)
	}
	gotUpdated, ok, err := s.UserIdentity(ctx, 42)
	if err != nil || !ok || gotUpdated.TwitchLogin != "alice_new" {
		t.Fatalf("UserIdentity(42) after update = (%+v, %t, %v), want alice_new", gotUpdated, ok, err)
	}

	// Erasure must immediately drop PII from memory.
	if err := s.DeleteAllUserData(ctx, 42); err != nil {
		t.Fatalf("DeleteAllUserData failed: %v", err)
	}
	if _, ok, err := s.UserIdentity(ctx, 42); err != nil || ok {
		t.Fatalf("UserIdentity(42) after erasure = (%t, %v), want false nil", ok, err)
	}
}

func TestManagedMemberTagsCachePerGroupInvalidation(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.UpsertManagedMemberTag(ctx, core.ManagedMemberTag{ChatID: -1001, TelegramUserID: 10, Tag: "Alice"}); err != nil {
		t.Fatalf("UpsertManagedMemberTag(-1001) failed: %v", err)
	}
	if err := s.UpsertManagedMemberTag(ctx, core.ManagedMemberTag{ChatID: -1002, TelegramUserID: 20, Tag: "Bob"}); err != nil {
		t.Fatalf("UpsertManagedMemberTag(-1002) failed: %v", err)
	}

	// Warm both groups.
	if tags, err := s.ListManagedMemberTags(ctx, -1001); err != nil || len(tags) != 1 {
		t.Fatalf("ListManagedMemberTags(-1001) = (%+v, %v), want 1", tags, err)
	}
	if tags, err := s.ListManagedMemberTags(ctx, -1002); err != nil || len(tags) != 1 {
		t.Fatalf("ListManagedMemberTags(-1002) = (%+v, %v), want 1", tags, err)
	}

	observer := &countingObserver{}
	s.SetCommandObserver(observer)
	if tags, err := s.ListManagedMemberTags(ctx, -1001); err != nil || len(tags) != 1 || tags[0].Tag != "Alice" {
		t.Fatalf("cached ListManagedMemberTags(-1001) = (%+v, %v), want Alice", tags, err)
	}
	if total := observer.total(); total != 0 {
		t.Fatalf("redis commands on cached ListManagedMemberTags = %d (%v), want 0", total, observer.counts)
	}

	// Mutating group -1001 must write-through update -1001 while keeping both groups warm.
	if err := s.UpsertManagedMemberTag(ctx, core.ManagedMemberTag{ChatID: -1001, TelegramUserID: 10, Tag: "Alice2"}); err != nil {
		t.Fatalf("UpsertManagedMemberTag update failed: %v", err)
	}
	if err := s.UpsertManagedMemberTag(ctx, core.ManagedMemberTag{ChatID: -1001, TelegramUserID: 11, Tag: "Carol"}); err != nil {
		t.Fatalf("UpsertManagedMemberTag add failed: %v", err)
	}
	observerAfterUpsert := &countingObserver{}
	s.SetCommandObserver(observerAfterUpsert)
	tags1, err := s.ListManagedMemberTags(ctx, -1001)
	if err != nil || len(tags1) != 2 {
		t.Fatalf("ListManagedMemberTags(-1001) after write-through upsert = (%+v, %v), want 2 entries", tags1, err)
	}
	if total := observerAfterUpsert.total(); total != 0 {
		t.Fatalf("redis commands on ListManagedMemberTags(-1001) after write-through upsert = %d (%v), want 0", total, observerAfterUpsert.counts)
	}
	gotByUser := make(map[int64]string, len(tags1))
	for _, tag := range tags1 {
		gotByUser[tag.TelegramUserID] = tag.Tag
	}
	if gotByUser[10] != "Alice2" || gotByUser[11] != "Carol" {
		t.Fatalf("ListManagedMemberTags(-1001) tags = %+v, want {10:Alice2 11:Carol}", gotByUser)
	}

	observer2 := &countingObserver{}
	s.SetCommandObserver(observer2)
	tags2, err := s.ListManagedMemberTags(ctx, -1002)
	if err != nil || len(tags2) != 1 || tags2[0].Tag != "Bob" {
		t.Fatalf("ListManagedMemberTags(-1002) = (%+v, %v), want Bob", tags2, err)
	}
	if total := observer2.total(); total != 0 {
		t.Fatalf("redis commands on unaffected group -1002 = %d (%v), want 0", total, observer2.counts)
	}

	if err := s.RemoveManagedMemberTag(ctx, -1001, 10); err != nil {
		t.Fatalf("RemoveManagedMemberTag(10) failed: %v", err)
	}
	observerAfterRemove := &countingObserver{}
	s.SetCommandObserver(observerAfterRemove)
	tagsAfterRemove, err := s.ListManagedMemberTags(ctx, -1001)
	if err != nil || len(tagsAfterRemove) != 1 || tagsAfterRemove[0].TelegramUserID != 11 {
		t.Fatalf("ListManagedMemberTags(-1001) after write-through remove = (%+v, %v), want only user 11", tagsAfterRemove, err)
	}
	if total := observerAfterRemove.total(); total != 0 {
		t.Fatalf("redis commands on ListManagedMemberTags(-1001) after write-through remove = %d (%v), want 0", total, observerAfterRemove.counts)
	}
}

func TestMemberTagsWriteThroughRejectsStaleConcurrentLoader(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	s.reads.now = func() time.Time { return now }

	_, gen1, ok1 := s.reads.cachedMemberTags(-1001)
	_, gen2, ok2 := s.reads.cachedMemberTags(-1001)
	if ok1 || ok2 || gen1 != gen2 {
		t.Fatalf("initial cold member tags = (ok1=%t ok2=%t gen1=%d gen2=%d), want false/false equal gens", ok1, ok2, gen1, gen2)
	}

	stale := []core.ManagedMemberTag{{ChatID: -1001, TelegramUserID: 10, Tag: "Old"}}
	s.reads.storeMemberTags(gen2, -1001, stale)
	s.reads.upsertMemberTag(core.ManagedMemberTag{ChatID: -1001, TelegramUserID: 10, Tag: "New"})

	// Stale loader holding gen1 finishes late; storeMemberTags must reject it.
	s.reads.storeMemberTags(gen1, -1001, stale)

	got, _, ok := s.reads.cachedMemberTags(-1001)
	if !ok || len(got) != 1 || got[0].Tag != "New" {
		t.Fatalf("cached member tags after stale concurrent store = (%+v, %t), want New", got, ok)
	}
}

func TestPatchCreatorBumpsGenerationRejectingStaleConcurrentLoader(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	s.reads.now = func() time.Time { return now }

	// Two concurrent loaders start on a cold cache and observe the same gen.
	_, gen1, ok1 := s.reads.cachedCreators()
	_, gen2, ok2 := s.reads.cachedCreators()
	if ok1 || ok2 || gen1 != gen2 {
		t.Fatalf("initial cold cache = (ok1=%t ok2=%t gen1=%d gen2=%d), want false/false equal gens", ok1, ok2, gen1, gen2)
	}

	// Loader 2 completes and populates cache, then patchCreator updates LastSyncAt.
	stale := []core.Creator{{ID: "c1", LastSyncAt: now.Add(-time.Hour)}}
	s.reads.storeCreators(gen2, stale)
	patchedAt := now.Truncate(time.Second)
	s.reads.patchCreator("c1", func(c *core.Creator) {
		c.LastSyncAt = patchedAt
	})

	// Loader 1 (holding pre-HSET data with gen1) finishes late; storeCreators must reject it.
	s.reads.storeCreators(gen1, stale)

	got, _, ok := s.reads.cachedCreators()
	if !ok || len(got) != 1 || !got[0].LastSyncAt.Equal(patchedAt) {
		t.Fatalf("cached creators after stale concurrent store = (%+v, %t), want LastSyncAt=%v", got, ok, patchedAt)
	}
}

func TestUserIdentityCacheInvalidatesOnPlainHSet(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if _, err := s.SaveUserIdentityOnly(ctx, 55, "tw-55", "bob", "Bob", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly failed: %v", err)
	}
	got, ok, err := s.UserIdentity(ctx, 55)
	if err != nil || !ok || got.Language != "en" {
		t.Fatalf("initial UserIdentity(55) = (%+v, %t, %v), want en", got, ok, err)
	}

	// Direct HSET to the user hash (e.g. language update) must invalidate via hook.
	if err := s.rdb.HSet(ctx, keyUserIdentity(55), "language", "it").Err(); err != nil {
		t.Fatalf("HSet language failed: %v", err)
	}
	gotAfter, ok, err := s.UserIdentity(ctx, 55)
	if err != nil || !ok || gotAfter.Language != "it" {
		t.Fatalf("UserIdentity(55) after HSet = (%+v, %t, %v), want it", gotAfter, ok, err)
	}
}

func TestSubscriberDumpDigestSkipsNoopAndInvalidatesOnMutation(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	s.reads.now = func() time.Time { return now }
	ctx := t.Context()

	digest1 := [32]byte{1, 2, 3}
	tmp1 := s.NewSubscriberDumpKey("c1")
	if s.MatchSubscriberDumpDigest(ctx, "c1", tmp1, digest1, 2) {
		t.Fatal("cold MatchSubscriberDumpDigest() = true, want false")
	}
	if err := s.AddToSubscriberDump(ctx, tmp1, []string{"u1", "u2"}); err != nil {
		t.Fatalf("AddToSubscriberDump failed: %v", err)
	}
	if err := s.FinalizeSubscriberDumpWithDigest(ctx, "c1", tmp1, true, digest1); err != nil {
		t.Fatalf("FinalizeSubscriberDumpWithDigest failed: %v", err)
	}

	// Second reconcile with identical digest must match with only a single SCARD
	// verification read (0 writes).
	observer := &countingObserver{}
	s.SetCommandObserver(observer)
	tmp2 := s.NewSubscriberDumpKey("c1")
	if !s.MatchSubscriberDumpDigest(ctx, "c1", tmp2, digest1, 2) {
		t.Fatal("warm MatchSubscriberDumpDigest() = false, want true")
	}
	if total := observer.total(); total != 1 || observer.counts["scard"] != 1 {
		t.Fatalf("redis commands on digest-matched subscriber dump = %d (%v), want 1 scard", total, observer.counts)
	}

	// Mutating a different creator must not invalidate c1's digest.
	if err := s.AddCreatorSubscriber(ctx, "c2", "u99"); err != nil {
		t.Fatalf("AddCreatorSubscriber(c2) failed: %v", err)
	}
	tmp3 := s.NewSubscriberDumpKey("c1")
	if !s.MatchSubscriberDumpDigest(ctx, "c1", tmp3, digest1, 2) {
		t.Fatal("MatchSubscriberDumpDigest(c1) after unrelated c2 mutation = false, want true")
	}

	// External key loss bypassing the local hook (eviction/flush/manual DEL)
	// must be detected by SCARD and force a rewrite on the next reconcile.
	if err := s.rdb.Del(skipReadCacheInvalidation(ctx), keyCreatorSubscribers("c1")).Err(); err != nil {
		t.Fatalf("external DEL subscriber set failed: %v", err)
	}
	tmpExt := s.NewSubscriberDumpKey("c1")
	if s.MatchSubscriberDumpDigest(ctx, "c1", tmpExt, digest1, 2) {
		t.Fatal("MatchSubscriberDumpDigest(c1) after external DEL = true, want false")
	}
	if err := s.AddToSubscriberDump(ctx, tmpExt, []string{"u1", "u2"}); err != nil {
		t.Fatalf("AddToSubscriberDump(tmpExt) failed: %v", err)
	}
	if err := s.FinalizeSubscriberDumpWithDigest(ctx, "c1", tmpExt, true, digest1); err != nil {
		t.Fatalf("FinalizeSubscriberDumpWithDigest(tmpExt) failed: %v", err)
	}

	// Racing live EventSub mutation during c1 dump must prevent a false match
	// and get replayed on finalize without caching a stale digest.
	tmp4 := s.NewSubscriberDumpKey("c1")
	if err := s.AddCreatorSubscriber(ctx, "c1", "u3"); err != nil {
		t.Fatalf("AddCreatorSubscriber(c1, u3) failed: %v", err)
	}
	if s.MatchSubscriberDumpDigest(ctx, "c1", tmp4, digest1, 2) {
		t.Fatal("MatchSubscriberDumpDigest(c1) with racing live mutation = true, want false")
	}
	if err := s.AddToSubscriberDump(ctx, tmp4, []string{"u1", "u2"}); err != nil {
		t.Fatalf("AddToSubscriberDump(tmp4) failed: %v", err)
	}
	if err := s.FinalizeSubscriberDumpWithDigest(ctx, "c1", tmp4, true, digest1); err != nil {
		t.Fatalf("FinalizeSubscriberDumpWithDigest(tmp4) failed: %v", err)
	}
	if ok, err := s.IsCreatorSubscriber(ctx, "c1", "u3"); err != nil || !ok {
		t.Fatalf("IsCreatorSubscriber(c1, u3) after racing replay = (%t, %v), want true nil", ok, err)
	}
	tmp5 := s.NewSubscriberDumpKey("c1")
	if s.MatchSubscriberDumpDigest(ctx, "c1", tmp5, digest1, 2) {
		t.Fatal("MatchSubscriberDumpDigest(c1) after replayed dump = true, want false (stale digest must not be cached)")
	}
	s.dumps.discard(tmp5)

	// Re-finalize cleanly with new digest, then verify 6h TTL backstop forces miss.
	digest2 := [32]byte{4, 5, 6}
	tmp6 := s.NewSubscriberDumpKey("c1")
	if err := s.AddToSubscriberDump(ctx, tmp6, []string{"u1", "u2", "u3"}); err != nil {
		t.Fatalf("AddToSubscriberDump(tmp6) failed: %v", err)
	}
	if err := s.FinalizeSubscriberDumpWithDigest(ctx, "c1", tmp6, true, digest2); err != nil {
		t.Fatalf("FinalizeSubscriberDumpWithDigest(tmp6) failed: %v", err)
	}
	now = now.Add(subscriberDigestTTL)
	tmp7 := s.NewSubscriberDumpKey("c1")
	if s.MatchSubscriberDumpDigest(ctx, "c1", tmp7, digest2, 3) {
		t.Fatal("MatchSubscriberDumpDigest(c1) after 6h TTL = true, want false")
	}
	s.dumps.discard(tmp7)
}
