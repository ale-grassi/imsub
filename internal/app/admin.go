package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"
	"unicode"

	"imsub/internal/adapter/redis"
	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/clock"
	"imsub/internal/platform/config"
	"imsub/internal/platform/i18n"
	"imsub/internal/platform/observability"
	"imsub/internal/platform/ratelimit"
	telegramgroups "imsub/internal/transport/telegram/groups"
	telegrammtproto "imsub/internal/transport/telegram/mtproto"

	"github.com/mymmrac/telego"
)

const (
	adminMemberTagsRefreshUsage = "imsub admin member-tags-refresh -chat-id <group_chat_id> [-timeout 2m] [-enable]"
	adminReportsUsage           = "imsub admin reports [-status open|resolved|all] [-limit 20] [-offset 0] [-resolve <id>] [-json] [-timeout 30s]"
)

var (
	errAdminUsage                 = errors.New("admin usage")
	errAdminChatIDNeeded          = errors.New("chat-id is required")
	errAdminRedisURLRequired      = errors.New("IMSUB_REDIS_URL is required")
	errAdminReportNotFound        = errors.New("feedback report not found")
	errAdminMTProtoConfigRequired = errors.New("mtproto config is required for full member-tags refresh")
)

type memberTagsRefreshOptions struct {
	ChatID  int64
	Timeout time.Duration
	Enable  bool
}

type adminReportsOptions struct {
	Status  string
	Limit   int
	Offset  int
	Resolve string
	JSON    bool
	Timeout time.Duration
}

// RunAdminCommand runs private operator-only commands for the app binary.
// These commands are intentionally not exposed through Telegram, HTTP, or UI surfaces.
func RunAdminCommand(args []string, stdout io.Writer) error {
	if stdout == nil {
		stdout = io.Discard
	}
	if len(args) == 0 {
		return adminUsageError("missing admin command")
	}

	switch args[0] {
	case "member-tags-refresh":
		opts, err := parseMemberTagsRefreshOptions(args[1:])
		if err != nil {
			return err
		}
		return runMemberTagsRefresh(opts, stdout)
	case "reports":
		opts, err := parseAdminReportsOptions(args[1:])
		if err != nil {
			return err
		}
		return runAdminReports(opts, stdout)
	default:
		return adminUsageError("unknown admin command %q", args[0])
	}
}

func parseAdminReportsOptions(args []string) (adminReportsOptions, error) {
	fs := flag.NewFlagSet("reports", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	opts := adminReportsOptions{
		Status:  string(core.FeedbackStatusOpen),
		Limit:   20,
		Timeout: 30 * time.Second,
	}
	fs.StringVar(&opts.Status, "status", opts.Status, "filter by status: open, resolved, or all")
	fs.IntVar(&opts.Limit, "limit", opts.Limit, "maximum number of reports to list")
	fs.IntVar(&opts.Offset, "offset", 0, "number of newest matching reports to skip for pagination")
	fs.StringVar(&opts.Resolve, "resolve", "", "mark a report ID as resolved")
	fs.BoolVar(&opts.JSON, "json", false, "output JSON")
	fs.DurationVar(&opts.Timeout, "timeout", opts.Timeout, "operation timeout")
	if err := fs.Parse(args); err != nil {
		return adminReportsOptions{}, fmt.Errorf("parse reports flags: %w", err)
	}
	if fs.NArg() > 0 {
		return adminReportsOptions{}, adminUsageError("unexpected argument %q", fs.Arg(0))
	}
	opts.Status = strings.ToLower(strings.TrimSpace(opts.Status))
	opts.Resolve = strings.TrimSpace(opts.Resolve)
	switch opts.Status {
	case "open", "resolved", "all":
	default:
		return adminReportsOptions{}, adminUsageError("invalid status %q (want open, resolved, or all)", opts.Status)
	}
	if opts.Limit <= 0 || opts.Limit > 500 {
		return adminReportsOptions{}, adminUsageError("limit must be between 1 and 500")
	}
	if opts.Offset < 0 {
		return adminReportsOptions{}, adminUsageError("offset must be >= 0")
	}
	if opts.Timeout <= 0 {
		return adminReportsOptions{}, adminUsageError("timeout must be > 0")
	}
	return opts, nil
}

func parseMemberTagsRefreshOptions(args []string) (memberTagsRefreshOptions, error) {
	fs := flag.NewFlagSet("member-tags-refresh", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	opts := memberTagsRefreshOptions{Timeout: 2 * time.Minute}
	fs.Int64Var(&opts.ChatID, "chat-id", 0, "managed group chat ID")
	fs.DurationVar(&opts.Timeout, "timeout", opts.Timeout, "operation timeout")
	fs.BoolVar(&opts.Enable, "enable", false, "enable member-tag sync before refreshing")
	if err := fs.Parse(args); err != nil {
		return memberTagsRefreshOptions{}, fmt.Errorf("parse member-tags-refresh flags: %w", err)
	}
	if fs.NArg() > 0 {
		return memberTagsRefreshOptions{}, adminUsageError("unexpected argument %q", fs.Arg(0))
	}
	if opts.ChatID == 0 {
		return memberTagsRefreshOptions{}, fmt.Errorf("%w: %s", errAdminChatIDNeeded, adminMemberTagsRefreshUsage)
	}
	if opts.Timeout <= 0 {
		return memberTagsRefreshOptions{}, adminUsageError("timeout must be > 0")
	}
	return opts, nil
}

func runMemberTagsRefresh(opts memberTagsRefreshOptions, stdout io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()
	ctx = events.WithForegroundOperationContext(ctx, "admin_member_tags_refresh")

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config error: %w", err)
	}
	if err := i18n.Ensure(); err != nil {
		return fmt.Errorf("i18n init failed: %w", err)
	}
	if !cfg.MTProtoEnabled() {
		return errAdminMTProtoConfigRequired
	}

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: adminLogLevel(cfg.DebugLogs)}))
	store, err := redis.NewStore(cfg.RedisURL, logger)
	if err != nil {
		return fmt.Errorf("create redis store: %w", err)
	}
	defer func() { _ = store.Close() }()

	bot, err := telego.NewBot(cfg.TelegramBotToken, telego.WithAPICaller(newTelegramAPICaller()), telego.WithDiscardLogger())
	if err != nil {
		return fmt.Errorf("create telegram bot: %w", err)
	}
	limiter := ratelimit.NewRateLimiter(25, time.Second)
	defer limiter.Close()

	mtprotoClient, err := telegrammtproto.New(cfg.TelegramMTProtoAppID, cfg.TelegramMTProtoHash, cfg.TelegramMTProtoSession)
	if err != nil {
		return fmt.Errorf("create mtproto client: %w", err)
	}
	selfID, err := mtprotoClient.Validate(ctx)
	if err != nil {
		return fmt.Errorf("validate mtproto client: %w", err)
	}

	eventSink := observability.NewEventLogger(logger)
	godAccess := core.NewGodAccessChecker(cfg.GodTelegramUserIDs...).WithIDs(selfID)
	tgGroups := telegramgroups.New(bot, limiter, logger, store, eventSink)
	bootstrap := core.NewGroupBootstrapService(store, tgGroups, mtprotoClient, godAccess, eventSink, logger)
	syncer := core.NewMemberTagSyncService(store, tgGroups, bootstrap, mtprotoClient, logger)

	if opts.Enable {
		if err := store.UpdateManagedGroupMemberTagSyncEnabled(ctx, opts.ChatID, true); err != nil {
			return fmt.Errorf("enable member-tag sync for chat %d: %w", opts.ChatID, err)
		}
	}
	counts, err := syncer.SyncGroup(ctx, opts.ChatID, true)
	if err != nil {
		return fmt.Errorf("refresh member tags for chat %d: %w", opts.ChatID, err)
	}
	summary := fmt.Sprintf("chat_id=%d full_refresh=true enabled=%t groups=%d set=%d cleared=%d noop=%d errors=%d departed=%d tracked_stored=%d untracked_stored=%d desired_tracked=%d desired_untracked=%d existing_tags=%d snapshot_members=%d snapshot_missing_tracked=%d snapshot_missing_untracked=%d\n", opts.ChatID, opts.Enable, counts.Groups, counts.Set, counts.Cleared, counts.Noop, counts.Errors, counts.Departed, counts.TrackedStored, counts.UntrackedStored, counts.DesiredTracked, counts.DesiredUntracked, counts.ExistingTags, counts.SnapshotMembers, counts.SnapshotMissingTracked, counts.SnapshotMissingUntracked)
	// #nosec G705 -- private CLI writes fixed-format numeric diagnostics to the operator-provided stdout writer.
	if _, err := io.WriteString(stdout, summary); err != nil {
		return fmt.Errorf("write member-tags refresh summary: %w", err)
	}
	return nil
}

type adminFeedbackStore interface {
	ListFeedbackReports(ctx context.Context, status core.FeedbackStatus, limit, offset int) ([]core.FeedbackReport, error)
	ResolveFeedbackReport(ctx context.Context, reportID string, at time.Time) (core.FeedbackReport, bool, error)
	CountOpenFeedbackReports(ctx context.Context) (int, error)
}

func runAdminReports(opts adminReportsOptions, stdout io.Writer) error {
	redisURL := strings.TrimSpace(os.Getenv("IMSUB_REDIS_URL"))
	if redisURL == "" {
		return errAdminRedisURLRequired
	}
	ctx, cancel := context.WithTimeout(context.Background(), opts.Timeout)
	defer cancel()
	ctx = events.WithForegroundOperationContext(ctx, "admin_reports")

	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	store, err := redis.NewStore(redisURL, logger)
	if err != nil {
		return fmt.Errorf("create redis store: %w", err)
	}
	defer func() { _ = store.Close() }()

	return executeAdminReports(ctx, store, opts, stdout)
}

func executeAdminReports(ctx context.Context, store adminFeedbackStore, opts adminReportsOptions, stdout io.Writer) error {
	if opts.Resolve != "" {
		report, ok, err := store.ResolveFeedbackReport(ctx, opts.Resolve, clock.Now())
		if err != nil {
			return fmt.Errorf("resolve feedback report %q: %w", opts.Resolve, err)
		}
		if !ok {
			return fmt.Errorf("%w: %s", errAdminReportNotFound, opts.Resolve)
		}
		if opts.JSON {
			return writeAdminJSON(stdout, report)
		}
		line := fmt.Sprintf("resolved %s at %s\n", report.ID, report.ResolvedAt.UTC().Format(time.RFC3339))
		// #nosec G705 -- private operator CLI output.
		if _, err := io.WriteString(stdout, line); err != nil {
			return fmt.Errorf("write resolve output: %w", err)
		}
		return nil
	}

	var statusFilter core.FeedbackStatus
	if opts.Status != "all" {
		statusFilter = core.FeedbackStatus(opts.Status)
	}
	reports, err := store.ListFeedbackReports(ctx, statusFilter, opts.Limit, opts.Offset)
	if err != nil {
		return fmt.Errorf("list feedback reports: %w", err)
	}
	openCount, err := store.CountOpenFeedbackReports(ctx)
	if err != nil {
		return fmt.Errorf("count open feedback reports: %w", err)
	}
	if opts.JSON {
		return writeAdminJSON(stdout, struct {
			OpenCount int                   `json:"open_count"`
			Offset    int                   `json:"offset"`
			Reports   []core.FeedbackReport `json:"reports"`
		}{
			OpenCount: openCount,
			Offset:    opts.Offset,
			Reports:   reports,
		})
	}
	var out strings.Builder
	// #nosec G705 -- private operator CLI writes plain text to local stdout, not an HTML response.
	fmt.Fprintf(&out, "open_reports=%d shown=%d offset=%d filter=%s\n", openCount, len(reports), opts.Offset, opts.Status)
	for _, rpt := range reports {
		actor := sanitizeAdminText(string(rpt.Role), false)
		if login := sanitizeAdminText(rpt.TwitchLogin, false); login != "" {
			actor += "/" + login
		}
		if rpt.TelegramUserID != 0 {
			actor = fmt.Sprintf("%s (tg:%d)", actor, rpt.TelegramUserID)
		}
		// #nosec G705 -- private operator CLI writes plain text to local stdout, not an HTML response.
		fmt.Fprintf(&out, "\n[%s] (%s) %s | %s | lang=%s\n%s\n",
			sanitizeAdminText(rpt.ID, false),
			sanitizeAdminText(string(rpt.Status), false),
			rpt.CreatedAt.UTC().Format("2006-01-02 15:04 UTC"),
			actor,
			sanitizeAdminText(rpt.Language, false),
			formatAdminReportMessage(rpt.Message),
		)
	}
	// #nosec G705 -- private operator CLI output.
	if _, err := io.WriteString(stdout, out.String()); err != nil {
		return fmt.Errorf("write reports output: %w", err)
	}
	return nil
}

func formatAdminReportMessage(raw string) string {
	cleaned := sanitizeAdminText(raw, true)
	lines := strings.Split(cleaned, "\n")
	for i, line := range lines {
		lines[i] = "  │ " + line
	}
	return strings.Join(lines, "\n")
}

func sanitizeAdminText(raw string, allowNewlines bool) string {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	var b strings.Builder
	b.Grow(len(normalized))
	for _, r := range normalized {
		switch {
		case r == '\n' && allowNewlines:
			b.WriteByte('\n')
		case r == '\t' || (r == '\n' && !allowNewlines):
			b.WriteByte(' ')
		case unicode.IsControl(r) || isBidiControlRune(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isBidiControlRune(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2066 && r <= 0x2069) ||
		r == 0x200E || r == 0x200F || r == 0x061C
}

func writeAdminJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode admin json: %w", err)
	}
	return nil
}

func adminLogLevel(debug bool) slog.Level {
	if debug {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

func adminUsageError(format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	return fmt.Errorf("%w: %s\nusage:\n  %s\n  %s", errAdminUsage, strings.TrimSpace(msg), adminMemberTagsRefreshUsage, adminReportsUsage)
}
