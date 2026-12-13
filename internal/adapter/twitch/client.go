package twitch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/config"
)

var (
	errTokenExchange       = errors.New("token exchange failed")
	errEmptyToken          = errors.New("empty access token in response")
	errEmptyRefresh        = errors.New("empty refresh token")
	errTokenRefresh        = errors.New("refresh token failed")
	errTokenRevoke         = errors.New("revoke token failed")
	errEmptyRefreshedToken = errors.New("empty refreshed access token")
	errUsersEndpoint       = errors.New("users endpoint failed")
	errNoUserData          = errors.New("no user data returned by Twitch")
	errAppToken            = errors.New("app token failed")
	errEmptyAppToken       = errors.New("empty app access token")
	errEventSubCreate      = errors.New("eventsub create failed")
	errEventSubList        = errors.New("eventsub list failed")
	errEventSubDelete      = errors.New("eventsub delete failed")
	errSubList             = errors.New("subscriptions list failed")
	errBannedUsersList     = errors.New("banned users list failed")
	errEventSubListPages   = errors.New("eventsub list exceeded max pagination pages")
)

const appTokenRefreshSkew = 30 * time.Second

// eventSubListMaxPages bounds EventSub subscription list pagination so a
// non-terminating cursor (Twitch bug or malformed response) can't hang the
// calling background job indefinitely.
const eventSubListMaxPages = 100

const (
	// Bounds on Helix request attempts: one initial try plus retries on 429
	// and transient 5xx responses. Every Helix call in this package tolerates
	// a duplicate send (create treats 409 as success, delete treats 404 as
	// success, the rest are reads).
	helixMaxAttempts       = 3
	helixRetryBaseDelay    = time.Second
	helixRetryMaxDelay     = 30 * time.Second
	fetchUserMaxAttempts   = 2
	fetchUserRetryMaxDelay = 2 * time.Second
)

var _ core.TwitchAPI = (*Client)(nil)

// Client is the production Twitch API client that makes real HTTP calls.
type Client struct {
	cfg      config.Config
	client   *http.Client
	now      func() time.Time
	sleep    func(ctx context.Context, d time.Duration) error
	observer events.EventSink

	appTokenMu      sync.Mutex
	appToken        string
	appTokenExpires time.Time
	appTokenFetchCh chan struct{}
}

// SetObserver wires metrics/observability hooks into Helix request handling.
func (c *Client) SetObserver(observer events.EventSink) {
	if c == nil {
		return
	}
	c.observer = observer
}

// NewClient creates a Twitch API client backed by real HTTP requests.
func NewClient(cfg config.Config, client *http.Client) *Client {
	return &Client{
		cfg:    cfg,
		client: client,
		now:    time.Now,
		sleep:  sleepContext,
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("context done: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}

// doHelixRequest sends the built request, retrying a bounded number of times
// on rate limiting (429, honoring Ratelimit-Reset) and transient 5xx
// responses. The final response is returned unretried for the caller's normal
// status handling.
func (c *Client) doHelixRequest(ctx context.Context, build func() (*http.Request, error)) (*http.Response, error) {
	return c.doHelixRequestWithBudget(ctx, helixMaxAttempts, helixRetryMaxDelay, build)
}

func (c *Client) doHelixRequestWithBudget(ctx context.Context, maxAttempts int, maxDelay time.Duration, build func() (*http.Request, error)) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		req, err := build()
		if err != nil {
			return nil, err
		}
		resp, err := c.client.Do(req) // #nosec G704 -- request builders only target fixed Twitch API endpoints
		if err != nil {
			return nil, fmt.Errorf("do helix request: %w", err)
		}
		if attempt >= maxAttempts || !isRetryableHelixStatus(resp.StatusCode) {
			return resp, nil
		}
		delay := min(helixRetryDelay(resp.Header, c.now(), attempt), maxDelay)
		_ = resp.Body.Close()
		if c.observer != nil {
			reason := "server_error"
			if resp.StatusCode == http.StatusTooManyRequests {
				reason = "rate_limited"
			}
			c.observer.Emit(ctx, events.Event{
				Name:     events.NameTwitchHelixRetry,
				Fields:   map[string]string{"reason": reason},
				Duration: delay,
			})
		}
		if err := c.sleep(ctx, delay); err != nil {
			return nil, fmt.Errorf("wait for twitch retry: %w", err)
		}
	}
}

func isRetryableHelixStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

// helixRetryDelay derives the wait before a retry from the Ratelimit-Reset
// header (unix seconds) when present, otherwise linear back-off per attempt.
func helixRetryDelay(headers http.Header, now time.Time, attempt int) time.Duration {
	if reset := headers.Get("Ratelimit-Reset"); reset != "" {
		if unix, err := strconv.ParseInt(reset, 10, 64); err == nil {
			return min(max(time.Unix(unix, 0).Sub(now), 0), helixRetryMaxDelay)
		}
	}
	return helixRetryBaseDelay * time.Duration(attempt)
}

func responseBodyString(resp *http.Response) (string, error) {
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response body: %w", err)
	}
	return string(b), nil
}

func (c *Client) postOAuthToken(ctx context.Context, values url.Values, endpointErr error) (core.TokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://id.twitch.tv/oauth2/token", strings.NewReader(values.Encode()))
	if err != nil {
		return core.TokenResponse{}, fmt.Errorf("create oauth token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.client.Do(req) // #nosec G704 -- req URL is a fixed Twitch endpoint built in this package
	if err != nil {
		return core.TokenResponse{}, fmt.Errorf("do oauth token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, readErr := responseBodyString(resp)
		if readErr != nil {
			return core.TokenResponse{}, fmt.Errorf("%w: status %d: read body: %w", endpointErr, resp.StatusCode, readErr)
		}
		if errors.Is(endpointErr, errTokenRefresh) && isInvalidRefreshTokenResponse(resp.StatusCode, body) {
			return core.TokenResponse{}, fmt.Errorf("%w: %w: status %d: %s", endpointErr, core.ErrTokenAlreadyInvalid, resp.StatusCode, body)
		}
		return core.TokenResponse{}, fmt.Errorf("%w: status %d: %s", endpointErr, resp.StatusCode, body)
	}

	var tr core.TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tr); err != nil {
		return core.TokenResponse{}, fmt.Errorf("decode oauth token response: %w", err)
	}
	return tr, nil
}

func (c *Client) appTokenValidLocked(now time.Time) bool {
	return c.appToken != "" && now.Add(appTokenRefreshSkew).Before(c.appTokenExpires)
}

func (c *Client) cacheAppTokenLocked(token string, expiresIn int) {
	c.appToken = token
	if expiresIn > 0 {
		c.appTokenExpires = c.now().Add(time.Duration(expiresIn) * time.Second)
		return
	}
	c.appTokenExpires = time.Time{}
}

func (c *Client) invalidateAppToken(token string) {
	c.appTokenMu.Lock()
	defer c.appTokenMu.Unlock()
	if token != "" && c.appToken != token {
		return
	}
	c.appToken = ""
	c.appTokenExpires = time.Time{}
}

func (c *Client) fetchAppToken(ctx context.Context) (string, error) {
	values := url.Values{}
	values.Set("client_id", c.cfg.TwitchClientID)
	values.Set("client_secret", c.cfg.TwitchClientSecret)
	values.Set("grant_type", "client_credentials")

	out, err := c.postOAuthToken(ctx, values, errAppToken)
	if err != nil {
		return "", err
	}
	if out.AccessToken == "" {
		return "", errEmptyAppToken
	}

	c.appTokenMu.Lock()
	c.cacheAppTokenLocked(out.AccessToken, out.ExpiresIn)
	c.appTokenMu.Unlock()
	return out.AccessToken, nil
}

func (c *Client) appAuthToken(ctx context.Context) (string, error) {
	for {
		now := c.now()

		c.appTokenMu.Lock()
		if c.appTokenValidLocked(now) {
			token := c.appToken
			c.appTokenMu.Unlock()
			return token, nil
		}

		previousToken := c.appToken
		previousExpiry := c.appTokenExpires
		if waitCh := c.appTokenFetchCh; waitCh != nil {
			c.appTokenMu.Unlock()
			select {
			case <-ctx.Done():
				return "", fmt.Errorf("wait for app token refresh: %w", ctx.Err())
			case <-waitCh:
				continue
			}
		}

		waitCh := make(chan struct{})
		c.appTokenFetchCh = waitCh
		c.appTokenMu.Unlock()

		token, err := c.fetchAppToken(ctx)

		c.appTokenMu.Lock()
		c.appTokenFetchCh = nil
		close(waitCh)
		c.appTokenMu.Unlock()

		if err == nil {
			return token, nil
		}
		if previousToken != "" && now.Before(previousExpiry) {
			return previousToken, nil
		}
		return "", err
	}
}

func (c *Client) doAppAuthenticatedRequest(ctx context.Context, build func(token string) (*http.Request, error)) (*http.Response, error) {
	token, err := c.appAuthToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("get app token: %w", err)
	}

	resp, err := c.doHelixRequest(ctx, func() (*http.Request, error) { return build(token) })
	if err != nil {
		return nil, fmt.Errorf("do app-authenticated request: %w", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		return resp, nil
	}
	_ = resp.Body.Close()

	c.invalidateAppToken(token)
	token, err = c.appAuthToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("refresh app token after unauthorized: %w", err)
	}

	resp, err = c.doHelixRequest(ctx, func() (*http.Request, error) { return build(token) })
	if err != nil {
		return nil, fmt.Errorf("retry app-authenticated request: %w", err)
	}
	return resp, nil
}

// ExchangeCode implements the core.TwitchAPI interface.
func (c *Client) ExchangeCode(ctx context.Context, code, codeVerifier string) (core.TokenResponse, error) {
	values := url.Values{}
	values.Set("client_id", c.cfg.TwitchClientID)
	values.Set("client_secret", c.cfg.TwitchClientSecret)
	values.Set("code", code)
	values.Set("grant_type", "authorization_code")
	values.Set("redirect_uri", c.cfg.PublicBaseURL+"/auth/callback")
	if codeVerifier != "" {
		values.Set("code_verifier", codeVerifier)
	}

	tr, err := c.postOAuthToken(ctx, values, errTokenExchange)
	if err != nil {
		return core.TokenResponse{}, err
	}
	if tr.AccessToken == "" {
		return core.TokenResponse{}, errEmptyToken
	}
	return tr, nil
}

// RevokeToken invalidates a Twitch OAuth access or refresh token via
// POST https://id.twitch.tv/oauth2/revoke.
func (c *Client) RevokeToken(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	values := url.Values{}
	values.Set("client_id", c.cfg.TwitchClientID)
	values.Set("token", token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://id.twitch.tv/oauth2/revoke", strings.NewReader(values.Encode()))
	if err != nil {
		return fmt.Errorf("create oauth revoke request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.client.Do(req) // #nosec G704 -- req URL is a fixed Twitch endpoint built in this package
	if err != nil {
		return fmt.Errorf("do oauth revoke request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusOK {
		return nil
	}
	body, readErr := responseBodyString(resp)
	if readErr != nil {
		return fmt.Errorf("%w: status %d: read body: %w", errTokenRevoke, resp.StatusCode, readErr)
	}
	// Twitch returns HTTP 400 with "Invalid token" (or "token Invalid token")
	// when the token is expired, already revoked, or unsupported by /oauth2/revoke.
	// Return a typed sentinel so callers can distinguish an already-invalid access
	// token (and refresh+revoke if a live refresh token exists) from real failures.
	if isInvalidTokenRevokeResponse(resp.StatusCode, body) {
		return fmt.Errorf("%w: status %d: %s", core.ErrTokenAlreadyInvalid, resp.StatusCode, body)
	}
	return fmt.Errorf("%w: status %d: %s", errTokenRevoke, resp.StatusCode, body)
}

func isInvalidTokenRevokeResponse(statusCode int, body string) bool {
	if statusCode != http.StatusBadRequest {
		return false
	}
	var errResp struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(body), &errResp); err != nil {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(errResp.Message))
	return msg == "invalid token" || msg == "token invalid token"
}

func isInvalidRefreshTokenResponse(statusCode int, body string) bool {
	if statusCode != http.StatusBadRequest {
		return false
	}
	var errResp struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal([]byte(body), &errResp); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(errResp.Message), "invalid refresh token")
}

// RefreshToken implements the core.TwitchAPI interface.
func (c *Client) RefreshToken(ctx context.Context, refreshToken string) (core.TokenResponse, error) {
	if refreshToken == "" {
		return core.TokenResponse{}, errEmptyRefresh
	}

	values := url.Values{}
	values.Set("client_id", c.cfg.TwitchClientID)
	values.Set("client_secret", c.cfg.TwitchClientSecret)
	values.Set("grant_type", "refresh_token")
	values.Set("refresh_token", refreshToken)

	tr, err := c.postOAuthToken(ctx, values, errTokenRefresh)
	if err != nil {
		return core.TokenResponse{}, err
	}
	if tr.AccessToken == "" {
		return core.TokenResponse{}, errEmptyRefreshedToken
	}
	return tr, nil
}

// FetchUser implements the core.TwitchAPI interface. Uses a tighter retry
// budget than background Helix calls so OAuth callbacks stay well inside the
// HTTP server's WriteTimeout.
func (c *Client) FetchUser(ctx context.Context, userToken string) (id, login, displayName string, err error) {
	resp, err := c.doHelixRequestWithBudget(ctx, fetchUserMaxAttempts, fetchUserRetryMaxDelay, func() (*http.Request, error) {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.twitch.tv/helix/users", nil)
		if reqErr != nil {
			return nil, fmt.Errorf("create users request: %w", reqErr)
		}
		req.Header.Set("Authorization", "Bearer "+userToken)
		req.Header.Set("Client-Id", c.cfg.TwitchClientID)
		return req, nil
	})
	if err != nil {
		return "", "", "", fmt.Errorf("do users request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, readErr := responseBodyString(resp)
		if readErr != nil {
			return "", "", "", fmt.Errorf("%w: status %d: read body: %w", errUsersEndpoint, resp.StatusCode, readErr)
		}
		return "", "", "", fmt.Errorf("%w: status %d: %s", errUsersEndpoint, resp.StatusCode, body)
	}

	var ur UsersResponse
	if err := json.NewDecoder(resp.Body).Decode(&ur); err != nil {
		return "", "", "", fmt.Errorf("decode users response: %w", err)
	}
	if len(ur.Data) == 0 {
		return "", "", "", errNoUserData
	}
	return ur.Data[0].ID, ur.Data[0].Login, ur.Data[0].DisplayName, nil
}

// CreateEventSub implements the core.TwitchAPI interface.
func (c *Client) CreateEventSub(ctx context.Context, broadcasterID, eventType, version string) error {
	return c.createEventSubWithCondition(ctx, eventType, version, map[string]string{
		"broadcaster_user_id": broadcasterID,
	})
}

// CreateAppEventSub creates an application-scoped EventSub webhook subscription
// conditioned on this app's client_id (for example user.authorization.revoke).
func (c *Client) CreateAppEventSub(ctx context.Context, eventType, version string) error {
	return c.createEventSubWithCondition(ctx, eventType, version, map[string]string{
		"client_id": c.cfg.TwitchClientID,
	})
}

func (c *Client) createEventSubWithCondition(ctx context.Context, eventType, version string, condition map[string]string) error {
	payload := map[string]any{
		"type":      eventType,
		"version":   version,
		"condition": condition,
		"transport": map[string]string{
			"method":   "webhook",
			"callback": c.cfg.PublicBaseURL + c.cfg.TwitchWebhookPath,
			"secret":   c.cfg.TwitchEventSubSecret,
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal eventsub payload: %w", err)
	}

	resp, err := c.doAppAuthenticatedRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.twitch.tv/helix/eventsub/subscriptions", bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("create eventsub request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Client-Id", c.cfg.TwitchClientID)
		req.Header.Set("Content-Type", "application/json")
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("do eventsub request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusConflict {
		return nil
	}
	respBody, readErr := responseBodyString(resp)
	if readErr != nil {
		return fmt.Errorf("%w: status %d: read body: %w", errEventSubCreate, resp.StatusCode, readErr)
	}
	return fmt.Errorf("%w: status %d: %s", errEventSubCreate, resp.StatusCode, respBody)
}

// EnabledEventSubTypes implements the core.TwitchAPI interface.
func (c *Client) EnabledEventSubTypes(ctx context.Context, creatorID string) (map[string]bool, error) {
	found := map[string]bool{
		core.EventTypeChannelSubscribe: false,
		core.EventTypeChannelSubEnd:    false,
	}
	var cursor string
	for page := 0; ; page++ {
		if page >= eventSubListMaxPages {
			return nil, fmt.Errorf("%w: creator %s", errEventSubListPages, creatorID)
		}
		endpoint := "https://api.twitch.tv/helix/eventsub/subscriptions?first=100"
		endpoint += "&user_id=" + url.QueryEscape(creatorID)
		if cursor != "" {
			endpoint += "&after=" + url.QueryEscape(cursor)
		}
		resp, err := c.doAppAuthenticatedRequest(ctx, func(token string) (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
			if err != nil {
				return nil, fmt.Errorf("create eventsub list request: %w", err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Client-Id", c.cfg.TwitchClientID)
			return req, nil
		})
		if err != nil {
			return nil, fmt.Errorf("do eventsub list request: %w", err)
		}
		if resp.StatusCode != http.StatusOK {
			body, readErr := responseBodyString(resp)
			_ = resp.Body.Close()
			if readErr != nil {
				return nil, fmt.Errorf("%w: status %d: read body: %w", errEventSubList, resp.StatusCode, readErr)
			}
			return nil, fmt.Errorf("%w: status %d: %s", errEventSubList, resp.StatusCode, body)
		}

		var list EventSubListResponse
		err = json.NewDecoder(resp.Body).Decode(&list)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("decode eventsub list response: %w", err)
		}
		for _, sub := range list.Data {
			if sub.Status != "enabled" {
				continue
			}
			if sub.Condition.BroadcasterUserID != creatorID {
				continue
			}
			if _, ok := found[sub.Type]; ok {
				found[sub.Type] = true
			}
		}
		if found[core.EventTypeChannelSubscribe] && found[core.EventTypeChannelSubEnd] {
			return found, nil
		}
		if list.Pagination.Cursor == "" {
			return found, nil
		}
		cursor = list.Pagination.Cursor
	}
}

// ListEventSubs implements the core.TwitchAPI interface.
func (c *Client) ListEventSubs(ctx context.Context, opts core.ListEventSubsOpts) ([]core.EventSubSubscription, error) {
	var all []core.EventSubSubscription
	var cursor string
	for page := 0; ; page++ {
		if page >= eventSubListMaxPages {
			return nil, fmt.Errorf("%w: user %s", errEventSubListPages, opts.UserID)
		}
		endpoint := "https://api.twitch.tv/helix/eventsub/subscriptions?first=100"
		if opts.UserID != "" {
			endpoint += "&user_id=" + url.QueryEscape(opts.UserID)
		}
		if cursor != "" {
			endpoint += "&after=" + url.QueryEscape(cursor)
		}
		resp, err := c.doAppAuthenticatedRequest(ctx, func(token string) (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
			if err != nil {
				return nil, fmt.Errorf("create eventsub list request: %w", err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Client-Id", c.cfg.TwitchClientID)
			return req, nil
		})
		if err != nil {
			return nil, fmt.Errorf("do eventsub list request: %w", err)
		}
		if resp.StatusCode != http.StatusOK {
			body, readErr := responseBodyString(resp)
			_ = resp.Body.Close()
			if readErr != nil {
				return nil, fmt.Errorf("%w: status %d: read body: %w", errEventSubList, resp.StatusCode, readErr)
			}
			return nil, fmt.Errorf("%w: status %d: %s", errEventSubList, resp.StatusCode, body)
		}

		var list EventSubListResponse
		err = json.NewDecoder(resp.Body).Decode(&list)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("decode eventsub list response: %w", err)
		}
		for _, sub := range list.Data {
			all = append(all, core.EventSubSubscription{
				ID:            sub.ID,
				Status:        sub.Status,
				Type:          sub.Type,
				BroadcasterID: sub.Condition.BroadcasterUserID,
				ClientID:      sub.Condition.ClientID,
			})
		}
		if list.Pagination.Cursor == "" {
			break
		}
		cursor = list.Pagination.Cursor
	}
	return all, nil
}

// DeleteEventSub implements the core.TwitchAPI interface.
func (c *Client) DeleteEventSub(ctx context.Context, subscriptionID string) error {
	endpoint := "https://api.twitch.tv/helix/eventsub/subscriptions?id=" + url.QueryEscape(subscriptionID)
	resp, err := c.doAppAuthenticatedRequest(ctx, func(token string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("create eventsub delete request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Client-Id", c.cfg.TwitchClientID)
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("do eventsub delete request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	body, readErr := responseBodyString(resp)
	if readErr != nil {
		return fmt.Errorf("%w: status %d: read body: %w", errEventSubDelete, resp.StatusCode, readErr)
	}
	return fmt.Errorf("%w: status %d: %s", errEventSubDelete, resp.StatusCode, body)
}

// ListSubscriberPage implements the core.TwitchAPI interface.
func (c *Client) ListSubscriberPage(ctx context.Context, accessToken, broadcasterID, cursor string) ([]string, string, error) {
	endpoint := fmt.Sprintf("https://api.twitch.tv/helix/subscriptions?broadcaster_id=%s&first=100", url.QueryEscape(broadcasterID))
	if cursor != "" {
		endpoint += "&after=" + url.QueryEscape(cursor)
	}
	resp, err := c.doHelixRequest(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("create subscriptions request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
		req.Header.Set("Client-Id", c.cfg.TwitchClientID)
		return req, nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("do subscriptions request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, "", fmt.Errorf("subscriptions list status 401: %w", core.ErrUnauthorized)
	}
	if resp.StatusCode != http.StatusOK {
		body, readErr := responseBodyString(resp)
		if readErr != nil {
			return nil, "", fmt.Errorf("%w: status %d: read body: %w", errSubList, resp.StatusCode, readErr)
		}
		return nil, "", fmt.Errorf("%w: status %d: %s", errSubList, resp.StatusCode, body)
	}

	var sr SubscriptionsResponse
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		return nil, "", fmt.Errorf("decode subscriptions response: %w", err)
	}
	userIDs := make([]string, 0, len(sr.Data))
	for _, sub := range sr.Data {
		userIDs = append(userIDs, sub.UserID)
	}
	return userIDs, sr.Pagination.Cursor, nil
}

// ListBannedUserPage implements the core.TwitchAPI interface.
func (c *Client) ListBannedUserPage(ctx context.Context, accessToken, broadcasterID, cursor string) ([]string, string, error) {
	endpoint := fmt.Sprintf("https://api.twitch.tv/helix/moderation/banned?broadcaster_id=%s&first=100", url.QueryEscape(broadcasterID))
	if cursor != "" {
		endpoint += "&after=" + url.QueryEscape(cursor)
	}
	resp, err := c.doHelixRequest(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("create banned users request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
		req.Header.Set("Client-Id", c.cfg.TwitchClientID)
		return req, nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("do banned users request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, "", fmt.Errorf("banned users list status 401: %w", core.ErrUnauthorized)
	}
	if resp.StatusCode != http.StatusOK {
		body, readErr := responseBodyString(resp)
		if readErr != nil {
			return nil, "", fmt.Errorf("%w: status %d: read body: %w", errBannedUsersList, resp.StatusCode, readErr)
		}
		return nil, "", fmt.Errorf("%w: status %d: %s", errBannedUsersList, resp.StatusCode, body)
	}

	var br BannedUsersResponse
	if err := json.NewDecoder(resp.Body).Decode(&br); err != nil {
		return nil, "", fmt.Errorf("decode banned users response: %w", err)
	}
	userIDs := make([]string, 0, len(br.Data))
	for _, item := range br.Data {
		if item.ExpiresAt != "" {
			continue
		}
		userIDs = append(userIDs, item.UserID)
	}
	return userIDs, br.Pagination.Cursor, nil
}
