package webapp

import (
	"context"
	"net/http"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
)

type statusCreatorJSON struct {
	TwitchLogin          string `json:"twitch_login"`
	TwitchDisplayName    string `json:"twitch_display_name"`
	AuthStatus           string `json:"auth_status"`
	SubscriptionEndGrace string `json:"subscription_end_grace"`
	BlocklistSyncEnabled bool   `json:"blocklist_sync_enabled"`
}

type statusGroupJSON struct {
	ChatID                 int64  `json:"chat_id"`
	GroupName              string `json:"group_name"`
	Language               string `json:"language"`
	Policy                 string `json:"policy"`
	MemberTagSyncEnabled   bool   `json:"member_tag_sync_enabled"`
	AdminJoinAlertsEnabled bool   `json:"admin_join_alerts_enabled"`
	// SubscriptionEndGrace is the raw override for this group: empty means
	// "inherit the creator's default" (statusCreatorJSON.SubscriptionEndGrace).
	SubscriptionEndGrace string `json:"subscription_end_grace"`
	TrackedCount         *int   `json:"tracked_count,omitempty"`
	UntrackedCount       *int   `json:"untracked_count,omitempty"`
}

type statusResponse struct {
	HasCreator      bool               `json:"has_creator"`
	Language        string             `json:"language"`
	BotUsername     string             `json:"bot_username,omitempty"`
	Creator         *statusCreatorJSON `json:"creator,omitempty"`
	Groups          []statusGroupJSON  `json:"groups,omitempty"`
	SubscriberCount *int64             `json:"subscriber_count,omitempty"`
	BannedUserCount *int64             `json:"banned_user_count,omitempty"`
	LastSyncAt      *string            `json:"last_sync_at,omitempty"`
	IsDegraded      bool               `json:"is_degraded"`
}

func (c *Controller) resolveBotUsername(ctx context.Context) string {
	if c == nil || c.botUsername == nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(c.botUsername(ctx)), "@")
}

func (c *Controller) handleStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := initDataUserFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}

	result, err := c.creatorStatusUC.LoadStatus(r.Context(), user.ID)
	if err != nil && !result.HasCreator {
		writeAPIError(w, http.StatusInternalServerError, "load_status_failed")
		return
	}
	if !result.HasCreator {
		writeAPIErrorWithBot(w, http.StatusNotFound, "not_registered", c.resolveBotUsername(r.Context()))
		return
	}

	groups := make([]statusGroupJSON, 0, len(result.Groups))
	for _, g := range result.Groups {
		item := statusGroupJSON{
			ChatID:                 g.ChatID,
			GroupName:              g.GroupName,
			Language:               g.Language,
			Policy:                 string(g.Policy),
			MemberTagSyncEnabled:   g.MemberTagSyncEnabled,
			AdminJoinAlertsEnabled: g.AdminJoinAlertsEnabled(),
			SubscriptionEndGrace:   string(g.SubscriptionEndGraceOverride),
		}
		if c.groupMemberCounter != nil {
			if tracked, countErr := c.groupMemberCounter.CountTrackedGroupMembers(r.Context(), g.ChatID); countErr == nil {
				item.TrackedCount = &tracked
			}
			if untracked, countErr := c.groupMemberCounter.CountUntrackedGroupMembers(r.Context(), g.ChatID); countErr == nil {
				item.UntrackedCount = &untracked
			}
		}
		groups = append(groups, item)
	}

	authStatus := result.Status.Auth
	if authStatus == "" {
		authStatus = result.Creator.AuthStatus
	}
	if authStatus == "" {
		authStatus = core.CreatorAuthHealthy
	}

	var subscriberCount *int64
	if result.Status.HasSubscriberCount {
		count := result.Status.SubscriberCount
		subscriberCount = &count
	}
	var bannedUserCount *int64
	if result.Status.HasBannedUserCount {
		count := result.Status.BannedUserCount
		bannedUserCount = &count
	}
	var lastSyncAt *string
	if !result.Status.LastSyncAt.IsZero() {
		formatted := result.Status.LastSyncAt.UTC().Format(time.RFC3339)
		lastSyncAt = &formatted
	}

	writeJSON(w, http.StatusOK, statusResponse{
		HasCreator:  true,
		Language:    i18n.NormalizeLanguage(user.LanguageCode),
		BotUsername: c.resolveBotUsername(r.Context()),
		Creator: &statusCreatorJSON{
			TwitchLogin:          result.Creator.TwitchLogin,
			TwitchDisplayName:    result.Creator.TwitchDisplayName,
			AuthStatus:           string(authStatus),
			SubscriptionEndGrace: subscriptionEndGraceOrOff(result.Creator.SubscriptionEndGrace),
			BlocklistSyncEnabled: result.Creator.BlocklistSyncEnabled,
		},
		Groups:          groups,
		SubscriberCount: subscriberCount,
		BannedUserCount: bannedUserCount,
		LastSyncAt:      lastSyncAt,
		IsDegraded:      result.IsDegraded,
	})
}

func subscriptionEndGraceOrOff(g core.SubscriptionEndGrace) string {
	if g == "" {
		return string(core.SubscriptionEndGraceOff)
	}
	return string(g)
}
