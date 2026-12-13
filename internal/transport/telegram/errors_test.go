package telegram

import (
	"errors"
	"fmt"
	"testing"

	"github.com/mymmrac/telego/telegoapi"
)

func TestIsForbidden(t *testing.T) {
	t.Parallel()

	if !IsForbidden(&telegoapi.Error{ErrorCode: 403, Description: "Forbidden: bot was blocked"}) {
		t.Error("IsForbidden(telegoapi.Error{ErrorCode: 403}) = false, want true")
	}
	if !IsForbidden(fmt.Errorf("wrapped: %w", &telegoapi.Error{ErrorCode: 403})) {
		t.Error("IsForbidden(wrapped telegoapi.Error{ErrorCode: 403}) = false, want true")
	}
	if IsForbidden(nil) {
		t.Error("IsForbidden(nil) = true, want false")
	}
	if IsForbidden(errors.New("some other error")) {
		t.Error("IsForbidden(errors.New(\"some other error\")) = true, want false")
	}
}

func TestIsBadRequest(t *testing.T) {
	t.Parallel()

	if !IsBadRequest(&telegoapi.Error{ErrorCode: 400, Description: "Bad Request: message not modified"}) {
		t.Error("IsBadRequest(telegoapi.Error{ErrorCode: 400}) = false, want true")
	}
	if IsBadRequest(nil) {
		t.Error("IsBadRequest(nil) = true, want false")
	}
	if IsBadRequest(errors.New("some other error")) {
		t.Error("IsBadRequest(errors.New(\"some other error\")) = true, want false")
	}
}

func TestIsTooManyRequests(t *testing.T) {
	t.Parallel()

	if !IsTooManyRequests(&telegoapi.Error{ErrorCode: 429, Description: "Too Many Requests"}) {
		t.Error("IsTooManyRequests(telegoapi.Error{ErrorCode: 429}) = false, want true")
	}
	if IsTooManyRequests(nil) {
		t.Error("IsTooManyRequests(nil) = true, want false")
	}
	if IsTooManyRequests(errors.New("some other error")) {
		t.Error("IsTooManyRequests(errors.New(\"some other error\")) = true, want false")
	}
}

func TestIsMessageNotModified(t *testing.T) {
	t.Parallel()

	if !IsMessageNotModified(&telegoapi.Error{ErrorCode: 400, Description: "Bad Request: message is not modified: specified new message content and reply markup are exactly the same"}) {
		t.Error("IsMessageNotModified(exact Telegram error) = false, want true")
	}
	if !IsMessageNotModified(&telegoapi.Error{ErrorCode: 400, Description: "Bad Request: message not modified"}) {
		t.Error("IsMessageNotModified(short variant) = false, want true")
	}
	if IsMessageNotModified(&telegoapi.Error{ErrorCode: 400, Description: "Bad Request: chat not found"}) {
		t.Error("IsMessageNotModified(unrelated 400) = true, want false")
	}
	if IsMessageNotModified(&telegoapi.Error{ErrorCode: 403, Description: "Forbidden: message is not modified"}) {
		t.Error("IsMessageNotModified(403) = true, want false")
	}
	if IsMessageNotModified(nil) {
		t.Error("IsMessageNotModified(nil) = true, want false")
	}
}
