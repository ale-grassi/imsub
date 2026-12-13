package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultS3Region is the fallback region used when IMSUB_S3_REGION is unset.
const DefaultS3Region = "auto"

// ErrMissingEnv indicates one or more required environment variables are not set.
var ErrMissingEnv = errors.New("missing env vars")

var (
	errInvalidBackupInterval       = errors.New("IMSUB_BACKUP_INTERVAL must be > 0")
	errInvalidFullBackupInterval   = errors.New("IMSUB_FULL_BACKUP_INTERVAL must be > 0")
	errInvalidBackupRetention      = errors.New("IMSUB_BACKUP_RETENTION must be >= 0")
	errInvalidUnlinkedCreatorTTL   = errors.New("IMSUB_UNLINKED_CREATOR_RETENTION must be >= 0")
	errInvalidReconnectCreatorTTL  = errors.New("IMSUB_RECONNECT_CREATOR_RETENTION must be >= 0")
	errInvalidOrphanConsentTTL     = errors.New("IMSUB_ORPHAN_CONSENT_RETENTION must be >= 0")
	errInvalidOperatorAlertChatID  = errors.New("IMSUB_OPERATOR_ALERT_CHAT_ID must be a non-zero integer")
	errInvalidOperatorAlertThread  = errors.New("IMSUB_OPERATOR_ALERT_THREAD_ID must be > 0")
	errOperatorAlertThreadRequires = errors.New("IMSUB_OPERATOR_ALERT_THREAD_ID requires IMSUB_OPERATOR_ALERT_CHAT_ID")
)

// Config holds runtime configuration sourced from environment variables.
type Config struct {
	TelegramBotToken          string
	TelegramWebhookSecret     string
	TelegramWebhookPath       string
	WebAppPath                string
	TelegramMTProtoAppID      int
	TelegramMTProtoHash       string
	TelegramMTProtoSession    string
	TwitchClientID            string
	TwitchClientSecret        string
	TwitchEventSubSecret      string
	PublicBaseURL             string
	TwitchWebhookPath         string
	ListenAddr                string
	RedisURL                  string
	DebugLogs                 bool
	MetricsEnabled            bool
	MetricsPath               string
	MetricsListenAddr         string
	S3Endpoint                string
	S3Bucket                  string
	S3AccessKeyID             string
	S3SecretAccessKey         string
	S3Region                  string
	BackupInterval            time.Duration
	FullBackupInterval        time.Duration
	BackupRetention           time.Duration
	PrivacyPolicyURL          string
	PrivacyPolicyVersion      string
	PrivacyReceiptTTL         time.Duration
	UntrackedRetention        time.Duration
	OrphanConsentRetention    time.Duration
	UnlinkedCreatorRetention  time.Duration
	ReconnectCreatorRetention time.Duration
	GodTelegramUserIDs        []int64
	OperatorAlertChatID       int64
	OperatorAlertThreadID     int
}

// OperatorAlertsEnabled reports whether the Telegram operator alert channel is configured.
func (c Config) OperatorAlertsEnabled() bool {
	return c.OperatorAlertChatID != 0
}

// MTProtoEnabled reports whether MTProto bootstrap support is fully configured.
func (c Config) MTProtoEnabled() bool {
	return c.TelegramMTProtoAppID > 0 &&
		c.TelegramMTProtoHash != "" &&
		c.TelegramMTProtoSession != ""
}

// Load reads, normalizes, and validates configuration from the environment.
func Load() (Config, error) {
	cfg := Config{
		TelegramBotToken:       os.Getenv("IMSUB_TELEGRAM_BOT_TOKEN"),
		TelegramWebhookSecret:  os.Getenv("IMSUB_TELEGRAM_WEBHOOK_SECRET"),
		TelegramWebhookPath:    os.Getenv("IMSUB_TELEGRAM_WEBHOOK_PATH"),
		WebAppPath:             os.Getenv("IMSUB_WEBAPP_PATH"),
		TelegramMTProtoHash:    strings.TrimSpace(os.Getenv("IMSUB_TELEGRAM_MTPROTO_API_HASH")),
		TelegramMTProtoSession: strings.TrimSpace(os.Getenv("IMSUB_TELEGRAM_MTPROTO_SESSION")),
		TwitchClientID:         os.Getenv("IMSUB_TWITCH_CLIENT_ID"),
		TwitchClientSecret:     os.Getenv("IMSUB_TWITCH_CLIENT_SECRET"),
		TwitchEventSubSecret:   os.Getenv("IMSUB_TWITCH_EVENTSUB_SECRET"),
		PublicBaseURL:          strings.TrimRight(os.Getenv("IMSUB_PUBLIC_BASE_URL"), "/"),
		TwitchWebhookPath:      os.Getenv("IMSUB_TWITCH_WEBHOOK_PATH"),
		ListenAddr:             os.Getenv("IMSUB_LISTEN_ADDR"),
		RedisURL:               os.Getenv("IMSUB_REDIS_URL"),
		DebugLogs:              IsTrueEnv(os.Getenv("IMSUB_DEBUG_LOGS")),
		MetricsEnabled:         !IsFalseEnv(os.Getenv("IMSUB_METRICS_ENABLED")),
		MetricsPath:            os.Getenv("IMSUB_METRICS_PATH"),
		MetricsListenAddr:      strings.TrimSpace(os.Getenv("IMSUB_METRICS_LISTEN_ADDR")),
		S3Endpoint:             strings.TrimSpace(os.Getenv("IMSUB_S3_ENDPOINT")),
		S3Bucket:               strings.TrimSpace(os.Getenv("IMSUB_S3_BUCKET")),
		S3AccessKeyID:          strings.TrimSpace(os.Getenv("IMSUB_S3_ACCESS_KEY_ID")),
		S3SecretAccessKey:      strings.TrimSpace(os.Getenv("IMSUB_S3_SECRET_ACCESS_KEY")),
		S3Region:               strings.TrimSpace(os.Getenv("IMSUB_S3_REGION")),
		PrivacyPolicyURL:       strings.TrimSpace(os.Getenv("IMSUB_PRIVACY_POLICY_URL")),
		PrivacyPolicyVersion:   strings.TrimSpace(os.Getenv("IMSUB_PRIVACY_POLICY_VERSION")),
	}
	godIDs, err := parseTelegramUserIDsEnv(os.Getenv("IMSUB_GOD_TELEGRAM_USER_IDS"))
	if err != nil {
		return Config{}, fmt.Errorf("parse IMSUB_GOD_TELEGRAM_USER_IDS: %w", err)
	}
	cfg.GodTelegramUserIDs = godIDs

	if rawChatID := strings.TrimSpace(os.Getenv("IMSUB_OPERATOR_ALERT_CHAT_ID")); rawChatID != "" {
		chatID, err := strconv.ParseInt(rawChatID, 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("parse IMSUB_OPERATOR_ALERT_CHAT_ID: %w", err)
		}
		if chatID == 0 {
			return Config{}, errInvalidOperatorAlertChatID
		}
		cfg.OperatorAlertChatID = chatID
	}
	if rawThreadID := strings.TrimSpace(os.Getenv("IMSUB_OPERATOR_ALERT_THREAD_ID")); rawThreadID != "" {
		threadID, err := strconv.Atoi(rawThreadID)
		if err != nil {
			return Config{}, fmt.Errorf("parse IMSUB_OPERATOR_ALERT_THREAD_ID: %w", err)
		}
		if threadID <= 0 {
			return Config{}, errInvalidOperatorAlertThread
		}
		if cfg.OperatorAlertChatID == 0 {
			return Config{}, errOperatorAlertThreadRequires
		}
		cfg.OperatorAlertThreadID = threadID
	}

	backupIntervalRaw := strings.TrimSpace(os.Getenv("IMSUB_BACKUP_INTERVAL"))
	fullBackupIntervalRaw := strings.TrimSpace(os.Getenv("IMSUB_FULL_BACKUP_INTERVAL"))
	mtprotoAppIDRaw := strings.TrimSpace(os.Getenv("IMSUB_TELEGRAM_MTPROTO_API_ID"))
	if mtprotoAppIDRaw != "" {
		mtprotoAppID, err := strconv.Atoi(mtprotoAppIDRaw)
		if err != nil {
			return Config{}, fmt.Errorf("parse IMSUB_TELEGRAM_MTPROTO_API_ID: %w", err)
		}
		cfg.TelegramMTProtoAppID = mtprotoAppID
	}
	if backupIntervalRaw == "" {
		cfg.BackupInterval = 6 * time.Hour
	} else {
		parsedInterval, err := time.ParseDuration(backupIntervalRaw)
		if err != nil {
			return Config{}, fmt.Errorf("parse IMSUB_BACKUP_INTERVAL: %w", err)
		}
		cfg.BackupInterval = parsedInterval
	}
	if fullBackupIntervalRaw == "" {
		cfg.FullBackupInterval = 168 * time.Hour
	} else {
		parsedInterval, err := time.ParseDuration(fullBackupIntervalRaw)
		if err != nil {
			return Config{}, fmt.Errorf("parse IMSUB_FULL_BACKUP_INTERVAL: %w", err)
		}
		cfg.FullBackupInterval = parsedInterval
	}
	privacyReceiptTTLRaw := strings.TrimSpace(os.Getenv("IMSUB_PRIVACY_RECEIPT_TTL"))
	if privacyReceiptTTLRaw == "" {
		cfg.PrivacyReceiptTTL = 30 * 24 * time.Hour
	} else {
		parsedTTL, err := time.ParseDuration(privacyReceiptTTLRaw)
		if err != nil {
			return Config{}, fmt.Errorf("parse IMSUB_PRIVACY_RECEIPT_TTL: %w", err)
		}
		cfg.PrivacyReceiptTTL = parsedTTL
	}
	untrackedRetentionRaw := strings.TrimSpace(os.Getenv("IMSUB_UNTRACKED_RETENTION"))
	if untrackedRetentionRaw == "" {
		cfg.UntrackedRetention = 90 * 24 * time.Hour
	} else {
		parsedRetention, err := time.ParseDuration(untrackedRetentionRaw)
		if err != nil {
			return Config{}, fmt.Errorf("parse IMSUB_UNTRACKED_RETENTION: %w", err)
		}
		cfg.UntrackedRetention = parsedRetention
	}
	var parseDurErr error
	if cfg.BackupRetention, parseDurErr = parseNonNegativeDurationEnv("IMSUB_BACKUP_RETENTION", 30*24*time.Hour, errInvalidBackupRetention); parseDurErr != nil {
		return Config{}, parseDurErr
	}
	if cfg.OrphanConsentRetention, parseDurErr = parseNonNegativeDurationEnv("IMSUB_ORPHAN_CONSENT_RETENTION", 30*24*time.Hour, errInvalidOrphanConsentTTL); parseDurErr != nil {
		return Config{}, parseDurErr
	}
	if cfg.UnlinkedCreatorRetention, parseDurErr = parseNonNegativeDurationEnv("IMSUB_UNLINKED_CREATOR_RETENTION", 30*24*time.Hour, errInvalidUnlinkedCreatorTTL); parseDurErr != nil {
		return Config{}, parseDurErr
	}
	if cfg.ReconnectCreatorRetention, parseDurErr = parseNonNegativeDurationEnv("IMSUB_RECONNECT_CREATOR_RETENTION", 60*24*time.Hour, errInvalidReconnectCreatorTTL); parseDurErr != nil {
		return Config{}, parseDurErr
	}

	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8080"
	}
	if cfg.TwitchWebhookPath == "" {
		cfg.TwitchWebhookPath = "/webhooks/twitch"
	}
	if !strings.HasPrefix(cfg.TwitchWebhookPath, "/") {
		cfg.TwitchWebhookPath = "/" + cfg.TwitchWebhookPath
	}
	if cfg.TelegramWebhookPath == "" {
		cfg.TelegramWebhookPath = "/webhooks/telegram"
	}
	if !strings.HasPrefix(cfg.TelegramWebhookPath, "/") {
		cfg.TelegramWebhookPath = "/" + cfg.TelegramWebhookPath
	}
	if cfg.WebAppPath == "" {
		cfg.WebAppPath = "/app/creator"
	}
	if !strings.HasPrefix(cfg.WebAppPath, "/") {
		cfg.WebAppPath = "/" + cfg.WebAppPath
	}
	cfg.WebAppPath = strings.TrimRight(cfg.WebAppPath, "/")
	if cfg.WebAppPath == "" {
		cfg.WebAppPath = "/app/creator"
	}
	if cfg.MetricsPath == "" {
		cfg.MetricsPath = "/metrics"
	}
	if !strings.HasPrefix(cfg.MetricsPath, "/") {
		cfg.MetricsPath = "/" + cfg.MetricsPath
	}
	if cfg.S3Region == "" {
		cfg.S3Region = DefaultS3Region
	}
	if cfg.PrivacyPolicyVersion == "" {
		cfg.PrivacyPolicyVersion = "v1"
	}

	required := []struct {
		key string
		val string
	}{
		{key: "IMSUB_TELEGRAM_BOT_TOKEN", val: cfg.TelegramBotToken},
		{key: "IMSUB_TWITCH_CLIENT_ID", val: cfg.TwitchClientID},
		{key: "IMSUB_TWITCH_CLIENT_SECRET", val: cfg.TwitchClientSecret},
		{key: "IMSUB_TWITCH_EVENTSUB_SECRET", val: cfg.TwitchEventSubSecret},
		{key: "IMSUB_PUBLIC_BASE_URL", val: cfg.PublicBaseURL},
		{key: "IMSUB_REDIS_URL", val: cfg.RedisURL},
	}
	missing := make([]string, 0, len(required))
	for _, req := range required {
		if strings.TrimSpace(req.val) == "" {
			missing = append(missing, req.key)
		}
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing env vars %s: %w", strings.Join(missing, ", "), ErrMissingEnv)
	}
	if mtprotoAppIDRaw != "" || cfg.TelegramMTProtoHash != "" || cfg.TelegramMTProtoSession != "" {
		mtprotoMissing := make([]string, 0, 3)
		for _, req := range []struct {
			key string
			val string
		}{
			{key: "IMSUB_TELEGRAM_MTPROTO_API_ID", val: mtprotoAppIDRaw},
			{key: "IMSUB_TELEGRAM_MTPROTO_API_HASH", val: cfg.TelegramMTProtoHash},
			{key: "IMSUB_TELEGRAM_MTPROTO_SESSION", val: cfg.TelegramMTProtoSession},
		} {
			if strings.TrimSpace(req.val) == "" {
				mtprotoMissing = append(mtprotoMissing, req.key)
			}
		}
		if len(mtprotoMissing) > 0 {
			return Config{}, fmt.Errorf("missing env vars %s: %w", strings.Join(mtprotoMissing, ", "), ErrMissingEnv)
		}
	}
	if anyBackupConfigSet(cfg) {
		backupRequired := []struct {
			key string
			val string
		}{
			{key: "IMSUB_S3_ENDPOINT", val: cfg.S3Endpoint},
			{key: "IMSUB_S3_BUCKET", val: cfg.S3Bucket},
			{key: "IMSUB_S3_ACCESS_KEY_ID", val: cfg.S3AccessKeyID},
			{key: "IMSUB_S3_SECRET_ACCESS_KEY", val: cfg.S3SecretAccessKey},
		}
		backupMissing := make([]string, 0, len(backupRequired))
		for _, req := range backupRequired {
			if strings.TrimSpace(req.val) == "" {
				backupMissing = append(backupMissing, req.key)
			}
		}
		if len(backupMissing) > 0 {
			return Config{}, fmt.Errorf("missing env vars %s: %w", strings.Join(backupMissing, ", "), ErrMissingEnv)
		}
		if cfg.BackupInterval <= 0 {
			return Config{}, errInvalidBackupInterval
		}
		if cfg.FullBackupInterval <= 0 {
			return Config{}, errInvalidFullBackupInterval
		}
	}

	return cfg, nil
}

// WebAppURL returns the normalized public URL for the creator settings Mini
// App (with trailing slash), or empty when either PublicBaseURL or WebAppPath
// is unconfigured.
func (c Config) WebAppURL() string {
	base := strings.TrimRight(strings.TrimSpace(c.PublicBaseURL), "/")
	path := strings.TrimRight(strings.TrimSpace(c.WebAppPath), "/")
	if base == "" || path == "" {
		return ""
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + path + "/"
}

// BackupEnabled reports whether S3-backed periodic backups are configured.
func (c Config) BackupEnabled() bool {
	return c.S3Endpoint != "" &&
		c.S3Bucket != "" &&
		c.S3AccessKeyID != "" &&
		c.S3SecretAccessKey != ""
}

func anyBackupConfigSet(cfg Config) bool {
	return cfg.S3Endpoint != "" ||
		cfg.S3Bucket != "" ||
		cfg.S3AccessKeyID != "" ||
		cfg.S3SecretAccessKey != ""
}

// IsTrueEnv reports whether v matches a truthy environment value.
func IsTrueEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on", "debug":
		return true
	default:
		return false
	}
}

// IsFalseEnv reports whether v matches a falsy environment value.
func IsFalseEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "no", "off":
		return true
	default:
		return false
	}
}

func parseNonNegativeDurationEnv(key string, defaultVal time.Duration, invalidErr error) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return defaultVal, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", key, err)
	}
	if d < 0 {
		return 0, invalidErr
	}
	return d, nil
}

func parseTelegramUserIDsEnv(raw string) ([]int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	out := make([]int64, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid telegram user id %q: %w", part, err)
		}
		if id == 0 {
			continue
		}
		out = append(out, id)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
