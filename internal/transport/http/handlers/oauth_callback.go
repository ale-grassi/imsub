package handlers

import (
	"context"
	"errors"
	"net/http"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/http/pages"
)

const oauthOutcomeMissingParams = "missing_params"

// oauthStateLen is the fixed length of a state token minted by
// bot.NewSecureToken(24) (24 random bytes, base64 RawURLEncoding).
const oauthStateLen = 32

// isValidOAuthState reports whether state has the shape of a token minted by
// this service, rejecting anything else before it's used as a Redis key —
// the callback endpoint is a public, unauthenticated redirect target.
func isValidOAuthState(state string) bool {
	if len(state) != oauthStateLen {
		return false
	}
	for _, r := range state {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// TwitchCallback completes OAuth callback processing for viewer and creator flows.
func (c *Controller) TwitchCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	logger := c.logCtx(r.Context())
	logger.Debug("twitch callback received", "method", r.Method, "path", r.URL.Path, "has_state", r.URL.Query().Get("state") != "", "has_code", r.URL.Query().Get("code") != "")
	modeLabel := eventStatusUnknown
	resultLabel := eventStatusError
	defer func() {
		if c.events != nil {
			c.events.Emit(ctx, events.Event{
				Name:    events.NameOAuthCallback,
				Outcome: resultLabel,
				Fields:  map[string]string{"mode": modeLabel},
			})
		}
	}()
	state := r.URL.Query().Get("state")
	if state != "" && !isValidOAuthState(state) {
		state = ""
	}
	code := r.URL.Query().Get("code")
	role := oauthPageRoleUnknown
	lang := i18n.DefaultLanguage
	loadPreview := func() {
		if state == "" {
			return
		}
		if previewPayload, err := c.store.OAuthState(ctx, state); err == nil {
			role = oauthPageRoleFromPayload(previewPayload)
			lang = oauthPageLanguage(previewPayload)
		}
	}
	botUser := c.resolveBotUsername(ctx)
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		loadPreview()
		resultLabel = "denied"
		pages.RenderOAuthError(w, withOAuthErrorReturn(oauthAuthIncompletePage(lang, role), lang, role, botUser))
		return
	}

	if state == "" || code == "" {
		loadPreview()
		resultLabel = oauthOutcomeMissingParams
		pages.RenderOAuthError(w, withOAuthErrorReturn(oauthAuthIncompletePage(lang, role), lang, role, botUser))
		return
	}

	payload, err := c.store.DeleteOAuthState(ctx, state)
	if err != nil {
		resultLabel = "state_missing"
		pages.RenderOAuthError(w, withOAuthErrorReturn(oauthInvalidLinkPage(lang, role), lang, role, botUser))
		return
	}
	lang = i18n.NormalizeLanguage(payload.Language)
	role = oauthPageRoleFromPayload(payload)

	switch payload.Mode {
	case core.OAuthModeViewer:
		modeLabel = string(core.OAuthModeViewer)
		logger.Debug("twitch callback", "mode", "viewer", "telegram_user_id", payload.TelegramUserID)
		label, displayName, flowErr := c.viewer(ctx, code, payload, lang)
		if flowErr != nil {
			var fe *core.FlowError
			if errors.As(flowErr, &fe) {
				switch fe.Kind {
				case core.KindTokenExchange, core.KindUserInfo, core.KindScopeMissing, core.KindStore, core.KindCreatorMismatch:
					pages.RenderOAuthError(w, withOAuthErrorReturn(oauthTemporaryFailurePage(lang, role, http.StatusBadGateway), lang, role, botUser))
				case core.KindSave:
					pages.RenderOAuthError(w, withOAuthErrorReturn(oauthTemporaryFailurePage(lang, role, http.StatusConflict), lang, role, botUser))
				}
			} else {
				pages.RenderOAuthError(w, withOAuthErrorReturn(oauthTemporaryFailurePage(lang, role, http.StatusBadGateway), lang, role, botUser))
			}
			resultLabel = label
			return
		}
		pages.RenderOAuthSuccess(w, oauthSuccessPage(lang, role, displayName, botUser))
		resultLabel = label
	case core.OAuthModeCreator:
		modeLabel = string(core.OAuthModeCreator)
		logger.Debug("twitch callback", "mode", "creator", "telegram_user_id", payload.TelegramUserID)
		label, creatorName, flowErr := c.creator(ctx, code, payload, lang)
		if flowErr != nil {
			var fe *core.FlowError
			if errors.As(flowErr, &fe) {
				switch fe.Kind {
				case core.KindScopeMissing:
					pages.RenderOAuthError(w, withOAuthErrorReturn(oauthCreatorPermissionPage(lang, role), lang, role, botUser))
				case core.KindCreatorMismatch:
					pages.RenderOAuthError(w, withOAuthErrorReturn(oauthCreatorMismatchPage(lang), lang, role, botUser))
				case core.KindTokenExchange, core.KindUserInfo, core.KindSave, core.KindStore:
					pages.RenderOAuthError(w, withOAuthErrorReturn(oauthTemporaryFailurePage(lang, role, http.StatusBadGateway), lang, role, botUser))
				}
			} else {
				pages.RenderOAuthError(w, withOAuthErrorReturn(oauthTemporaryFailurePage(lang, role, http.StatusBadGateway), lang, role, botUser))
			}
			resultLabel = label
			return
		}
		pages.RenderOAuthSuccess(w, oauthSuccessPage(lang, role, creatorName, botUser))
		resultLabel = label
	default:
		modeLabel = string(payload.Mode)
		resultLabel = "unknown_mode"
		pages.RenderOAuthError(w, withOAuthErrorReturn(oauthInvalidLinkPage(lang, oauthPageRoleUnknown), lang, oauthPageRoleUnknown, botUser))
	}
}

func (c *Controller) resolveBotUsername(ctx context.Context) string {
	if c == nil || c.botUsername == nil {
		return ""
	}
	return c.botUsername(ctx)
}
