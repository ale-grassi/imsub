package twitchfake

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"imsub/internal/core"
)

const eventSubStatusEnabled = "enabled"

var (
	errInvalidSandboxCode = errors.New("twitchfake: invalid sandbox oauth code")
	errUnknownUser        = errors.New("twitchfake: unknown twitch user")
	errPageCursorInvalid  = errors.New("twitchfake: invalid pagination cursor")
)

// User represents a simulated Twitch account.
type User struct {
	ID          string `json:"id"`
	Login       string `json:"login"`
	DisplayName string `json:"display_name"`
}

// TokenRecord represents an issued OAuth access or refresh token.
type TokenRecord struct {
	UserID  string   `json:"user_id"`
	Scopes  []string `json:"scopes"`
	Expired bool     `json:"expired"`
	Revoked bool     `json:"revoked"`
}

// Snapshot captures the full mutable Twitch fake state for UI rendering and snapshots.
type Snapshot struct {
	Users         []User                      `json:"users"`
	Subscribers   map[string][]string         `json:"subscribers"`
	Bans          map[string][]string         `json:"bans"`
	EventSubs     []core.EventSubSubscription `json:"eventsubs"`
	AccessTokens  map[string]TokenRecord      `json:"access_tokens"`
	RefreshTokens map[string]TokenRecord      `json:"refresh_tokens"`
	RevokedTokens []string                    `json:"revoked_tokens"`
}

// Client implements app.TwitchPort with deterministic in-memory state.
type Client struct {
	mu            sync.Mutex
	clientID      string
	pageSize      int
	seq           int
	users         map[string]User
	subscribers   map[string]map[string]struct{}
	bans          map[string]map[string]struct{}
	eventSubs     []core.EventSubSubscription
	accessTokens  map[string]TokenRecord
	refreshTokens map[string]TokenRecord
	revokedTokens []string
}

// New creates a new stateful Twitch fake.
func New(clientID string) *Client {
	if strings.TrimSpace(clientID) == "" {
		clientID = "sandbox-twitch-client"
	}
	return &Client{
		clientID:      clientID,
		pageSize:      100,
		users:         make(map[string]User),
		subscribers:   make(map[string]map[string]struct{}),
		bans:          make(map[string]map[string]struct{}),
		accessTokens:  make(map[string]TokenRecord),
		refreshTokens: make(map[string]TokenRecord),
	}
}

// UpsertUser registers or updates a Twitch user identity.
func (c *Client) UpsertUser(u User) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if u.DisplayName == "" {
		u.DisplayName = u.Login
	}
	c.users[u.ID] = u
}

// UserByID returns a Twitch user if registered.
func (c *Client) UserByID(id string) (User, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	u, ok := c.users[id]
	return u, ok
}

// SetSubscribed updates broadcaster->viewer subscription truth without sending a webhook.
func (c *Client) SetSubscribed(broadcasterID, viewerID string, subscribed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if subscribed {
		if c.subscribers[broadcasterID] == nil {
			c.subscribers[broadcasterID] = make(map[string]struct{})
		}
		c.subscribers[broadcasterID][viewerID] = struct{}{}
		return
	}
	if set := c.subscribers[broadcasterID]; set != nil {
		delete(set, viewerID)
	}
}

// SetBanned updates broadcaster->viewer permanent ban truth without sending a webhook.
func (c *Client) SetBanned(broadcasterID, viewerID string, banned bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if banned {
		if c.bans[broadcasterID] == nil {
			c.bans[broadcasterID] = make(map[string]struct{})
		}
		c.bans[broadcasterID][viewerID] = struct{}{}
		return
	}
	if set := c.bans[broadcasterID]; set != nil {
		delete(set, viewerID)
	}
}

// ExpireAccessTokens marks all current access tokens for userID as expired so refresh runs.
func (c *Client) ExpireAccessTokens(userID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for tok, rec := range c.accessTokens {
		if rec.UserID == userID {
			rec.Expired = true
			c.accessTokens[tok] = rec
		}
	}
}

// RevokeUserTokens marks all access and refresh tokens for userID as revoked so refresh fails with 401.
func (c *Client) RevokeUserTokens(userID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for tok, rec := range c.accessTokens {
		if rec.UserID == userID {
			rec.Revoked = true
			c.accessTokens[tok] = rec
		}
	}
	for tok, rec := range c.refreshTokens {
		if rec.UserID == userID {
			rec.Revoked = true
			c.refreshTokens[tok] = rec
		}
	}
}

// ExchangeCode implements core.TwitchAPI.
// Sandbox codes have the form "sandbox:<twitchUserID>:<comma,separated,scopes>".
func (c *Client) ExchangeCode(_ context.Context, code, _ string) (core.TokenResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !strings.HasPrefix(code, "sandbox:") {
		return core.TokenResponse{}, fmt.Errorf("%w: %q", errInvalidSandboxCode, code)
	}
	parts := strings.SplitN(code, ":", 3)
	if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
		return core.TokenResponse{}, fmt.Errorf("%w: %q", errInvalidSandboxCode, code)
	}
	userID := strings.TrimSpace(parts[1])
	if _, ok := c.users[userID]; !ok {
		return core.TokenResponse{}, fmt.Errorf("%w: %q", errUnknownUser, userID)
	}
	var scopes []string
	if len(parts) == 3 && strings.TrimSpace(parts[2]) != "" {
		for s := range strings.SplitSeq(parts[2], ",") {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				scopes = append(scopes, trimmed)
			}
		}
	}

	c.seq++
	accessTok := fmt.Sprintf("access-%s-%d", userID, c.seq)
	refreshTok := fmt.Sprintf("refresh-%s-%d", userID, c.seq)
	rec := TokenRecord{UserID: userID, Scopes: append([]string(nil), scopes...)}
	c.accessTokens[accessTok] = rec
	c.refreshTokens[refreshTok] = rec

	return core.TokenResponse{
		AccessToken:  accessTok,
		TokenType:    "bearer",
		RefreshToken: refreshTok,
		ExpiresIn:    14400,
		Scope:        append([]string(nil), scopes...),
	}, nil
}

// RefreshToken implements core.TwitchAPI.
func (c *Client) RefreshToken(_ context.Context, refreshToken string) (core.TokenResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rec, ok := c.refreshTokens[refreshToken]
	if !ok || rec.Revoked {
		return core.TokenResponse{}, core.ErrUnauthorized
	}
	c.seq++
	newAccess := fmt.Sprintf("access-%s-%d", rec.UserID, c.seq)
	newRefresh := fmt.Sprintf("refresh-%s-%d", rec.UserID, c.seq)
	fresh := TokenRecord{UserID: rec.UserID, Scopes: append([]string(nil), rec.Scopes...)}
	c.accessTokens[newAccess] = fresh
	c.refreshTokens[newRefresh] = fresh

	return core.TokenResponse{
		AccessToken:  newAccess,
		TokenType:    "bearer",
		RefreshToken: newRefresh,
		ExpiresIn:    14400,
		Scope:        append([]string(nil), rec.Scopes...),
	}, nil
}

// FetchUser implements core.TwitchAPI.
func (c *Client) FetchUser(_ context.Context, userToken string) (id, login, displayName string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rec, ok := c.accessTokens[userToken]
	if !ok || rec.Revoked || rec.Expired {
		return "", "", "", core.ErrUnauthorized
	}
	user, ok := c.users[rec.UserID]
	if !ok {
		return "", "", "", fmt.Errorf("%w: %q", errUnknownUser, rec.UserID)
	}
	return user.ID, user.Login, user.DisplayName, nil
}

// CreateEventSub implements core.TwitchAPI.
func (c *Client) CreateEventSub(_ context.Context, broadcasterID, eventType, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, existing := range c.eventSubs {
		if existing.BroadcasterID == broadcasterID && existing.Type == eventType && existing.Status == eventSubStatusEnabled {
			return nil
		}
	}
	c.seq++
	c.eventSubs = append(c.eventSubs, core.EventSubSubscription{
		ID:            fmt.Sprintf("es-%d", c.seq),
		Status:        eventSubStatusEnabled,
		Type:          eventType,
		BroadcasterID: broadcasterID,
		ClientID:      c.clientID,
	})
	return nil
}

// CreateAppEventSub implements app.TwitchPort.
func (c *Client) CreateAppEventSub(_ context.Context, eventType, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, existing := range c.eventSubs {
		if existing.BroadcasterID == "" && existing.Type == eventType && existing.Status == eventSubStatusEnabled {
			return nil
		}
	}
	c.seq++
	c.eventSubs = append(c.eventSubs, core.EventSubSubscription{
		ID:       fmt.Sprintf("es-app-%d", c.seq),
		Status:   eventSubStatusEnabled,
		Type:     eventType,
		ClientID: c.clientID,
	})
	return nil
}

// EnabledEventSubTypes implements core.TwitchAPI.
func (c *Client) EnabledEventSubTypes(_ context.Context, creatorID string) (map[string]bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make(map[string]bool)
	for _, sub := range c.eventSubs {
		if sub.BroadcasterID == creatorID && sub.Status == eventSubStatusEnabled {
			out[sub.Type] = true
		}
	}
	return out, nil
}

// ListSubscriberPage implements core.TwitchAPI.
func (c *Client) ListSubscriberPage(_ context.Context, accessToken, broadcasterID, cursor string) ([]string, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.validateTokenLocked(accessToken, broadcasterID, core.ScopeChannelReadSubscriptions); err != nil {
		return nil, "", err
	}
	return c.paginateSetLocked(c.subscribers[broadcasterID], cursor)
}

// ListBannedUserPage implements core.TwitchAPI.
func (c *Client) ListBannedUserPage(_ context.Context, accessToken, broadcasterID, cursor string) ([]string, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.validateTokenLocked(accessToken, broadcasterID, core.ScopeModerationRead); err != nil {
		return nil, "", err
	}
	return c.paginateSetLocked(c.bans[broadcasterID], cursor)
}

func (c *Client) validateTokenLocked(accessToken, broadcasterID, requiredScope string) error {
	rec, ok := c.accessTokens[accessToken]
	if !ok || rec.Revoked || rec.Expired {
		return core.ErrUnauthorized
	}
	if rec.UserID != broadcasterID {
		return core.ErrUnauthorized
	}
	if requiredScope != "" && !slices.Contains(rec.Scopes, requiredScope) {
		return core.ErrUnauthorized
	}
	return nil
}

func (c *Client) paginateSetLocked(set map[string]struct{}, cursor string) ([]string, string, error) {
	ids := slices.Collect(maps.Keys(set))
	slices.Sort(ids)
	start := 0
	if cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 || n > len(ids) {
			return nil, "", fmt.Errorf("%w: %q", errPageCursorInvalid, cursor)
		}
		start = n
	}
	end := min(start+c.pageSize, len(ids))
	nextCursor := ""
	if end < len(ids) {
		nextCursor = strconv.Itoa(end)
	}
	return append([]string(nil), ids[start:end]...), nextCursor, nil
}

// ListEventSubs implements core.TwitchAPI.
func (c *Client) ListEventSubs(_ context.Context, opts core.ListEventSubsOpts) ([]core.EventSubSubscription, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := make([]core.EventSubSubscription, 0, len(c.eventSubs))
	for _, sub := range c.eventSubs {
		if opts.UserID != "" && sub.BroadcasterID != opts.UserID {
			continue
		}
		out = append(out, sub)
	}
	return out, nil
}

// DeleteEventSub implements core.TwitchAPI.
func (c *Client) DeleteEventSub(_ context.Context, subscriptionID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.eventSubs = slices.DeleteFunc(c.eventSubs, func(sub core.EventSubSubscription) bool {
		return sub.ID == subscriptionID
	})
	return nil
}

// RevokeToken implements app.TwitchPort.
func (c *Client) RevokeToken(_ context.Context, token string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.revokedTokens = append(c.revokedTokens, token)
	if rec, ok := c.accessTokens[token]; ok {
		rec.Revoked = true
		c.accessTokens[token] = rec
	}
	if rec, ok := c.refreshTokens[token]; ok {
		rec.Revoked = true
		c.refreshTokens[token] = rec
	}
	return nil
}

// Snapshot returns a deterministic deep copy of the fake's state.
func (c *Client) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	users := make([]User, 0, len(c.users))
	for _, u := range c.users {
		users = append(users, u)
	}
	slices.SortFunc(users, func(a, b User) int { return strings.Compare(a.ID, b.ID) })

	subs := make(map[string][]string, len(c.subscribers))
	for cid, set := range c.subscribers {
		ids := slices.Collect(maps.Keys(set))
		slices.Sort(ids)
		subs[cid] = ids
	}

	bans := make(map[string][]string, len(c.bans))
	for cid, set := range c.bans {
		ids := slices.Collect(maps.Keys(set))
		slices.Sort(ids)
		bans[cid] = ids
	}

	access := make(map[string]TokenRecord, len(c.accessTokens))
	for k, v := range c.accessTokens {
		v.Scopes = append([]string(nil), v.Scopes...)
		access[k] = v
	}
	refresh := make(map[string]TokenRecord, len(c.refreshTokens))
	for k, v := range c.refreshTokens {
		v.Scopes = append([]string(nil), v.Scopes...)
		refresh[k] = v
	}

	return Snapshot{
		Users:         users,
		Subscribers:   subs,
		Bans:          bans,
		EventSubs:     append([]core.EventSubSubscription(nil), c.eventSubs...),
		AccessTokens:  access,
		RefreshTokens: refresh,
		RevokedTokens: append([]string(nil), c.revokedTokens...),
	}
}

// Restore replaces the fake's mutable state from a Snapshot.
func (c *Client) Restore(snap Snapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.users = make(map[string]User, len(snap.Users))
	for _, u := range snap.Users {
		c.users[u.ID] = u
	}
	c.subscribers = make(map[string]map[string]struct{}, len(snap.Subscribers))
	for cid, ids := range snap.Subscribers {
		set := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			set[id] = struct{}{}
		}
		c.subscribers[cid] = set
	}
	c.bans = make(map[string]map[string]struct{}, len(snap.Bans))
	for cid, ids := range snap.Bans {
		set := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			set[id] = struct{}{}
		}
		c.bans[cid] = set
	}
	c.eventSubs = append([]core.EventSubSubscription(nil), snap.EventSubs...)
	c.accessTokens = make(map[string]TokenRecord, len(snap.AccessTokens))
	for k, v := range snap.AccessTokens {
		v.Scopes = append([]string(nil), v.Scopes...)
		c.accessTokens[k] = v
	}
	c.refreshTokens = make(map[string]TokenRecord, len(snap.RefreshTokens))
	for k, v := range snap.RefreshTokens {
		v.Scopes = append([]string(nil), v.Scopes...)
		c.refreshTokens[k] = v
	}
	c.revokedTokens = append([]string(nil), snap.RevokedTokens...)
}
