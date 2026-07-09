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

type blocklistTogglerStub struct {
	toggleFn func(context.Context, int64, bool) (core.Creator, int, error)
}

func (s blocklistTogglerStub) ToggleBlocklistSync(ctx context.Context, ownerTelegramID int64, enabled bool) (core.Creator, int, error) {
	return s.toggleFn(ctx, ownerTelegramID, enabled)
}

func TestHandleBlocklistUpdated(t *testing.T) {
	t.Parallel()

	toggler := blocklistTogglerStub{
		toggleFn: func(context.Context, int64, bool) (core.Creator, int, error) {
			return core.Creator{ID: "c1", BlocklistSyncEnabled: true}, 5, nil
		},
	}
	uc := usecase.NewCreatorBlocklistUpdateUseCase(toggler, nil)
	ctrl := newController(t, Dependencies{Blocklist: uc})

	req := authedRequest(t, http.MethodPut, "/app/creator/api/blocklist", []byte(`{"enabled":true}`))
	rec := httptest.NewRecorder()
	ctrl.Blocklist(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"synced_count":5`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleBlocklistMissingScopes(t *testing.T) {
	t.Parallel()

	toggler := blocklistTogglerStub{
		toggleFn: func(context.Context, int64, bool) (core.Creator, int, error) {
			return core.Creator{}, 0, core.ErrCreatorBlocklistScopeMissing
		},
	}
	uc := usecase.NewCreatorBlocklistUpdateUseCase(toggler, nil)
	ctrl := newController(t, Dependencies{Blocklist: uc})

	req := authedRequest(t, http.MethodPut, "/app/creator/api/blocklist", []byte(`{"enabled":true}`))
	rec := httptest.NewRecorder()
	ctrl.Blocklist(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusConflict)
	}
}

func TestHandleBlocklistMalformedBody(t *testing.T) {
	t.Parallel()

	toggler := blocklistTogglerStub{
		toggleFn: func(context.Context, int64, bool) (core.Creator, int, error) { return core.Creator{}, 0, nil },
	}
	uc := usecase.NewCreatorBlocklistUpdateUseCase(toggler, nil)
	ctrl := newController(t, Dependencies{Blocklist: uc})

	req := authedRequest(t, http.MethodPut, "/app/creator/api/blocklist", []byte(`not-json`))
	rec := httptest.NewRecorder()
	ctrl.Blocklist(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}
