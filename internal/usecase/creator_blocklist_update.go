package usecase

import (
	"context"
	"errors"
	"fmt"

	"imsub/internal/core"
	"imsub/internal/events"
)

// UpdateCreatorBlocklistOutcome identifies the blocklist-sync toggle result.
type UpdateCreatorBlocklistOutcome string

const (
	// UpdateCreatorBlocklistOutcomeNotFound means the caller does not own a creator.
	UpdateCreatorBlocklistOutcomeNotFound UpdateCreatorBlocklistOutcome = "not_found"
	// UpdateCreatorBlocklistOutcomeMissingScopes means the creator's Twitch token lacks the scopes required for blocklist sync.
	UpdateCreatorBlocklistOutcomeMissingScopes UpdateCreatorBlocklistOutcome = "missing_scopes"
	// UpdateCreatorBlocklistOutcomeUpdated means blocklist sync was toggled.
	UpdateCreatorBlocklistOutcomeUpdated UpdateCreatorBlocklistOutcome = "updated"
)

type creatorBlocklistToggler interface {
	ToggleBlocklistSync(ctx context.Context, ownerTelegramID int64, enabled bool) (core.Creator, int, error)
}

// UpdateCreatorBlocklistResult is the application-layer result for blocklist-sync toggles.
type UpdateCreatorBlocklistResult struct {
	Outcome     UpdateCreatorBlocklistOutcome
	Creator     core.Creator
	SyncedCount int
}

// CreatorBlocklistUpdateUseCase coordinates creator-wide blocklist sync toggles.
type CreatorBlocklistUpdateUseCase struct {
	svc    creatorBlocklistToggler
	events events.EventSink
}

// NewCreatorBlocklistUpdateUseCase builds a creator blocklist-sync toggle use case.
func NewCreatorBlocklistUpdateUseCase(svc creatorBlocklistToggler, sink events.EventSink) *CreatorBlocklistUpdateUseCase {
	return &CreatorBlocklistUpdateUseCase{
		svc:    svc,
		events: events.EnsureSink(sink),
	}
}

// UpdateBlocklist enables or disables blocklist sync for the caller's creator.
func (u *CreatorBlocklistUpdateUseCase) UpdateBlocklist(ctx context.Context, ownerTelegramID int64, enabled bool) (UpdateCreatorBlocklistResult, error) {
	creator, count, err := u.svc.ToggleBlocklistSync(ctx, ownerTelegramID, enabled)
	if errors.Is(err, core.ErrCreatorBlocklistScopeMissing) {
		u.recordOutcome(ctx, string(UpdateCreatorBlocklistOutcomeMissingScopes))
		return UpdateCreatorBlocklistResult{Outcome: UpdateCreatorBlocklistOutcomeMissingScopes}, nil
	}
	if err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateCreatorBlocklistResult{}, fmt.Errorf("toggle blocklist sync: %w", err)
	}
	if creator.ID == "" {
		u.recordOutcome(ctx, string(UpdateCreatorBlocklistOutcomeNotFound))
		return UpdateCreatorBlocklistResult{Outcome: UpdateCreatorBlocklistOutcomeNotFound}, nil
	}

	u.recordOutcome(ctx, string(UpdateCreatorBlocklistOutcomeUpdated))
	return UpdateCreatorBlocklistResult{
		Outcome:     UpdateCreatorBlocklistOutcomeUpdated,
		Creator:     creator,
		SyncedCount: count,
	}, nil
}

func (u *CreatorBlocklistUpdateUseCase) recordOutcome(ctx context.Context, outcome string) {
	u.events.Emit(ctx, events.Event{
		Name:    events.NameCreatorBlocklistUpdate,
		Outcome: outcome,
	})
}
