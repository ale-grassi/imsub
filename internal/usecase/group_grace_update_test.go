package usecase

import (
	"context"
	"slices"
	"testing"

	"imsub/internal/core"
	"imsub/internal/events"
)

type groupGraceUpdateStoreStub struct {
	ownedCreatorFn func(context.Context, int64) (core.Creator, bool, error)
	groupByChatFn  func(context.Context, int64) (core.ManagedGroup, bool, error)
	upsertFn       func(context.Context, core.ManagedGroup) error
}

func (s groupGraceUpdateStoreStub) OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error) {
	return s.ownedCreatorFn(ctx, ownerTelegramID)
}

func (s groupGraceUpdateStoreStub) ManagedGroupByChatID(ctx context.Context, chatID int64) (core.ManagedGroup, bool, error) {
	return s.groupByChatFn(ctx, chatID)
}

func (s groupGraceUpdateStoreStub) UpsertManagedGroup(ctx context.Context, group core.ManagedGroup) error {
	return s.upsertFn(ctx, group)
}

type groupGraceUpdateObserverStub struct {
	events []events.Event
}

func (o *groupGraceUpdateObserverStub) Emit(_ context.Context, evt events.Event) {
	o.events = append(o.events, evt)
}

func TestUpdateGroupGraceNotManaged(t *testing.T) {
	t.Parallel()

	obs := &groupGraceUpdateObserverStub{}
	uc := NewGroupGraceUpdateUseCase(groupGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) { return core.Creator{}, false, nil },
		groupByChatFn:  func(context.Context, int64) (core.ManagedGroup, bool, error) { return core.ManagedGroup{}, false, nil },
		upsertFn:       func(context.Context, core.ManagedGroup) error { return nil },
	}, obs)

	got, err := uc.UpdateGroupGrace(t.Context(), 7, 100, core.SubscriptionEndGrace24h)
	if err != nil {
		t.Fatalf("UpdateGroupGrace() error = %v", err)
	}
	if got.Outcome != UpdateGroupGraceOutcomeNotManaged {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateGroupGraceOutcomeNotManaged)
	}
	want := []events.Event{{Name: events.NameGroupGraceUpdate, Outcome: "not_managed"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGroupGraceNotOwner(t *testing.T) {
	t.Parallel()

	obs := &groupGraceUpdateObserverStub{}
	uc := NewGroupGraceUpdateUseCase(groupGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1"}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return core.ManagedGroup{ChatID: 100, CreatorID: "c2"}, true, nil
		},
		upsertFn: func(context.Context, core.ManagedGroup) error { return nil },
	}, obs)

	got, err := uc.UpdateGroupGrace(t.Context(), 7, 100, core.SubscriptionEndGrace24h)
	if err != nil {
		t.Fatalf("UpdateGroupGrace() error = %v", err)
	}
	if got.Outcome != UpdateGroupGraceOutcomeNotOwner {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateGroupGraceOutcomeNotOwner)
	}
	want := []events.Event{{Name: events.NameGroupGraceUpdate, Outcome: "not_owner"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGroupGraceUnchanged(t *testing.T) {
	t.Parallel()

	obs := &groupGraceUpdateObserverStub{}
	upserted := false
	uc := NewGroupGraceUpdateUseCase(groupGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1"}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return core.ManagedGroup{ChatID: 100, CreatorID: "c1", SubscriptionEndGraceOverride: core.SubscriptionEndGrace48h}, true, nil
		},
		upsertFn: func(context.Context, core.ManagedGroup) error {
			upserted = true
			return nil
		},
	}, obs)

	got, err := uc.UpdateGroupGrace(t.Context(), 7, 100, core.SubscriptionEndGrace48h)
	if err != nil {
		t.Fatalf("UpdateGroupGrace() error = %v", err)
	}
	if got.Outcome != UpdateGroupGraceOutcomeUnchanged || upserted {
		t.Fatalf("got = %+v upserted=%v", got, upserted)
	}
	want := []events.Event{{Name: events.NameGroupGraceUpdate, Outcome: "unchanged"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGroupGraceUpdated(t *testing.T) {
	t.Parallel()

	obs := &groupGraceUpdateObserverStub{}
	var saved core.ManagedGroup
	uc := NewGroupGraceUpdateUseCase(groupGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1"}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return core.ManagedGroup{ChatID: 100, CreatorID: "c1", GroupName: "VIP"}, true, nil
		},
		upsertFn: func(_ context.Context, group core.ManagedGroup) error {
			saved = group
			return nil
		},
	}, obs)

	got, err := uc.UpdateGroupGrace(t.Context(), 7, 100, core.SubscriptionEndGrace72h)
	if err != nil {
		t.Fatalf("UpdateGroupGrace() error = %v", err)
	}
	if got.Outcome != UpdateGroupGraceOutcomeUpdated {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateGroupGraceOutcomeUpdated)
	}
	if saved.SubscriptionEndGraceOverride != core.SubscriptionEndGrace72h || saved.CreatorID != "c1" {
		t.Fatalf("saved group = %+v", saved)
	}
	want := []events.Event{{Name: events.NameGroupGraceUpdate, Outcome: "updated"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGroupGraceClearsOverrideToInherit(t *testing.T) {
	t.Parallel()

	obs := &groupGraceUpdateObserverStub{}
	var saved core.ManagedGroup
	uc := NewGroupGraceUpdateUseCase(groupGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1", SubscriptionEndGrace: core.SubscriptionEndGrace24h}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return core.ManagedGroup{ChatID: 100, CreatorID: "c1", SubscriptionEndGraceOverride: core.SubscriptionEndGrace72h}, true, nil
		},
		upsertFn: func(_ context.Context, group core.ManagedGroup) error {
			saved = group
			return nil
		},
	}, obs)

	got, err := uc.UpdateGroupGrace(t.Context(), 7, 100, "")
	if err != nil {
		t.Fatalf("UpdateGroupGrace() error = %v", err)
	}
	if got.Outcome != UpdateGroupGraceOutcomeUpdated {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateGroupGraceOutcomeUpdated)
	}
	if saved.SubscriptionEndGraceOverride != "" {
		t.Fatalf("saved override = %q, want empty (inherit)", saved.SubscriptionEndGraceOverride)
	}
}

func TestUpdateGroupGraceInvalidValueNormalizesToInherit(t *testing.T) {
	t.Parallel()

	obs := &groupGraceUpdateObserverStub{}
	var saved core.ManagedGroup
	uc := NewGroupGraceUpdateUseCase(groupGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1"}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return core.ManagedGroup{ChatID: 100, CreatorID: "c1", SubscriptionEndGraceOverride: core.SubscriptionEndGrace24h}, true, nil
		},
		upsertFn: func(_ context.Context, group core.ManagedGroup) error {
			saved = group
			return nil
		},
	}, obs)

	got, err := uc.UpdateGroupGrace(t.Context(), 7, 100, core.SubscriptionEndGrace("bogus"))
	if err != nil {
		t.Fatalf("UpdateGroupGrace() error = %v", err)
	}
	if got.Outcome != UpdateGroupGraceOutcomeUpdated || saved.SubscriptionEndGraceOverride != "" {
		t.Fatalf("got = %+v saved override = %q, want updated to inherit", got, saved.SubscriptionEndGraceOverride)
	}
}
