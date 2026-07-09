package webapp

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"

	"imsub/internal/core"
)

type oauthStartResponse struct {
	OAuthURL string `json:"oauth_url"`
}

func (c *Controller) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	userID, ok := telegramUserIDFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}

	state, err := newSecureToken(24)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "state_generation_failed")
		return
	}

	payload := core.OAuthStatePayload{
		Mode:           core.OAuthModeCreator,
		TelegramUserID: userID,
		Reconnect:      true,
	}
	if err := c.oauthStore.SaveOAuthState(r.Context(), state, payload, core.OAuthStateTTL); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "state_save_failed")
		return
	}

	writeJSON(w, http.StatusOK, oauthStartResponse{
		OAuthURL: c.cfg.PublicBaseURL + "/auth/start/" + url.PathEscape(state),
	})
}

// newSecureToken returns a cryptographically random, URL-safe base64 string
// generated from size random bytes.
func newSecureToken(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
