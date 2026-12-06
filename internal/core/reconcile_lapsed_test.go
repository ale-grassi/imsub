package core

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
)

type lapsedFakeStore struct {
	groups     []ManagedGroup
	tracked    map[int64][]int64
	identities map[int64]UserIdentity
	subs       map[string]bool
	grace      map[string]bool
}

func (f *lapsedFakeStore) ListManagedGroupsByCreator(_ context.Context, _ string) ([]ManagedGroup, error) {
	return f.groups, nil
}

func (f *lapsedFakeStore) ListTrackedGroupMembers(_ context.Context, chatID int64) ([]int64, error) {
	return f.tracked[chatID], nil
}

func (f *lapsedFakeStore) UserIdentity(_ context.Context, tgID int64) (UserIdentity, bool, error) {
	id, ok := f.identities[tgID]
	return id, ok, nil
}

func (f *lapsedFakeStore) IsCreatorSubscriber(_ context.Context, _, twitchUserID string) (bool, error) {
	return f.subs[twitchUserID], nil
}

func (f *lapsedFakeStore) HasSubscriptionEndGraceJob(_ context.Context, _, twitchUserID string) (bool, error) {
	return f.grace[twitchUserID], nil
}

func TestEnforceLapsedMembersFiltersEligibleAndDeduplicates(t *testing.T) {
	t.Parallel()

	store := &lapsedFakeStore{
		groups: []ManagedGroup{
			{ChatID: -1001, CreatorID: "c1"},
			{ChatID: -1002, CreatorID: "c1"},
		},
		tracked: map[int64][]int64{
			-1001: {100, 200, 201, 202, 203, 777},
			-1002: {202, 204}, // 202 in both groups, 204 unlinked
		},
		identities: map[int64]UserIdentity{
			100: {TelegramUserID: 100, TwitchUserID: "tw-owner", TwitchLogin: "owner"},
			200: {TelegramUserID: 200, TwitchUserID: "tw-active", TwitchLogin: "active"},
			201: {TelegramUserID: 201, TwitchUserID: "tw-graced", TwitchLogin: "graced"},
			202: {TelegramUserID: 202, TwitchUserID: "tw-lapsed", TwitchLogin: "lapsed"},
			203: {TelegramUserID: 203, TwitchUserID: "tw-lapsed2", TwitchLogin: "lapsed2"},
			777: {TelegramUserID: 777, TwitchUserID: "tw-god", TwitchLogin: "god"},
		},
		subs:  map[string]bool{"tw-active": true},
		grace: map[string]bool{"tw-graced": true},
	}

	var enforced []string
	err := EnforceLapsedMembers(
		t.Context(),
		store,
		NewGodAccessChecker(777),
		func(_ context.Context, broadcasterID, broadcasterLogin, twitchUserID, _ string) error {
			if broadcasterID != "c1" || broadcasterLogin != "alice" {
				t.Fatalf("unexpected creator (%q, %q)", broadcasterID, broadcasterLogin)
			}
			enforced = append(enforced, twitchUserID)
			return nil
		},
		slog.New(slog.DiscardHandler),
		Creator{ID: "c1", TwitchLogin: "alice", OwnerTelegramID: 100},
	)
	if err != nil {
		t.Fatalf("EnforceLapsedMembers() error = %v", err)
	}
	want := []string{"tw-lapsed", "tw-lapsed2"}
	if !slices.Equal(enforced, want) {
		t.Fatalf("enforced = %v, want %v", enforced, want)
	}
}

func TestEnforceLapsedMembersContinuesAndJoinsErrors(t *testing.T) {
	t.Parallel()

	store := &lapsedFakeStore{
		groups:  []ManagedGroup{{ChatID: -1001, CreatorID: "c1"}},
		tracked: map[int64][]int64{-1001: {201, 202}},
		identities: map[int64]UserIdentity{
			201: {TelegramUserID: 201, TwitchUserID: "tw-fail", TwitchLogin: "fail"},
			202: {TelegramUserID: 202, TwitchUserID: "tw-ok", TwitchLogin: "ok"},
		},
	}

	var enforced []string
	err := EnforceLapsedMembers(
		t.Context(),
		store,
		nil,
		func(_ context.Context, _, _, twitchUserID, _ string) error {
			enforced = append(enforced, twitchUserID)
			if twitchUserID == "tw-fail" {
				return errors.New("telegram 429")
			}
			return nil
		},
		slog.New(slog.DiscardHandler),
		Creator{ID: "c1", TwitchLogin: "alice", OwnerTelegramID: 100},
	)
	if err == nil {
		t.Fatal("EnforceLapsedMembers() error = nil, want joined enforcement error")
	}
	want := []string{"tw-fail", "tw-ok"}
	if !slices.Equal(enforced, want) {
		t.Fatalf("enforced = %v, want %v (must continue after first failure)", enforced, want)
	}
}

func TestReconcilerPostSyncHookRunsOnlyAfterSuccessfulDump(t *testing.T) {
	t.Parallel()

	var hooked []string
	svc := NewReconcilerService(
		&reconcileFakeStore{
			listActiveCreatorsFn: func(context.Context) ([]Creator, error) {
				return []Creator{{ID: "ok-creator"}, {ID: "fail-creator"}}, nil
			},
		},
		func(_ context.Context, c Creator) (int, error) {
			if c.ID == "fail-creator" {
				return 0, errors.New("twitch 500")
			}
			return 1, nil
		},
		slog.New(slog.DiscardHandler),
	)
	svc.SetPostSyncHook(func(_ context.Context, c Creator) error {
		hooked = append(hooked, c.ID)
		return nil
	})

	err := svc.ReconcileSubscribersOnce(t.Context())
	if !errors.Is(err, ErrPartialReconcile) {
		t.Fatalf("ReconcileSubscribersOnce() err = %v, want ErrPartialReconcile", err)
	}
	if !slices.Equal(hooked, []string{"ok-creator"}) {
		t.Fatalf("post-sync hooked = %v, want [ok-creator] only", hooked)
	}
}

type bucketLapsedFakeStore struct {
	lapsedFakeStore
	bucketGrace map[string]bool // key: twitchUserID + ":" + string(grace)
}

func (f *bucketLapsedFakeStore) HasSubscriptionEndGraceJobForBucket(_ context.Context, _, twitchUserID string, grace SubscriptionEndGrace) (bool, error) {
	if !grace.Enabled() {
		return false, nil
	}
	return f.bucketGrace[twitchUserID+":"+string(grace)], nil
}

func TestEnforceLapsedMembersEnforcesOffGroupEvenWhenOtherGroupHasGraceBucket(t *testing.T) {
	t.Parallel()

	store := &bucketLapsedFakeStore{
		lapsedFakeStore: lapsedFakeStore{
			groups: []ManagedGroup{
				{ChatID: -1001, CreatorID: "c1", SubscriptionEndGraceOverride: SubscriptionEndGraceOff},
				{ChatID: -1002, CreatorID: "c1", SubscriptionEndGraceOverride: SubscriptionEndGrace72h},
			},
			tracked: map[int64][]int64{
				-1001: {201},
				-1002: {201, 202},
			},
			identities: map[int64]UserIdentity{
				201: {TelegramUserID: 201, TwitchUserID: "tw-mixed", TwitchLogin: "mixed"},
				202: {TelegramUserID: 202, TwitchUserID: "tw-covered", TwitchLogin: "covered"},
			},
		},
		bucketGrace: map[string]bool{
			"tw-mixed:72h":   true,
			"tw-covered:72h": true,
		},
	}

	var enforced []string
	err := EnforceLapsedMembers(
		t.Context(),
		store,
		nil,
		func(_ context.Context, _, _, twitchUserID, _ string) error {
			enforced = append(enforced, twitchUserID)
			return nil
		},
		slog.New(slog.DiscardHandler),
		Creator{ID: "c1", TwitchLogin: "alice", OwnerTelegramID: 100, SubscriptionEndGrace: SubscriptionEndGrace72h},
	)
	if err != nil {
		t.Fatalf("EnforceLapsedMembers() error = %v", err)
	}
	// tw-mixed is still tracked in -1001 (off), so reconcile must enforce even
	// though their 72h bucket for -1002 exists; tw-covered is only in -1002
	// which is covered by 72h and must be skipped.
	if !slices.Equal(enforced, []string{"tw-mixed"}) {
		t.Fatalf("enforced = %v, want [tw-mixed]", enforced)
	}
}
