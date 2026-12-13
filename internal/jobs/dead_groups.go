package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"imsub/internal/core"
)

type deadGroupStore interface {
	ListManagedGroups(ctx context.Context) ([]core.ManagedGroup, error)
	Creator(ctx context.Context, creatorID string) (core.Creator, bool, error)
	DeleteManagedGroup(ctx context.Context, chatID int64) error
}

type deadGroupInspector interface {
	InspectBotGroupPresence(ctx context.Context, groupChatID int64) (core.GroupPresence, error)
}

type deadGroupUnregistrar interface {
	UnregisterDeadGroup(ctx context.Context, ownerTelegramID, groupChatID int64) (group core.ManagedGroup, removed bool, err error)
}

type deadGroupEventSubCleaner interface {
	DeleteEventSubsForCreator(ctx context.Context, creatorID string) error
}

type deadGroupNotifier interface {
	NotifyGroupAutoUnregistered(ctx context.Context, creator core.Creator, group core.ManagedGroup)
}

type deadGroupsTask struct {
	store           deadGroupStore
	inspector       deadGroupInspector
	unregistrar     deadGroupUnregistrar
	eventSubCleaner deadGroupEventSubCleaner
	notifier        deadGroupNotifier
	logger          *slog.Logger
	counts          *runCounts
}

// NewDeadGroupsTask builds the periodic sweep that checks whether the bot is
// still present in each managed Telegram group and unregisters definitively
// removed or deleted groups whose my_chat_member webhook was missed.
func NewDeadGroupsTask(
	store deadGroupStore,
	inspector deadGroupInspector,
	unregistrar deadGroupUnregistrar,
	eventSubCleaner deadGroupEventSubCleaner,
	notifier deadGroupNotifier,
	logger *slog.Logger,
) Task {
	if logger == nil {
		logger = slog.Default()
	}
	return deadGroupsTask{
		store:           store,
		inspector:       inspector,
		unregistrar:     unregistrar,
		eventSubCleaner: eventSubCleaner,
		notifier:        notifier,
		logger:          logger,
		counts:          newRunCounts(),
	}
}

func (t deadGroupsTask) Name() string { return "cleanup_dead_groups" }

func (t deadGroupsTask) Report() map[string]int { return t.counts.snapshot() }

func (t deadGroupsTask) Classify(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, core.ErrPartialReconcile):
		return taskResultPartialFailure
	default:
		return taskResultFailed
	}
}

func (t deadGroupsTask) Run(ctx context.Context) error {
	if t.store == nil || t.inspector == nil {
		return nil
	}
	t.counts.reset()

	groups, err := t.store.ListManagedGroups(ctx)
	if err != nil {
		return fmt.Errorf("list managed groups: %w", err)
	}
	var partialErrs []error

	for _, group := range groups {
		t.counts.inc("checked")
		presence, err := t.inspector.InspectBotGroupPresence(ctx, group.ChatID)
		if err != nil {
			t.counts.inc("errors")
			t.logger.Warn("dead group presence check failed; skipping", "chat_id", group.ChatID, "creator_id", group.CreatorID, "error", err)
			partialErrs = append(partialErrs, fmt.Errorf("inspect group %d: %w", group.ChatID, err))
			continue
		}
		if presence != core.GroupPresenceDead {
			continue
		}

		creator, hasCreator, err := t.store.Creator(ctx, group.CreatorID)
		if err != nil {
			t.counts.inc("errors")
			partialErrs = append(partialErrs, fmt.Errorf("load creator %s for dead group %d: %w", group.CreatorID, group.ChatID, err))
			continue
		}
		if !hasCreator {
			if err := t.store.DeleteManagedGroup(ctx, group.ChatID); err != nil {
				t.counts.inc("errors")
				partialErrs = append(partialErrs, fmt.Errorf("delete orphaned dead group %d: %w", group.ChatID, err))
				continue
			}
			if t.eventSubCleaner != nil {
				if cleanErr := t.eventSubCleaner.DeleteEventSubsForCreator(ctx, group.CreatorID); cleanErr != nil {
					t.logger.Warn("orphaned dead group eventsub cleanup failed", "chat_id", group.ChatID, "creator_id", group.CreatorID, "error", cleanErr)
				}
			}
			t.counts.inc("orphaned_removed")
			t.logger.Info("removed orphaned dead managed group", "chat_id", group.ChatID, "creator_id", group.CreatorID)
			continue
		}

		if t.unregistrar == nil {
			continue
		}
		removedGroup, removed, err := t.unregistrar.UnregisterDeadGroup(ctx, creator.OwnerTelegramID, group.ChatID)
		if err != nil {
			t.counts.inc("errors")
			partialErrs = append(partialErrs, fmt.Errorf("unregister dead group %d: %w", group.ChatID, err))
			continue
		}
		if !removed {
			continue
		}
		t.counts.inc("removed")
		t.logger.Info("auto-unregistered dead managed group during sweep",
			"chat_id", group.ChatID,
			"creator_id", creator.ID,
			"owner_telegram_id", creator.OwnerTelegramID,
		)
		if t.notifier != nil {
			t.notifier.NotifyGroupAutoUnregistered(ctx, creator, removedGroup)
		}
	}

	if len(partialErrs) > 0 {
		return errors.Join(append([]error{core.ErrPartialReconcile}, partialErrs...)...)
	}
	return nil
}
