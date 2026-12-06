package webapp

import (
	"net/http"

	"imsub/internal/core"
)

type statusCreatorJSON struct {
	TwitchLogin          string `json:"twitch_login"`
	TwitchDisplayName    string `json:"twitch_display_name"`
	AuthStatus           string `json:"auth_status"`
	SubscriptionEndGrace string `json:"subscription_end_grace"`
	BlocklistSyncEnabled bool   `json:"blocklist_sync_enabled"`
}

type statusGroupJSON struct {
	ChatID               int64  `json:"chat_id"`
	GroupName            string `json:"group_name"`
	Language             string `json:"language"`
	Policy               string `json:"policy"`
	MemberTagSyncEnabled bool   `json:"member_tag_sync_enabled"`
	// SubscriptionEndGrace is the raw override for this group: empty means
	// "inherit the creator's default" (statusCreatorJSON.SubscriptionEndGrace).
	SubscriptionEndGrace string `json:"subscription_end_grace"`
}

type statusResponse struct {
	HasCreator      bool               `json:"has_creator"`
	Creator         *statusCreatorJSON `json:"creator,omitempty"`
	Groups          []statusGroupJSON  `json:"groups,omitempty"`
	SubscriberCount *int64             `json:"subscriber_count,omitempty"`
	IsDegraded      bool               `json:"is_degraded"`
}

func (c *Controller) handleStatus(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}

	result, err := c.creatorStatusUC.LoadStatus(r.Context(), userID)
	if err != nil && !result.HasCreator {
		writeAPIError(w, http.StatusInternalServerError, "load_status_failed")
		return
	}
	if !result.HasCreator {
		writeAPIError(w, http.StatusNotFound, "not_registered")
		return
	}

	groups := make([]statusGroupJSON, 0, len(result.Groups))
	for _, g := range result.Groups {
		groups = append(groups, statusGroupJSON{
			ChatID:               g.ChatID,
			GroupName:            g.GroupName,
			Language:             g.Language,
			Policy:               string(g.Policy),
			MemberTagSyncEnabled: g.MemberTagSyncEnabled,
			SubscriptionEndGrace: string(g.SubscriptionEndGraceOverride),
		})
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

	writeJSON(w, http.StatusOK, statusResponse{
		HasCreator: true,
		Creator: &statusCreatorJSON{
			TwitchLogin:          result.Creator.TwitchLogin,
			TwitchDisplayName:    result.Creator.TwitchDisplayName,
			AuthStatus:           string(authStatus),
			SubscriptionEndGrace: subscriptionEndGraceOrOff(result.Creator.SubscriptionEndGrace),
			BlocklistSyncEnabled: result.Creator.BlocklistSyncEnabled,
		},
		Groups:          groups,
		SubscriberCount: subscriberCount,
		IsDegraded:      result.IsDegraded,
	})
}

func subscriptionEndGraceOrOff(g core.SubscriptionEndGrace) string {
	if g == "" {
		return string(core.SubscriptionEndGraceOff)
	}
	return string(g)
}
