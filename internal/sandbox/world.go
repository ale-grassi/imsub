package sandbox

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"imsub/internal/adapter/redis"
	"imsub/internal/app"
	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/clock"
	"imsub/internal/platform/config"
	"imsub/internal/platform/i18n"
	"imsub/internal/platform/ratelimit"
	"imsub/internal/sandbox/mtprotofake"
	"imsub/internal/sandbox/tgfake"
	"imsub/internal/sandbox/twitchfake"
	"imsub/internal/transport/http/server"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/mymmrac/telego"
)

const (
	defaultPublicBaseURL  = "https://sandbox.local"
	defaultEventSubSecret = "sandbox-eventsub-secret"
	defaultTwitchClientID = "sandbox-twitch-client"

	redisTypeString = "string"
	redisTypeHash   = "hash"
	redisTypeSet    = "set"
	redisTypeZSet   = "zset"

	chatTypePrivate = "private"
)

var (
	errUnknownJob        = errors.New("sandbox: unknown background job")
	errNoPreviousWebhook = errors.New("sandbox: no previous EventSub webhook to replay")
	errNoGraceDue        = errors.New("sandbox: no pending subscription-end grace job")
	errNoOAuthLink       = errors.New("sandbox: no OAuth link found in user's DM")
	errNoInviteLink      = errors.New("sandbox: no invite link found in user's DM")
	errInvalidScenario   = errors.New("sandbox: unknown preset scenario")
)

// DefaultStartTime is the deterministic epoch used when a fresh sandbox World boots.
var DefaultStartTime = time.Date(2026, time.March, 11, 10, 0, 0, 0, time.UTC)

// Options configures sandbox World construction.
type Options struct {
	PublicBaseURL      string
	GodTelegramUserIDs []int64
	DisableMTProto     bool
	StartTime          time.Time
	PrivacyPolicyURL   string
}

// RecordedEvent captures one emitted domain/telemetry event.
type RecordedEvent struct {
	Seq     int               `json:"seq"`
	At      time.Time         `json:"at"`
	Name    string            `json:"name"`
	Outcome string            `json:"outcome,omitempty"`
	Count   int               `json:"count,omitempty"`
	Fields  map[string]string `json:"fields,omitempty"`
}

// RedisKeyView describes one key inspected directly from miniredis.
type RedisKeyView struct {
	Group      string `json:"group"`
	Key        string `json:"key"`
	Type       string `json:"type"`
	TTLSeconds int64  `json:"ttl_seconds"`
	Value      string `json:"value"`
}

// EventSubRequest describes a synthetic Twitch EventSub delivery to POST to /webhooks/twitch.
type EventSubRequest struct {
	MessageID            string `json:"message_id,omitempty"`
	MessageType          string `json:"message_type,omitempty"` // notification (default), revocation, webhook_callback_verification
	SubscriptionType     string `json:"subscription_type"`
	SubscriptionStatus   string `json:"subscription_status,omitempty"`
	Challenge            string `json:"challenge,omitempty"`
	BroadcasterUserID    string `json:"broadcaster_user_id,omitempty"`
	BroadcasterUserLogin string `json:"broadcaster_user_login,omitempty"`
	UserID               string `json:"user_id,omitempty"`
	UserLogin            string `json:"user_login,omitempty"`
	IsPermanent          bool   `json:"is_permanent,omitempty"`
	MutateTwitchTruth    bool   `json:"mutate_twitch_truth,omitempty"`
}

// HTTPResult summarizes an in-process HTTP call (OAuth callback or EventSub webhook).
type HTTPResult struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// RedisKeySnapshot holds a logical copy of one Redis key for miniredis snapshot/restore.
type RedisKeySnapshot struct {
	Key    string             `json:"key"`
	Type   string             `json:"type"`
	TTL    time.Duration      `json:"ttl,omitempty"`
	String string             `json:"string,omitempty"`
	Hash   map[string]string  `json:"hash,omitempty"`
	Set    []string           `json:"set,omitempty"`
	ZSet   map[string]float64 `json:"zset,omitempty"`
}

// WorldSnapshot holds a full serializable snapshot of the sandbox world.
type WorldSnapshot struct {
	Name      string              `json:"name"`
	SimNow    time.Time           `json:"sim_now"`
	RedisKeys []RedisKeySnapshot  `json:"redis_keys"`
	Telegram  tgfake.Snapshot     `json:"telegram"`
	Twitch    twitchfake.Snapshot `json:"twitch"`
	Events    []RecordedEvent     `json:"events"`
}

// WorldState is the JSON payload served to the interactive web UI.
type WorldState struct {
	Now          time.Time           `json:"now"`
	PublicURL    string              `json:"public_url"`
	Scenario     string              `json:"scenario"`
	Summary      WorldSummary        `json:"summary"`
	Telegram     tgfake.Snapshot     `json:"telegram"`
	Twitch       twitchfake.Snapshot `json:"twitch"`
	RedisKeys    []RedisKeyView      `json:"redis_keys"`
	Events       []RecordedEvent     `json:"events"`
	Jobs         []app.ScheduleSpec  `json:"jobs"`
	Snapshots    []string            `json:"snapshots"`
	HasLastEvent bool                `json:"has_last_event"`
	MTProtoOn    bool                `json:"mtproto_on"`
}

type eventTap struct {
	mu     sync.Mutex
	events []RecordedEvent
}

func (t *eventTap) Emit(_ context.Context, evt events.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()
	fields := make(map[string]string, len(evt.Fields))
	maps.Copy(fields, evt.Fields)
	t.events = append(t.events, RecordedEvent{
		Seq:     len(t.events) + 1,
		At:      clock.Now(),
		Name:    evt.Name,
		Outcome: evt.Outcome,
		Count:   evt.Count,
		Fields:  fields,
	})
}

func (t *eventTap) snapshot() []RecordedEvent {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]RecordedEvent(nil), t.events...)
}

func (t *eventTap) restore(list []RecordedEvent) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.events = append([]RecordedEvent(nil), list...)
}

// World orchestrates the real imsub graph over miniredis and stateful fakes.
type World struct {
	mu           sync.Mutex
	opts         Options
	cfg          config.Config
	logger       *slog.Logger
	mr           *miniredis.Miniredis
	store        *redis.Store
	tg           *tgfake.Client
	twitch       *twitchfake.Client
	mtproto      *mtprotofake.Client
	graph        *app.Graph
	httpHandler  http.Handler
	eventTap     *eventTap
	simNow       time.Time
	clockMu      sync.RWMutex
	restoreClock func()
	scenarioName string
	eventSeq     int
	lastEventReq *rawWebhookRecord
	snapshots    map[string]WorldSnapshot
	subscribers  map[chan struct{}]struct{}
	subMu        sync.Mutex
}

type rawWebhookRecord struct {
	messageID   string
	messageType string
	body        []byte
}

// NewWorld initializes a fresh deterministic sandbox world.
func NewWorld(ctx context.Context, opts Options) (*World, error) {
	if err := i18n.Ensure(); err != nil {
		return nil, fmt.Errorf("ensure i18n: %w", err)
	}
	if opts.PublicBaseURL == "" {
		opts.PublicBaseURL = defaultPublicBaseURL
	}
	opts.PublicBaseURL = strings.TrimRight(opts.PublicBaseURL, "/")
	if opts.StartTime.IsZero() {
		opts.StartTime = DefaultStartTime
	}

	mr, err := miniredis.Run()
	if err != nil {
		return nil, fmt.Errorf("start miniredis: %w", err)
	}
	mr.SetTime(opts.StartTime.UTC())

	w := &World{
		opts:        opts,
		logger:      slog.New(slog.DiscardHandler),
		mr:          mr,
		tg:          tgfake.New(),
		twitch:      twitchfake.New(defaultTwitchClientID),
		eventTap:    &eventTap{},
		simNow:      opts.StartTime.UTC(),
		snapshots:   make(map[string]WorldSnapshot),
		subscribers: make(map[chan struct{}]struct{}),
	}
	w.restoreClock = clock.Override(func() time.Time {
		w.clockMu.RLock()
		defer w.clockMu.RUnlock()
		return w.simNow
	})

	if !opts.DisableMTProto {
		w.mtproto = mtprotofake.New(w.tg, 999001)
	}

	w.cfg = config.Config{
		TelegramBotToken:          "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		TwitchClientID:            defaultTwitchClientID,
		TwitchClientSecret:        "sandbox-twitch-secret",
		TwitchEventSubSecret:      defaultEventSubSecret,
		PublicBaseURL:             opts.PublicBaseURL,
		TwitchWebhookPath:         "/webhooks/twitch",
		TelegramWebhookPath:       "/webhooks/telegram",
		WebAppPath:                "/app/creator",
		ListenAddr:                ":0",
		RedisURL:                  "redis://" + mr.Addr(),
		MetricsEnabled:            true,
		MetricsPath:               "/metrics",
		BackupInterval:            app.DefaultBackupInterval,
		FullBackupInterval:        7 * 24 * time.Hour,
		BackupRetention:           30 * 24 * time.Hour,
		PrivacyPolicyURL:          opts.PrivacyPolicyURL,
		PrivacyPolicyVersion:      "v1",
		PrivacyReceiptTTL:         90 * 24 * time.Hour,
		UntrackedRetention:        30 * 24 * time.Hour,
		OrphanConsentRetention:    30 * 24 * time.Hour,
		UnlinkedCreatorRetention:  30 * 24 * time.Hour,
		ReconnectCreatorRetention: 60 * 24 * time.Hour,
		GodTelegramUserIDs:        append([]int64(nil), opts.GodTelegramUserIDs...),
	}

	if err := w.rebuildGraphLocked(ctx); err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

func (w *World) rebuildGraphLocked(ctx context.Context) error {
	if w.graph != nil {
		w.graph.Close()
		w.graph = nil
	}
	if w.store != nil {
		_ = w.store.Close()
		w.store = nil
	}
	store, err := redis.NewStore("redis://"+w.mr.Addr(), w.logger) //nolint:contextcheck // redis.NewStore manages its own ping timeout context.
	if err != nil {
		return fmt.Errorf("new redis store: %w", err)
	}
	if err := store.EnsureSchema(ctx); err != nil {
		_ = store.Close()
		return fmt.Errorf("ensure schema: %w", err)
	}

	var mtPort app.MTProtoPort
	if w.mtproto != nil {
		mtPort = w.mtproto
	}
	limiter := ratelimit.NewRateLimiter(10_000, 0)
	graph, err := app.Build(w.cfg, app.Ports{ //nolint:contextcheck // app.Build performs pure dependency wiring without I/O.
		Store:           store,
		Twitch:          w.twitch,
		MTProto:         mtPort,
		TelegramCaller:  w.tg,
		TelegramLimiter: limiter,
		ExtraSinks:      []events.EventSink{w.eventTap},
	}, w.logger)
	if err != nil {
		limiter.Close()
		_ = store.Close()
		return fmt.Errorf("build app graph: %w", err)
	}
	if graph.Bootstrap != nil {
		graph.Bootstrap.SetRetryDelays(0, 0)
	}
	w.store = store
	w.graph = graph
	w.httpHandler = server.NewHandler(graph.HTTPDeps)
	return nil
}

// Close shuts down the sandbox world and restores the global domain clock.
func (w *World) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.graph != nil {
		if w.graph.TelegramLimiter != nil {
			w.graph.TelegramLimiter.Close()
		}
		w.graph.Close()
		w.graph = nil
	}
	if w.store != nil {
		_ = w.store.Close()
		w.store = nil
	}
	if w.mr != nil {
		w.mr.Close()
		w.mr = nil
	}
	if w.restoreClock != nil {
		w.restoreClock()
		w.restoreClock = nil
	}
}

// Subscribe returns a channel that receives a signal whenever world state mutates.
func (w *World) Subscribe() (ch chan struct{}, unsubscribe func()) {
	ch = make(chan struct{}, 1)
	w.subMu.Lock()
	w.subscribers[ch] = struct{}{}
	w.subMu.Unlock()
	return ch, func() {
		w.subMu.Lock()
		delete(w.subscribers, ch)
		w.subMu.Unlock()
	}
}

func (w *World) notifySubscribers() {
	w.subMu.Lock()
	defer w.subMu.Unlock()
	for ch := range w.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Telegram exposes the underlying tgfake client for direct scenario setup.
func (w *World) Telegram() *tgfake.Client { return w.tg }

// Twitch exposes the underlying twitchfake client for direct scenario setup.
func (w *World) Twitch() *twitchfake.Client { return w.twitch }

// MTProto exposes the underlying mtprotofake client (nil when disabled).
func (w *World) MTProto() *mtprotofake.Client { return w.mtproto }

// Store exposes the real redis.Store backed by miniredis.
func (w *World) Store() *redis.Store { return w.store }

// Graph exposes the wired imsub application graph.
func (w *World) Graph() *app.Graph { return w.graph }

// HTTPHandler returns the real in-process imsub HTTP mux.
func (w *World) HTTPHandler() http.Handler { return w.httpHandler }

// Now returns the current simulated UTC timestamp.
func (w *World) Now() time.Time {
	w.clockMu.RLock()
	defer w.clockMu.RUnlock()
	return w.simNow
}

// DispatchUpdate dispatches a Telegram update synchronously and waits for detached background tasks.
func (w *World) DispatchUpdate(ctx context.Context, upd telego.Update) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

func (w *World) dispatchUpdateLocked(ctx context.Context, upd telego.Update) error {
	if err := w.graph.TelegramHandler.BaseGroup().HandleUpdate(ctx, w.graph.TelegramBot, upd); err != nil {
		return fmt.Errorf("handle telegram update: %w", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := w.graph.Bot.WaitBackground(waitCtx); err != nil {
		return fmt.Errorf("wait bot background: %w", err)
	}
	return nil
}

// SendMessage records a user message/command in chatID and dispatches it through the real bot.
func (w *World) SendMessage(ctx context.Context, userID, chatID int64, threadID int, text string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	upd, err := w.tg.RecordUserMessage(userID, chatID, threadID, text)
	if err != nil {
		return fmt.Errorf("record user message: %w", err)
	}
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// ClickCallback simulates a user clicking an inline callback button on messageID in chatID.
func (w *World) ClickCallback(ctx context.Context, userID, chatID int64, messageID int, data string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	upd, err := w.tg.BuildCallbackUpdate(userID, chatID, messageID, data)
	if err != nil {
		return fmt.Errorf("build callback update: %w", err)
	}
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// OpenInviteLink simulates a user opening a Telegram invite link URL.
func (w *World) OpenInviteLink(ctx context.Context, userID int64, inviteURL string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	upd, err := w.tg.BuildJoinViaInviteUpdate(userID, inviteURL)
	if err != nil {
		return fmt.Errorf("build invite join update: %w", err)
	}
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// DirectJoinGroup adds a user directly to a group (unverified) and dispatches chat_member.
func (w *World) DirectJoinGroup(ctx context.Context, chatID, userID int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	upd, err := w.tg.BuildDirectJoinUpdate(chatID, userID)
	if err != nil {
		return fmt.Errorf("build direct join update: %w", err)
	}
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// LeaveGroup removes a user from a group and dispatches chat_member (left).
func (w *World) LeaveGroup(ctx context.Context, chatID, userID int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	upd, err := w.tg.BuildMemberLeaveUpdate(chatID, userID)
	if err != nil {
		return fmt.Errorf("build leave update: %w", err)
	}
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// UpdateBotRights changes the bot's membership/rights in chatID and dispatches my_chat_member.
func (w *World) UpdateBotRights(ctx context.Context, chatID, actorUserID int64, next tgfake.Member) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	upd, err := w.tg.BuildBotRightsUpdate(chatID, actorUserID, next)
	if err != nil {
		return fmt.Errorf("build bot rights update: %w", err)
	}
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// ShareGroup simulates the user picking sharedChatID via KeyboardButtonRequestChat.
func (w *World) ShareGroup(ctx context.Context, userID int64, requestID int32, sharedChatID int64, grantManageTags bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	upd, err := w.tg.BuildChatSharedUpdate(userID, requestID, sharedChatID, grantManageTags)
	if err != nil {
		return fmt.Errorf("build chat_shared update: %w", err)
	}
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// MigrateGroup simulates Telegram upgrading a basic group to a supergroup chat ID.
func (w *World) MigrateGroup(ctx context.Context, oldChatID, newChatID, actorUserID int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	upd, err := w.tg.BuildMigrateToSupergroupUpdate(oldChatID, newChatID, actorUserID)
	if err != nil {
		return fmt.Errorf("build migrate update: %w", err)
	}
	if err := w.dispatchUpdateLocked(ctx, upd); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// LatestOAuthState extracts the state token from the most recent /auth/start/{state} URL button in userID's DM.
func (w *World) LatestOAuthState(userID int64) (string, error) {
	snap := w.tg.Snapshot()
	msgs := snap.Messages[userID]
	prefix := w.cfg.PublicBaseURL + "/auth/start/"
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Deleted {
			continue
		}
		for _, row := range msgs[i].Buttons {
			for _, btn := range row {
				if btn.Kind == "url" && strings.HasPrefix(btn.Target, prefix) {
					state, err := url.PathUnescape(strings.TrimPrefix(btn.Target, prefix))
					if err == nil && state != "" {
						return state, nil
					}
				}
			}
		}
	}
	return "", fmt.Errorf("%w (user=%d)", errNoOAuthLink, userID)
}

// LatestInviteLink extracts the most recent Telegram invite URL button from userID's DM.
func (w *World) LatestInviteLink(userID int64) (string, error) {
	snap := w.tg.Snapshot()
	msgs := snap.Messages[userID]
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Deleted {
			continue
		}
		for _, row := range msgs[i].Buttons {
			for _, btn := range row {
				if btn.Kind == "url" && strings.HasPrefix(btn.Target, "https://t.me/+sandbox_") {
					return btn.Target, nil
				}
			}
		}
	}
	return "", fmt.Errorf("%w (user=%d)", errNoInviteLink, userID)
}

// LatestMessageID returns the ID of the most recent non-deleted bot message in chatID.
func (w *World) LatestMessageID(chatID int64) int {
	snap := w.tg.Snapshot()
	msgs := snap.Messages[chatID]
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].IsBot && !msgs[i].Deleted {
			return msgs[i].ID
		}
	}
	return 0
}

// CompleteOAuth invokes the real /auth/callback handler with a sandbox OAuth code (or access_denied).
func (w *World) CompleteOAuth(ctx context.Context, state, twitchUserID string, scopes []string, deny bool) (HTTPResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	q := url.Values{}
	q.Set("state", state)
	if deny {
		q.Set("error", "access_denied")
	} else {
		code := "sandbox:" + twitchUserID
		if len(scopes) > 0 {
			code += ":" + strings.Join(scopes, ",")
		}
		q.Set("code", code)
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/auth/callback?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	w.httpHandler.ServeHTTP(rec, req)

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := w.graph.Bot.WaitBackground(waitCtx); err != nil {
		return HTTPResult{}, fmt.Errorf("wait bot background after oauth: %w", err)
	}
	w.notifySubscribers()
	return HTTPResult{Status: rec.Code, Body: rec.Body.String()}, nil
}

// SendEventSub signs a Twitch EventSub payload using wall-clock timestamp and POSTs it to the real webhook handler.
func (w *World) SendEventSub(ctx context.Context, req EventSubRequest) (HTTPResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if req.MutateTwitchTruth {
		switch req.SubscriptionType {
		case core.EventTypeChannelSubscribe:
			w.twitch.SetSubscribed(req.BroadcasterUserID, req.UserID, true)
		case core.EventTypeChannelSubEnd:
			w.twitch.SetSubscribed(req.BroadcasterUserID, req.UserID, false)
		case core.EventTypeChannelBan:
			if req.IsPermanent {
				w.twitch.SetBanned(req.BroadcasterUserID, req.UserID, true)
			}
		case core.EventTypeChannelUnban:
			w.twitch.SetBanned(req.BroadcasterUserID, req.UserID, false)
		case core.EventTypeUserAuthorizationRevoke:
			w.twitch.RevokeUserTokens(req.UserID)
		}
	}

	msgType := strings.TrimSpace(req.MessageType)
	if msgType == "" {
		msgType = "notification"
	}
	msgID := strings.TrimSpace(req.MessageID)
	if msgID == "" {
		w.eventSeq++
		msgID = fmt.Sprintf("sandbox-es-%d", w.eventSeq)
	}

	broadcasterLogin := req.BroadcasterUserLogin
	if broadcasterLogin == "" && req.BroadcasterUserID != "" {
		if u, ok := w.twitch.UserByID(req.BroadcasterUserID); ok {
			broadcasterLogin = u.Login
		}
	}
	userLogin := req.UserLogin
	if userLogin == "" && req.UserID != "" {
		if u, ok := w.twitch.UserByID(req.UserID); ok {
			userLogin = u.Login
		}
	}

	envelope := map[string]any{
		"challenge": req.Challenge,
		"subscription": map[string]any{
			"type":   req.SubscriptionType,
			"status": req.SubscriptionStatus,
			"condition": map[string]any{
				"broadcaster_user_id": req.BroadcasterUserID,
				"client_id":           w.cfg.TwitchClientID,
			},
		},
		"event": map[string]any{
			"client_id":              w.cfg.TwitchClientID,
			"user_id":                req.UserID,
			"user_login":             userLogin,
			"broadcaster_user_login": broadcasterLogin,
			"is_permanent":           req.IsPermanent,
		},
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		return HTTPResult{}, fmt.Errorf("marshal eventsub payload: %w", err)
	}
	w.lastEventReq = &rawWebhookRecord{
		messageID:   msgID,
		messageType: msgType,
		body:        raw,
	}
	res, err := w.postSignedEventSubLocked(ctx, msgID, msgType, raw)
	if err != nil {
		return HTTPResult{}, err
	}
	w.notifySubscribers()
	return res, nil
}

// ReplayLastEventSub resends the exact last EventSub message ID and body to demonstrate deduplication.
func (w *World) ReplayLastEventSub(ctx context.Context) (HTTPResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lastEventReq == nil {
		return HTTPResult{}, errNoPreviousWebhook
	}
	res, err := w.postSignedEventSubLocked(ctx, w.lastEventReq.messageID, w.lastEventReq.messageType, w.lastEventReq.body)
	if err != nil {
		return HTTPResult{}, err
	}
	w.notifySubscribers()
	return res, nil
}

func (w *World) postSignedEventSubLocked(ctx context.Context, messageID, messageType string, body []byte) (HTTPResult, error) {
	ts := time.Now().UTC().Format(time.RFC3339)
	mac := hmac.New(sha256.New, []byte(w.cfg.TwitchEventSubSecret))
	_, _ = mac.Write([]byte(messageID + ts + string(body)))
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, w.cfg.TwitchWebhookPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Twitch-Eventsub-Message-Id", messageID)
	req.Header.Set("Twitch-Eventsub-Message-Type", messageType)
	req.Header.Set("Twitch-Eventsub-Message-Timestamp", ts)
	req.Header.Set("Twitch-Eventsub-Message-Signature", sig)

	rec := httptest.NewRecorder()
	w.httpHandler.ServeHTTP(rec, req)

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := w.graph.Bot.WaitBackground(waitCtx); err != nil {
		return HTTPResult{}, fmt.Errorf("wait bot background after eventsub: %w", err)
	}
	return HTTPResult{Status: rec.Code, Body: rec.Body.String()}, nil
}

// RunJob executes one named background job synchronously via jobs.Runner.RunOnce.
func (w *World) RunJob(ctx context.Context, jobName string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.runJobLocked(ctx, jobName); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

func (w *World) runJobLocked(ctx context.Context, jobName string) error {
	for _, sched := range w.graph.Schedules {
		if sched.Task != nil && sched.Task.Name() == jobName {
			w.graph.Runner.RunOnce(ctx, sched)
			waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := w.graph.Bot.WaitBackground(waitCtx)
			cancel()
			if err != nil {
				return fmt.Errorf("wait bot background after job %s: %w", jobName, err)
			}
			return nil
		}
	}
	return fmt.Errorf("%w: %q", errUnknownJob, jobName)
}

// AdvanceClock advances both the domain clock and miniredis TTLs by delta.
// If runElapsedJobs is true, each scheduled job whose interval <= delta runs once.
func (w *World) AdvanceClock(ctx context.Context, delta time.Duration, runElapsedJobs bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.clockMu.Lock()
	w.simNow = w.simNow.Add(delta)
	nextNow := w.simNow
	w.clockMu.Unlock()

	w.mr.FastForward(delta)
	w.mr.SetTime(nextNow)

	if runElapsedJobs {
		for _, sched := range w.graph.Schedules {
			if sched.Task == nil || sched.Interval <= 0 || sched.Interval > delta {
				continue
			}
			w.graph.Runner.RunOnce(ctx, sched)
		}
		waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := w.graph.Bot.WaitBackground(waitCtx); err != nil {
			return fmt.Errorf("wait bot background after clock advance: %w", err)
		}
	}
	w.notifySubscribers()
	return nil
}

// JumpToNextGraceDue fast-forwards directly past the earliest pending subscription-end grace deadline and runs the grace job.
func (w *World) JumpToNextGraceDue(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	members, err := w.mr.ZMembers("imsub:sub_end_grace:due")
	if err != nil || len(members) == 0 {
		return errNoGraceDue
	}
	var earliest float64
	for i, member := range members {
		score, sErr := w.mr.ZScore("imsub:sub_end_grace:due", member)
		if sErr != nil {
			continue
		}
		if i == 0 || score < earliest {
			earliest = score
		}
	}
	dueAt := time.Unix(int64(earliest), 0).UTC()
	target := dueAt.Add(time.Minute)
	w.clockMu.RLock()
	cur := w.simNow
	w.clockMu.RUnlock()
	if target.After(cur) {
		delta := target.Sub(cur)
		w.clockMu.Lock()
		w.simNow = target
		w.clockMu.Unlock()
		w.mr.FastForward(delta)
		w.mr.SetTime(target)
	}
	if err := w.runJobLocked(ctx, "process_subscription_end_grace"); err != nil {
		return err
	}
	w.notifySubscribers()
	return nil
}

// SaveSnapshot captures Redis + Telegram/Twitch/clock state under name.
func (w *World) SaveSnapshot(_ context.Context, name string) (WorldSnapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	keys := w.mr.Keys()
	slices.Sort(keys)
	redisSnap := make([]RedisKeySnapshot, 0, len(keys))
	for _, key := range keys {
		keyType := w.mr.Type(key)
		entry := RedisKeySnapshot{
			Key:  key,
			Type: keyType,
			TTL:  w.mr.TTL(key),
		}
		switch keyType {
		case redisTypeString:
			entry.String, _ = w.mr.Get(key)
		case redisTypeHash:
			fields, _ := w.mr.HKeys(key)
			entry.Hash = make(map[string]string, len(fields))
			for _, f := range fields {
				entry.Hash[f] = w.mr.HGet(key, f)
			}
		case redisTypeSet:
			members, _ := w.mr.Members(key)
			slices.Sort(members)
			entry.Set = members
		case redisTypeZSet:
			members, _ := w.mr.ZMembers(key)
			entry.ZSet = make(map[string]float64, len(members))
			for _, m := range members {
				score, _ := w.mr.ZScore(key, m)
				entry.ZSet[m] = score
			}
		}
		redisSnap = append(redisSnap, entry)
	}
	w.clockMu.RLock()
	now := w.simNow
	w.clockMu.RUnlock()

	snap := WorldSnapshot{
		Name:      name,
		SimNow:    now,
		RedisKeys: redisSnap,
		Telegram:  w.tg.Snapshot(),
		Twitch:    w.twitch.Snapshot(),
		Events:    w.eventTap.snapshot(),
	}
	if name != "" {
		w.snapshots[name] = snap
	}
	w.notifySubscribers()
	return snap, nil
}

// RestoreSnapshot reloads a saved WorldSnapshot and rebuilds the app graph to drop in-process read caches.
func (w *World) RestoreSnapshot(ctx context.Context, name string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	snap, ok := w.snapshots[name]
	if !ok {
		return fmt.Errorf("%w: snapshot %q", errInvalidScenario, name)
	}
	w.mr.FlushAll()
	w.clockMu.Lock()
	w.simNow = snap.SimNow
	w.clockMu.Unlock()
	w.mr.SetTime(snap.SimNow)

	for _, entry := range snap.RedisKeys {
		switch entry.Type {
		case redisTypeString:
			_ = w.mr.Set(entry.Key, entry.String)
		case redisTypeHash:
			for k, v := range entry.Hash {
				w.mr.HSet(entry.Key, k, v)
			}
		case redisTypeSet:
			if len(entry.Set) > 0 {
				_, _ = w.mr.SetAdd(entry.Key, entry.Set...)
			}
		case redisTypeZSet:
			for m, score := range entry.ZSet {
				_, _ = w.mr.ZAdd(entry.Key, score, m)
			}
		}
		if entry.TTL > 0 {
			w.mr.SetTTL(entry.Key, entry.TTL)
		}
	}
	if err := w.rebuildGraphLocked(ctx); err != nil {
		return err
	}
	w.tg.Restore(snap.Telegram)
	w.twitch.Restore(snap.Twitch)
	w.eventTap.restore(snap.Events)
	w.notifySubscribers()
	return nil
}

// State returns the full UI snapshot of the sandbox world.
func (w *World) State() WorldState {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.clockMu.RLock()
	now := w.simNow
	w.clockMu.RUnlock()

	snapNames := make([]string, 0, len(w.snapshots))
	for name := range w.snapshots {
		snapNames = append(snapNames, name)
	}
	slices.Sort(snapNames)

	tgSnap := w.tg.Snapshot()
	twSnap := w.twitch.Snapshot()

	return WorldState{
		Now:          now,
		PublicURL:    w.cfg.PublicBaseURL,
		Scenario:     w.scenarioName,
		Summary:      w.buildSummaryLocked(tgSnap, twSnap),
		Telegram:     tgSnap,
		Twitch:       twSnap,
		RedisKeys:    w.inspectRedisLocked(),
		Events:       w.eventTap.snapshot(),
		Jobs:         app.DefaultScheduleSpecs(app.DefaultBackupInterval),
		Snapshots:    snapNames,
		HasLastEvent: w.lastEventReq != nil,
		MTProtoOn:    w.mtproto != nil,
	}
}

func (w *World) inspectRedisLocked() []RedisKeyView {
	keys := w.mr.Keys()
	slices.Sort(keys)
	out := make([]RedisKeyView, 0, len(keys))
	for _, key := range keys {
		keyType := w.mr.Type(key)
		ttl := int64(-1)
		if d := w.mr.TTL(key); d > 0 {
			ttl = int64(d.Seconds())
		}
		out = append(out, RedisKeyView{
			Group:      redisKeyGroup(key),
			Key:        key,
			Type:       keyType,
			TTLSeconds: ttl,
			Value:      w.formatRedisValueLocked(key, keyType),
		})
	}
	return out
}

func (w *World) formatRedisValueLocked(key, keyType string) string {
	switch keyType {
	case redisTypeString:
		v, _ := w.mr.Get(key)
		return v
	case redisTypeSet:
		members, _ := w.mr.Members(key)
		slices.Sort(members)
		return "[" + strings.Join(members, ", ") + "]"
	case redisTypeHash:
		fields, _ := w.mr.HKeys(key)
		slices.Sort(fields)
		parts := make([]string, 0, len(fields))
		for _, f := range fields {
			val := w.mr.HGet(key, f)
			if f == "access_token" || f == "refresh_token" {
				val = redactToken(val)
			}
			parts = append(parts, f+"="+val)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case redisTypeZSet:
		members, _ := w.mr.ZMembers(key)
		parts := make([]string, 0, len(members))
		for _, m := range members {
			sc, _ := w.mr.ZScore(key, m)
			parts = append(parts, fmt.Sprintf("%s@%.0f", m, sc))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	default:
		return ""
	}
}

func redactToken(tok string) string {
	if len(tok) <= 8 {
		return tok
	}
	return tok[:8] + "..."
}

func redisKeyGroup(key string) string {
	switch {
	case strings.HasPrefix(key, "imsub:creator"):
		return "Creators"
	case strings.HasPrefix(key, "imsub:group"):
		return "Groups"
	case strings.HasPrefix(key, "imsub:user"), strings.HasPrefix(key, "imsub:twitch_to_tg"):
		return "Users"
	case strings.HasPrefix(key, "imsub:sub_end_grace"):
		return "Grace"
	case strings.HasPrefix(key, "imsub:cleanup_job"):
		return "Cleanup"
	case strings.HasPrefix(key, "imsub:oauth"):
		return "OAuth"
	case strings.HasPrefix(key, "imsub:eventmsg"):
		return "EventSub"
	case strings.HasPrefix(key, "imsub:privacy"):
		return "Privacy"
	default:
		return "System"
	}
}

var (
	oauthStateURLPattern = regexp.MustCompile(`/auth/start/[A-Za-z0-9_-]+`)
	receiptIDPattern     = regexp.MustCompile(`Receipt ID: <code>[^<]+</code>`)
	exportFilePattern    = regexp.MustCompile(`imsub-export-\d+-\d{8}T\d{6}Z\.json`)
)

// Transcript builds a deterministic, normalized plain-text transcript of every
// Telegram chat timeline, member roster, member tag, and key Redis state for golden testing.
func (w *World) Transcript() string {
	state := w.State()
	var b strings.Builder

	fmt.Fprintf(&b, "=== SCENARIO: %s ===\n", state.Scenario)
	fmt.Fprintf(&b, "NOW: %s\n\n", state.Now.UTC().Format(time.RFC3339))

	b.WriteString("--- CHATS ---\n")
	for _, ch := range state.Telegram.Chats {
		msgs := state.Telegram.Messages[ch.ID]
		if len(msgs) == 0 && ch.Type == chatTypePrivate {
			continue
		}
		fmt.Fprintf(&b, "\n[CHAT %d (%s) %q]\n", ch.ID, ch.Type, ch.Title)
		if ch.Type != chatTypePrivate {
			var members []string
			for _, m := range state.Telegram.Members[ch.ID] {
				entry := fmt.Sprintf("%d:%s", m.UserID, m.Status)
				if m.Tag != "" {
					entry += "(tag=" + m.Tag + ")"
				}
				members = append(members, entry)
			}
			fmt.Fprintf(&b, "MEMBERS: %s\n", strings.Join(members, ", "))
		}
		for _, m := range msgs {
			flags := ""
			if m.Edited {
				flags += " [edited]"
			}
			if m.Deleted {
				flags += " [deleted]"
			}
			if m.EphemeralUserID != 0 {
				flags += fmt.Sprintf(" [ephemeral->%d]", m.EphemeralUserID)
			}
			if m.ThreadID > 0 {
				flags += fmt.Sprintf(" [thread=%d]", m.ThreadID)
			}
			text := normalizeTranscriptText(m.Text)
			fmt.Fprintf(&b, "  #%d %s%s: %s\n", m.ID, m.FromName, flags, strings.ReplaceAll(text, "\n", "\\n"))
			if m.DocumentName != "" {
				fmt.Fprintf(&b, "    DOC: %s\n", normalizeTranscriptText(m.DocumentName))
			}
			for _, row := range m.Buttons {
				var parts []string
				for _, btn := range row {
					target := normalizeTranscriptText(btn.Target)
					label := fmt.Sprintf("%s(%s:%s)", btn.Text, btn.Kind, target)
					if btn.Style != "" {
						label += "[" + btn.Style + "]"
					}
					parts = append(parts, label)
				}
				fmt.Fprintf(&b, "    BTNS: %s\n", strings.Join(parts, " | "))
			}
			if len(m.RequestChats) > 0 {
				var parts []string
				for _, rc := range m.RequestChats {
					parts = append(parts, fmt.Sprintf("%s(req=%d)", rc.Label, rc.RequestID))
				}
				fmt.Fprintf(&b, "    REQ_CHAT: %s\n", strings.Join(parts, " | "))
			}
		}
	}

	b.WriteString("\n--- EVENTSUBS ---\n")
	subs := append([]core.EventSubSubscription(nil), state.Twitch.EventSubs...)
	slices.SortFunc(subs, func(a, b core.EventSubSubscription) int {
		if c := strings.Compare(a.BroadcasterID, b.BroadcasterID); c != 0 {
			return c
		}
		return strings.Compare(a.Type, b.Type)
	})
	for _, sub := range subs {
		fmt.Fprintf(&b, "  broadcaster=%q type=%s status=%s\n", sub.BroadcasterID, sub.Type, sub.Status)
	}

	b.WriteString("\n--- REDIS ---\n")
	for _, rk := range state.RedisKeys {
		if strings.HasPrefix(rk.Key, "imsub:backup:") ||
			strings.HasPrefix(rk.Key, "imsub:metrics:") ||
			strings.HasPrefix(rk.Key, "imsub:schema_version") ||
			strings.HasPrefix(rk.Key, "imsub:privacy:receipt") ||
			strings.HasPrefix(rk.Key, "imsub:oauth:") {
			continue
		}
		fmt.Fprintf(&b, "  %s (%s) = %s\n", rk.Key, rk.Type, normalizeRedisValue(rk.Key, rk.Value))
	}

	return b.String()
}

func normalizeTranscriptText(s string) string {
	s = oauthStateURLPattern.ReplaceAllString(s, "/auth/start/<STATE>")
	s = receiptIDPattern.ReplaceAllString(s, "Receipt ID: <code><RECEIPT></code>")
	s = exportFilePattern.ReplaceAllString(s, "imsub-export-<UID>-<TS>.json")
	return s
}

var tokenSuffixPattern = regexp.MustCompile(`(access|refresh)-[^,}\s]+`)

func normalizeRedisValue(key, val string) string {
	if strings.HasPrefix(key, "imsub:creator:") && !strings.Contains(key, ":subscribers:") && !strings.Contains(key, ":blocked:") && !strings.Contains(key, ":by_owner:") {
		val = tokenSuffixPattern.ReplaceAllString(val, "$1-<TOK>")
	}
	return val
}
