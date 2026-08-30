package usecase

import (
	"context"
	"fmt"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
)

// UpdateGroupGraceOutcome identifies the per-group grace-override update result.
type UpdateGroupGraceOutcome string

const (
	// UpdateGroupGraceOutcomeNotManaged means the group is not currently managed.
	UpdateGroupGraceOutcomeNotManaged UpdateGroupGraceOutcome = "not_managed"
	// UpdateGroupGraceOutcomeNotOwner means the caller does not own the managed group.
	UpdateGroupGraceOutcomeNotOwner UpdateGroupGraceOutcome = "not_owner"
	// UpdateGroupGraceOutcomeUnchanged means the selected override already matches the stored one.
	UpdateGroupGraceOutcomeUnchanged UpdateGroupGraceOutcome = "unchanged"
	// UpdateGroupGraceOutcomeUpdated means the group's grace override was updated.
	UpdateGroupGraceOutcomeUpdated UpdateGroupGraceOutcome = "updated"
)

type groupGraceUpdateStore interface {
	OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error)
	ManagedGroupByChatID(ctx context.Context, chatID int64) (core.ManagedGroup, bool, error)
	UpsertManagedGroup(ctx context.Context, group core.ManagedGroup) error
}

// UpdateGroupGraceResult is the application-layer result for group grace-override updates.
type UpdateGroupGraceResult struct {
	Outcome UpdateGroupGraceOutcome
	Creator core.Creator
	Group   core.ManagedGroup
}

// GroupGraceUpdateUseCase coordinates per-group subscription-end grace overrides.
type GroupGraceUpdateUseCase struct {
	store  groupGraceUpdateStore
	events events.EventSink
	now    func() time.Time
}

// NewGroupGraceUpdateUseCase builds a group grace-override update use case.
func NewGroupGraceUpdateUseCase(store groupGraceUpdateStore, sink events.EventSink) *GroupGraceUpdateUseCase {
	return &GroupGraceUpdateUseCase{
		store:  store,
		events: events.EnsureSink(sink),
		now: func() time.Time {
			return time.Now().UTC()
		},
	}
}

// UpdateGroupGrace updates the subscription-end grace override for a managed
// group owned by the caller. Pass grace == "" to clear the override, falling
// back to the creator's default.
func (u *GroupGraceUpdateUseCase) UpdateGroupGrace(ctx context.Context, ownerTelegramID, groupChatID int64, grace core.SubscriptionEndGrace) (UpdateGroupGraceResult, error) {
	group, managed, err := u.store.ManagedGroupByChatID(ctx, groupChatID)
	if err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateGroupGraceResult{}, fmt.Errorf("load managed group by chat id: %w", err)
	}
	if !managed {
		u.recordOutcome(ctx, string(UpdateGroupGraceOutcomeNotManaged))
		return UpdateGroupGraceResult{Outcome: UpdateGroupGraceOutcomeNotManaged}, nil
	}

	creator, ok, err := u.store.OwnedCreatorForUser(ctx, ownerTelegramID)
	if err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateGroupGraceResult{}, fmt.Errorf("load owned creator: %w", err)
	}
	if !ok || group.CreatorID != creator.ID {
		u.recordOutcome(ctx, string(UpdateGroupGraceOutcomeNotOwner))
		return UpdateGroupGraceResult{
			Outcome: UpdateGroupGraceOutcomeNotOwner,
			Group:   group,
		}, nil
	}

	if grace != "" && !validSubscriptionEndGrace(grace) {
		grace = ""
	}
	if group.SubscriptionEndGraceOverride == grace {
		u.recordOutcome(ctx, string(UpdateGroupGraceOutcomeUnchanged))
		return UpdateGroupGraceResult{
			Outcome: UpdateGroupGraceOutcomeUnchanged,
			Creator: creator,
			Group:   group,
		}, nil
	}

	group.SubscriptionEndGraceOverride = grace
	group.UpdatedAt = u.now()
	if err := u.store.UpsertManagedGroup(ctx, group); err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateGroupGraceResult{}, fmt.Errorf("upsert managed group: %w", err)
	}

	u.recordOutcome(ctx, string(UpdateGroupGraceOutcomeUpdated))
	return UpdateGroupGraceResult{
		Outcome: UpdateGroupGraceOutcomeUpdated,
		Creator: creator,
		Group:   group,
	}, nil
}

func (u *GroupGraceUpdateUseCase) recordOutcome(ctx context.Context, outcome string) {
	u.events.Emit(ctx, events.Event{
		Name:    events.NameGroupGraceUpdate,
		Outcome: outcome,
	})
}
