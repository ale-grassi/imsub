package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/clock"
)

const (
	// DefaultUnlinkedCreatorRetention is how long a creator with no linked
	// groups is kept before automatic cleanup.
	DefaultUnlinkedCreatorRetention = 30 * 24 * time.Hour
	// DefaultReconnectCreatorRetention is how long a creator stuck in
	// reconnect_required with linked groups is kept before automatic cleanup.
	DefaultReconnectCreatorRetention = 60 * 24 * time.Hour
)

type staleCreatorStore interface {
	ListCreators(ctx context.Context) ([]core.Creator, error)
	ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]core.ManagedGroup, error)
	OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error)
	UpdateCreatorLastReconnectNotice(ctx context.Context, creatorID string, at time.Time) error
}

type staleCreatorCleaner interface {
	DeleteCreatorData(ctx context.Context, ownerTelegramID int64) (deletedCount int, deletedNames []string, err error)
}

type staleCreatorNotifier interface {
	ResetCreatorMenuButton(ctx context.Context, telegramUserID int64)
	NotifyCreatorUnlinkedCleanedUp(ctx context.Context, creator core.Creator) error
	NotifyCreatorReconnectFinalWarning(ctx context.Context, creator core.Creator, groupNames []string, remainingDays int) error
	NotifyCreatorReconnectCleanedUp(ctx context.Context, creator core.Creator, groupNames []string) error
}

type staleCreatorsTask struct {
	store                 staleCreatorStore
	cleaner               staleCreatorCleaner
	notifier              staleCreatorNotifier
	onCreatorsChanged     func(ctx context.Context)
	logger                *slog.Logger
	now                   func() time.Time
	unlinkedAfter         time.Duration
	reconnectCleanupAfter time.Duration
	reconnectWarnAfter    time.Duration
	counts                *runCounts
}

// StaleCreatorsOptions configures the periodic stale-creator cleanup job.
type StaleCreatorsOptions struct {
	UnlinkedAfter         time.Duration
	ReconnectCleanupAfter time.Duration
	OnCreatorsChanged     func(ctx context.Context)
}

// NewStaleCreatorsTask builds the daily cleanup task that removes creators who
// never linked a group within the retention window and warns/cleans creators
// whose Twitch authorization stays disconnected beyond the reconnect window.
func NewStaleCreatorsTask(
	store staleCreatorStore,
	cleaner staleCreatorCleaner,
	notifier staleCreatorNotifier,
	logger *slog.Logger,
	opts StaleCreatorsOptions,
) Task {
	if logger == nil {
		logger = slog.Default()
	}
	warnAfter := time.Duration(0)
	if opts.ReconnectCleanupAfter > 0 {
		warnAfter = opts.ReconnectCleanupAfter / 2
	}
	return staleCreatorsTask{
		store:                 store,
		cleaner:               cleaner,
		notifier:              notifier,
		onCreatorsChanged:     opts.OnCreatorsChanged,
		logger:                logger,
		now:                   clock.Now,
		unlinkedAfter:         opts.UnlinkedAfter,
		reconnectCleanupAfter: opts.ReconnectCleanupAfter,
		reconnectWarnAfter:    warnAfter,
		counts:                newRunCounts(),
	}
}

func (t staleCreatorsTask) Name() string { return "cleanup_stale_creators" }

func (t staleCreatorsTask) Report() map[string]int { return t.counts.snapshot() }

func (t staleCreatorsTask) Classify(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, core.ErrPartialReconcile):
		return taskResultPartialFailure
	default:
		return taskResultFailed
	}
}

func (t staleCreatorsTask) Run(ctx context.Context) error {
	if t.store == nil || t.cleaner == nil {
		return nil
	}
	if t.unlinkedAfter <= 0 && t.reconnectCleanupAfter <= 0 {
		return nil
	}
	t.counts.reset()

	creators, err := t.store.ListCreators(ctx)
	if err != nil {
		return fmt.Errorf("list creators: %w", err)
	}
	now := t.now()
	deletedAny := false
	var partialErrs []error

	for _, creator := range creators {
		t.counts.inc("checked")
		if creator.OwnerTelegramID <= 0 {
			continue
		}
		groups, err := t.store.ListManagedGroupsByCreator(ctx, creator.ID)
		if err != nil {
			t.counts.inc("errors")
			partialErrs = append(partialErrs, fmt.Errorf("list managed groups for creator %s: %w", creator.ID, err))
			continue
		}

		if len(groups) == 0 {
			deleted, err := t.handleUnlinkedCreator(ctx, creator, now)
			if err != nil {
				t.counts.inc("errors")
				partialErrs = append(partialErrs, err)
				continue
			}
			if deleted {
				deletedAny = true
			}
			continue
		}

		if creator.AuthStatus == core.CreatorAuthReconnectRequired {
			deleted, err := t.handleReconnectRequiredCreator(ctx, creator, groups, now)
			if err != nil {
				t.counts.inc("errors")
				partialErrs = append(partialErrs, err)
				continue
			}
			if deleted {
				deletedAny = true
			}
		}
	}

	if deletedAny && t.onCreatorsChanged != nil {
		t.onCreatorsChanged(ctx)
	}
	if len(partialErrs) > 0 {
		return errors.Join(append([]error{core.ErrPartialReconcile}, partialErrs...)...)
	}
	return nil
}

func (t staleCreatorsTask) handleUnlinkedCreator(ctx context.Context, creator core.Creator, now time.Time) (bool, error) {
	if t.unlinkedAfter <= 0 {
		return false, nil
	}
	lastActivity := latestCreatorActivity(creator)
	if lastActivity.IsZero() || now.Sub(lastActivity) < t.unlinkedAfter {
		return false, nil
	}

	// Re-verify ownership and group-less state immediately before deletion so a
	// concurrent group link or multi-creator edge case cannot delete the wrong record.
	owned, hasOwned, err := t.store.OwnedCreatorForUser(ctx, creator.OwnerTelegramID)
	if err != nil {
		return false, fmt.Errorf("verify owned creator %s: %w", creator.ID, err)
	}
	if !hasOwned || owned.ID != creator.ID {
		return false, nil
	}
	recheckedGroups, err := t.store.ListManagedGroupsByCreator(ctx, creator.ID)
	if err != nil {
		return false, fmt.Errorf("recheck managed groups for creator %s: %w", creator.ID, err)
	}
	if len(recheckedGroups) > 0 {
		return false, nil
	}

	deletedCount, _, err := t.cleaner.DeleteCreatorData(ctx, creator.OwnerTelegramID)
	if err != nil {
		return false, fmt.Errorf("delete stale unlinked creator %s: %w", creator.ID, err)
	}
	if deletedCount == 0 {
		return false, nil
	}

	t.counts.inc("unlinked_deleted")
	t.logger.Info("cleaned up stale unlinked creator",
		"creator_id", creator.ID,
		"owner_telegram_id", creator.OwnerTelegramID,
		"inactive_days", int(now.Sub(lastActivity).Hours()/24),
	)
	if t.notifier != nil {
		t.notifier.ResetCreatorMenuButton(ctx, creator.OwnerTelegramID)
		if err := t.notifier.NotifyCreatorUnlinkedCleanedUp(ctx, creator); err != nil {
			t.logger.Warn("notify stale unlinked creator cleanup failed", "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "error", err)
		} else {
			t.counts.inc("notified")
		}
	}
	return true, nil
}

func (t staleCreatorsTask) handleReconnectRequiredCreator(ctx context.Context, creator core.Creator, groups []core.ManagedGroup, now time.Time) (bool, error) {
	if t.reconnectCleanupAfter <= 0 {
		return false, nil
	}
	brokenSince := creator.AuthStatusAt
	if brokenSince.IsZero() {
		brokenSince = creator.UpdatedAt
	}
	if brokenSince.IsZero() {
		return false, nil
	}
	brokenFor := now.Sub(brokenSince)
	groupNames := sortedManagedGroupNames(groups)

	if brokenFor >= t.reconnectCleanupAfter {
		owned, hasOwned, err := t.store.OwnedCreatorForUser(ctx, creator.OwnerTelegramID)
		if err != nil {
			return false, fmt.Errorf("verify reconnect-required creator %s: %w", creator.ID, err)
		}
		if !hasOwned || owned.ID != creator.ID || owned.AuthStatus != core.CreatorAuthReconnectRequired {
			return false, nil
		}
		deletedCount, _, err := t.cleaner.DeleteCreatorData(ctx, creator.OwnerTelegramID)
		if err != nil {
			return false, fmt.Errorf("delete stale reconnect-required creator %s: %w", creator.ID, err)
		}
		if deletedCount == 0 {
			return false, nil
		}

		t.counts.inc("reconnect_deleted")
		t.logger.Info("cleaned up long-disconnected creator",
			"creator_id", creator.ID,
			"owner_telegram_id", creator.OwnerTelegramID,
			"managed_groups", len(groups),
			"disconnected_days", int(brokenFor.Hours()/24),
		)
		if t.notifier != nil {
			t.notifier.ResetCreatorMenuButton(ctx, creator.OwnerTelegramID)
			if err := t.notifier.NotifyCreatorReconnectCleanedUp(ctx, creator, groupNames); err != nil {
				t.logger.Warn("notify reconnect-required creator cleanup failed", "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "error", err)
			} else {
				t.counts.inc("notified")
			}
		}
		return true, nil
	}

	if t.reconnectWarnAfter <= 0 || brokenFor < t.reconnectWarnAfter || t.notifier == nil {
		return false, nil
	}
	// Distinguish the initial day-0 disconnect notice from the midpoint final
	// warning so a creator receives exactly one final reminder before cleanup.
	warnMarker := brokenSince.Add(t.reconnectWarnAfter / 2)
	if !creator.LastNoticeAt.IsZero() && !creator.LastNoticeAt.Before(warnMarker) {
		return false, nil
	}
	remaining := t.reconnectCleanupAfter - brokenFor
	remainingDays := max(int(math.Ceil(remaining.Hours()/24)), 1)
	if err := t.notifier.NotifyCreatorReconnectFinalWarning(ctx, creator, groupNames, remainingDays); err != nil {
		t.logger.Warn("notify reconnect-required final warning failed", "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "error", err)
		return false, nil
	}
	if err := t.store.UpdateCreatorLastReconnectNotice(ctx, creator.ID, now); err != nil {
		return false, fmt.Errorf("update reconnect warning timestamp for creator %s: %w", creator.ID, err)
	}
	t.counts.inc("reconnect_warned")
	t.logger.Info("sent reconnect-required final warning",
		"creator_id", creator.ID,
		"owner_telegram_id", creator.OwnerTelegramID,
		"remaining_days", remainingDays,
	)
	return false, nil
}

func latestCreatorActivity(c core.Creator) time.Time {
	latest := c.UpdatedAt
	for _, ts := range []time.Time{c.LastSyncAt, c.LastBanSyncAt, c.AuthStatusAt} {
		if ts.After(latest) {
			latest = ts
		}
	}
	return latest
}

func sortedManagedGroupNames(groups []core.ManagedGroup) []string {
	names := make([]string, 0, len(groups))
	for _, group := range groups {
		if group.GroupName == "" {
			continue
		}
		names = append(names, group.GroupName)
	}
	slices.Sort(names)
	return slices.Compact(names)
}
