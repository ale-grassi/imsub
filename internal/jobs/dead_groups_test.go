package jobs

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"

	"imsub/internal/core"
)

type fakeDeadGroupStore struct {
	groups        []core.ManagedGroup
	creators      map[string]core.Creator
	deletedDirect []int64
}

func (f *fakeDeadGroupStore) ListManagedGroups(_ context.Context) ([]core.ManagedGroup, error) {
	return slices.Clone(f.groups), nil
}

func (f *fakeDeadGroupStore) Creator(_ context.Context, creatorID string) (core.Creator, bool, error) {
	c, ok := f.creators[creatorID]
	return c, ok, nil
}

func (f *fakeDeadGroupStore) DeleteManagedGroup(_ context.Context, chatID int64) error {
	f.deletedDirect = append(f.deletedDirect, chatID)
	return nil
}

type fakeDeadGroupInspector struct {
	presence map[int64]core.GroupPresence
	errByID  map[int64]error
}

func (f *fakeDeadGroupInspector) InspectBotGroupPresence(_ context.Context, groupChatID int64) (core.GroupPresence, error) {
	if err := f.errByID[groupChatID]; err != nil {
		return core.GroupPresenceUnknown, err
	}
	if p, ok := f.presence[groupChatID]; ok {
		return p, nil
	}
	return core.GroupPresenceAlive, nil
}

type fakeDeadGroupUnregistrar struct {
	calls  []int64
	groups map[int64]core.ManagedGroup
}

func (f *fakeDeadGroupUnregistrar) UnregisterDeadGroup(_ context.Context, _ int64, groupChatID int64) (core.ManagedGroup, bool, error) {
	f.calls = append(f.calls, groupChatID)
	return f.groups[groupChatID], true, nil
}

type fakeDeadGroupEventSubCleaner struct {
	cleanedCreators []string
}

func (f *fakeDeadGroupEventSubCleaner) DeleteEventSubsForCreator(_ context.Context, creatorID string) error {
	f.cleanedCreators = append(f.cleanedCreators, creatorID)
	return nil
}

type fakeDeadGroupNotifier struct {
	notifiedChats []int64
}

func (f *fakeDeadGroupNotifier) NotifyGroupAutoUnregistered(_ context.Context, _ core.Creator, group core.ManagedGroup) {
	f.notifiedChats = append(f.notifiedChats, group.ChatID)
}

func TestDeadGroupsTaskRemovesOnlyDefinitivelyDeadGroups(t *testing.T) {
	t.Parallel()

	gAlive := core.ManagedGroup{ChatID: -1001, CreatorID: "c1", GroupName: "Alive"}
	gTransient := core.ManagedGroup{ChatID: -1002, CreatorID: "c1", GroupName: "Transient"}
	gDeadOwned := core.ManagedGroup{ChatID: -1003, CreatorID: "c1", GroupName: "DeadOwned"}
	gDeadOrphan := core.ManagedGroup{ChatID: -1004, CreatorID: "c-missing", GroupName: "DeadOrphan"}

	store := &fakeDeadGroupStore{
		groups: []core.ManagedGroup{gAlive, gTransient, gDeadOwned, gDeadOrphan},
		creators: map[string]core.Creator{
			"c1": {ID: "c1", OwnerTelegramID: 55},
		},
	}
	inspector := &fakeDeadGroupInspector{
		presence: map[int64]core.GroupPresence{
			-1001: core.GroupPresenceAlive,
			-1003: core.GroupPresenceDead,
			-1004: core.GroupPresenceDead,
		},
		errByID: map[int64]error{
			-1002: errors.New("telegram 502"),
		},
	}
	unregistrar := &fakeDeadGroupUnregistrar{
		groups: map[int64]core.ManagedGroup{-1003: gDeadOwned},
	}
	esCleaner := &fakeDeadGroupEventSubCleaner{}
	notifier := &fakeDeadGroupNotifier{}

	task := NewDeadGroupsTask(store, inspector, unregistrar, esCleaner, notifier, slog.New(slog.DiscardHandler))
	err := task.Run(t.Context())
	if !errors.Is(err, core.ErrPartialReconcile) {
		t.Fatalf("Run() error = %v, want ErrPartialReconcile due to transient -1002", err)
	}
	if task.Classify(err) != taskResultPartialFailure {
		t.Fatalf("Classify() = %q, want %q", task.Classify(err), taskResultPartialFailure)
	}
	if !slices.Equal(unregistrar.calls, []int64{-1003}) {
		t.Fatalf("unregistrar calls = %v, want [-1003]", unregistrar.calls)
	}
	if !slices.Equal(notifier.notifiedChats, []int64{-1003}) {
		t.Fatalf("notifiedChats = %v, want [-1003]", notifier.notifiedChats)
	}
	if !slices.Equal(store.deletedDirect, []int64{-1004}) {
		t.Fatalf("deletedDirect = %v, want [-1004]", store.deletedDirect)
	}
	if !slices.Equal(esCleaner.cleanedCreators, []string{"c-missing"}) {
		t.Fatalf("cleanedCreators = %v, want [c-missing]", esCleaner.cleanedCreators)
	}

	reporter, ok := task.(interface{ Report() map[string]int })
	if !ok {
		t.Fatalf("task does not implement Report()")
	}
	report := reporter.Report()
	if report["checked"] != 4 || report["removed"] != 1 || report["orphaned_removed"] != 1 || report["errors"] != 1 {
		t.Fatalf("report = %+v", report)
	}
}
