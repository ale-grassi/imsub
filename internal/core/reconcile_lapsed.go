package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
)

type lapsedMemberStore interface {
	ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]ManagedGroup, error)
	ListTrackedGroupMembers(ctx context.Context, chatID int64) ([]int64, error)
	UserIdentity(ctx context.Context, telegramUserID int64) (UserIdentity, bool, error)
	IsCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) (bool, error)
	HasSubscriptionEndGraceJob(ctx context.Context, creatorID, twitchUserID string) (bool, error)
}

// LapsedMemberHandler triggers subscription-end handling (immediate removal or
// grace scheduling) when reconciliation detects a tracked member who is no
// longer in the creator's authoritative Twitch subscriber set.
type LapsedMemberHandler func(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string) error

// EnforceLapsedMembers reconciles tracked group members for a creator whose
// subscriber dump just succeeded, invoking onSubscriptionEnd for any tracked
// non-god viewer whose Twitch subscription is no longer active and who does not
// already have a pending subscription-end grace job.
func EnforceLapsedMembers(
	ctx context.Context,
	store lapsedMemberStore,
	god *GodAccessChecker,
	onSubscriptionEnd LapsedMemberHandler,
	logger *slog.Logger,
	creator Creator,
) error {
	if store == nil || onSubscriptionEnd == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}

	groups, err := store.ListManagedGroupsByCreator(ctx, creator.ID)
	if err != nil {
		return fmt.Errorf("list managed groups for lapsed check: %w", err)
	}
	if len(groups) == 0 {
		return nil
	}

	seen := make(map[int64]struct{})
	var memberIDs []int64
	for _, group := range groups {
		tracked, err := store.ListTrackedGroupMembers(ctx, group.ChatID)
		if err != nil {
			return fmt.Errorf("list tracked members for group %d: %w", group.ChatID, err)
		}
		for _, tgID := range tracked {
			if _, dup := seen[tgID]; dup {
				continue
			}
			seen[tgID] = struct{}{}
			memberIDs = append(memberIDs, tgID)
		}
	}
	if len(memberIDs) == 0 {
		return nil
	}
	slices.Sort(memberIDs)

	var memberErrs []error
	for _, tgID := range memberIDs {
		if tgID == creator.OwnerTelegramID {
			continue
		}
		if god != nil && god.IsGodTelegramUser(tgID) {
			continue
		}
		identity, ok, err := store.UserIdentity(ctx, tgID)
		if err != nil {
			memberErrs = append(memberErrs, fmt.Errorf("load identity for tracked member %d: %w", tgID, err))
			continue
		}
		if !ok || identity.TwitchUserID == "" {
			continue
		}
		isSub, err := store.IsCreatorSubscriber(ctx, creator.ID, identity.TwitchUserID)
		if err != nil {
			memberErrs = append(memberErrs, fmt.Errorf("check subscriber status for %s: %w", identity.TwitchUserID, err))
			continue
		}
		if isSub {
			continue
		}
		hasGrace, err := store.HasSubscriptionEndGraceJob(ctx, creator.ID, identity.TwitchUserID)
		if err != nil {
			memberErrs = append(memberErrs, fmt.Errorf("check pending grace for %s: %w", identity.TwitchUserID, err))
			continue
		}
		if hasGrace {
			continue
		}
		logger.Info("reconcile detected lapsed subscriber",
			"creator_id", creator.ID,
			"telegram_user_id", tgID,
			"twitch_user_id", identity.TwitchUserID,
		)
		if err := onSubscriptionEnd(ctx, creator.ID, creator.TwitchLogin, identity.TwitchUserID, identity.TwitchLogin); err != nil {
			logger.Warn("enforce lapsed subscriber failed",
				"creator_id", creator.ID,
				"telegram_user_id", tgID,
				"twitch_user_id", identity.TwitchUserID,
				"error", err,
			)
			memberErrs = append(memberErrs, fmt.Errorf("enforce lapsed subscriber %s: %w", identity.TwitchUserID, err))
		}
	}
	return errors.Join(memberErrs...)
}
