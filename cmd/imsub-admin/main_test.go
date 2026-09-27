package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"imsub/internal/adapter/s3"

	"github.com/gotd/td/telegram/auth/qrlogin"
	"github.com/gotd/td/tg"
)

type fakeBackupObjectStore struct {
	objects []s3.ObjectInfo
	bodies  map[string][]byte
}

func (f fakeBackupObjectStore) ListPrefix(_ context.Context, _ string) ([]s3.ObjectInfo, error) {
	return append([]s3.ObjectInfo(nil), f.objects...), nil
}

func (f fakeBackupObjectStore) Download(_ context.Context, key string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(f.bodies[key])), nil
}

func TestLoadBackupConfigReadsDotEnv(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	data := "" +
		"IMSUB_S3_ENDPOINT=fly.storage.tigris.dev\n" +
		"IMSUB_S3_BUCKET=imsub-backups\n" +
		"IMSUB_S3_ACCESS_KEY_ID=ak\n" +
		"IMSUB_S3_SECRET_ACCESS_KEY=sk\n"
	if err := os.WriteFile(envPath, []byte(data), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	cfg, err := loadBackupConfig(envPath)
	if err != nil {
		t.Fatalf("loadBackupConfig() error = %v", err)
	}
	if cfg.S3Region != "auto" {
		t.Fatalf("S3Region = %q, want auto", cfg.S3Region)
	}
}

func TestLoadBackupConfigRequiresKeys(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("IMSUB_REDIS_URL=redis://localhost:6379/0\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	_, err := loadBackupConfig(envPath)
	if err == nil {
		t.Fatal("loadBackupConfig() error = nil, want non-nil")
	}
}

func TestLoadMTProtoConfigReadsDotEnv(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env.dev")
	data := "" +
		"IMSUB_TELEGRAM_MTPROTO_API_ID=12345\n" +
		"IMSUB_TELEGRAM_MTPROTO_API_HASH=hash-value\n"
	if err := os.WriteFile(envPath, []byte(data), 0o600); err != nil {
		t.Fatalf("write .env.dev: %v", err)
	}

	cfg, err := loadMTProtoConfig(envPath)
	if err != nil {
		t.Fatalf("loadMTProtoConfig() error = %v", err)
	}
	if cfg.AppID != 12345 {
		t.Fatalf("AppID = %d, want 12345", cfg.AppID)
	}
	if cfg.AppHash != "hash-value" {
		t.Fatalf("AppHash = %q, want hash-value", cfg.AppHash)
	}
}

func TestLoadMTProtoConfigRequiresKeys(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env.dev")
	if err := os.WriteFile(envPath, []byte("IMSUB_TELEGRAM_MTPROTO_API_ID=\n"), 0o600); err != nil {
		t.Fatalf("write .env.dev: %v", err)
	}

	_, err := loadMTProtoConfig(envPath)
	if err == nil {
		t.Fatal("loadMTProtoConfig() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "IMSUB_TELEGRAM_MTPROTO_API_ID") || !strings.Contains(err.Error(), "IMSUB_TELEGRAM_MTPROTO_API_HASH") {
		t.Fatalf("loadMTProtoConfig() error = %v, want mtproto env mentions", err)
	}
}

func TestResolveRedisURLUsesOverride(t *testing.T) {
	t.Parallel()

	got, err := resolveRedisURL("/nonexistent/.env", "redis://override:6379/0")
	if err != nil {
		t.Fatalf("resolveRedisURL() error = %v", err)
	}
	if got != "redis://override:6379/0" {
		t.Fatalf("resolveRedisURL() = %q, want override", got)
	}
}

func TestResolveRedisURLReadsEnv(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("IMSUB_REDIS_URL=redis://localhost:6379/0\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	got, err := resolveRedisURL(envPath, "")
	if err != nil {
		t.Fatalf("resolveRedisURL() error = %v", err)
	}
	if got != "redis://localhost:6379/0" {
		t.Fatalf("resolveRedisURL() = %q, want env redis URL", got)
	}
}

func TestResolveRedisURLRequiresEnvRedisURL(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("IMSUB_S3_BUCKET=ignored\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	_, err := resolveRedisURL(envPath, "")
	if err == nil {
		t.Fatal("resolveRedisURL() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "IMSUB_REDIS_URL") {
		t.Fatalf("resolveRedisURL() error = %v, want IMSUB_REDIS_URL mention", err)
	}
}

func TestSelectLatestBackupKey(t *testing.T) {
	t.Parallel()

	key, err := selectLatestBackupKey([]s3.ObjectInfo{
		{Key: "backups/a.jsonl.gz", LastModified: time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)},
		{Key: "backups/b.jsonl.gz", LastModified: time.Date(2026, 3, 12, 12, 0, 0, 0, time.UTC)},
	})
	if err != nil {
		t.Fatalf("selectLatestBackupKey() error = %v", err)
	}
	if key != "backups/b.jsonl.gz" {
		t.Fatalf("selectLatestBackupKey() = %q, want latest key", key)
	}
}

func TestResolveRestoreChainForIncrementalBackup(t *testing.T) {
	t.Parallel()

	baseKey := "backups/full/imsub-full-2026-03-12T00-00-00Z.jsonl.gz"
	inc1Key := "backups/incremental/imsub-incremental-2026-03-12T06-00-00Z.jsonl.gz"
	inc2Key := "backups/incremental/imsub-incremental-2026-03-12T12-00-00Z.jsonl.gz"
	otherIncKey := "backups/incremental/imsub-incremental-2026-03-12T09-00-00Z.jsonl.gz"
	store := fakeBackupObjectStore{
		objects: []s3.ObjectInfo{
			{Key: baseKey, LastModified: time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC)},
			{Key: inc1Key, LastModified: time.Date(2026, 3, 12, 6, 0, 0, 0, time.UTC)},
			{Key: otherIncKey, LastModified: time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)},
			{Key: inc2Key, LastModified: time.Date(2026, 3, 12, 12, 0, 0, 0, time.UTC)},
		},
		bodies: map[string][]byte{
			baseKey:     gzipManifest(t, backupManifest{Format: backupFormat, Kind: "full", BaseFullKey: baseKey}),
			inc1Key:     gzipManifest(t, backupManifest{Format: backupFormat, Kind: "incremental", BaseFullKey: baseKey}),
			inc2Key:     gzipManifest(t, backupManifest{Format: backupFormat, Kind: "incremental", BaseFullKey: baseKey}),
			otherIncKey: gzipManifest(t, backupManifest{Format: backupFormat, Kind: "incremental", BaseFullKey: "backups/full/other.jsonl.gz"}),
		},
	}

	chain, err := resolveRestoreChain(context.Background(), store, inc2Key)
	if err != nil {
		t.Fatalf("resolveRestoreChain() error = %v", err)
	}
	want := []string{baseKey, inc1Key, inc2Key}
	if strings.Join(chain, ",") != strings.Join(want, ",") {
		t.Fatalf("resolveRestoreChain() = %v, want %v", chain, want)
	}
}

func gzipManifest(t *testing.T, manifest backupManifest) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if err := json.NewEncoder(gz).Encode(manifest); err != nil {
		t.Fatalf("encode manifest: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func TestUsageErrorIncludesBackupCommands(t *testing.T) {
	t.Parallel()

	err := usageError("missing command")
	if err == nil {
		t.Fatal("usageError() error = nil, want non-nil")
	}
	if !strings.Contains(err.Error(), "imsub-admin backup-download") {
		t.Fatalf("usageError() = %q, want backup-download usage", err)
	}
	if !strings.Contains(err.Error(), "imsub-admin backup-load") {
		t.Fatalf("usageError() = %q, want backup-load usage", err)
	}
	if !strings.Contains(err.Error(), "imsub-admin mtproto-session") {
		t.Fatalf("usageError() = %q, want mtproto-session usage", err)
	}
}

func TestInteractiveAuthCodeResendSwitchesDelivery(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	var resentHash string
	a := &interactiveAuth{
		reader: bufio.NewReader(strings.NewReader("resend\n12345\n")),
		writer: &out,
		phone:  "+10000000000",
		resend: func(_ context.Context, hash string) (tg.AuthSentCodeClass, error) {
			resentHash = hash
			return &tg.AuthSentCode{Type: &tg.AuthSentCodeTypeSMS{Length: 5}, PhoneCodeHash: hash}, nil
		},
	}
	sent := &tg.AuthSentCode{Type: &tg.AuthSentCodeTypeApp{Length: 5}, PhoneCodeHash: "hash-1"}
	sent.SetNextType(&tg.AuthCodeTypeSMS{})

	code, err := a.Code(context.Background(), sent)
	if err != nil {
		t.Fatalf("Code() error = %v", err)
	}
	if code != "12345" {
		t.Fatalf("Code() = %q, want 12345", code)
	}
	if resentHash != "hash-1" {
		t.Fatalf("resend hash = %q, want hash-1", resentHash)
	}
	for _, want := range []string{"auth.sentCodeTypeApp", "auth.codeTypeSms", "auth.sentCodeTypeSms"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("output %q missing %q", out.String(), want)
		}
	}
}

func TestInteractiveAuthCodeRepromptsOnEmptyInput(t *testing.T) {
	t.Parallel()

	a := &interactiveAuth{reader: bufio.NewReader(strings.NewReader("\n\n54321\n")), writer: io.Discard}
	code, err := a.Code(context.Background(), &tg.AuthSentCode{Type: &tg.AuthSentCodeTypeApp{Length: 5}})
	if err != nil {
		t.Fatalf("Code() error = %v", err)
	}
	if code != "54321" {
		t.Fatalf("Code() = %q, want 54321", code)
	}
}

func TestInteractiveAuthCodeFailsWhenInputCloses(t *testing.T) {
	t.Parallel()

	a := &interactiveAuth{reader: bufio.NewReader(strings.NewReader("")), writer: io.Discard}
	if _, err := a.Code(context.Background(), &tg.AuthSentCode{Type: &tg.AuthSentCodeTypeApp{Length: 5}}); !errors.Is(err, errMTProtoCodeMissing) {
		t.Fatalf("Code() error = %v, want errMTProtoCodeMissing", err)
	}
}

func TestNormalizePhone(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"+4915140385175":      "+4915140385175",
		" +49 151 40385175 ":  "+4915140385175",
		"+49 (151) 4038-5175": "+4915140385175",
	} {
		if got := normalizePhone(in); got != want {
			t.Errorf("normalizePhone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRunMTProtoSessionRejectsUnquotedPhoneParts(t *testing.T) {
	t.Parallel()

	err := runMTProtoSession([]string{"-phone", "+49", "151", "40385175"})
	if !errors.Is(err, errMTProtoUnexpectedArgs) {
		t.Fatalf("runMTProtoSession() error = %v, want errMTProtoUnexpectedArgs", err)
	}
}

func TestShowLoginQRWritesTerminalAndPNG(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	pngPath := filepath.Join(t.TempDir(), "qr.png")
	token := qrlogin.NewToken([]byte("login-token"), int(time.Now().Add(time.Minute).Unix()))
	if err := showLoginQR(&out, token, pngPath); err != nil {
		t.Fatalf("showLoginQR() error = %v", err)
	}
	raw, err := os.ReadFile(pngPath) // #nosec G304 -- path is a test temp dir.
	if err != nil {
		t.Fatalf("read png: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte("\x89PNG")) {
		t.Fatal("qr file is not a PNG")
	}
	if !strings.Contains(out.String(), "Link Desktop Device") || !strings.Contains(out.String(), "█") {
		t.Fatalf("terminal output missing QR or instructions: %q", out.String())
	}
}
