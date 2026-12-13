package redis

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/clock"

	"github.com/redis/go-redis/v9"
)

var feedbackRateLimitScript = redis.NewScript(`
local count = redis.call("INCR", KEYS[1])
if count == 1 or redis.call("PTTL", KEYS[1]) < 0 then
	redis.call("PEXPIRE", KEYS[1], tonumber(ARGV[1]))
end
if count > tonumber(ARGV[2]) then
	return 0
end
return 1
`)

var resolveFeedbackReportScript = redis.NewScript(`
if redis.call("EXISTS", KEYS[1]) == 0 then
	return 0
end
local status = redis.call("HGET", KEYS[1], "status")
if status == ARGV[2] then
	redis.call("ZREM", KEYS[3], ARGV[1])
	return 2
end
redis.call("HSET", KEYS[1], "status", ARGV[2], "resolved_at", ARGV[3])
redis.call("ZREM", KEYS[3], ARGV[1])
local score = redis.call("ZSCORE", KEYS[2], ARGV[1])
if not score then
	score = ARGV[4]
end
redis.call("ZADD", KEYS[4], tonumber(score), ARGV[1])
return 1
`)

// CreateFeedbackReport persists a new user/creator feedback report and indexes it for periodic operator review.
func (s *Store) CreateFeedbackReport(ctx context.Context, report core.FeedbackReport) (core.FeedbackReport, error) {
	if report.CreatedAt.IsZero() {
		report.CreatedAt = clock.Now()
	}
	report.CreatedAt = report.CreatedAt.UTC()
	if report.Status == "" {
		report.Status = core.FeedbackStatusOpen
	}
	if report.Role == "" {
		report.Role = core.FeedbackRoleUnlinked
	}
	var seq int64
	if strings.TrimSpace(report.ID) == "" {
		var err error
		seq, err = s.rdb.Incr(ctx, keyFeedbackReportSeq()).Result()
		if err != nil {
			return core.FeedbackReport{}, fmt.Errorf("redis incr feedback report seq: %w", err)
		}
		report.ID = fmt.Sprintf("rpt-%d", seq)
	} else if parsed, ok := parseFeedbackReportSeq(report.ID); ok {
		seq = parsed
	} else {
		var err error
		seq, err = s.rdb.Incr(ctx, keyFeedbackReportSeq()).Result()
		if err != nil {
			return core.FeedbackReport{}, fmt.Errorf("redis incr feedback report seq: %w", err)
		}
	}

	fields := map[string]string{
		"id":               report.ID,
		"telegram_user_id": strconv.FormatInt(report.TelegramUserID, 10),
		"role":             string(report.Role),
		"twitch_login":     report.TwitchLogin,
		"language":         report.Language,
		"message":          report.Message,
		"status":           string(report.Status),
		"created_at":       report.CreatedAt.Format(time.RFC3339Nano),
		"resolved_at":      formatOptionalRFC3339Nano(report.ResolvedAt),
	}

	score := float64(seq)
	pipe := s.rdb.TxPipeline()
	pipe.HSet(ctx, keyFeedbackReport(report.ID), fields)
	pipe.ZAdd(ctx, keyFeedbackReportsIndex(), redis.Z{Score: score, Member: report.ID})
	switch report.Status {
	case core.FeedbackStatusResolved:
		pipe.ZAdd(ctx, keyFeedbackReportsResolved(), redis.Z{Score: score, Member: report.ID})
	case core.FeedbackStatusOpen:
		pipe.ZAdd(ctx, keyFeedbackReportsOpen(), redis.Z{Score: score, Member: report.ID})
	default:
		pipe.ZAdd(ctx, keyFeedbackReportsOpen(), redis.Z{Score: score, Member: report.ID})
	}
	if report.TelegramUserID > 0 {
		pipe.SAdd(ctx, keyUserFeedbackReports(report.TelegramUserID), report.ID)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return core.FeedbackReport{}, fmt.Errorf("redis exec create feedback report: %w", err)
	}
	return report, nil
}

// FeedbackReportByID loads a single feedback report by ID.
func (s *Store) FeedbackReportByID(ctx context.Context, reportID string) (core.FeedbackReport, bool, error) {
	id := strings.TrimSpace(reportID)
	if id == "" {
		return core.FeedbackReport{}, false, nil
	}
	m, err := s.rdb.HGetAll(ctx, keyFeedbackReport(id)).Result()
	if err != nil {
		return core.FeedbackReport{}, false, fmt.Errorf("redis hgetall feedback report: %w", err)
	}
	if len(m) == 0 {
		return core.FeedbackReport{}, false, nil
	}
	return parseFeedbackReport(id, m), true, nil
}

// ListFeedbackReports returns reports newest-first, optionally filtered by status ("open", "resolved", or "" for all),
// supporting exact offset-based pagination via dedicated status ZSETs.
func (s *Store) ListFeedbackReports(ctx context.Context, status core.FeedbackStatus, limit, offset int) ([]core.FeedbackReport, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	indexKey := keyFeedbackReportsIndex()
	switch status {
	case core.FeedbackStatusOpen:
		indexKey = keyFeedbackReportsOpen()
	case core.FeedbackStatusResolved:
		indexKey = keyFeedbackReportsResolved()
	}
	ids, err := s.rdb.ZRangeArgs(ctx, redis.ZRangeArgs{
		Key:   indexKey,
		Start: int64(offset),
		Stop:  int64(offset + limit - 1),
		Rev:   true,
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("redis zrevrange feedback reports: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return s.loadFeedbackReportsByIDs(ctx, ids)
}

// ResolveFeedbackReport atomically and idempotently marks a report as resolved,
// moving it from the open ZSET to the resolved ZSET without overwriting an
// existing resolved_at timestamp.
func (s *Store) ResolveFeedbackReport(ctx context.Context, reportID string, at time.Time) (core.FeedbackReport, bool, error) {
	id := strings.TrimSpace(reportID)
	if id == "" {
		return core.FeedbackReport{}, false, nil
	}
	if at.IsZero() {
		at = clock.Now()
	}
	at = at.UTC()
	fallbackScore := int64(0)
	if parsed, ok := parseFeedbackReportSeq(id); ok {
		fallbackScore = parsed
	}
	res, err := resolveFeedbackReportScript.Run(
		ctx,
		s.rdb,
		[]string{
			keyFeedbackReport(id),
			keyFeedbackReportsIndex(),
			keyFeedbackReportsOpen(),
			keyFeedbackReportsResolved(),
		},
		id,
		string(core.FeedbackStatusResolved),
		at.Format(time.RFC3339Nano),
		strconv.FormatInt(fallbackScore, 10),
	).Int()
	if err != nil {
		return core.FeedbackReport{}, false, fmt.Errorf("redis resolve feedback report: %w", err)
	}
	if res == 0 {
		return core.FeedbackReport{}, false, nil
	}
	return s.FeedbackReportByID(ctx, id)
}

// CountOpenFeedbackReports returns the number of currently open feedback reports.
func (s *Store) CountOpenFeedbackReports(ctx context.Context) (int, error) {
	n, err := s.rdb.ZCard(ctx, keyFeedbackReportsOpen()).Result()
	if err != nil {
		return 0, fmt.Errorf("redis zcard open feedback reports: %w", err)
	}
	return int(n), nil
}

// CountUserFeedbackReports returns the number of stored feedback reports submitted by telegramUserID.
func (s *Store) CountUserFeedbackReports(ctx context.Context, telegramUserID int64) (int, error) {
	if telegramUserID <= 0 {
		return 0, nil
	}
	n, err := s.rdb.SCard(ctx, keyUserFeedbackReports(telegramUserID)).Result()
	if err != nil {
		return 0, fmt.Errorf("redis scard user feedback reports: %w", err)
	}
	return int(n), nil
}

// ListUserFeedbackReports returns all feedback reports associated with telegramUserID (newest-first).
func (s *Store) ListUserFeedbackReports(ctx context.Context, telegramUserID int64) ([]core.FeedbackReport, error) {
	if telegramUserID <= 0 {
		return nil, nil
	}
	ids, err := s.rdb.SMembers(ctx, keyUserFeedbackReports(telegramUserID)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis smembers user feedback reports: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	reports, err := s.loadFeedbackReportsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(reports, compareFeedbackReportsNewestFirst)
	return reports, nil
}

// DeleteUserFeedbackReports permanently deletes all feedback reports submitted by
// telegramUserID from hashes and indexes, and clears pending and rate-limit keys.
func (s *Store) DeleteUserFeedbackReports(ctx context.Context, telegramUserID int64) (int, error) {
	if telegramUserID <= 0 {
		return 0, nil
	}
	ids, err := s.rdb.SMembers(ctx, keyUserFeedbackReports(telegramUserID)).Result()
	if err != nil {
		return 0, fmt.Errorf("redis smembers user feedback reports for erasure: %w", err)
	}
	pipe := s.rdb.TxPipeline()
	for _, id := range ids {
		pipe.Del(ctx, keyFeedbackReport(id))
		pipe.ZRem(ctx, keyFeedbackReportsIndex(), id)
		pipe.ZRem(ctx, keyFeedbackReportsOpen(), id)
		pipe.ZRem(ctx, keyFeedbackReportsResolved(), id)
	}
	pipe.Del(
		ctx,
		keyUserFeedbackReports(telegramUserID),
		keyFeedbackPending(telegramUserID),
		keyFeedbackRateLimit(telegramUserID),
	)
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, fmt.Errorf("redis exec delete user feedback reports: %w", err)
	}
	return len(ids), nil
}

// PurgeResolvedFeedbackReportsBefore permanently removes resolved feedback reports
// whose resolved_at timestamp is at or before cutoff.
func (s *Store) PurgeResolvedFeedbackReportsBefore(ctx context.Context, cutoff time.Time) (int, error) {
	ids, err := s.rdb.ZRange(ctx, keyFeedbackReportsResolved(), 0, -1).Result()
	if err != nil {
		return 0, fmt.Errorf("redis zrange resolved feedback reports: %w", err)
	}
	if len(ids) == 0 {
		return 0, nil
	}
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.MapStringStringCmd, len(ids))
	for i, id := range ids {
		cmds[i] = pipe.HGetAll(ctx, keyFeedbackReport(id))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return 0, fmt.Errorf("redis exec load resolved feedback reports for purge: %w", err)
	}

	delPipe := s.rdb.TxPipeline()
	purged := 0
	stale := 0
	for i, cmd := range cmds {
		id := ids[i]
		m, cmdErr := cmd.Result()
		if cmdErr != nil && !errors.Is(cmdErr, redis.Nil) {
			return 0, fmt.Errorf("redis hgetall resolved feedback report %q: %w", id, cmdErr)
		}
		if len(m) == 0 {
			delPipe.ZRem(ctx, keyFeedbackReportsIndex(), id)
			delPipe.ZRem(ctx, keyFeedbackReportsOpen(), id)
			delPipe.ZRem(ctx, keyFeedbackReportsResolved(), id)
			stale++
			continue
		}
		rpt := parseFeedbackReport(id, m)
		if rpt.Status != core.FeedbackStatusResolved || rpt.ResolvedAt.IsZero() || rpt.ResolvedAt.After(cutoff) {
			continue
		}
		delPipe.Del(ctx, keyFeedbackReport(id))
		delPipe.ZRem(ctx, keyFeedbackReportsIndex(), id)
		delPipe.ZRem(ctx, keyFeedbackReportsOpen(), id)
		delPipe.ZRem(ctx, keyFeedbackReportsResolved(), id)
		if rpt.TelegramUserID > 0 {
			delPipe.SRem(ctx, keyUserFeedbackReports(rpt.TelegramUserID), id)
		}
		purged++
	}
	if purged == 0 && stale == 0 {
		return 0, nil
	}
	if _, err := delPipe.Exec(ctx); err != nil {
		return 0, fmt.Errorf("redis exec purge resolved feedback reports: %w", err)
	}
	return purged, nil
}

// SetFeedbackPending arms interactive /report capture for telegramUserID until ttl expires.
func (s *Store) SetFeedbackPending(ctx context.Context, telegramUserID int64, ttl time.Duration) error {
	if telegramUserID <= 0 {
		return nil
	}
	if ttl <= 0 {
		ttl = core.FeedbackPendingTTL
	}
	if err := s.rdb.Set(ctx, keyFeedbackPending(telegramUserID), "1", ttl).Err(); err != nil {
		return fmt.Errorf("redis set feedback pending: %w", err)
	}
	return nil
}

// ClearFeedbackPending cancels any armed interactive /report prompt for telegramUserID.
func (s *Store) ClearFeedbackPending(ctx context.Context, telegramUserID int64) error {
	if telegramUserID <= 0 {
		return nil
	}
	if err := s.rdb.Del(ctx, keyFeedbackPending(telegramUserID)).Err(); err != nil {
		return fmt.Errorf("redis del feedback pending: %w", err)
	}
	return nil
}

// ConsumeFeedbackPending atomically checks and clears an armed interactive /report prompt.
func (s *Store) ConsumeFeedbackPending(ctx context.Context, telegramUserID int64) (bool, error) {
	if telegramUserID <= 0 {
		return false, nil
	}
	val, err := s.rdb.GetDel(ctx, keyFeedbackPending(telegramUserID)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("redis getdel feedback pending: %w", err)
	}
	return val != "", nil
}

// IsFeedbackRateLimited checks without consuming quota whether telegramUserID has reached maxSubmissions.
func (s *Store) IsFeedbackRateLimited(ctx context.Context, telegramUserID int64, maxSubmissions int) (bool, error) {
	if telegramUserID <= 0 || maxSubmissions <= 0 {
		return false, nil
	}
	count, err := s.rdb.Get(ctx, keyFeedbackRateLimit(telegramUserID)).Int()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("redis get feedback rate limit: %w", err)
	}
	return count >= maxSubmissions, nil
}

// AllowFeedbackSubmission enforces a fixed-window per-user submission cap for /report.
func (s *Store) AllowFeedbackSubmission(ctx context.Context, telegramUserID int64, maxSubmissions int, window time.Duration) (bool, error) {
	if telegramUserID <= 0 || maxSubmissions <= 0 || window <= 0 {
		return true, nil
	}
	allowed, err := feedbackRateLimitScript.Run(
		ctx,
		s.rdb,
		[]string{keyFeedbackRateLimit(telegramUserID)},
		window.Milliseconds(),
		maxSubmissions,
	).Int()
	if err != nil {
		return false, fmt.Errorf("redis feedback rate limit: %w", err)
	}
	return allowed == 1, nil
}

func (s *Store) loadFeedbackReportsByIDs(ctx context.Context, ids []string) ([]core.FeedbackReport, error) {
	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.MapStringStringCmd, len(ids))
	for i, id := range ids {
		cmds[i] = pipe.HGetAll(ctx, keyFeedbackReport(id))
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return nil, fmt.Errorf("redis exec load feedback reports: %w", err)
	}
	out := make([]core.FeedbackReport, 0, len(ids))
	for i, cmd := range cmds {
		m, err := cmd.Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return nil, fmt.Errorf("redis hgetall feedback report %q: %w", ids[i], err)
		}
		if len(m) == 0 {
			continue
		}
		out = append(out, parseFeedbackReport(ids[i], m))
	}
	return out, nil
}

func parseFeedbackReportSeq(id string) (int64, bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(id), "rpt-")
	if !ok || raw == "" {
		return 0, false
	}
	seq, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seq <= 0 {
		return 0, false
	}
	return seq, true
}

func compareFeedbackReportsNewestFirst(a, b core.FeedbackReport) int {
	aSeq, aOK := parseFeedbackReportSeq(a.ID)
	bSeq, bOK := parseFeedbackReportSeq(b.ID)
	if aOK && bOK && aSeq != bSeq {
		if aSeq > bSeq {
			return -1
		}
		return 1
	}
	if a.CreatedAt.After(b.CreatedAt) {
		return -1
	}
	if a.CreatedAt.Before(b.CreatedAt) {
		return 1
	}
	return strings.Compare(b.ID, a.ID)
}

func parseFeedbackReport(fallbackID string, m map[string]string) core.FeedbackReport {
	id := m["id"]
	if id == "" {
		id = fallbackID
	}
	uid, _ := strconv.ParseInt(m["telegram_user_id"], 10, 64)
	createdAt, _ := time.Parse(time.RFC3339Nano, m["created_at"])
	resolvedAt, _ := time.Parse(time.RFC3339Nano, m["resolved_at"])
	status := core.FeedbackStatus(m["status"])
	if status == "" {
		status = core.FeedbackStatusOpen
	}
	role := core.FeedbackRole(m["role"])
	if role == "" {
		role = core.FeedbackRoleUnlinked
	}
	return core.FeedbackReport{
		ID:             id,
		TelegramUserID: uid,
		Role:           role,
		TwitchLogin:    m["twitch_login"],
		Language:       m["language"],
		Message:        m["message"],
		Status:         status,
		CreatedAt:      createdAt,
		ResolvedAt:     resolvedAt,
	}
}

func formatOptionalRFC3339Nano(ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	return ts.UTC().Format(time.RFC3339Nano)
}
