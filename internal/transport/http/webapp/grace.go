package webapp

import (
	"net/http"

	"imsub/internal/core"
	"imsub/internal/usecase"
)

type graceRequest struct {
	Grace string `json:"grace"`
}

func (c *Controller) handleGrace(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	var req graceRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}

	result, err := c.graceUC.UpdateGrace(r.Context(), userID, core.SubscriptionEndGrace(req.Grace))
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "update_failed")
		return
	}
	switch result.Outcome {
	case usecase.UpdateCreatorGraceOutcomeNotFound:
		writeAPIError(w, http.StatusNotFound, "not_registered")
	case usecase.UpdateCreatorGraceOutcomeUnchanged, usecase.UpdateCreatorGraceOutcomeUpdated:
		writeJSON(w, http.StatusOK, outcomeResponse{Outcome: string(result.Outcome)})
	}
}
