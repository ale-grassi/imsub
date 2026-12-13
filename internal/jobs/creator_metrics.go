package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"imsub/internal/core"
)

type creatorMetricsStore interface {
	ListCreators(ctx context.Context) ([]core.Creator, error)
	ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]core.ManagedGroup, error)
	CreatorSubscriberCount(ctx context.Context, creatorID string) (int64, error)
	CreatorBlockedUserCount(ctx context.Context, creatorID string) (int64, error)
	CountTrackedGroupMembers(ctx context.Context, chatID int64) (int, error)
	CountUntrackedGroupMembers(ctx context.Context, chatID int64) (int, error)
}

type creatorMetricsSink interface {
	ResetCreatorSnapshotMetrics()
	CreatorInfo(creatorID, displayName, login string)
	CreatorManagedGroups(creatorID string, count int)
	CreatorGroupPolicyCount(creatorID, policy string, count int)
	CreatorGroupLanguageCount(creatorID, language string, count int)
	CreatorSubscriptionEndGrace(creatorID, grace string)
	CreatorBanSyncEnabled(creatorID string, enabled bool)
	CreatorLastBanSyncAt(creatorID string, at time.Time)
	CreatorSubscribers(creatorID string, count int)
	CreatorBlockedUsers(creatorID string, count int)
	CreatorTrackedMembers(creatorID string, count int)
	CreatorUntrackedMembers(creatorID string, count int)
	CreatorReconnectRequired(creatorID string, required bool)
}

type creatorMetricsRow struct {
	creator          core.Creator
	hasSummary       bool
	managedGroups    int
	policyCounts     map[string]int
	languageCounts   map[string]int
	subscribers      int
	blockedUsers     int
	hasMemberCounts  bool
	trackedMembers   int
	untrackedMembers int
}

type creatorMetricsState struct {
	mu   sync.Mutex
	prev map[string]creatorMetricsRow
}

type creatorMetricsTask struct {
	store  creatorMetricsStore
	sink   creatorMetricsSink
	logger *slog.Logger
	state  *creatorMetricsState
}

// NewCreatorMetricsTask builds the periodic creator metrics snapshot task.
func NewCreatorMetricsTask(store creatorMetricsStore, sink creatorMetricsSink, logger *slog.Logger) Task {
	if logger == nil {
		logger = slog.Default()
	}
	return creatorMetricsTask{
		store:  store,
		sink:   sink,
		logger: logger,
		state:  &creatorMetricsState{prev: make(map[string]creatorMetricsRow)},
	}
}

func (t creatorMetricsTask) Name() string { return "creator_metrics_snapshot" }

func (t creatorMetricsTask) Run(ctx context.Context) error {
	if t.store == nil || t.sink == nil {
		return nil
	}

	creators, err := t.store.ListCreators(ctx)
	if err != nil {
		return fmt.Errorf("list creators: %w", err)
	}

	prevRows := t.snapshotPrevRows()
	rows := make([]creatorMetricsRow, 0, len(creators))
	nextPrev := make(map[string]creatorMetricsRow, len(creators))
	var partialErrs []error

	for _, creator := range creators {
		row, rowErr := t.collectCreatorRow(ctx, creator, prevRows[creator.ID])
		if rowErr != nil {
			partialErrs = append(partialErrs, rowErr)
		}
		rows = append(rows, row)
		nextPrev[creator.ID] = row
	}

	t.storePrevRows(nextPrev)

	// Reset and repopulate all creator gauges in one tight in-memory pass after
	// every Redis read finishes so Prometheus scrapes never observe an empty or
	// half-populated snapshot window.
	t.sink.ResetCreatorSnapshotMetrics()
	for _, row := range rows {
		t.publishCreatorRow(row)
	}

	if len(partialErrs) > 0 {
		return errors.Join(append([]error{core.ErrPartialReconcile}, partialErrs...)...)
	}
	return nil
}

func (t creatorMetricsTask) collectCreatorRow(ctx context.Context, creator core.Creator, prev creatorMetricsRow) (creatorMetricsRow, error) {
	row := creatorMetricsRow{
		creator:          creator,
		hasSummary:       prev.hasSummary,
		managedGroups:    prev.managedGroups,
		policyCounts:     maps.Clone(prev.policyCounts),
		languageCounts:   maps.Clone(prev.languageCounts),
		subscribers:      prev.subscribers,
		blockedUsers:     prev.blockedUsers,
		hasMemberCounts:  prev.hasMemberCounts,
		trackedMembers:   prev.trackedMembers,
		untrackedMembers: prev.untrackedMembers,
	}

	groups, err := t.store.ListManagedGroupsByCreator(ctx, creator.ID)
	if err != nil {
		t.logger.Warn("creator metrics list managed groups failed", "creator_id", creator.ID, "error", err)
		return row, fmt.Errorf("list managed groups for %s: %w", creator.ID, err)
	}

	subscribers, err := t.store.CreatorSubscriberCount(ctx, creator.ID)
	if err != nil {
		t.logger.Warn("creator metrics subscriber count failed", "creator_id", creator.ID, "error", err)
		return row, fmt.Errorf("subscriber count for %s: %w", creator.ID, err)
	}

	var blockedUsers int64
	if creator.BlocklistSyncEnabled {
		blockedUsers, err = t.store.CreatorBlockedUserCount(ctx, creator.ID)
		if err != nil {
			t.logger.Warn("creator metrics blocked-user count failed", "creator_id", creator.ID, "error", err)
			return row, fmt.Errorf("blocked-user count for %s: %w", creator.ID, err)
		}
	}

	policyCounts := make(map[string]int, len(groups))
	languageCounts := make(map[string]int, len(groups))
	for _, group := range groups {
		policyCounts[string(group.Policy)]++
		languageCounts[group.Language]++
	}
	row.hasSummary = true
	row.managedGroups = len(groups)
	row.policyCounts = policyCounts
	row.languageCounts = languageCounts
	row.subscribers = int(subscribers)
	row.blockedUsers = int(blockedUsers)

	trackedMembers := 0
	untrackedMembers := 0
	for _, group := range groups {
		trackedCount, err := t.store.CountTrackedGroupMembers(ctx, group.ChatID)
		if err != nil {
			t.logger.Warn("creator metrics tracked-member count failed", "creator_id", creator.ID, "chat_id", group.ChatID, "error", err)
			return row, fmt.Errorf("tracked-member count for %s chat %d: %w", creator.ID, group.ChatID, err)
		}
		untrackedCount, err := t.store.CountUntrackedGroupMembers(ctx, group.ChatID)
		if err != nil {
			t.logger.Warn("creator metrics untracked-member count failed", "creator_id", creator.ID, "chat_id", group.ChatID, "error", err)
			return row, fmt.Errorf("untracked-member count for %s chat %d: %w", creator.ID, group.ChatID, err)
		}
		trackedMembers += trackedCount
		untrackedMembers += untrackedCount
	}

	row.hasMemberCounts = true
	row.trackedMembers = trackedMembers
	row.untrackedMembers = untrackedMembers
	return row, nil
}

func (t creatorMetricsTask) publishCreatorRow(row creatorMetricsRow) {
	creator := row.creator
	t.sink.CreatorInfo(creator.ID, creator.TwitchDisplayName, creator.TwitchLogin)
	t.sink.CreatorSubscriptionEndGrace(creator.ID, string(creator.SubscriptionEndGrace))
	t.sink.CreatorBanSyncEnabled(creator.ID, creator.BlocklistSyncEnabled)
	t.sink.CreatorLastBanSyncAt(creator.ID, creator.LastBanSyncAt)
	t.sink.CreatorReconnectRequired(creator.ID, creator.AuthStatus == core.CreatorAuthReconnectRequired)

	if row.hasSummary {
		t.sink.CreatorManagedGroups(creator.ID, row.managedGroups)
		for policy, count := range row.policyCounts {
			t.sink.CreatorGroupPolicyCount(creator.ID, policy, count)
		}
		for language, count := range row.languageCounts {
			t.sink.CreatorGroupLanguageCount(creator.ID, language, count)
		}
		t.sink.CreatorSubscribers(creator.ID, row.subscribers)
		t.sink.CreatorBlockedUsers(creator.ID, row.blockedUsers)
	}
	if row.hasMemberCounts {
		t.sink.CreatorTrackedMembers(creator.ID, row.trackedMembers)
		t.sink.CreatorUntrackedMembers(creator.ID, row.untrackedMembers)
	}
}

func (t creatorMetricsTask) snapshotPrevRows() map[string]creatorMetricsRow {
	if t.state == nil {
		return nil
	}
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	return maps.Clone(t.state.prev)
}

func (t creatorMetricsTask) storePrevRows(rows map[string]creatorMetricsRow) {
	if t.state == nil {
		return
	}
	t.state.mu.Lock()
	defer t.state.mu.Unlock()
	t.state.prev = rows
}

func (t creatorMetricsTask) Classify(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, core.ErrPartialReconcile):
		return taskResultPartialFailure
	default:
		return taskResultFailed
	}
}
