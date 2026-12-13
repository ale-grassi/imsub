package core

import "time"

// Duration converts a configured subscription-end grace value to a duration.
func (g SubscriptionEndGrace) Duration() time.Duration {
	switch g {
	case SubscriptionEndGraceOff:
		return 0
	case SubscriptionEndGrace24h:
		return 24 * time.Hour
	case SubscriptionEndGrace48h:
		return 48 * time.Hour
	case SubscriptionEndGrace72h:
		return 72 * time.Hour
	default:
		return 0
	}
}

// Enabled reports whether delayed subscription-end removal is active.
func (g SubscriptionEndGrace) Enabled() bool {
	return g.Duration() > 0
}

// EffectiveSubscriptionEndGrace returns the grace value that applies to this
// group: its own override if set, otherwise the creator's default.
func (g ManagedGroup) EffectiveSubscriptionEndGrace(creator Creator) SubscriptionEndGrace {
	if g.SubscriptionEndGraceOverride != "" {
		return g.SubscriptionEndGraceOverride
	}
	return creator.SubscriptionEndGrace
}

// AllSubscriptionEndGraceDurations lists the non-off grace values in a
// stable order, used to bucket groups by effective grace duration and to
// address each possible pending-grace storage bucket for a creator/viewer
// pair (there is at most one pending record per value).
var AllSubscriptionEndGraceDurations = []SubscriptionEndGrace{
	SubscriptionEndGrace24h,
	SubscriptionEndGrace48h,
	SubscriptionEndGrace72h,
}

// GraceBucket groups the managed-group chat IDs that share the same
// effective subscription-end grace duration for one subscription-end event.
type GraceBucket struct {
	Grace   SubscriptionEndGrace
	ChatIDs []int64
	DueAt   time.Time
}

// PendingSubscriptionEndGrace captures a delayed removal scheduled after a
// subscription-end event, for one grace-duration bucket.
type PendingSubscriptionEndGrace struct {
	ID               string               `json:"id"`
	CreatorID        string               `json:"creator_id"`
	CreatorLogin     string               `json:"creator_login"`
	TwitchUserID     string               `json:"twitch_user_id"`
	TelegramUserID   int64                `json:"telegram_user_id"`
	ViewerLogin      string               `json:"viewer_login"`
	Language         string               `json:"language"`
	Grace            SubscriptionEndGrace `json:"grace,omitempty"`
	DueAt            time.Time            `json:"due_at"`
	CreatedAt        time.Time            `json:"created_at"`
	UpdatedAt        time.Time            `json:"updated_at"`
	Attempts         int                  `json:"attempts,omitempty"`
	CompletedChatIDs []int64              `json:"completed_chat_ids,omitempty"`
}

// ExpiredSubscriptionGraceResult is the transport-ready result of enforcing a
// delayed subscription-end removal.
type ExpiredSubscriptionGraceResult struct {
	TelegramUserID   int64
	Language         string
	ViewerLogin      string
	BroadcasterLogin string
	GroupNames       []string
}
