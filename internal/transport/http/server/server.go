package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"imsub/internal/events"
	"imsub/internal/platform/config"
	"imsub/internal/platform/observability"
	httphandlers "imsub/internal/transport/http/handlers"
)

type healthStore interface {
	Ping(ctx context.Context) error
}

// ReadinessChecker reports whether the app has completed startup.
// A nil ReadinessChecker is treated as always ready to preserve legacy behavior.
type ReadinessChecker interface {
	Ready() bool
}

const repoHomepageURL = "https://github.com/ale-grassi/imsub"

// Handlers groups route handlers consumed by the HTTP transport runtime.
type Handlers struct {
	OAuthStart      http.HandlerFunc
	TwitchCallback  http.HandlerFunc
	EventSubWebhook http.HandlerFunc
	TelegramWebhook http.HandlerFunc

	WebAppPage            http.HandlerFunc
	WebAppPageRedirect    http.HandlerFunc
	WebAppAsset           http.HandlerFunc
	WebAppStatus          http.HandlerFunc
	WebAppOAuthStart      http.HandlerFunc
	WebAppGroupHealth     http.HandlerFunc
	WebAppGroupPolicy     http.HandlerFunc
	WebAppGroupLanguage   http.HandlerFunc
	WebAppGroupMemberTags http.HandlerFunc
	WebAppGroupJoinAlerts http.HandlerFunc
	WebAppGroupGrace      http.HandlerFunc
	WebAppGroupUnregister http.HandlerFunc
	WebAppGrace           http.HandlerFunc
	WebAppBlocklist       http.HandlerFunc
}

// Dependencies configures HTTP server construction and lifecycle.
type Dependencies struct {
	Config    config.Config
	Store     healthStore
	Logger    *slog.Logger
	Metrics   *observability.Metrics
	Readiness ReadinessChecker
	Handlers  Handlers
}

func loggerOrDefault(logger *slog.Logger) *slog.Logger {
	if logger == nil {
		return slog.Default()
	}
	return logger
}

func newMux(deps Dependencies) *http.ServeMux {
	mux := http.NewServeMux()
	sensitiveLimiter := httphandlers.NewFixedWindowRateLimiter(120, 30, time.Minute)

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, repoHomepageURL, http.StatusFound)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if deps.Readiness != nil && !deps.Readiness.Ready() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("starting"))
			return
		}
		w.WriteHeader(http.StatusOK)
		// A write error here only means the client connection closed early.
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("GET /readyz", httphandlers.RateLimit(sensitiveLimiter, withForegroundOperation("http_readyz", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if deps.Readiness != nil && !deps.Readiness.Ready() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("starting"))
			return
		}
		checkCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := deps.Store.Ping(checkCtx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			// A write error here only means the client connection closed early.
			_, _ = w.Write([]byte("redis unreachable"))
			return
		}
		w.WriteHeader(http.StatusOK)
		// A write error here only means the client connection closed early.
		_, _ = w.Write([]byte("ok"))
	}))))
	// Rate-limit unauthenticated public endpoints only. Signed webhooks verify
	// Twitch HMAC signatures or Telegram secret tokens before doing real work
	// and arrive from small fixed IP pools, so sharing this limiter with public
	// routes lets public traffic starve webhooks and risks Twitch revocations.
	mux.Handle("GET /auth/start/{state}", httphandlers.RateLimit(sensitiveLimiter, withForegroundOperation("http_oauth_start", deps.Handlers.OAuthStart)))
	mux.Handle("GET /auth/callback", httphandlers.RateLimit(sensitiveLimiter, withForegroundOperation("http_oauth_callback", deps.Handlers.TwitchCallback)))
	mux.Handle("POST "+deps.Config.TwitchWebhookPath, withForegroundOperation("http_eventsub_webhook", deps.Handlers.EventSubWebhook))
	if deps.Config.TelegramWebhookSecret != "" {
		mux.Handle("POST "+deps.Config.TelegramWebhookPath, withForegroundOperation("http_telegram_webhook", deps.Handlers.TelegramWebhook))
	}
	if deps.Config.MetricsEnabled && deps.Metrics != nil && !useDedicatedMetricsServer(deps.Config, deps.Metrics) {
		mux.Handle("GET "+deps.Config.MetricsPath, deps.Metrics.Handler())
	}

	webAppLimiter := httphandlers.NewFixedWindowRateLimiter(600, 120, time.Minute)
	registerWebAppRoutes(mux, deps, webAppLimiter)

	return mux
}

func registerWebAppRoutes(mux *http.ServeMux, deps Dependencies, limiter *httphandlers.FixedWindowRateLimiter) {
	base := deps.Config.WebAppPath
	if base == "" || deps.Handlers.WebAppPage == nil {
		return
	}
	if deps.Handlers.WebAppPageRedirect != nil {
		mux.Handle("GET "+base, withForegroundOperation("http_webapp_page_redirect", deps.Handlers.WebAppPageRedirect))
	}
	mux.Handle("GET "+base+"/{$}", withForegroundOperation("http_webapp_page", deps.Handlers.WebAppPage))
	if deps.Handlers.WebAppAsset != nil {
		mux.Handle("GET "+base+"/assets/{file...}", withForegroundOperation("http_webapp_asset", deps.Handlers.WebAppAsset))
	}
	if deps.Handlers.WebAppStatus != nil {
		mux.Handle("GET "+base+"/api/status", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_status", deps.Handlers.WebAppStatus)))
	}
	if deps.Handlers.WebAppOAuthStart != nil {
		mux.Handle("POST "+base+"/api/oauth/start", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_oauth_start", deps.Handlers.WebAppOAuthStart)))
	}
	if deps.Handlers.WebAppGroupHealth != nil {
		mux.Handle("GET "+base+"/api/groups/{chatID}/health", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_group_health", deps.Handlers.WebAppGroupHealth)))
	}
	if deps.Handlers.WebAppGroupPolicy != nil {
		mux.Handle("PUT "+base+"/api/groups/{chatID}/policy", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_group_policy", deps.Handlers.WebAppGroupPolicy)))
	}
	if deps.Handlers.WebAppGroupLanguage != nil {
		mux.Handle("PUT "+base+"/api/groups/{chatID}/language", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_group_language", deps.Handlers.WebAppGroupLanguage)))
	}
	if deps.Handlers.WebAppGroupMemberTags != nil {
		mux.Handle("PUT "+base+"/api/groups/{chatID}/member-tags", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_group_member_tags", deps.Handlers.WebAppGroupMemberTags)))
	}
	if deps.Handlers.WebAppGroupJoinAlerts != nil {
		mux.Handle("PUT "+base+"/api/groups/{chatID}/join-alerts", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_group_join_alerts", deps.Handlers.WebAppGroupJoinAlerts)))
	}
	if deps.Handlers.WebAppGroupGrace != nil {
		mux.Handle("PUT "+base+"/api/groups/{chatID}/grace", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_group_grace", deps.Handlers.WebAppGroupGrace)))
	}
	if deps.Handlers.WebAppGroupUnregister != nil {
		mux.Handle("DELETE "+base+"/api/groups/{chatID}", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_group_unregister", deps.Handlers.WebAppGroupUnregister)))
	}
	if deps.Handlers.WebAppGrace != nil {
		mux.Handle("PUT "+base+"/api/grace", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_grace", deps.Handlers.WebAppGrace)))
	}
	if deps.Handlers.WebAppBlocklist != nil {
		mux.Handle("PUT "+base+"/api/blocklist", httphandlers.RateLimitJSON(limiter, withForegroundOperation("http_webapp_blocklist", deps.Handlers.WebAppBlocklist)))
	}
}

func useDedicatedMetricsServer(cfg config.Config, metrics *observability.Metrics) bool {
	return cfg.MetricsEnabled &&
		metrics != nil &&
		cfg.MetricsListenAddr != "" &&
		cfg.MetricsListenAddr != cfg.ListenAddr
}

func newMetricsHandler(deps Dependencies) http.Handler {
	mux := http.NewServeMux()
	if deps.Metrics != nil {
		mux.Handle("GET "+deps.Config.MetricsPath, deps.Metrics.Handler())
	}
	return httphandlers.RequestIDMiddleware(httphandlers.SecurityHeaders("", mux))
}

func withForegroundOperation(operation string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(events.WithForegroundOperationContext(r.Context(), operation)))
	})
}

// NewHandler constructs the configured HTTP handler stack without starting a
// network listener, enabling in-process dispatch in tests and cmd/imsub-sandbox.
func NewHandler(deps Dependencies) http.Handler {
	logger := loggerOrDefault(deps.Logger)

	handler := httphandlers.SecurityHeaders(deps.Config.WebAppPath, newMux(deps))
	if deps.Metrics != nil {
		quietRoutes := []string{"GET /healthz", "GET /readyz", "GET " + deps.Config.MetricsPath}
		handler = deps.Metrics.Middleware(logger, quietRoutes, handler)
	}
	return httphandlers.RequestIDMiddleware(handler)
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		MaxHeaderBytes:    64 << 10,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

// Run starts the HTTP server (and optional internal metrics server) and shuts
// them down when ctx is canceled.
func Run(ctx context.Context, deps Dependencies) error {
	logger := loggerOrDefault(deps.Logger)

	deps.Logger = logger
	mainSrv := newHTTPServer(deps.Config.ListenAddr, NewHandler(deps))
	servers := []*http.Server{mainSrv}
	names := []string{"http server"}
	if useDedicatedMetricsServer(deps.Config, deps.Metrics) {
		metricsSrv := newHTTPServer(deps.Config.MetricsListenAddr, newMetricsHandler(deps))
		servers = append(servers, metricsSrv)
		names = append(names, "metrics http server")
	}

	type serveResult struct {
		name string
		err  error
	}
	errCh := make(chan serveResult, len(servers))
	for i, srv := range servers {
		name := names[i]
		logger.Info(name+" listening", "addr", srv.Addr)
		go func() {
			errCh <- serveResult{name: name, err: srv.ListenAndServe()}
		}()
	}

	var triggerErr error
	exited := 0
	select {
	case res := <-errCh:
		exited++
		if res.err != nil && !errors.Is(res.err, http.ErrServerClosed) {
			triggerErr = fmt.Errorf("%s listen and serve: %w", res.name, res.err)
		}
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	var shutdownErrs []error
	for i, srv := range servers {
		if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			shutdownErrs = append(shutdownErrs, fmt.Errorf("shutdown %s: %w", names[i], err))
		}
	}
	for exited < len(servers) {
		res := <-errCh
		exited++
		if res.err != nil && !errors.Is(res.err, http.ErrServerClosed) && triggerErr == nil {
			triggerErr = fmt.Errorf("%s listen and serve on shutdown: %w", res.name, res.err)
		}
	}
	if triggerErr != nil {
		return triggerErr
	}
	if len(shutdownErrs) > 0 {
		return errors.Join(shutdownErrs...)
	}
	return nil
}
