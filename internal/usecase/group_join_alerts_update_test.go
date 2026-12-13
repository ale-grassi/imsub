package usecase

import (
	"context"
	"slices"
	"testing"

	"imsub/internal/core"
	"imsub/internal/events"
)

type groupJoinAlertsUpdateStoreStub struct {
	ownedCreatorFn func(context.Context, int64) (core.Creator, bool, error)
	groupByChatFn  func(context.Context, int64) (core.ManagedGroup, bool, error)
	updateFlagFn   func(context.Context, int64, bool) error
}

func (s groupJoinAlertsUpdateStoreStub) OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error) {
	return s.ownedCreatorFn(ctx, ownerTelegramID)
}

func (s groupJoinAlertsUpdateStoreStub) ManagedGroupByChatID(ctx context.Context, chatID int64) (core.ManagedGroup, bool, error) {
	return s.groupByChatFn(ctx, chatID)
}

func (s groupJoinAlertsUpdateStoreStub) UpdateManagedGroupAdminJoinAlertsDisabled(ctx context.Context, chatID int64, disabled bool) error {
	return s.updateFlagFn(ctx, chatID, disabled)
}

type groupJoinAlertsUpdateObserverStub struct {
	events []events.Event
}

func (o *groupJoinAlertsUpdateObserverStub) Emit(_ context.Context, evt events.Event) {
	o.events = append(o.events, evt)
}

func TestUpdateGroupJoinAlertsNotManaged(t *testing.T) {
	t.Parallel()

	obs := &groupJoinAlertsUpdateObserverStub{}
	uc := NewGroupJoinAlertsUpdateUseCase(groupJoinAlertsUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) { return core.Creator{}, false, nil },
		groupByChatFn:  func(context.Context, int64) (core.ManagedGroup, bool, error) { return core.ManagedGroup{}, false, nil },
		updateFlagFn:   func(context.Context, int64, bool) error { return nil },
	}, obs)

	got, err := uc.UpdateGroupJoinAlerts(t.Context(), 7, 100, false)
	if err != nil {
		t.Fatalf("UpdateGroupJoinAlerts() error = %v", err)
	}
	if got.Outcome != UpdateGroupJoinAlertsOutcomeNotManaged {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateGroupJoinAlertsOutcomeNotManaged)
	}
	want := []events.Event{{Name: events.NameGroupJoinAlertsUpdate, Outcome: "not_managed"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGroupJoinAlertsNotOwner(t *testing.T) {
	t.Parallel()

	obs := &groupJoinAlertsUpdateObserverStub{}
	uc := NewGroupJoinAlertsUpdateUseCase(groupJoinAlertsUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1"}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return core.ManagedGroup{ChatID: 100, CreatorID: "c2"}, true, nil
		},
		updateFlagFn: func(context.Context, int64, bool) error { return nil },
	}, obs)

	got, err := uc.UpdateGroupJoinAlerts(t.Context(), 7, 100, false)
	if err != nil {
		t.Fatalf("UpdateGroupJoinAlerts() error = %v", err)
	}
	if got.Outcome != UpdateGroupJoinAlertsOutcomeNotOwner {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateGroupJoinAlertsOutcomeNotOwner)
	}
	want := []events.Event{{Name: events.NameGroupJoinAlertsUpdate, Outcome: "not_owner"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGroupJoinAlertsUnchanged(t *testing.T) {
	t.Parallel()

	obs := &groupJoinAlertsUpdateObserverStub{}
	upserted := false
	uc := NewGroupJoinAlertsUpdateUseCase(groupJoinAlertsUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1"}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return core.ManagedGroup{ChatID: 100, CreatorID: "c1", AdminJoinAlertsDisabled: false}, true, nil
		},
		updateFlagFn: func(context.Context, int64, bool) error {
			upserted = true
			return nil
		},
	}, obs)

	got, err := uc.UpdateGroupJoinAlerts(t.Context(), 7, 100, true)
	if err != nil {
		t.Fatalf("UpdateGroupJoinAlerts() error = %v", err)
	}
	if got.Outcome != UpdateGroupJoinAlertsOutcomeUnchanged || upserted {
		t.Fatalf("got = %+v upserted=%v", got, upserted)
	}
	want := []events.Event{{Name: events.NameGroupJoinAlertsUpdate, Outcome: "unchanged"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGroupJoinAlertsUpdated(t *testing.T) {
	t.Parallel()

	obs := &groupJoinAlertsUpdateObserverStub{}
	var savedChatID int64
	var savedDisabled bool
	uc := NewGroupJoinAlertsUpdateUseCase(groupJoinAlertsUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1"}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return core.ManagedGroup{
				ChatID:               100,
				CreatorID:            "c1",
				GroupName:            "VIP",
				Policy:               core.GroupPolicyObserve,
				Language:             "en",
				RegistrationThreadID: 321,
			}, true, nil
		},
		updateFlagFn: func(_ context.Context, chatID int64, disabled bool) error {
			savedChatID = chatID
			savedDisabled = disabled
			return nil
		},
	}, obs)

	got, err := uc.UpdateGroupJoinAlerts(t.Context(), 7, 100, false)
	if err != nil {
		t.Fatalf("UpdateGroupJoinAlerts() error = %v", err)
	}
	if got.Outcome != UpdateGroupJoinAlertsOutcomeUpdated {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateGroupJoinAlertsOutcomeUpdated)
	}
	if savedChatID != 100 || !savedDisabled || !got.Group.AdminJoinAlertsDisabled || got.Group.AdminJoinAlertsEnabled() || got.Group.RegistrationThreadID != 321 {
		t.Fatalf("saved=(%d,%t) got.Group=%+v", savedChatID, savedDisabled, got.Group)
	}
	want := []events.Event{{Name: events.NameGroupJoinAlertsUpdate, Outcome: "updated"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}
