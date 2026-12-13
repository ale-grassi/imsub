package observability

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"imsub/internal/platform/httputil"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	twitchEventSubResultOK     = "ok"
	twitchEventSubResultFailed = "failed"
	viewerInviteReasonNone     = "none"
)

// Metrics holds all Prometheus collectors used by the application.
type Metrics struct {
	registry                *prometheus.Registry
	requestsTotal           *prometheus.CounterVec
	requestDuration         *prometheus.HistogramVec
	requestsInFlight        prometheus.Gauge
	telegramDailyActive     prometheus.Gauge
	linkedViewers           prometheus.Gauge
	linkedCreators          prometheus.Gauge
	managedGroups           prometheus.Gauge
	openFeedbackReports     prometheus.Gauge
	feedbackReportsTotal    *prometheus.CounterVec
	creatorInfo             *prometheus.GaugeVec
	creatorManagedGroups    *prometheus.GaugeVec
	creatorGroupPolicy      *prometheus.GaugeVec
	creatorGroupLanguage    *prometheus.GaugeVec
	creatorGraceSetting     *prometheus.GaugeVec
	creatorBanSyncEnabled   *prometheus.GaugeVec
	creatorLastBanSyncAt    *prometheus.GaugeVec
	creatorSubscribers      *prometheus.GaugeVec
	creatorBlockedUsers     *prometheus.GaugeVec
	creatorTracked          *prometheus.GaugeVec
	creatorUntracked        *prometheus.GaugeVec
	creatorReconnectReq     *prometheus.GaugeVec
	oauthStartsTotal        *prometheus.CounterVec
	oauthCallbacksTotal     *prometheus.CounterVec
	eventsubTotal           *prometheus.CounterVec
	twitchEventSubTotal     *prometheus.CounterVec
	telegramWebhook         *prometheus.CounterVec
	backgroundJobsTotal     *prometheus.CounterVec
	backgroundJobTime       *prometheus.HistogramVec
	backgroundJobState      *prometheus.GaugeVec
	backgroundJobItems      *prometheus.CounterVec
	backgroundJobInterval   *prometheus.GaugeVec
	backgroundJobTimeout    *prometheus.GaugeVec
	backgroundJobLastStart  *prometheus.GaugeVec
	backgroundJobLastFinish *prometheus.GaugeVec
	redisBackupRuns         *prometheus.CounterVec
	redisBackupTime         *prometheus.HistogramVec
	redisBackupKeys         prometheus.Gauge
	redisBackupBytes        prometheus.Gauge
	redisCommands           *prometheus.CounterVec
	redisReadCache          *prometheus.CounterVec
	dumpJournalReplays      *prometheus.CounterVec
	twitchHelixRetries      *prometheus.CounterVec
	twitchTokenRevokes      *prometheus.CounterVec
	creatorTokenRefresh     *prometheus.CounterVec
	creatorBlocklistSync    *prometheus.CounterVec
	creatorBlockEnforce     *prometheus.CounterVec
	creatorAuthChange       *prometheus.CounterVec
	creatorsReconnect       prometheus.Gauge
	creatorReconnectDM      *prometheus.CounterVec
	resetExecutions         *prometheus.CounterVec
	resetGroupTargets       *prometheus.CounterVec
	groupRegistrations      *prometheus.CounterVec
	groupUnregistrations    *prometheus.CounterVec
	creatorActivation       *prometheus.CounterVec
	subscriptionEnd         *prometheus.CounterVec
	reconcileRepairs        *prometheus.CounterVec
	viewerOAuth             *prometheus.CounterVec
	creatorOAuth            *prometheus.CounterVec
	creatorStatus           *prometheus.CounterVec
	viewerAccess            *prometheus.CounterVec
	viewerJoinTargets       *prometheus.CounterVec
	viewerInviteLinks       *prometheus.CounterVec
	telegramCommands        *prometheus.CounterVec
	telegramCommandTime     *prometheus.HistogramVec
	telegramCallbacks       *prometheus.CounterVec
	telegramCallbackTime    *prometheus.HistogramVec
	telegramAPIErrors       *prometheus.CounterVec
	telegramKickActions     *prometheus.CounterVec
	telegramMTProtoBoot     *prometheus.CounterVec
	startupPhaseDuration    *prometheus.HistogramVec
	startupTotalDuration    *prometheus.HistogramVec
	startupReady            prometheus.Gauge
	startupReadyAt          prometheus.Gauge
	startupPhaseLast        *prometheus.GaugeVec
	startupTotalLast        *prometheus.GaugeVec
	startupCount            *prometheus.CounterVec
}

// New creates and registers all Prometheus metrics.
func New() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requestsTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_http_requests_total",
				Help: "Total HTTP requests processed by the app.",
			},
			[]string{"method", "route", "status"},
		),
		requestDuration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "imsub_http_request_duration_seconds",
				Help:    "HTTP request duration in seconds.",
				Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10},
			},
			[]string{"method", "route"},
		),
		requestsInFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_http_requests_in_flight",
			Help: "Current in-flight HTTP requests.",
		}),
		telegramDailyActive: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_telegram_daily_active_users",
			Help: "Rolling 24h unique Telegram users who actively interacted with the bot.",
		}),
		linkedViewers: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_linked_viewer_accounts",
			Help: "Current count of linked viewer identities.",
		}),
		linkedCreators: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_linked_creator_accounts",
			Help: "Current count of linked creator accounts.",
		}),
		managedGroups: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_managed_groups",
			Help: "Current count of managed Telegram groups.",
		}),
		openFeedbackReports: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_feedback_reports_open",
			Help: "Current count of open user/creator feedback reports.",
		}),
		feedbackReportsTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_feedback_reports_total",
				Help: "Total user/creator feedback report submissions by role and outcome.",
			},
			[]string{"role", "outcome"},
		),
		creatorInfo: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_info",
				Help: "Creator identity metadata for dashboard selection.",
			},
			[]string{"creator_id", "display_name", "login"},
		),
		creatorManagedGroups: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_managed_groups",
				Help: "Current managed Telegram groups per creator.",
			},
			[]string{"creator_id"},
		),
		creatorGroupPolicy: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_group_policy_groups",
				Help: "Current managed-group count by creator and policy.",
			},
			[]string{"creator_id", "policy"},
		),
		creatorGroupLanguage: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_group_language_groups",
				Help: "Current managed-group count by creator and language.",
			},
			[]string{"creator_id", "language"},
		),
		creatorGraceSetting: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_subscription_end_grace",
				Help: "Current creator subscription-end grace setting.",
			},
			[]string{"creator_id", "grace"},
		),
		creatorBanSyncEnabled: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_blocklist_sync_enabled",
				Help: "Whether creator Twitch blocklist sync is enabled.",
			},
			[]string{"creator_id"},
		),
		creatorLastBanSyncAt: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_last_ban_sync_timestamp_seconds",
				Help: "Unix timestamp in seconds of the creator's last successful Twitch ban sync.",
			},
			[]string{"creator_id"},
		),
		creatorSubscribers: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_subscribers",
				Help: "Current subscriber count per creator.",
			},
			[]string{"creator_id"},
		),
		creatorBlockedUsers: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_blocked_users",
				Help: "Current blocked-user count per creator.",
			},
			[]string{"creator_id"},
		),
		creatorTracked: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_tracked_members",
				Help: "Current tracked Telegram group members summed across a creator's groups.",
			},
			[]string{"creator_id"},
		),
		creatorUntracked: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_untracked_members",
				Help: "Current untracked Telegram group members summed across a creator's groups.",
			},
			[]string{"creator_id"},
		),
		creatorReconnectReq: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_creator_reconnect_required",
				Help: "Whether a creator currently requires reconnect.",
			},
			[]string{"creator_id"},
		),
		oauthStartsTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_oauth_starts_total",
				Help: "OAuth start page requests by mode and result.",
			},
			[]string{"mode", "result"},
		),
		oauthCallbacksTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_oauth_callbacks_total",
				Help: "OAuth callbacks by mode and result.",
			},
			[]string{"mode", "result"},
		),
		eventsubTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_eventsub_messages_total",
				Help: "EventSub webhook messages by type and result.",
			},
			[]string{"message_type", "subscription_type", "result"},
		),
		twitchEventSubTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_twitch_eventsub_notifications_total",
				Help: "Creator-scoped Twitch EventSub notification processing results.",
			},
			[]string{"creator_id", "subscription_type", "result"},
		),
		telegramWebhook: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_telegram_webhook_updates_total",
				Help: "Telegram webhook update handling results.",
			},
			[]string{"result"},
		),
		backgroundJobsTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_background_jobs_total",
				Help: "Background jobs execution count.",
			},
			[]string{"job", "result"},
		),
		backgroundJobTime: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "imsub_background_job_duration_seconds",
				Help:    "Background job duration in seconds.",
				Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 180},
			},
			[]string{"job"},
		),
		backgroundJobState: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_background_job_state",
				Help: "Last known state of a background job: 1=running, 2=ok, 3=failed, 4=partial_failure, 5=timeout.",
			},
			[]string{"job"},
		),
		backgroundJobItems: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_background_job_items_total",
				Help: "Per-run item counts reported by background jobs (e.g. kicked, repaired, processed).",
			},
			[]string{"job", "kind", "result"},
		),
		backgroundJobInterval: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_background_job_schedule_interval_seconds",
				Help: "Configured interval in seconds for a scheduled background job.",
			},
			[]string{"job"},
		),
		backgroundJobTimeout: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_background_job_schedule_timeout_seconds",
				Help: "Configured timeout in seconds for a scheduled background job.",
			},
			[]string{"job"},
		),
		backgroundJobLastStart: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_background_job_last_start_timestamp_seconds",
				Help: "Unix timestamp in seconds of the most recent observed background job start.",
			},
			[]string{"job"},
		),
		backgroundJobLastFinish: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "imsub_background_job_last_finish_timestamp_seconds",
				Help: "Unix timestamp in seconds of the most recent observed background job completion.",
			},
			[]string{"job"},
		),
		redisBackupRuns: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_redis_backup_runs_total",
				Help: "Redis backup runs by result.",
			},
			[]string{"result"},
		),
		redisBackupTime: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "imsub_redis_backup_duration_seconds",
				Help:    "Redis backup end-to-end duration in seconds by result.",
				Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 180, 300},
			},
			[]string{"result"},
		),
		redisBackupKeys: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_redis_backup_exported_keys",
			Help: "Key count from the most recent successful Redis backup snapshot.",
		}),
		redisBackupBytes: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_redis_backup_uploaded_bytes",
			Help: "Uploaded object size in bytes from the most recent successful Redis backup snapshot.",
		}),
		redisCommands: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_redis_commands_total",
				Help: "Redis commands issued by background job, command name, and result.",
			},
			[]string{"job", "command", "result"},
		),
		redisReadCache: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_redis_read_cache_total",
				Help: "In-process Redis read-cache lookups by cache and outcome.",
			},
			[]string{"cache", "outcome"},
		),
		dumpJournalReplays: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_dump_journal_replays_total",
				Help: "Members replayed onto a rebuilt subscriber or blocklist set after their events raced the dump.",
			},
			[]string{"set", "outcome"},
		),
		twitchHelixRetries: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_twitch_helix_retries_total",
				Help: "Twitch Helix request retries by trigger reason.",
			},
			[]string{"reason"},
		),
		twitchTokenRevokes: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_twitch_token_revoke_total",
				Help: "Twitch OAuth token revocation attempts by token kind and result.",
			},
			[]string{"kind", "result"},
		),
		creatorTokenRefresh: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_creator_token_refresh_total",
				Help: "Creator token refresh attempts by result.",
			},
			[]string{"creator_id", "result"},
		),
		creatorBlocklistSync: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_creator_blocklist_sync_total",
				Help: "Creator blocklist sync item counts by result.",
			},
			[]string{"creator_id", "result"},
		),
		creatorBlockEnforce: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_creator_blocklist_enforcement_total",
				Help: "Creator blocklist enforcement actions by result.",
			},
			[]string{"creator_id", "result"},
		),
		creatorAuthChange: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_creator_auth_state_transitions_total",
				Help: "Creator auth state transitions by source and destination.",
			},
			[]string{"creator_id", "from", "to", "reason"},
		),
		creatorsReconnect: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_creators_reconnect_required",
			Help: "Current number of creators marked as reconnect required.",
		}),
		creatorReconnectDM: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_creator_reconnect_notifications_total",
				Help: "Creator reconnect-required DM notification attempts by result.",
			},
			[]string{"creator_id", "result"},
		),
		resetExecutions: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_reset_executions_total",
				Help: "Reset executions by scope and result.",
			},
			[]string{"scope", "result"},
		),
		resetGroupTargets: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_reset_group_targets_total",
				Help: "Viewer reset group target counts by source.",
			},
			[]string{"source"},
		),
		groupRegistrations: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_group_registrations_total",
				Help: "Group registration attempts by outcome.",
			},
			[]string{"outcome"},
		),
		groupUnregistrations: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_group_unregistrations_total",
				Help: "Group unregistration attempts by outcome.",
			},
			[]string{"outcome"},
		),
		creatorActivation: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_creator_activation_total",
				Help: "Creator activation workflow results.",
			},
			[]string{"creator_id", "result"},
		),
		subscriptionEnd: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_subscription_end_total",
				Help: "Subscription-end workflow results.",
			},
			[]string{"result"},
		),
		reconcileRepairs: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_reconciliation_repairs_total",
				Help: "Reconciliation repair counts by repair type and outcome.",
			},
			[]string{"repair", "outcome"},
		),
		viewerOAuth: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_viewer_oauth_total",
				Help: "Viewer OAuth completion results.",
			},
			[]string{"result"},
		),
		creatorOAuth: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_creator_oauth_total",
				Help: "Creator OAuth completion results.",
			},
			[]string{"creator_id", "result"},
		),
		creatorStatus: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_creator_status_total",
				Help: "Creator status workflow results.",
			},
			[]string{"creator_id", "result"},
		),
		viewerAccess: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_viewer_access_total",
				Help: "Viewer access workflow results.",
			},
			[]string{"result"},
		),
		viewerJoinTargets: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_viewer_join_targets_total",
				Help: "Viewer join-target counts by kind.",
			},
			[]string{"kind"},
		),
		viewerInviteLinks: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_viewer_invite_links_total",
				Help: "Viewer invite-link creation attempts by result and normalized reason.",
			},
			[]string{"result", "reason"},
		),
		telegramCommands: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_telegram_commands_total",
				Help: "Telegram slash command usage by command and chat type.",
			},
			[]string{"command", "chat_type"},
		),
		telegramCommandTime: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "imsub_telegram_command_response_duration_seconds",
				Help:    "Time from receiving a Telegram slash command to the first successful bot response, or command termination without a reply.",
				Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30},
			},
			[]string{"command", "chat_type", "result"},
		),
		telegramCallbacks: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_telegram_callbacks_total",
				Help: "Telegram callback query usage by domain and verb.",
			},
			[]string{"domain", "verb"},
		),
		telegramCallbackTime: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "imsub_telegram_callback_response_duration_seconds",
				Help:    "Time from receiving a Telegram callback query to the first completed callback response path.",
				Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30},
			},
			[]string{"domain", "verb", "result"},
		),
		telegramAPIErrors: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_telegram_api_errors_total",
				Help: "Telegram API call failures by method and normalized reason.",
			},
			[]string{"method", "reason"},
		),
		telegramKickActions: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_telegram_kick_actions_total",
				Help: "Telegram member removal attempts by reason and result.",
			},
			[]string{"reason", "result"},
		),
		telegramMTProtoBoot: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "imsub_telegram_mtproto_bootstrap_total",
				Help: "Initial MTProto bootstrap sync attempts by outcome.",
			},
			[]string{"outcome"},
		),
		startupPhaseDuration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "imsub_startup_phase_duration_seconds",
				Help:    "Duration of each synchronous startup phase in seconds.",
				Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2, 3, 5, 7.5, 10, 15},
			},
			[]string{"phase", "result"},
		),
		startupTotalDuration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "imsub_startup_total_duration_seconds",
				Help:    "End-to-end startup duration in seconds from process boot to readiness.",
				Buckets: []float64{0.5, 1, 2, 3, 4, 5, 6, 7.5, 10, 12.5, 15, 20, 30},
			},
			[]string{"result"},
		),
		startupReady: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_startup_ready",
			Help: "Whether the app has completed startup and is ready to serve (0/1).",
		}),
		startupReadyAt: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "imsub_startup_ready_timestamp_seconds",
			Help: "Unix timestamp of the moment startup completed (0 until ready).",
		}),
		startupPhaseLast: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "imsub_startup_last_phase_duration_seconds",
			Help: "Last observed duration for each startup phase, retained until the next run.",
		}, []string{"phase", "result"}),
		startupTotalLast: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "imsub_startup_last_total_duration_seconds",
			Help: "Last observed end-to-end startup duration, retained until the next run.",
		}, []string{"result"}),
		startupCount: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "imsub_startup_count_total",
			Help: "Total number of startups observed after the metrics listener is serving (only tracks result=ok reliably; failed boots are counted from logs).",
		}, []string{"result"}),
	}

	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.requestsTotal,
		m.requestDuration,
		m.requestsInFlight,
		m.telegramDailyActive,
		m.linkedViewers,
		m.linkedCreators,
		m.managedGroups,
		m.creatorInfo,
		m.creatorManagedGroups,
		m.creatorGroupPolicy,
		m.creatorGroupLanguage,
		m.creatorGraceSetting,
		m.creatorBanSyncEnabled,
		m.creatorLastBanSyncAt,
		m.creatorSubscribers,
		m.creatorBlockedUsers,
		m.creatorTracked,
		m.creatorUntracked,
		m.creatorReconnectReq,
		m.oauthStartsTotal,
		m.oauthCallbacksTotal,
		m.eventsubTotal,
		m.twitchEventSubTotal,
		m.telegramWebhook,
		m.backgroundJobsTotal,
		m.backgroundJobTime,
		m.backgroundJobState,
		m.backgroundJobItems,
		m.backgroundJobInterval,
		m.backgroundJobTimeout,
		m.backgroundJobLastStart,
		m.backgroundJobLastFinish,
		m.redisBackupRuns,
		m.redisBackupTime,
		m.redisBackupKeys,
		m.redisBackupBytes,
		m.redisCommands,
		m.redisReadCache,
		m.dumpJournalReplays,
		m.twitchHelixRetries,
		m.twitchTokenRevokes,
		m.creatorTokenRefresh,
		m.creatorBlocklistSync,
		m.creatorBlockEnforce,
		m.creatorAuthChange,
		m.creatorsReconnect,
		m.creatorReconnectDM,
		m.resetExecutions,
		m.resetGroupTargets,
		m.groupRegistrations,
		m.groupUnregistrations,
		m.creatorActivation,
		m.subscriptionEnd,
		m.reconcileRepairs,
		m.viewerOAuth,
		m.creatorOAuth,
		m.creatorStatus,
		m.viewerAccess,
		m.viewerJoinTargets,
		m.viewerInviteLinks,
		m.telegramCommands,
		m.telegramCommandTime,
		m.telegramCallbacks,
		m.telegramCallbackTime,
		m.telegramAPIErrors,
		m.telegramKickActions,
		m.telegramMTProtoBoot,
		m.startupPhaseDuration,
		m.startupTotalDuration,
		m.startupReady,
		m.startupReadyAt,
		m.startupPhaseLast,
		m.startupTotalLast,
		m.startupCount,
		m.openFeedbackReports,
		m.feedbackReportsTotal,
	)

	return m
}

// Handler returns an HTTP handler that serves Prometheus metrics.
func (m *Metrics) Handler() http.Handler {
	if m == nil || m.registry == nil {
		return http.NotFoundHandler()
	}
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Middleware returns HTTP middleware that records request metrics and
// logs each request. QuietRoutes lists route patterns that should be
// logged at Debug level instead of Info. If logger is nil, slog.Default()
// is used. If next is nil, http.NotFoundHandler() is used.
func (m *Metrics) Middleware(logger *slog.Logger, quietRoutes []string, next http.Handler) http.Handler {
	if m == nil {
		if next == nil {
			return http.NotFoundHandler()
		}
		return next
	}
	if logger == nil {
		logger = slog.Default()
	}
	if next == nil {
		next = http.NotFoundHandler()
	}
	quiet := make(map[string]bool, len(quietRoutes))
	for _, r := range quietRoutes {
		quiet[r] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		m.requestsInFlight.Inc()
		defer m.requestsInFlight.Dec()

		rid := httputil.RequestIDFromContext(r.Context())
		rec := &httputil.StatusRecorder{ResponseWriter: w, Status: http.StatusOK}
		next.ServeHTTP(rec, r)

		route := httputil.RouteLabel(r)
		method := strings.ToUpper(strings.TrimSpace(r.Method))
		if method == "" {
			method = "UNKNOWN"
		}
		status := strconv.Itoa(rec.Status)
		duration := time.Since(start)
		m.requestsTotal.WithLabelValues(method, route, status).Inc()
		m.requestDuration.WithLabelValues(method, route).Observe(duration.Seconds())

		level := slog.LevelInfo
		if quiet[route] {
			level = slog.LevelDebug
		}
		logCtx := context.WithoutCancel(r.Context())
		logger.Log(logCtx, level, "http request",
			"request_id", rid,
			"method", method,
			"route", route,
			"path", r.URL.Path,
			"status", rec.Status,
			"duration_ms", duration.Milliseconds(),
			"client_ip", httputil.ClientIP(r),
			"bytes", rec.Bytes,
		)
	})
}

// Registry returns the underlying Prometheus registry for testing.
func (m *Metrics) Registry() *prometheus.Registry {
	if m == nil {
		return nil
	}
	return m.registry
}
