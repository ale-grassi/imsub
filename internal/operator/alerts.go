package operator

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"imsub/internal/events"
)

const (
	defaultAlertCooldown     = 5 * time.Minute
	defaultAlertQueueSize    = 64
	maxAlertDedupEntries     = 256
	alertSendTimeout         = 10 * time.Second
	alertShutdownDrainBudget = 5 * time.Second
)

// AlertSender delivers formatted HTML alert messages to the configured operator
// Telegram chat. Implementations should bypass observed Telegram client helpers
// so delivery failures never recursively emit NameTelegramAPIError alerts.
type AlertSender interface {
	SendAlert(ctx context.Context, chatID int64, threadID int, htmlText string) error
}

type alertThrottleState struct {
	lastSent   time.Time
	suppressed int
}

// AlertSink consumes shared application events and asynchronously forwards
// high-signal operational alerts to a configured Telegram chat with per-key
// cooldown throttling and bounded buffering.
type AlertSink struct {
	chatID   int64
	threadID int
	logger   *slog.Logger
	cooldown time.Duration
	now      func() time.Time

	mu      sync.Mutex
	dedup   map[string]alertThrottleState
	ch      chan string
	stopped atomic.Bool
}

// NewAlertSink creates an operator alert sink targeting chatID (and optional
// forum topic threadID). Passing chatID == 0 creates a disabled no-op sink.
func NewAlertSink(chatID int64, threadID int, logger *slog.Logger) *AlertSink {
	if logger == nil {
		logger = slog.Default()
	}
	return &AlertSink{
		chatID:   chatID,
		threadID: threadID,
		logger:   logger,
		cooldown: defaultAlertCooldown,
		now:      func() time.Time { return time.Now().UTC() },
		dedup:    make(map[string]alertThrottleState),
		ch:       make(chan string, defaultAlertQueueSize),
	}
}

// Emit evaluates evt and enqueues an operator alert if it represents a
// high-signal operational failure or warning outside its cooldown window.
// Emit never blocks callers.
func (s *AlertSink) Emit(ctx context.Context, evt events.Event) {
	if s == nil || s.chatID == 0 || s.stopped.Load() {
		return
	}
	if ctx != nil && ctx.Err() != nil {
		return
	}
	key, msg, ok := formatOperatorAlert(evt)
	if !ok {
		return
	}
	suppressed, allowed := s.allowAlert(key)
	if !allowed {
		return
	}
	if suppressed > 0 {
		msg += fmt.Sprintf("\n<i>(%d similar alerts suppressed during cooldown)</i>", suppressed)
	}
	select {
	case s.ch <- msg:
	default:
		s.log().Warn("operator alert queue full; dropping alert", "alert_key", key)
	}
}

// Run delivers queued operator alerts until ctx is cancelled, then performs a
// bounded drain of remaining queued messages before returning.
func (s *AlertSink) Run(ctx context.Context, sender AlertSender) error {
	if s == nil || s.chatID == 0 || sender == nil {
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			s.stopped.Store(true)
			s.drain(ctx, sender)
			return nil
		case msg := <-s.ch:
			s.deliver(ctx, sender, msg)
		}
	}
}

func (s *AlertSink) drain(ctx context.Context, sender AlertSender) {
	drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertShutdownDrainBudget)
	defer cancel()
	for {
		select {
		case msg := <-s.ch:
			s.deliver(drainCtx, sender, msg)
		default:
			return
		}
	}
}

func (s *AlertSink) deliver(parent context.Context, sender AlertSender, msg string) {
	sendCtx, cancel := context.WithTimeout(parent, alertSendTimeout)
	defer cancel()
	if err := sender.SendAlert(sendCtx, s.chatID, s.threadID, msg); err != nil {
		s.log().Warn("send operator alert failed", "chat_id", s.chatID, "thread_id", s.threadID, "error", err)
	}
}

func (s *AlertSink) allowAlert(key string) (suppressed int, allowed bool) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()

	if state, exists := s.dedup[key]; exists {
		if !state.lastSent.IsZero() && now.Sub(state.lastSent) < s.cooldown {
			state.suppressed++
			s.dedup[key] = state
			return 0, false
		}
		suppressed = state.suppressed
	} else if len(s.dedup) >= maxAlertDedupEntries {
		for k, st := range s.dedup {
			if now.Sub(st.lastSent) >= s.cooldown {
				delete(s.dedup, k)
			}
		}
		if len(s.dedup) >= maxAlertDedupEntries {
			clear(s.dedup)
		}
	}
	s.dedup[key] = alertThrottleState{lastSent: now}
	return suppressed, true
}

func (s *AlertSink) log() *slog.Logger {
	if s == nil || s.logger == nil {
		return slog.Default()
	}
	return s.logger
}

func formatOperatorAlert(evt events.Event) (key, msg string, ok bool) {
	switch evt.Name {
	case events.NameBackgroundJob:
		if evt.Outcome == "" || evt.Outcome == "ok" {
			return "", "", false
		}
		job := fieldOrUnknown(evt.Fields, "job")
		lines := []string{
			"🚨 <b>Background job failed</b>",
			fmt.Sprintf("<b>Job:</b> <code>%s</code>", html.EscapeString(job)),
			fmt.Sprintf("<b>Outcome:</b> <code>%s</code>", html.EscapeString(evt.Outcome)),
		}
		if evt.Duration > 0 {
			lines = append(lines, "<b>Duration:</b> "+html.EscapeString(evt.Duration.Round(time.Millisecond).String()))
		}
		return "job:" + job + ":" + evt.Outcome, strings.Join(lines, "\n"), true

	case events.NameEventSubMessage:
		subType := fieldOrUnknown(evt.Fields, "subscription_type")
		creatorID := fieldOrUnknown(evt.Fields, "creator_id")
		switch {
		case evt.Outcome == "revocation":
			return "eventsub:revocation:" + subType + ":" + creatorID, fmt.Sprintf(
				"⚠️ <b>EventSub revoked</b>\n<b>Type:</b> <code>%s</code>\n<b>Creator:</b> <code>%s</code>",
				html.EscapeString(subType),
				html.EscapeString(creatorID),
			), true
		case evt.Outcome == "error" || evt.Outcome == "redis_error" || strings.HasSuffix(evt.Outcome, "_failed"):
			return "eventsub:" + evt.Outcome + ":" + subType, fmt.Sprintf(
				"🚨 <b>EventSub webhook failure</b>\n<b>Type:</b> <code>%s</code>\n<b>Outcome:</b> <code>%s</code>\n<b>Creator:</b> <code>%s</code>",
				html.EscapeString(subType),
				html.EscapeString(evt.Outcome),
				html.EscapeString(creatorID),
			), true
		default:
			return "", "", false
		}

	case events.NameCreatorAuthTransition:
		if evt.Fields["to"] != "reconnect_required" {
			return "", "", false
		}
		creatorID := fieldOrUnknown(evt.Fields, "creator_id")
		reason := fieldOrUnknown(evt.Fields, "reason")
		return "creator_reconnect:" + creatorID + ":" + reason, fmt.Sprintf(
			"⚠️ <b>Creator reconnect required</b>\n<b>Creator:</b> <code>%s</code>\n<b>Reason:</b> <code>%s</code>",
			html.EscapeString(creatorID),
			html.EscapeString(reason),
		), true

	case events.NameCreatorTokenRefresh:
		if evt.Outcome == "" || evt.Outcome == "ok" {
			return "", "", false
		}
		creatorID := fieldOrUnknown(evt.Fields, "creator_id")
		return "token_refresh:" + creatorID + ":" + evt.Outcome, fmt.Sprintf(
			"⚠️ <b>Creator token refresh failed</b>\n<b>Creator:</b> <code>%s</code>\n<b>Outcome:</b> <code>%s</code>",
			html.EscapeString(creatorID),
			html.EscapeString(evt.Outcome),
		), true

	case events.NameTelegramKickAction:
		if evt.Outcome != "failed" {
			return "", "", false
		}
		reason := fieldOrUnknown(evt.Fields, "reason")
		return "kick_failed:" + reason, fmt.Sprintf(
			"⚠️ <b>Group member kick failed</b>\n<b>Reason:</b> <code>%s</code>",
			html.EscapeString(reason),
		), true

	case events.NameTelegramAPIError:
		reason := fieldOrUnknown(evt.Fields, "reason")
		if reason == "forbidden" || reason == "bad_request" || reason == "not_member" || reason == "target_admin" {
			return "", "", false
		}
		method := fieldOrUnknown(evt.Fields, "method")
		return "tg_api:" + method + ":" + reason, fmt.Sprintf(
			"⚠️ <b>Telegram API error</b>\n<b>Method:</b> <code>%s</code>\n<b>Reason:</b> <code>%s</code>",
			html.EscapeString(method),
			html.EscapeString(reason),
		), true

	case events.NameTelegramMTProtoBootstrap:
		if evt.Outcome != "failed" {
			return "", "", false
		}
		chatID := fieldOrUnknown(evt.Fields, "chat_id")
		creatorID := fieldOrUnknown(evt.Fields, "creator_id")
		return "mtproto_bootstrap:" + chatID, fmt.Sprintf(
			"⚠️ <b>MTProto bootstrap failed</b>\n<b>Chat:</b> <code>%s</code>\n<b>Creator:</b> <code>%s</code>",
			html.EscapeString(chatID),
			html.EscapeString(creatorID),
		), true

	case events.NameOAuthCallback:
		switch evt.Outcome {
		case "token_exchange_failed", "userinfo_failed", "store_failed", "error":
		default:
			return "", "", false
		}
		mode := fieldOrUnknown(evt.Fields, "mode")
		return "oauth_callback:" + mode + ":" + evt.Outcome, fmt.Sprintf(
			"⚠️ <b>OAuth callback error</b>\n<b>Mode:</b> <code>%s</code>\n<b>Outcome:</b> <code>%s</code>",
			html.EscapeString(mode),
			html.EscapeString(evt.Outcome),
		), true

	case events.NameReconciliationRepair:
		if !strings.HasSuffix(evt.Outcome, "_failed") {
			return "", "", false
		}
		repair := fieldOrUnknown(evt.Fields, "repair")
		return "repair:" + repair + ":" + evt.Outcome, fmt.Sprintf(
			"⚠️ <b>Reconciliation repair error</b>\n<b>Repair:</b> <code>%s</code>\n<b>Outcome:</b> <code>%s</code>",
			html.EscapeString(repair),
			html.EscapeString(evt.Outcome),
		), true

	case events.NameGroupUnregistration:
		switch evt.Outcome {
		case "", "unregistered", "not_managed", "not_owner":
			return "", "", false
		}
		return "group_unregister:" + evt.Outcome, fmt.Sprintf(
			"⚠️ <b>Group unregistration issue</b>\n<b>Outcome:</b> <code>%s</code>",
			html.EscapeString(evt.Outcome),
		), true

	default:
		return "", "", false
	}
}

func fieldOrUnknown(fields map[string]string, key string) string {
	if v := strings.TrimSpace(fields[key]); v != "" {
		return v
	}
	return "unknown"
}
