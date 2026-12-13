package jobs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"

	"imsub/internal/platform/clock"
)

const (
	redisBackupKindFull        = "full"
	redisBackupKindIncremental = "incremental"
	backupTimestampLayout      = "2006-01-02T15-04-05Z"
)

// BackupObject holds the minimal S3 object metadata needed for backup retention pruning.
type BackupObject struct {
	Key          string
	LastModified time.Time
}

type backupExporter interface {
	ShouldCreateFullBackup(ctx context.Context, now time.Time, fullInterval time.Duration) (bool, error)
	CreateBackup(ctx context.Context, w io.Writer, kind, objectKey string, createdAt time.Time) (int, string, error)
	FinishBackup(ctx context.Context, token string, uploaded bool, kind, objectKey string, createdAt time.Time) error
}

type backupUploader interface {
	Upload(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
}

type backupPruner interface {
	ListBackupObjects(ctx context.Context, prefix string) ([]BackupObject, error)
	Delete(ctx context.Context, key string) error
}

type backupMetrics interface {
	RedisBackup(result string, d time.Duration, keyCount int, sizeBytes int64)
}

type redisBackupTask struct {
	exporter  backupExporter
	storage   backupUploader
	pruner    backupPruner
	metrics   backupMetrics
	logger    *slog.Logger
	now       func() time.Time
	fullEvery time.Duration
	retention time.Duration
}

// NewRedisBackupTask builds the periodic Redis backup uploader.
func NewRedisBackupTask(exporter backupExporter, storage backupUploader, logger *slog.Logger, metrics backupMetrics) Task {
	return NewRedisBackupTaskWithFullInterval(exporter, storage, logger, metrics, 168*time.Hour)
}

// NewRedisBackupTaskWithFullInterval builds the periodic Redis backup uploader with a full baseline cadence.
func NewRedisBackupTaskWithFullInterval(exporter backupExporter, storage backupUploader, logger *slog.Logger, metrics backupMetrics, fullEvery time.Duration) Task {
	return NewRedisBackupTaskWithRetention(exporter, storage, nil, logger, metrics, fullEvery, 0)
}

// NewRedisBackupTaskWithRetention builds the periodic Redis backup uploader
// with full baseline cadence and optional retention pruning for old S3 backups.
func NewRedisBackupTaskWithRetention(
	exporter backupExporter,
	storage backupUploader,
	pruner backupPruner,
	logger *slog.Logger,
	metrics backupMetrics,
	fullEvery time.Duration,
	retention time.Duration,
) Task {
	if logger == nil {
		logger = slog.Default()
	}
	if fullEvery <= 0 {
		fullEvery = 168 * time.Hour
	}
	if pruner == nil {
		if p, ok := storage.(backupPruner); ok {
			pruner = p
		}
	}
	return redisBackupTask{
		exporter:  exporter,
		storage:   storage,
		pruner:    pruner,
		metrics:   metrics,
		logger:    logger,
		now:       clock.Now,
		fullEvery: fullEvery,
		retention: retention,
	}
}

func (t redisBackupTask) Name() string { return "backup_redis" }

func (t redisBackupTask) Run(ctx context.Context) error {
	if t.exporter == nil || t.storage == nil {
		return nil
	}
	startedAt := time.Now() //nolint:forbidigo // Wall-clock duration measurement.
	createdAt := t.now().UTC()
	full, err := t.exporter.ShouldCreateFullBackup(ctx, createdAt, t.fullEvery)
	if err != nil {
		if t.metrics != nil {
			t.metrics.RedisBackup(taskResultFailed, time.Since(startedAt), 0, 0)
		}
		return fmt.Errorf("choose backup kind: %w", err)
	}
	kind := redisBackupKindIncremental
	nameKind := redisBackupKindIncremental
	if full {
		kind = redisBackupKindFull
		nameKind = redisBackupKindFull
	}
	objectKey := fmt.Sprintf("backups/%s/imsub-%s-%s.jsonl.gz", kind, nameKind, createdAt.Format(backupTimestampLayout))

	var buf bytes.Buffer
	keyCount, token, err := t.exporter.CreateBackup(ctx, &buf, kind, objectKey, createdAt)
	if err != nil {
		if token != "" {
			if finishErr := t.exporter.FinishBackup(ctx, token, false, kind, objectKey, createdAt); finishErr != nil {
				t.logger.Warn("redis backup tracking requeue failed", "object_key", objectKey, "error", finishErr)
			}
		}
		if t.metrics != nil {
			t.metrics.RedisBackup(taskResultFailed, time.Since(startedAt), 0, 0)
		}
		return fmt.Errorf("export backup: %w", err)
	}

	if err := t.storage.Upload(ctx, objectKey, bytes.NewReader(buf.Bytes()), int64(buf.Len()), "application/gzip"); err != nil {
		if finishErr := t.exporter.FinishBackup(ctx, token, false, kind, objectKey, createdAt); finishErr != nil {
			t.logger.Warn("redis backup tracking requeue failed", "object_key", objectKey, "error", finishErr)
		}
		if t.metrics != nil {
			t.metrics.RedisBackup(taskResultFailed, time.Since(startedAt), 0, 0)
		}
		return fmt.Errorf("upload backup: %w", err)
	}
	if err := t.exporter.FinishBackup(ctx, token, true, kind, objectKey, createdAt); err != nil {
		if t.metrics != nil {
			t.metrics.RedisBackup(taskResultFailed, time.Since(startedAt), 0, 0)
		}
		return fmt.Errorf("finish backup: %w", err)
	}
	// These metrics complement the runner-emitted background-job series with
	// backup-specific payload details such as key count and uploaded size.
	if t.metrics != nil {
		t.metrics.RedisBackup("ok", time.Since(startedAt), keyCount, int64(buf.Len()))
	}

	t.logger.Info("redis backup uploaded", "object_key", objectKey, "kind", kind, "keys", keyCount, "size_bytes", buf.Len())
	if t.retention > 0 && t.pruner != nil {
		t.pruneExpiredBackups(ctx, createdAt, objectKey)
	}
	return nil
}

func (t redisBackupTask) pruneExpiredBackups(ctx context.Context, now time.Time, currentKey string) {
	fullObjects, err := t.pruner.ListBackupObjects(ctx, "backups/full/")
	if err != nil {
		t.logger.Warn("redis backup retention list full backups failed", "error", err)
		return
	}
	incObjects, err := t.pruner.ListBackupObjects(ctx, "backups/incremental/")
	if err != nil {
		t.logger.Warn("redis backup retention list incremental backups failed", "error", err)
		return
	}

	keysToDelete := selectExpiredBackupKeys(fullObjects, incObjects, now.Add(-t.retention), currentKey)
	deleted := 0
	for _, key := range keysToDelete {
		if err := t.pruner.Delete(ctx, key); err != nil {
			t.logger.Warn("redis backup retention delete failed", "object_key", key, "error", err)
			continue
		}
		deleted++
	}
	if deleted > 0 {
		t.logger.Info("redis backup retention pruned old backups", "deleted", deleted, "retention", t.retention.String())
	}
}

type timedBackupObject struct {
	key string
	at  time.Time
}

// selectExpiredBackupKeys chooses backup keys that are strictly older than the
// retention cutoff without ever deleting the latest full backup or any full
// baseline still needed by retained incremental backups.
func selectExpiredBackupKeys(fullObjects, incObjects []BackupObject, cutoff time.Time, currentKey string) []string {
	fulls := make([]timedBackupObject, 0, len(fullObjects))
	for _, obj := range fullObjects {
		at, ok := backupObjectTime(obj, redisBackupKindFull)
		if !ok {
			continue
		}
		fulls = append(fulls, timedBackupObject{key: obj.Key, at: at})
	}
	if len(fulls) == 0 {
		return nil
	}
	slices.SortFunc(fulls, func(a, b timedBackupObject) int {
		if cmp := a.at.Compare(b.at); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.key, b.key)
	})

	// Keep the newest full backup at or before cutoff as the anchor baseline so
	// every incremental backup at or after cutoff retains its base full backup.
	// If all full backups are newer than cutoff, anchor at the oldest full so
	// no full backup is removed while any orphaned pre-oldest incrementals older
	// than cutoff can still be pruned.
	anchorIdx := 0
	for i, f := range fulls {
		if !f.at.After(cutoff) {
			anchorIdx = i
		}
	}
	anchor := fulls[anchorIdx]
	latestFullKey := fulls[len(fulls)-1].key

	var toDelete []string
	for i := range anchorIdx {
		if fulls[i].key == currentKey || fulls[i].key == latestFullKey {
			continue
		}
		toDelete = append(toDelete, fulls[i].key)
	}
	for _, obj := range incObjects {
		if obj.Key == currentKey {
			continue
		}
		at, ok := backupObjectTime(obj, redisBackupKindIncremental)
		if !ok {
			continue
		}
		if at.Before(anchor.at) && at.Before(cutoff) {
			toDelete = append(toDelete, obj.Key)
		}
	}
	return toDelete
}

func backupObjectTime(obj BackupObject, kind string) (time.Time, bool) {
	base := path.Base(obj.Key)
	prefix := "imsub-" + kind + "-"
	const suffix = ".jsonl.gz"
	if strings.HasPrefix(base, prefix) && strings.HasSuffix(base, suffix) {
		raw := strings.TrimSuffix(strings.TrimPrefix(base, prefix), suffix)
		if ts, err := time.Parse(backupTimestampLayout, raw); err == nil {
			return ts.UTC(), true
		}
	}
	if !obj.LastModified.IsZero() {
		return obj.LastModified.UTC(), true
	}
	return time.Time{}, false
}

func (t redisBackupTask) Classify(err error) string {
	if err != nil {
		return taskResultFailed
	}
	return "ok"
}
