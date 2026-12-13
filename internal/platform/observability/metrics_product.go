package observability

import (
	"strings"
	"time"

	"imsub/internal/platform/httputil"
)

// ResetCreatorSnapshotMetrics clears creator-scoped snapshot gauges before repopulation.
func (m *Metrics) ResetCreatorSnapshotMetrics() {
	if m == nil {
		return
	}
	m.creatorInfo.Reset()
	m.creatorManagedGroups.Reset()
	m.creatorGroupPolicy.Reset()
	m.creatorGroupLanguage.Reset()
	m.creatorGraceSetting.Reset()
	m.creatorBanSyncEnabled.Reset()
	m.creatorLastBanSyncAt.Reset()
	m.creatorSubscribers.Reset()
	m.creatorBlockedUsers.Reset()
	m.creatorTracked.Reset()
	m.creatorUntracked.Reset()
	m.creatorReconnectReq.Reset()
}

// TelegramDailyActiveUsers sets the rolling 24h unique Telegram active-user gauge.
func (m *Metrics) TelegramDailyActiveUsers(count int) {
	if m == nil {
		return
	}
	m.telegramDailyActive.Set(float64(count))
}

// LinkedViewerAccounts sets the current linked-viewer gauge.
func (m *Metrics) LinkedViewerAccounts(count int) {
	if m == nil {
		return
	}
	m.linkedViewers.Set(float64(count))
}

// LinkedCreatorAccounts sets the current linked-creator gauge.
func (m *Metrics) LinkedCreatorAccounts(count int) {
	if m == nil {
		return
	}
	m.linkedCreators.Set(float64(count))
}

// ManagedGroups sets the current managed-groups gauge.
func (m *Metrics) ManagedGroups(count int) {
	if m == nil {
		return
	}
	m.managedGroups.Set(float64(count))
}

// OpenFeedbackReports sets the current open feedback-reports gauge.
func (m *Metrics) OpenFeedbackReports(count int) {
	if m == nil {
		return
	}
	m.openFeedbackReports.Set(float64(count))
}

// FeedbackReport increments the feedback submission counter by role and outcome.
func (m *Metrics) FeedbackReport(role, outcome string) {
	if m == nil {
		return
	}
	m.feedbackReportsTotal.WithLabelValues(httputil.LabelOrUnknown(role), httputil.LabelOrUnknown(outcome)).Inc()
}

// CreatorInfo records creator identity metadata for dashboard selection.
func (m *Metrics) CreatorInfo(creatorID, displayName, login string) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorInfo.WithLabelValues(creatorID, httputil.LabelOrUnknown(displayName), httputil.LabelOrUnknown(login)).Set(1)
}

// CreatorManagedGroups sets the current managed-group count for a creator.
func (m *Metrics) CreatorManagedGroups(creatorID string, count int) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorManagedGroups.WithLabelValues(creatorID).Set(float64(count))
}

// CreatorGroupPolicyCount sets the current managed-group count by policy for a creator.
func (m *Metrics) CreatorGroupPolicyCount(creatorID, policy string, count int) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorGroupPolicy.WithLabelValues(creatorID, httputil.LabelOrUnknown(policy)).Set(float64(count))
}

// CreatorGroupLanguageCount sets the current managed-group count by language for a creator.
func (m *Metrics) CreatorGroupLanguageCount(creatorID, language string, count int) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorGroupLanguage.WithLabelValues(creatorID, httputil.LabelOrUnknown(language)).Set(float64(count))
}

// CreatorSubscriptionEndGrace sets the current subscription-end grace setting for a creator.
func (m *Metrics) CreatorSubscriptionEndGrace(creatorID, grace string) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorGraceSetting.WithLabelValues(creatorID, httputil.LabelOrUnknown(grace)).Set(1)
}

// CreatorBanSyncEnabled sets whether creator blocklist sync is enabled.
func (m *Metrics) CreatorBanSyncEnabled(creatorID string, enabled bool) {
	if m == nil || creatorID == "" {
		return
	}
	value := 0.0
	if enabled {
		value = 1
	}
	m.creatorBanSyncEnabled.WithLabelValues(creatorID).Set(value)
}

// CreatorLastBanSyncAt records the last successful creator ban sync timestamp.
func (m *Metrics) CreatorLastBanSyncAt(creatorID string, at time.Time) {
	if m == nil || creatorID == "" || at.IsZero() {
		return
	}
	m.creatorLastBanSyncAt.WithLabelValues(creatorID).Set(float64(at.Unix()))
}

// CreatorSubscribers sets the current subscriber count for a creator.
func (m *Metrics) CreatorSubscribers(creatorID string, count int) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorSubscribers.WithLabelValues(creatorID).Set(float64(count))
}

// CreatorBlockedUsers sets the current blocked-user count for a creator.
func (m *Metrics) CreatorBlockedUsers(creatorID string, count int) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorBlockedUsers.WithLabelValues(creatorID).Set(float64(count))
}

// CreatorTrackedMembers sets the current tracked-member count for a creator.
func (m *Metrics) CreatorTrackedMembers(creatorID string, count int) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorTracked.WithLabelValues(creatorID).Set(float64(count))
}

// CreatorUntrackedMembers sets the current untracked-member count for a creator.
func (m *Metrics) CreatorUntrackedMembers(creatorID string, count int) {
	if m == nil || creatorID == "" {
		return
	}
	m.creatorUntracked.WithLabelValues(creatorID).Set(float64(count))
}

// CreatorReconnectRequired sets whether a creator currently requires reconnect.
func (m *Metrics) CreatorReconnectRequired(creatorID string, required bool) {
	if m == nil || creatorID == "" {
		return
	}
	value := 0.0
	if required {
		value = 1
	}
	m.creatorReconnectReq.WithLabelValues(creatorID).Set(value)
}

// CreatorTokenRefresh records creator token refresh attempts.
func (m *Metrics) CreatorTokenRefresh(creatorID, result string) {
	if m == nil {
		return
	}
	m.creatorTokenRefresh.WithLabelValues(creatorID, httputil.LabelOrUnknown(result)).Inc()
}

// CreatorBlocklistSync records creator blocklist sync counts by result.
func (m *Metrics) CreatorBlocklistSync(creatorID, result string, count int) {
	if m == nil || count <= 0 {
		return
	}
	m.creatorBlocklistSync.WithLabelValues(creatorID, httputil.LabelOrUnknown(result)).Add(float64(count))
}

// CreatorBlocklistEnforcement records creator blocklist enforcement actions by result.
func (m *Metrics) CreatorBlocklistEnforcement(creatorID, result string, count int) {
	if m == nil || count <= 0 {
		return
	}
	m.creatorBlockEnforce.WithLabelValues(creatorID, httputil.LabelOrUnknown(result)).Add(float64(count))
}

// CreatorAuthTransition records a creator auth state transition.
func (m *Metrics) CreatorAuthTransition(creatorID, from, to, reason string) {
	if m == nil {
		return
	}
	m.creatorAuthChange.WithLabelValues(
		creatorID,
		httputil.LabelOrUnknown(from),
		httputil.LabelOrUnknown(to),
		httputil.LabelOrUnknown(reason),
	).Inc()
}

// CreatorsReconnectRequired sets the current reconnect-required creator gauge.
func (m *Metrics) CreatorsReconnectRequired(count int) {
	if m == nil {
		return
	}
	m.creatorsReconnect.Set(float64(count))
}

// CreatorReconnectNotification records reconnect-required owner notifications.
func (m *Metrics) CreatorReconnectNotification(creatorID, result string) {
	if m == nil {
		return
	}
	m.creatorReconnectDM.WithLabelValues(creatorID, httputil.LabelOrUnknown(result)).Inc()
}

// ResetExecution records reset executions by scope and result.
func (m *Metrics) ResetExecution(scope, result string) {
	if m == nil {
		return
	}
	m.resetExecutions.WithLabelValues(httputil.LabelOrUnknown(scope), httputil.LabelOrUnknown(result)).Inc()
}

// ResetGroupTargets records viewer reset target groups by source.
func (m *Metrics) ResetGroupTargets(source string, groups int) {
	if m == nil || groups <= 0 {
		return
	}
	m.resetGroupTargets.WithLabelValues(httputil.LabelOrUnknown(source)).Add(float64(groups))
}

// GroupRegistration records a group registration attempt by outcome.
func (m *Metrics) GroupRegistration(outcome string) {
	if m == nil {
		return
	}
	m.groupRegistrations.WithLabelValues(httputil.LabelOrUnknown(outcome)).Inc()
}

// GroupUnregistration records a group unregistration attempt by outcome.
func (m *Metrics) GroupUnregistration(outcome string) {
	if m == nil {
		return
	}
	m.groupUnregistrations.WithLabelValues(httputil.LabelOrUnknown(outcome)).Inc()
}

// CreatorActivation records creator activation outcomes.
func (m *Metrics) CreatorActivation(creatorID, result string) {
	if m == nil {
		return
	}
	m.creatorActivation.WithLabelValues(creatorID, httputil.LabelOrUnknown(result)).Inc()
}

// SubscriptionEnd records subscription-end workflow outcomes.
func (m *Metrics) SubscriptionEnd(result string) {
	if m == nil {
		return
	}
	m.subscriptionEnd.WithLabelValues(httputil.LabelOrUnknown(result)).Inc()
}

// ReconciliationRepair records reconciliation repair counts by type and outcome.
func (m *Metrics) ReconciliationRepair(repair, outcome string, count int) {
	if m == nil || count <= 0 {
		return
	}
	m.reconcileRepairs.WithLabelValues(httputil.LabelOrUnknown(repair), httputil.LabelOrUnknown(outcome)).Add(float64(count))
}

// ViewerOAuth records viewer OAuth completion results.
func (m *Metrics) ViewerOAuth(result string) {
	if m == nil {
		return
	}
	m.viewerOAuth.WithLabelValues(httputil.LabelOrUnknown(result)).Inc()
}

// CreatorOAuth records creator OAuth completion results.
func (m *Metrics) CreatorOAuth(creatorID, result string) {
	if m == nil {
		return
	}
	m.creatorOAuth.WithLabelValues(creatorID, httputil.LabelOrUnknown(result)).Inc()
}

// CreatorStatus records creator status workflow results.
func (m *Metrics) CreatorStatus(creatorID, result string) {
	if m == nil {
		return
	}
	m.creatorStatus.WithLabelValues(creatorID, httputil.LabelOrUnknown(result)).Inc()
}

// ViewerAccess records linked-viewer workflow results.
func (m *Metrics) ViewerAccess(result string) {
	if m == nil {
		return
	}
	m.viewerAccess.WithLabelValues(httputil.LabelOrUnknown(result)).Inc()
}

// ViewerJoinTargets records viewer join-target counts by kind.
func (m *Metrics) ViewerJoinTargets(kind string, count int) {
	if m == nil || count <= 0 {
		return
	}
	m.viewerJoinTargets.WithLabelValues(httputil.LabelOrUnknown(kind)).Add(float64(count))
}

// ViewerInviteLink records viewer invite-link creation attempts.
func (m *Metrics) ViewerInviteLink(result, reason string) {
	if m == nil {
		return
	}
	if httputil.LabelOrUnknown(result) == "ok" && strings.TrimSpace(reason) == "" {
		reason = viewerInviteReasonNone
	}
	m.viewerInviteLinks.WithLabelValues(httputil.LabelOrUnknown(result), httputil.LabelOrUnknown(reason)).Inc()
}

// TelegramCommand records a slash command invocation.
func (m *Metrics) TelegramCommand(command, chatType string) {
	if m == nil {
		return
	}
	m.telegramCommands.WithLabelValues(
		httputil.LabelOrUnknown(command),
		httputil.LabelOrUnknown(chatType),
	).Inc()
}

// TelegramCommandResponse records latency from command receipt to its first successful response.
func (m *Metrics) TelegramCommandResponse(command, chatType, result string, d time.Duration) {
	if m == nil {
		return
	}
	m.telegramCommandTime.WithLabelValues(
		httputil.LabelOrUnknown(command),
		httputil.LabelOrUnknown(chatType),
		httputil.LabelOrUnknown(result),
	).Observe(d.Seconds())
}

// TelegramCallback records a callback query invocation.
func (m *Metrics) TelegramCallback(domain, verb string) {
	if m == nil {
		return
	}
	m.telegramCallbacks.WithLabelValues(
		httputil.LabelOrUnknown(domain),
		httputil.LabelOrUnknown(verb),
	).Inc()
}

// TelegramCallbackResponse records callback handling latency.
func (m *Metrics) TelegramCallbackResponse(domain, verb, result string, d time.Duration) {
	if m == nil {
		return
	}
	m.telegramCallbackTime.WithLabelValues(
		httputil.LabelOrUnknown(domain),
		httputil.LabelOrUnknown(verb),
		httputil.LabelOrUnknown(result),
	).Observe(d.Seconds())
}

// TelegramAPIError records a Telegram API failure by method and normalized reason.
func (m *Metrics) TelegramAPIError(method, reason string) {
	if m == nil {
		return
	}
	m.telegramAPIErrors.WithLabelValues(
		httputil.LabelOrUnknown(method),
		httputil.LabelOrUnknown(reason),
	).Inc()
}

// TelegramKickAction records a Telegram kick action by reason and result.
func (m *Metrics) TelegramKickAction(reason, result string) {
	if m == nil {
		return
	}
	m.telegramKickActions.WithLabelValues(
		httputil.LabelOrUnknown(reason),
		httputil.LabelOrUnknown(result),
	).Inc()
}

// StartupPhase records the duration and result of a synchronous startup phase.
// It updates the histogram for long-term percentile analysis and a sticky gauge
// with the last observed value for point-in-time inspection.
func (m *Metrics) StartupPhase(phase, result string, d time.Duration) {
	if m == nil {
		return
	}
	phaseLabel := httputil.LabelOrUnknown(phase)
	resultLabel := httputil.LabelOrUnknown(result)
	m.startupPhaseDuration.WithLabelValues(phaseLabel, resultLabel).Observe(d.Seconds())
	m.startupPhaseLast.WithLabelValues(phaseLabel, resultLabel).Set(d.Seconds())
}

// StartupReady marks the process as ready and records total startup duration.
// Maintains a histogram (for distributions) and a sticky gauge + counter so
// dashboards remain informative between process starts.
func (m *Metrics) StartupReady(result string, total time.Duration, readyAt time.Time) {
	if m == nil {
		return
	}
	resultLabel := httputil.LabelOrUnknown(result)
	m.startupTotalDuration.WithLabelValues(resultLabel).Observe(total.Seconds())
	m.startupTotalLast.WithLabelValues(resultLabel).Set(total.Seconds())
	m.startupCount.WithLabelValues(resultLabel).Inc()
	if result == "ok" {
		m.startupReady.Set(1)
		m.startupReadyAt.Set(float64(readyAt.Unix()))
	}
}

// TelegramMTProtoBootstrap records MTProto bootstrap attempts by outcome.
func (m *Metrics) TelegramMTProtoBootstrap(outcome string) {
	if m == nil {
		return
	}
	m.telegramMTProtoBoot.WithLabelValues(httputil.LabelOrUnknown(outcome)).Inc()
}
