package redis

import (
	"fmt"
	"testing"
	"time"

	"imsub/internal/core"
)

func TestFeedbackReportLifecycle(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	t0 := time.Date(2026, time.March, 11, 10, 0, 0, 0, time.UTC)

	first, err := s.CreateFeedbackReport(ctx, core.FeedbackReport{
		TelegramUserID: 42,
		Role:           core.FeedbackRoleViewer,
		TwitchLogin:    "viewer42",
		Language:       "en",
		Message:        "Invite button worked great!",
		CreatedAt:      t0,
	})
	if err != nil {
		t.Fatalf("CreateFeedbackReport(1) error = %v", err)
	}
	if first.ID != "rpt-1" || first.Status != core.FeedbackStatusOpen {
		t.Fatalf("first report = %+v, want id=rpt-1 status=open", first)
	}

	second, err := s.CreateFeedbackReport(ctx, core.FeedbackReport{
		TelegramUserID: 77,
		Role:           core.FeedbackRoleCreator,
		TwitchLogin:    "streamer77",
		Language:       "it",
		Message:        "Would love a dark theme tweak",
		CreatedAt:      t0.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("CreateFeedbackReport(2) error = %v", err)
	}
	if second.ID != "rpt-2" {
		t.Fatalf("second.ID = %q, want rpt-2", second.ID)
	}

	if openCount, err := s.CountOpenFeedbackReports(ctx); err != nil || openCount != 2 {
		t.Fatalf("CountOpenFeedbackReports() = (%d, %v), want (2, nil)", openCount, err)
	}
	if userCount, err := s.CountUserFeedbackReports(ctx, 42); err != nil || userCount != 1 {
		t.Fatalf("CountUserFeedbackReports(42) = (%d, %v), want (1, nil)", userCount, err)
	}

	// List newest-first.
	all, err := s.ListFeedbackReports(ctx, "", 10, 0)
	if err != nil || len(all) != 2 || all[0].ID != "rpt-2" || all[1].ID != "rpt-1" {
		t.Fatalf("ListFeedbackReports(all) = (%+v, %v), want [rpt-2, rpt-1]", all, err)
	}

	// Resolve rpt-2 and verify double resolve is idempotent (preserves original ResolvedAt).
	resolvedAt := t0.Add(2 * time.Minute)
	resolved, ok, err := s.ResolveFeedbackReport(ctx, "rpt-2", resolvedAt)
	if err != nil || !ok || resolved.Status != core.FeedbackStatusResolved || !resolved.ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("ResolveFeedbackReport(rpt-2) = (%+v, %t, %v)", resolved, ok, err)
	}
	resolvedAgain, ok, err := s.ResolveFeedbackReport(ctx, "rpt-2", t0.Add(10*time.Minute))
	if err != nil || !ok || !resolvedAgain.ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("second ResolveFeedbackReport(rpt-2) = (%+v, %t, %v), want original resolvedAt %v", resolvedAgain, ok, err, resolvedAt)
	}
	if openCount, err := s.CountOpenFeedbackReports(ctx); err != nil || openCount != 1 {
		t.Fatalf("CountOpenFeedbackReports() after resolve = (%d, %v), want (1, nil)", openCount, err)
	}
	openOnly, err := s.ListFeedbackReports(ctx, core.FeedbackStatusOpen, 10, 0)
	if err != nil || len(openOnly) != 1 || openOnly[0].ID != "rpt-1" {
		t.Fatalf("ListFeedbackReports(open) = (%+v, %v), want [rpt-1]", openOnly, err)
	}
	resolvedOnly, err := s.ListFeedbackReports(ctx, core.FeedbackStatusResolved, 10, 0)
	if err != nil || len(resolvedOnly) != 1 || resolvedOnly[0].ID != "rpt-2" {
		t.Fatalf("ListFeedbackReports(resolved) = (%+v, %v), want [rpt-2]", resolvedOnly, err)
	}

	// GDPR user listing + permanent deletion (including pending & rate-limit keys).
	userReports, err := s.ListUserFeedbackReports(ctx, 42)
	if err != nil || len(userReports) != 1 || userReports[0].ID != "rpt-1" {
		t.Fatalf("ListUserFeedbackReports(42) = (%+v, %v), want [rpt-1]", userReports, err)
	}
	if err := s.SetFeedbackPending(ctx, 42, time.Minute); err != nil {
		t.Fatalf("SetFeedbackPending(42) error = %v", err)
	}
	if _, err := s.AllowFeedbackSubmission(ctx, 42, 5, time.Hour); err != nil {
		t.Fatalf("AllowFeedbackSubmission(42) error = %v", err)
	}
	deleted, err := s.DeleteUserFeedbackReports(ctx, 42)
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteUserFeedbackReports(42) = (%d, %v), want (1, nil)", deleted, err)
	}
	if _, ok, err := s.FeedbackReportByID(ctx, "rpt-1"); err != nil || ok {
		t.Fatalf("FeedbackReportByID(rpt-1) after delete = (ok=%t, err=%v), want (false, nil)", ok, err)
	}
	if openCount, err := s.CountOpenFeedbackReports(ctx); err != nil || openCount != 0 {
		t.Fatalf("CountOpenFeedbackReports() after delete = (%d, %v), want (0, nil)", openCount, err)
	}
	if pending, err := s.ConsumeFeedbackPending(ctx, 42); err != nil || pending {
		t.Fatalf("ConsumeFeedbackPending(42) after delete = (%t, %v), want (false, nil)", pending, err)
	}
	if exists, err := s.rdb.Exists(ctx, keyFeedbackRateLimit(42)).Result(); err != nil || exists != 0 {
		t.Fatalf("rate limit key exists after delete = (%d, %v), want (0, nil)", exists, err)
	}

	// Deleting for a user with 0 reports is a clean no-op.
	if deletedZero, err := s.DeleteUserFeedbackReports(ctx, 999); err != nil || deletedZero != 0 {
		t.Fatalf("DeleteUserFeedbackReports(999) = (%d, %v), want (0, nil)", deletedZero, err)
	}
}

func TestFeedbackListingFindsOldOpenReportBehindManyResolvedAndHandlesTieTimestamps(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	// Identical timestamp for every report to prove ordering relies on monotonic seq (never UnixNano ties).
	sameTime := time.Date(2026, time.March, 11, 10, 0, 0, 0, time.UTC)

	oldestOpen, err := s.CreateFeedbackReport(ctx, core.FeedbackReport{
		TelegramUserID: 1,
		Role:           core.FeedbackRoleViewer,
		Message:        "Old open report",
		CreatedAt:      sameTime,
	})
	if err != nil {
		t.Fatalf("CreateFeedbackReport(oldest) error = %v", err)
	}

	for i := range 105 {
		rpt, createErr := s.CreateFeedbackReport(ctx, core.FeedbackReport{
			TelegramUserID: 2,
			Role:           core.FeedbackRoleCreator,
			Message:        fmt.Sprintf("Resolved report %d", i),
			CreatedAt:      sameTime,
		})
		if createErr != nil {
			t.Fatalf("CreateFeedbackReport(%d) error = %v", i, createErr)
		}
		if _, ok, resErr := s.ResolveFeedbackReport(ctx, rpt.ID, sameTime.Add(time.Minute)); resErr != nil || !ok {
			t.Fatalf("ResolveFeedbackReport(%s) = (%t, %v)", rpt.ID, ok, resErr)
		}
	}

	// Open report older than >100 newer resolved reports MUST still be returned.
	openReports, err := s.ListFeedbackReports(ctx, core.FeedbackStatusOpen, 20, 0)
	if err != nil || len(openReports) != 1 || openReports[0].ID != oldestOpen.ID {
		t.Fatalf("ListFeedbackReports(open) = (%+v, %v), want [%s]", openReports, err, oldestOpen.ID)
	}

	// Tie-free monotonic seq ordering: rpt-106 -> rpt-105 -> rpt-104 (not lexicographic rpt-99 before rpt-100).
	page1, err := s.ListFeedbackReports(ctx, "", 3, 0)
	if err != nil || len(page1) != 3 || page1[0].ID != "rpt-106" || page1[1].ID != "rpt-105" || page1[2].ID != "rpt-104" {
		t.Fatalf("page1 = (%+v, %v), want [rpt-106, rpt-105, rpt-104]", page1, err)
	}
	page2, err := s.ListFeedbackReports(ctx, "", 2, 3)
	if err != nil || len(page2) != 2 || page2[0].ID != "rpt-103" || page2[1].ID != "rpt-102" {
		t.Fatalf("page2 = (%+v, %v), want [rpt-103, rpt-102]", page2, err)
	}
}

func TestFeedbackPurgeResolvedReportsBeforeCutoff(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()
	now := time.Date(2026, time.June, 15, 12, 0, 0, 0, time.UTC)

	oldResolved, err := s.CreateFeedbackReport(ctx, core.FeedbackReport{
		TelegramUserID: 10,
		Message:        "Old resolved",
		CreatedAt:      now.Add(-120 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create oldResolved: %v", err)
	}
	if _, ok, err := s.ResolveFeedbackReport(ctx, oldResolved.ID, now.Add(-100*24*time.Hour)); err != nil || !ok {
		t.Fatalf("resolve oldResolved = (%t, %v)", ok, err)
	}

	recentResolved, err := s.CreateFeedbackReport(ctx, core.FeedbackReport{
		TelegramUserID: 10,
		Message:        "Recent resolved",
		CreatedAt:      now.Add(-10 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create recentResolved: %v", err)
	}
	if _, ok, err := s.ResolveFeedbackReport(ctx, recentResolved.ID, now.Add(-5*24*time.Hour)); err != nil || !ok {
		t.Fatalf("resolve recentResolved = (%t, %v)", ok, err)
	}

	oldOpen, err := s.CreateFeedbackReport(ctx, core.FeedbackReport{
		TelegramUserID: 10,
		Message:        "Old still open",
		CreatedAt:      now.Add(-120 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create oldOpen: %v", err)
	}

	purged, err := s.PurgeResolvedFeedbackReportsBefore(ctx, now.Add(-core.FeedbackResolvedRetention))
	if err != nil || purged != 1 {
		t.Fatalf("PurgeResolvedFeedbackReportsBefore() = (%d, %v), want (1, nil)", purged, err)
	}
	if _, ok, err := s.FeedbackReportByID(ctx, oldResolved.ID); err != nil || ok {
		t.Fatalf("oldResolved still present after purge: ok=%t err=%v", ok, err)
	}
	if _, ok, err := s.FeedbackReportByID(ctx, recentResolved.ID); err != nil || !ok {
		t.Fatalf("recentResolved should remain after purge: ok=%t err=%v", ok, err)
	}
	if _, ok, err := s.FeedbackReportByID(ctx, oldOpen.ID); err != nil || !ok {
		t.Fatalf("oldOpen should remain after purge: ok=%t err=%v", ok, err)
	}
	if count, err := s.CountUserFeedbackReports(ctx, 10); err != nil || count != 2 {
		t.Fatalf("CountUserFeedbackReports(10) = (%d, %v), want (2, nil)", count, err)
	}
}

func TestFeedbackPendingConsumeAndRateLimitAndBackupPolicy(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.SetFeedbackPending(ctx, 99, 5*time.Minute); err != nil {
		t.Fatalf("SetFeedbackPending() error = %v", err)
	}
	if ok, err := s.ConsumeFeedbackPending(ctx, 99); err != nil || !ok {
		t.Fatalf("first ConsumeFeedbackPending() = (%t, %v), want (true, nil)", ok, err)
	}
	if ok, err := s.ConsumeFeedbackPending(ctx, 99); err != nil || ok {
		t.Fatalf("second ConsumeFeedbackPending() = (%t, %v), want (false, nil)", ok, err)
	}

	if limited, err := s.IsFeedbackRateLimited(ctx, 99, 2); err != nil || limited {
		t.Fatalf("IsFeedbackRateLimited(before) = (%t, %v), want (false, nil)", limited, err)
	}
	for i := range 2 {
		allowed, err := s.AllowFeedbackSubmission(ctx, 99, 2, time.Hour)
		if err != nil || !allowed {
			t.Fatalf("AllowFeedbackSubmission[%d] = (%t, %v), want (true, nil)", i, allowed, err)
		}
	}
	if ttl, err := s.rdb.PTTL(ctx, keyFeedbackRateLimit(99)).Result(); err != nil || ttl <= 0 {
		t.Fatalf("rate limit key PTTL = (%v, %v), want > 0", ttl, err)
	}
	if limited, err := s.IsFeedbackRateLimited(ctx, 99, 2); err != nil || !limited {
		t.Fatalf("IsFeedbackRateLimited(at cap) = (%t, %v), want (true, nil)", limited, err)
	}
	if allowed, err := s.AllowFeedbackSubmission(ctx, 99, 2, time.Hour); err != nil || allowed {
		t.Fatalf("AllowFeedbackSubmission[3] = (%t, %v), want (false, nil)", allowed, err)
	}

	// Verify script repairs a persistent key with no TTL so a user is never permanently locked out.
	if err := s.rdb.Set(ctx, keyFeedbackRateLimit(100), "1", 0).Err(); err != nil {
		t.Fatalf("seed non-expiring rate key: %v", err)
	}
	if allowed, err := s.AllowFeedbackSubmission(ctx, 100, 5, time.Hour); err != nil || !allowed {
		t.Fatalf("AllowFeedbackSubmission(100) = (%t, %v), want (true, nil)", allowed, err)
	}
	if ttl, err := s.rdb.PTTL(ctx, keyFeedbackRateLimit(100)).Result(); err != nil || ttl <= 0 {
		t.Fatalf("repaired rate limit key PTTL = (%v, %v), want > 0", ttl, err)
	}

	// Backup hygiene checks.
	if isBackupExportedKey(keyFeedbackPending(99)) || isBackupExportedKey(keyFeedbackRateLimit(99)) {
		t.Fatal("ephemeral feedback pending/rate keys must be excluded from backups")
	}
	for _, k := range []string{
		keyFeedbackReport("rpt-1"),
		keyFeedbackReportSeq(),
		keyFeedbackReportsIndex(),
		keyFeedbackReportsOpen(),
		keyFeedbackReportsResolved(),
		keyUserFeedbackReports(99),
	} {
		if !isBackupExportedKey(k) {
			t.Fatalf("persistent feedback key %q must be exported in backups", k)
		}
		if keyMayHaveTTL(k) {
			t.Fatalf("persistent feedback key %q must report keyMayHaveTTL=false", k)
		}
	}
}
