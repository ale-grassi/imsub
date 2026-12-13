package webapp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/usecase"
)

type creatorStatusServiceStub struct {
	ownedCreatorFn func(context.Context, int64) (core.Creator, bool, error)
	groupsFn       func(context.Context, string) ([]core.ManagedGroup, error)
	statusFn       func(context.Context, core.Creator) (core.Status, error)
}

func (s creatorStatusServiceStub) LoadOwnedCreator(ctx context.Context, telegramUserID int64) (core.Creator, bool, error) {
	return s.ownedCreatorFn(ctx, telegramUserID)
}

func (s creatorStatusServiceStub) LoadManagedGroups(ctx context.Context, creatorID string) ([]core.ManagedGroup, error) {
	return s.groupsFn(ctx, creatorID)
}

func (s creatorStatusServiceStub) LoadStatus(ctx context.Context, creator core.Creator) (core.Status, error) {
	return s.statusFn(ctx, creator)
}

func authedRequest(t *testing.T, method, path string, body []byte) *http.Request {
	t.Helper()
	raw := signInitData(t, testBotToken, defaultFields(time.Now()))
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, bodyReader)
	req.Header.Set("X-Telegram-Init-Data", raw)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func newController(t *testing.T, deps Dependencies) *Controller {
	t.Helper()
	deps.Config.TelegramBotToken = testBotToken
	return New(deps)
}

func TestHandleStatusNotRegistered(t *testing.T) {
	t.Parallel()

	uc := usecase.NewCreatorStatusUseCase(creatorStatusServiceStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) { return core.Creator{}, false, nil },
		groupsFn:       func(context.Context, string) ([]core.ManagedGroup, error) { return nil, nil },
		statusFn:       func(context.Context, core.Creator) (core.Status, error) { return core.Status{}, nil },
	}, nil)
	ctrl := newController(t, Dependencies{
		CreatorStatus: uc,
		BotUsername:   func(context.Context) string { return "@imsub_bot" },
	})

	req := authedRequest(t, http.MethodGet, "/app/creator/api/status", nil)
	rec := httptest.NewRecorder()
	ctrl.Status(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	var errResp apiErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal 404 body: %v", err)
	}
	if errResp.Error != "not_registered" || errResp.BotUsername != "imsub_bot" {
		t.Fatalf("404 body = %+v, want error=not_registered bot_username=imsub_bot", errResp)
	}
}

func TestHandleStatusOK(t *testing.T) {
	t.Parallel()

	uc := usecase.NewCreatorStatusUseCase(creatorStatusServiceStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{
				ID:                   "c1",
				TwitchLogin:          "somechannel",
				TwitchDisplayName:    "SomeChannel",
				AuthStatus:           core.CreatorAuthHealthy,
				SubscriptionEndGrace: core.SubscriptionEndGrace48h,
				BlocklistSyncEnabled: true,
			}, true, nil
		},
		groupsFn: func(context.Context, string) ([]core.ManagedGroup, error) {
			return []core.ManagedGroup{
				{ChatID: -100, GroupName: "VIP", Language: "en", Policy: core.GroupPolicyKick, SubscriptionEndGraceOverride: core.SubscriptionEndGrace72h},
				{ChatID: -200, GroupName: "General", Language: "en", Policy: core.GroupPolicyKick},
			}, nil
		},
		statusFn: func(context.Context, core.Creator) (core.Status, error) {
			return core.Status{SubscriberCount: 42, HasSubscriberCount: true}, nil
		},
	}, nil)
	ctrl := newController(t, Dependencies{CreatorStatus: uc})

	req := authedRequest(t, http.MethodGet, "/app/creator/api/status", nil)
	rec := httptest.NewRecorder()
	ctrl.Status(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp statusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.HasCreator || resp.Creator == nil || resp.Creator.TwitchLogin != "somechannel" {
		t.Fatalf("resp = %+v", resp)
	}
	if len(resp.Groups) != 2 || resp.Groups[0].Policy != "kick" {
		t.Fatalf("groups = %+v", resp.Groups)
	}
	if resp.Groups[0].SubscriptionEndGrace != "72h" {
		t.Fatalf("groups[0] grace override = %q, want %q", resp.Groups[0].SubscriptionEndGrace, "72h")
	}
	if resp.Groups[1].SubscriptionEndGrace != "" {
		t.Fatalf("groups[1] grace override = %q, want empty (inherit)", resp.Groups[1].SubscriptionEndGrace)
	}
	if resp.Creator.SubscriptionEndGrace != "48h" {
		t.Fatalf("creator grace default = %q, want %q", resp.Creator.SubscriptionEndGrace, "48h")
	}
	if resp.SubscriberCount == nil || *resp.SubscriberCount != 42 {
		t.Fatalf("subscriber count = %v, want 42", resp.SubscriberCount)
	}
}

func TestHandleStatusRequiresAuth(t *testing.T) {
	t.Parallel()

	uc := usecase.NewCreatorStatusUseCase(creatorStatusServiceStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) { return core.Creator{}, false, nil },
		groupsFn:       func(context.Context, string) ([]core.ManagedGroup, error) { return nil, nil },
		statusFn:       func(context.Context, core.Creator) (core.Status, error) { return core.Status{}, nil },
	}, nil)
	ctrl := newController(t, Dependencies{CreatorStatus: uc})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator/api/status", nil)
	rec := httptest.NewRecorder()
	ctrl.Status(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

type fakeGroupMemberCounter struct {
	tracked   map[int64]int
	untracked map[int64]int
}

func (f fakeGroupMemberCounter) CountTrackedGroupMembers(_ context.Context, chatID int64) (int, error) {
	return f.tracked[chatID], nil
}

func (f fakeGroupMemberCounter) CountUntrackedGroupMembers(_ context.Context, chatID int64) (int, error) {
	return f.untracked[chatID], nil
}

func TestHandleStatusIncludesMemberCountsSyncAndLanguage(t *testing.T) {
	t.Parallel()

	syncAt := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	uc := usecase.NewCreatorStatusUseCase(creatorStatusServiceStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{
				ID:                   "c1",
				TwitchLogin:          "somechannel",
				TwitchDisplayName:    "SomeChannel",
				AuthStatus:           core.CreatorAuthHealthy,
				BlocklistSyncEnabled: true,
			}, true, nil
		},
		groupsFn: func(context.Context, string) ([]core.ManagedGroup, error) {
			return []core.ManagedGroup{
				{ChatID: -100, GroupName: "VIP", Language: "it", Policy: core.GroupPolicyObserve},
			}, nil
		},
		statusFn: func(context.Context, core.Creator) (core.Status, error) {
			return core.Status{
				SubscriberCount:    12,
				HasSubscriberCount: true,
				BannedUserCount:    3,
				HasBannedUserCount: true,
				LastSyncAt:         syncAt,
			}, nil
		},
	}, nil)
	ctrl := newController(t, Dependencies{
		CreatorStatus: uc,
		BotUsername:   func(context.Context) string { return " @imsub_bot " },
		GroupMemberCounter: fakeGroupMemberCounter{
			tracked:   map[int64]int{-100: 9},
			untracked: map[int64]int{-100: 2},
		},
	})

	req := authedRequest(t, http.MethodGet, "/app/creator/api/status", nil)
	rec := httptest.NewRecorder()
	ctrl.Status(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	var resp statusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Language == "" {
		t.Fatal("Language = empty, want normalized language")
	}
	if resp.BotUsername != "imsub_bot" {
		t.Fatalf("BotUsername = %q, want %q", resp.BotUsername, "imsub_bot")
	}
	if resp.BannedUserCount == nil || *resp.BannedUserCount != 3 {
		t.Fatalf("BannedUserCount = %v, want 3", resp.BannedUserCount)
	}
	if resp.LastSyncAt == nil || *resp.LastSyncAt != syncAt.Format(time.RFC3339) {
		t.Fatalf("LastSyncAt = %v, want %q", resp.LastSyncAt, syncAt.Format(time.RFC3339))
	}
	if len(resp.Groups) != 1 || resp.Groups[0].TrackedCount == nil || *resp.Groups[0].TrackedCount != 9 || resp.Groups[0].UntrackedCount == nil || *resp.Groups[0].UntrackedCount != 2 {
		t.Fatalf("group counts = %+v, want tracked=9 untracked=2", resp.Groups)
	}
}
