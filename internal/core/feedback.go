package core

import "time"

// FeedbackStatus identifies the operator triage state of a user feedback report.
type FeedbackStatus string

const (
	// FeedbackStatusOpen indicates the report awaits operator review.
	FeedbackStatusOpen FeedbackStatus = "open"
	// FeedbackStatusResolved indicates the operator marked the report handled.
	FeedbackStatusResolved FeedbackStatus = "resolved"
)

// FeedbackRole describes the submitter's account state when a report was filed.
type FeedbackRole string

const (
	// FeedbackRoleViewer indicates a linked viewer-only user.
	FeedbackRoleViewer FeedbackRole = "viewer"
	// FeedbackRoleCreator indicates a linked creator-only user.
	FeedbackRoleCreator FeedbackRole = "creator"
	// FeedbackRoleBoth indicates a user with both viewer and creator accounts linked.
	FeedbackRoleBoth FeedbackRole = "both"
	// FeedbackRoleUnlinked indicates a user who has not linked Twitch yet.
	FeedbackRoleUnlinked FeedbackRole = "unlinked"
	// FeedbackRoleUnknown is used for telemetry emitted before the submitter's account role is resolved.
	FeedbackRoleUnknown FeedbackRole = "unknown"
)

const (
	// MaxFeedbackMessageRunes caps the UTF-8 character count of a single /report submission.
	MaxFeedbackMessageRunes = 1500
	// FeedbackPendingTTL bounds how long interactive /report waits for the user's reply.
	FeedbackPendingTTL = 10 * time.Minute
	// FeedbackRateLimitWindow is the sliding/fixed window for per-user /report throttling.
	FeedbackRateLimitWindow = time.Hour
	// FeedbackRateLimitMax caps how many /report messages one user can submit per window.
	FeedbackRateLimitMax = 5
	// FeedbackResolvedRetention bounds how long resolved reports are retained before automated privacy cleanup.
	FeedbackResolvedRetention = 90 * 24 * time.Hour
)

// FeedbackReport is a user or creator feedback message persisted in Redis for periodic review.
type FeedbackReport struct {
	ID             string         `json:"id"`
	TelegramUserID int64          `json:"telegram_user_id,omitempty"`
	Role           FeedbackRole   `json:"role"`
	TwitchLogin    string         `json:"twitch_login,omitempty"`
	Language       string         `json:"language,omitempty"`
	Message        string         `json:"message"`
	Status         FeedbackStatus `json:"status"`
	CreatedAt      time.Time      `json:"created_at"`
	ResolvedAt     time.Time      `json:"resolved_at,omitzero"`
}
