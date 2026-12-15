package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"imsub/internal/adapter/redis"
	"imsub/internal/app/readiness"
	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/jobs"
	"imsub/internal/operator"
	"imsub/internal/platform/config"
	"imsub/internal/platform/observability"
	"imsub/internal/platform/ratelimit"
	"imsub/internal/transport/http/handlers"
	"imsub/internal/transport/http/server"
	"imsub/internal/transport/http/webapp"
	webapppages "imsub/internal/transport/http/webapp/pages"
	telegrambot "imsub/internal/transport/telegram/bot"
	telegramclient "imsub/internal/transport/telegram/client"
	telegramgroups "imsub/internal/transport/telegram/groups"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	"github.com/mymmrac/telego/telegohandler"
)

var (
	errBuildMissingStore   = errors.New("app build: store is required")
	errBuildMissingTwitch  = errors.New("app build: twitch port is required")
	errBuildMissingTeleBot = errors.New("app build: telegram bot or caller is required")
)

// TwitchPort is the Twitch API surface consumed by the composed application.
type TwitchPort interface {
	core.TwitchAPI
	CreateAppEventSub(ctx context.Context, eventType, version string) error
	RevokeToken(ctx context.Context, token string) error
}

// MTProtoPort is the optional MTProto surface used for group bootstrap and tag snapshots.
// A nil MTProtoPort cleanly disables MTProto without passing a typed-nil pointer.
type MTProtoPort interface {
	DumpMembersViaInvite(ctx context.Context, inviteLink string) ([]core.TelegramMember, error)
	DumpMembersByChatID(ctx context.Context, chatID int64) ([]core.TelegramMember, error)
	SelfUserID() int64
}

// Ports supplies external adapters and runtime dependencies to Build.
type Ports struct {
	Store           *redis.Store
	Twitch          TwitchPort
	MTProto         MTProtoPort
	TelegramBot     *telego.Bot
	TelegramHandler *telegohandler.BotHandler
	TelegramCaller  telegoapi.Caller
	TelegramUpdates chan telego.Update
	TelegramLimiter *ratelimit.RateLimiter
	Metrics         *observability.Metrics
	Readiness       server.ReadinessChecker
	BackupTask      jobs.Task
	ExtraSinks      []events.EventSink
	ScheduleJitter  func(time.Duration) time.Duration
}

// Graph holds the wired domain services, transport controllers, HTTP dependencies,
// and background job schedules produced by Build.
type Graph struct {
	Bot                *telegrambot.Bot
	TelegramBot        *telego.Bot
	TelegramHandler    *telegohandler.BotHandler
	TelegramLimiter    *ratelimit.RateLimiter
	HTTPDeps           server.Dependencies
	Schedules          []jobs.Schedule
	Runner             *jobs.Runner
	EventSub           *core.EventSubService
	Bootstrap          *core.GroupBootstrapService
	Blocklist          *core.CreatorBlocklistService
	MemberTagSync      *core.MemberTagSyncService
	OperatorAlerts     *operator.AlertSink
	OperatorReadModel  *operator.ReadModel
	EventSink          events.EventSink
	Metrics            *observability.Metrics
	ProductMetricsTask jobs.Task
	CreatorMetricsTask jobs.Task

	ownsLimiter bool
}

// Close releases resources owned directly by the graph.
func (g *Graph) Close() {
	if g != nil && g.ownsLimiter && g.TelegramLimiter != nil {
		g.TelegramLimiter.Close()
	}
}

// Build wires all core services, use cases, Telegram handlers, HTTP controllers,
// and background job schedules without starting any background goroutines or listeners.
func Build(cfg config.Config, ports Ports, logger *slog.Logger) (*Graph, error) {
	if ports.Store == nil {
		return nil, errBuildMissingStore
	}
	if ports.Twitch == nil {
		return nil, errBuildMissingTwitch
	}
	if logger == nil {
		logger = slog.Default()
	}

	metrics := ports.Metrics
	if metrics == nil {
		metrics = observability.New()
	}
	tgLimiter := ports.TelegramLimiter
	ownsLimiter := false
	if tgLimiter == nil {
		tgLimiter = ratelimit.NewRateLimiter(25, time.Second)
		ownsLimiter = true
	}

	tgBot := ports.TelegramBot
	if tgBot == nil {
		if ports.TelegramCaller == nil {
			if ownsLimiter {
				tgLimiter.Close()
			}
			return nil, errBuildMissingTeleBot
		}
		token := cfg.TelegramBotToken
		if token == "" {
			token = "123456:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		}
		var err error
		tgBot, err = telego.NewBot(token, telego.WithAPICaller(ports.TelegramCaller), telego.WithDiscardLogger())
		if err != nil {
			if ownsLimiter {
				tgLimiter.Close()
			}
			return nil, fmt.Errorf("create telegram bot: %w", err)
		}
	}

	tgHandler := ports.TelegramHandler
	if tgHandler == nil {
		var updates <-chan telego.Update
		if ports.TelegramUpdates != nil {
			updates = ports.TelegramUpdates
		}
		var err error
		tgHandler, err = telegohandler.NewBotHandler(tgBot, updates)
		if err != nil {
			if ownsLimiter {
				tgLimiter.Close()
			}
			return nil, fmt.Errorf("create telegram handler: %w", err)
		}
	}

	operatorReadModel := operator.NewReadModel()
	sinks := []events.EventSink{
		metrics,
		operatorReadModel,
		observability.NewEventLogger(logger),
	}
	var operatorAlerts *operator.AlertSink
	if cfg.OperatorAlertsEnabled() {
		operatorAlerts = operator.NewAlertSink(cfg.OperatorAlertChatID, cfg.OperatorAlertThreadID, logger)
		sinks = append(sinks, operatorAlerts)
	}
	sinks = append(sinks, ports.ExtraSinks...)
	eventSink := events.MultiSink{Sinks: sinks}

	s := ports.Store
	s.SetCommandObserver(metrics)
	s.SetEventSink(eventSink)
	if observerAware, ok := ports.Twitch.(interface{ SetObserver(events.EventSink) }); ok {
		observerAware.SetObserver(eventSink)
	}

	eventSubSvc := core.NewEventSubService(s, ports.Twitch, logger)
	reconcileSvc := core.NewReconcilerService(s, eventSubSvc.DumpCurrentSubscribers, logger)
	oauthSvc := core.NewOAuthService(s, ports.Twitch)
	creatorSvc := core.NewCreatorService(s, eventSubSvc, logger)
	creatorStatusUC := usecase.NewCreatorStatusUseCase(creatorSvc, eventSink)
	viewerOAuthUC := usecase.NewViewerOAuthUseCase(oauthSvc, eventSink)
	creatorOAuthUC := usecase.NewCreatorOAuthUseCase(oauthSvc, eventSink)
	privacyUC := usecase.NewPrivacyUseCase(s, cfg.PrivacyPolicyVersion, cfg.PrivacyReceiptTTL)
	feedbackUC := usecase.NewFeedbackUseCase(s, eventSink)
	groupRegistrationUC := usecase.NewGroupRegistrationUseCase(s, eventSink)
	groupPolicyUpdateUC := usecase.NewGroupPolicyUpdateUseCase(s, eventSink)
	groupLanguageUpdateUC := usecase.NewGroupLanguageUpdateUseCase(s, eventSink)
	groupMemberTagUpdateUC := usecase.NewGroupMemberTagUpdateUseCase(s, eventSink)
	groupJoinAlertsUpdateUC := usecase.NewGroupJoinAlertsUpdateUseCase(s, eventSink)
	groupGraceUpdateUC := usecase.NewGroupGraceUpdateUseCase(s, eventSink)
	creatorGraceUpdateUC := usecase.NewCreatorGraceUpdateUseCase(s, eventSink)
	creatorActivationUC := usecase.NewCreatorActivationUseCase(eventSubSvc, eventSink)
	jobRunner := jobs.NewRunner(logger, eventSink)
	subscriberTask := jobs.NewSubscriberTask(reconcileSvc)
	eventSubTask := jobs.NewEventSubTask(eventSubSvc)
	tgClient := telegramclient.New(tgBot, tgLimiter, logger)
	tgClient.SetObserver(eventSink)
	tgGroups := telegramgroups.New(tgBot, tgLimiter, logger, s, eventSink)
	godAccess := core.NewGodAccessChecker(cfg.GodTelegramUserIDs...)
	integrityTask := jobs.NewIntegrityAuditTask(s, logger, eventSink)
	blocklistSvc := core.NewCreatorBlocklistService(s, ports.Twitch, tgGroups, logger)
	creatorBlocklistUpdateUC := usecase.NewCreatorBlocklistUpdateUseCase(blocklistSvc, eventSink)
	blocklistReconcileSvc := core.NewReconcilerService(s, blocklistSvc.SyncCreatorBlocklist, logger)
	blocklistTask := jobs.NewBlocklistTask(blocklistReconcileSvc)

	var groupBootstrapSvc *core.GroupBootstrapService
	if ports.MTProto != nil {
		if selfID := ports.MTProto.SelfUserID(); selfID != 0 {
			godAccess = godAccess.WithIDs(selfID)
		}
		groupBootstrapSvc = core.NewGroupBootstrapService(s, tgGroups, ports.MTProto, godAccess, eventSink, logger)
	}
	subscriptionSvc := core.NewSubscriptionService(s, godAccess)
	memberTagSyncSvc := core.NewMemberTagSyncService(s, tgGroups, groupBootstrapSvc, ports.MTProto, logger)
	subscriptionEndUC := usecase.NewSubscriptionEndUseCase(subscriptionSvc, eventSink)
	groupUnregistrationUC := usecase.NewGroupUnregistrationUseCase(s, eventSubSvc, godAccess, eventSink)
	gracePolicyTask := jobs.NewGracePolicyTask(s, tgGroups, godAccess, logger)
	kickPolicyTask := jobs.NewKickPolicyTask(s, tgGroups, godAccess, logger)
	memberTagSyncTask := jobs.NewMemberTagSyncTask(memberTagSyncSvc)

	flowController := telegrambot.New(telegrambot.Dependencies{
		Config:                 cfg,
		Store:                  s,
		TelegramLimiter:        tgLimiter,
		Logger:                 logger,
		TelegramBot:            tgBot,
		TelegramHandler:        tgHandler,
		TelegramClient:         tgClient,
		TelegramGroups:         tgGroups,
		CreatorStatus:          creatorStatusUC,
		CreatorBlocklist:       blocklistSvc,
		CreatorBlocklistUpdate: creatorBlocklistUpdateUC,
		CreatorGraceUpdate:     creatorGraceUpdateUC,
		GodAccess:              godAccess,
		ViewerOAuth:            viewerOAuthUC,
		CreatorOAuth:           creatorOAuthUC,
		GroupRegistration:      groupRegistrationUC,
		GroupUnregistration:    groupUnregistrationUC,
		GroupPolicyUpdate:      groupPolicyUpdateUC,
		GroupLanguageUpdate:    groupLanguageUpdateUC,
		GroupMemberTagSync:     groupMemberTagUpdateUC,
		GroupJoinAlertsUpdate:  groupJoinAlertsUpdateUC,
		GroupGraceUpdate:       groupGraceUpdateUC,
		GroupBootstrap:         groupBootstrapSvc,
		CreatorActivation:      creatorActivationUC,
		SubscriptionEnd:        subscriptionEndUC,
		Privacy:                privacyUC,
		Feedback:               feedbackUC,
		MemberTagSync:          memberTagSyncSvc,
		Events:                 eventSink,
	})
	viewerAccessUC := usecase.NewViewerAccessUseCase(core.NewViewerService(s, flowController.ViewerGroupOps(), godAccess, logger, eventSink), godAccess, eventSink)
	resetSvc := core.NewResetService(s, flowController.KickFromGroup, godAccess, logger)
	resetSvc.SetEventSubCleaner(eventSubSvc)
	resetSvc.SetTokenRevoker(ports.Twitch)
	resetSvc.SetObserver(eventSink)
	flowController.SetViewerAccessUseCase(viewerAccessUC)
	flowController.SetResetUseCase(usecase.NewResetUseCase(resetSvc, eventSink))

	subscriptionGraceTask := jobs.NewSubscriptionGraceTask(s, tgGroups, flowController, godAccess, logger)
	memberCleanupTask := jobs.NewMemberCleanupTask(s, tgGroups, flowController, godAccess, logger)
	productMetricsTask := jobs.NewProductMetricsSnapshotTask(s, metrics)
	creatorMetricsTask := jobs.NewCreatorMetricsTask(s, metrics, logger)
	privacyRetentionTask := jobs.NewPrivacyRetentionTask(s, cfg.UntrackedRetention, cfg.OrphanConsentRetention)
	staleCreatorsTask := jobs.NewStaleCreatorsTask(s, resetSvc, flowController, logger, jobs.StaleCreatorsOptions{
		UnlinkedAfter:         cfg.UnlinkedCreatorRetention,
		ReconnectCleanupAfter: cfg.ReconnectCreatorRetention,
		OnCreatorsChanged:     eventSubSvc.SyncReconnectRequiredGauge,
	})
	deadGroupsTask := jobs.NewDeadGroupsTask(
		s,
		tgGroups,
		deadGroupUnregistrarAdapter{uc: groupUnregistrationUC},
		eventSubSvc,
		flowController,
		logger,
	)

	eventSubSvc.SetObserver(eventSink)
	blocklistSvc.SetObserver(eventSink)
	eventSubSvc.SetNotifier(flowController)
	blocklistSvc.SetNotifier(flowController)
	reconcileSvc.SetPostSyncHook(func(ctx context.Context, creator core.Creator) error {
		return core.EnforceLapsedMembers(ctx, s, godAccess, flowController.HandleReconciledSubscriptionEnd, logger, creator)
	})
	flowController.RegisterTelegramHandlers()

	httpController := handlers.New(handlers.Dependencies{
		Config:             cfg,
		Store:              s,
		Logger:             logger,
		Events:             eventSink,
		TelegramUpdates:    ports.TelegramUpdates,
		BotUsername:        flowController.BotUsername,
		ViewerOAuth:        flowController.HandleViewerOAuthCallback,
		CreatorOAuth:       flowController.HandleCreatorOAuthCallback,
		SubscriptionStart:  flowController.HandleSubscriptionStart,
		SubscriptionEnd:    flowController.HandleSubscriptionEnd,
		BlocklistBan:       blocklistSvc.HandleBanEvent,
		BlocklistUnban:     blocklistSvc.HandleUnbanEvent,
		EventSubRevocation: eventSubSvc.HandleRevocation,
		UserAuthRevoke:     eventSubSvc.HandleUserAuthorizationRevoke,
	})

	webAppController := webapp.New(webapp.Dependencies{
		Config:              cfg,
		Logger:              logger,
		Events:              eventSink,
		OAuthStateStore:     s,
		GroupMemberCounter:  s,
		CreatorStatus:       creatorStatusUC,
		GroupPolicy:         groupPolicyUpdateUC,
		GroupLanguage:       groupLanguageUpdateUC,
		GroupMemberTags:     groupMemberTagUpdateUC,
		GroupJoinAlerts:     groupJoinAlertsUpdateUC,
		GroupGrace:          groupGraceUpdateUC,
		GroupUnregister:     groupUnregistrationUC,
		Grace:               creatorGraceUpdateUC,
		Blocklist:           creatorBlocklistUpdateUC,
		CanManageTags:       flowController.CanManageGroupTags,
		InspectGroupHealth:  flowController.InspectGroupHealth,
		OnMemberTagsChanged: flowController.DispatchMemberTagChange,
		BotUsername:         flowController.BotUsername,
	})
	webAppPage, webAppPageRedirect, webAppAsset := webapppages.New(cfg.WebAppPath)

	readyFlag := ports.Readiness
	if readyFlag == nil {
		flag := readiness.New()
		flag.MarkReady()
		readyFlag = flag
	}

	httpDeps := server.Dependencies{
		Config:    cfg,
		Store:     s,
		Logger:    logger,
		Metrics:   metrics,
		Readiness: readyFlag,
		Handlers: server.Handlers{
			OAuthStart:            httpController.OAuthStart,
			TwitchCallback:        httpController.TwitchCallback,
			EventSubWebhook:       httpController.EventSubWebhook,
			TelegramWebhook:       httpController.TelegramWebhook,
			WebAppPage:            webAppPage,
			WebAppPageRedirect:    webAppPageRedirect,
			WebAppAsset:           webAppAsset,
			WebAppStatus:          webAppController.Status,
			WebAppOAuthStart:      webAppController.OAuthStart,
			WebAppGroupHealth:     webAppController.GroupHealth,
			WebAppGroupPolicy:     webAppController.GroupPolicy,
			WebAppGroupLanguage:   webAppController.GroupLanguage,
			WebAppGroupMemberTags: webAppController.GroupMemberTags,
			WebAppGroupJoinAlerts: webAppController.GroupJoinAlerts,
			WebAppGroupGrace:      webAppController.GroupGrace,
			WebAppGroupUnregister: webAppController.GroupUnregister,
			WebAppGrace:           webAppController.Grace,
			WebAppBlocklist:       webAppController.Blocklist,
		},
	}

	tasks := []jobs.Task{
		eventSubTask,
		subscriberTask,
		blocklistTask,
		integrityTask,
		staleCreatorsTask,
		deadGroupsTask,
		gracePolicyTask,
		kickPolicyTask,
		memberTagSyncTask,
		subscriptionGraceTask,
		memberCleanupTask,
		productMetricsTask,
		creatorMetricsTask,
		privacyRetentionTask,
	}
	if ports.BackupTask != nil {
		tasks = append(tasks, ports.BackupTask)
	}
	schedules := bindSchedules(DefaultScheduleSpecs(cfg.BackupInterval), tasks, ports.ScheduleJitter)

	return &Graph{
		Bot:                flowController,
		TelegramBot:        tgBot,
		TelegramHandler:    tgHandler,
		TelegramLimiter:    tgLimiter,
		HTTPDeps:           httpDeps,
		Schedules:          schedules,
		Runner:             jobRunner,
		EventSub:           eventSubSvc,
		Bootstrap:          groupBootstrapSvc,
		Blocklist:          blocklistSvc,
		MemberTagSync:      memberTagSyncSvc,
		OperatorAlerts:     operatorAlerts,
		OperatorReadModel:  operatorReadModel,
		EventSink:          eventSink,
		Metrics:            metrics,
		ProductMetricsTask: productMetricsTask,
		CreatorMetricsTask: creatorMetricsTask,
		ownsLimiter:        ownsLimiter,
	}, nil
}

type deadGroupUnregistrarAdapter struct {
	uc *usecase.GroupUnregistrationUseCase
}

func (a deadGroupUnregistrarAdapter) UnregisterDeadGroup(ctx context.Context, ownerTelegramID, groupChatID int64) (core.ManagedGroup, bool, error) {
	res, err := a.uc.UnregisterGroup(ctx, ownerTelegramID, groupChatID, core.CreatorResetKeepMembers)
	if err != nil {
		return core.ManagedGroup{}, false, fmt.Errorf("unregister dead group: %w", err)
	}
	switch res.Outcome {
	case usecase.UnregisterGroupOutcomeUnregistered, usecase.UnregisterGroupOutcomeUnregisteredCleanupLag:
		return res.Group, true, nil
	case usecase.UnregisterGroupOutcomeNotManaged, usecase.UnregisterGroupOutcomeNotOwner:
		return core.ManagedGroup{}, false, nil
	default:
		return core.ManagedGroup{}, false, nil
	}
}
