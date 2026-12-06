package webapp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/config"
)

type oauthStateStoreStub struct {
	savedState   string
	savedPayload core.OAuthStatePayload
	err          error
}

func (s *oauthStateStoreStub) SaveOAuthState(_ context.Context, state string, payload core.OAuthStatePayload, _ time.Duration) error {
	if s.err != nil {
		return s.err
	}
	s.savedState = state
	s.savedPayload = payload
	return nil
}

func TestHandleOAuthStartOK(t *testing.T) {
	t.Parallel()

	store := &oauthStateStoreStub{}
	ctrl := New(Dependencies{
		Config:          config.Config{TelegramBotToken: testBotToken, PublicBaseURL: "https://example.com"},
		OAuthStateStore: store,
	})

	req := authedRequest(t, http.MethodPost, "/app/creator/api/oauth/start", nil)
	rec := httptest.NewRecorder()
	ctrl.OAuthStart(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "https://example.com/auth/start/") {
		t.Fatalf("body = %s, want oauth_url pointing at /auth/start/", rec.Body.String())
	}
	if store.savedPayload.Mode != core.OAuthModeCreator || store.savedPayload.TelegramUserID != 42 || !store.savedPayload.Reconnect {
		t.Fatalf("saved payload = %+v", store.savedPayload)
	}
	if store.savedState == "" {
		t.Fatal("no state saved")
	}
	if store.savedPayload.CodeVerifier == "" {
		t.Fatal("no PKCE code_verifier saved")
	}
}
