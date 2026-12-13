package observability

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"imsub/internal/events"
	"imsub/internal/platform/httputil"
)

// Emit projects application events into observability metrics.
func (m *Metrics) Emit(_ context.Context, evt events.Event) {
	if m == nil {
		return
	}
	switch evt.Name {
	case events.NameResetExecuted:
		m.ResetExecution(evt.Fields["scope"], evt.Outcome)
	case events.NameResetGroupTarget:
		m.ResetGroupTargets(evt.Fields["source"], evt.Count)
	case events.NameGroupRegistration:
		m.GroupRegistration(evt.Outcome)
	case events.NameGroupUnregistration:
		m.GroupUnregistration(evt.Outcome)
	case events.NameCreatorActivation:
		m.CreatorActivation(evt.Fields["creator_id"], evt.Outcome)
	case events.NameSubscriptionEnd:
		m.SubscriptionEnd(evt.Outcome)
	case events.NameViewerOAuth:
		m.ViewerOAuth(evt.Outcome)
	case events.NameViewerJoinTarget:
		m.ViewerJoinTargets(evt.Fields["kind"], evt.Count)
	case events.NameViewerInviteLink:
		m.ViewerInviteLink(evt.Outcome, evt.Fields["reason"])
	case events.NameCreatorTokenRefresh:
		m.CreatorTokenRefresh(evt.Fields["creator_id"], evt.Outcome)
	case events.NameCreatorBlocklistSync:
		m.CreatorBlocklistSync(evt.Fields["creator_id"], evt.Outcome, evt.Count)
	case events.NameCreatorBlocklistEnforcement:
		m.CreatorBlocklistEnforcement(evt.Fields["creator_id"], evt.Outcome, evt.Count)
	case events.NameCreatorAuthTransition:
		m.CreatorAuthTransition(evt.Fields["creator_id"], evt.Fields["from"], evt.Fields["to"], evt.Fields["reason"])
	case events.NameCreatorsReconnectRequired:
		m.CreatorsReconnectRequired(evt.Count)
	case events.NameCreatorReconnectNotice:
		m.CreatorReconnectNotification(evt.Fields["creator_id"], evt.Outcome)
	case events.NameBackgroundJobSchedule:
		m.BackgroundJobSchedule(evt.Fields["job"], evt.Fields["interval_seconds"], evt.Fields["timeout_seconds"])
	case events.NameBackgroundJob:
		m.BackgroundJobFinished(evt.Fields["job"], evt.Outcome, evt.Duration, evt.Fields["finished_at_unix_ms"])
	case events.NameBackgroundJobStarted:
		m.BackgroundJobStarted(evt.Fields["job"], evt.Fields["started_at_unix_ms"])
	case events.NameBackgroundJobItems:
		m.BackgroundJobItems(evt.Fields["job"], evt.Fields["kind"], evt.Outcome, evt.Count)
	case events.NameReconciliationRepair:
		m.ReconciliationRepair(evt.Fields["repair"], evt.Outcome, evt.Count)
	case events.NameOAuthStart:
		m.OAuthStart(evt.Fields["mode"], evt.Outcome)
	case events.NameOAuthCallback:
		m.OAuthCallback(evt.Fields["mode"], evt.Outcome)
	case events.NameEventSubMessage:
		m.EventSubMessage(evt.Fields["message_type"], evt.Fields["subscription_type"], evt.Outcome)
		m.TwitchEventSubNotification(evt.Fields["creator_id"], evt.Fields["message_type"], evt.Fields["subscription_type"], evt.Outcome)
	case events.NameTelegramWebhook:
		m.TelegramWebhookResult(evt.Outcome)
	case events.NameCreatorOAuth:
		m.CreatorOAuth(evt.Fields["creator_id"], evt.Outcome)
	case events.NameCreatorStatus:
		m.CreatorStatus(evt.Fields["creator_id"], evt.Outcome)
	case events.NameViewerAccess:
		m.ViewerAccess(evt.Outcome)
	case events.NameTelegramCommand:
		m.TelegramCommand(evt.Fields["command"], evt.Fields["chat_type"])
	case events.NameTelegramCommandResponse:
		m.TelegramCommandResponse(evt.Fields["command"], evt.Fields["chat_type"], evt.Outcome, evt.Duration)
	case events.NameTelegramCallback:
		m.TelegramCallback(evt.Fields["domain"], evt.Fields["verb"])
	case events.NameTelegramCallbackResponse:
		m.TelegramCallbackResponse(evt.Fields["domain"], evt.Fields["verb"], evt.Outcome, evt.Duration)
	case events.NameTelegramAPIError:
		m.TelegramAPIError(evt.Fields["method"], evt.Fields["reason"])
	case events.NameTelegramKickAction:
		m.TelegramKickAction(evt.Fields["reason"], evt.Outcome)
	case events.NameTelegramMTProtoBootstrap:
		m.TelegramMTProtoBootstrap(evt.Outcome)
	case events.NameTwitchHelixRetry:
		m.TwitchHelixRetry(evt.Fields["reason"])
	case events.NameTwitchTokenRevoke:
		m.TwitchTokenRevoke(evt.Fields["kind"], evt.Outcome)
	case events.NameRedisReadCache:
		m.RedisReadCache(evt.Fields["cache"], evt.Outcome, evt.Count)
	case events.NameDumpJournalReplay:
		m.DumpJournalReplay(evt.Fields["set"], evt.Outcome, evt.Count)
	case events.NameFeedbackReport:
		m.FeedbackReport(evt.Fields["role"], evt.Outcome)
		if evt.Count >= 0 && evt.Outcome == "submitted" {
			m.OpenFeedbackReports(evt.Count)
		}
	case events.NameGroupPolicyUpdate,
		events.NameGroupLanguageUpdate,
		events.NameGroupMemberTagUpdate,
		events.NameGroupJoinAlertsUpdate,
		events.NameGroupGraceUpdate,
		events.NameCreatorGraceUpdate,
		events.NameCreatorBlocklistUpdate:
		// Settings update events are logged/observed by structured sinks without dedicated Prometheus counters.
	default:
		slog.Default().Warn("observability: unhandled event name, metric not recorded", "event_name", evt.Name)
	}
}

// OAuthStart records an OAuth start page request by mode and result.
func (m *Metrics) OAuthStart(mode, result string) {
	if m == nil {
		return
	}
	m.oauthStartsTotal.WithLabelValues(httputil.LabelOrUnknown(mode), httputil.LabelOrUnknown(result)).Inc()
}

// OAuthCallback records an OAuth callback by mode and result.
func (m *Metrics) OAuthCallback(mode, result string) {
	if m == nil {
		return
	}
	m.oauthCallbacksTotal.WithLabelValues(httputil.LabelOrUnknown(mode), httputil.LabelOrUnknown(result)).Inc()
}

// EventSubMessage records an EventSub webhook message.
func (m *Metrics) EventSubMessage(messageType, subscriptionType, result string) {
	if m == nil {
		return
	}
	m.eventsubTotal.WithLabelValues(httputil.LabelOrUnknown(messageType), httputil.LabelOrUnknown(subscriptionType), httputil.LabelOrUnknown(result)).Inc()
}

// TwitchEventSubNotification records creator-scoped Twitch EventSub notification outcomes.
func (m *Metrics) TwitchEventSubNotification(creatorID, messageType, subscriptionType, outcome string) {
	if m == nil {
		return
	}
	if httputil.LabelOrUnknown(messageType) != "notification" {
		return
	}
	result, ok := normalizeTwitchEventSubResult(subscriptionType, outcome)
	if !ok {
		return
	}
	m.twitchEventSubTotal.WithLabelValues(
		httputil.LabelOrUnknown(creatorID),
		httputil.LabelOrUnknown(subscriptionType),
		result,
	).Inc()
}

func normalizeTwitchEventSubResult(subscriptionType, outcome string) (string, bool) {
	switch subscriptionType {
	case "channel.subscribe":
		switch outcome {
		case "notification_subscribe":
			return twitchEventSubResultOK, true
		case "notification_subscribe_store_failed":
			return twitchEventSubResultFailed, true
		}
	case "channel.subscription.end":
		switch outcome {
		case "notification_subscription_end":
			return twitchEventSubResultOK, true
		case "notification_subscription_end_failed":
			return twitchEventSubResultFailed, true
		}
	case "channel.ban":
		switch outcome {
		case "notification_ban":
			return twitchEventSubResultOK, true
		case "notification_ban_failed":
			return twitchEventSubResultFailed, true
		}
	case "channel.unban":
		switch outcome {
		case "notification_unban":
			return twitchEventSubResultOK, true
		case "notification_unban_failed":
			return twitchEventSubResultFailed, true
		}
	}
	return "", false
}

// TelegramWebhookResult records a Telegram webhook handling result.
func (m *Metrics) TelegramWebhookResult(result string) {
	if m == nil {
		return
	}
	m.telegramWebhook.WithLabelValues(httputil.LabelOrUnknown(result)).Inc()
}

// BackgroundJob records a background job execution.
func (m *Metrics) BackgroundJob(job, result string, d time.Duration) {
	if m == nil {
		return
	}
	m.backgroundJobsTotal.WithLabelValues(httputil.LabelOrUnknown(job), httputil.LabelOrUnknown(result)).Inc()
	m.backgroundJobTime.WithLabelValues(httputil.LabelOrUnknown(job)).Observe(d.Seconds())
}

// BackgroundJobSchedule stores the configured schedule metadata for a background job.
func (m *Metrics) BackgroundJobSchedule(job, intervalSeconds, timeoutSeconds string) {
	if m == nil {
		return
	}
	jobLabel := httputil.LabelOrUnknown(job)
	if interval, err := strconv.ParseFloat(intervalSeconds, 64); err == nil {
		m.backgroundJobInterval.WithLabelValues(jobLabel).Set(interval)
	}
	if timeout, err := strconv.ParseFloat(timeoutSeconds, 64); err == nil {
		m.backgroundJobTimeout.WithLabelValues(jobLabel).Set(timeout)
	}
}

// BackgroundJobStarted marks the last known background job state as currently running.
func (m *Metrics) BackgroundJobStarted(job, startedAtUnixMS string) {
	if m == nil {
		return
	}
	jobLabel := httputil.LabelOrUnknown(job)
	m.backgroundJobState.WithLabelValues(jobLabel).Set(backgroundJobStateCode("running"))
	if startedAt, err := strconv.ParseFloat(startedAtUnixMS, 64); err == nil {
		m.backgroundJobLastStart.WithLabelValues(jobLabel).Set(startedAt / 1000)
	}
}

// BackgroundJobFinished records a completed background job execution and updates the last-known-state gauge.
func (m *Metrics) BackgroundJobFinished(job, result string, d time.Duration, finishedAtUnixMS string) {
	if m == nil {
		return
	}
	jobLabel := httputil.LabelOrUnknown(job)
	m.BackgroundJob(job, result, d)
	m.backgroundJobState.WithLabelValues(jobLabel).Set(backgroundJobStateCode(result))
	if finishedAt, err := strconv.ParseFloat(finishedAtUnixMS, 64); err == nil {
		m.backgroundJobLastFinish.WithLabelValues(jobLabel).Set(finishedAt / 1000)
	}
}

// BackgroundJobItems increments a per-kind counter for the given background job run.
func (m *Metrics) BackgroundJobItems(job, kind, result string, n int) {
	if m == nil || n == 0 {
		return
	}
	m.backgroundJobItems.WithLabelValues(
		httputil.LabelOrUnknown(job),
		httputil.LabelOrUnknown(kind),
		httputil.LabelOrUnknown(result),
	).Add(float64(n))
}

func backgroundJobStateCode(result string) float64 {
	switch result {
	case "running":
		return 1
	case "ok":
		return 2
	case "partial_failure":
		return 4
	case "timeout":
		return 5
	default:
		return 3
	}
}

// RedisBackup records a Redis backup run and snapshots the latest successful size metrics.
func (m *Metrics) RedisBackup(result string, d time.Duration, keyCount int, sizeBytes int64) {
	if m == nil {
		return
	}
	result = httputil.LabelOrUnknown(result)
	m.redisBackupRuns.WithLabelValues(result).Inc()
	m.redisBackupTime.WithLabelValues(result).Observe(d.Seconds())
	if result != "ok" {
		return
	}
	m.redisBackupKeys.Set(float64(keyCount))
	m.redisBackupBytes.Set(float64(sizeBytes))
}

// ObserveRedisCommand records Redis commands issued by app workflows.
func (m *Metrics) ObserveRedisCommand(_ context.Context, job, command, result string, count int) {
	if m == nil || count == 0 {
		return
	}
	m.redisCommands.WithLabelValues(
		httputil.LabelOrUnknown(job),
		httputil.LabelOrUnknown(command),
		httputil.LabelOrUnknown(result),
	).Add(float64(count))
}

// RedisReadCache records an in-process read-cache lookup outcome.
func (m *Metrics) RedisReadCache(cache, outcome string, count int) {
	if m == nil || count <= 0 {
		return
	}
	m.redisReadCache.WithLabelValues(
		httputil.LabelOrUnknown(cache),
		httputil.LabelOrUnknown(outcome),
	).Add(float64(count))
}

// DumpJournalReplay records members replayed after racing a set dump.
func (m *Metrics) DumpJournalReplay(set, outcome string, count int) {
	if m == nil || count <= 0 {
		return
	}
	m.dumpJournalReplays.WithLabelValues(
		httputil.LabelOrUnknown(set),
		httputil.LabelOrUnknown(outcome),
	).Add(float64(count))
}

// TwitchHelixRetry records one Twitch Helix request retry.
func (m *Metrics) TwitchHelixRetry(reason string) {
	if m == nil {
		return
	}
	m.twitchHelixRetries.WithLabelValues(httputil.LabelOrUnknown(reason)).Inc()
}

// TwitchTokenRevoke records one Twitch OAuth token revocation attempt.
func (m *Metrics) TwitchTokenRevoke(kind, result string) {
	if m == nil {
		return
	}
	m.twitchTokenRevokes.WithLabelValues(httputil.LabelOrUnknown(kind), httputil.LabelOrUnknown(result)).Inc()
}
