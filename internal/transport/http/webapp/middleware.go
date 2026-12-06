package webapp

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"imsub/internal/platform/clock"
)

// maxInitDataAge bounds how old a Telegram Web App launch can be and still be
// accepted. Generous enough that a backgrounded Mini App reopened later the
// same day doesn't need a fresh launch, tight enough to bound replay.
const maxInitDataAge = 24 * time.Hour

type initDataUserKeyType struct{}

var initDataUserKey initDataUserKeyType

func withInitDataUser(ctx context.Context, user InitDataUser) context.Context {
	return context.WithValue(ctx, initDataUserKey, user)
}

func initDataUserFromContext(ctx context.Context) (InitDataUser, bool) {
	v, ok := ctx.Value(initDataUserKey).(InitDataUser)
	return v, ok && v.ID > 0
}

// telegramUserIDFromContext retrieves the Telegram user ID authenticated by
// requireInitData, or (0, false) if none is present.
func telegramUserIDFromContext(ctx context.Context) (int64, bool) {
	u, ok := initDataUserFromContext(ctx)
	return u.ID, ok
}

// requireInitData validates the X-Telegram-Init-Data header on every request
// and stores the authenticated Telegram user in the request context. Every
// failure mode maps to the same generic 401 response — the specific reason is
// logged server-side only, so a caller probing the endpoint can't use the
// response to distinguish "bad hash" from "expired" from "malformed".
func requireInitData(botToken string, logger *slog.Logger, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := r.Header.Get("X-Telegram-Init-Data")
		user, err := ValidateInitData(raw, botToken, clock.Now(), maxInitDataAge)
		if err != nil {
			if logger != nil {
				logger.Warn("webapp init data rejected", "error", err)
			}
			writeAPIError(w, http.StatusUnauthorized, "invalid_init_data")
			return
		}
		ctx := withInitDataUser(r.Context(), user)
		next(w, r.WithContext(ctx))
	}
}
