// Package webapp implements the HTTP API and page host for the Telegram
// Mini App used by creators to manage their settings.
package webapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Errors returned by ValidateInitData. Callers should map all of them to a
// single generic "unauthorized" response and log the specific error
// server-side only, to avoid handing an attacker a validation-step oracle.
var (
	ErrInitDataEmpty       = errors.New("init data empty")
	ErrInitDataMalformed   = errors.New("init data malformed")
	ErrInitDataBadHash     = errors.New("init data hash mismatch")
	ErrInitDataExpired     = errors.New("init data expired")
	ErrInitDataMissingUser = errors.New("init data missing user")
)

// initDataClockSkewAllowance tolerates small forward clock skew between the
// Telegram client and this server when checking auth_date.
const initDataClockSkewAllowance = 1 * time.Minute

// InitDataUser is the subset of Telegram's initData "user" JSON object
// needed by the Mini App backend.
type InitDataUser struct {
	ID           int64  `json:"id"`
	LanguageCode string `json:"language_code"`
}

// ValidateInitData verifies raw (the value of Telegram.WebApp.initData) against
// botToken per https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app,
// checks auth_date freshness against now within maxAge, and returns the
// authenticated user.
func ValidateInitData(raw, botToken string, now time.Time, maxAge time.Duration) (InitDataUser, error) {
	if raw == "" {
		return InitDataUser{}, ErrInitDataEmpty
	}
	if botToken == "" {
		return InitDataUser{}, ErrInitDataBadHash
	}

	values, err := url.ParseQuery(raw)
	if err != nil {
		return InitDataUser{}, fmt.Errorf("%w: %w", ErrInitDataMalformed, err)
	}
	for _, vals := range values {
		if len(vals) != 1 {
			return InitDataUser{}, ErrInitDataMalformed
		}
	}

	receivedHash := values.Get("hash")
	if receivedHash == "" {
		return InitDataUser{}, ErrInitDataMalformed
	}
	values.Del("hash")

	if !validHash(values, botToken, receivedHash) {
		return InitDataUser{}, ErrInitDataBadHash
	}

	authDate, err := parseAuthDate(values.Get("auth_date"))
	if err != nil {
		return InitDataUser{}, err
	}
	if now.Sub(authDate) > maxAge || authDate.After(now.Add(initDataClockSkewAllowance)) {
		return InitDataUser{}, ErrInitDataExpired
	}

	return parseInitDataUser(values.Get("user"))
}

func validHash(values url.Values, botToken, receivedHash string) bool {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+values.Get(k))
	}
	dataCheckString := strings.Join(pairs, "\n")

	secretKey := hmac.New(sha256.New, []byte("WebAppData"))
	secretKey.Write([]byte(botToken))

	mac := hmac.New(sha256.New, secretKey.Sum(nil))
	mac.Write([]byte(dataCheckString))
	computedHash := hex.EncodeToString(mac.Sum(nil))

	return subtle.ConstantTimeCompare([]byte(computedHash), []byte(receivedHash)) == 1
}

func parseAuthDate(raw string) (time.Time, error) {
	authDateUnix, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: bad auth_date", ErrInitDataMalformed)
	}
	return time.Unix(authDateUnix, 0), nil
}

func parseInitDataUser(raw string) (InitDataUser, error) {
	if raw == "" {
		return InitDataUser{}, ErrInitDataMissingUser
	}
	var user InitDataUser
	if err := json.Unmarshal([]byte(raw), &user); err != nil {
		return InitDataUser{}, fmt.Errorf("%w: bad user json", ErrInitDataMalformed)
	}
	if user.ID <= 0 {
		return InitDataUser{}, ErrInitDataMissingUser
	}
	return user, nil
}
