package usecase

import (
	"context"
	"errors"
	"slices"
	"testing"

	"imsub/internal/core"
	"imsub/internal/events"
)

type creatorGraceUpdateStoreStub struct {
	ownedCreatorFn func(context.Context, int64) (core.Creator, bool, error)
	updateGraceFn  func(context.Context, string, core.SubscriptionEndGrace) error
}

func (s creatorGraceUpdateStoreStub) OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error) {
	return s.ownedCreatorFn(ctx, ownerTelegramID)
}

func (s creatorGraceUpdateStoreStub) UpdateCreatorSubscriptionEndGrace(ctx context.Context, creatorID string, grace core.SubscriptionEndGrace) error {
	return s.updateGraceFn(ctx, creatorID, grace)
}

type creatorGraceUpdateObserverStub struct {
	events []events.Event
}

func (o *creatorGraceUpdateObserverStub) Emit(_ context.Context, evt events.Event) {
	o.events = append(o.events, evt)
}

func TestUpdateGraceNotFound(t *testing.T) {
	t.Parallel()

	obs := &creatorGraceUpdateObserverStub{}
	uc := NewCreatorGraceUpdateUseCase(creatorGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) { return core.Creator{}, false, nil },
		updateGraceFn:  func(context.Context, string, core.SubscriptionEndGrace) error { return nil },
	}, obs)

	got, err := uc.UpdateGrace(t.Context(), 7, core.SubscriptionEndGrace48h)
	if err != nil {
		t.Fatalf("UpdateGrace() error = %v", err)
	}
	if got.Outcome != UpdateCreatorGraceOutcomeNotFound {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateCreatorGraceOutcomeNotFound)
	}
	want := []events.Event{{Name: events.NameCreatorGraceUpdate, Outcome: "not_found"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGraceUnchanged(t *testing.T) {
	t.Parallel()

	obs := &creatorGraceUpdateObserverStub{}
	updated := false
	uc := NewCreatorGraceUpdateUseCase(creatorGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1", SubscriptionEndGrace: core.SubscriptionEndGrace24h}, true, nil
		},
		updateGraceFn: func(context.Context, string, core.SubscriptionEndGrace) error {
			updated = true
			return nil
		},
	}, obs)

	got, err := uc.UpdateGrace(t.Context(), 7, core.SubscriptionEndGrace24h)
	if err != nil {
		t.Fatalf("UpdateGrace() error = %v", err)
	}
	if got.Outcome != UpdateCreatorGraceOutcomeUnchanged || updated {
		t.Fatalf("got = %+v updated=%v", got, updated)
	}
	want := []events.Event{{Name: events.NameCreatorGraceUpdate, Outcome: "unchanged"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGraceUpdated(t *testing.T) {
	t.Parallel()

	obs := &creatorGraceUpdateObserverStub{}
	var savedID string
	var savedGrace core.SubscriptionEndGrace
	uc := NewCreatorGraceUpdateUseCase(creatorGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1", SubscriptionEndGrace: core.SubscriptionEndGraceOff}, true, nil
		},
		updateGraceFn: func(_ context.Context, creatorID string, grace core.SubscriptionEndGrace) error {
			savedID = creatorID
			savedGrace = grace
			return nil
		},
	}, obs)

	got, err := uc.UpdateGrace(t.Context(), 7, core.SubscriptionEndGrace72h)
	if err != nil {
		t.Fatalf("UpdateGrace() error = %v", err)
	}
	if got.Outcome != UpdateCreatorGraceOutcomeUpdated {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateCreatorGraceOutcomeUpdated)
	}
	if savedID != "c1" || savedGrace != core.SubscriptionEndGrace72h {
		t.Fatalf("savedID=%q savedGrace=%q", savedID, savedGrace)
	}
	if got.Creator.SubscriptionEndGrace != core.SubscriptionEndGrace72h {
		t.Fatalf("result creator grace = %q, want %q", got.Creator.SubscriptionEndGrace, core.SubscriptionEndGrace72h)
	}
	want := []events.Event{{Name: events.NameCreatorGraceUpdate, Outcome: "updated"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateGraceInvalidValueDefaultsToOff(t *testing.T) {
	t.Parallel()

	obs := &creatorGraceUpdateObserverStub{}
	var savedGrace core.SubscriptionEndGrace
	uc := NewCreatorGraceUpdateUseCase(creatorGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1", SubscriptionEndGrace: core.SubscriptionEndGrace24h}, true, nil
		},
		updateGraceFn: func(_ context.Context, _ string, grace core.SubscriptionEndGrace) error {
			savedGrace = grace
			return nil
		},
	}, obs)

	got, err := uc.UpdateGrace(t.Context(), 7, core.SubscriptionEndGrace("bogus"))
	if err != nil {
		t.Fatalf("UpdateGrace() error = %v", err)
	}
	if got.Outcome != UpdateCreatorGraceOutcomeUpdated || savedGrace != core.SubscriptionEndGraceOff {
		t.Fatalf("got = %+v savedGrace=%q", got, savedGrace)
	}
}

func TestUpdateGraceStoreError(t *testing.T) {
	t.Parallel()

	obs := &creatorGraceUpdateObserverStub{}
	uc := NewCreatorGraceUpdateUseCase(creatorGraceUpdateStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1", SubscriptionEndGrace: core.SubscriptionEndGraceOff}, true, nil
		},
		updateGraceFn: func(context.Context, string, core.SubscriptionEndGrace) error {
			return errors.New("boom")
		},
	}, obs)

	_, err := uc.UpdateGrace(t.Context(), 7, core.SubscriptionEndGrace24h)
	if err == nil {
		t.Fatal("UpdateGrace() error = nil, want error")
	}
	want := []events.Event{{Name: events.NameCreatorGraceUpdate, Outcome: "failed"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}
