package usecase

import (
	"context"
	"fmt"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/clock"
)

// UpdateGroupJoinAlertsOutcome identifies the per-group admin join-alerts update result.
type UpdateGroupJoinAlertsOutcome string

const (
	// UpdateGroupJoinAlertsOutcomeNotManaged indicates the target chat is not a managed group.
	UpdateGroupJoinAlertsOutcomeNotManaged UpdateGroupJoinAlertsOutcome = "not_managed"
	// UpdateGroupJoinAlertsOutcomeNotOwner indicates the caller does not own the managed group.
	UpdateGroupJoinAlertsOutcomeNotOwner UpdateGroupJoinAlertsOutcome = "not_owner"
	// UpdateGroupJoinAlertsOutcomeUnchanged indicates the requested flag already matched the current state.
	UpdateGroupJoinAlertsOutcomeUnchanged UpdateGroupJoinAlertsOutcome = "unchanged"
	// UpdateGroupJoinAlertsOutcomeUpdated indicates the managed group flag was updated successfully.
	UpdateGroupJoinAlertsOutcomeUpdated UpdateGroupJoinAlertsOutcome = "updated"
)

type groupJoinAlertsUpdateStore interface {
	OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error)
	ManagedGroupByChatID(ctx context.Context, chatID int64) (core.ManagedGroup, bool, error)
	UpdateManagedGroupAdminJoinAlertsDisabled(ctx context.Context, chatID int64, disabled bool) error
}

// UpdateGroupJoinAlertsResult is the application-layer result for per-group admin join-alerts updates.
type UpdateGroupJoinAlertsResult struct {
	Outcome UpdateGroupJoinAlertsOutcome
	Creator core.Creator
	Group   core.ManagedGroup
}

// GroupJoinAlertsUpdateUseCase coordinates per-group admin join-alerts flag updates.
type GroupJoinAlertsUpdateUseCase struct {
	store  groupJoinAlertsUpdateStore
	events events.EventSink
	now    func() time.Time
}

// NewGroupJoinAlertsUpdateUseCase builds a per-group admin join-alerts update use case.
func NewGroupJoinAlertsUpdateUseCase(store groupJoinAlertsUpdateStore, sink events.EventSink) *GroupJoinAlertsUpdateUseCase {
	return &GroupJoinAlertsUpdateUseCase{
		store:  store,
		events: events.EnsureSink(sink),
		now:    clock.Now,
	}
}

// UpdateGroupJoinAlerts enables or disables ephemeral admin join alerts for a managed group owned by the caller.
func (u *GroupJoinAlertsUpdateUseCase) UpdateGroupJoinAlerts(ctx context.Context, ownerTelegramID, groupChatID int64, enabled bool) (UpdateGroupJoinAlertsResult, error) {
	group, managed, err := u.store.ManagedGroupByChatID(ctx, groupChatID)
	if err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateGroupJoinAlertsResult{}, fmt.Errorf("load managed group by chat id: %w", err)
	}
	if !managed {
		u.recordOutcome(ctx, string(UpdateGroupJoinAlertsOutcomeNotManaged))
		return UpdateGroupJoinAlertsResult{Outcome: UpdateGroupJoinAlertsOutcomeNotManaged}, nil
	}

	creator, ok, err := u.store.OwnedCreatorForUser(ctx, ownerTelegramID)
	if err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateGroupJoinAlertsResult{}, fmt.Errorf("load owned creator: %w", err)
	}
	if !ok || group.CreatorID != creator.ID {
		u.recordOutcome(ctx, string(UpdateGroupJoinAlertsOutcomeNotOwner))
		return UpdateGroupJoinAlertsResult{
			Outcome: UpdateGroupJoinAlertsOutcomeNotOwner,
			Group:   group,
		}, nil
	}

	wantDisabled := !enabled
	if group.AdminJoinAlertsDisabled == wantDisabled {
		u.recordOutcome(ctx, string(UpdateGroupJoinAlertsOutcomeUnchanged))
		return UpdateGroupJoinAlertsResult{
			Outcome: UpdateGroupJoinAlertsOutcomeUnchanged,
			Creator: creator,
			Group:   group,
		}, nil
	}

	group.AdminJoinAlertsDisabled = wantDisabled
	group.UpdatedAt = u.now()
	if err := u.store.UpdateManagedGroupAdminJoinAlertsDisabled(ctx, group.ChatID, wantDisabled); err != nil {
		u.recordOutcome(ctx, "failed")
		return UpdateGroupJoinAlertsResult{}, fmt.Errorf("update managed group admin join alerts disabled: %w", err)
	}

	u.recordOutcome(ctx, string(UpdateGroupJoinAlertsOutcomeUpdated))
	return UpdateGroupJoinAlertsResult{
		Outcome: UpdateGroupJoinAlertsOutcomeUpdated,
		Creator: creator,
		Group:   group,
	}, nil
}

func (u *GroupJoinAlertsUpdateUseCase) recordOutcome(ctx context.Context, outcome string) {
	u.events.Emit(ctx, events.Event{
		Name:    events.NameGroupJoinAlertsUpdate,
		Outcome: outcome,
	})
}
