package core

import (
	"context"
	"fmt"
	"time"

	"imsub/internal/platform/i18n"
)

type subscriptionStore interface {
	RemoveCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) error
	Creator(ctx context.Context, creatorID string) (Creator, bool, error)
	ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]ManagedGroup, error)
	RemoveUserCreatorByTwitch(ctx context.Context, twitchUserID, creatorID string) (telegramUserID int64, found bool, err error)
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
		now:   func() time.Time { return time.Now().UTC() },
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

// ProcessEnd applies subscriber-end effects and returns raw domain outcomes.
// Each managed group's effective grace (its own override, or the creator's
// default) determines whether it's kicked immediately or bucketed into a
// delayed-removal window; different groups can land in different buckets for
// the same event.
func (s *SubscriptionService) ProcessEnd(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID string) (EndResult, error) {
	if err := s.store.RemoveCreatorSubscriber(ctx, broadcasterID, twitchUserID); err != nil {
		return EndResult{}, fmt.Errorf("remove creator subscriber: %w", err)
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

	immediateChatIDs := make([]int64, 0, len(groups))
	graceChatIDsByDuration := make(map[SubscriptionEndGrace][]int64)
	for _, group := range groups {
		effective := group.EffectiveSubscriptionEndGrace(creator)
		if effective.Enabled() {
			graceChatIDsByDuration[effective] = append(graceChatIDsByDuration[effective], group.ChatID)
			continue
		}
		immediateChatIDs = append(immediateChatIDs, group.ChatID)
	}

	out := EndResult{
		Found:                 true,
		ImmediateGroupChatIDs: immediateChatIDs,
		BroadcasterLogin:      broadcasterLogin,
	}

	var (
		telegramUserID int64
		found          bool
	)
	if len(graceChatIDsByDuration) > 0 {
		telegramUserID, found, err = s.store.ResolveTelegramUserIDByTwitch(ctx, twitchUserID)
		if err != nil {
			return EndResult{}, fmt.Errorf("resolve telegram user by twitch: %w", err)
		}
		if !found {
			return EndResult{Found: false}, nil
		}
		now := s.now()
		for _, grace := range AllSubscriptionEndGraceDurations {
			chatIDs, ok := graceChatIDsByDuration[grace]
			if !ok {
				continue
			}
			out.GraceBuckets = append(out.GraceBuckets, GraceBucket{
				Grace:   grace,
				ChatIDs: chatIDs,
				DueAt:   now.Add(grace.Duration()),
			})
		}
	} else {
		telegramUserID, found, err = s.store.RemoveUserCreatorByTwitch(ctx, twitchUserID, broadcasterID)
		if err != nil {
			return EndResult{}, fmt.Errorf("remove user creator by twitch: %w", err)
		}
		if !found {
			return EndResult{Found: false}, nil
		}
	}
	// God-listed users keep global access even after subscriber-derived access is
	// revoked. The store mutations above are still intentional: subscription
	// state should be cleaned up, but downstream kicks and notifications must be
	// suppressed for these operator-bypassed accounts.
	if s.god != nil && s.god.IsGodTelegramUser(telegramUserID) {
		return EndResult{Found: false}, nil
	}

	identity, hasIdentity, err := s.store.UserIdentity(ctx, telegramUserID)
	if err != nil {
		return EndResult{}, fmt.Errorf("load user identity: %w", err)
	}
	out.TelegramUserID = telegramUserID
	if hasIdentity {
		out.IdentityLanguage = identity.Language
		out.HasIdentityLang = identity.Language != ""
	}
	return out, nil
}

// PrepareEnd converts subscriber-end outcomes into transport-ready data.
func (s *SubscriptionService) PrepareEnd(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string) (PreparedEnd, error) {
	res, err := s.ProcessEnd(ctx, broadcasterID, broadcasterLogin, twitchUserID)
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

	for _, bucket := range res.GraceBuckets {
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
	}

	return PreparedEnd{
		Found:                 true,
		TelegramUserID:        res.TelegramUserID,
		ImmediateGroupChatIDs: res.ImmediateGroupChatIDs,
		GraceBuckets:          res.GraceBuckets,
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
