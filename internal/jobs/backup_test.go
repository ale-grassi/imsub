package jobs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

type fakeBackupExporter struct {
	count int
	data  []byte
	err   error
	full  bool
	token string

	finishUploaded bool
	finishCalls    int
	kind           string
}

type fakeBackupUploader struct {
	key         string
	size        int64
	contentType string
	body        []byte
	err         error
}

type fakeBackupMetrics struct {
	result    string
	duration  time.Duration
	keyCount  int
	sizeBytes int64
	calls     int
}

func (f *fakeBackupExporter) ShouldCreateFullBackup(_ context.Context, _ time.Time, _ time.Duration) (bool, error) {
	return f.full, nil
}

func (f *fakeBackupExporter) CreateBackup(_ context.Context, w io.Writer, kind, _ string, _ time.Time) (int, string, error) {
	f.kind = kind
	if f.err != nil {
		return 0, f.token, f.err
	}
	if _, err := w.Write(f.data); err != nil {
		return 0, "", err
	}
	return f.count, f.token, nil
}

func (f *fakeBackupExporter) FinishBackup(_ context.Context, _ string, uploaded bool, _ string, _ string, _ time.Time) error {
	f.finishUploaded = uploaded
	f.finishCalls++
	return nil
}

func (f *fakeBackupUploader) Upload(_ context.Context, key string, r io.Reader, size int64, contentType string) error {
	if f.err != nil {
		return f.err
	}
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.key = key
	f.size = size
	f.contentType = contentType
	f.body = body
	return nil
}

func (f *fakeBackupMetrics) RedisBackup(result string, d time.Duration, keyCount int, sizeBytes int64) {
	f.result = result
	f.duration = d
	f.keyCount = keyCount
	f.sizeBytes = sizeBytes
	f.calls++
}

func TestRedisBackupTaskUploadsSnapshot(t *testing.T) {
	t.Parallel()

	uploader := &fakeBackupUploader{}
	metrics := &fakeBackupMetrics{}
	exporter := &fakeBackupExporter{
		count: 3,
		data:  []byte("backup-bytes"),
		full:  true,
	}
	taskIface := NewRedisBackupTask(exporter, uploader, slog.New(slog.DiscardHandler), metrics)

	task, ok := taskIface.(redisBackupTask)
	if !ok {
		t.Fatalf("NewRedisBackupTask() type = %T, want redisBackupTask", taskIface)
	}
	task.now = func() time.Time { return time.Date(2026, 3, 12, 15, 4, 5, 0, time.UTC) }

	if err := task.Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if uploader.key != "backups/full/imsub-full-2026-03-12T15-04-05Z.jsonl.gz" {
		t.Fatalf("upload key = %q, want backup object key", uploader.key)
	}
	if uploader.contentType != "application/gzip" {
		t.Fatalf("upload content type = %q, want application/gzip", uploader.contentType)
	}
	if uploader.size != int64(len("backup-bytes")) {
		t.Fatalf("upload size = %d, want %d", uploader.size, len("backup-bytes"))
	}
	if !bytes.Equal(uploader.body, []byte("backup-bytes")) {
		t.Fatalf("upload body = %q, want %q", uploader.body, "backup-bytes")
	}
	if metrics.calls != 1 || metrics.result != "ok" {
		t.Fatalf("metrics = %+v, want one ok call", *metrics)
	}
	if metrics.keyCount != 3 || metrics.sizeBytes != int64(len("backup-bytes")) {
		t.Fatalf("metrics payload = (%d, %d), want (%d, %d)", metrics.keyCount, metrics.sizeBytes, 3, len("backup-bytes"))
	}
	if exporter.finishCalls != 1 || !exporter.finishUploaded || exporter.kind != "full" {
		t.Fatalf("exporter finish = (%d, %t, %q), want one uploaded full", exporter.finishCalls, exporter.finishUploaded, exporter.kind)
	}
}

func TestRedisBackupTaskClassifiesFailures(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("boom")
	metrics := &fakeBackupMetrics{}
	task := NewRedisBackupTask(&fakeBackupExporter{err: wantErr}, &fakeBackupUploader{}, nil, metrics)

	err := task.Run(t.Context())
	if err == nil {
		t.Fatal("Run() error = nil, want non-nil")
	}
	if got := task.Classify(err); got != taskResultFailed {
		t.Fatalf("Classify() = %q, want %q", got, taskResultFailed)
	}
	if metrics.calls != 1 || metrics.result != taskResultFailed || metrics.keyCount != 0 || metrics.sizeBytes != 0 {
		t.Fatalf("metrics = %+v, want one failed zeroed call", *metrics)
	}
}

func TestRedisBackupTaskRequeuesExportFailureAfterRotation(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("export failed")
	metrics := &fakeBackupMetrics{}
	exporter := &fakeBackupExporter{err: wantErr, token: "rotated-token"}
	task := NewRedisBackupTask(exporter, &fakeBackupUploader{}, nil, metrics)

	err := task.Run(t.Context())
	if err == nil {
		t.Fatal("Run() error = nil, want non-nil")
	}
	if exporter.finishCalls != 1 || exporter.finishUploaded {
		t.Fatalf("exporter finish = (%d, %t), want one failed requeue", exporter.finishCalls, exporter.finishUploaded)
	}
	if metrics.calls != 1 || metrics.result != taskResultFailed {
		t.Fatalf("metrics = %+v, want one failed call", *metrics)
	}
}

func TestRedisBackupTaskRecordsUploadFailureMetrics(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("upload failed")
	metrics := &fakeBackupMetrics{}
	exporter := &fakeBackupExporter{
		count: 2,
		data:  []byte("backup-bytes"),
	}
	task := NewRedisBackupTask(exporter, &fakeBackupUploader{err: wantErr}, nil, metrics)

	err := task.Run(t.Context())
	if err == nil {
		t.Fatal("Run() error = nil, want non-nil")
	}
	if metrics.calls != 1 || metrics.result != taskResultFailed || metrics.keyCount != 0 || metrics.sizeBytes != 0 {
		t.Fatalf("metrics = %+v, want one failed zeroed call", *metrics)
	}
	if exporter.finishCalls != 1 || exporter.finishUploaded {
		t.Fatalf("exporter finish = (%d, %t), want one failed requeue", exporter.finishCalls, exporter.finishUploaded)
	}
}

type fakeBackupPruner struct {
	byPrefix map[string][]BackupObject
	deleted  []string
	listErr  error
	delErr   error
}

func (f *fakeBackupPruner) ListBackupObjects(_ context.Context, prefix string) ([]BackupObject, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.byPrefix[prefix], nil
}

func (f *fakeBackupPruner) Delete(_ context.Context, key string) error {
	if f.delErr != nil {
		return f.delErr
	}
	f.deleted = append(f.deleted, key)
	return nil
}

func TestRedisBackupTaskPrunesExpiredObjectsSafely(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	// Retention is 30d => cutoff is 2026-03-21 12:00 UTC.
	// Full backups:
	// - Mar 01 (older than anchor => DELETE)
	// - Mar 15 (newest full <= cutoff => ANCHOR, KEEP for Mar 22 incremental)
	// - Apr 01 (newer than cutoff => KEEP)
	// Incremental backups:
	// - Mar 05 (older than anchor & cutoff => DELETE)
	// - Mar 18 (newer than anchor => KEEP alongside Mar 15 anchor)
	// - Apr 10 (newer than cutoff => KEEP)
	pruner := &fakeBackupPruner{
		byPrefix: map[string][]BackupObject{
			"backups/full/": {
				{Key: "backups/full/imsub-full-2026-03-01T00-00-00Z.jsonl.gz"},
				{Key: "backups/full/imsub-full-2026-03-15T00-00-00Z.jsonl.gz"},
				{Key: "backups/full/imsub-full-2026-04-01T00-00-00Z.jsonl.gz"},
			},
			"backups/incremental/": {
				{Key: "backups/incremental/imsub-incremental-2026-03-05T06-00-00Z.jsonl.gz"},
				{Key: "backups/incremental/imsub-incremental-2026-03-18T06-00-00Z.jsonl.gz"},
				{Key: "backups/incremental/imsub-incremental-2026-04-10T06-00-00Z.jsonl.gz"},
			},
		},
	}

	uploader := &fakeBackupUploader{}
	exporter := &fakeBackupExporter{count: 1, data: []byte("inc")}
	task := NewRedisBackupTaskWithRetention(exporter, uploader, pruner, slog.New(slog.DiscardHandler), nil, 168*time.Hour, 30*24*time.Hour).(redisBackupTask) //nolint:forcetypeassert // Test injects deterministic clock.
	task.now = func() time.Time { return now }

	if err := task.Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	wantDeleted := []string{
		"backups/full/imsub-full-2026-03-01T00-00-00Z.jsonl.gz",
		"backups/incremental/imsub-incremental-2026-03-05T06-00-00Z.jsonl.gz",
	}
	if len(pruner.deleted) != len(wantDeleted) || pruner.deleted[0] != wantDeleted[0] || pruner.deleted[1] != wantDeleted[1] {
		t.Fatalf("pruner.deleted = %v, want %v", pruner.deleted, wantDeleted)
	}
}

func TestSelectExpiredBackupKeysNeverDeletesOnlyFullBackup(t *testing.T) {
	t.Parallel()

	cutoff := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	fulls := []BackupObject{
		{Key: "backups/full/imsub-full-2026-01-01T00-00-00Z.jsonl.gz"},
	}
	got := selectExpiredBackupKeys(fulls, nil, cutoff, "")
	if len(got) != 0 {
		t.Fatalf("selectExpiredBackupKeys() = %v, want empty (must keep sole full backup)", got)
	}
}

func TestRedisBackupTaskPruneFailureDoesNotFailUpload(t *testing.T) {
	t.Parallel()

	pruner := &fakeBackupPruner{listErr: errors.New("s3 list error")}
	uploader := &fakeBackupUploader{}
	exporter := &fakeBackupExporter{count: 1, data: []byte("inc")}
	task := NewRedisBackupTaskWithRetention(exporter, uploader, pruner, slog.New(slog.DiscardHandler), nil, 168*time.Hour, 30*24*time.Hour)

	if err := task.Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v, want nil (prune is best-effort after successful upload)", err)
	}
}
