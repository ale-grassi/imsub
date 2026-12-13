// Package telegram provides shared Telegram transport helpers.
package telegram

import (
	"errors"
	"net/http"
	"strings"

	"github.com/mymmrac/telego/telegoapi"
)

// IsForbidden reports whether err is a Telegram API 403 Forbidden response.
func IsForbidden(err error) bool {
	var apiErr *telegoapi.Error
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode == http.StatusForbidden
	}
	return false
}

// IsBadRequest reports whether err is a Telegram API 400 Bad Request response.
func IsBadRequest(err error) bool {
	var apiErr *telegoapi.Error
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode == http.StatusBadRequest
	}
	return false
}

// IsTooManyRequests reports whether err is a Telegram API 429 Too Many Requests response.
func IsTooManyRequests(err error) bool {
	var apiErr *telegoapi.Error
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode == http.StatusTooManyRequests
	}
	return false
}

// IsMessageNotModified reports whether err is Telegram's benign 400 response
// returned when editMessageText is called with identical content and markup.
func IsMessageNotModified(err error) bool {
	var apiErr *telegoapi.Error
	if !errors.As(err, &apiErr) || apiErr.ErrorCode != http.StatusBadRequest {
		return false
	}
	desc := strings.ToLower(apiErr.Description)
	return strings.Contains(desc, "message is not modified") || strings.Contains(desc, "message not modified")
}
