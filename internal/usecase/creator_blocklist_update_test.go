package usecase

import (
	"context"
	"errors"
	"slices"
	"testing"

	"imsub/internal/core"
	"imsub/internal/events"
)

type creatorBlocklistTogglerStub struct {
	toggleFn func(context.Context, int64, bool) (core.Creator, int, error)
}

func (s creatorBlocklistTogglerStub) ToggleBlocklistSync(ctx context.Context, ownerTelegramID int64, enabled bool) (core.Creator, int, error) {
	return s.toggleFn(ctx, ownerTelegramID, enabled)
}

type creatorBlocklistUpdateObserverStub struct {
	events []events.Event
}

func (o *creatorBlocklistUpdateObserverStub) Emit(_ context.Context, evt events.Event) {
	o.events = append(o.events, evt)
}

func TestUpdateBlocklistNotFound(t *testing.T) {
	t.Parallel()

	obs := &creatorBlocklistUpdateObserverStub{}
	uc := NewCreatorBlocklistUpdateUseCase(creatorBlocklistTogglerStub{
		toggleFn: func(context.Context, int64, bool) (core.Creator, int, error) { return core.Creator{}, 0, nil },
	}, obs)

	got, err := uc.UpdateBlocklist(t.Context(), 7, true)
	if err != nil {
		t.Fatalf("UpdateBlocklist() error = %v", err)
	}
	if got.Outcome != UpdateCreatorBlocklistOutcomeNotFound {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateCreatorBlocklistOutcomeNotFound)
	}
	want := []events.Event{{Name: events.NameCreatorBlocklistUpdate, Outcome: "not_found"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateBlocklistMissingScopes(t *testing.T) {
	t.Parallel()

	obs := &creatorBlocklistUpdateObserverStub{}
	uc := NewCreatorBlocklistUpdateUseCase(creatorBlocklistTogglerStub{
		toggleFn: func(context.Context, int64, bool) (core.Creator, int, error) {
			return core.Creator{}, 0, core.ErrCreatorBlocklistScopeMissing
		},
	}, obs)

	got, err := uc.UpdateBlocklist(t.Context(), 7, true)
	if err != nil {
		t.Fatalf("UpdateBlocklist() error = %v", err)
	}
	if got.Outcome != UpdateCreatorBlocklistOutcomeMissingScopes {
		t.Fatalf("Outcome = %q, want %q", got.Outcome, UpdateCreatorBlocklistOutcomeMissingScopes)
	}
	want := []events.Event{{Name: events.NameCreatorBlocklistUpdate, Outcome: "missing_scopes"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateBlocklistUpdated(t *testing.T) {
	t.Parallel()

	obs := &creatorBlocklistUpdateObserverStub{}
	var sawOwner int64
	var sawEnabled bool
	uc := NewCreatorBlocklistUpdateUseCase(creatorBlocklistTogglerStub{
		toggleFn: func(_ context.Context, ownerTelegramID int64, enabled bool) (core.Creator, int, error) {
			sawOwner = ownerTelegramID
			sawEnabled = enabled
			return core.Creator{ID: "c1", BlocklistSyncEnabled: enabled}, 17, nil
		},
	}, obs)

	got, err := uc.UpdateBlocklist(t.Context(), 7, true)
	if err != nil {
		t.Fatalf("UpdateBlocklist() error = %v", err)
	}
	if got.Outcome != UpdateCreatorBlocklistOutcomeUpdated || got.SyncedCount != 17 {
		t.Fatalf("got = %+v", got)
	}
	if sawOwner != 7 || !sawEnabled {
		t.Fatalf("sawOwner=%d sawEnabled=%v", sawOwner, sawEnabled)
	}
	want := []events.Event{{Name: events.NameCreatorBlocklistUpdate, Outcome: "updated"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}

func TestUpdateBlocklistUnderlyingError(t *testing.T) {
	t.Parallel()

	obs := &creatorBlocklistUpdateObserverStub{}
	uc := NewCreatorBlocklistUpdateUseCase(creatorBlocklistTogglerStub{
		toggleFn: func(context.Context, int64, bool) (core.Creator, int, error) {
			return core.Creator{}, 0, errors.New("boom")
		},
	}, obs)

	_, err := uc.UpdateBlocklist(t.Context(), 7, true)
	if err == nil {
		t.Fatal("UpdateBlocklist() error = nil, want error")
	}
	want := []events.Event{{Name: events.NameCreatorBlocklistUpdate, Outcome: "failed"}}
	if !slices.EqualFunc(obs.events, want, equalEvents) {
		t.Fatalf("events = %+v, want %+v", obs.events, want)
	}
}
