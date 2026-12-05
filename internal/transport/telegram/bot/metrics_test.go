package bot

import (
	"testing"
	"time"

	"imsub/internal/events"

	"github.com/mymmrac/telego"
)

func TestStartCommandTracksActivityAndEmitsCommandEvent(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 1,
		Message: &telego.Message{
			MessageID: 10,
			Text:      "/start",
			Chat: telego.Chat{
				ID:   42,
				Type: telego.ChatTypePrivate,
			},
			From: &telego.User{
				ID:           42,
				FirstName:    "Viewer",
				LanguageCode: "en",
			},
		},
	})

	touches := h.store.activeUserTouches()
	if len(touches) != 1 || touches[0] != 42 {
		t.Fatalf("active user touches = %v, want [42]", touches)
	}

	var found bool
	for _, evt := range h.events.snapshot() {
		if evt.Name == events.NameTelegramCommand &&
			evt.Fields["command"] == "start" &&
			evt.Fields["chat_type"] == "private" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected telegram command event for /start")
	}

	found = false
	for _, evt := range h.events.snapshot() {
		if evt.Name == events.NameTelegramCommandResponse &&
			evt.Fields["command"] == "start" &&
			evt.Fields["chat_type"] == "private" &&
			evt.Outcome == "ok" &&
			evt.Duration > 0 {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected telegram command response event for /start")
	}
}

func TestTrackTelegramActiveUserThrottlesPerUserWithinWindow(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	h.controller.now = func() time.Time { return now }

	h.controller.trackTelegramActiveUser(t.Context(), 42)
	now = now.Add(10 * time.Minute)
	h.controller.trackTelegramActiveUser(t.Context(), 42) // throttled
	h.controller.trackTelegramActiveUser(t.Context(), 99) // distinct user

	if got := len(h.store.activeUserTouches()); got != 2 {
		t.Fatalf("active user touches within window = %v, want 2 entries ([42 99])", h.store.activeUserTouches())
	}

	now = now.Add(25 * time.Minute) // 35m after first touch
	h.controller.trackTelegramActiveUser(t.Context(), 42)
	if got := len(h.store.activeUserTouches()); got != 3 {
		t.Fatalf("active user touches after window = %v, want 3 entries", h.store.activeUserTouches())
	}
}
