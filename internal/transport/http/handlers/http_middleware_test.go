package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"imsub/internal/platform/httputil"
)

func TestClientIPResolution(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	req.RemoteAddr = "198.51.100.7:1234"
	if got := httputil.ClientIP(req); got != "198.51.100.7" {
		t.Fatalf("expected remote host ip, got %q", got)
	}

	req2 := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	req2.Header.Set("X-Forwarded-For", " 203.0.113.10 , 198.51.100.3")
	if got := httputil.ClientIP(req2); got != "203.0.113.10" {
		t.Fatalf("expected XFF first ip, got %q", got)
	}

	req3 := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	req3.Header.Set("Fly-Client-Ip", "192.0.2.44")
	req3.Header.Set("X-Forwarded-For", "203.0.113.10")
	if got := httputil.ClientIP(req3); got != "192.0.2.44" {
		t.Fatalf("expected Fly-Client-Ip precedence, got %q", got)
	}
}

func TestFixedWindowRateLimiter(t *testing.T) {
	t.Parallel()

	l := NewFixedWindowRateLimiter(2, 1, 50*time.Millisecond)
	if !l.Allow("1.1.1.1") {
		t.Fatal("first request should pass")
	}
	if l.Allow("1.1.1.1") {
		t.Fatal("second request for same IP should be blocked by per-IP limit")
	}
	if !l.Allow("2.2.2.2") {
		t.Fatal("second global slot should pass for another IP")
	}
	if l.Allow("3.3.3.3") {
		t.Fatal("global limit should block further requests")
	}

	time.Sleep(60 * time.Millisecond)
	if !l.Allow("1.1.1.1") {
		t.Fatal("window reset should allow request again")
	}
}

func TestSecurityHeaders(t *testing.T) {
	t.Parallel()

	h := SecurityHeaders("/app/creator", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing X-Content-Type-Options")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("missing X-Frame-Options")
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing Referrer-Policy")
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if csp == "" {
		t.Fatal("missing Content-Security-Policy")
	}
	if !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("non-webapp path CSP = %q, want frame-ancestors 'none' (must not be relaxed)", csp)
	}
}

func TestSecurityHeadersRelaxesPolicyOnlyUnderWebAppPrefix(t *testing.T) {
	t.Parallel()

	h := SecurityHeaders("/app/creator", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	webAppReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator/assets/app.js", nil)
	webAppRec := httptest.NewRecorder()
	h.ServeHTTP(webAppRec, webAppReq)

	webAppCSP := webAppRec.Header().Get("Content-Security-Policy")
	if strings.Contains(webAppCSP, "frame-ancestors 'none'") {
		t.Fatalf("webapp path CSP = %q, want frame-ancestors to allow Telegram embedding", webAppCSP)
	}
	if !strings.Contains(webAppCSP, "https://telegram.org") {
		t.Fatalf("webapp path CSP = %q, want telegram.org allowed in script-src", webAppCSP)
	}
	if webAppRec.Header().Get("X-Frame-Options") != "" {
		t.Fatalf("webapp path X-Frame-Options = %q, want unset (CSP frame-ancestors governs instead)", webAppRec.Header().Get("X-Frame-Options"))
	}

	otherReq := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", nil)
	otherRec := httptest.NewRecorder()
	h.ServeHTTP(otherRec, otherReq)

	otherCSP := otherRec.Header().Get("Content-Security-Policy")
	if !strings.Contains(otherCSP, "frame-ancestors 'none'") {
		t.Fatalf("non-webapp path CSP = %q, want unchanged strict policy", otherCSP)
	}
	if otherRec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("non-webapp path X-Frame-Options = %q, want DENY", otherRec.Header().Get("X-Frame-Options"))
	}
}

func TestRateLimit(t *testing.T) {
	t.Parallel()

	limiter := NewFixedWindowRateLimiter(1, 1, time.Minute)
	calls := 0
	h := RateLimit(limiter, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusNoContent)
	}))

	req1 := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	req1.RemoteAddr = "192.0.2.1:1111"
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusNoContent {
		t.Fatalf("unexpected first status: %d", rec1.Code)
	}

	req2 := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	req2.RemoteAddr = "192.0.2.2:2222"
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("unexpected second status: %d", rec2.Code)
	}
	if rec2.Header().Get("Retry-After") != "60" {
		t.Fatal("missing Retry-After header")
	}
	if calls != 1 {
		t.Fatalf("expected downstream handler called once, got %d", calls)
	}
}

func TestRequestIDContextHelpers(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	if httputil.RequestIDFromContext(ctx) != "" {
		t.Fatal("empty context should not have request_id")
	}
	ctx2 := httputil.WithRequestID(ctx, "abc123")
	if httputil.RequestIDFromContext(ctx2) != "abc123" {
		t.Fatal("expected stored request_id")
	}
	var nilCtx context.Context
	if httputil.WithRequestID(nilCtx, "x") != nil {
		t.Fatal("nil context should return nil")
	}
	if ctx3 := httputil.WithRequestID(ctx, ""); ctx3 != ctx {
		t.Fatal("empty rid should return original context")
	}
}

func TestNewRequestIDFormat(t *testing.T) {
	t.Parallel()

	rid := httputil.NewRequestID()
	if len(rid) != 32 {
		t.Fatalf("expected 32-char hex, got %d: %q", len(rid), rid)
	}
	for _, r := range rid {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			t.Fatalf("non-hex char %c in request id %q", r, rid)
		}
	}
}

func TestNewRequestIDUniqueness(t *testing.T) {
	t.Parallel()

	seen := make(map[string]struct{}, 50)
	for range 50 {
		rid := httputil.NewRequestID()
		if _, dup := seen[rid]; dup {
			t.Fatalf("duplicate request id: %q", rid)
		}
		seen[rid] = struct{}{}
	}
}

func TestRouteLabel(t *testing.T) {
	t.Parallel()

	if httputil.RouteLabel(nil) != "unknown" {
		t.Fatal("nil request should yield UNKNOWN")
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/foo", nil)
	if got := httputil.RouteLabel(req); got != "/foo" {
		t.Fatalf("expected /foo, got %q", got)
	}
}

func TestLabelOrUnknown(t *testing.T) {
	t.Parallel()

	if httputil.LabelOrUnknown("") != "unknown" {
		t.Fatal("empty should be unknown")
	}
	if httputil.LabelOrUnknown("  ") != "unknown" {
		t.Fatal("whitespace should be unknown")
	}
	if httputil.LabelOrUnknown("ok") != "ok" {
		t.Fatal("expected ok")
	}
}

func TestRequestIDMiddleware(t *testing.T) {
	t.Parallel()

	handler := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := httputil.RequestIDFromContext(r.Context())
		if rid == "" {
			t.Fatal("expected request id in context")
		}
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/x", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Header().Get("X-Request-Id") == "" {
		t.Fatal("expected X-Request-Id response header")
	}
}
