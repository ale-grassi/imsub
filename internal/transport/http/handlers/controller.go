package handlers

import (
	"context"
	"log/slog"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/config"
	"imsub/internal/platform/httputil"

	"github.com/mymmrac/telego"
)

type controllerStore interface {
	OAuthState(ctx context.Context, state string) (core.OAuthStatePayload, error)
	DeleteOAuthState(ctx context.Context, state string) (core.OAuthStatePayload, error)
	EventProcessed(ctx context.Context, messageID string) (bool, error)
	MarkEventProcessed(ctx context.Context, messageID string, ttl time.Duration) (alreadyProcessed bool, err error)
	AddCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) error
}

type viewerOAuthHandler func(ctx context.Context, code string, payload core.OAuthStatePayload, lang string) (label string, twitchDisplayName string, err error)
type creatorOAuthHandler func(ctx context.Context, code string, payload core.OAuthStatePayload, lang string) (label string, creatorName string, err error)
type subStartHandler func(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string) error
type subEndHandler func(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string) error
type creatorBlocklistEventHandler func(ctx context.Context, creatorID, twitchUserID string, isPermanent bool) error
type eventSubRevocationHandler func(ctx context.Context, subType, status, broadcasterID string) error
type userAuthRevokeHandler func(ctx context.Context, twitchUserID string) error
type botUsernameProvider func(ctx context.Context) string

// Dependencies configure HTTP controller construction.
type Dependencies struct {
	Config             config.Config
	Store              controllerStore
	Logger             *slog.Logger
	Events             events.EventSink
	TelegramUpdates    chan<- telego.Update
	BotUsername        botUsernameProvider
	ViewerOAuth        viewerOAuthHandler
	CreatorOAuth       creatorOAuthHandler
	SubscriptionStart  subStartHandler
	SubscriptionEnd    subEndHandler
	BlocklistBan       creatorBlocklistEventHandler
	BlocklistUnban     creatorBlocklistEventHandler
	EventSubRevocation eventSubRevocationHandler
	UserAuthRevoke     userAuthRevokeHandler
}

// Controller handles OAuth start/callback, EventSub, and Telegram webhooks.
type Controller struct {
	cfg                config.Config
	store              controllerStore
	logger             *slog.Logger
	events             events.EventSink
	updates            chan<- telego.Update
	botUsername        botUsernameProvider
	viewer             viewerOAuthHandler
	creator            creatorOAuthHandler
	subStart           subStartHandler
	subEnd             subEndHandler
	blockBan           creatorBlocklistEventHandler
	blockUnban         creatorBlocklistEventHandler
	eventSubRevocation eventSubRevocationHandler
	userAuthRevoke     userAuthRevokeHandler
}

// New creates an HTTP controller from the provided dependencies.
func New(deps Dependencies) *Controller {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Controller{
		cfg:                deps.Config,
		store:              deps.Store,
		logger:             logger,
		events:             deps.Events,
		updates:            deps.TelegramUpdates,
		botUsername:        deps.BotUsername,
		viewer:             deps.ViewerOAuth,
		creator:            deps.CreatorOAuth,
		subStart:           deps.SubscriptionStart,
		subEnd:             deps.SubscriptionEnd,
		blockBan:           deps.BlocklistBan,
		blockUnban:         deps.BlocklistUnban,
		eventSubRevocation: deps.EventSubRevocation,
		userAuthRevoke:     deps.UserAuthRevoke,
	}
}

func (c *Controller) logCtx(ctx context.Context) *slog.Logger {
	l := c.logger
	if l == nil {
		l = slog.Default()
	}
	if rid := httputil.RequestIDFromContext(ctx); rid != "" {
		return l.With("request_id", rid)
	}
	return l
}
