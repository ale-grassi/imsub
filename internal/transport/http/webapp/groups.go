package webapp

import (
	"net/http"
	"strconv"

	"imsub/internal/core"
	"imsub/internal/usecase"
)

func chatIDFromPath(r *http.Request) (int64, bool) {
	raw := r.PathValue("chatID")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

func parseWebAppGroupPolicy(raw string) (core.GroupPolicy, bool) {
	switch core.GroupPolicy(raw) {
	case core.GroupPolicyObserve, core.GroupPolicyObserveWarn:
		return core.GroupPolicyObserve, true
	case core.GroupPolicyGraceWeek:
		return core.GroupPolicyGraceWeek, true
	case core.GroupPolicyKick:
		return core.GroupPolicyKick, true
	default:
		return "", false
	}
}

func parseWebAppLanguage(raw string) (string, bool) {
	switch raw {
	case "en", "it":
		return raw, true
	default:
		return "", false
	}
}

func parseWebAppGrace(raw string, allowInherit bool) (core.SubscriptionEndGrace, bool) {
	if allowInherit && raw == "" {
		return "", true
	}
	switch core.SubscriptionEndGrace(raw) {
	case core.SubscriptionEndGraceOff,
		core.SubscriptionEndGrace24h,
		core.SubscriptionEndGrace48h,
		core.SubscriptionEndGrace72h:
		return core.SubscriptionEndGrace(raw), true
	default:
		return "", false
	}
}

type outcomeResponse struct {
	Outcome string `json:"outcome"`
}

func (c *Controller) handleGroupHealth(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	chatID, ok := chatIDFromPath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_chat_id")
		return
	}
	if c.creatorStatusUC != nil {
		statusRes, err := c.creatorStatusUC.LoadStatus(r.Context(), userID)
		if err != nil && !statusRes.HasCreator {
			writeAPIError(w, http.StatusInternalServerError, "load_status_failed")
			return
		}
		if !statusRes.HasCreator {
			writeAPIError(w, http.StatusNotFound, "not_registered")
			return
		}
		owned := false
		for _, g := range statusRes.Groups {
			if g.ChatID == chatID {
				owned = true
				break
			}
		}
		if !owned {
			writeAPIError(w, http.StatusForbidden, "not_owner")
			return
		}
	}
	if c.inspectGroupHealth == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "health_unavailable")
		return
	}
	health, err := c.inspectGroupHealth(r.Context(), chatID)
	if err != nil {
		c.logger.Warn("webapp inspect group health failed", "chat_id", chatID, "error", err)
		writeAPIError(w, http.StatusBadGateway, "health_check_failed")
		return
	}
	writeJSON(w, http.StatusOK, health)
}

type policyRequest struct {
	Policy string `json:"policy"`
}

func (c *Controller) handleGroupPolicy(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	chatID, ok := chatIDFromPath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_chat_id")
		return
	}
	var req policyRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}

	policy, valid := parseWebAppGroupPolicy(req.Policy)
	if !valid {
		writeAPIError(w, http.StatusBadRequest, "invalid_policy")
		return
	}
	result, err := c.groupPolicyUC.UpdateGroupPolicy(r.Context(), userID, chatID, policy)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "update_failed")
		return
	}
	writeGroupPolicyOutcome(w, result.Outcome)
}

func writeGroupPolicyOutcome(w http.ResponseWriter, outcome usecase.UpdateGroupPolicyOutcome) {
	switch outcome {
	case usecase.UpdateGroupPolicyOutcomeNotManaged:
		writeAPIError(w, http.StatusNotFound, "not_managed")
	case usecase.UpdateGroupPolicyOutcomeNotOwner:
		writeAPIError(w, http.StatusForbidden, "not_owner")
	case usecase.UpdateGroupPolicyOutcomeUnchanged, usecase.UpdateGroupPolicyOutcomeUpdated:
		writeJSON(w, http.StatusOK, outcomeResponse{Outcome: string(outcome)})
	default:
		writeAPIError(w, http.StatusInternalServerError, "unexpected_outcome")
	}
}

type languageRequest struct {
	Language string `json:"language"`
}

func (c *Controller) handleGroupLanguage(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	chatID, ok := chatIDFromPath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_chat_id")
		return
	}
	var req languageRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	lang, valid := parseWebAppLanguage(req.Language)
	if !valid {
		writeAPIError(w, http.StatusBadRequest, "invalid_language")
		return
	}

	result, err := c.groupLanguageUC.UpdateGroupLanguage(r.Context(), userID, chatID, lang)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "update_failed")
		return
	}
	switch result.Outcome {
	case usecase.UpdateGroupLanguageOutcomeNotManaged:
		writeAPIError(w, http.StatusNotFound, "not_managed")
	case usecase.UpdateGroupLanguageOutcomeNotOwner:
		writeAPIError(w, http.StatusForbidden, "not_owner")
	case usecase.UpdateGroupLanguageOutcomeUnchanged, usecase.UpdateGroupLanguageOutcomeUpdated:
		writeJSON(w, http.StatusOK, outcomeResponse{Outcome: string(result.Outcome)})
	default:
		writeAPIError(w, http.StatusInternalServerError, "unexpected_outcome")
	}
}

type memberTagsRequest struct {
	Enabled bool `json:"enabled"`
}

func (c *Controller) handleGroupMemberTags(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	chatID, ok := chatIDFromPath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_chat_id")
		return
	}
	var req memberTagsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	if req.Enabled && c.canManageTags != nil {
		// Verify ownership first via CreatorStatus if available, or let
		// capability check fail cleanly with 409 missing_bot_permission.
		if c.creatorStatusUC != nil {
			statusRes, err := c.creatorStatusUC.LoadStatus(r.Context(), userID)
			if err != nil && !statusRes.HasCreator {
				writeAPIError(w, http.StatusInternalServerError, "update_failed")
				return
			}
			owned := false
			for _, g := range statusRes.Groups {
				if g.ChatID == chatID {
					owned = true
					break
				}
			}
			if !owned {
				writeAPIError(w, http.StatusForbidden, "not_owner")
				return
			}
		}
		allowed, capErr := c.canManageTags(r.Context(), chatID)
		if capErr != nil {
			c.logger.Warn("webapp check can_manage_tags failed", "chat_id", chatID, "error", capErr)
		}
		if !allowed {
			writeAPIError(w, http.StatusConflict, "missing_bot_permission")
			return
		}
	}

	result, err := c.groupMemberTagsUC.UpdateGroupMemberTagSync(r.Context(), userID, chatID, req.Enabled)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "update_failed")
		return
	}
	switch result.Outcome {
	case usecase.UpdateGroupMemberTagOutcomeNotManaged:
		writeAPIError(w, http.StatusNotFound, "not_managed")
	case usecase.UpdateGroupMemberTagOutcomeNotOwner:
		writeAPIError(w, http.StatusForbidden, "not_owner")
	case usecase.UpdateGroupMemberTagOutcomeUnchanged, usecase.UpdateGroupMemberTagOutcomeUpdated:
		if result.Outcome == usecase.UpdateGroupMemberTagOutcomeUpdated && c.onMemberTagsChanged != nil {
			c.onMemberTagsChanged(r.Context(), chatID, result.Group.MemberTagSyncEnabled)
		}
		writeJSON(w, http.StatusOK, outcomeResponse{Outcome: string(result.Outcome)})
	default:
		writeAPIError(w, http.StatusInternalServerError, "unexpected_outcome")
	}
}

type joinAlertsRequest struct {
	Enabled bool `json:"enabled"`
}

func (c *Controller) handleGroupJoinAlerts(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	chatID, ok := chatIDFromPath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_chat_id")
		return
	}
	var req joinAlertsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	if c.groupJoinAlertsUC == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "update_failed")
		return
	}

	result, err := c.groupJoinAlertsUC.UpdateGroupJoinAlerts(r.Context(), userID, chatID, req.Enabled)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "update_failed")
		return
	}
	switch result.Outcome {
	case usecase.UpdateGroupJoinAlertsOutcomeNotManaged:
		writeAPIError(w, http.StatusNotFound, "not_managed")
	case usecase.UpdateGroupJoinAlertsOutcomeNotOwner:
		writeAPIError(w, http.StatusForbidden, "not_owner")
	case usecase.UpdateGroupJoinAlertsOutcomeUnchanged, usecase.UpdateGroupJoinAlertsOutcomeUpdated:
		writeJSON(w, http.StatusOK, outcomeResponse{Outcome: string(result.Outcome)})
	default:
		writeAPIError(w, http.StatusInternalServerError, "unexpected_outcome")
	}
}

func (c *Controller) handleGroupGrace(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	chatID, ok := chatIDFromPath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_chat_id")
		return
	}
	var req graceRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	grace, valid := parseWebAppGrace(req.Grace, true)
	if !valid {
		writeAPIError(w, http.StatusBadRequest, "invalid_grace")
		return
	}

	result, err := c.groupGraceUC.UpdateGroupGrace(r.Context(), userID, chatID, grace)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "update_failed")
		return
	}
	switch result.Outcome {
	case usecase.UpdateGroupGraceOutcomeNotManaged:
		writeAPIError(w, http.StatusNotFound, "not_managed")
	case usecase.UpdateGroupGraceOutcomeNotOwner:
		writeAPIError(w, http.StatusForbidden, "not_owner")
	case usecase.UpdateGroupGraceOutcomeUnchanged, usecase.UpdateGroupGraceOutcomeUpdated:
		writeJSON(w, http.StatusOK, outcomeResponse{Outcome: string(result.Outcome)})
	default:
		writeAPIError(w, http.StatusInternalServerError, "unexpected_outcome")
	}
}

type unregisterRequest struct {
	Action string `json:"action"`
}

func (c *Controller) handleGroupUnregister(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	chatID, ok := chatIDFromPath(r)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid_chat_id")
		return
	}
	var req unregisterRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}
	action := core.CreatorResetGroupAction(req.Action)
	if action != core.CreatorResetKeepMembers && action != core.CreatorResetKickTrackedMembers {
		writeAPIError(w, http.StatusBadRequest, "invalid_action")
		return
	}

	result, err := c.groupUnregisterUC.UnregisterGroup(r.Context(), userID, chatID, action)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "unregister_failed")
		return
	}
	switch result.Outcome {
	case usecase.UnregisterGroupOutcomeNotManaged:
		writeAPIError(w, http.StatusNotFound, "not_managed")
	case usecase.UnregisterGroupOutcomeNotOwner:
		writeAPIError(w, http.StatusForbidden, "not_owner")
	case usecase.UnregisterGroupOutcomeUnregistered, usecase.UnregisterGroupOutcomeUnregisteredCleanupLag:
		writeJSON(w, http.StatusOK, outcomeResponse{Outcome: string(result.Outcome)})
	default:
		writeAPIError(w, http.StatusInternalServerError, "unexpected_outcome")
	}
}
