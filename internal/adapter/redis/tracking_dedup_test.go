package redis

import (
	"bytes"
	"testing"
	"time"

	"imsub/internal/core"

	"github.com/redis/go-redis/v9"
)

func TestBackupDirtyTrackingDedupsUntilRotation(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.rdb.Set(ctx, "imsub:dedup", "v1", 0).Err(); err != nil {
		t.Fatalf("first set: %v", err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDirty(), "imsub:dedup").Result(); err != nil || !ok {
		t.Fatalf("dirty member after first write = (%t, %v), want true nil", ok, err)
	}

	// Empty the live dirty set out-of-band so a re-added mark is observable.
	if err := s.rdb.SRem(skipBackupTracking(ctx), keyBackupDirty(), "imsub:dedup").Err(); err != nil {
		t.Fatalf("srem dirty: %v", err)
	}
	if err := s.rdb.Set(ctx, "imsub:dedup", "v2", 0).Err(); err != nil {
		t.Fatalf("second set: %v", err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDirty(), "imsub:dedup").Result(); err != nil || ok {
		t.Fatalf("dirty member after deduped write = (%t, %v), want false nil", ok, err)
	}

	// After a tracking rotation the next write must mark the key again.
	s.rotateTrackingGeneration()
	if err := s.rdb.Set(ctx, "imsub:dedup", "v3", 0).Err(); err != nil {
		t.Fatalf("third set: %v", err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDirty(), "imsub:dedup").Result(); err != nil || !ok {
		t.Fatalf("dirty member after rotation = (%t, %v), want true nil", ok, err)
	}
}

func TestBackupDeletedTrackingDedupsUntilRotation(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if err := s.rdb.Set(skipBackupTracking(ctx), "imsub:gone", "v1", 0).Err(); err != nil {
		t.Fatalf("seed first del: %v", err)
	}
	if err := s.rdb.Del(ctx, "imsub:gone").Err(); err != nil {
		t.Fatalf("first del: %v", err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDeleted(), "imsub:gone").Result(); err != nil || !ok {
		t.Fatalf("deleted member after first del = (%t, %v), want true nil", ok, err)
	}

	if err := s.rdb.SRem(skipBackupTracking(ctx), keyBackupDeleted(), "imsub:gone").Err(); err != nil {
		t.Fatalf("srem deleted: %v", err)
	}
	if err := s.rdb.Set(skipBackupTracking(ctx), "imsub:gone", "v2", 0).Err(); err != nil {
		t.Fatalf("seed second del: %v", err)
	}
	if err := s.rdb.Del(ctx, "imsub:gone").Err(); err != nil {
		t.Fatalf("second del: %v", err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDeleted(), "imsub:gone").Result(); err != nil || ok {
		t.Fatalf("deleted member after deduped del = (%t, %v), want false nil", ok, err)
	}

	s.rotateTrackingGeneration()
	if err := s.rdb.Set(skipBackupTracking(ctx), "imsub:gone", "v3", 0).Err(); err != nil {
		t.Fatalf("seed third del: %v", err)
	}
	if err := s.rdb.Del(ctx, "imsub:gone").Err(); err != nil {
		t.Fatalf("third del: %v", err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDeleted(), "imsub:gone").Result(); err != nil || !ok {
		t.Fatalf("deleted member after rotation = (%t, %v), want true nil", ok, err)
	}
}

func TestOAuthStateKeysExcludedFromBackupTracking(t *testing.T) {
	t.Parallel()

	for _, key := range []string{
		keyOAuthState("abc123"),
		keyPrivacyOAuthStates(7),
		keyEventMessage("msg-1"),
	} {
		if isBackupExportedKey(key) {
			t.Fatalf("isBackupExportedKey(%q) = true, want false", key)
		}
	}

	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SaveOAuthState(ctx, "abc123", core.OAuthStatePayload{TelegramUserID: 7}, time.Minute); err != nil {
		t.Fatalf("SaveOAuthState failed: %v", err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDirty(), keyOAuthState("abc123")).Result(); err != nil || ok {
		t.Fatalf("oauth state in dirty set = (%t, %v), want absent", ok, err)
	}
	// The per-user privacy index contains raw OAuth state keys and must also
	// stay excluded from backups.
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDirty(), keyPrivacyOAuthStates(7)).Result(); err != nil || ok {
		t.Fatalf("privacy oauth index in dirty set = (%t, %v), want absent", ok, err)
	}
	if already, err := s.MarkEventProcessed(ctx, "msg-1", time.Hour); err != nil || already {
		t.Fatalf("MarkEventProcessed = (%t, %v), want (false, nil)", already, err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDirty(), keyEventMessage("msg-1")).Result(); err != nil || ok {
		t.Fatalf("eventmsg key in dirty set = (%t, %v), want absent", ok, err)
	}
}

func TestEvalScriptMarksKeysForIncrementalBackup(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	if _, err := s.SaveUserIdentityOnly(ctx, 42, "tw-42", "alice", "Alice", "en"); err != nil {
		t.Fatalf("SaveUserIdentityOnly() error = %v", err)
	}
	for _, key := range []string{keyUserIdentity(42), keyTwitchToTelegram("tw-42"), keyUsersSet()} {
		if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDirty(), key).Result(); err != nil || !ok {
			t.Fatalf("dirty set member %q = (%t, %v), want true nil", key, ok, err)
		}
		if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDeleted(), key).Result(); err != nil || !ok {
			t.Fatalf("deleted set member %q = (%t, %v), want true nil", key, ok, err)
		}
	}

	// Verify end-to-end full + incremental backup/restore for a Lua script that
	// writes one string key and deletes another (miniredis DUMP supports strings).
	source := newTestStore(t)
	if err := source.rdb.Set(ctx, keyTwitchToTelegram("tw-old"), "99", 0).Err(); err != nil {
		t.Fatalf("seed old mapping: %v", err)
	}
	var full bytes.Buffer
	fullAt := time.Now().UTC()
	_, fullToken, err := source.CreateBackup(ctx, &full, BackupKindFull, "backups/full/base.jsonl.gz", fullAt)
	if err != nil {
		t.Fatalf("CreateBackup(full) error = %v", err)
	}
	if err := source.FinishBackup(ctx, fullToken, true, BackupKindFull, "backups/full/base.jsonl.gz", fullAt); err != nil {
		t.Fatalf("FinishBackup(full) error = %v", err)
	}

	script := redis.NewScript(`
		redis.call("SET", KEYS[1], ARGV[1])
		redis.call("DEL", KEYS[2])
		return 1
	`)
	if err := script.Run(ctx, source.rdb, []string{keyTwitchToTelegram("tw-new"), keyTwitchToTelegram("tw-old")}, "42").Err(); err != nil {
		t.Fatalf("eval script error = %v", err)
	}

	var inc bytes.Buffer
	if _, _, err := source.CreateBackup(ctx, &inc, BackupKindIncremental, "backups/incremental/next.jsonl.gz", time.Now().UTC()); err != nil {
		t.Fatalf("CreateBackup(incremental) error = %v", err)
	}

	target := newTestStore(t)
	if _, err := target.RestoreBackup(ctx, bytes.NewReader(full.Bytes())); err != nil {
		t.Fatalf("RestoreBackup(full) error = %v", err)
	}
	if _, err := target.RestoreBackup(ctx, bytes.NewReader(inc.Bytes())); err != nil {
		t.Fatalf("RestoreBackup(incremental) error = %v", err)
	}

	tgID, found, err := target.ResolveTelegramUserIDByTwitch(ctx, "tw-new")
	if err != nil || !found || tgID != 42 {
		t.Fatalf("restored tw-new = (%d, %t, %v), want (42, true, nil)", tgID, found, err)
	}
	if _, foundOld, err := target.ResolveTelegramUserIDByTwitch(ctx, "tw-old"); err != nil || foundOld {
		t.Fatalf("restored tw-old = (%t, %v), want (false, nil)", foundOld, err)
	}
}

func TestNoOpWritesSkipBackupTracking(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	ctx := t.Context()

	// Seed keys with tracking skipped so we only observe subsequent commands.
	if err := s.rdb.SAdd(skipBackupTracking(ctx), "imsub:noop:set", "existing").Err(); err != nil {
		t.Fatalf("seed set: %v", err)
	}
	if err := s.rdb.HSet(skipBackupTracking(ctx), "imsub:noop:hash", "f1", "v1").Err(); err != nil {
		t.Fatalf("seed hash: %v", err)
	}

	// No-op commands returning 0 / false must not enter backup tracking sets.
	if err := s.rdb.Del(ctx, "imsub:noop:missing").Err(); err != nil {
		t.Fatalf("del missing: %v", err)
	}
	if err := s.rdb.SRem(ctx, "imsub:noop:set", "absent").Err(); err != nil {
		t.Fatalf("srem absent: %v", err)
	}
	if err := s.rdb.SAdd(ctx, "imsub:noop:set", "existing").Err(); err != nil {
		t.Fatalf("sadd existing: %v", err)
	}
	if err := s.rdb.ZRem(ctx, "imsub:noop:zset", "absent").Err(); err != nil {
		t.Fatalf("zrem absent: %v", err)
	}
	if err := s.rdb.HDel(ctx, "imsub:noop:hash", "absent").Err(); err != nil {
		t.Fatalf("hdel absent: %v", err)
	}
	if err := s.rdb.HSetNX(ctx, "imsub:noop:hash", "f1", "v2").Err(); err != nil {
		t.Fatalf("hsetnx existing: %v", err)
	}

	if n, err := s.rdb.SCard(skipBackupTracking(ctx), keyBackupDirty()).Result(); err != nil || n != 0 {
		t.Fatalf("dirty set size after no-ops = (%d, %v), want 0 nil", n, err)
	}
	if n, err := s.rdb.SCard(skipBackupTracking(ctx), keyBackupDeleted()).Result(); err != nil || n != 0 {
		t.Fatalf("deleted set size after no-ops = (%d, %v), want 0 nil", n, err)
	}

	// Updating an existing hash field returns 0 from HSET but still mutates
	// the value, so it must remain tracked unconditionally.
	if err := s.rdb.HSet(ctx, "imsub:noop:hash", "f1", "v2").Err(); err != nil {
		t.Fatalf("hset overwrite: %v", err)
	}
	if ok, err := s.rdb.SIsMember(skipBackupTracking(ctx), keyBackupDirty(), "imsub:noop:hash").Result(); err != nil || !ok {
		t.Fatalf("dirty member after HSET overwrite = (%t, %v), want true nil", ok, err)
	}
}

func TestJobLockKeysExcludedFromBackupTracking(t *testing.T) {
	t.Parallel()

	for _, key := range []string{
		keyMemberCleanupJobLock("42"),
		keySubscriptionEndGraceLock("creator:viewer"),
	} {
		if isBackupExportedKey(key) {
			t.Fatalf("isBackupExportedKey(%q) = true, want false", key)
		}
	}

	s := newTestStore(t)
	ctx := t.Context()
	if claimed, err := s.ClaimMemberCleanupJob(ctx, "42", 0); err != nil || !claimed {
		t.Fatalf("ClaimMemberCleanupJob = (%t, %v), want (true, nil)", claimed, err)
	}
	if n, err := s.rdb.SCard(skipBackupTracking(ctx), keyBackupDirty()).Result(); err != nil || n != 0 {
		t.Fatalf("dirty set size after lock claim = (%d, %v), want 0 nil", n, err)
	}
}
