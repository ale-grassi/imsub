package bot

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/ratelimit"
	telegramclient "imsub/internal/transport/telegram/client"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
)

type subscriptionStartViewerAccessService struct {
	identity          core.UserIdentity
	buildForCreatorFn func(context.Context, string, int64, string) (core.JoinTargets, error)
}

func (s subscriptionStartViewerAccessService) LoadIdentity(context.Context, int64) (core.UserIdentity, bool, error) {
	if s.identity.TelegramUserID != 0 {
		return s.identity, true, nil
	}
	return core.UserIdentity{}, false, nil
}

func (subscriptionStartViewerAccessService) BuildJoinTargets(context.Context, int64, string) (core.JoinTargets, error) {
	return core.JoinTargets{}, nil
}

func (s subscriptionStartViewerAccessService) BuildJoinTargetsForCreator(ctx context.Context, creatorID string, tgID int64, twID string) (core.JoinTargets, error) {
	if s.buildForCreatorFn != nil {
		return s.buildForCreatorFn(ctx, creatorID, tgID, twID)
	}
	return core.JoinTargets{}, nil
}

type subscriptionStartGraceStore struct {
	routeTestStore
	deleteGraceCalls int
	upsertedGrace    int
}

func (s *subscriptionStartGraceStore) DeleteSubscriptionEndGrace(context.Context, string, string) error {
	s.deleteGraceCalls++
	return nil
}

func (s *subscriptionStartGraceStore) UpsertSubscriptionEndGrace(_ context.Context, job core.PendingSubscriptionEndGrace) (core.PendingSubscriptionEndGrace, error) {
	s.upsertedGrace++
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
	if err := b.WaitBackground(t.Context()); err != nil {
		t.Fatalf("WaitBackground() error = %v", err)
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
	if err := b.WaitBackground(t.Context()); err != nil {
		t.Fatalf("WaitBackground() error = %v", err)
	}
}

func TestHandleSubscriptionStartDetachesFollowUpFromRequestContext(t *testing.T) {
	t.Parallel()

	store := &subscriptionStartGraceStore{}
	store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 88,
		TwitchUserID:   "tw-88",
		TwitchLogin:    "viewer88",
	})

	gate := make(chan struct{})
	ctxErrCh := make(chan error, 1)
	viewerSvc := subscriptionStartViewerAccessService{
		identity: core.UserIdentity{
			TelegramUserID: 88,
			TwitchUserID:   "tw-88",
			TwitchLogin:    "viewer88",
		},
		buildForCreatorFn: func(ctx context.Context, _ string, _ int64, _ string) (core.JoinTargets, error) {
			<-gate
			ctxErrCh <- ctx.Err()
			return core.JoinTargets{}, nil
		},
	}

	subSvc := core.NewSubscriptionService(store, nil)
	b := &Bot{
		store:           store,
		viewerAccess:    usecase.NewViewerAccessUseCase(viewerSvc, nil, nil),
		subscriptionEnd: usecase.NewSubscriptionEndUseCase(subSvc, nil),
		logger:          slog.Default(),
	}

	reqCtx, cancelReq := context.WithCancel(t.Context())
	// Must return immediately while LoadAccessForCreator is blocked on gate.
	if err := b.HandleSubscriptionStart(reqCtx, "creator-1", "streamer1", "tw-88", "viewer88"); err != nil {
		t.Fatalf("HandleSubscriptionStart() error = %v, want nil", err)
	}
	// Cancel request context immediately (simulating Twitch closing HTTP conn).
	cancelReq()
	close(gate)

	select {
	case bgErr := <-ctxErrCh:
		if bgErr != nil {
			t.Fatalf("background LoadAccessForCreator ctx.Err() = %v, want nil (detached from request ctx)", bgErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for detached subscription start follow-up")
	}

	waitCtx, waitCancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer waitCancel()
	if err := b.WaitBackground(waitCtx); err != nil {
		t.Fatalf("WaitBackground() error = %v", err)
	}
}

type blockingTelegramCaller struct {
	gate     <-chan struct{}
	ctxErrCh chan<- error
}

func (c blockingTelegramCaller) Call(ctx context.Context, _ string, _ *telegoapi.RequestData) (*telegoapi.Response, error) {
	<-c.gate
	c.ctxErrCh <- ctx.Err()
	raw, _ := json.Marshal(telego.Message{MessageID: 1})
	return &telegoapi.Response{Ok: true, Result: raw}, nil
}

func TestHandleSubscriptionEndDetachesTelegramActionsFromRequestContext(t *testing.T) {
	t.Parallel()

	store := &subscriptionStartGraceStore{}
	store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 99,
		TwitchUserID:   "tw-99",
		TwitchLogin:    "viewer99",
	})
	store.setOwnedCreator(core.Creator{
		ID:                   "creator-1",
		TwitchLogin:          "streamer1",
		OwnerTelegramID:      1,
		SubscriptionEndGrace: core.SubscriptionEndGrace24h,
	})
	store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10099,
		CreatorID: "creator-1",
		GroupName: "VIP",
	})

	gate := make(chan struct{})
	ctxErrCh := make(chan error, 1)
	tgBot, err := telego.NewBot("123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ123456789", telego.WithAPICaller(blockingTelegramCaller{
		gate:     gate,
		ctxErrCh: ctxErrCh,
	}))
	if err != nil {
		t.Fatalf("telego.NewBot failed: %v", err)
	}
	limiter := ratelimit.NewRateLimiter(1000, 0)
	t.Cleanup(limiter.Close)

	subSvc := core.NewSubscriptionService(store, nil)
	b := &Bot{
		store:           store,
		subscriptionEnd: usecase.NewSubscriptionEndUseCase(subSvc, nil),
		telegramClient:  telegramclient.New(tgBot, limiter, nil),
		logger:          slog.Default(),
	}

	reqCtx, cancelReq := context.WithCancel(t.Context())
	// Prepare runs synchronously (recording grace job), while Telegram DM runs detached.
	if err := b.HandleSubscriptionEnd(reqCtx, "creator-1", "streamer1", "tw-99", "viewer99"); err != nil {
		t.Fatalf("HandleSubscriptionEnd() error = %v, want nil", err)
	}
	if store.upsertedGrace != 1 {
		t.Fatalf("UpsertSubscriptionEndGrace calls = %d, want 1 before webhook returns", store.upsertedGrace)
	}
	cancelReq()
	close(gate)

	select {
	case bgErr := <-ctxErrCh:
		if bgErr != nil {
			t.Fatalf("background subscription-end sendMsg ctx.Err() = %v, want nil", bgErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for detached subscription end DM")
	}

	waitCtx, waitCancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer waitCancel()
	if err := b.WaitBackground(waitCtx); err != nil {
		t.Fatalf("WaitBackground() error = %v", err)
	}
}
