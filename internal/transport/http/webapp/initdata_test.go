package webapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testBotToken = "123456:test-bot-token"

// signInitData builds a valid Telegram initData query string for fields,
// computing the correct hash the same way ValidateInitData verifies it.
func signInitData(t *testing.T, botToken string, fields map[string]string) string {
	t.Helper()

	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+fields[k])
	}
	dataCheckString := strings.Join(pairs, "\n")

	secretKey := hmac.New(sha256.New, []byte("WebAppData"))
	secretKey.Write([]byte(botToken))
	mac := hmac.New(sha256.New, secretKey.Sum(nil))
	mac.Write([]byte(dataCheckString))
	hash := hex.EncodeToString(mac.Sum(nil))

	values := url.Values{}
	for k, v := range fields {
		values.Set(k, v)
	}
	values.Set("hash", hash)
	return values.Encode()
}

func defaultFields(now time.Time) map[string]string {
	return map[string]string{
		"auth_date": strconv.FormatInt(now.Unix(), 10),
		"user":      `{"id":42,"language_code":"en"}`,
		"query_id":  "AAabc123",
	}
}

func TestValidateInitDataValid(t *testing.T) {
	t.Parallel()

	now := time.Now()
	raw := signInitData(t, testBotToken, defaultFields(now))

	user, err := ValidateInitData(raw, testBotToken, now, 24*time.Hour)
	if err != nil {
		t.Fatalf("ValidateInitData() error = %v", err)
	}
	if user.ID != 42 || user.LanguageCode != "en" {
		t.Fatalf("user = %+v, want ID=42 LanguageCode=en", user)
	}
}

func TestValidateInitDataTamperedHash(t *testing.T) {
	t.Parallel()

	now := time.Now()
	raw := signInitData(t, testBotToken, defaultFields(now))
	values, _ := url.ParseQuery(raw)
	values.Set("hash", strings.Repeat("0", 64))

	_, err := ValidateInitData(values.Encode(), testBotToken, now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataBadHash.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataBadHash)
	}
}

func TestValidateInitDataTamperedField(t *testing.T) {
	t.Parallel()

	now := time.Now()
	raw := signInitData(t, testBotToken, defaultFields(now))
	values, _ := url.ParseQuery(raw)
	values.Set("user", `{"id":999,"language_code":"en"}`)

	_, err := ValidateInitData(values.Encode(), testBotToken, now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataBadHash.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataBadHash)
	}
}

func TestValidateInitDataExpired(t *testing.T) {
	t.Parallel()

	now := time.Now()
	fields := defaultFields(now.Add(-25 * time.Hour))
	raw := signInitData(t, testBotToken, fields)

	_, err := ValidateInitData(raw, testBotToken, now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataExpired.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataExpired)
	}
}

func TestValidateInitDataFutureAuthDate(t *testing.T) {
	t.Parallel()

	now := time.Now()
	fields := defaultFields(now.Add(1 * time.Hour))
	raw := signInitData(t, testBotToken, fields)

	_, err := ValidateInitData(raw, testBotToken, now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataExpired.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataExpired)
	}
}

func TestValidateInitDataMalformedQuery(t *testing.T) {
	t.Parallel()

	now := time.Now()
	_, err := ValidateInitData("hash=abc&user=%zz", testBotToken, now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataMalformed.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataMalformed)
	}
}

func TestValidateInitDataMissingHash(t *testing.T) {
	t.Parallel()

	now := time.Now()
	values := url.Values{}
	for k, v := range defaultFields(now) {
		values.Set(k, v)
	}

	_, err := ValidateInitData(values.Encode(), testBotToken, now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataMalformed.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataMalformed)
	}
}

func TestValidateInitDataMissingUser(t *testing.T) {
	t.Parallel()

	now := time.Now()
	fields := map[string]string{
		"auth_date": strconv.FormatInt(now.Unix(), 10),
	}
	raw := signInitData(t, testBotToken, fields)

	_, err := ValidateInitData(raw, testBotToken, now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataMissingUser.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataMissingUser)
	}
}

func TestValidateInitDataMalformedUserJSON(t *testing.T) {
	t.Parallel()

	now := time.Now()
	fields := map[string]string{
		"auth_date": strconv.FormatInt(now.Unix(), 10),
		"user":      "not-json",
	}
	raw := signInitData(t, testBotToken, fields)

	_, err := ValidateInitData(raw, testBotToken, now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataMalformed.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataMalformed)
	}
}

func TestValidateInitDataEmpty(t *testing.T) {
	t.Parallel()

	_, err := ValidateInitData("", testBotToken, time.Now(), 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataEmpty.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataEmpty)
	}
}

func TestValidateInitDataCrossBotTokenReplay(t *testing.T) {
	t.Parallel()

	now := time.Now()
	raw := signInitData(t, testBotToken, defaultFields(now))

	_, err := ValidateInitData(raw, "different-bot-token", now, 24*time.Hour)
	if err == nil || !strings.Contains(err.Error(), ErrInitDataBadHash.Error()) {
		t.Fatalf("ValidateInitData() error = %v, want %v", err, ErrInitDataBadHash)
	}
}
