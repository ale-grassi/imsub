package webapp

import (
	"net/http"

	"imsub/internal/usecase"
)

type blocklistRequest struct {
	Enabled bool `json:"enabled"`
}

type blocklistResponse struct {
	Outcome     string `json:"outcome"`
	Enabled     bool   `json:"enabled"`
	SyncedCount int    `json:"synced_count,omitempty"`
}

func (c *Controller) handleBlocklist(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	var req blocklistRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid_body")
		return
	}

	result, err := c.blocklistUC.UpdateBlocklist(r.Context(), userID, req.Enabled)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "update_failed")
		return
	}
	switch result.Outcome {
	case usecase.UpdateCreatorBlocklistOutcomeNotFound:
		writeAPIError(w, http.StatusNotFound, "not_registered")
	case usecase.UpdateCreatorBlocklistOutcomeMissingScopes:
		writeAPIError(w, http.StatusConflict, "missing_scopes")
	case usecase.UpdateCreatorBlocklistOutcomeUpdated:
		writeJSON(w, http.StatusOK, blocklistResponse{
			Outcome:     string(result.Outcome),
			Enabled:     result.Creator.BlocklistSyncEnabled,
			SyncedCount: result.SyncedCount,
		})
	default:
		writeAPIError(w, http.StatusInternalServerError, "unexpected_outcome")
	}
}
