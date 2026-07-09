package webapp

import (
	"context"
	"log/slog"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/config"
	"imsub/internal/usecase"

	"net/http"
)

type oauthStateStore interface {
	SaveOAuthState(ctx context.Context, state string, payload core.OAuthStatePayload, ttl time.Duration) error
}

// Dependencies configure webapp.Controller construction.
type Dependencies struct {
	Config          config.Config
	Logger          *slog.Logger
	Events          events.EventSink
	OAuthStateStore oauthStateStore
	CreatorStatus   *usecase.CreatorStatusUseCase
	GroupPolicy     *usecase.GroupPolicyUpdateUseCase
	GroupLanguage   *usecase.GroupLanguageUpdateUseCase
	GroupMemberTags *usecase.GroupMemberTagUpdateUseCase
	GroupUnregister *usecase.GroupUnregistrationUseCase
	Grace           *usecase.CreatorGraceUpdateUseCase
	Blocklist       *usecase.CreatorBlocklistUpdateUseCase
}

// Controller serves the Mini App JSON API. Every exported handler field is
// already wrapped with initData authentication.
type Controller struct {
	cfg    config.Config
	logger *slog.Logger
	events events.EventSink

	oauthStore        oauthStateStore
	creatorStatusUC   *usecase.CreatorStatusUseCase
	groupPolicyUC     *usecase.GroupPolicyUpdateUseCase
	groupLanguageUC   *usecase.GroupLanguageUpdateUseCase
	groupMemberTagsUC *usecase.GroupMemberTagUpdateUseCase
	groupUnregisterUC *usecase.GroupUnregistrationUseCase
	graceUC           *usecase.CreatorGraceUpdateUseCase
	blocklistUC       *usecase.CreatorBlocklistUpdateUseCase

	Status          http.HandlerFunc
	OAuthStart      http.HandlerFunc
	GroupPolicy     http.HandlerFunc
	GroupLanguage   http.HandlerFunc
	GroupMemberTags http.HandlerFunc
	GroupUnregister http.HandlerFunc
	Grace           http.HandlerFunc
	Blocklist       http.HandlerFunc
}

// New builds a Mini App API controller from the provided dependencies.
func New(deps Dependencies) *Controller {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	c := &Controller{
		cfg:               deps.Config,
		logger:            logger,
		events:            events.EnsureSink(deps.Events),
		oauthStore:        deps.OAuthStateStore,
		creatorStatusUC:   deps.CreatorStatus,
		groupPolicyUC:     deps.GroupPolicy,
		groupLanguageUC:   deps.GroupLanguage,
		groupMemberTagsUC: deps.GroupMemberTags,
		groupUnregisterUC: deps.GroupUnregister,
		graceUC:           deps.Grace,
		blocklistUC:       deps.Blocklist,
	}

	botToken := deps.Config.TelegramBotToken
	c.Status = requireInitData(botToken, logger, c.handleStatus)
	c.OAuthStart = requireInitData(botToken, logger, c.handleOAuthStart)
	c.GroupPolicy = requireInitData(botToken, logger, c.handleGroupPolicy)
	c.GroupLanguage = requireInitData(botToken, logger, c.handleGroupLanguage)
	c.GroupMemberTags = requireInitData(botToken, logger, c.handleGroupMemberTags)
	c.GroupUnregister = requireInitData(botToken, logger, c.handleGroupUnregister)
	c.Grace = requireInitData(botToken, logger, c.handleGrace)
	c.Blocklist = requireInitData(botToken, logger, c.handleBlocklist)

	return c
}
