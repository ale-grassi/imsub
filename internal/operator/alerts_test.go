package operator

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"imsub/internal/events"
)

type recordingAlertSender struct {
	mu       sync.Mutex
	messages []recordedAlert
	notify   chan struct{}
}

type recordedAlert struct {
	chatID   int64
	threadID int
	htmlText string
}

func (r *recordingAlertSender) SendAlert(_ context.Context, chatID int64, threadID int, htmlText string) error {
	r.mu.Lock()
	r.messages = append(r.messages, recordedAlert{chatID: chatID, threadID: threadID, htmlText: htmlText})
	r.mu.Unlock()
	if r.notify != nil {
		select {
		case r.notify <- struct{}{}:
		default:
		}
	}
	return nil
}

func (r *recordingAlertSender) snapshot() []recordedAlert {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedAlert, len(r.messages))
	copy(out, r.messages)
	return out
}

func TestAlertSinkFiltersHighSignalEventsAndEscapesHTML(t *testing.T) {
	t.Parallel()

	sink := NewAlertSink(-100999, 77, slog.New(slog.DiscardHandler))
	sink.cooldown = time.Minute
	now := time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC)
	sink.now = func() time.Time { return now }

	// Normal / noisy events must be ignored.
	ignored := []events.Event{
		{Name: events.NameBackgroundJob, Outcome: "ok", Fields: map[string]string{"job": "backup_redis"}},
		{Name: events.NameEventSubMessage, Outcome: "challenge_ok", Fields: map[string]string{"subscription_type": "channel.subscribe"}},
		{Name: events.NameEventSubMessage, Outcome: "invalid_signature"},
		{Name: events.NameEventSubMessage, Outcome: "notification_subscribe"},
		{Name: events.NameCreatorAuthTransition, Fields: map[string]string{"creator_id": "c1", "to": "healthy"}},
		{Name: events.NameCreatorTokenRefresh, Outcome: "ok", Fields: map[string]string{"creator_id": "c1"}},
		{Name: events.NameTelegramKickAction, Outcome: "ok", Fields: map[string]string{"reason": "group_policy"}},
		{Name: events.NameTelegramAPIError, Fields: map[string]string{"method": "send_message", "reason": "forbidden"}},
		{Name: events.NameTelegramAPIError, Fields: map[string]string{"method": "edit_message_text", "reason": "bad_request"}},
		{Name: events.NameTelegramAPIError, Fields: map[string]string{"method": "ban_chat_member", "reason": "not_member"}},
		{Name: events.NameTelegramAPIError, Fields: map[string]string{"method": "ban_chat_member", "reason": "target_admin"}},
		{Name: events.NameOAuthCallback, Outcome: "success", Fields: map[string]string{"mode": "viewer"}},
		{Name: events.NameOAuthCallback, Outcome: "success", Fields: map[string]string{"mode": "creator"}},
		{Name: events.NameOAuthCallback, Outcome: "scope_missing", Fields: map[string]string{"mode": "creator"}},
		{Name: events.NameOAuthCallback, Outcome: "denied", Fields: map[string]string{"mode": "viewer"}},
		{Name: events.NameReconciliationRepair, Outcome: "indexed_users", Fields: map[string]string{"repair": "tracked_reverse_index"}},
		{Name: events.NameReconciliationRepair, Outcome: "missing_links", Fields: map[string]string{"repair": "tracked_reverse_index"}},
		{Name: events.NameReconciliationRepair, Outcome: "stale_links", Fields: map[string]string{"repair": "tracked_reverse_index"}},
		{Name: events.NameGroupUnregistration, Outcome: "unregistered"},
	}
	for _, evt := range ignored {
		sink.Emit(t.Context(), evt)
	}
	// Events emitted under a cancelled context (e.g. SIGTERM deploy shutdown) must not alert.
	cancelledCtx, cancelNow := context.WithCancel(t.Context())
	cancelNow()
	sink.Emit(cancelledCtx, events.Event{
		Name:    events.NameBackgroundJob,
		Outcome: "failed",
		Fields:  map[string]string{"job": "reconcile_subscribers"},
	})
	if got := len(sink.ch); got != 0 {
		t.Fatalf("queued alerts for ignored/cancelled events = %d, want 0", got)
	}

	// High-signal failure event with HTML metacharacters must enqueue escaped text.
	sink.Emit(t.Context(), events.Event{
		Name:     events.NameBackgroundJob,
		Outcome:  "failed",
		Duration: 1250 * time.Millisecond,
		Fields:   map[string]string{"job": "backup_<redis>"},
	})
	sink.Emit(t.Context(), events.Event{
		Name:    events.NameEventSubMessage,
		Outcome: "revocation",
		Fields:  map[string]string{"subscription_type": "channel.subscribe", "creator_id": "c1"},
	})
	sink.Emit(t.Context(), events.Event{
		Name:   events.NameTelegramAPIError,
		Fields: map[string]string{"method": "send_message", "reason": "rate_limited"},
	})
	sink.Emit(t.Context(), events.Event{
		Name:    events.NameOAuthCallback,
		Outcome: "token_exchange_failed",
		Fields:  map[string]string{"mode": "creator"},
	})

	sender := &recordingAlertSender{notify: make(chan struct{}, 10)}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- sink.Run(ctx, sender) }()

	for range 4 {
		select {
		case <-sender.notify:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for alerts")
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}

	got := sender.snapshot()
	if len(got) != 4 {
		t.Fatalf("delivered alerts = %d, want 4", len(got))
	}
	if got[0].chatID != -100999 || got[0].threadID != 77 {
		t.Fatalf("alert target = (%d, %d), want (-100999, 77)", got[0].chatID, got[0].threadID)
	}
	if !strings.Contains(got[0].htmlText, "backup_&lt;redis&gt;") || !strings.Contains(got[0].htmlText, "1.25s") {
		t.Fatalf("job alert text = %q, want escaped job name and duration", got[0].htmlText)
	}
	if !strings.Contains(got[1].htmlText, "EventSub revoked") {
		t.Fatalf("revocation alert text = %q, want EventSub revoked", got[1].htmlText)
	}
	if !strings.Contains(got[2].htmlText, "rate_limited") {
		t.Fatalf("telegram api alert text = %q, want rate_limited", got[2].htmlText)
	}
	if !strings.Contains(got[3].htmlText, "token_exchange_failed") {
		t.Fatalf("oauth alert text = %q, want token_exchange_failed", got[3].htmlText)
	}
}

func TestAlertSinkCooldownSuppressesStormAndReportsCount(t *testing.T) {
	t.Parallel()

	sink := NewAlertSink(-1001, 0, slog.New(slog.DiscardHandler))
	sink.cooldown = 5 * time.Minute
	now := time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC)
	sink.now = func() time.Time { return now }

	evt := events.Event{
		Name:    events.NameTelegramKickAction,
		Outcome: "failed",
		Fields:  map[string]string{"reason": "group_policy"},
	}

	sink.Emit(t.Context(), evt)
	now = now.Add(time.Minute)
	sink.Emit(t.Context(), evt)
	sink.Emit(t.Context(), evt)
	if got := len(sink.ch); got != 1 {
		t.Fatalf("queued alerts during cooldown = %d, want 1", got)
	}

	now = now.Add(5 * time.Minute)
	sink.Emit(t.Context(), evt)
	if got := len(sink.ch); got != 2 {
		t.Fatalf("queued alerts after cooldown = %d, want 2", got)
	}

	<-sink.ch // first alert
	second := <-sink.ch
	if !strings.Contains(second, "2 similar alerts suppressed") {
		t.Fatalf("second alert = %q, want suppressed count mention", second)
	}
}

func TestAlertSinkNeverBlocksWhenQueueFullAndDrainsOnCancel(t *testing.T) {
	t.Parallel()

	sink := NewAlertSink(-1001, 0, slog.New(slog.DiscardHandler))
	sink.cooldown = 0
	for i := range defaultAlertQueueSize + 10 {
		sink.Emit(t.Context(), events.Event{
			Name:    events.NameTelegramKickAction,
			Outcome: "failed",
			Fields:  map[string]string{"reason": "r" + string(rune('a'+(i%26)))},
		})
	}
	if got := len(sink.ch); got != defaultAlertQueueSize {
		t.Fatalf("queued alerts = %d, want capped %d", got, defaultAlertQueueSize)
	}

	// Already-cancelled context must still drain queued alerts cleanly.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	sender := &recordingAlertSender{}
	if err := sink.Run(ctx, sender); err != nil {
		t.Fatalf("Run(cancelled) error = %v, want nil", err)
	}
	if got := len(sender.snapshot()); got != defaultAlertQueueSize {
		t.Fatalf("drained alerts = %d, want %d", got, defaultAlertQueueSize)
	}
}
