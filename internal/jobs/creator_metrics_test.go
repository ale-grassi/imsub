package jobs

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"imsub/internal/core"
)

type creatorMetricsStoreStub struct {
	listCreatorsFn        func(context.Context) ([]core.Creator, error)
	listManagedGroupsFn   func(context.Context, string) ([]core.ManagedGroup, error)
	subscriberCountFn     func(context.Context, string) (int64, error)
	blockedUserCountFn    func(context.Context, string) (int64, error)
	trackedGroupCountFn   func(context.Context, int64) (int, error)
	untrackedGroupCountFn func(context.Context, int64) (int, error)
}

func (s creatorMetricsStoreStub) ListCreators(ctx context.Context) ([]core.Creator, error) {
	return s.listCreatorsFn(ctx)
}

func (s creatorMetricsStoreStub) ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]core.ManagedGroup, error) {
	return s.listManagedGroupsFn(ctx, creatorID)
}

func (s creatorMetricsStoreStub) CreatorSubscriberCount(ctx context.Context, creatorID string) (int64, error) {
	return s.subscriberCountFn(ctx, creatorID)
}

func (s creatorMetricsStoreStub) CreatorBlockedUserCount(ctx context.Context, creatorID string) (int64, error) {
	return s.blockedUserCountFn(ctx, creatorID)
}

func (s creatorMetricsStoreStub) CountTrackedGroupMembers(ctx context.Context, chatID int64) (int, error) {
	return s.trackedGroupCountFn(ctx, chatID)
}

func (s creatorMetricsStoreStub) CountUntrackedGroupMembers(ctx context.Context, chatID int64) (int, error) {
	return s.untrackedGroupCountFn(ctx, chatID)
}

type creatorSnapshot struct {
	displayName string
	login       string
	managed     int
	byPolicy    map[string]int
	byLanguage  map[string]int
	grace       string
	banSync     bool
	lastBanSync time.Time
	subscribers int
	blocked     int
	tracked     int
	untracked   int
	reconnect   bool
}

type creatorMetricsSinkStub struct {
	resetCalls int
	snapshots  map[string]creatorSnapshot
}

func (s *creatorMetricsSinkStub) ResetCreatorSnapshotMetrics() {
	s.resetCalls++
	s.snapshots = map[string]creatorSnapshot{}
}

func (s *creatorMetricsSinkStub) snapshotFor(creatorID string) creatorSnapshot {
	if s.snapshots == nil {
		s.snapshots = map[string]creatorSnapshot{}
	}
	return s.snapshots[creatorID]
}

func (s *creatorMetricsSinkStub) store(creatorID string, snapshot creatorSnapshot) {
	if s.snapshots == nil {
		s.snapshots = map[string]creatorSnapshot{}
	}
	s.snapshots[creatorID] = snapshot
}

func (s *creatorMetricsSinkStub) CreatorInfo(creatorID, displayName, login string) {
	snap := s.snapshotFor(creatorID)
	snap.displayName = displayName
	snap.login = login
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorManagedGroups(creatorID string, count int) {
	snap := s.snapshotFor(creatorID)
	snap.managed = count
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorGroupPolicyCount(creatorID, policy string, count int) {
	snap := s.snapshotFor(creatorID)
	if snap.byPolicy == nil {
		snap.byPolicy = map[string]int{}
	}
	snap.byPolicy[policy] = count
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorGroupLanguageCount(creatorID, language string, count int) {
	snap := s.snapshotFor(creatorID)
	if snap.byLanguage == nil {
		snap.byLanguage = map[string]int{}
	}
	snap.byLanguage[language] = count
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorSubscriptionEndGrace(creatorID, grace string) {
	snap := s.snapshotFor(creatorID)
	snap.grace = grace
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorBanSyncEnabled(creatorID string, enabled bool) {
	snap := s.snapshotFor(creatorID)
	snap.banSync = enabled
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorLastBanSyncAt(creatorID string, at time.Time) {
	snap := s.snapshotFor(creatorID)
	snap.lastBanSync = at
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorSubscribers(creatorID string, count int) {
	snap := s.snapshotFor(creatorID)
	snap.subscribers = count
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorBlockedUsers(creatorID string, count int) {
	snap := s.snapshotFor(creatorID)
	snap.blocked = count
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorTrackedMembers(creatorID string, count int) {
	snap := s.snapshotFor(creatorID)
	snap.tracked = count
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorUntrackedMembers(creatorID string, count int) {
	snap := s.snapshotFor(creatorID)
	snap.untracked = count
	s.store(creatorID, snap)
}

func (s *creatorMetricsSinkStub) CreatorReconnectRequired(creatorID string, required bool) {
	snap := s.snapshotFor(creatorID)
	snap.reconnect = required
	s.store(creatorID, snap)
}

func TestCreatorMetricsTaskAggregatesCreators(t *testing.T) {
	t.Parallel()

	sink := &creatorMetricsSinkStub{}
	task := creatorMetricsTask{
		store: creatorMetricsStoreStub{
			listCreatorsFn: func(context.Context) ([]core.Creator, error) {
				return []core.Creator{
					{ID: "c1", TwitchDisplayName: "Alpha", TwitchLogin: "alpha", SubscriptionEndGrace: core.SubscriptionEndGrace48h, BlocklistSyncEnabled: true, LastBanSyncAt: time.Unix(1700000000, 0)},
					{ID: "c2", TwitchDisplayName: "Beta", TwitchLogin: "beta", AuthStatus: core.CreatorAuthReconnectRequired, SubscriptionEndGrace: core.SubscriptionEndGraceOff},
				}, nil
			},
			listManagedGroupsFn: func(_ context.Context, creatorID string) ([]core.ManagedGroup, error) {
				switch creatorID {
				case "c1":
					return []core.ManagedGroup{
						{ChatID: 101, CreatorID: "c1", Policy: core.GroupPolicyObserveWarn, Language: "en"},
						{ChatID: 102, CreatorID: "c1", Policy: core.GroupPolicyKick, Language: "it"},
					}, nil
				case "c2":
					return nil, nil
				default:
					return nil, nil
				}
			},
			subscriberCountFn: func(_ context.Context, creatorID string) (int64, error) {
				if creatorID == "c1" {
					return 11, nil
				}
				return 5, nil
			},
			blockedUserCountFn: func(_ context.Context, creatorID string) (int64, error) {
				if creatorID == "c1" {
					return 2, nil
				}
				return 0, nil
			},
			trackedGroupCountFn: func(_ context.Context, chatID int64) (int, error) {
				if chatID == 101 {
					return 3, nil
				}
				return 4, nil
			},
			untrackedGroupCountFn: func(_ context.Context, chatID int64) (int, error) {
				if chatID == 101 {
					return 1, nil
				}
				return 2, nil
			},
		},
		sink:   sink,
		logger: slog.New(slog.DiscardHandler),
	}

	if err := task.Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if sink.resetCalls != 1 {
		t.Fatalf("ResetCreatorSnapshotMetrics() calls = %d, want 1", sink.resetCalls)
	}

	gotC1 := sink.snapshots["c1"]
	if gotC1.displayName != "Alpha" || gotC1.login != "alpha" || gotC1.managed != 2 || gotC1.subscribers != 11 || gotC1.blocked != 2 || gotC1.tracked != 7 || gotC1.untracked != 3 || gotC1.reconnect {
		t.Fatalf("c1 snapshot = %+v", gotC1)
	}
	if gotC1.byPolicy[string(core.GroupPolicyObserveWarn)] != 1 || gotC1.byPolicy[string(core.GroupPolicyKick)] != 1 {
		t.Fatalf("c1 policy counts = %+v", gotC1.byPolicy)
	}
	if gotC1.byLanguage["en"] != 1 || gotC1.byLanguage["it"] != 1 {
		t.Fatalf("c1 language counts = %+v", gotC1.byLanguage)
	}
	if gotC1.grace != string(core.SubscriptionEndGrace48h) || !gotC1.banSync || gotC1.lastBanSync.IsZero() {
		t.Fatalf("c1 creator settings = %+v", gotC1)
	}

	gotC2 := sink.snapshots["c2"]
	if gotC2.displayName != "Beta" || gotC2.login != "beta" || gotC2.managed != 0 || gotC2.subscribers != 5 || gotC2.blocked != 0 || gotC2.tracked != 0 || gotC2.untracked != 0 || !gotC2.reconnect {
		t.Fatalf("c2 snapshot = %+v", gotC2)
	}
}

func TestCreatorMetricsTaskContinuesOnCreatorError(t *testing.T) {
	t.Parallel()

	sink := &creatorMetricsSinkStub{}
	task := creatorMetricsTask{
		store: creatorMetricsStoreStub{
			listCreatorsFn: func(context.Context) ([]core.Creator, error) {
				return []core.Creator{
					{ID: "bad", TwitchDisplayName: "Bad", TwitchLogin: "bad"},
					{ID: "good", TwitchDisplayName: "Good", TwitchLogin: "good"},
				}, nil
			},
			listManagedGroupsFn: func(_ context.Context, creatorID string) ([]core.ManagedGroup, error) {
				if creatorID == "bad" {
					return nil, errors.New("boom")
				}
				return []core.ManagedGroup{{ChatID: 201, CreatorID: "good", Policy: core.GroupPolicyObserve, Language: "en"}}, nil
			},
			subscriberCountFn:     func(context.Context, string) (int64, error) { return 2, nil },
			blockedUserCountFn:    func(context.Context, string) (int64, error) { return 1, nil },
			trackedGroupCountFn:   func(context.Context, int64) (int, error) { return 3, nil },
			untrackedGroupCountFn: func(context.Context, int64) (int, error) { return 4, nil },
		},
		sink:   sink,
		logger: slog.New(slog.DiscardHandler),
	}

	err := task.Run(t.Context())
	if !errors.Is(err, core.ErrPartialReconcile) {
		t.Fatalf("Run() error = %v, want ErrPartialReconcile", err)
	}
	if got := task.Classify(err); got != "partial_failure" {
		t.Fatalf("Classify() = %q, want partial_failure", got)
	}
	if _, ok := sink.snapshots["bad"]; !ok {
		t.Fatalf("expected info snapshot for bad creator")
	}
	if got := sink.snapshots["good"]; got.managed != 1 || got.tracked != 3 || got.untracked != 4 {
		t.Fatalf("good snapshot = %+v", got)
	}
	if got := sink.snapshots["good"]; got.byPolicy[string(core.GroupPolicyObserve)] != 1 || got.byLanguage["en"] != 1 {
		t.Fatalf("good settings snapshot = %+v", got)
	}
}

func TestCreatorMetricsTaskPreservesPreviousGaugesAndResetsAfterReads(t *testing.T) {
	t.Parallel()

	failBad := false
	sink := &creatorMetricsSinkStub{}
	resetSeenDuringRead := false
	taskIface := NewCreatorMetricsTask(
		creatorMetricsStoreStub{
			listCreatorsFn: func(context.Context) ([]core.Creator, error) {
				return []core.Creator{
					{ID: "c1", TwitchDisplayName: "One", TwitchLogin: "one"},
					{ID: "c2", TwitchDisplayName: "Two", TwitchLogin: "two"},
				}, nil
			},
			listManagedGroupsFn: func(_ context.Context, creatorID string) ([]core.ManagedGroup, error) {
				if sink.resetCalls > 0 && !failBad {
					resetSeenDuringRead = true
				}
				if failBad && creatorID == "c1" {
					return nil, errors.New("transient redis timeout")
				}
				return []core.ManagedGroup{{ChatID: 101, CreatorID: creatorID, Policy: core.GroupPolicyKick, Language: "en"}}, nil
			},
			subscriberCountFn:     func(context.Context, string) (int64, error) { return 9, nil },
			blockedUserCountFn:    func(context.Context, string) (int64, error) { return 0, nil },
			trackedGroupCountFn:   func(context.Context, int64) (int, error) { return 4, nil },
			untrackedGroupCountFn: func(context.Context, int64) (int, error) { return 1, nil },
		},
		sink,
		slog.New(slog.DiscardHandler),
	)

	if err := taskIface.Run(t.Context()); err != nil {
		t.Fatalf("first Run() error = %v", err)
	}
	if resetSeenDuringRead {
		t.Fatal("ResetCreatorSnapshotMetrics() was called before Redis reads finished")
	}
	if got := sink.snapshots["c1"]; got.subscribers != 9 || got.tracked != 4 || got.managed != 1 {
		t.Fatalf("initial c1 snapshot = %+v", got)
	}

	// Second run fails on c1: must report partial_failure while preserving c1's gauges.
	failBad = true
	err := taskIface.Run(t.Context())
	if !errors.Is(err, core.ErrPartialReconcile) {
		t.Fatalf("second Run() error = %v, want ErrPartialReconcile", err)
	}
	if got := taskIface.Classify(err); got != "partial_failure" {
		t.Fatalf("Classify() = %q, want partial_failure", got)
	}
	if got := sink.snapshots["c1"]; got.subscribers != 9 || got.tracked != 4 || got.managed != 1 {
		t.Fatalf("c1 snapshot after transient error = %+v, want preserved previous gauges", got)
	}
	if got := sink.snapshots["c2"]; got.subscribers != 9 || got.tracked != 4 || got.managed != 1 {
		t.Fatalf("c2 snapshot after c1 error = %+v", got)
	}
}

func TestCreatorMetricsTaskSkipsBlockedUserCountWhenSyncDisabled(t *testing.T) {
	t.Parallel()

	var blockedCountCreators []string
	sink := &creatorMetricsSinkStub{}
	task := creatorMetricsTask{
		store: creatorMetricsStoreStub{
			listCreatorsFn: func(context.Context) ([]core.Creator, error) {
				return []core.Creator{
					{ID: "c-on", BlocklistSyncEnabled: true},
					{ID: "c-off", BlocklistSyncEnabled: false},
				}, nil
			},
			listManagedGroupsFn: func(context.Context, string) ([]core.ManagedGroup, error) { return nil, nil },
			subscriberCountFn:   func(context.Context, string) (int64, error) { return 3, nil },
			blockedUserCountFn: func(_ context.Context, creatorID string) (int64, error) {
				blockedCountCreators = append(blockedCountCreators, creatorID)
				return 5, nil
			},
			trackedGroupCountFn:   func(context.Context, int64) (int, error) { return 0, nil },
			untrackedGroupCountFn: func(context.Context, int64) (int, error) { return 0, nil },
		},
		sink:   sink,
		logger: slog.New(slog.DiscardHandler),
	}

	if err := task.Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(blockedCountCreators) != 1 || blockedCountCreators[0] != "c-on" {
		t.Fatalf("CreatorBlockedUserCount called for %v, want [c-on] only", blockedCountCreators)
	}
	if sink.snapshots["c-on"].blocked != 5 || sink.snapshots["c-off"].blocked != 0 {
		t.Fatalf("blocked counts = (on=%d, off=%d), want (5, 0)", sink.snapshots["c-on"].blocked, sink.snapshots["c-off"].blocked)
	}
}
