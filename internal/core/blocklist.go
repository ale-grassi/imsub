package core

import (
	"context"
	"errors"
	"fmt"
	"imsub/internal/platform/clock"
	"log/slog"
	"slices"
	"time"

	"imsub/internal/events"
)

type blocklistStore interface {
	Creator(ctx context.Context, creatorID string) (Creator, bool, error)
	OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (Creator, bool, error)
	UpdateCreatorBlocklistSyncEnabled(ctx context.Context, creatorID string, enabled bool) error
	UpdateCreatorTokens(ctx context.Context, creatorID, accessToken, refreshToken string, grantedScopes []string) error
	MarkCreatorAuthReconnectRequired(ctx context.Context, creatorID, errorCode string, at time.Time) (bool, error)
	MarkCreatorAuthHealthy(ctx context.Context, creatorID string, at time.Time) error
	UpdateCreatorLastReconnectNotice(ctx context.Context, creatorID string, at time.Time) error
	UpdateCreatorLastBanSync(ctx context.Context, creatorID string, at time.Time) error
	NewCreatorBlocklistDumpKey(creatorID string) string
	AddToCreatorBlocklistDump(ctx context.Context, tmpKey string, userIDs []string) error
	FinalizeCreatorBlocklistDump(ctx context.Context, creatorID, tmpKey string, hasData bool) error
	CleanupCreatorBlocklistDump(ctx context.Context, tmpKey string)
	ForEachCreatorBlockedUserBatch(ctx context.Context, creatorID string, fn func(twitchUserIDs []string) error) error
	AddCreatorBlockedUser(ctx context.Context, creatorID, twitchUserID string) error
	RemoveCreatorBlockedUser(ctx context.Context, creatorID, twitchUserID string) error
	ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]ManagedGroup, error)
	ResolveTelegramUserIDByTwitch(ctx context.Context, twitchUserID string) (int64, bool, error)
	ResolveTelegramUserIDsByTwitch(ctx context.Context, twitchUserIDs []string) (map[string]int64, error)
	AreTrackedGroupMembers(ctx context.Context, chatID int64, telegramUserIDs []int64) (map[int64]bool, error)
	RemoveTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) error
}

type blocklistGroupRevoker interface {
	KickFromGroup(ctx context.Context, groupChatID int64, telegramUserID int64, reason KickReason) error
}

const creatorAuthErrorBlocklistTokenRefreshFailed = "blocklist_token_refresh_failed"

// ErrCreatorBlocklistScopeMissing reports that the creator token lacks the
// scopes needed for blocklist sync and its EventSub subscriptions.
var ErrCreatorBlocklistScopeMissing = errors.New("creator missing required blocklist scopes")

// CreatorBlocklistService manages synced creator ban-list state and enforcement.
type CreatorBlocklistService struct {
	store    blocklistStore
	twitch   TwitchAPI
	revoker  blocklistGroupRevoker
	log      *slog.Logger
	notifier creatorReconnectNotifier
	observer events.EventSink
}

// NewCreatorBlocklistService creates a creator blocklist service.
func NewCreatorBlocklistService(store blocklistStore, twitch TwitchAPI, revoker blocklistGroupRevoker, logger *slog.Logger) *CreatorBlocklistService {
	if logger == nil {
		logger = slog.Default()
	}
	return &CreatorBlocklistService{
		store:   store,
		twitch:  twitch,
		revoker: revoker,
		log:     logger,
	}
}

// SetNotifier wires a reconnect-required notifier into blocklist flows.
func (s *CreatorBlocklistService) SetNotifier(notifier creatorReconnectNotifier) {
	s.notifier = notifier
}

// SetObserver wires metrics/observability hooks into blocklist flows.
func (s *CreatorBlocklistService) SetObserver(observer events.EventSink) {
	s.observer = observer
}

// ToggleBlocklistSync enables or disables blocklist sync for a creator.
func (s *CreatorBlocklistService) ToggleBlocklistSync(ctx context.Context, ownerTelegramID int64, enabled bool) (Creator, int, error) {
	creator, ok, err := s.store.OwnedCreatorForUser(ctx, ownerTelegramID)
	if err != nil {
		return Creator{}, 0, fmt.Errorf("load owned creator: %w", err)
	}
	if !ok {
		return Creator{}, 0, nil
	}
	if enabled && !hasBlocklistScopes(creator.GrantedScopes) {
		return Creator{}, 0, ErrCreatorBlocklistScopeMissing
	}
	if err := s.store.UpdateCreatorBlocklistSyncEnabled(ctx, creator.ID, enabled); err != nil {
		return Creator{}, 0, fmt.Errorf("update creator blocklist sync enabled: %w", err)
	}
	creator.BlocklistSyncEnabled = enabled
	if !enabled {
		return creator, 0, nil
	}
	count, err := s.SyncCreatorBlocklist(ctx, creator)
	return creator, count, err
}

func hasBlocklistScopes(scopes []string) bool {
	return slices.Contains(scopes, ScopeModerationRead) &&
		slices.Contains(scopes, ScopeChannelModerate)
}

// SyncCreatorBlocklist refreshes the cached permanent-ban set for a creator and enforces it.
func (s *CreatorBlocklistService) SyncCreatorBlocklist(ctx context.Context, creator Creator) (int, error) {
	if ctx == nil {
		return 0, errNilContext
	}
	if !creator.BlocklistSyncEnabled {
		return 0, nil
	}

	total := 0
	var cursor string
	tmpKey := s.store.NewCreatorBlocklistDumpKey(creator.ID)
	cleanupCtx := context.WithoutCancel(ctx)
	finalized := false
	defer func() {
		// After a successful finalize the tmp key is renamed away (or was
		// never written), so the cleanup DEL would be a wasted round trip.
		if !finalized {
			s.store.CleanupCreatorBlocklistDump(cleanupCtx, tmpKey)
		}
	}()
	refreshed := false
	wroteAny := false
	dumpIDs := make([]string, 0, dumpIDChunkSize)

	for {
		userIDs, nextCursor, err := s.twitch.ListBannedUserPage(ctx, creator.AccessToken, creator.ID, cursor)
		if err != nil && !refreshed && isUnauthorized(err) {
			updated, refreshErr := s.refreshCreatorAccessToken(ctx, creator)
			if refreshErr != nil {
				s.emitBlocklistSync(ctx, creator.ID, "failed", total)
				s.markCreatorReconnectRequired(ctx, creator, creatorAuthErrorBlocklistTokenRefreshFailed)
				return total, fmt.Errorf("refresh access token on blocklist sync: %w", refreshErr)
			}
			creator = updated
			refreshed = true
			continue
		}
		if err != nil {
			s.emitBlocklistSync(ctx, creator.ID, "failed", total)
			return total, fmt.Errorf("list banned user page: %w", err)
		}
		total += len(userIDs)
		if len(userIDs) > 0 {
			var flushed bool
			dumpIDs, flushed, err = appendDumpIDs(dumpIDs, userIDs, func(ids []string) error {
				return s.store.AddToCreatorBlocklistDump(ctx, tmpKey, ids)
			})
			if err != nil {
				s.emitBlocklistSync(ctx, creator.ID, "failed", total)
				return total, fmt.Errorf("add to creator blocklist dump: %w", err)
			}
			wroteAny = wroteAny || flushed
		}
		if nextCursor == "" {
			break
		}
		cursor = nextCursor
	}
	flushed, err := flushDumpIDs(dumpIDs, func(ids []string) error {
		return s.store.AddToCreatorBlocklistDump(ctx, tmpKey, ids)
	})
	if err != nil {
		s.emitBlocklistSync(ctx, creator.ID, "failed", total)
		return total, fmt.Errorf("add to creator blocklist dump: %w", err)
	}
	wroteAny = wroteAny || flushed
	if err := s.store.FinalizeCreatorBlocklistDump(ctx, creator.ID, tmpKey, wroteAny); err != nil {
		s.emitBlocklistSync(ctx, creator.ID, "failed", total)
		return total, fmt.Errorf("finalize creator blocklist dump: %w", err)
	}
	finalized = true
	if err := s.enforceCreatorBlocklist(ctx, creator); err != nil {
		s.emitBlocklistSync(ctx, creator.ID, "failed", total)
		return total, err
	}
	if err := s.store.UpdateCreatorLastBanSync(ctx, creator.ID, clock.Now()); err != nil {
		s.emitBlocklistSync(ctx, creator.ID, "failed", total)
		return total, fmt.Errorf("update creator last ban sync: %w", err)
	}
	s.emitBlocklistSync(ctx, creator.ID, "ok", total)
	return total, nil
}

// HandleBanEvent applies a Twitch channel.ban EventSub notification.
func (s *CreatorBlocklistService) HandleBanEvent(ctx context.Context, creatorID, twitchUserID string, isPermanent bool) error {
	creator, ok, err := s.store.Creator(ctx, creatorID)
	if err != nil {
		return fmt.Errorf("load creator for ban event: %w", err)
	}
	if !ok || !creator.BlocklistSyncEnabled {
		return nil
	}
	if !isPermanent {
		return nil
	}
	if err := s.store.AddCreatorBlockedUser(ctx, creatorID, twitchUserID); err != nil {
		return fmt.Errorf("add creator blocked user: %w", err)
	}
	s.clearPendingGrace(ctx, creatorID, twitchUserID)
	groups, err := s.store.ListManagedGroupsByCreator(ctx, creator.ID)
	if err != nil {
		return fmt.Errorf("list managed groups by creator: %w", err)
	}
	return s.enforceBlockedUser(ctx, creator.ID, groups, twitchUserID)
}

// HandleUnbanEvent applies a Twitch channel.unban EventSub notification.
func (s *CreatorBlocklistService) HandleUnbanEvent(ctx context.Context, creatorID, twitchUserID string, _ bool) error {
	creator, ok, err := s.store.Creator(ctx, creatorID)
	if err != nil {
		return fmt.Errorf("load creator for unban event: %w", err)
	}
	if !ok || !creator.BlocklistSyncEnabled {
		return nil
	}
	if err := s.store.RemoveCreatorBlockedUser(ctx, creatorID, twitchUserID); err != nil {
		return fmt.Errorf("remove creator blocked user: %w", err)
	}
	return nil
}

func (s *CreatorBlocklistService) enforceCreatorBlocklist(ctx context.Context, creator Creator) error {
	groups, err := s.store.ListManagedGroupsByCreator(ctx, creator.ID)
	if err != nil {
		return fmt.Errorf("list managed groups by creator: %w", err)
	}
	if len(groups) == 0 {
		return nil
	}
	if err := s.store.ForEachCreatorBlockedUserBatch(ctx, creator.ID, func(twitchUserIDs []string) error {
		return s.enforceBlockedBatch(ctx, creator.ID, groups, twitchUserIDs)
	}); err != nil {
		return fmt.Errorf("scan creator blocked users: %w", err)
	}
	return nil
}

func (s *CreatorBlocklistService) enforceBlockedBatch(ctx context.Context, creatorID string, groups []ManagedGroup, twitchUserIDs []string) error {
	resolved, err := s.store.ResolveTelegramUserIDsByTwitch(ctx, twitchUserIDs)
	if err != nil {
		return fmt.Errorf("resolve telegram users by twitch: %w", err)
	}
	if len(resolved) == 0 {
		return nil
	}

	seenTG := make(map[int64]struct{}, len(resolved))
	uniqueTGIDs := make([]int64, 0, len(resolved))
	for _, twitchUserID := range twitchUserIDs {
		tgID, ok := resolved[twitchUserID]
		if !ok {
			continue
		}
		if _, dup := seenTG[tgID]; dup {
			continue
		}
		seenTG[tgID] = struct{}{}
		uniqueTGIDs = append(uniqueTGIDs, tgID)
	}

	trackedByGroup := make(map[int64]map[int64]bool, len(groups))
	for _, group := range groups {
		tracked, err := s.store.AreTrackedGroupMembers(ctx, group.ChatID, uniqueTGIDs)
		if err != nil {
			return fmt.Errorf("check tracked group members: %w", err)
		}
		trackedByGroup[group.ChatID] = tracked
	}

	var enforceErrs []error
	for _, twitchUserID := range twitchUserIDs {
		s.clearPendingGrace(ctx, creatorID, twitchUserID)
		telegramUserID, ok := resolved[twitchUserID]
		if !ok {
			continue
		}
		enforcedGroups := 0
		for _, group := range groups {
			if s.revoker != nil {
				if err := s.revoker.KickFromGroup(ctx, group.ChatID, telegramUserID, KickReasonBlocklist); err != nil {
					if skipReason, isSkip := KickSkipReasonOf(err); isSkip && skipReason == KickSkipReasonTargetAdmin {
						s.emitBlocklistEnforcement(ctx, creatorID, "skipped_target_admin", 1)
						s.log.Warn("blocklist kick skipped for group admin", "creator_id", creatorID, "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
						continue
					}
					s.emitBlocklistEnforcement(ctx, creatorID, outcomeFailed, 1)
					enforceErrs = append(enforceErrs, fmt.Errorf("kick from group %d: %w", group.ChatID, err))
					continue
				}
			}
			if trackedByGroup[group.ChatID][telegramUserID] {
				if err := s.store.RemoveTrackedGroupMember(ctx, group.ChatID, telegramUserID); err != nil {
					return fmt.Errorf("remove tracked group member: %w", err)
				}
				delete(trackedByGroup[group.ChatID], telegramUserID)
			}
			enforcedGroups++
		}
		if enforcedGroups > 0 {
			s.emitBlocklistEnforcement(ctx, creatorID, "ok", enforcedGroups)
		}
	}
	return errors.Join(enforceErrs...)
}

func (s *CreatorBlocklistService) enforceBlockedUser(ctx context.Context, creatorID string, groups []ManagedGroup, twitchUserID string) error {
	telegramUserID, found, err := s.store.ResolveTelegramUserIDByTwitch(ctx, twitchUserID)
	if err != nil {
		return fmt.Errorf("resolve telegram user by twitch: %w", err)
	}
	if !found {
		return nil
	}
	enforcedGroups := 0
	var enforceErrs []error
	for _, group := range groups {
		if s.revoker != nil {
			if err := s.revoker.KickFromGroup(ctx, group.ChatID, telegramUserID, KickReasonBlocklist); err != nil {
				if skipReason, isSkip := KickSkipReasonOf(err); isSkip && skipReason == KickSkipReasonTargetAdmin {
					s.emitBlocklistEnforcement(ctx, creatorID, "skipped_target_admin", 1)
					s.log.Warn("blocklist kick skipped for group admin", "creator_id", creatorID, "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
					continue
				}
				s.emitBlocklistEnforcement(ctx, creatorID, outcomeFailed, 1)
				enforceErrs = append(enforceErrs, fmt.Errorf("kick from group %d: %w", group.ChatID, err))
				continue
			}
		}
		if err := s.store.RemoveTrackedGroupMember(ctx, group.ChatID, telegramUserID); err != nil {
			return fmt.Errorf("remove tracked group member: %w", err)
		}
		enforcedGroups++
	}
	if enforcedGroups > 0 {
		s.emitBlocklistEnforcement(ctx, creatorID, "ok", enforcedGroups)
	}
	return errors.Join(enforceErrs...)
}

func (s *CreatorBlocklistService) clearPendingGrace(ctx context.Context, creatorID, twitchUserID string) {
	deleter, ok := s.store.(interface {
		DeleteSubscriptionEndGrace(ctx context.Context, creatorID, twitchUserID string) error
	})
	if !ok {
		return
	}
	if err := deleter.DeleteSubscriptionEndGrace(ctx, creatorID, twitchUserID); err != nil {
		s.log.Warn("delete pending subscription-end grace for blocked user failed", "creator_id", creatorID, "twitch_user_id", twitchUserID, "error", err)
	}
}

func (s *CreatorBlocklistService) refreshCreatorAccessToken(ctx context.Context, creator Creator) (Creator, error) {
	return refreshCreatorAccessToken(ctx, creator, s.twitch, s.store, func(result string) {
		s.emitTokenRefresh(ctx, creator.ID, result)
	})
}

func (s *CreatorBlocklistService) markCreatorReconnectRequired(ctx context.Context, creator Creator, errorCode string) {
	at := clock.Now()
	transitioned, err := s.store.MarkCreatorAuthReconnectRequired(ctx, creator.ID, errorCode, at)
	if err != nil {
		s.log.Warn("mark creator auth reconnect required failed", "creator_id", creator.ID, "error", err)
		return
	}
	if !transitioned {
		return
	}
	s.emitAuthTransition(ctx, creator.ID, string(CreatorAuthHealthy), string(CreatorAuthReconnectRequired), errorCode)
	if gaugeStore, ok := s.store.(interface {
		CreatorAuthReconnectRequiredCount(context.Context) (int, error)
	}); ok && s.observer != nil {
		if count, countErr := gaugeStore.CreatorAuthReconnectRequiredCount(ctx); countErr == nil {
			s.observer.Emit(ctx, events.Event{
				Name:  events.NameCreatorsReconnectRequired,
				Count: count,
			})
		}
	}
	if s.notifier == nil {
		return
	}
	if err := s.notifier.NotifyCreatorReconnectRequired(ctx, creator); err != nil {
		s.log.Warn("notify creator reconnect required failed", "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "error", err)
		s.emitReconnectNotification(ctx, creator.ID, "failed")
		return
	}
	if err := s.store.UpdateCreatorLastReconnectNotice(ctx, creator.ID, at); err != nil {
		s.log.Warn("update creator last reconnect notice failed", "creator_id", creator.ID, "error", err)
	}
	s.emitReconnectNotification(ctx, creator.ID, "ok")
}

func (s *CreatorBlocklistService) emitAuthTransition(ctx context.Context, creatorID, from, to, reason string) {
	if s == nil || s.observer == nil {
		return
	}
	s.observer.Emit(ctx, events.Event{
		Name: events.NameCreatorAuthTransition,
		Fields: map[string]string{
			"creator_id": creatorID,
			"from":       from,
			"to":         to,
			"reason":     reason,
		},
	})
}

func (s *CreatorBlocklistService) emitReconnectNotification(ctx context.Context, creatorID, result string) {
	if s == nil || s.observer == nil {
		return
	}
	s.observer.Emit(ctx, events.Event{
		Name:    events.NameCreatorReconnectNotice,
		Outcome: result,
		Fields:  map[string]string{"creator_id": creatorID},
	})
}

func (s *CreatorBlocklistService) emitTokenRefresh(ctx context.Context, creatorID, result string) {
	if s == nil || s.observer == nil {
		return
	}
	s.observer.Emit(ctx, events.Event{
		Name:    events.NameCreatorTokenRefresh,
		Outcome: result,
		Fields:  map[string]string{"creator_id": creatorID},
	})
}

func (s *CreatorBlocklistService) emitBlocklistSync(ctx context.Context, creatorID, result string, count int) {
	if s == nil || s.observer == nil {
		return
	}
	s.observer.Emit(ctx, events.Event{
		Name:    events.NameCreatorBlocklistSync,
		Outcome: result,
		Fields:  map[string]string{"creator_id": creatorID},
		Count:   count,
	})
}

func (s *CreatorBlocklistService) emitBlocklistEnforcement(ctx context.Context, creatorID, result string, count int) {
	if s == nil || s.observer == nil || count <= 0 {
		return
	}
	s.observer.Emit(ctx, events.Event{
		Name:    events.NameCreatorBlocklistEnforcement,
		Outcome: result,
		Fields:  map[string]string{"creator_id": creatorID},
		Count:   count,
	})
}
