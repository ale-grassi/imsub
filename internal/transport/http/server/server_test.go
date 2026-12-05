package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"imsub/internal/platform/config"
	"imsub/internal/platform/observability"
)

type fakeHealthStore struct {
	pingErr   error
	pingCalls int
}

func (f *fakeHealthStore) Ping(_ context.Context) error {
	f.pingCalls++
	return f.pingErr
}

func testDeps(store healthStore) Dependencies {
	return Dependencies{
		Config: config.Config{
			TwitchWebhookPath:   "/webhooks/twitch",
			TelegramWebhookPath: "/webhooks/telegram",
			MetricsPath:         "/metrics",
			MetricsEnabled:      false,
		},
		Store: store,
		Handlers: Handlers{
			OAuthStart: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
			TwitchCallback: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			},
			EventSubWebhook: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
			TelegramWebhook: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) },
		},
	}
}

func TestNewHandlerHealthzOK(t *testing.T) {
	t.Parallel()

	store := &fakeHealthStore{pingErr: errors.New("redis down")}
	deps := testDeps(store)
	handler := newHandler(deps, nil)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("newHandler(...).ServeHTTP(GET /healthz).StatusCode = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.String() != "ok" {
		t.Errorf("newHandler(...).ServeHTTP(GET /healthz).Body = %q, want %q", rec.Body.String(), "ok")
	}
	if store.pingCalls != 0 {
		t.Errorf("GET /healthz pingCalls = %d, want 0 (liveness-only)", store.pingCalls)
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Error("newHandler(...).ServeHTTP(GET /healthz).Header(\"X-Request-Id\") is empty, want non-empty")
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("newHandler(...).ServeHTTP(GET /healthz).Header(%q) = %q, want %q", "X-Content-Type-Options", rec.Header().Get("X-Content-Type-Options"), "nosniff")
	}
}

func TestNewHandlerRootRedirectsToRepoHomepage(t *testing.T) {
	t.Parallel()

	deps := testDeps(&fakeHealthStore{})
	handler := newHandler(deps, nil)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("newHandler(...).ServeHTTP(GET /).StatusCode = %d, want %d", rec.Code, http.StatusFound)
	}
	if got := rec.Header().Get("Location"); got != repoHomepageURL {
		t.Errorf("newHandler(...).ServeHTTP(GET /).Header(%q) = %q, want %q", "Location", got, repoHomepageURL)
	}
}

type fakeReadiness struct{ ready bool }

func (f fakeReadiness) Ready() bool { return f.ready }

func TestNewHandlerHealthzNotReady(t *testing.T) {
	t.Parallel()

	deps := testDeps(&fakeHealthStore{})
	deps.Readiness = fakeReadiness{ready: false}
	handler := newHandler(deps, nil)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("StatusCode = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if rec.Body.String() != "starting" {
		t.Errorf("Body = %q, want %q", rec.Body.String(), "starting")
	}
}

func TestNewHandlerReadyzGateAndRedis(t *testing.T) {
	t.Parallel()

	store := &fakeHealthStore{}
	deps := testDeps(store)
	deps.Readiness = fakeReadiness{ready: true}
	handler := newHandler(deps, nil)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Errorf("status/body = %d/%q, want 200/ok", rec.Code, rec.Body.String())
	}
	if store.pingCalls != 1 {
		t.Errorf("GET /readyz pingCalls = %d, want 1", store.pingCalls)
	}
}

func TestNewHandlerReadyzStoreError(t *testing.T) {
	t.Parallel()

	deps := testDeps(&fakeHealthStore{pingErr: errors.New("redis down")})
	handler := newHandler(deps, nil)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("newHandler(...).ServeHTTP(GET /readyz).StatusCode = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	if rec.Body.String() != "redis unreachable" {
		t.Errorf("newHandler(...).ServeHTTP(GET /readyz).Body = %q, want %q", rec.Body.String(), "redis unreachable")
	}
}

func TestNewHandlerTelegramWebhookRouteGate(t *testing.T) {
	t.Parallel()

	t.Run("telegram_webhook_disabled_without_secret", func(t *testing.T) {
		t.Parallel()

		deps := testDeps(&fakeHealthStore{})
		deps.Config.TelegramWebhookSecret = ""
		handler := newHandler(deps, nil)

		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, deps.Config.TelegramWebhookPath, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("newHandler(...).ServeHTTP(POST %s).StatusCode = %d, want %d", deps.Config.TelegramWebhookPath, rec.Code, http.StatusMethodNotAllowed)
		}
	})

	t.Run("telegram_webhook_enabled_with_secret", func(t *testing.T) {
		t.Parallel()

		deps := testDeps(&fakeHealthStore{})
		deps.Config.TelegramWebhookSecret = "secret"
		handler := newHandler(deps, nil)

		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, deps.Config.TelegramWebhookPath, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Errorf("newHandler(...).ServeHTTP(POST %s).StatusCode = %d, want %d", deps.Config.TelegramWebhookPath, rec.Code, http.StatusNoContent)
		}
	})
}

func TestNewHandlerMetricsRoute(t *testing.T) {
	t.Parallel()

	deps := testDeps(&fakeHealthStore{})
	deps.Config.MetricsEnabled = true
	deps.Metrics = observability.New()
	handler := newHandler(deps, nil)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, deps.Config.MetricsPath, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("newHandler(...).ServeHTTP(GET %s).StatusCode = %d, want %d", deps.Config.MetricsPath, rec.Code, http.StatusOK)
	}
	if rec.Body.Len() == 0 {
		t.Errorf("newHandler(...).ServeHTTP(GET %s).BodyLen = %d, want > 0", deps.Config.MetricsPath, rec.Body.Len())
	}
}

func TestDedicatedMetricsServerSeparatesPublicAndInternalHandlers(t *testing.T) {
	t.Parallel()

	deps := testDeps(&fakeHealthStore{})
	deps.Config.ListenAddr = ":8080"
	deps.Config.MetricsListenAddr = ":9091"
	deps.Config.MetricsEnabled = true
	deps.Metrics = observability.New()

	publicHandler := newHandler(deps, nil)
	pubReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, deps.Config.MetricsPath, nil)
	pubRec := httptest.NewRecorder()
	publicHandler.ServeHTTP(pubRec, pubReq)
	if pubRec.Code != http.StatusFound {
		t.Errorf("public handler GET %s status = %d, want %d", deps.Config.MetricsPath, pubRec.Code, http.StatusFound)
	}
	if got := pubRec.Header().Get("Location"); got != repoHomepageURL {
		t.Errorf("public handler GET %s Location = %q, want %q", deps.Config.MetricsPath, got, repoHomepageURL)
	}
	if strings.Contains(pubRec.Body.String(), "go_goroutines") {
		t.Errorf("public handler GET %s unexpectedly exposed metrics payload", deps.Config.MetricsPath)
	}

	metricsHandler := newMetricsHandler(deps)
	metReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, deps.Config.MetricsPath, nil)
	metRec := httptest.NewRecorder()
	metricsHandler.ServeHTTP(metRec, metReq)
	if metRec.Code != http.StatusOK {
		t.Errorf("metrics handler GET %s status = %d, want %d", deps.Config.MetricsPath, metRec.Code, http.StatusOK)
	}
	if !strings.Contains(metRec.Body.String(), "go_goroutines") {
		t.Errorf("metrics handler GET %s body missing expected metrics series", deps.Config.MetricsPath)
	}
	if strings.Contains(metRec.Body.String(), `route="GET /metrics"`) {
		t.Errorf("metrics handler GET %s polluted HTTP request metrics", deps.Config.MetricsPath)
	}

	healthReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", nil)
	healthRec := httptest.NewRecorder()
	metricsHandler.ServeHTTP(healthRec, healthReq)
	if healthRec.Code != http.StatusNotFound {
		t.Errorf("metrics handler GET /healthz status = %d, want %d", healthRec.Code, http.StatusNotFound)
	}
}
