package twitch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/config"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func response(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func testConfig() config.Config {
	return config.Config{
		TwitchClientID:       "cid",
		TwitchClientSecret:   "csecret",
		PublicBaseURL:        "https://example.com",
		TwitchWebhookPath:    "/webhooks/twitch",
		TwitchEventSubSecret: "evt-secret",
	}
}

func TestExchangeCode(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	client := NewClient(cfg, &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodPost {
				t.Errorf("ExchangeCode request method = %q, want %q", req.Method, http.MethodPost)
			}
			if req.URL.Host != "id.twitch.tv" || req.URL.Path != "/oauth2/token" {
				t.Errorf("ExchangeCode request URL = %q, want host=%q path=%q", req.URL.String(), "id.twitch.tv", "/oauth2/token")
			}
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			raw := string(body)
			for _, needle := range []string{
				"client_id=cid",
				"client_secret=csecret",
				"grant_type=authorization_code",
				"code=abc",
				"code_verifier=verifier-123",
				"redirect_uri=https%3A%2F%2Fexample.com%2Fauth%2Fcallback",
			} {
				if !strings.Contains(raw, needle) {
					t.Errorf("ExchangeCode request body = %q, want substring %q", raw, needle)
				}
			}
			return response(http.StatusOK, `{"access_token":"at","refresh_token":"rt","scope":["s1"]}`), nil
		}),
	})

	got, err := client.ExchangeCode(t.Context(), "abc", "verifier-123")
	if err != nil {
		t.Fatalf("ExchangeCode returned error: %v", err)
	}
	want := core.TokenResponse{
		AccessToken:  "at",
		RefreshToken: "rt",
		Scope:        []string{"s1"},
	}
	if got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken || !slices.Equal(got.Scope, want.Scope) {
		t.Errorf("ExchangeCode(%q) = %+v, want %+v", "abc", got, want)
	}
}

func TestCreateEventSubAcceptedAndConflict(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	statuses := []int{http.StatusAccepted, http.StatusConflict}
	for _, status := range statuses {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()

			client := NewClient(cfg, &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.Method != http.MethodPost {
						t.Errorf("CreateEventSub request method = %q, want %q", req.Method, http.MethodPost)
					}
					if req.URL.Host != "api.twitch.tv" || req.URL.Path != "/helix/eventsub/subscriptions" {
						t.Errorf("CreateEventSub request URL = %q, want host=%q path=%q", req.URL.String(), "api.twitch.tv", "/helix/eventsub/subscriptions")
					}
					return response(status, `{"ok":true}`), nil
				}),
			})
			client.appToken = "app-token"
			client.appTokenExpires = time.Now().Add(time.Hour)

			err := client.CreateEventSub(t.Context(), "b1", core.EventTypeChannelSubscribe, "1")
			if err != nil {
				t.Fatalf("CreateEventSub(%d) error: %v", status, err)
			}
		})
	}
}

func TestEnabledEventSubTypesPagination(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	call := 0
	client := NewClient(cfg, &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			call++
			if req.Method != http.MethodGet {
				t.Errorf("EnabledEventSubTypes request method = %q, want %q", req.Method, http.MethodGet)
			}
			if req.URL.Host != "api.twitch.tv" || req.URL.Path != "/helix/eventsub/subscriptions" {
				t.Errorf("EnabledEventSubTypes request URL = %q, want host=%q path=%q", req.URL.String(), "api.twitch.tv", "/helix/eventsub/subscriptions")
			}
			if req.URL.Query().Get("user_id") != "111" {
				t.Errorf("EnabledEventSubTypes request user_id = %q, want %q", req.URL.Query().Get("user_id"), "111")
			}
			if got := req.URL.Query().Get("status"); got != "" {
				t.Errorf("EnabledEventSubTypes request status = %q, want empty", got)
			}
			switch call {
			case 1:
				return response(http.StatusOK, `{
					"data":[
						{"type":"channel.subscribe","status":"enabled","condition":{"broadcaster_user_id":"111"}},
						{"type":"channel.subscription.end","status":"webhook_callback_verification_pending","condition":{"broadcaster_user_id":"111"}}
					],
					"pagination":{"cursor":"c2"}
				}`), nil
			case 2:
				return response(http.StatusOK, `{
					"data":[{"type":"channel.subscription.end","status":"enabled","condition":{"broadcaster_user_id":"111"}}],
					"pagination":{"cursor":""}
				}`), nil
			default:
				t.Errorf("EnabledEventSubTypes request call count = %d, want <= 2", call)
				return nil, errors.New("unexpected call")
			}
		}),
	})
	client.appToken = "app-token"
	client.appTokenExpires = time.Now().Add(time.Hour)

	got, err := client.EnabledEventSubTypes(t.Context(), "111")
	if err != nil {
		t.Fatalf("EnabledEventSubTypes returned error: %v", err)
	}
	if !got[core.EventTypeChannelSubscribe] || !got[core.EventTypeChannelSubEnd] {
		t.Errorf("EnabledEventSubTypes(%q) = %#v, want subscribe and sub_end enabled", "111", got)
	}
}

func TestListSubscriberPageUnauthorized(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	client := NewClient(cfg, &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "api.twitch.tv" || req.URL.Path != "/helix/subscriptions" {
				t.Errorf("ListSubscriberPage request URL = %q, want host=%q path=%q", req.URL.String(), "api.twitch.tv", "/helix/subscriptions")
			}
			return response(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
		}),
	})

	_, _, err := client.ListSubscriberPage(t.Context(), "access", "broadcaster", "")
	if !errors.Is(err, core.ErrUnauthorized) {
		t.Errorf("ListSubscriberPage(%q, %q, %q) error = %v, want errors.Is(..., core.ErrUnauthorized)=true", "access", "broadcaster", "", err)
	}
}

func TestListSubscriberPageSuccess(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	client := NewClient(cfg, &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Query().Get("broadcaster_id") != "broadcaster" {
				t.Errorf("ListSubscriberPage request query broadcaster_id = %q, want %q", req.URL.Query().Get("broadcaster_id"), "broadcaster")
			}
			return response(http.StatusOK, `{
				"data":[{"user_id":"u1"},{"user_id":"u2"}],
				"pagination":{"cursor":"next"}
			}`), nil
		}),
	})

	userIDs, cursor, err := client.ListSubscriberPage(t.Context(), "access", "broadcaster", "")
	if err != nil {
		t.Fatalf("ListSubscriberPage returned error: %v", err)
	}
	if len(userIDs) != 2 || userIDs[0] != "u1" || userIDs[1] != "u2" {
		t.Errorf("ListSubscriberPage(%q, %q, %q) userIDs = %#v, want %#v", "access", "broadcaster", "", userIDs, []string{"u1", "u2"})
	}
	if cursor != "next" {
		t.Errorf("ListSubscriberPage(%q, %q, %q) cursor = %q, want %q", "access", "broadcaster", "", cursor, "next")
	}
}

func TestAppAuthTokenCachesUntilExpiry(t *testing.T) {
	t.Parallel()

	var tokenCalls atomic.Int32
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "id.twitch.tv" || req.URL.Path != "/oauth2/token" {
				t.Fatalf("unexpected URL %q", req.URL.String())
			}
			tokenCalls.Add(1)
			return response(http.StatusOK, `{"access_token":"app-1","expires_in":3600}`), nil
		}),
	})

	got1, err := client.appAuthToken(t.Context())
	if err != nil {
		t.Fatalf("appAuthToken() first error: %v", err)
	}
	got2, err := client.appAuthToken(t.Context())
	if err != nil {
		t.Fatalf("appAuthToken() second error: %v", err)
	}

	if got1 != "app-1" || got2 != "app-1" {
		t.Fatalf("appAuthToken() tokens = %q, %q, want app-1 both times", got1, got2)
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", tokenCalls.Load())
	}
}

func TestAppAuthTokenRefreshesWhenNearExpiry(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	now := base
	var tokenCalls atomic.Int32
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			call := tokenCalls.Add(1)
			switch call {
			case 1:
				return response(http.StatusOK, `{"access_token":"app-1","expires_in":3600}`), nil
			case 2:
				return response(http.StatusOK, `{"access_token":"app-2","expires_in":3600}`), nil
			default:
				t.Fatalf("unexpected token call #%d", call)
				return nil, errors.New("unexpected call")
			}
		}),
	})
	client.now = func() time.Time { return now }

	got1, err := client.appAuthToken(t.Context())
	if err != nil {
		t.Fatalf("appAuthToken() first error: %v", err)
	}

	now = base.Add(time.Hour - appTokenRefreshSkew + time.Second)
	got2, err := client.appAuthToken(t.Context())
	if err != nil {
		t.Fatalf("appAuthToken() refresh error: %v", err)
	}

	if got1 != "app-1" || got2 != "app-2" {
		t.Fatalf("appAuthToken() tokens = %q, %q, want app-1 then app-2", got1, got2)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("token endpoint calls = %d, want 2", tokenCalls.Load())
	}
}

func TestAppAuthTokenConcurrentRefreshCollapsesCalls(t *testing.T) {
	t.Parallel()

	var tokenCalls atomic.Int32
	release := make(chan struct{})
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host != "id.twitch.tv" {
				t.Fatalf("unexpected URL %q", req.URL.String())
			}
			tokenCalls.Add(1)
			<-release
			return response(http.StatusOK, `{"access_token":"app-1","expires_in":3600}`), nil
		}),
	})

	const callers = 8
	var wg sync.WaitGroup
	results := make(chan string, callers)
	errs := make(chan error, callers)
	for range callers {
		wg.Go(func() {
			token, err := client.appAuthToken(context.Background())
			if err != nil {
				errs <- err
				return
			}
			results <- token
		})
	}

	close(release)
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		t.Fatalf("appAuthToken() concurrent error: %v", err)
	}
	for token := range results {
		if token != "app-1" {
			t.Fatalf("appAuthToken() concurrent token = %q, want app-1", token)
		}
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("token endpoint calls = %d, want 1", tokenCalls.Load())
	}
}

func TestCreateEventSubUnauthorizedRefreshesAndRetries(t *testing.T) {
	t.Parallel()

	var (
		tokenCalls  int32
		createCalls int32
	)
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Host {
			case "id.twitch.tv":
				call := atomic.AddInt32(&tokenCalls, 1)
				if call == 1 {
					return response(http.StatusOK, `{"access_token":"stale-token","expires_in":3600}`), nil
				}
				if call == 2 {
					return response(http.StatusOK, `{"access_token":"fresh-token","expires_in":3600}`), nil
				}
				t.Fatalf("unexpected token call #%d", call)
				return nil, errors.New("unexpected token call")
			case "api.twitch.tv":
				call := atomic.AddInt32(&createCalls, 1)
				auth := req.Header.Get("Authorization")
				switch call {
				case 1:
					if auth != "Bearer stale-token" {
						t.Fatalf("first create auth = %q, want %q", auth, "Bearer stale-token")
					}
					return response(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
				case 2:
					if auth != "Bearer fresh-token" {
						t.Fatalf("second create auth = %q, want %q", auth, "Bearer fresh-token")
					}
					return response(http.StatusAccepted, `{"ok":true}`), nil
				default:
					t.Fatalf("unexpected create call #%d", call)
					return nil, errors.New("unexpected create call")
				}
			default:
				t.Fatalf("unexpected host %q", req.URL.Host)
				return nil, errors.New("unexpected host")
			}
		}),
	})

	err := client.CreateEventSub(t.Context(), "b1", core.EventTypeChannelSubscribe, "1")
	if err != nil {
		t.Fatalf("CreateEventSub() error: %v", err)
	}
	if atomic.LoadInt32(&tokenCalls) != 2 {
		t.Fatalf("token endpoint calls = %d, want 2", tokenCalls)
	}
	if atomic.LoadInt32(&createCalls) != 2 {
		t.Fatalf("create endpoint calls = %d, want 2", createCalls)
	}
}

func TestListSubscriberPageRetriesOnRateLimit(t *testing.T) {
	t.Parallel()

	base := time.Unix(1_700_000_000, 0)
	var calls atomic.Int32
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				resp := response(http.StatusTooManyRequests, "slow down")
				resp.Header.Set("Ratelimit-Reset", "1700000002")
				return resp, nil
			}
			return response(http.StatusOK, `{"data":[{"user_id":"u1"}],"pagination":{}}`), nil
		}),
	})
	client.now = func() time.Time { return base }
	var slept []time.Duration
	client.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}

	userIDs, _, err := client.ListSubscriberPage(t.Context(), "access", "broadcaster", "")
	if err != nil {
		t.Fatalf("ListSubscriberPage returned error: %v", err)
	}
	if len(userIDs) != 1 || userIDs[0] != "u1" {
		t.Fatalf("userIDs = %#v, want [u1]", userIDs)
	}
	if calls.Load() != 2 {
		t.Fatalf("transport calls = %d, want 2", calls.Load())
	}
	if len(slept) != 1 || slept[0] != 2*time.Second {
		t.Fatalf("sleeps = %v, want one sleep of 2s from Ratelimit-Reset", slept)
	}
}

func TestListSubscriberPageGivesUpAfterMaxRetries(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return response(http.StatusTooManyRequests, "slow down"), nil
		}),
	})
	client.sleep = func(context.Context, time.Duration) error { return nil }

	_, _, err := client.ListSubscriberPage(t.Context(), "access", "broadcaster", "")
	if err == nil {
		t.Fatal("ListSubscriberPage error = nil, want rate-limit failure")
	}
	if !errors.Is(err, errSubList) {
		t.Fatalf("error = %v, want wrapped errSubList", err)
	}
	if calls.Load() != helixMaxAttempts {
		t.Fatalf("transport calls = %d, want %d", calls.Load(), helixMaxAttempts)
	}
}

func TestListEventSubsRetriesOnServerError(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "/oauth2/token") {
				return response(http.StatusOK, `{"access_token":"app-token","expires_in":3600}`), nil
			}
			if calls.Add(1) == 1 {
				return response(http.StatusInternalServerError, "boom"), nil
			}
			return response(http.StatusOK, `{"data":[],"pagination":{}}`), nil
		}),
	})
	var slept []time.Duration
	client.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}

	if _, err := client.ListEventSubs(t.Context(), core.ListEventSubsOpts{}); err != nil {
		t.Fatalf("ListEventSubs returned error: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("helix calls = %d, want 2", calls.Load())
	}
	if len(slept) != 1 || slept[0] != helixRetryBaseDelay {
		t.Fatalf("sleeps = %v, want one base-delay back-off", slept)
	}
}

func TestListEventSubsStopsAtMaxPages(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return response(http.StatusOK, `{"data":[],"pagination":{"cursor":"same-cursor"}}`), nil
		}),
	})
	client.appToken = "app-token"
	client.appTokenExpires = time.Now().Add(time.Hour)

	_, err := client.ListEventSubs(t.Context(), core.ListEventSubsOpts{})
	if !errors.Is(err, errEventSubListPages) {
		t.Fatalf("ListEventSubs error = %v, want errors.Is(..., errEventSubListPages)=true", err)
	}
	if got := calls.Load(); got != eventSubListMaxPages {
		t.Fatalf("helix calls = %d, want %d", got, eventSubListMaxPages)
	}
}

func TestEnabledEventSubTypesStopsAtMaxPages(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			return response(http.StatusOK, `{"data":[],"pagination":{"cursor":"same-cursor"}}`), nil
		}),
	})
	client.appToken = "app-token"
	client.appTokenExpires = time.Now().Add(time.Hour)

	_, err := client.EnabledEventSubTypes(t.Context(), "111")
	if !errors.Is(err, errEventSubListPages) {
		t.Fatalf("EnabledEventSubTypes error = %v, want errors.Is(..., errEventSubListPages)=true", err)
	}
	if got := calls.Load(); got != eventSubListMaxPages {
		t.Fatalf("helix calls = %d, want %d", got, eventSubListMaxPages)
	}
}

type recordingSink struct {
	mu     sync.Mutex
	events []events.Event
}

func (r *recordingSink) Emit(_ context.Context, evt events.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, evt)
}

func (r *recordingSink) named(name string) []events.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]events.Event, 0, len(r.events))
	for _, evt := range r.events {
		if evt.Name == name {
			out = append(out, evt)
		}
	}
	return out
}

func TestHelixRetryEmitsObserverEvent(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				return response(http.StatusTooManyRequests, "slow down"), nil
			}
			return response(http.StatusOK, `{"data":[],"pagination":{}}`), nil
		}),
	})
	client.sleep = func(context.Context, time.Duration) error { return nil }
	sink := &recordingSink{}
	client.SetObserver(sink)

	if _, _, err := client.ListSubscriberPage(t.Context(), "access", "broadcaster", ""); err != nil {
		t.Fatalf("ListSubscriberPage returned error: %v", err)
	}
	retries := sink.named(events.NameTwitchHelixRetry)
	if len(retries) != 1 {
		t.Fatalf("helix retry events = %d, want 1", len(retries))
	}
	if got := retries[0].Fields["reason"]; got != "rate_limited" {
		t.Fatalf("retry reason = %q, want rate_limited", got)
	}
}

func TestRevokeToken(t *testing.T) {
	t.Parallel()

	var called bool
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			if req.Method != http.MethodPost {
				t.Errorf("RevokeToken method = %q, want POST", req.Method)
			}
			if req.URL.Host != "id.twitch.tv" || req.URL.Path != "/oauth2/revoke" {
				t.Errorf("RevokeToken URL = %q, want id.twitch.tv/oauth2/revoke", req.URL.String())
			}
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("read revoke body: %v", err)
			}
			raw := string(body)
			if !strings.Contains(raw, "client_id=cid") || !strings.Contains(raw, "token=tok-1") {
				t.Errorf("RevokeToken body = %q, want client_id=cid and token=tok-1", raw)
			}
			return response(http.StatusOK, ""), nil
		}),
	})

	if err := client.RevokeToken(t.Context(), ""); err != nil {
		t.Fatalf("RevokeToken(\"\") error = %v, want nil", err)
	}
	if called {
		t.Fatal("RevokeToken(\"\") made HTTP request, want no-op")
	}
	if err := client.RevokeToken(t.Context(), "tok-1"); err != nil {
		t.Fatalf("RevokeToken(tok-1) error = %v, want nil", err)
	}
	if !called {
		t.Fatal("RevokeToken(tok-1) did not call Twitch revoke endpoint")
	}

	t.Run("already_invalid_token_returns_sentinel", func(t *testing.T) {
		t.Parallel()
		for _, body := range []string{
			`{"status":400,"message":"Invalid token"}`,
			`{"status":400,"message":"token Invalid token"}`,
		} {
			c := NewClient(testConfig(), &http.Client{
				Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return response(http.StatusBadRequest, body), nil
				}),
			})
			err := c.RevokeToken(t.Context(), "expired-tok")
			if !errors.Is(err, core.ErrTokenAlreadyInvalid) {
				t.Fatalf("RevokeToken(%s) error = %v, want ErrTokenAlreadyInvalid", body, err)
			}
		}
	})

	t.Run("other_400_and_500_still_return_non_sentinel_error", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			code int
			body string
		}{
			{http.StatusBadRequest, `{"status":400,"message":"Invalid client_id"}`},
			{http.StatusBadRequest, `{"status":400,"message":"Invalid token_type"}`},
			{http.StatusBadRequest, `<html>invalid token</html>`},
			{http.StatusInternalServerError, `server error`},
		} {
			c := NewClient(testConfig(), &http.Client{
				Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
					return response(tc.code, tc.body), nil
				}),
			})
			err := c.RevokeToken(t.Context(), "tok-1")
			if err == nil {
				t.Fatalf("RevokeToken(status=%d, body=%q) error = nil, want non-nil", tc.code, tc.body)
			}
			if errors.Is(err, core.ErrTokenAlreadyInvalid) {
				t.Fatalf("RevokeToken(status=%d, body=%q) unexpectedly matched ErrTokenAlreadyInvalid: %v", tc.code, tc.body, err)
			}
		}
	})
}

func TestRefreshTokenInvalidRefreshReturnsSentinel(t *testing.T) {
	t.Parallel()

	c := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return response(http.StatusBadRequest, `{"status":400,"message":"Invalid refresh token"}`), nil
		}),
	})
	_, err := c.RefreshToken(t.Context(), "dead-refresh")
	if !errors.Is(err, core.ErrTokenAlreadyInvalid) {
		t.Fatalf("RefreshToken() error = %v, want ErrTokenAlreadyInvalid", err)
	}
}

func TestFetchUserRetriesOnTransient5xx(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	var slept time.Duration
	now := time.Unix(1_700_000_000, 0)
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				resp := response(http.StatusTooManyRequests, "rate limited")
				resp.Header.Set("Ratelimit-Reset", strconv.FormatInt(now.Add(20*time.Second).Unix(), 10))
				return resp, nil
			}
			return response(http.StatusOK, `{"data":[{"id":"u1","login":"alice","display_name":"Alice"}]}`), nil
		}),
	})
	client.now = func() time.Time { return now }
	client.sleep = func(_ context.Context, d time.Duration) error {
		slept = d
		return nil
	}

	id, login, display, err := client.FetchUser(t.Context(), "user-tok")
	if err != nil {
		t.Fatalf("FetchUser() error = %v, want nil", err)
	}
	if id != "u1" || login != "alice" || display != "Alice" || calls.Load() != 2 {
		t.Fatalf("FetchUser() = (%q, %q, %q) calls=%d, want (u1, alice, Alice) calls=2", id, login, display, calls.Load())
	}
	if slept != fetchUserRetryMaxDelay {
		t.Fatalf("FetchUser retry delay = %s, want capped %s", slept, fetchUserRetryMaxDelay)
	}
}

func TestCreateAppEventSubUsesClientIDCondition(t *testing.T) {
	t.Parallel()

	var gotBody string
	client := NewClient(testConfig(), &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			b, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			gotBody = string(b)
			return response(http.StatusAccepted, `{"ok":true}`), nil
		}),
	})
	client.appToken = "app-token"
	client.appTokenExpires = time.Now().Add(time.Hour)

	if err := client.CreateAppEventSub(t.Context(), core.EventTypeUserAuthorizationRevoke, "1"); err != nil {
		t.Fatalf("CreateAppEventSub() error = %v, want nil", err)
	}
	if !strings.Contains(gotBody, `"type":"user.authorization.revoke"`) || !strings.Contains(gotBody, `"client_id":"cid"`) {
		t.Fatalf("CreateAppEventSub body = %s, want type=user.authorization.revoke and client_id=cid", gotBody)
	}
}
