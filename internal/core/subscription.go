package core

import (
	"context"
	"fmt"
	"imsub/internal/platform/clock"
	"time"

	"imsub/internal/platform/i18n"
)

type subscriptionStore interface {
	IsCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) (bool, error)
	RemoveCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) error
	Creator(ctx context.Context, creatorID string) (Creator, bool, error)
	ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]ManagedGroup, error)
	ResolveTelegramUserIDByTwitch(ctx context.Context, twitchUserID string) (telegramUserID int64, found bool, err error)
	UserIdentity(ctx context.Context, telegramUserID int64) (UserIdentity, bool, error)
	UpsertSubscriptionEndGrace(ctx context.Context, job PendingSubscriptionEndGrace) (PendingSubscriptionEndGrace, error)
	DeleteSubscriptionEndGrace(ctx context.Context, creatorID, twitchUserID string) error
}

// SubscriptionService handles subscriber-end processing and derived notifications.
type SubscriptionService struct {
	store subscriptionStore
	now   func() time.Time
	god   *GodAccessChecker
}

// NewSubscriptionService creates a subscription service.
func NewSubscriptionService(store subscriptionStore, god *GodAccessChecker) *SubscriptionService {
	return &SubscriptionService{
		store: store,
		now:   clock.Now,
		god:   god,
	}
}

// EndResult captures the direct result of processing a sub-end event.
type EndResult struct {
	Found                 bool
	TelegramUserID        int64
	ImmediateGroupChatIDs []int64
	GraceBuckets          []GraceBucket
	BroadcasterLogin      string
	IdentityLanguage      string
	HasIdentityLang       bool
}

// PreparedEnd is transport-ready data for subscription-end side effects.
type PreparedEnd struct {
	Found                 bool
	TelegramUserID        int64
	ImmediateGroupChatIDs []int64
	GraceBuckets          []GraceBucket
	Language              string
	BroadcasterLogin      string
	ViewerLogin           string
}

// ProcessEnd applies subscriber-end effects from an EventSub webhook and
// returns raw domain outcomes. Tracked group membership is removed by the
// transport caller only after each group kick succeeds so transient kick
// errors remain retryable by subscriber reconciliation.
func (s *SubscriptionService) ProcessEnd(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID string) (EndResult, error) {
	return s.processEndInternal(ctx, broadcasterID, broadcasterLogin, twitchUserID, false)
}

func (s *SubscriptionService) processEndInternal(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID string, fromReconcile bool) (EndResult, error) {
	if fromReconcile {
		isSub, err := s.store.IsCreatorSubscriber(ctx, broadcasterID, twitchUserID)
		if err != nil {
			return EndResult{}, fmt.Errorf("recheck creator subscriber: %w", err)
		}
		if isSub {
			return EndResult{Found: false}, nil
		}
	} else {
		if err := s.store.RemoveCreatorSubscriber(ctx, broadcasterID, twitchUserID); err != nil {
			return EndResult{}, fmt.Errorf("remove creator subscriber: %w", err)
		}
	}

	creator, creatorFound, err := s.store.Creator(ctx, broadcasterID)
	if err != nil {
		return EndResult{}, fmt.Errorf("load creator: %w", err)
	}
	if broadcasterLogin == "" && creatorFound {
		broadcasterLogin = creator.TwitchLogin
	}
	groups, err := s.store.ListManagedGroupsByCreator(ctx, broadcasterID)
	if err != nil {
		return EndResult{}, fmt.Errorf("list managed groups by creator: %w", err)
	}

	telegramUserID, found, err := s.store.ResolveTelegramUserIDByTwitch(ctx, twitchUserID)
	if err != nil {
		return EndResult{}, fmt.Errorf("resolve telegram user by twitch: %w", err)
	}
	if !found {
		return EndResult{Found: false}, nil
	}
	// God-listed users keep global access even after subscriber-derived access is
	// revoked. Subscriber removal above still runs for webhook events, while
	// downstream kicks and notifications are suppressed.
	if s.god != nil && s.god.IsGodTelegramUser(telegramUserID) {
		return EndResult{Found: false}, nil
	}

	identity, hasIdentity, err := s.store.UserIdentity(ctx, telegramUserID)
	if err != nil {
		return EndResult{}, fmt.Errorf("load user identity: %w", err)
	}

	now := s.now()
	out := EndResult{
		Found:            true,
		TelegramUserID:   telegramUserID,
		BroadcasterLogin: broadcasterLogin,
	}
	byGrace := make(map[SubscriptionEndGrace][]int64)
	for _, group := range groups {
		eff := group.EffectiveSubscriptionEndGrace(creator)
		if eff.Enabled() {
			byGrace[eff] = append(byGrace[eff], group.ChatID)
			continue
		}
		out.ImmediateGroupChatIDs = append(out.ImmediateGroupChatIDs, group.ChatID)
	}
	for _, grace := range AllSubscriptionEndGraceDurations {
		chatIDs := byGrace[grace]
		if len(chatIDs) == 0 {
			continue
		}
		out.GraceBuckets = append(out.GraceBuckets, GraceBucket{
			Grace:   grace,
			ChatIDs: chatIDs,
			DueAt:   now.Add(grace.Duration()),
		})
	}
	if hasIdentity {
		out.IdentityLanguage = identity.Language
		out.HasIdentityLang = identity.Language != ""
	}
	return out, nil
}

// PrepareEnd converts webhook subscriber-end outcomes into transport-ready data.
func (s *SubscriptionService) PrepareEnd(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string) (PreparedEnd, error) {
	return s.prepareEndInternal(ctx, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin, false)
}

// PrepareEndFromReconcile converts reconciliation-detected lapsed subscriptions
// into transport-ready data without mutating the subscriber set (preventing
// TOCTOU deletion of a concurrent channel.subscribe event).
func (s *SubscriptionService) PrepareEndFromReconcile(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string) (PreparedEnd, error) {
	return s.prepareEndInternal(ctx, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin, true)
}

func (s *SubscriptionService) prepareEndInternal(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string, fromReconcile bool) (PreparedEnd, error) {
	res, err := s.processEndInternal(ctx, broadcasterID, broadcasterLogin, twitchUserID, fromReconcile)
	if err != nil {
		return PreparedEnd{}, fmt.Errorf("process end: %w", err)
	}
	if !res.Found {
		return PreparedEnd{Found: false}, nil
	}

	lang := "en"
	if res.HasIdentityLang {
		lang = i18n.NormalizeLanguage(res.IdentityLanguage)
	}

	if len(res.GraceBuckets) > 0 && fromReconcile {
		isSub, checkErr := s.store.IsCreatorSubscriber(ctx, broadcasterID, twitchUserID)
		if checkErr != nil {
			return PreparedEnd{}, fmt.Errorf("recheck creator subscriber before grace: %w", checkErr)
		}
		if isSub {
			return PreparedEnd{Found: false}, nil
		}
	}
	bucketChecker, hasBucketChecker := s.store.(interface {
		HasSubscriptionEndGraceJobForBucket(ctx context.Context, creatorID, twitchUserID string, grace SubscriptionEndGrace) (bool, error)
	})
	scheduledBuckets := make([]GraceBucket, 0, len(res.GraceBuckets))
	for _, bucket := range res.GraceBuckets {
		if fromReconcile && hasBucketChecker {
			exists, checkErr := bucketChecker.HasSubscriptionEndGraceJobForBucket(ctx, broadcasterID, twitchUserID, bucket.Grace)
			if checkErr != nil {
				return PreparedEnd{}, fmt.Errorf("check existing subscription-end grace bucket: %w", checkErr)
			}
			if exists {
				continue
			}
		}
		if _, err := s.store.UpsertSubscriptionEndGrace(ctx, PendingSubscriptionEndGrace{
			CreatorID:      broadcasterID,
			CreatorLogin:   res.BroadcasterLogin,
			TwitchUserID:   twitchUserID,
			TelegramUserID: res.TelegramUserID,
			ViewerLogin:    twitchLogin,
			Language:       lang,
			Grace:          bucket.Grace,
			DueAt:          bucket.DueAt,
		}); err != nil {
			return PreparedEnd{}, fmt.Errorf("upsert subscription-end grace: %w", err)
		}
		scheduledBuckets = append(scheduledBuckets, bucket)
	}

	return PreparedEnd{
		Found:                 true,
		TelegramUserID:        res.TelegramUserID,
		ImmediateGroupChatIDs: res.ImmediateGroupChatIDs,
		GraceBuckets:          scheduledBuckets,
		Language:              lang,
		BroadcasterLogin:      res.BroadcasterLogin,
		ViewerLogin:           twitchLogin,
	}, nil
}

// CancelGrace removes any pending delayed subscription-end removal for the
// creator/viewer pair.
func (s *SubscriptionService) CancelGrace(ctx context.Context, broadcasterID, twitchUserID string) error {
	if err := s.store.DeleteSubscriptionEndGrace(ctx, broadcasterID, twitchUserID); err != nil {
		return fmt.Errorf("delete subscription-end grace: %w", err)
	}
	return nil
}
