package webapp

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
)

type oauthStartResponse struct {
	OAuthURL string `json:"oauth_url"`
}

func (c *Controller) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	user, ok := initDataUserFromContext(r.Context())
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
		return
	}
	if c.creatorStatusUC != nil {
		statusRes, err := c.creatorStatusUC.LoadStatus(r.Context(), user.ID)
		if err != nil && !statusRes.HasCreator {
			writeAPIError(w, http.StatusInternalServerError, "load_status_failed")
			return
		}
		if !statusRes.HasCreator {
			writeAPIError(w, http.StatusNotFound, "not_registered")
			return
		}
	}

	state, err := newSecureToken(24)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "state_generation_failed")
		return
	}
	codeVerifier, err := newSecureToken(32)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "state_generation_failed")
		return
	}

	payload := core.OAuthStatePayload{
		Mode:           core.OAuthModeCreator,
		TelegramUserID: user.ID,
		Language:       i18n.NormalizeLanguage(user.LanguageCode),
		Reconnect:      true,
		CodeVerifier:   codeVerifier,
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
