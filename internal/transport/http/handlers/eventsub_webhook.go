package handlers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"imsub/internal/adapter/twitch"
	"imsub/internal/core"
	"imsub/internal/events"
)

const (
	eventStatusUnknown                          = "unknown"
	eventStatusError                            = "error"
	eventStatusBadBody                          = "bad_body"
	eventStatusInvalidSignature                 = "invalid_signature"
	eventStatusMissingMessageType               = "missing_message_type"
	eventStatusInvalidJSON                      = "invalid_json"
	eventStatusChallengeOK                      = "challenge_ok"
	eventStatusMissingMessageID                 = "missing_message_id"
	eventStatusRedisError                       = "redis_error"
	eventStatusDuplicate                        = "duplicate"
	eventStatusRevocation                       = "revocation"
	eventStatusRevocationFailed                 = "revocation_failed"
	eventStatusNotificationSubscribeStoreFailed = "notification_subscribe_store_failed"
	eventStatusNotificationSubscribe            = "notification_subscribe"
	eventStatusNotificationSubEndFailed         = "notification_subscription_end_failed"
	eventStatusNotificationSubEnd               = "notification_subscription_end"
	eventStatusNotificationBanFailed            = "notification_ban_failed"
	eventStatusNotificationBan                  = "notification_ban"
	eventStatusNotificationUnbanFailed          = "notification_unban_failed"
	eventStatusNotificationUnban                = "notification_unban"
	eventStatusNotificationAuthRevokeFailed     = "notification_auth_revoke_failed"
	eventStatusNotificationAuthRevoke           = "notification_auth_revoke"
	eventStatusNotificationOther                = "notification_other"
	eventStatusIgnoredMessageType               = "ignored_message_type"

	// EventSub deduplication TTL exceeds Twitch's 10-minute signature replay
	// window with comfortable margin while avoiding 24h key retention in Redis.
	eventSubDedupTTL = 1 * time.Hour
)

// EventSubWebhook verifies and processes Twitch EventSub webhook deliveries.
func (c *Controller) EventSubWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	logger := c.logCtx(ctx)
	logger.Debug("eventsub webhook received", "method", r.Method, "path", r.URL.Path)
	messageType := strings.TrimSpace(r.Header.Get("Twitch-Eventsub-Message-Type"))
	subscriptionType := eventStatusUnknown
	creatorID := eventStatusUnknown
	result := eventStatusError
	defer func() {
		if c.events != nil {
			c.events.Emit(ctx, events.Event{
				Name:    events.NameEventSubMessage,
				Outcome: result,
				Fields: map[string]string{
					"message_type":      messageType,
					"subscription_type": subscriptionType,
					"creator_id":        creatorID,
				},
			})
		}
	}()

	env, ok, parseResult := c.verifyAndParseEventSub(w, r, logger, messageType)
	if !ok {
		result = parseResult
		return
	}
	subscriptionType = env.Subscription.Type
	if env.Subscription.Condition.BroadcasterUserID != "" {
		creatorID = env.Subscription.Condition.BroadcasterUserID
	}

	if messageType == "webhook_callback_verification" {
		logger.Debug("eventsub webhook challenge accepted", "sub_type", env.Subscription.Type, "broadcaster_id", env.Subscription.Condition.BroadcasterUserID)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		// A write error here only means the client connection closed early.
		//nolint:gosec // G705: HMAC-verified Twitch EventSub challenge echoed as text/plain with nosniff.
		_, _ = w.Write([]byte(env.Challenge))
		result = eventStatusChallengeOK
		return
	}

	messageID := r.Header.Get("Twitch-Eventsub-Message-Id")
	if messageID == "" {
		result = eventStatusMissingMessageID
		WriteHTTPError(w, BadRequestError("missing message id", nil))
		return
	}

	// Temporary channel timeouts are no-ops for blocklist sync; short-circuit
	// them before touching Redis deduplication keys.
	if messageType == "notification" && env.Subscription.Type == core.EventTypeChannelBan && !env.Event.IsPermanent {
		result = eventStatusNotificationBan
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Check-before-dispatch, mark-after-success: if a handler fails transiently,
	// Twitch's retry is still processed rather than dropped as a duplicate. A
	// concurrent retry arriving mid-flight may run the handler twice; all
	// EventSub handlers are idempotent on store state.
	alreadyProcessed, err := c.store.EventProcessed(ctx, messageID)
	if err != nil {
		result = eventStatusRedisError
		WriteHTTPError(w, BadGatewayError("redis error", err))
		return
	}
	if alreadyProcessed {
		logger.Debug("eventsub duplicate ignored", "message_id", messageID)
		w.WriteHeader(http.StatusOK)
		// A write error here only means the client connection closed early.
		_, _ = w.Write([]byte("duplicate ignored"))
		result = eventStatusDuplicate
		return
	}

	markProcessed := func() bool {
		dup, markErr := c.store.MarkEventProcessed(ctx, messageID, eventSubDedupTTL)
		if markErr != nil {
			result = eventStatusRedisError
			WriteHTTPError(w, BadGatewayError("redis error", markErr))
			return false
		}
		if dup {
			logger.Debug("eventsub duplicate observed after processing", "message_id", messageID)
		}
		return true
	}

	switch messageType {
	case "revocation":
		result = c.handleEventSubRevocation(ctx, w, logger, env, markProcessed)
	case "notification":
		result = c.handleEventSubNotification(ctx, w, logger, env, markProcessed)
	default:
		if !markProcessed() {
			return
		}
		result = eventStatusIgnoredMessageType
		w.WriteHeader(http.StatusNoContent)
	}
}

func (c *Controller) verifyAndParseEventSub(w http.ResponseWriter, r *http.Request, logger *slog.Logger, messageType string) (twitch.EventSubEnvelope, bool, string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		WriteHTTPError(w, BadRequestError("bad body", err))
		return twitch.EventSubEnvelope{}, false, eventStatusBadBody
	}
	if !twitch.VerifyEventSubSignature(c.cfg.TwitchEventSubSecret, r.Header, body) {
		logger.Debug("eventsub signature verification failed", "message_id", r.Header.Get("Twitch-Eventsub-Message-Id"), "message_type", r.Header.Get("Twitch-Eventsub-Message-Type"))
		WriteHTTPError(w, UnauthorizedError("invalid signature", nil))
		return twitch.EventSubEnvelope{}, false, eventStatusInvalidSignature
	}
	if messageType == "" {
		WriteHTTPError(w, BadRequestError("missing message type", nil))
		return twitch.EventSubEnvelope{}, false, eventStatusMissingMessageType
	}
	var env twitch.EventSubEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		WriteHTTPError(w, BadRequestError("invalid json", err))
		return twitch.EventSubEnvelope{}, false, eventStatusInvalidJSON
	}
	logger.Debug("eventsub webhook parsed",
		"message_type", messageType,
		"sub_type", env.Subscription.Type,
		"broadcaster_id", env.Subscription.Condition.BroadcasterUserID,
		"user_id", env.Event.UserID,
		"user_login", env.Event.UserLogin,
	)
	return env, true, ""
}

func (c *Controller) handleEventSubRevocation(ctx context.Context, w http.ResponseWriter, logger *slog.Logger, env twitch.EventSubEnvelope, markProcessed func() bool) string {
	logger.Warn("eventsub revocation received", "type", env.Subscription.Type, "status", env.Subscription.Status, "creator_id", env.Subscription.Condition.BroadcasterUserID)
	if c.eventSubRevocation != nil {
		if err := c.eventSubRevocation(ctx, env.Subscription.Type, env.Subscription.Status, env.Subscription.Condition.BroadcasterUserID); err != nil {
			WriteHTTPError(w, BadGatewayError("revocation handling failed", err))
			return eventStatusRevocationFailed
		}
	}
	if !markProcessed() {
		return eventStatusRedisError
	}
	w.WriteHeader(http.StatusNoContent)
	return eventStatusRevocation
}

func (c *Controller) handleEventSubNotification(ctx context.Context, w http.ResponseWriter, logger *slog.Logger, env twitch.EventSubEnvelope, markProcessed func() bool) string {
	logger.Debug("eventsub notification received", "type", env.Subscription.Type, "broadcaster_id", env.Subscription.Condition.BroadcasterUserID, "user_id", env.Event.UserID)
	var outcome string
	switch env.Subscription.Type {
	case core.EventTypeChannelSubscribe:
		if err := c.store.AddCreatorSubscriber(ctx, env.Subscription.Condition.BroadcasterUserID, env.Event.UserID); err != nil {
			WriteHTTPError(w, BadGatewayError("store error", err))
			return eventStatusNotificationSubscribeStoreFailed
		}
		// The subscriber cache update is the authoritative side effect here.
		// Follow-up grace cancellation / DMs are best-effort and must not fail the webhook.
		if c.subStart != nil {
			if err := c.subStart(
				ctx,
				env.Subscription.Condition.BroadcasterUserID,
				env.Event.BroadcasterUserLogin,
				env.Event.UserID,
				env.Event.UserLogin,
			); err != nil {
				logger.Warn("subscription start follow-up failed",
					"broadcaster_id", env.Subscription.Condition.BroadcasterUserID,
					"user_id", env.Event.UserID,
					"error", err,
				)
			}
		}
		outcome = eventStatusNotificationSubscribe
	case core.EventTypeChannelSubEnd:
		// Subscription end revokes access, so a processing failure must fail
		// the webhook instead of silently skipping enforcement.
		if err := c.subEnd(
			ctx,
			env.Subscription.Condition.BroadcasterUserID,
			env.Event.BroadcasterUserLogin,
			env.Event.UserID,
			env.Event.UserLogin,
		); err != nil {
			WriteHTTPError(w, BadGatewayError("processing failed", err))
			return eventStatusNotificationSubEndFailed
		}
		outcome = eventStatusNotificationSubEnd
	case core.EventTypeChannelBan:
		if c.blockBan != nil {
			if err := c.blockBan(ctx, env.Subscription.Condition.BroadcasterUserID, env.Event.UserID, env.Event.IsPermanent); err != nil {
				WriteHTTPError(w, BadGatewayError("processing failed", err))
				return eventStatusNotificationBanFailed
			}
		}
		outcome = eventStatusNotificationBan
	case core.EventTypeChannelUnban:
		if c.blockUnban != nil {
			if err := c.blockUnban(ctx, env.Subscription.Condition.BroadcasterUserID, env.Event.UserID, true); err != nil {
				WriteHTTPError(w, BadGatewayError("processing failed", err))
				return eventStatusNotificationUnbanFailed
			}
		}
		outcome = eventStatusNotificationUnban
	case core.EventTypeUserAuthorizationRevoke:
		if c.cfg.TwitchClientID != "" && env.Event.ClientID != c.cfg.TwitchClientID {
			logger.Debug("eventsub user.authorization.revoke ignored for mismatched client_id", "event_client_id", env.Event.ClientID)
		} else if c.userAuthRevoke != nil {
			if err := c.userAuthRevoke(ctx, env.Event.UserID); err != nil {
				WriteHTTPError(w, BadGatewayError("processing failed", err))
				return eventStatusNotificationAuthRevokeFailed
			}
		}
		outcome = eventStatusNotificationAuthRevoke
	default:
		outcome = eventStatusNotificationOther
	}
	if !markProcessed() {
		return eventStatusRedisError
	}
	w.WriteHeader(http.StatusNoContent)
	return outcome
}
