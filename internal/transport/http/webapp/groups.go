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
	if err != nil {
		return 0, false
	}
	return id, true
}

type outcomeResponse struct {
	Outcome string `json:"outcome"`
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
	if err := decodeJSONBody(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}

	result, err := c.groupPolicyUC.UpdateGroupPolicy(r.Context(), userID, chatID, core.GroupPolicy(req.Policy))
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
	if err := decodeJSONBody(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}

	result, err := c.groupLanguageUC.UpdateGroupLanguage(r.Context(), userID, chatID, req.Language)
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
	if err := decodeJSONBody(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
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
		writeJSON(w, http.StatusOK, outcomeResponse{Outcome: string(result.Outcome)})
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
	if err := decodeJSONBody(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}

	result, err := c.groupGraceUC.UpdateGroupGrace(r.Context(), userID, chatID, core.SubscriptionEndGrace(req.Grace))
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
	if err := decodeJSONBody(r, &req); err != nil {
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
	}
}
