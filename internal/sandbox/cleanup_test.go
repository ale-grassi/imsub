package sandbox

import (
	"strings"
	"testing"
	"time"

	"imsub/internal/sandbox/tgfake"

	"github.com/mymmrac/telego"
)

func TestCleanupDeadGroupThenStaleUnlinkedCreatorEndToEnd(t *testing.T) {
	w, err := RunScenario(t.Context(), "baseline", Options{})
	if err != nil {
		t.Fatalf("RunScenario(baseline) error = %v", err)
	}
	defer w.Close()

	// Confirm Alice starts with 1 linked group and cached subscriber state.
	if _, ok, err := w.Store().ManagedGroupByChatID(t.Context(), VIPChatID); err != nil || !ok {
		t.Fatalf("ManagedGroupByChatID(VIP) = (%v, %v), want managed", ok, err)
	}
	if count, err := w.Store().CreatorSubscriberCount(t.Context(), AliceTwitchID); err != nil || count == 0 {
		t.Fatalf("CreatorSubscriberCount(Alice) = (%d, %v), want > 0", count, err)
	}

	// Silently remove the bot from VIPChatID without sending a my_chat_member webhook.
	botID := w.Telegram().BotUser().ID
	w.Telegram().SetMember(VIPChatID, tgfake.Member{UserID: botID, Status: telego.MemberStatusBanned})

	// Run cleanup_dead_groups: should unregister VIP, clear Alice's subscriber cache,
	// refresh Alice's updated_at, and notify Alice via DM.
	if err := w.RunJob(t.Context(), "cleanup_dead_groups"); err != nil {
		t.Fatalf("RunJob(cleanup_dead_groups) error = %v", err)
	}
	if _, ok, err := w.Store().ManagedGroupByChatID(t.Context(), VIPChatID); err != nil || ok {
		t.Fatalf("ManagedGroupByChatID(VIP) after dead-group sweep = (%v, %v), want removed", ok, err)
	}
	if count, err := w.Store().CreatorSubscriberCount(t.Context(), AliceTwitchID); err != nil || count != 0 {
		t.Fatalf("CreatorSubscriberCount(Alice) after last-group unlink = (%d, %v), want 0", count, err)
	}

	// Advancing 10 days should NOT delete Alice yet (her 30d window started on unlink).
	if err := w.AdvanceClock(t.Context(), 10*24*time.Hour, false); err != nil {
		t.Fatalf("AdvanceClock(10d) error = %v", err)
	}
	if err := w.RunJob(t.Context(), "cleanup_stale_creators"); err != nil {
		t.Fatalf("RunJob(cleanup_stale_creators @ +10d) error = %v", err)
	}
	if _, ok, err := w.Store().OwnedCreatorForUser(t.Context(), AliceTGID); err != nil || !ok {
		t.Fatalf("OwnedCreatorForUser(Alice) at +10d = (%v, %v), want still present", ok, err)
	}

	// Advancing another 21 days (31d total since unlink) should delete Alice,
	// reset her menu button, and send the cleanup DM.
	if err := w.AdvanceClock(t.Context(), 21*24*time.Hour, false); err != nil {
		t.Fatalf("AdvanceClock(21d) error = %v", err)
	}
	if err := w.RunJob(t.Context(), "cleanup_stale_creators"); err != nil {
		t.Fatalf("RunJob(cleanup_stale_creators @ +31d) error = %v", err)
	}
	if _, ok, err := w.Store().OwnedCreatorForUser(t.Context(), AliceTGID); err != nil || ok {
		t.Fatalf("OwnedCreatorForUser(Alice) at +31d = (%v, %v), want deleted", ok, err)
	}

	foundDM := false
	for _, msg := range w.State().Telegram.Messages[AliceTGID] {
		if strings.Contains(msg.Text, "Inactive creator setup cleared") {
			foundDM = true
			break
		}
	}
	if !foundDM {
		t.Fatalf("expected Alice DM to contain stale unlinked cleanup notice")
	}
}
