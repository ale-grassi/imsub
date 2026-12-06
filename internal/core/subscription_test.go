package core

import (
	"context"
	"errors"
	"testing"
	"time"
)

type subscriptionFakeStore struct {
	isCreatorSubscriberFn     func(ctx context.Context, creatorID, twitchUserID string) (bool, error)
	removeCreatorSubscriberFn func(ctx context.Context, creatorID, twitchUserID string) error
	getCreatorFn              func(ctx context.Context, creatorID string) (Creator, bool, error)
	listManagedGroupsFn       func(ctx context.Context, creatorID string) ([]ManagedGroup, error)
	resolveByTwitchFn         func(ctx context.Context, twitchUserID string) (int64, bool, error)
	getUserIdentityFn         func(ctx context.Context, telegramUserID int64) (UserIdentity, bool, error)
	upsertGraceFn             func(ctx context.Context, job PendingSubscriptionEndGrace) (PendingSubscriptionEndGrace, error)
	deleteGraceFn             func(ctx context.Context, creatorID, twitchUserID string) error
}

func (f *subscriptionFakeStore) IsCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) (bool, error) {
	if f.isCreatorSubscriberFn != nil {
		return f.isCreatorSubscriberFn(ctx, creatorID, twitchUserID)
	}
	return false, nil
}

func (f *subscriptionFakeStore) RemoveCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) error {
	if f.removeCreatorSubscriberFn != nil {
		return f.removeCreatorSubscriberFn(ctx, creatorID, twitchUserID)
	}
	return nil
}

func (f *subscriptionFakeStore) Creator(ctx context.Context, creatorID string) (Creator, bool, error) {
	if f.getCreatorFn != nil {
		return f.getCreatorFn(ctx, creatorID)
	}
	return Creator{}, false, nil
}

func (f *subscriptionFakeStore) ResolveTelegramUserIDByTwitch(ctx context.Context, twitchUserID string) (int64, bool, error) {
	if f.resolveByTwitchFn != nil {
		return f.resolveByTwitchFn(ctx, twitchUserID)
	}
	return 0, false, nil
}

func (f *subscriptionFakeStore) ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]ManagedGroup, error) {
	if f.listManagedGroupsFn != nil {
		return f.listManagedGroupsFn(ctx, creatorID)
	}
	return nil, nil
}

func (f *subscriptionFakeStore) UserIdentity(ctx context.Context, telegramUserID int64) (UserIdentity, bool, error) {
	if f.getUserIdentityFn != nil {
		return f.getUserIdentityFn(ctx, telegramUserID)
	}
	return UserIdentity{}, false, nil
}

func (f *subscriptionFakeStore) UpsertSubscriptionEndGrace(ctx context.Context, job PendingSubscriptionEndGrace) (PendingSubscriptionEndGrace, error) {
	if f.upsertGraceFn != nil {
		return f.upsertGraceFn(ctx, job)
	}
	return job, nil
}

func (f *subscriptionFakeStore) DeleteSubscriptionEndGrace(ctx context.Context, creatorID, twitchUserID string) error {
	if f.deleteGraceFn != nil {
		return f.deleteGraceFn(ctx, creatorID, twitchUserID)
	}
	return nil
}

func TestProcessEndFound(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		getCreatorFn: func(_ context.Context, creatorID string) (Creator, bool, error) {
			if creatorID != "c1" {
				t.Fatalf("getCreatorFn() creatorID = %q, want \"c1\"", creatorID)
			}
			return Creator{ID: "c1", TwitchLogin: "streamer1"}, true, nil
		},
		listManagedGroupsFn: func(_ context.Context, creatorID string) ([]ManagedGroup, error) {
			return []ManagedGroup{{ChatID: 123, CreatorID: creatorID, GroupName: "VIP"}}, nil
		},
		resolveByTwitchFn: func(_ context.Context, twitchUserID string) (int64, bool, error) {
			if twitchUserID != "tw-1" {
				t.Fatalf("resolveByTwitchFn() twitchUserID = %q, want \"tw-1\"", twitchUserID)
			}
			return 777, true, nil
		},
		getUserIdentityFn: func(_ context.Context, telegramUserID int64) (UserIdentity, bool, error) {
			if telegramUserID != 777 {
				t.Fatalf("getUserIdentityFn() telegramUserID = %d, want 777", telegramUserID)
			}
			return UserIdentity{TelegramUserID: 777, Language: "it"}, true, nil
		},
	}, nil)

	got, err := svc.ProcessEnd(t.Context(), "c1", "", "tw-1")
	if err != nil {
		t.Fatalf("ProcessEnd error: %v", err)
	}
	if !got.Found {
		t.Fatalf("ProcessEnd() Found = %t, want true", got.Found)
	}
	if got.TelegramUserID != 777 || len(got.ImmediateGroupChatIDs) != 1 || got.ImmediateGroupChatIDs[0] != 123 {
		t.Errorf("ProcessEnd() = %+v, want TelegramUserID=777, ImmediateGroupChatIDs=[123]", got)
	}
	if got.BroadcasterLogin != "streamer1" {
		t.Errorf("ProcessEnd() BroadcasterLogin = %q, want %q", got.BroadcasterLogin, "streamer1")
	}
	if !got.HasIdentityLang || got.IdentityLanguage != "it" {
		t.Errorf("ProcessEnd() Language = %+v, want HasIdentityLang=true, IdentityLanguage=\"it\"", got)
	}
}

func TestProcessEndNotFound(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		resolveByTwitchFn: func(context.Context, string) (int64, bool, error) {
			return 0, false, nil
		},
	}, nil)

	got, err := svc.ProcessEnd(t.Context(), "c1", "streamer1", "tw-1")
	if err != nil {
		t.Fatalf("ProcessEnd error: %v", err)
	}
	if got.Found {
		t.Fatalf("ProcessEnd() Found = %t, want false", got.Found)
	}
}

func TestProcessEndStoreError(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		resolveByTwitchFn: func(context.Context, string) (int64, bool, error) {
			return 0, false, errors.New("redis down")
		},
	}, nil)

	_, err := svc.ProcessEnd(t.Context(), "c1", "streamer1", "tw-1")
	if err == nil {
		t.Fatalf("ProcessEnd(%q, %q, %q) returned error nil, want error from removeByTwitchFn", "c1", "streamer1", "tw-1")
	}
}

func TestProcessEndRemoveSubscriberError(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		removeCreatorSubscriberFn: func(context.Context, string, string) error {
			return errors.New("remove subscriber failed")
		},
	}, nil)

	_, err := svc.ProcessEnd(t.Context(), "c1", "streamer1", "tw-1")
	if err == nil {
		t.Fatalf("ProcessEnd(%q, %q, %q) returned error nil, want error from RemoveCreatorSubscriber", "c1", "streamer1", "tw-1")
	}
}

func TestProcessEndGetCreatorError(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		getCreatorFn: func(context.Context, string) (Creator, bool, error) {
			return Creator{}, false, errors.New("creator lookup failed")
		},
	}, nil)

	_, err := svc.ProcessEnd(t.Context(), "c1", "streamer1", "tw-1")
	if err == nil {
		t.Fatalf("ProcessEnd(%q, %q, %q) returned error nil, want error from Creator lookup", "c1", "streamer1", "tw-1")
	}
}

func TestProcessEndGetIdentityError(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		getCreatorFn: func(_ context.Context, creatorID string) (Creator, bool, error) {
			return Creator{ID: creatorID}, true, nil
		},
		resolveByTwitchFn: func(context.Context, string) (int64, bool, error) {
			return 777, true, nil
		},
		getUserIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
			return UserIdentity{}, false, errors.New("identity lookup failed")
		},
	}, nil)

	_, err := svc.ProcessEnd(t.Context(), "c1", "streamer1", "tw-1")
	if err == nil {
		t.Fatalf("ProcessEnd(%q, %q, %q) returned error nil, want error from UserIdentity lookup", "c1", "streamer1", "tw-1")
	}
}

func TestProcessEndGodUserStillRemovesSubscriberStateButSuppressesEffects(t *testing.T) {
	t.Parallel()

	removedSubscriber := false
	identityLookedUp := false
	svc := NewSubscriptionService(&subscriptionFakeStore{
		removeCreatorSubscriberFn: func(context.Context, string, string) error {
			removedSubscriber = true
			return nil
		},
		getCreatorFn: func(_ context.Context, creatorID string) (Creator, bool, error) {
			return Creator{ID: creatorID, TwitchLogin: "creator"}, true, nil
		},
		listManagedGroupsFn: func(_ context.Context, creatorID string) ([]ManagedGroup, error) {
			return []ManagedGroup{{ChatID: 100, CreatorID: creatorID, GroupName: "VIP"}}, nil
		},
		resolveByTwitchFn: func(context.Context, string) (int64, bool, error) {
			return 777, true, nil
		},
		getUserIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
			identityLookedUp = true
			return UserIdentity{Language: "it"}, true, nil
		},
	}, NewGodAccessChecker(777))

	got, err := svc.ProcessEnd(t.Context(), "c1", "creator", "tw-1")
	if err != nil {
		t.Fatalf("ProcessEnd() error = %v", err)
	}
	if !removedSubscriber {
		t.Fatal("RemoveCreatorSubscriber was not called, want subscriber state cleanup")
	}
	if identityLookedUp {
		t.Fatal("UserIdentity was called, want god-path suppression before identity lookup")
	}
	if got.Found {
		t.Fatalf("ProcessEnd() Found = %t, want false for suppressed god user", got.Found)
	}
}

func TestPrepareEndFromReconcileSkipsConcurrentResubscribeWithoutDeletingSub(t *testing.T) {
	t.Parallel()

	removedSub := false
	svc := NewSubscriptionService(&subscriptionFakeStore{
		isCreatorSubscriberFn: func(context.Context, string, string) (bool, error) {
			return true, nil
		},
		removeCreatorSubscriberFn: func(context.Context, string, string) error {
			removedSub = true
			return nil
		},
	}, nil)

	got, err := svc.PrepareEndFromReconcile(t.Context(), "c1", "creator", "tw-1", "viewer")
	if err != nil {
		t.Fatalf("PrepareEndFromReconcile() error = %v", err)
	}
	if got.Found {
		t.Fatalf("PrepareEndFromReconcile() Found = true, want false when viewer resubscribed concurrently")
	}
	if removedSub {
		t.Fatal("PrepareEndFromReconcile() called RemoveCreatorSubscriber, want untouched subscriber set")
	}
}

func TestPrepareEndFoundResult(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		getCreatorFn: func(_ context.Context, creatorID string) (Creator, bool, error) {
			return Creator{ID: creatorID, TwitchLogin: "creator_login"}, true, nil
		},
		listManagedGroupsFn: func(_ context.Context, creatorID string) ([]ManagedGroup, error) {
			return []ManagedGroup{{ChatID: 100, CreatorID: creatorID, GroupName: "VIP"}}, nil
		},
		resolveByTwitchFn: func(context.Context, string) (int64, bool, error) {
			return 10, true, nil
		},
		getUserIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
			return UserIdentity{Language: "it-IT"}, true, nil
		},
	}, nil)

	got, err := svc.PrepareEnd(t.Context(), "c1", "creator", "u1", "viewer_login")
	if err != nil {
		t.Fatalf("PrepareEnd error: %v", err)
	}
	if !got.Found {
		t.Fatalf("PrepareEnd() Found = %t, want true", got.Found)
	}
	if got.Language != "it" {
		t.Errorf("PrepareEnd() Language = %q, want %q", got.Language, "it")
	}
	if got.ViewerLogin != "viewer_login" || got.BroadcasterLogin != "creator" {
		t.Errorf("PrepareEnd() = %+v, want ViewerLogin=\"viewer_login\", BroadcasterLogin=\"creator\"", got)
	}
}

func TestPrepareEndGraceResult(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	var saved PendingSubscriptionEndGrace
	svc := NewSubscriptionService(&subscriptionFakeStore{
		getCreatorFn: func(_ context.Context, creatorID string) (Creator, bool, error) {
			return Creator{ID: creatorID, TwitchLogin: "creator_login", SubscriptionEndGrace: SubscriptionEndGrace24h}, true, nil
		},
		listManagedGroupsFn: func(_ context.Context, creatorID string) ([]ManagedGroup, error) {
			return []ManagedGroup{{ChatID: 100, CreatorID: creatorID, GroupName: "VIP"}}, nil
		},
		resolveByTwitchFn: func(context.Context, string) (int64, bool, error) {
			return 10, true, nil
		},
		getUserIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
			return UserIdentity{Language: "it-IT"}, true, nil
		},
		upsertGraceFn: func(_ context.Context, job PendingSubscriptionEndGrace) (PendingSubscriptionEndGrace, error) {
			saved = job
			return job, nil
		},
	}, nil)
	svc.now = func() time.Time { return now }

	got, err := svc.PrepareEnd(t.Context(), "c1", "creator", "u1", "viewer_login")
	if err != nil {
		t.Fatalf("PrepareEnd error: %v", err)
	}
	if len(got.ImmediateGroupChatIDs) != 0 || len(got.GraceBuckets) != 1 {
		t.Fatalf("PrepareEnd() = %+v, want 0 immediate groups and 1 grace bucket", got)
	}
	if got.GraceBuckets[0].Grace != SubscriptionEndGrace24h || !got.GraceBuckets[0].DueAt.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("PrepareEnd() grace bucket = %+v, want 24h due %v", got.GraceBuckets[0], now.Add(24*time.Hour))
	}
	if saved.TelegramUserID != 10 || saved.ViewerLogin != "viewer_login" || saved.Grace != SubscriptionEndGrace24h {
		t.Fatalf("saved grace job = %+v, want telegram user 10, viewer login, grace=24h", saved)
	}
}

func TestPrepareEndNotFound(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		resolveByTwitchFn: func(context.Context, string) (int64, bool, error) {
			return 0, false, nil
		},
	}, nil)

	got, err := svc.PrepareEnd(t.Context(), "c1", "creator", "u1", "viewer")
	if err != nil {
		t.Fatalf("PrepareEnd error: %v", err)
	}
	if got.Found {
		t.Fatalf("PrepareEnd() Found = %t, want false", got.Found)
	}
}

func TestPrepareEndPropagatesError(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		resolveByTwitchFn: func(context.Context, string) (int64, bool, error) {
			return 0, false, errors.New("boom")
		},
	}, nil)

	_, err := svc.PrepareEnd(t.Context(), "c1", "creator", "u1", "viewer")
	if err == nil {
		t.Fatalf("PrepareEnd(%q, %q, %q, %q) returned error nil, want error from removeByTwitchFn", "c1", "creator", "u1", "viewer")
	}
}

func TestCancelGraceDeletesGrace(t *testing.T) {
	t.Parallel()

	var gotCreator, gotTwitchUser string
	svc := NewSubscriptionService(&subscriptionFakeStore{
		deleteGraceFn: func(_ context.Context, creatorID, twitchUserID string) error {
			gotCreator, gotTwitchUser = creatorID, twitchUserID
			return nil
		},
	}, nil)

	if err := svc.CancelGrace(t.Context(), "c1", "u1"); err != nil {
		t.Fatalf("CancelGrace(%q, %q) returned error: %v", "c1", "u1", err)
	}
	if gotCreator != "c1" || gotTwitchUser != "u1" {
		t.Fatalf("DeleteSubscriptionEndGrace called with (%q, %q), want (%q, %q)", gotCreator, gotTwitchUser, "c1", "u1")
	}
}

func TestCancelGracePropagatesStoreError(t *testing.T) {
	t.Parallel()

	svc := NewSubscriptionService(&subscriptionFakeStore{
		deleteGraceFn: func(context.Context, string, string) error {
			return errors.New("boom")
		},
	}, nil)

	err := svc.CancelGrace(t.Context(), "c1", "u1")
	if err == nil {
		t.Fatalf("CancelGrace(%q, %q) returned error nil, want error from deleteGraceFn", "c1", "u1")
	}
}
