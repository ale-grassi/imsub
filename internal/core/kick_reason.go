package core

import (
	"errors"
	"fmt"
)

// KickReason labels why a Telegram group removal was attempted.
type KickReason string

// Kick reasons are low-cardinality workflow labels for Telegram member removals.
const (
	KickReasonBlocklist           KickReason = "blocklist"
	KickReasonCreatorReset        KickReason = "creator_reset"
	KickReasonDisplacedUser       KickReason = "displaced_user"
	KickReasonGroupGracePolicy    KickReason = "group_grace_policy"
	KickReasonGroupPolicy         KickReason = "group_policy"
	KickReasonGroupUnregistration KickReason = "group_unregistration"
	KickReasonSubscriptionEnd     KickReason = "subscription_end"
	KickReasonSubscriptionGrace   KickReason = "subscription_grace"
	KickReasonViewerReset         KickReason = "viewer_reset"
)

// KickSkipReason classifies why Telegram refused a banChatMember call with a
// non-retryable 400/403 error.
type KickSkipReason string

// Kick skip reasons are low-cardinality classifications of Telegram banChatMember rejections.
const (
	KickSkipReasonNotMember   KickSkipReason = "not_member"
	KickSkipReasonNoRights    KickSkipReason = "no_rights"
	KickSkipReasonTargetAdmin KickSkipReason = "target_admin"
	KickSkipReasonChatGone    KickSkipReason = "chat_gone"
	KickSkipReasonBadRequest  KickSkipReason = "bad_request"
	KickSkipReasonForbidden   KickSkipReason = "forbidden"
)

// KickSkippedError reports that Telegram rejected a banChatMember call for a
// classified permanent/permission reason rather than removing the user.
type KickSkippedError struct {
	Reason KickSkipReason
	Err    error
}

func (e *KickSkippedError) Error() string {
	if e == nil {
		return "kick skipped"
	}
	if e.Err == nil {
		return fmt.Sprintf("kick skipped (%s)", e.Reason)
	}
	return fmt.Sprintf("kick skipped (%s): %v", e.Reason, e.Err)
}

func (e *KickSkippedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// KickSkipReasonOf extracts the classified skip reason when err wraps *KickSkippedError.
func KickSkipReasonOf(err error) (KickSkipReason, bool) {
	var skipErr *KickSkippedError
	if errors.As(err, &skipErr) && skipErr != nil {
		return skipErr.Reason, true
	}
	return "", false
}
