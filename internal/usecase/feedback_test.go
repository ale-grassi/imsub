package usecase

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
)

type feedbackStoreStub struct {
	viewer         core.UserIdentity
	hasViewer      bool
	creator        core.Creator
	hasCreator     bool
	allow          bool
	rateLimited    bool
	rateErr        error
	createErr      error
	openCount      int
	pending        bool
	created        []core.FeedbackReport
	clearedPending int
}

func (s *feedbackStoreStub) UserIdentity(context.Context, int64) (core.UserIdentity, bool, error) {
	return s.viewer, s.hasViewer, nil
}

func (s *feedbackStoreStub) OwnedCreatorForUser(context.Context, int64) (core.Creator, bool, error) {
	return s.creator, s.hasCreator, nil
}

func (s *feedbackStoreStub) CreateFeedbackReport(_ context.Context, r core.FeedbackReport) (core.FeedbackReport, error) {
	if s.createErr != nil {
		return core.FeedbackReport{}, s.createErr
	}
	r.ID = "rpt-1"
	s.created = append(s.created, r)
	s.openCount++
	return r, nil
}

func (s *feedbackStoreStub) CountOpenFeedbackReports(context.Context) (int, error) {
	return s.openCount, nil
}

func (s *feedbackStoreStub) SetFeedbackPending(context.Context, int64, time.Duration) error {
	s.pending = true
	return nil
}

func (s *feedbackStoreStub) ClearFeedbackPending(context.Context, int64) error {
	s.pending = false
	s.clearedPending++
	return nil
}

func (s *feedbackStoreStub) ConsumeFeedbackPending(context.Context, int64) (bool, error) {
	was := s.pending
	s.pending = false
	return was, nil
}

func (s *feedbackStoreStub) IsFeedbackRateLimited(context.Context, int64, int) (bool, error) {
	if s.rateErr != nil {
		return false, s.rateErr
	}
	return s.rateLimited, nil
}

func (s *feedbackStoreStub) AllowFeedbackSubmission(context.Context, int64, int, time.Duration) (bool, error) {
	if s.rateErr != nil {
		return false, s.rateErr
	}
	return s.allow, nil
}

type feedbackObserverStub struct {
	events []events.Event
}

func (o *feedbackObserverStub) Emit(_ context.Context, evt events.Event) {
	o.events = append(o.events, evt)
}

func TestFeedbackUseCaseSubmitValidationAndThrottling(t *testing.T) {
	t.Parallel()

	t.Run("empty_does_not_hit_store_and_emits_unknown_role", func(t *testing.T) {
		t.Parallel()
		store := &feedbackStoreStub{allow: true}
		obs := &feedbackObserverStub{}
		uc := NewFeedbackUseCase(store, obs)
		got, err := uc.Submit(t.Context(), 10, "en", "   \n\t ")
		if err != nil || got.Outcome != FeedbackOutcomeEmpty || len(store.created) != 0 {
			t.Fatalf("Submit(empty) = (%+v, %v), created=%d", got, err, len(store.created))
		}
		if len(obs.events) != 1 || obs.events[0].Fields["role"] != "unknown" || obs.events[0].Outcome != "empty" {
			t.Fatalf("events = %+v, want role=unknown outcome=empty", obs.events)
		}
	})

	t.Run("too_long_rejected_with_unknown_role", func(t *testing.T) {
		t.Parallel()
		store := &feedbackStoreStub{allow: true}
		obs := &feedbackObserverStub{}
		uc := NewFeedbackUseCase(store, obs)
		got, err := uc.Submit(t.Context(), 10, "en", strings.Repeat("a", core.MaxFeedbackMessageRunes+1))
		if err != nil || got.Outcome != FeedbackOutcomeTooLong || len(store.created) != 0 {
			t.Fatalf("Submit(too_long) = (%+v, %v), created=%d", got, err, len(store.created))
		}
		if len(obs.events) != 1 || obs.events[0].Fields["role"] != "unknown" || obs.events[0].Outcome != "too_long" {
			t.Fatalf("events = %+v, want role=unknown outcome=too_long", obs.events)
		}
	})

	t.Run("rate_limited_on_start_and_submit", func(t *testing.T) {
		t.Parallel()
		store := &feedbackStoreStub{allow: false, rateLimited: true, pending: true}
		obs := &feedbackObserverStub{}
		uc := NewFeedbackUseCase(store, obs)

		allowed, err := uc.StartInteractive(t.Context(), 10)
		if err != nil || allowed || store.pending {
			t.Fatalf("StartInteractive(rate_limited) = (%t, %v), pending=%t", allowed, err, store.pending)
		}
		got, err := uc.Submit(t.Context(), 10, "en", "Great bot!")
		if err != nil || got.Outcome != FeedbackOutcomeRateLimited || store.pending {
			t.Fatalf("Submit(rate_limited) = (%+v, %v), pending=%t", got, err, store.pending)
		}
		if len(obs.events) != 2 || obs.events[0].Fields["role"] != "unknown" || obs.events[1].Outcome != "rate_limited" {
			t.Fatalf("events = %+v", obs.events)
		}
	})

	t.Run("store_error_emits_failed_with_resolved_role", func(t *testing.T) {
		t.Parallel()
		store := &feedbackStoreStub{
			allow:     true,
			hasViewer: true,
			viewer:    core.UserIdentity{TwitchLogin: "viewer_login"},
			createErr: errors.New("redis down"),
		}
		obs := &feedbackObserverStub{}
		uc := NewFeedbackUseCase(store, obs)

		if _, err := uc.Submit(t.Context(), 42, "en", "Something broke"); err == nil {
			t.Fatal("Submit() error = nil, want store error")
		}
		if len(obs.events) != 1 || obs.events[0].Fields["role"] != "viewer" || obs.events[0].Outcome != "failed" {
			t.Fatalf("events = %+v, want role=viewer outcome=failed", obs.events)
		}
	})

	t.Run("submits_and_tags_role_and_emits_event", func(t *testing.T) {
		t.Parallel()
		store := &feedbackStoreStub{
			allow:      true,
			hasViewer:  true,
			viewer:     core.UserIdentity{TwitchLogin: "viewer_login"},
			hasCreator: true,
			creator:    core.Creator{ID: "c1", TwitchLogin: "creator_login"},
		}
		obs := &feedbackObserverStub{}
		uc := NewFeedbackUseCase(store, obs)
		got, err := uc.Submit(t.Context(), 42, "it", "  Bellissimo bot!  ")
		if err != nil || got.Outcome != FeedbackOutcomeSubmitted {
			t.Fatalf("Submit() = (%+v, %v)", got, err)
		}
		if got.Report.ID != "rpt-1" || got.Report.Role != core.FeedbackRoleBoth || got.Report.TwitchLogin != "creator_login" || got.Report.Message != "Bellissimo bot!" {
			t.Fatalf("saved report = %+v", got.Report)
		}
		if len(obs.events) != 1 || obs.events[0].Name != events.NameFeedbackReport || obs.events[0].Outcome != "submitted" || obs.events[0].Count != 1 || obs.events[0].Fields["role"] != "both" {
			t.Fatalf("events = %+v", obs.events)
		}
	})
}
