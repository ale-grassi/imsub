package webapp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"imsub/internal/core"
	"imsub/internal/usecase"
)

type graceStoreStub struct {
	ownedCreatorFn func(context.Context, int64) (core.Creator, bool, error)
	updateGraceFn  func(context.Context, string, core.SubscriptionEndGrace) error
}

func (s graceStoreStub) OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error) {
	return s.ownedCreatorFn(ctx, ownerTelegramID)
}

func (s graceStoreStub) UpdateCreatorSubscriptionEndGrace(ctx context.Context, creatorID string, grace core.SubscriptionEndGrace) error {
	return s.updateGraceFn(ctx, creatorID, grace)
}

func TestHandleGraceUpdated(t *testing.T) {
	t.Parallel()

	store := graceStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1", SubscriptionEndGrace: core.SubscriptionEndGraceOff}, true, nil
		},
		updateGraceFn: func(context.Context, string, core.SubscriptionEndGrace) error { return nil },
	}
	uc := usecase.NewCreatorGraceUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{Grace: uc})

	req := authedRequest(t, http.MethodPut, "/app/creator/api/grace", []byte(`{"grace":"48h"}`))
	rec := httptest.NewRecorder()
	ctrl.Grace(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleGraceNotRegistered(t *testing.T) {
	t.Parallel()

	store := graceStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) { return core.Creator{}, false, nil },
		updateGraceFn:  func(context.Context, string, core.SubscriptionEndGrace) error { return nil },
	}
	uc := usecase.NewCreatorGraceUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{Grace: uc})

	req := authedRequest(t, http.MethodPut, "/app/creator/api/grace", []byte(`{"grace":"48h"}`))
	rec := httptest.NewRecorder()
	ctrl.Grace(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestHandleGraceMalformedBody(t *testing.T) {
	t.Parallel()

	store := graceStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) { return core.Creator{ID: "c1"}, true, nil },
		updateGraceFn:  func(context.Context, string, core.SubscriptionEndGrace) error { return nil },
	}
	uc := usecase.NewCreatorGraceUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{Grace: uc})

	req := authedRequest(t, http.MethodPut, "/app/creator/api/grace", []byte(`not-json`))
	rec := httptest.NewRecorder()
	ctrl.Grace(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}
