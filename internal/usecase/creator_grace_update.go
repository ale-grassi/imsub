package usecase

import (
	"context"
	"fmt"

	"imsub/internal/core"
	"imsub/internal/events"
)

// UpdateCreatorGraceOutcome identifies the subscription-end grace update result.
type UpdateCreatorGraceOutcome string

const (
	// UpdateCreatorGraceOutcomeNotFound means the caller does not own a creator.
	UpdateCreatorGraceOutcomeNotFound UpdateCreatorGraceOutcome = "not_found"
	// UpdateCreatorGraceOutcomeUnchanged means the selected grace already matches the stored one.
	UpdateCreatorGraceOutcomeUnchanged UpdateCreatorGraceOutcome = "unchanged"
	// UpdateCreatorGraceOutcomeUpdated means the creator's grace period was updated.
	UpdateCreatorGraceOutcomeUpdated UpdateCreatorGraceOutcome = "updated"
)

type creatorGraceUpdateStore interface {
	OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error)
	UpdateCreatorSubscriptionEndGrace(ctx context.Context, creatorID string, grace core.SubscriptionEndGrace) error
}

// UpdateCreatorGraceResult is the application-layer result for grace-period updates.
type UpdateCreatorGraceResult struct {
	Outcome UpdateCreatorGraceOutcome
	Creator core.Creator
}

// CreatorGraceUpdateUseCase coordinates subscription-end grace-period updates.
type CreatorGraceUpdateUseCase struct {
	store  creatorGraceUpdateStore
	events events.EventSink
}

// NewCreatorGraceUpdateUseCase builds a creator grace-period update use case.
func NewCreatorGraceUpdateUseCase(store creatorGraceUpdateStore, sink events.EventSink) *CreatorGraceUpdateUseCase {
	return &CreatorGraceUpdateUseCase{
		store:  store,
		events: events.EnsureSink(sink),
	}
}

// UpdateGrace updates the subscription-end grace window for the caller's creator.
func (u *CreatorGraceUpdateUseCase) UpdateGrace(ctx context.Context, ownerTelegramID int64, grace core.SubscriptionEndGrace) (UpdateCreatorGraceResult, error) {
	creator, ok, err := u.store.OwnedCreatorForUser(ctx, ownerTelegramID)
	if err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateCreatorGraceResult{}, fmt.Errorf("load owned creator: %w", err)
	}
	if !ok {
		u.recordOutcome(ctx, string(UpdateCreatorGraceOutcomeNotFound))
		return UpdateCreatorGraceResult{Outcome: UpdateCreatorGraceOutcomeNotFound}, nil
	}

	if !validSubscriptionEndGrace(grace) {
		grace = core.SubscriptionEndGraceOff
	}
	if creator.SubscriptionEndGrace == grace {
		u.recordOutcome(ctx, string(UpdateCreatorGraceOutcomeUnchanged))
		return UpdateCreatorGraceResult{Outcome: UpdateCreatorGraceOutcomeUnchanged, Creator: creator}, nil
	}

	if err := u.store.UpdateCreatorSubscriptionEndGrace(ctx, creator.ID, grace); err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateCreatorGraceResult{}, fmt.Errorf("update creator subscription end grace: %w", err)
	}

	creator.SubscriptionEndGrace = grace
	u.recordOutcome(ctx, string(UpdateCreatorGraceOutcomeUpdated))
	return UpdateCreatorGraceResult{Outcome: UpdateCreatorGraceOutcomeUpdated, Creator: creator}, nil
}

func validSubscriptionEndGrace(g core.SubscriptionEndGrace) bool {
	switch g {
	case core.SubscriptionEndGraceOff, core.SubscriptionEndGrace24h, core.SubscriptionEndGrace48h, core.SubscriptionEndGrace72h:
		return true
	default:
		return false
	}
}

func (u *CreatorGraceUpdateUseCase) recordOutcome(ctx context.Context, outcome string) {
	u.events.Emit(ctx, events.Event{
		Name:    events.NameCreatorGraceUpdate,
		Outcome: outcome,
	})
}
