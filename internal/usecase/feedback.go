package usecase

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/clock"
)

// FeedbackOutcome identifies the result of a /report submission attempt.
type FeedbackOutcome string

const (
	// FeedbackOutcomeSubmitted indicates the feedback report was persisted in Redis.
	FeedbackOutcomeSubmitted FeedbackOutcome = "submitted"
	// FeedbackOutcomeEmpty indicates the user submitted an empty or whitespace-only message.
	FeedbackOutcomeEmpty FeedbackOutcome = "empty"
	// FeedbackOutcomeTooLong indicates the message exceeded core.MaxFeedbackMessageRunes.
	FeedbackOutcomeTooLong FeedbackOutcome = "too_long"
	// FeedbackOutcomeRateLimited indicates the user exceeded the per-hour submission cap.
	FeedbackOutcomeRateLimited FeedbackOutcome = "rate_limited"
	// FeedbackOutcomeFailed indicates an unexpected persistence or rate-limit store error.
	FeedbackOutcomeFailed FeedbackOutcome = "failed"
)

type feedbackStore interface {
	UserIdentity(ctx context.Context, telegramUserID int64) (core.UserIdentity, bool, error)
	OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error)
	CreateFeedbackReport(ctx context.Context, report core.FeedbackReport) (core.FeedbackReport, error)
	CountOpenFeedbackReports(ctx context.Context) (int, error)
	SetFeedbackPending(ctx context.Context, telegramUserID int64, ttl time.Duration) error
	ClearFeedbackPending(ctx context.Context, telegramUserID int64) error
	ConsumeFeedbackPending(ctx context.Context, telegramUserID int64) (bool, error)
	IsFeedbackRateLimited(ctx context.Context, telegramUserID int64, maxSubmissions int) (bool, error)
	AllowFeedbackSubmission(ctx context.Context, telegramUserID int64, maxSubmissions int, window time.Duration) (bool, error)
}

// FeedbackSubmitResult is the application-layer outcome of filing a /report message.
type FeedbackSubmitResult struct {
	Outcome FeedbackOutcome
	Report  core.FeedbackReport
}

// FeedbackUseCase coordinates /report validation, rate limiting, role tagging, and persistence.
type FeedbackUseCase struct {
	store  feedbackStore
	events events.EventSink
	now    func() time.Time
}

// NewFeedbackUseCase builds a FeedbackUseCase.
func NewFeedbackUseCase(store feedbackStore, sink events.EventSink) *FeedbackUseCase {
	return &FeedbackUseCase{
		store:  store,
		events: events.EnsureSink(sink),
		now:    clock.Now,
	}
}

// StartInteractive checks whether telegramUserID is currently rate-limited and,
// if not, arms the interactive /report prompt. It returns allowed=false when
// the user has already reached the per-window cap so they are warned before typing.
func (u *FeedbackUseCase) StartInteractive(ctx context.Context, telegramUserID int64) (bool, error) {
	limited, err := u.store.IsFeedbackRateLimited(ctx, telegramUserID, core.FeedbackRateLimitMax)
	if err != nil {
		u.emit(ctx, core.FeedbackRoleUnknown, FeedbackOutcomeFailed, -1)
		return false, fmt.Errorf("check interactive feedback rate limit: %w", err)
	}
	if limited {
		_ = u.store.ClearFeedbackPending(ctx, telegramUserID)
		u.emit(ctx, core.FeedbackRoleUnknown, FeedbackOutcomeRateLimited, -1)
		return false, nil
	}
	if err := u.store.SetFeedbackPending(ctx, telegramUserID, core.FeedbackPendingTTL); err != nil {
		u.emit(ctx, core.FeedbackRoleUnknown, FeedbackOutcomeFailed, -1)
		return false, fmt.Errorf("arm interactive feedback prompt: %w", err)
	}
	return true, nil
}

// CancelInteractive clears any armed interactive /report prompt for telegramUserID.
func (u *FeedbackUseCase) CancelInteractive(ctx context.Context, telegramUserID int64) error {
	if err := u.store.ClearFeedbackPending(ctx, telegramUserID); err != nil {
		return fmt.Errorf("cancel interactive feedback prompt: %w", err)
	}
	return nil
}

// ConsumePending atomically checks and clears an armed interactive /report prompt.
func (u *FeedbackUseCase) ConsumePending(ctx context.Context, telegramUserID int64) (bool, error) {
	ok, err := u.store.ConsumeFeedbackPending(ctx, telegramUserID)
	if err != nil {
		return false, fmt.Errorf("consume pending feedback prompt: %w", err)
	}
	return ok, nil
}

// Submit validates, throttles, tags, and stores one /report message.
func (u *FeedbackUseCase) Submit(ctx context.Context, telegramUserID int64, lang, rawMessage string) (FeedbackSubmitResult, error) {
	msg := strings.TrimSpace(rawMessage)
	if msg == "" {
		u.emit(ctx, core.FeedbackRoleUnknown, FeedbackOutcomeEmpty, -1)
		return FeedbackSubmitResult{Outcome: FeedbackOutcomeEmpty}, nil
	}
	if utf8.RuneCountInString(msg) > core.MaxFeedbackMessageRunes {
		u.emit(ctx, core.FeedbackRoleUnknown, FeedbackOutcomeTooLong, -1)
		return FeedbackSubmitResult{Outcome: FeedbackOutcomeTooLong}, nil
	}

	allowed, err := u.store.AllowFeedbackSubmission(ctx, telegramUserID, core.FeedbackRateLimitMax, core.FeedbackRateLimitWindow)
	if err != nil {
		u.emit(ctx, core.FeedbackRoleUnknown, FeedbackOutcomeFailed, -1)
		return FeedbackSubmitResult{}, fmt.Errorf("check feedback rate limit: %w", err)
	}
	if !allowed {
		_ = u.store.ClearFeedbackPending(ctx, telegramUserID)
		u.emit(ctx, core.FeedbackRoleUnknown, FeedbackOutcomeRateLimited, -1)
		return FeedbackSubmitResult{Outcome: FeedbackOutcomeRateLimited}, nil
	}

	role, twitchLogin := u.resolveSubmitterContext(ctx, telegramUserID)
	saved, err := u.store.CreateFeedbackReport(ctx, core.FeedbackReport{
		TelegramUserID: telegramUserID,
		Role:           role,
		TwitchLogin:    twitchLogin,
		Language:       lang,
		Message:        msg,
		Status:         core.FeedbackStatusOpen,
		CreatedAt:      u.now(),
	})
	if err != nil {
		u.emit(ctx, role, FeedbackOutcomeFailed, -1)
		return FeedbackSubmitResult{}, fmt.Errorf("create feedback report: %w", err)
	}
	_ = u.store.ClearFeedbackPending(ctx, telegramUserID)

	openCount := -1
	if n, countErr := u.store.CountOpenFeedbackReports(ctx); countErr == nil {
		openCount = n
	}
	u.emit(ctx, role, FeedbackOutcomeSubmitted, openCount)
	return FeedbackSubmitResult{
		Outcome: FeedbackOutcomeSubmitted,
		Report:  saved,
	}, nil
}

func (u *FeedbackUseCase) resolveSubmitterContext(ctx context.Context, telegramUserID int64) (core.FeedbackRole, string) {
	viewer, hasViewer, viewerErr := u.store.UserIdentity(ctx, telegramUserID)
	if viewerErr != nil {
		hasViewer = false
	}
	creator, hasCreator, creatorErr := u.store.OwnedCreatorForUser(ctx, telegramUserID)
	if creatorErr != nil {
		hasCreator = false
	}
	switch {
	case hasViewer && hasCreator:
		login := creator.TwitchLogin
		if login == "" {
			login = viewer.TwitchLogin
		}
		return core.FeedbackRoleBoth, login
	case hasCreator:
		return core.FeedbackRoleCreator, creator.TwitchLogin
	case hasViewer:
		return core.FeedbackRoleViewer, viewer.TwitchLogin
	default:
		return core.FeedbackRoleUnlinked, ""
	}
}

func (u *FeedbackUseCase) emit(ctx context.Context, role core.FeedbackRole, outcome FeedbackOutcome, openCount int) {
	u.events.Emit(ctx, events.Event{
		Name:    events.NameFeedbackReport,
		Outcome: string(outcome),
		Count:   openCount,
		Fields: map[string]string{
			"role": string(role),
		},
	})
}
