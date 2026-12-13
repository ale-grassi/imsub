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

type groupMemberCounter interface {
	CountTrackedGroupMembers(ctx context.Context, chatID int64) (int, error)
	CountUntrackedGroupMembers(ctx context.Context, chatID int64) (int, error)
}

// Dependencies configure webapp.Controller construction.
type Dependencies struct {
	Config              config.Config
	Logger              *slog.Logger
	Events              events.EventSink
	OAuthStateStore     oauthStateStore
	GroupMemberCounter  groupMemberCounter
	CreatorStatus       *usecase.CreatorStatusUseCase
	GroupPolicy         *usecase.GroupPolicyUpdateUseCase
	GroupLanguage       *usecase.GroupLanguageUpdateUseCase
	GroupMemberTags     *usecase.GroupMemberTagUpdateUseCase
	GroupJoinAlerts     *usecase.GroupJoinAlertsUpdateUseCase
	GroupGrace          *usecase.GroupGraceUpdateUseCase
	GroupUnregister     *usecase.GroupUnregistrationUseCase
	Grace               *usecase.CreatorGraceUpdateUseCase
	Blocklist           *usecase.CreatorBlocklistUpdateUseCase
	CanManageTags       func(ctx context.Context, chatID int64) (bool, error)
	InspectGroupHealth  func(ctx context.Context, chatID int64) (core.GroupHealth, error)
	OnMemberTagsChanged func(ctx context.Context, chatID int64, enabled bool)
	BotUsername         func(ctx context.Context) string
}

// Controller serves the Mini App JSON API. Every exported handler field is
// already wrapped with initData authentication.
type Controller struct {
	cfg    config.Config
	logger *slog.Logger
	events events.EventSink

	oauthStore          oauthStateStore
	groupMemberCounter  groupMemberCounter
	creatorStatusUC     *usecase.CreatorStatusUseCase
	groupPolicyUC       *usecase.GroupPolicyUpdateUseCase
	groupLanguageUC     *usecase.GroupLanguageUpdateUseCase
	groupMemberTagsUC   *usecase.GroupMemberTagUpdateUseCase
	groupJoinAlertsUC   *usecase.GroupJoinAlertsUpdateUseCase
	groupGraceUC        *usecase.GroupGraceUpdateUseCase
	groupUnregisterUC   *usecase.GroupUnregistrationUseCase
	graceUC             *usecase.CreatorGraceUpdateUseCase
	blocklistUC         *usecase.CreatorBlocklistUpdateUseCase
	canManageTags       func(ctx context.Context, chatID int64) (bool, error)
	inspectGroupHealth  func(ctx context.Context, chatID int64) (core.GroupHealth, error)
	onMemberTagsChanged func(ctx context.Context, chatID int64, enabled bool)
	botUsername         func(ctx context.Context) string

	Status          http.HandlerFunc
	OAuthStart      http.HandlerFunc
	GroupHealth     http.HandlerFunc
	GroupPolicy     http.HandlerFunc
	GroupLanguage   http.HandlerFunc
	GroupMemberTags http.HandlerFunc
	GroupJoinAlerts http.HandlerFunc
	GroupGrace      http.HandlerFunc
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
		cfg:                 deps.Config,
		logger:              logger,
		events:              events.EnsureSink(deps.Events),
		oauthStore:          deps.OAuthStateStore,
		groupMemberCounter:  deps.GroupMemberCounter,
		creatorStatusUC:     deps.CreatorStatus,
		groupPolicyUC:       deps.GroupPolicy,
		groupLanguageUC:     deps.GroupLanguage,
		groupMemberTagsUC:   deps.GroupMemberTags,
		groupJoinAlertsUC:   deps.GroupJoinAlerts,
		groupGraceUC:        deps.GroupGrace,
		groupUnregisterUC:   deps.GroupUnregister,
		graceUC:             deps.Grace,
		blocklistUC:         deps.Blocklist,
		canManageTags:       deps.CanManageTags,
		inspectGroupHealth:  deps.InspectGroupHealth,
		onMemberTagsChanged: deps.OnMemberTagsChanged,
		botUsername:         deps.BotUsername,
	}

	botToken := deps.Config.TelegramBotToken
	c.Status = requireInitData(botToken, logger, c.handleStatus)
	c.OAuthStart = requireInitData(botToken, logger, c.handleOAuthStart)
	c.GroupHealth = requireInitData(botToken, logger, c.handleGroupHealth)
	c.GroupPolicy = requireInitData(botToken, logger, c.handleGroupPolicy)
	c.GroupLanguage = requireInitData(botToken, logger, c.handleGroupLanguage)
	c.GroupMemberTags = requireInitData(botToken, logger, c.handleGroupMemberTags)
	c.GroupJoinAlerts = requireInitData(botToken, logger, c.handleGroupJoinAlerts)
	c.GroupGrace = requireInitData(botToken, logger, c.handleGroupGrace)
	c.GroupUnregister = requireInitData(botToken, logger, c.handleGroupUnregister)
	c.Grace = requireInitData(botToken, logger, c.handleGrace)
	c.Blocklist = requireInitData(botToken, logger, c.handleBlocklist)

	return c
}
