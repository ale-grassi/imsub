package bot

import (
	"context"
	"log/slog"
	"testing"

	"imsub/internal/core"
	"imsub/internal/usecase"
)

type subscriptionStartViewerAccessService struct{}

func (subscriptionStartViewerAccessService) LoadIdentity(context.Context, int64) (core.UserIdentity, bool, error) {
	return core.UserIdentity{}, false, nil
}

func (subscriptionStartViewerAccessService) BuildJoinTargets(context.Context, int64, string) (core.JoinTargets, error) {
	return core.JoinTargets{}, nil
}

func (subscriptionStartViewerAccessService) BuildJoinTargetsForCreator(context.Context, string, int64, string) (core.JoinTargets, error) {
	return core.JoinTargets{}, nil
}

type subscriptionStartGraceStore struct {
	routeTestStore
	deleteGraceCalls int
}

func (s *subscriptionStartGraceStore) DeleteSubscriptionEndGrace(context.Context, string, string) error {
	s.deleteGraceCalls++
	return nil
}

func (s *subscriptionStartGraceStore) UpsertSubscriptionEndGrace(_ context.Context, job core.PendingSubscriptionEndGrace) (core.PendingSubscriptionEndGrace, error) {
	return job, nil
}

func TestHandleSubscriptionStartReturnsNilForUnlinkedTwitchUser(t *testing.T) {
	t.Parallel()

	store := &subscriptionStartGraceStore{}
	subSvc := core.NewSubscriptionService(store, nil)
	b := &Bot{
		store:           store,
		viewerAccess:    usecase.NewViewerAccessUseCase(subscriptionStartViewerAccessService{}, nil, nil),
		subscriptionEnd: usecase.NewSubscriptionEndUseCase(subSvc, nil),
		logger:          slog.Default(),
	}

	if err := b.HandleSubscriptionStart(t.Context(), "creator-1", "streamer1", "tw-1", "viewer1"); err != nil {
		t.Fatalf("HandleSubscriptionStart() error = %v, want nil", err)
	}
	if store.deleteGraceCalls != 0 {
		t.Fatalf("DeleteSubscriptionEndGrace calls = %d, want 0 for unlinked user", store.deleteGraceCalls)
	}
}

func TestHandleSubscriptionStartCancelsGraceForLinkedTwitchUser(t *testing.T) {
	t.Parallel()

	store := &subscriptionStartGraceStore{}
	store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 77,
		TwitchUserID:   "tw-77",
		TwitchLogin:    "viewer77",
	})
	subSvc := core.NewSubscriptionService(store, nil)
	b := &Bot{
		store:           store,
		viewerAccess:    usecase.NewViewerAccessUseCase(subscriptionStartViewerAccessService{}, nil, nil),
		subscriptionEnd: usecase.NewSubscriptionEndUseCase(subSvc, nil),
		logger:          slog.Default(),
	}

	if err := b.HandleSubscriptionStart(t.Context(), "creator-1", "streamer1", "tw-77", "viewer77"); err != nil {
		t.Fatalf("HandleSubscriptionStart() error = %v, want nil", err)
	}
	if store.deleteGraceCalls != 1 {
		t.Fatalf("DeleteSubscriptionEndGrace calls = %d, want 1 for linked user", store.deleteGraceCalls)
	}
}
