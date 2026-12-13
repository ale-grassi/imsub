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

	trackedByUser := make(map[int64][]ManagedGroup)
	var memberIDs []int64
	for _, group := range groups {
		tracked, err := store.ListTrackedGroupMembers(ctx, group.ChatID)
		if err != nil {
			return fmt.Errorf("list tracked members for group %d: %w", group.ChatID, err)
		}
		for _, tgID := range tracked {
			if _, seen := trackedByUser[tgID]; !seen {
				memberIDs = append(memberIDs, tgID)
			}
			trackedByUser[tgID] = append(trackedByUser[tgID], group)
		}
	}
	if len(memberIDs) == 0 {
		return nil
	}
	slices.Sort(memberIDs)

	bucketGraceChecker, hasBucketChecker := store.(interface {
		HasSubscriptionEndGraceJobForBucket(ctx context.Context, creatorID, twitchUserID string, grace SubscriptionEndGrace) (bool, error)
	})

	var memberErrs []error
	missingIdentities := 0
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
			missingIdentities++
			logger.Debug("reconcile lapsed check skipped tracked member without identity",
				"creator_id", creator.ID,
				"telegram_user_id", tgID,
			)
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
		allCovered, graceErr := allTrackedGroupsCoveredByGrace(ctx, store, bucketGraceChecker, hasBucketChecker, creator, identity.TwitchUserID, trackedByUser[tgID])
		if graceErr != nil {
			memberErrs = append(memberErrs, fmt.Errorf("check pending grace for %s: %w", identity.TwitchUserID, graceErr))
			continue
		}
		if allCovered {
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
	if missingIdentities > 0 {
		logger.Info("reconcile lapsed check skipped tracked members without identity",
			"creator_id", creator.ID,
			"missing_identity_count", missingIdentities,
		)
	}
	return errors.Join(memberErrs...)
}

func allTrackedGroupsCoveredByGrace(
	ctx context.Context,
	store lapsedMemberStore,
	bucketChecker interface {
		HasSubscriptionEndGraceJobForBucket(ctx context.Context, creatorID, twitchUserID string, grace SubscriptionEndGrace) (bool, error)
	},
	hasBucketChecker bool,
	creator Creator,
	twitchUserID string,
	groups []ManagedGroup,
) (bool, error) {
	if !hasBucketChecker {
		hasJob, err := store.HasSubscriptionEndGraceJob(ctx, creator.ID, twitchUserID)
		if err != nil {
			return false, fmt.Errorf("check grace job: %w", err)
		}
		return hasJob, nil
	}
	checked := make(map[SubscriptionEndGrace]bool, len(groups))
	for _, group := range groups {
		eff := group.EffectiveSubscriptionEndGrace(creator)
		if !eff.Enabled() {
			return false, nil
		}
		if covered, done := checked[eff]; done {
			if !covered {
				return false, nil
			}
			continue
		}
		hasJob, err := bucketChecker.HasSubscriptionEndGraceJobForBucket(ctx, creator.ID, twitchUserID, eff)
		if err != nil {
			return false, fmt.Errorf("check grace bucket %s: %w", eff, err)
		}
		checked[eff] = hasJob
		if !hasJob {
			return false, nil
		}
	}
	return len(groups) > 0, nil
}
