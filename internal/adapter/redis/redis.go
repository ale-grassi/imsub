package redis

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"imsub/internal/events"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
)

const schemaVersionCurrent = 4
const redisCommandSet = "set"
const redisCommandSAdd = "sadd"

// Store implements [Store] backed by Redis.
type Store struct {
	rdb             *redis.Client
	logger          *slog.Logger
	commandObserver CommandObserver
	eventSink       events.EventSink

	// Backup dirty-tracking dedup. Marking a key dirty is idempotent until the
	// tracking sets are rotated by a backup run, so the hook skips keys already
	// marked in the current generation instead of re-issuing SADD on every
	// write. Assumes a single process owns backup rotation (single-instance
	// deployment); another instance rotating the sets would not reset this
	// cache.
	trackMu       sync.Mutex
	trackGen      uint64
	dirtyMarked   map[string]uint64
	deletedMarked map[string]uint64

	// In-process read cache for managed groups and creators; see readcache.go.
	reads readCache

	// Journal of live set mutations racing an in-flight subscriber or
	// blocklist dump; see dump_journal.go.
	dumps dumpJournal
}

// CommandObserver receives low-cardinality Redis command telemetry.
type CommandObserver interface {
	ObserveRedisCommand(ctx context.Context, job, command, result string, count int)
}

// NewStore connects to Redis and returns a ready [Store].
func NewStore(redisURL string, logger *slog.Logger) (*Store, error) {
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("redis parse url: %w", err)
	}
	opts.DisableIdentity = true
	opts.MaintNotificationsConfig = &maintnotifications.Config{Mode: maintnotifications.ModeDisabled}
	client := redis.NewClient(opts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("redis ping: %w", err)
	}
	store := &Store{rdb: client, logger: logger}
	client.AddHook(redisCommandMetricsHook{store: store})
	client.AddHook(backupTrackingHook{store: store})
	return store, nil
}

// SetCommandObserver configures optional Redis command telemetry.
func (s *Store) SetCommandObserver(observer CommandObserver) {
	if s == nil {
		return
	}
	s.commandObserver = observer
}

// SetEventSink configures optional store-level event telemetry (read-cache
// lookups, dump-journal replays).
func (s *Store) SetEventSink(sink events.EventSink) {
	if s == nil {
		return
	}
	s.eventSink = sink
}

// emitReadCache records one read-cache lookup outcome ("hit" or "miss").
func (s *Store) emitReadCache(ctx context.Context, cache, outcome string) {
	s.emitReadCacheCount(ctx, cache, outcome, 1)
}

// emitReadCacheCount records count read-cache lookup outcomes in one event.
func (s *Store) emitReadCacheCount(ctx context.Context, cache, outcome string, count int) {
	if s == nil || s.eventSink == nil || count <= 0 {
		return
	}
	s.eventSink.Emit(ctx, events.Event{
		Name:    events.NameRedisReadCache,
		Outcome: outcome,
		Fields:  map[string]string{"cache": cache},
		Count:   count,
	})
}

func (s *Store) log() *slog.Logger {
	if s == nil || s.logger == nil {
		return slog.Default()
	}
	return s.logger
}

// Ping verifies the Redis connection is alive.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("redis ping check: %w", err)
	}
	return nil
}

// Close terminates the Redis connection.
func (s *Store) Close() error {
	if err := s.rdb.Close(); err != nil {
		return fmt.Errorf("redis close: %w", err)
	}
	return nil
}

// EnsureSchema initializes the Redis schema version if absent.
func (s *Store) EnsureSchema(ctx context.Context) error {
	val, err := s.rdb.Get(ctx, keySchemaVersion()).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			if setErr := s.rdb.Set(ctx, keySchemaVersion(), strconv.Itoa(schemaVersionCurrent), 0).Err(); setErr != nil {
				return fmt.Errorf("redis set schema version (init): %w", setErr)
			}
			return nil
		}
		return fmt.Errorf("redis get schema version: %w", err)
	}
	v, err := strconv.Atoi(val)
	if err != nil {
		return fmt.Errorf("parse schema version: %w", err)
	}
	if v == schemaVersionCurrent {
		return nil
	}
	if setErr := s.rdb.Set(ctx, keySchemaVersion(), strconv.Itoa(schemaVersionCurrent), 0).Err(); setErr != nil {
		return fmt.Errorf("redis set schema version (upgrade): %w", setErr)
	}
	return nil
}

// --- Redis key helpers ---

func keyOAuthState(state string) string       { return "imsub:oauth:" + state }
func keyEventMessage(messageID string) string { return "imsub:eventmsg:" + messageID }
func keyUserIdentity(telegramUserID int64) string {
	return "imsub:user:" + strconv.FormatInt(telegramUserID, 10)
}
func keyUserTrackedGroups(telegramUserID int64) string {
	return "imsub:user:groups:tracked:" + strconv.FormatInt(telegramUserID, 10)
}
func keyUsersSet() string                            { return "imsub:users" }
func keyCreatorSubscribers(creatorID string) string  { return "imsub:creator:subscribers:" + creatorID }
func keyCreatorBlockedUsers(creatorID string) string { return "imsub:creator:blocked:" + creatorID }
func keyTwitchToTelegram(twitchUserID string) string { return "imsub:twitch_to_tg:" + twitchUserID }
func keyCreator(creatorID string) string             { return "imsub:creator:" + creatorID }
func keyCreatorsSet() string                         { return "imsub:creators" }
func keyCreatorByOwner(ownerTelegramID int64) string {
	return "imsub:creator:by_owner:" + strconv.FormatInt(ownerTelegramID, 10)
}
func keySchemaVersion() string { return "imsub:schema_version" }
func keyManagedGroup(chatID int64) string {
	return "imsub:group:" + strconv.FormatInt(chatID, 10)
}
func keyManagedGroupsSet() string { return "imsub:groups" }
func keyManagedGroupsByCreator(creatorID string) string {
	return "imsub:groups:by_creator:" + creatorID
}
func keyTelegramActiveUsers() string { return "imsub:metrics:telegram_active_users" }
func keyTrackedGroupMembers(chatID int64) string {
	return "imsub:group:tracked:" + strconv.FormatInt(chatID, 10)
}
func keyUntrackedGroupMembers(chatID int64) string {
	return "imsub:group:untracked:" + strconv.FormatInt(chatID, 10)
}
func keyTrackedGroupMemberMeta(chatID, telegramUserID int64) string {
	return "imsub:group:member:" + strconv.FormatInt(chatID, 10) + ":" + strconv.FormatInt(telegramUserID, 10)
}
func keyManagedMemberTags(chatID int64) string {
	return "imsub:group:member_tags:" + strconv.FormatInt(chatID, 10)
}
func keyManagedMemberTag(chatID, telegramUserID int64) string {
	return "imsub:group:member_tag:" + strconv.FormatInt(chatID, 10) + ":" + strconv.FormatInt(telegramUserID, 10)
}
func keyMemberCleanupJob(jobID string) string { return "imsub:cleanup_job:" + jobID }
func keyPendingMemberCleanupJobs() string     { return "imsub:cleanup_jobs:pending" }
func keyMemberCleanupJobSeq() string          { return "imsub:cleanup_jobs:seq" }
func keyMemberCleanupJobLock(jobID string) string {
	return "imsub:cleanup_job_lock:" + jobID
}
func keySubscriptionEndGraceJob(jobID string) string { return "imsub:sub_end_grace:" + jobID }
func keySubscriptionEndGraceDue() string             { return "imsub:sub_end_grace:due" }
func keySubscriptionEndGraceLock(jobID string) string {
	return "imsub:sub_end_grace_lock:" + jobID
}
func keyConsentRecord(telegramUserID int64) string {
	return "imsub:privacy:consent:" + strconv.FormatInt(telegramUserID, 10)
}
func keyPrivacyOAuthStates(telegramUserID int64) string {
	return "imsub:privacy:oauth_states:" + strconv.FormatInt(telegramUserID, 10)
}
func keyPrivacyReceipts(telegramUserID int64) string {
	return "imsub:privacy:receipts:" + strconv.FormatInt(telegramUserID, 10)
}
func keyPrivacyReceipt(telegramUserID int64, receiptID string) string {
	return "imsub:privacy:receipt:" + strconv.FormatInt(telegramUserID, 10) + ":" + receiptID
}
func keyFeedbackReportSeq() string             { return "imsub:reports:seq" }
func keyFeedbackReport(reportID string) string { return "imsub:report:" + reportID }
func keyFeedbackReportsIndex() string          { return "imsub:reports" }
func keyFeedbackReportsOpen() string           { return "imsub:reports:open" }
func keyFeedbackReportsResolved() string       { return "imsub:reports:resolved" }
func keyUserFeedbackReports(telegramUserID int64) string {
	return "imsub:user:reports:" + strconv.FormatInt(telegramUserID, 10)
}
func keyFeedbackPending(telegramUserID int64) string {
	return "imsub:report_pending:" + strconv.FormatInt(telegramUserID, 10)
}
func keyFeedbackRateLimit(telegramUserID int64) string {
	return "imsub:report_rate:" + strconv.FormatInt(telegramUserID, 10)
}

func keyBackupDirty() string       { return "imsub:backup:dirty" }
func keyBackupDeleted() string     { return "imsub:backup:deleted" }
func keyBackupBaseFullKey() string { return "imsub:backup:base_full_key" }
func keyBackupBaseFullAt() string  { return "imsub:backup:base_full_at" }

func isTemporaryDumpKey(key string) bool {
	return strings.Contains(key, ":tmp:") &&
		(strings.HasPrefix(key, "imsub:creator:subscribers:") ||
			strings.HasPrefix(key, "imsub:creator:blocked:"))
}

type backupSkipTrackingKey struct{}
type readCacheSkipInvalidationKey struct{}

func skipBackupTracking(ctx context.Context) context.Context {
	return context.WithValue(ctx, backupSkipTrackingKey{}, true)
}

func backupTrackingSkipped(ctx context.Context) bool {
	v, _ := ctx.Value(backupSkipTrackingKey{}).(bool)
	return v
}

func skipReadCacheInvalidation(ctx context.Context) context.Context {
	return context.WithValue(ctx, readCacheSkipInvalidationKey{}, true)
}

func readCacheInvalidationSkipped(ctx context.Context) bool {
	v, _ := ctx.Value(readCacheSkipInvalidationKey{}).(bool)
	return v
}

type redisCommandMetricsHook struct {
	store *Store
}

var _ redis.Hook = redisCommandMetricsHook{}

func (h redisCommandMetricsHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return next(ctx, network, addr)
	}
}

func (h redisCommandMetricsHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		h.observe(ctx, redisCommandName(cmd), redisCommandResult(err), 1)
		return err
	}
}

func (h redisCommandMetricsHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		err := next(ctx, cmds)
		for _, cmd := range cmds {
			h.observe(ctx, redisCommandName(cmd), redisCommandResult(cmd.Err()), 1)
		}
		return err
	}
}

func (h redisCommandMetricsHook) observe(ctx context.Context, command, result string, count int) {
	if h.store == nil || h.store.commandObserver == nil || count == 0 {
		return
	}
	job := "foreground"
	if bg, ok := events.BackgroundJobFromContext(ctx); ok && strings.TrimSpace(bg.Job) != "" {
		job = bg.Job
	} else if op, ok := events.ForegroundOperationFromContext(ctx); ok && strings.TrimSpace(op) != "" {
		job = strings.TrimSpace(op)
	}
	h.store.commandObserver.ObserveRedisCommand(ctx, job, command, result, count)
}

func redisCommandName(cmd redis.Cmder) string {
	if cmd == nil {
		return "unknown"
	}
	name := strings.ToLower(strings.TrimSpace(cmd.Name()))
	if name == "" {
		return "unknown"
	}
	return name
}

func redisCommandResult(err error) string {
	if err == nil || errors.Is(err, redis.Nil) {
		return "ok"
	}
	return "error"
}

type backupTrackingHook struct {
	store *Store
}

var _ redis.Hook = backupTrackingHook{}

func (h backupTrackingHook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return next(ctx, network, addr)
	}
}

func (h backupTrackingHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil {
			h.trackCommand(ctx, cmd)
		} else if !errors.Is(err, redis.Nil) {
			// A failed write (e.g. a Lua script failing mid-way or a client
			// timeout after the server committed) may have mutated Redis state.
			// Conservatively invalidate affected in-process read caches.
			h.invalidateCommandReadCache(ctx, cmd)
		}
		return err
	}
}

func (h backupTrackingHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		err := next(ctx, cmds)
		h.trackCommands(ctx, cmds)
		return err
	}
}

func (h backupTrackingHook) invalidateCommandReadCache(ctx context.Context, cmd redis.Cmder) {
	if h.store == nil || h.store.rdb == nil || readCacheInvalidationSkipped(ctx) {
		return
	}
	dirty, deleted := touchedKeys(cmd)
	h.store.invalidateReadCacheKeys(dirty)
	h.store.invalidateReadCacheKeys(deleted)
}

func (h backupTrackingHook) trackCommand(ctx context.Context, cmd redis.Cmder) {
	if h.store == nil || h.store.rdb == nil {
		return
	}
	dirty, deleted := touchedKeys(cmd)
	// Read-cache invalidation applies to every write, even ones excluded from
	// backup tracking (e.g. RESTORE while loading a backup or excluded prefixes),
	// unless the caller performs a write-through cache update explicitly.
	if !readCacheInvalidationSkipped(ctx) {
		h.store.invalidateReadCacheKeys(dirty)
		h.store.invalidateReadCacheKeys(deleted)
	}
	if !backupTrackingSkipped(ctx) {
		h.store.recordBackupTracking(ctx, filterBackupExportedKeys(dirty), filterBackupExportedKeys(deleted))
	}
}

func (h backupTrackingHook) trackCommands(ctx context.Context, cmds []redis.Cmder) {
	if h.store == nil || h.store.rdb == nil || len(cmds) == 0 {
		return
	}
	dirtySet := make(map[string]struct{})
	deletedSet := make(map[string]struct{})
	errDirtySet := make(map[string]struct{})
	errDeletedSet := make(map[string]struct{})
	for _, cmd := range cmds {
		dirty, deleted := touchedKeys(cmd)
		if cmd.Err() != nil {
			if !errors.Is(cmd.Err(), redis.Nil) {
				for _, key := range dirty {
					errDirtySet[key] = struct{}{}
				}
				for _, key := range deleted {
					errDeletedSet[key] = struct{}{}
				}
			}
			continue
		}
		for _, key := range dirty {
			dirtySet[key] = struct{}{}
		}
		for _, key := range deleted {
			deletedSet[key] = struct{}{}
		}
	}
	dirty := mapKeys(dirtySet)
	deleted := mapKeys(deletedSet)
	if !readCacheInvalidationSkipped(ctx) {
		h.store.invalidateReadCacheKeys(mapKeys(errDirtySet))
		h.store.invalidateReadCacheKeys(mapKeys(errDeletedSet))
		h.store.invalidateReadCacheKeys(dirty)
		h.store.invalidateReadCacheKeys(deleted)
	}
	if !backupTrackingSkipped(ctx) {
		h.store.recordBackupTracking(ctx, filterBackupExportedKeys(dirty), filterBackupExportedKeys(deleted))
	}
}

// recordBackupTracking adds keys to the backup dirty/deleted sets, skipping
// keys already marked since the last tracking rotation.
func (s *Store) recordBackupTracking(ctx context.Context, dirty, deleted []string) {
	gen, dirty, deleted := s.unmarkedTrackingKeys(dirty, deleted)
	if len(dirty) == 0 && len(deleted) == 0 {
		return
	}
	ctx = skipBackupTracking(ctx)
	if len(dirty) > 0 {
		if err := s.rdb.SAdd(ctx, keyBackupDirty(), stringSliceToAny(dirty)...).Err(); err != nil {
			s.log().Warn("backup dirty tracking failed", "error", err)
			dirty = nil
		}
	}
	if len(deleted) > 0 {
		if err := s.rdb.SAdd(ctx, keyBackupDeleted(), stringSliceToAny(deleted)...).Err(); err != nil {
			s.log().Warn("backup deleted tracking failed", "error", err)
			deleted = nil
		}
	}
	s.markTrackingKeys(gen, dirty, deleted)
}

// unmarkedTrackingKeys filters out keys already marked in the current tracking
// generation and returns the generation observed for the surviving keys.
func (s *Store) unmarkedTrackingKeys(dirty, deleted []string) (gen uint64, unmarkedDirty, unmarkedDeleted []string) {
	s.trackMu.Lock()
	defer s.trackMu.Unlock()
	s.ensureTrackingStateLocked()
	newDirty := dirty[:0]
	for _, key := range dirty {
		if s.dirtyMarked[key] != s.trackGen {
			newDirty = append(newDirty, key)
		}
	}
	newDeleted := deleted[:0]
	for _, key := range deleted {
		if s.deletedMarked[key] != s.trackGen {
			newDeleted = append(newDeleted, key)
		}
	}
	return s.trackGen, newDirty, newDeleted
}

// markTrackingKeys records keys as marked for generation gen. Marks are
// dropped if the generation rotated mid-flight, so the next write re-adds the
// key to the fresh tracking set (a harmless duplicate SADD at worst).
func (s *Store) markTrackingKeys(gen uint64, dirty, deleted []string) {
	if len(dirty) == 0 && len(deleted) == 0 {
		return
	}
	s.trackMu.Lock()
	defer s.trackMu.Unlock()
	s.ensureTrackingStateLocked()
	if s.trackGen != gen {
		return
	}
	for _, key := range dirty {
		s.dirtyMarked[key] = gen
	}
	for _, key := range deleted {
		s.deletedMarked[key] = gen
	}
}

// rotateTrackingGeneration invalidates the dirty-mark cache. Called after the
// live tracking sets have been rotated away by a backup run, so subsequent
// writes mark their keys into the fresh sets.
func (s *Store) rotateTrackingGeneration() {
	s.trackMu.Lock()
	defer s.trackMu.Unlock()
	s.ensureTrackingStateLocked()
	s.trackGen++
	s.dirtyMarked = make(map[string]uint64)
	s.deletedMarked = make(map[string]uint64)
}

// ensureTrackingStateLocked lazily initializes dedup state. The generation
// starts at 1 so a zero-valued map entry never matches the current generation.
func (s *Store) ensureTrackingStateLocked() {
	if s.trackGen == 0 {
		s.trackGen = 1
	}
	if s.dirtyMarked == nil {
		s.dirtyMarked = make(map[string]uint64)
	}
	if s.deletedMarked == nil {
		s.deletedMarked = make(map[string]uint64)
	}
}

// touchedKeys returns all Redis keys mutated or deleted by cmd, regardless of
// backup export filtering. Commands whose reply confirms a no-op (e.g. DEL or
// SREM returning 0) return nil so callers skip unnecessary cache invalidation
// and backup tracking writes.
func touchedKeys(cmd redis.Cmder) (dirty []string, deleted []string) {
	args := cmd.Args()
	if len(args) < 2 {
		return nil, nil
	}
	name, _ := args[0].(string)
	name = strings.ToLower(name)
	if cmdWasNoOp(name, cmd) {
		return nil, nil
	}
	keyAt := func(i int) (string, bool) {
		if i >= len(args) {
			return "", false
		}
		key, ok := args[i].(string)
		if !ok || key == "" {
			return "", false
		}
		return key, true
	}
	appendKey := func(dst []string, i int) []string {
		if key, ok := keyAt(i); ok {
			dst = append(dst, key)
		}
		return dst
	}
	switch name {
	case "del", "unlink":
		for i := 1; i < len(args); i++ {
			deleted = appendKey(deleted, i)
		}
	case "getdel":
		deleted = appendKey(deleted, 1)
	case "rename", "renamenx":
		deleted = appendKey(deleted, 1)
		dirty = appendKey(dirty, 2)
	case "eval", "evalsha":
		if len(args) >= 3 {
			if numKeys, ok := parseEvalNumKeys(args[2]); ok && numKeys > 0 {
				for i := range numKeys {
					idx := 3 + i
					if idx >= len(args) {
						break
					}
					// Lua scripts may both write and delete any key in KEYS;
					// marking both lets incremental backups dump existing keys
					// and tombstone any deleted ones.
					dirty = appendKey(dirty, idx)
					deleted = appendKey(deleted, idx)
				}
			}
		}
	case "hdel", "srem", "spop", "zrem", "zremrangebyscore", "zremrangebyrank":
		// Removing the last element from a collection deletes the key in Redis;
		// mark both dirty and deleted so incremental backups dump the key when
		// elements remain and emit a delete tombstone when it becomes empty.
		dirty = appendKey(dirty, 1)
		deleted = appendKey(deleted, 1)
	case redisCommandSet, "setex", "psetex", "setnx", "getset", "append", "setrange",
		"incr", "incrby", "incrbyfloat", "decr", "decrby",
		"hset", "hsetnx", "hmset", "hincrby", "hincrbyfloat",
		redisCommandSAdd, "zadd", "zincrby",
		"expire", "pexpire", "expireat", "pexpireat", "persist", "restore", "restore-asking":
		dirty = appendKey(dirty, 1)
	}
	return dirty, deleted
}

func cmdWasNoOp(name string, cmd redis.Cmder) bool {
	switch name {
	case "del", "unlink", redisCommandSAdd, "srem", "zrem", "hdel", "zremrangebyscore", "zremrangebyrank":
		if intCmd, ok := cmd.(*redis.IntCmd); ok {
			return intCmd.Val() == 0
		}
	case "hsetnx", "setnx":
		if boolCmd, ok := cmd.(*redis.BoolCmd); ok {
			return !boolCmd.Val()
		}
	}
	return false
}

func parseEvalNumKeys(arg any) (int, bool) {
	switch v := arg.(type) {
	case int:
		return v, v >= 0
	case int64:
		return int(v), v >= 0 && v <= math.MaxInt
	case uint64:
		if v > math.MaxInt {
			return 0, false
		}
		return int(v), true
	case string:
		n, err := strconv.Atoi(v)
		return n, err == nil && n >= 0
	default:
		return 0, false
	}
}

func filterBackupExportedKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		if isBackupExportedKey(key) {
			out = append(out, key)
		}
	}
	return out
}

func stringSliceToAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

func mapKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	return out
}

// --- Lua scripts ---

var linkViewerIdentityScript = redis.NewScript(`
local existing = redis.call("HGET", KEYS[1], "twitch_user_id")
if existing and existing ~= "" and existing ~= ARGV[2] then
  return redis.error_reply("DIFFERENT_TWITCH")
end
redis.call("HSET", KEYS[1],
  "twitch_user_id", ARGV[2],
  "twitch_login", ARGV[3],
  "twitch_display_name", ARGV[4],
  "language", ARGV[5],
  "verified_at", ARGV[6]
)
redis.call("SET", KEYS[2], ARGV[1])
redis.call("SADD", KEYS[3], ARGV[1])
return 1
`)
