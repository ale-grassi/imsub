package app

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"imsub/internal/adapter/redis"
	"imsub/internal/adapter/s3"
	"imsub/internal/adapter/twitch"
	"imsub/internal/app/readiness"
	"imsub/internal/app/startup"
	"imsub/internal/jobs"
	"imsub/internal/platform/config"
	"imsub/internal/platform/i18n"
	"imsub/internal/platform/observability"
	"imsub/internal/platform/ratelimit"
	"imsub/internal/transport/http/server"
	telegrammtproto "imsub/internal/transport/telegram/mtproto"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	"github.com/mymmrac/telego/telegohandler"
	"github.com/valyala/fasthttp"
	"golang.org/x/sync/errgroup"
)

const (
	telegramRetryMaxAttempts    = 3
	telegramRetryExponent       = 2
	telegramRetryStartDelay     = 250 * time.Millisecond
	telegramRetryMaxDelay       = 60 * time.Second
	telegramHTTPTimeout         = 30 * time.Second
	telegramHTTPIdleConnTimeout = 60 * time.Second
)

func telegramAllowedUpdates() []string {
	return []string{"message", "callback_query", "chat_join_request", "chat_member", "my_chat_member"}
}

// Run executes the service composition root.
func Run() error {
	bootStart := time.Now()
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config error: %w", err)
	}
	if err := i18n.Ensure(); err != nil {
		return fmt.Errorf("i18n init failed: %w", err)
	}

	logger := newLogger(cfg.DebugLogs)
	metrics := observability.New()
	startupRec := startup.NewRecorderAt(logger, metrics, bootStart)

	var s *redis.Store
	if err := startupRec.Phase("redis_connect", func() error {
		var perr error
		s, perr = redis.NewStore(cfg.RedisURL, logger)
		if perr != nil {
			return fmt.Errorf("create redis store: %w", perr)
		}
		s.SetCommandObserver(metrics)
		return nil
	}); err != nil {
		startupRec.Ready("failed")
		return fmt.Errorf("redis error: %w", err)
	}

	if err := startupRec.Phase("redis_schema_ensure", func() error {
		schemaCtx, schemaCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer schemaCancel()
		return s.EnsureSchema(schemaCtx)
	}); err != nil {
		if closeErr := s.Close(); closeErr != nil {
			logger.Warn("redis close failed after schema init error", "err", closeErr)
		}
		startupRec.Ready("failed")
		return fmt.Errorf("schema init failed: %w", err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			logger.Warn("redis close failed", "err", err)
		}
	}()

	httpClient := &http.Client{Timeout: 20 * time.Second}
	twitchAPI := twitch.NewClient(cfg, httpClient)
	tgLimiter := ratelimit.NewRateLimiter(25, time.Second)
	defer tgLimiter.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	var (
		tgBot     *telego.Bot
		tgHandler *telegohandler.BotHandler
		tgUpdates chan telego.Update
	)
	if err := startupRec.Phase("telegram_runtime_init", func() error {
		var perr error
		tgBot, tgHandler, tgUpdates, perr = initTelegramRuntime(ctx, telegramRuntimeDeps{
			config:   cfg,
			limiter:  tgLimiter,
			logger:   logger,
			recorder: startupRec,
		})
		if perr != nil {
			return fmt.Errorf("init telegram runtime: %w", perr)
		}
		return nil
	}); err != nil {
		startupRec.Ready("failed")
		return fmt.Errorf("telegram runtime init failed: %w", err)
	}

	var mtprotoPort MTProtoPort
	if cfg.MTProtoEnabled() {
		var mtprotoClient *telegrammtproto.Client
		if err := startupRec.Phase("mtproto_init", func() error {
			var perr error
			mtprotoClient, perr = telegrammtproto.New(cfg.TelegramMTProtoAppID, cfg.TelegramMTProtoHash, cfg.TelegramMTProtoSession)
			if perr != nil {
				return fmt.Errorf("create mtproto client: %w", perr)
			}
			return nil
		}); err != nil {
			startupRec.Ready("failed")
			return fmt.Errorf("telegram mtproto init failed: %w", err)
		}
		if err := startupRec.Phase("mtproto_validate", func() error {
			validateCtx, validateCancel := context.WithTimeout(ctx, 10*time.Second)
			defer validateCancel()
			if _, perr := mtprotoClient.Validate(validateCtx); perr != nil {
				return fmt.Errorf("validate mtproto client: %w", perr)
			}
			return nil
		}); err != nil {
			startupRec.Ready("failed")
			return fmt.Errorf("telegram mtproto validation failed: %w", err)
		}
		mtprotoPort = mtprotoClient
	} else {
		logger.Info("telegram mtproto bootstrap disabled; groups will not dump pre-existing members on registration")
	}

	var backupTask jobs.Task
	if cfg.BackupEnabled() {
		var s3Client *s3.Client
		if err := startupRec.Phase("s3_client_init", func() error {
			var perr error
			s3Client, perr = s3.NewClient(cfg.S3Endpoint, cfg.S3Bucket, cfg.S3AccessKeyID, cfg.S3SecretAccessKey, cfg.S3Region)
			if perr != nil {
				return fmt.Errorf("create s3 client: %w", perr)
			}
			return nil
		}); err != nil {
			startupRec.Ready("failed")
			return fmt.Errorf("s3 error: %w", err)
		}
		backupTask = jobs.NewRedisBackupTaskWithRetention(
			s,
			s3Client,
			s3BackupPrunerAdapter{client: s3Client},
			logger,
			metrics,
			cfg.FullBackupInterval,
			cfg.BackupRetention,
		)
	}

	readyFlag := readiness.New()
	graph, err := Build(cfg, Ports{
		Store:           s,
		Twitch:          twitchAPI,
		MTProto:         mtprotoPort,
		TelegramBot:     tgBot,
		TelegramHandler: tgHandler,
		TelegramUpdates: tgUpdates,
		TelegramLimiter: tgLimiter,
		Metrics:         metrics,
		Readiness:       readyFlag,
		BackupTask:      backupTask,
		ScheduleJitter:  jitteredDelay,
	}, logger)
	if err != nil {
		startupRec.Ready("failed")
		return fmt.Errorf("build app graph: %w", err)
	}
	defer graph.Close()

	// Populate product, creator, and reconnect gauges synchronously before the
	// metrics HTTP listener starts serving so Prometheus scrapes after deploys
	// never observe zeroed or absent snapshot gauges.
	_ = startupRec.Phase("metrics_snapshot_warmup", func() error {
		warmCtx, warmCancel := context.WithTimeout(ctx, 5*time.Second)
		defer warmCancel()
		graph.EventSub.SyncReconnectRequiredGauge(warmCtx)
		if graph.ProductMetricsTask != nil {
			if warmErr := graph.ProductMetricsTask.Run(warmCtx); warmErr != nil {
				logger.Warn("startup product metrics snapshot warmup failed", "err", warmErr)
			}
		}
		if graph.CreatorMetricsTask != nil {
			if warmErr := graph.CreatorMetricsTask.Run(warmCtx); warmErr != nil {
				logger.Warn("startup creator metrics snapshot warmup failed", "err", warmErr)
			}
		}
		return nil
	})

	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		err := graph.TelegramHandler.Start()
		if err != nil && gctx.Err() == nil {
			return fmt.Errorf("telegram handler stopped unexpectedly: %w", err)
		}
		return nil
	})
	g.Go(func() error {
		<-gctx.Done()
		stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(gctx), 5*time.Second)
		defer stopCancel()
		if err := graph.TelegramHandler.StopWithContext(stopCtx); err != nil {
			logger.Warn("telegram handler stop failed", "err", err)
		}
		return nil
	})
	if graph.OperatorAlerts != nil {
		g.Go(func() error {
			return graph.OperatorAlerts.Run(gctx, telegramAlertSender{bot: graph.TelegramBot, limiter: graph.TelegramLimiter})
		})
	}
	g.Go(func() error {
		return server.Run(gctx, graph.HTTPDeps)
	})

	if cfg.TelegramWebhookSecret != "" {
		if err := startupRec.Phase("telegram_webhook_set", func() error {
			webhookCtx, webhookCancel := context.WithTimeout(gctx, 5*time.Second)
			defer webhookCancel()
			return setTelegramWebhook(webhookCtx, telegramWebhookDeps{
				config:  cfg,
				bot:     graph.TelegramBot,
				limiter: graph.TelegramLimiter,
				logger:  logger,
			})
		}); err != nil {
			startupRec.Ready("failed")
			cancel()
			_ = g.Wait()
			bgCtx, bgCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = graph.Bot.WaitBackground(bgCtx)
			bgCancel()
			return fmt.Errorf("telegram webhook setup failed: %w", err)
		}
	}

	readyFlag.MarkReady()
	startupRec.Ready("ok")

	g.Go(func() error {
		if err := configureBotCommands(gctx, graph.TelegramBot, graph.TelegramLimiter, startupRec); err != nil {
			logger.Warn("telegram metadata setup failed", "err", err)
		}
		return nil
	})
	for _, schedule := range graph.Schedules {
		g.Go(func() error {
			return graph.Runner.RunScheduled(gctx, schedule)
		})
	}

	// Wait for all HTTP servers, Telegram handlers, and scheduled jobs to exit
	// before draining detached background follow-ups so no handler can call
	// runBackground concurrently with backgroundWG.Wait().
	waitErr := g.Wait()
	bgCtx, bgCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer bgCancel()
	if bgErr := graph.Bot.WaitBackground(bgCtx); bgErr != nil {
		logger.Warn("telegram background work wait failed", "err", bgErr)
	}
	if waitErr != nil {
		return fmt.Errorf("errgroup wait: %w", waitErr)
	}
	return nil
}

type s3BackupPrunerAdapter struct {
	client *s3.Client
}

func (a s3BackupPrunerAdapter) ListBackupObjects(ctx context.Context, prefix string) ([]jobs.BackupObject, error) {
	objs, err := a.client.ListPrefix(ctx, prefix)
	if err != nil {
		return nil, fmt.Errorf("list s3 prefix %q: %w", prefix, err)
	}
	out := make([]jobs.BackupObject, len(objs))
	for i, obj := range objs {
		out[i] = jobs.BackupObject{
			Key:          obj.Key,
			LastModified: obj.LastModified,
		}
	}
	return out, nil
}

func (a s3BackupPrunerAdapter) Delete(ctx context.Context, key string) error {
	if err := a.client.Delete(ctx, key); err != nil {
		return fmt.Errorf("delete s3 object %q: %w", key, err)
	}
	return nil
}

type telegramRuntimeDeps struct {
	config   config.Config
	limiter  *ratelimit.RateLimiter
	logger   *slog.Logger
	recorder *startup.Recorder
}

type telegramWebhookDeps struct {
	config  config.Config
	bot     *telego.Bot
	limiter *ratelimit.RateLimiter
	logger  *slog.Logger
}

func initTelegramRuntime(ctx context.Context, deps telegramRuntimeDeps) (*telego.Bot, *telegohandler.BotHandler, chan telego.Update, error) {
	var bot *telego.Bot
	if err := deps.recorder.Phase("telegram_bot_init", func() error {
		var perr error
		bot, perr = telego.NewBot(deps.config.TelegramBotToken, telego.WithAPICaller(newTelegramAPICaller()), telego.WithDiscardLogger())
		if perr != nil {
			return fmt.Errorf("create telegram bot: %w", perr)
		}
		return nil
	}); err != nil {
		return nil, nil, nil, fmt.Errorf("telegram init failed: %w", err)
	}

	var (
		updates   <-chan telego.Update
		tgUpdates chan telego.Update
	)
	if deps.config.TelegramWebhookSecret != "" {
		tgUpdates = make(chan telego.Update, 256)
		updates = tgUpdates
	} else {
		var err error
		updates, err = bot.UpdatesViaLongPolling(ctx, &telego.GetUpdatesParams{AllowedUpdates: telegramAllowedUpdates()})
		if err != nil {
			return nil, nil, nil, fmt.Errorf("telegram polling failed: %w", err)
		}
	}

	var tgHandler *telegohandler.BotHandler
	if err := deps.recorder.Phase("telegram_handler_init", func() error {
		var perr error
		tgHandler, perr = telegohandler.NewBotHandler(bot, updates)
		if perr != nil {
			return fmt.Errorf("create telegram handler: %w", perr)
		}
		return nil
	}); err != nil {
		return nil, nil, nil, fmt.Errorf("telegram handler init failed: %w", err)
	}

	return bot, tgHandler, tgUpdates, nil
}

func newTelegramAPICaller() telegoapi.Caller {
	return &telegoapi.RetryCaller{
		Caller: telegoapi.FastHTTPCaller{
			Client: &fasthttp.Client{
				ReadTimeout:         telegramHTTPTimeout,
				WriteTimeout:        telegramHTTPTimeout,
				MaxIdleConnDuration: telegramHTTPIdleConnTimeout,
			},
		},
		MaxAttempts:       telegramRetryMaxAttempts,
		ExponentBase:      telegramRetryExponent,
		StartDelay:        telegramRetryStartDelay,
		MaxDelay:          telegramRetryMaxDelay,
		RateLimit:         telegoapi.RetryRateLimitWaitOrAbort,
		BufferRequestData: true,
	}
}

func configureBotCommands(ctx context.Context, bot *telego.Bot, tgLimiter *ratelimit.RateLimiter, recorder *startup.Recorder) error {
	steps := []struct {
		phase string
		run   func(context.Context) error
	}{
		{
			phase: "telegram_set_commands",
			run: func(stepCtx context.Context) error {
				// Clear legacy BotCommandScopeDefault registrations so non-admin
				// group members no longer inherit old unscoped menus after upgrade.
				for _, langCode := range []string{"", "it"} {
					if err := tgLimiter.Wait(stepCtx, 0); err != nil {
						return fmt.Errorf("limiter wait for delete default commands: %w", err)
					}
					if err := bot.DeleteMyCommands(stepCtx, &telego.DeleteMyCommandsParams{
						Scope:        &telego.BotCommandScopeDefault{Type: telego.ScopeTypeDefault},
						LanguageCode: langCode,
					}); err != nil {
						return fmt.Errorf("delete default commands (%s): %w", langCode, err)
					}
				}
				commandSets := []*telego.SetMyCommandsParams{
					{
						Scope: &telego.BotCommandScopeAllPrivateChats{Type: telego.ScopeTypeAllPrivateChats},
						Commands: []telego.BotCommand{
							{Command: "start", Description: "Open viewer dashboard"},
							{Command: "creator", Description: "Manage creator setup & groups"},
							{Command: "reset", Description: "Delete your linked data"},
							{Command: "info", Description: "About ImSub & export data"},
							{Command: "report", Description: "Send feedback or report an issue"},
						},
					},
					{
						Scope:        &telego.BotCommandScopeAllPrivateChats{Type: telego.ScopeTypeAllPrivateChats},
						LanguageCode: "it",
						Commands: []telego.BotCommand{
							{Command: "start", Description: "Apri dashboard viewer"},
							{Command: "creator", Description: "Gestisci setup creator e gruppi"},
							{Command: "reset", Description: "Elimina i tuoi dati collegati"},
							{Command: "info", Description: "Info su ImSub ed esporta dati"},
							{Command: "report", Description: "Invia feedback o segnala un problema"},
						},
					},
					{
						Scope: &telego.BotCommandScopeAllChatAdministrators{Type: telego.ScopeTypeAllChatAdministrators},
						Commands: []telego.BotCommand{
							{Command: "linkgroup", Description: "Link this group or topic to creator"},
							{Command: "unlinkgroup", Description: "Unlink this group from creator", IsEphemeral: true},
						},
					},
					{
						Scope:        &telego.BotCommandScopeAllChatAdministrators{Type: telego.ScopeTypeAllChatAdministrators},
						LanguageCode: "it",
						Commands: []telego.BotCommand{
							{Command: "linkgroup", Description: "Collega questo gruppo o topic"},
							{Command: "unlinkgroup", Description: "Scollega questo gruppo", IsEphemeral: true},
						},
					},
				}
				for _, params := range commandSets {
					if err := tgLimiter.Wait(stepCtx, 0); err != nil {
						return fmt.Errorf("limiter wait for bot commands: %w", err)
					}
					if err := bot.SetMyCommands(stepCtx, params); err != nil {
						return fmt.Errorf("set my commands: %w", err)
					}
				}
				return nil
			},
		},
		{
			phase: "telegram_set_short_description",
			run: func(stepCtx context.Context) error {
				if err := tgLimiter.Wait(stepCtx, 0); err != nil {
					return fmt.Errorf("limiter wait for bot short description: %w", err)
				}
				if err := bot.SetMyShortDescription(stepCtx, &telego.SetMyShortDescriptionParams{
					ShortDescription: "Subscribers-only Telegram groups, powered by Twitch.",
				}); err != nil {
					return fmt.Errorf("set my short description: %w", err)
				}
				return nil
			},
		},
		{
			phase: "telegram_set_description",
			run: func(stepCtx context.Context) error {
				if err := tgLimiter.Wait(stepCtx, 0); err != nil {
					return fmt.Errorf("limiter wait for bot description: %w", err)
				}
				if err := bot.SetMyDescription(stepCtx, &telego.SetMyDescriptionParams{
					Description: "ImSub manages access to private Telegram groups based on active Twitch subscriptions.\n\nHow it works\n• Creators link a Twitch channel and a Telegram group\n• Viewers connect their Twitch account and get invite links\n• Access is granted and revoked automatically\n\nCommands\n/start — connect Twitch and see available groups\n/creator — set up a creator account\n/reset — delete your linked data\n/report — send feedback or report an issue\n/info — about this bot\n\nProject: github.com/ale-grassi/imsub\nLicense: MIT",
				}); err != nil {
					return fmt.Errorf("set my description: %w", err)
				}
				return nil
			},
		},
		{
			phase: "telegram_set_settings",
			run: func(stepCtx context.Context) error {
				if err := tgLimiter.Wait(stepCtx, 0); err != nil {
					return fmt.Errorf("limiter wait for bot settings: %w", err)
				}
				if err := bot.SetMySettings(stepCtx, (&telego.SetMySettingsParams{}).
					WithCanJoinGroups(true).
					WithCanReadAllGroupMessages(false).
					WithSupportsInlineQueries(false)); err != nil {
					return fmt.Errorf("set my settings: %w", err)
				}
				return nil
			},
		},
		{
			phase: "telegram_set_menu_button",
			run: func(stepCtx context.Context) error {
				if err := tgLimiter.Wait(stepCtx, 0); err != nil {
					return fmt.Errorf("limiter wait for menu button: %w", err)
				}
				// Keep the global default chat menu button on Commands so viewers
				// aren't routed to the creator-only Settings Mini App; registered
				// creators receive a per-chat WebApp menu button via Bot.
				if err := bot.SetChatMenuButton(stepCtx, &telego.SetChatMenuButtonParams{
					MenuButton: &telego.MenuButtonCommands{
						Type: telego.ButtonTypeCommands,
					},
				}); err != nil {
					return fmt.Errorf("set global chat menu button: %w", err)
				}
				return nil
			},
		},
	}

	errs := make([]error, len(steps))
	var wg sync.WaitGroup
	for i, step := range steps {
		wg.Go(func() {
			errs[i] = recorder.Phase(step.phase, func() error {
				return step.run(ctx)
			})
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("configure bot commands: %w", err)
	}
	return nil
}

func setTelegramWebhook(ctx context.Context, deps telegramWebhookDeps) error {
	webhookURL := deps.config.PublicBaseURL + deps.config.TelegramWebhookPath
	if err := deps.limiter.Wait(ctx, 0); err != nil {
		return fmt.Errorf("set webhook rate limit wait failed: %w", err)
	}
	if err := deps.bot.SetWebhook(ctx, &telego.SetWebhookParams{
		URL:            webhookURL,
		SecretToken:    deps.config.TelegramWebhookSecret,
		AllowedUpdates: telegramAllowedUpdates(),
	}); err != nil {
		return fmt.Errorf("set webhook failed: %w", err)
	}
	logger := deps.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Info("telegram webhook set", "url", webhookURL)
	return nil
}

type telegramAlertSender struct {
	bot     *telego.Bot
	limiter *ratelimit.RateLimiter
}

func (s telegramAlertSender) SendAlert(ctx context.Context, chatID int64, threadID int, htmlText string) error {
	if s.limiter != nil {
		if err := s.limiter.Wait(ctx, chatID); err != nil {
			return fmt.Errorf("wait operator alert limiter: %w", err)
		}
	}
	params := &telego.SendMessageParams{
		ChatID:             telego.ChatID{ID: chatID},
		MessageThreadID:    threadID,
		Text:               htmlText,
		ParseMode:          telego.ModeHTML,
		LinkPreviewOptions: &telego.LinkPreviewOptions{IsDisabled: true},
	}
	if _, err := s.bot.SendMessage(ctx, params); err != nil {
		return fmt.Errorf("send telegram operator alert: %w", err)
	}
	return nil
}

// A jittered delay returns the input duration with plus or minus 20 percent random jitter.
// Durations less than or equal to zero are returned as-is so immediate runs stay immediate.
func jitteredDelay(d time.Duration) time.Duration {
	if d <= 0 {
		return d
	}
	span := float64(d) * 0.4
	var randomBytes [8]byte
	if _, err := crand.Read(randomBytes[:]); err != nil {
		return d
	}
	unit := float64(binary.BigEndian.Uint64(randomBytes[:])) / float64(^uint64(0))
	offset := unit*span - span/2
	return d + time.Duration(offset)
}

func newLogger(debug bool) *slog.Logger {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}
