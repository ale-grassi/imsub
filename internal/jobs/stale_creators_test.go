package jobs

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"imsub/internal/core"
)

type fakeStaleCreatorStore struct {
	creators     []core.Creator
	groupsByID   map[string][]core.ManagedGroup
	ownedByOwner map[int64]core.Creator
	noticeUpdate map[string]time.Time
	listErr      error
}

func (f *fakeStaleCreatorStore) ListCreators(_ context.Context) ([]core.Creator, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return slices.Clone(f.creators), nil
}

func (f *fakeStaleCreatorStore) ListManagedGroupsByCreator(_ context.Context, creatorID string) ([]core.ManagedGroup, error) {
	return slices.Clone(f.groupsByID[creatorID]), nil
}

func (f *fakeStaleCreatorStore) OwnedCreatorForUser(_ context.Context, ownerTelegramID int64) (core.Creator, bool, error) {
	c, ok := f.ownedByOwner[ownerTelegramID]
	return c, ok, nil
}

func (f *fakeStaleCreatorStore) UpdateCreatorLastReconnectNotice(_ context.Context, creatorID string, at time.Time) error {
	if f.noticeUpdate == nil {
		f.noticeUpdate = make(map[string]time.Time)
	}
	f.noticeUpdate[creatorID] = at
	return nil
}

type fakeStaleCreatorCleaner struct {
	deletedOwners []int64
	errByOwner    map[int64]error
}

func (f *fakeStaleCreatorCleaner) DeleteCreatorData(_ context.Context, ownerTelegramID int64) (int, []string, error) {
	if err := f.errByOwner[ownerTelegramID]; err != nil {
		return 0, nil, err
	}
	f.deletedOwners = append(f.deletedOwners, ownerTelegramID)
	return 1, []string{"creator"}, nil
}

type fakeStaleCreatorNotifier struct {
	menuResets         []int64
	unlinkedNotified   []string
	reconnectWarned    map[string]int
	reconnectCleanedUp map[string][]string
}

func (f *fakeStaleCreatorNotifier) ResetCreatorMenuButton(_ context.Context, telegramUserID int64) {
	f.menuResets = append(f.menuResets, telegramUserID)
}

func (f *fakeStaleCreatorNotifier) NotifyCreatorUnlinkedCleanedUp(_ context.Context, creator core.Creator) error {
	f.unlinkedNotified = append(f.unlinkedNotified, creator.ID)
	return nil
}

func (f *fakeStaleCreatorNotifier) NotifyCreatorReconnectFinalWarning(_ context.Context, creator core.Creator, _ []string, remainingDays int) error {
	if f.reconnectWarned == nil {
		f.reconnectWarned = make(map[string]int)
	}
	f.reconnectWarned[creator.ID] = remainingDays
	return nil
}

func (f *fakeStaleCreatorNotifier) NotifyCreatorReconnectCleanedUp(_ context.Context, creator core.Creator, groupNames []string) error {
	if f.reconnectCleanedUp == nil {
		f.reconnectCleanedUp = make(map[string][]string)
	}
	f.reconnectCleanedUp[creator.ID] = append([]string(nil), groupNames...)
	return nil
}

func TestStaleCreatorsTaskUnlinkedAndReconnectLifecycle(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	cOldUnlinked := core.Creator{
		ID: "c-old-unlinked", OwnerTelegramID: 101,
		UpdatedAt: now.Add(-31 * 24 * time.Hour),
	}
	cRecentUnlinked := core.Creator{
		ID: "c-recent-unlinked", OwnerTelegramID: 102,
		UpdatedAt: now.Add(-10 * 24 * time.Hour),
	}
	cRecentSyncUnlinked := core.Creator{
		ID: "c-recent-sync", OwnerTelegramID: 103,
		UpdatedAt:  now.Add(-45 * 24 * time.Hour),
		LastSyncAt: now.Add(-5 * 24 * time.Hour),
	}
	cHealthyLinked := core.Creator{
		ID: "c-healthy", OwnerTelegramID: 104,
		UpdatedAt:  now.Add(-90 * 24 * time.Hour),
		AuthStatus: core.CreatorAuthHealthy,
	}
	cReconnectDay10 := core.Creator{
		ID: "c-rec-10d", OwnerTelegramID: 105,
		AuthStatus:   core.CreatorAuthReconnectRequired,
		AuthStatusAt: now.Add(-10 * 24 * time.Hour),
		LastNoticeAt: now.Add(-10 * 24 * time.Hour),
	}
	cReconnectDay31 := core.Creator{
		ID: "c-rec-31d", OwnerTelegramID: 106,
		AuthStatus:   core.CreatorAuthReconnectRequired,
		AuthStatusAt: now.Add(-31 * 24 * time.Hour),
		LastNoticeAt: now.Add(-31 * 24 * time.Hour), // initial day-0 notice only
	}
	cReconnectDay35Warned := core.Creator{
		ID: "c-rec-35d-warned", OwnerTelegramID: 107,
		AuthStatus:   core.CreatorAuthReconnectRequired,
		AuthStatusAt: now.Add(-35 * 24 * time.Hour),
		LastNoticeAt: now.Add(-4 * 24 * time.Hour), // already warned at day 31
	}
	cReconnectDay61 := core.Creator{
		ID: "c-rec-61d", OwnerTelegramID: 108,
		AuthStatus:   core.CreatorAuthReconnectRequired,
		AuthStatusAt: now.Add(-61 * 24 * time.Hour),
		LastNoticeAt: now.Add(-30 * 24 * time.Hour),
	}

	allCreators := []core.Creator{
		cOldUnlinked, cRecentUnlinked, cRecentSyncUnlinked, cHealthyLinked,
		cReconnectDay10, cReconnectDay31, cReconnectDay35Warned, cReconnectDay61,
	}
	owned := make(map[int64]core.Creator, len(allCreators))
	for _, c := range allCreators {
		owned[c.OwnerTelegramID] = c
	}

	store := &fakeStaleCreatorStore{
		creators:     allCreators,
		ownedByOwner: owned,
		groupsByID: map[string][]core.ManagedGroup{
			"c-healthy":        {{ChatID: -1001, CreatorID: "c-healthy", GroupName: "Healthy"}},
			"c-rec-10d":        {{ChatID: -1002, CreatorID: "c-rec-10d", GroupName: "G10"}},
			"c-rec-31d":        {{ChatID: -1003, CreatorID: "c-rec-31d", GroupName: "G31"}},
			"c-rec-35d-warned": {{ChatID: -1004, CreatorID: "c-rec-35d-warned", GroupName: "G35"}},
			"c-rec-61d": {
				{ChatID: -1005, CreatorID: "c-rec-61d", GroupName: "Beta"},
				{ChatID: -1006, CreatorID: "c-rec-61d", GroupName: "Alpha"},
			},
		},
	}
	cleaner := &fakeStaleCreatorCleaner{}
	notifier := &fakeStaleCreatorNotifier{}
	changedCalls := 0

	taskIface := NewStaleCreatorsTask(store, cleaner, notifier, slog.New(slog.DiscardHandler), StaleCreatorsOptions{
		UnlinkedAfter:         30 * 24 * time.Hour,
		ReconnectCleanupAfter: 60 * 24 * time.Hour,
		OnCreatorsChanged:     func(context.Context) { changedCalls++ },
	})
	task, ok := taskIface.(staleCreatorsTask)
	if !ok {
		t.Fatalf("unexpected task type %T", taskIface)
	}
	task.now = func() time.Time { return now }

	if err := task.Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if !slices.Equal(cleaner.deletedOwners, []int64{101, 108}) {
		t.Fatalf("deletedOwners = %v, want [101 108]", cleaner.deletedOwners)
	}
	if !slices.Equal(notifier.menuResets, []int64{101, 108}) {
		t.Fatalf("menuResets = %v, want [101 108]", notifier.menuResets)
	}
	if !slices.Equal(notifier.unlinkedNotified, []string{"c-old-unlinked"}) {
		t.Fatalf("unlinkedNotified = %v, want [c-old-unlinked]", notifier.unlinkedNotified)
	}
	if got := notifier.reconnectWarned["c-rec-31d"]; got != 29 {
		t.Fatalf("reconnectWarned[c-rec-31d] = %d, want 29", got)
	}
	if len(notifier.reconnectWarned) != 1 {
		t.Fatalf("reconnectWarned = %v, want only c-rec-31d", notifier.reconnectWarned)
	}
	if !store.noticeUpdate["c-rec-31d"].Equal(now) {
		t.Fatalf("noticeUpdate[c-rec-31d] = %v, want %v", store.noticeUpdate["c-rec-31d"], now)
	}
	if !slices.Equal(notifier.reconnectCleanedUp["c-rec-61d"], []string{"Alpha", "Beta"}) {
		t.Fatalf("reconnectCleanedUp[c-rec-61d] = %v, want [Alpha Beta]", notifier.reconnectCleanedUp["c-rec-61d"])
	}
	if changedCalls != 1 {
		t.Fatalf("OnCreatorsChanged calls = %d, want 1", changedCalls)
	}

	report := task.Report()
	if report["unlinked_deleted"] != 1 || report["reconnect_deleted"] != 1 || report["reconnect_warned"] != 1 || report["notified"] != 2 {
		t.Fatalf("report = %+v", report)
	}
}

func TestStaleCreatorsTaskSkipsOwnershipMismatchAndReportsPartialError(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	store := &fakeStaleCreatorStore{
		creators: []core.Creator{
			{ID: "c-mismatch", OwnerTelegramID: 201, UpdatedAt: now.Add(-40 * 24 * time.Hour)},
			{ID: "c-fail", OwnerTelegramID: 202, UpdatedAt: now.Add(-40 * 24 * time.Hour)},
		},
		ownedByOwner: map[int64]core.Creator{
			201: {ID: "c-different", OwnerTelegramID: 201},
			202: {ID: "c-fail", OwnerTelegramID: 202},
		},
	}
	cleaner := &fakeStaleCreatorCleaner{
		errByOwner: map[int64]error{202: errors.New("redis down")},
	}
	taskIface := NewStaleCreatorsTask(store, cleaner, nil, slog.New(slog.DiscardHandler), StaleCreatorsOptions{
		UnlinkedAfter: 30 * 24 * time.Hour,
	})
	task, ok := taskIface.(staleCreatorsTask)
	if !ok {
		t.Fatalf("unexpected task type %T", taskIface)
	}
	task.now = func() time.Time { return now }

	err := task.Run(t.Context())
	if !errors.Is(err, core.ErrPartialReconcile) {
		t.Fatalf("Run() error = %v, want ErrPartialReconcile", err)
	}
	if task.Classify(err) != taskResultPartialFailure {
		t.Fatalf("Classify() = %q, want %q", task.Classify(err), taskResultPartialFailure)
	}
	if len(cleaner.deletedOwners) != 0 {
		t.Fatalf("deletedOwners = %v, want empty", cleaner.deletedOwners)
	}
}
