package sandbox

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"imsub/internal/core"
)

var updateGoldens = flag.Bool("update", false, "rewrite golden transcript files in testdata/")

// TestPresetScenariosGolden runs all 19 real-flow scenarios sequentially
// (clock.Override is process-global) and compares normalized transcripts against
// committed golden files in internal/sandbox/testdata/.
func TestPresetScenariosGolden(t *testing.T) {
	scenarios := PresetScenarios()
	if len(scenarios) != 19 {
		t.Fatalf("PresetScenarios() count = %d, want 19", len(scenarios))
	}

	for _, sc := range scenarios {
		t.Run(sc.ID, func(t *testing.T) {
			w, err := RunScenario(t.Context(), sc.ID, Options{})
			if err != nil {
				t.Fatalf("RunScenario(%q) error = %v", sc.ID, err)
			}
			defer w.Close()

			got := w.Transcript()
			goldenPath := filepath.Join("testdata", sc.ID+".golden")

			if *updateGoldens {
				if err := os.MkdirAll("testdata", 0o750); err != nil {
					t.Fatalf("mkdir testdata: %v", err)
				}
				if err := os.WriteFile(goldenPath, []byte(got), 0o600); err != nil {
					t.Fatalf("write golden %s: %v", goldenPath, err)
				}
				return
			}

			wantBytes, err := os.ReadFile(goldenPath) // #nosec G304 -- reads committed scenario golden under testdata/.
			if err != nil {
				t.Fatalf("read golden %s (run with -update to generate): %v", goldenPath, err)
			}
			want := string(wantBytes)
			if got != want {
				t.Fatalf("scenario %q transcript drifted from %s\n--- DIFF SUMMARY ---\ngot len=%d want len=%d\nfirst diff:\n%s", sc.ID, goldenPath, len(got), len(want), firstLineDiff(want, got))
			}
		})
	}
}

func TestWorldSnapshotRestoreAndEventSubReplay(t *testing.T) {
	w, err := RunScenario(t.Context(), "baseline", Options{})
	if err != nil {
		t.Fatalf("RunScenario(baseline) error = %v", err)
	}
	defer w.Close()

	if _, err := w.SaveSnapshot(t.Context(), "before-subend"); err != nil {
		t.Fatalf("SaveSnapshot() error = %v", err)
	}

	res1, err := w.SendEventSub(t.Context(), EventSubRequest{
		SubscriptionType:  core.EventTypeChannelSubEnd,
		BroadcasterUserID: AliceTwitchID,
		UserID:            BobTwitchID,
		MutateTwitchTruth: true,
	})
	if err != nil {
		t.Fatalf("SendEventSub() error = %v", err)
	}
	if res1.Status != 204 {
		t.Fatalf("SendEventSub() status = %d, want 204", res1.Status)
	}

	res2, err := w.ReplayLastEventSub(t.Context())
	if err != nil {
		t.Fatalf("ReplayLastEventSub() error = %v", err)
	}
	if res2.Status != 200 || !strings.Contains(res2.Body, "duplicate ignored") {
		t.Fatalf("ReplayLastEventSub() = (%d, %q), want (200, duplicate ignored)", res2.Status, res2.Body)
	}

	if err := w.RestoreSnapshot(t.Context(), "before-subend"); err != nil {
		t.Fatalf("RestoreSnapshot() error = %v", err)
	}
	mem, ok := w.Telegram().Member(VIPChatID, BobTGID)
	if !ok || mem.Status != "member" {
		t.Fatalf("after RestoreSnapshot Bob member = (%+v, %t), want active member", mem, ok)
	}
}

func TestPlaygroundAndSummary(t *testing.T) {
	w, err := NewPlayground(t.Context(), Options{})
	if err != nil {
		t.Fatalf("NewPlayground() error = %v", err)
	}
	defer w.Close()

	st := w.State()
	if st.Scenario != PlaygroundScenarioID {
		t.Fatalf("Scenario = %q, want %q", st.Scenario, PlaygroundScenarioID)
	}
	if len(st.Summary.Creators) != 0 {
		t.Fatalf("Creators = %d, want 0 in blank playground", len(st.Summary.Creators))
	}
	if len(st.Summary.Groups) != 3 {
		t.Fatalf("Groups = %d, want 3 seeded groups", len(st.Summary.Groups))
	}
	for _, g := range st.Summary.Groups {
		if g.Linked {
			t.Fatalf("group %d should not be linked in blank playground", g.ChatID)
		}
	}

	// Running /creator creates a pending creator OAuth entry in Summary.
	if err := w.SendMessage(t.Context(), AliceTGID, AliceTGID, 0, "/creator"); err != nil {
		t.Fatalf("SendMessage(/creator) error = %v", err)
	}
	st = w.State()
	if len(st.Summary.PendingOAuth) != 1 || st.Summary.PendingOAuth[0].Mode != string(core.OAuthModeCreator) || st.Summary.PendingOAuth[0].TelegramUserID != AliceTGID {
		t.Fatalf("PendingOAuth = %+v, want 1 creator OAuth for Alice", st.Summary.PendingOAuth)
	}
}

func firstLineDiff(want, got string) string {
	wLines := strings.Split(want, "\n")
	gLines := strings.Split(got, "\n")
	limit := min(len(wLines), len(gLines))
	for i := range limit {
		if wLines[i] != gLines[i] {
			return "line " + string(rune('0'+((i+1)/10)%10)) + ":\n  want: " + wLines[i] + "\n  got:  " + gLines[i]
		}
	}
	return "length mismatch"
}
