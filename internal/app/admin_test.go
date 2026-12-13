package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"imsub/internal/core"
)

func TestParseMemberTagsRefreshOptionsRequiresChatID(t *testing.T) {
	t.Parallel()

	_, err := parseMemberTagsRefreshOptions(nil)
	if err == nil {
		t.Fatal("parseMemberTagsRefreshOptions() error = nil, want non-nil")
	}
	if !errors.Is(err, errAdminChatIDNeeded) {
		t.Fatalf("parseMemberTagsRefreshOptions() error = %v, want errAdminChatIDNeeded", err)
	}
}

func TestParseMemberTagsRefreshOptionsParsesChatIDTimeoutAndEnable(t *testing.T) {
	t.Parallel()

	opts, err := parseMemberTagsRefreshOptions([]string{"-chat-id", "-100123", "-timeout", "45s", "-enable"})
	if err != nil {
		t.Fatalf("parseMemberTagsRefreshOptions() error = %v", err)
	}
	if opts.ChatID != -100123 {
		t.Fatalf("ChatID = %d, want -100123", opts.ChatID)
	}
	if opts.Timeout != 45*time.Second {
		t.Fatalf("Timeout = %v, want 45s", opts.Timeout)
	}
	if !opts.Enable {
		t.Fatal("Enable = false, want true")
	}
}

func TestParseMemberTagsRefreshOptionsRejectsExtraArgs(t *testing.T) {
	t.Parallel()

	_, err := parseMemberTagsRefreshOptions([]string{"-chat-id", "-100123", "extra"})
	if err == nil {
		t.Fatal("parseMemberTagsRefreshOptions() error = nil, want non-nil")
	}
	if !errors.Is(err, errAdminUsage) {
		t.Fatalf("parseMemberTagsRefreshOptions() error = %v, want errAdminUsage", err)
	}
}

func TestRunAdminCommandRejectsUnknownCommand(t *testing.T) {
	t.Parallel()

	err := RunAdminCommand([]string{"public-command"}, nil)
	if err == nil {
		t.Fatal("RunAdminCommand() error = nil, want non-nil")
	}
	if !errors.Is(err, errAdminUsage) {
		t.Fatalf("RunAdminCommand() error = %v, want errAdminUsage", err)
	}
	if !strings.Contains(err.Error(), "member-tags-refresh") || !strings.Contains(err.Error(), "reports") {
		t.Fatalf("RunAdminCommand() error = %q, want usage", err)
	}
}

func TestParseAdminReportsOptions(t *testing.T) {
	t.Parallel()

	opts, err := parseAdminReportsOptions([]string{"-status", "all", "-limit", "50", "-offset", "10", "-json"})
	if err != nil {
		t.Fatalf("parseAdminReportsOptions() error = %v", err)
	}
	if opts.Status != "all" || opts.Limit != 50 || opts.Offset != 10 || !opts.JSON {
		t.Fatalf("opts = %+v", opts)
	}
	if _, err := parseAdminReportsOptions([]string{"-status", "bogus"}); !errors.Is(err, errAdminUsage) {
		t.Fatalf("invalid status err = %v, want errAdminUsage", err)
	}
	if _, err := parseAdminReportsOptions([]string{"-limit", "0"}); !errors.Is(err, errAdminUsage) {
		t.Fatalf("invalid limit err = %v, want errAdminUsage", err)
	}
	if _, err := parseAdminReportsOptions([]string{"-offset", "-1"}); !errors.Is(err, errAdminUsage) {
		t.Fatalf("negative offset err = %v, want errAdminUsage", err)
	}
	if _, err := parseAdminReportsOptions([]string{"extra-positional"}); !errors.Is(err, errAdminUsage) {
		t.Fatalf("positional arg err = %v, want errAdminUsage", err)
	}
}

type fakeAdminFeedbackStore struct {
	reports  []core.FeedbackReport
	resolved map[string]time.Time
}

func (f *fakeAdminFeedbackStore) ListFeedbackReports(_ context.Context, status core.FeedbackStatus, limit, offset int) ([]core.FeedbackReport, error) {
	var filtered []core.FeedbackReport
	for _, r := range f.reports {
		if status != "" && r.Status != status {
			continue
		}
		filtered = append(filtered, r)
	}
	if offset >= len(filtered) {
		return nil, nil
	}
	filtered = filtered[offset:]
	if limit > 0 && len(filtered) > limit {
		filtered = filtered[:limit]
	}
	return filtered, nil
}

func (f *fakeAdminFeedbackStore) ResolveFeedbackReport(_ context.Context, id string, at time.Time) (core.FeedbackReport, bool, error) {
	for i := range f.reports {
		if f.reports[i].ID == id {
			if f.reports[i].Status != core.FeedbackStatusResolved {
				f.reports[i].Status = core.FeedbackStatusResolved
				f.reports[i].ResolvedAt = at
				if f.resolved == nil {
					f.resolved = make(map[string]time.Time)
				}
				f.resolved[id] = at
			}
			return f.reports[i], true, nil
		}
	}
	return core.FeedbackReport{}, false, nil
}

func (f *fakeAdminFeedbackStore) CountOpenFeedbackReports(context.Context) (int, error) {
	n := 0
	for _, r := range f.reports {
		if r.Status == core.FeedbackStatusOpen {
			n++
		}
	}
	return n, nil
}

func TestExecuteAdminReportsListFilterJSONAndSanitization(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, time.March, 11, 10, 0, 0, 0, time.UTC)
	store := &fakeAdminFeedbackStore{
		reports: []core.FeedbackReport{
			{
				ID:             "rpt-8",
				TelegramUserID: 42,
				Role:           core.FeedbackRoleCreator,
				TwitchLogin:    "alpha_tv",
				Language:       "en",
				Message:        "ok\n\n[rpt-99] (resolved) forged\x1b[31m\u202espoof",
				Status:         core.FeedbackStatusOpen,
				CreatedAt:      t0.Add(time.Minute),
			},
			{
				ID:             "rpt-7",
				TelegramUserID: 99,
				Role:           core.FeedbackRoleViewer,
				Language:       "it",
				Message:        "Already fixed",
				Status:         core.FeedbackStatusResolved,
				CreatedAt:      t0,
				ResolvedAt:     t0.Add(2 * time.Minute),
			},
		},
	}

	// Plain-text list sanitizes control/bidi chars and prefixes every message line to prevent entry spoofing.
	var buf bytes.Buffer
	if err := executeAdminReports(t.Context(), store, adminReportsOptions{Status: "open", Limit: 20}, &buf); err != nil {
		t.Fatalf("executeAdminReports(open) error = %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "open_reports=1 shown=1 offset=0 filter=open") || !strings.Contains(out, "[rpt-8]") {
		t.Fatalf("open list output = %q", out)
	}
	if !strings.Contains(out, "  │ ok\n  │ \n  │ [rpt-99] (resolved) forged[31mspoof") {
		t.Fatalf("sanitized message lines missing expected prefix/stripping:\n%s", out)
	}
	if strings.Contains(out, "\x1b") || strings.Contains(out, "\u202e") {
		t.Fatalf("output leaked raw control/bidi bytes: %q", out)
	}

	// Filter resolved & all with offset + JSON output.
	buf.Reset()
	if err := executeAdminReports(t.Context(), store, adminReportsOptions{Status: "resolved", Limit: 20}, &buf); err != nil {
		t.Fatalf("executeAdminReports(resolved) error = %v", err)
	}
	if !strings.Contains(buf.String(), "[rpt-7]") || strings.Contains(buf.String(), "[rpt-8]") {
		t.Fatalf("resolved list output = %q", buf.String())
	}

	buf.Reset()
	if err := executeAdminReports(t.Context(), store, adminReportsOptions{Status: "all", Limit: 1, Offset: 1, JSON: true}, &buf); err != nil {
		t.Fatalf("executeAdminReports(all json offset=1) error = %v", err)
	}
	var payload struct {
		OpenCount int                   `json:"open_count"`
		Offset    int                   `json:"offset"`
		Reports   []core.FeedbackReport `json:"reports"`
	}
	if err := json.Unmarshal(buf.Bytes(), &payload); err != nil {
		t.Fatalf("json.Unmarshal(list) error = %v, body = %s", err, buf.String())
	}
	if payload.OpenCount != 1 || payload.Offset != 1 || len(payload.Reports) != 1 || payload.Reports[0].ID != "rpt-7" {
		t.Fatalf("json payload = %+v", payload)
	}

	// Resolve + missing report.
	buf.Reset()
	if err := executeAdminReports(t.Context(), store, adminReportsOptions{Status: "open", Limit: 20, Resolve: "rpt-8"}, &buf); err != nil {
		t.Fatalf("executeAdminReports(resolve) error = %v", err)
	}
	if !strings.Contains(buf.String(), "resolved rpt-8") {
		t.Fatalf("resolve output = %q", buf.String())
	}
	if err := executeAdminReports(t.Context(), store, adminReportsOptions{Status: "open", Limit: 20, Resolve: "rpt-999"}, &buf); !errors.Is(err, errAdminReportNotFound) {
		t.Fatalf("resolve missing error = %v, want errAdminReportNotFound", err)
	}
}
