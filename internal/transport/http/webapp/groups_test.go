package webapp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"imsub/internal/core"
	"imsub/internal/usecase"
)

type groupsStoreStub struct {
	ownedCreatorFn       func(context.Context, int64) (core.Creator, bool, error)
	groupByChatFn        func(context.Context, int64) (core.ManagedGroup, bool, error)
	upsertFn             func(context.Context, core.ManagedGroup) error
	updateJoinAlertsFn   func(context.Context, int64, bool) error
	trackedMemberIDsFn   func(context.Context, int64) ([]int64, error)
	createCleanupJobFn   func(context.Context, core.MemberCleanupJob) (core.MemberCleanupJob, error)
	deleteManagedGroupFn func(context.Context, int64) error
}

func (s groupsStoreStub) OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error) {
	return s.ownedCreatorFn(ctx, ownerTelegramID)
}

func (s groupsStoreStub) ManagedGroupByChatID(ctx context.Context, chatID int64) (core.ManagedGroup, bool, error) {
	return s.groupByChatFn(ctx, chatID)
}

func (s groupsStoreStub) UpsertManagedGroup(ctx context.Context, group core.ManagedGroup) error {
	return s.upsertFn(ctx, group)
}

func (s groupsStoreStub) UpdateManagedGroupAdminJoinAlertsDisabled(ctx context.Context, chatID int64, disabled bool) error {
	if s.updateJoinAlertsFn != nil {
		return s.updateJoinAlertsFn(ctx, chatID, disabled)
	}
	return nil
}

func (s groupsStoreStub) ListTrackedGroupMemberIDs(ctx context.Context, chatID int64) ([]int64, error) {
	return s.trackedMemberIDsFn(ctx, chatID)
}

func (s groupsStoreStub) CreateMemberCleanupJob(ctx context.Context, job core.MemberCleanupJob) (core.MemberCleanupJob, error) {
	return s.createCleanupJobFn(ctx, job)
}

func (s groupsStoreStub) DeleteManagedGroup(ctx context.Context, chatID int64) error {
	return s.deleteManagedGroupFn(ctx, chatID)
}

func newTestGroupsStore(creatorID string, group core.ManagedGroup, groupFound bool) groupsStoreStub {
	return groupsStoreStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: creatorID}, true, nil
		},
		groupByChatFn: func(context.Context, int64) (core.ManagedGroup, bool, error) {
			return group, groupFound, nil
		},
		upsertFn:             func(context.Context, core.ManagedGroup) error { return nil },
		trackedMemberIDsFn:   func(context.Context, int64) ([]int64, error) { return nil, nil },
		createCleanupJobFn:   func(_ context.Context, job core.MemberCleanupJob) (core.MemberCleanupJob, error) { return job, nil },
		deleteManagedGroupFn: func(context.Context, int64) error { return nil },
	}
}

func requestWithChatID(t *testing.T, method, path, chatID string, body []byte) *http.Request {
	t.Helper()
	req := authedRequest(t, method, path, body)
	req.SetPathValue("chatID", chatID)
	return req
}

func TestHandleGroupPolicyUpdated(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1", Policy: core.GroupPolicyObserve}, true)
	uc := usecase.NewGroupPolicyUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupPolicy: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/policy", "-100", []byte(`{"policy":"kick"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupPolicy(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"updated"`) {
		t.Fatalf("body = %s, want updated outcome", rec.Body.String())
	}
}

func TestHandleGroupPolicyNotManaged(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{}, false)
	uc := usecase.NewGroupPolicyUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupPolicy: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/policy", "-100", []byte(`{"policy":"kick"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupPolicy(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestHandleGroupPolicyNotOwner(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "someone-else", Policy: core.GroupPolicyObserve}, true)
	uc := usecase.NewGroupPolicyUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupPolicy: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/policy", "-100", []byte(`{"policy":"kick"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupPolicy(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHandleGroupPolicyMalformedBody(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
	uc := usecase.NewGroupPolicyUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupPolicy: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/policy", "-100", []byte(`not-json`))
	rec := httptest.NewRecorder()
	ctrl.GroupPolicy(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandleGroupPolicyInvalidChatID(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{}, false)
	uc := usecase.NewGroupPolicyUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupPolicy: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/abc/policy", "abc", []byte(`{"policy":"kick"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupPolicy(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandleGroupGraceUpdated(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
	uc := usecase.NewGroupGraceUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupGrace: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/grace", "-100", []byte(`{"grace":"72h"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupGrace(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"updated"`) {
		t.Fatalf("body = %s, want updated outcome", rec.Body.String())
	}
}

func TestHandleGroupGraceClearsToInherit(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1", SubscriptionEndGraceOverride: core.SubscriptionEndGrace24h}, true)
	uc := usecase.NewGroupGraceUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupGrace: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/grace", "-100", []byte(`{"grace":""}`))
	rec := httptest.NewRecorder()
	ctrl.GroupGrace(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"updated"`) {
		t.Fatalf("body = %s, want updated outcome", rec.Body.String())
	}
}

func TestHandleGroupGraceNotOwner(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "someone-else"}, true)
	uc := usecase.NewGroupGraceUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupGrace: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/grace", "-100", []byte(`{"grace":"24h"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupGrace(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHandleGroupGraceMalformedBody(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
	uc := usecase.NewGroupGraceUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupGrace: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/grace", "-100", []byte(`not-json`))
	rec := httptest.NewRecorder()
	ctrl.GroupGrace(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandleGroupLanguageUpdated(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1", Language: "en"}, true)
	uc := usecase.NewGroupLanguageUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupLanguage: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/language", "-100", []byte(`{"language":"it"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupLanguage(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleGroupMemberTagsUpdated(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1", MemberTagSyncEnabled: false}, true)
	uc := usecase.NewGroupMemberTagUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupMemberTags: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/member-tags", "-100", []byte(`{"enabled":true}`))
	rec := httptest.NewRecorder()
	ctrl.GroupMemberTags(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleGroupJoinAlertsUpdatedAndNotOwner(t *testing.T) {
	t.Parallel()

	t.Run("updated", func(t *testing.T) {
		t.Parallel()
		var savedChatID int64
		var savedDisabled bool
		store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
		store.updateJoinAlertsFn = func(_ context.Context, chatID int64, disabled bool) error {
			savedChatID = chatID
			savedDisabled = disabled
			return nil
		}
		ctrl := newController(t, Dependencies{GroupJoinAlerts: usecase.NewGroupJoinAlertsUpdateUseCase(store, nil)})
		req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/join-alerts", "-100", []byte(`{"enabled":false}`))
		rec := httptest.NewRecorder()
		ctrl.GroupJoinAlerts(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"updated"`) {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		if savedChatID != -100 || !savedDisabled {
			t.Fatalf("saved=(%d,%t), want (-100,true)", savedChatID, savedDisabled)
		}
	})

	t.Run("unchanged", func(t *testing.T) {
		t.Parallel()
		store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1", AdminJoinAlertsDisabled: false}, true)
		ctrl := newController(t, Dependencies{GroupJoinAlerts: usecase.NewGroupJoinAlertsUpdateUseCase(store, nil)})
		req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/join-alerts", "-100", []byte(`{"enabled":true}`))
		rec := httptest.NewRecorder()
		ctrl.GroupJoinAlerts(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unchanged"`) {
			t.Fatalf("status=%d body=%s, want 200 unchanged", rec.Code, rec.Body.String())
		}
	})

	t.Run("not_owner", func(t *testing.T) {
		t.Parallel()
		store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -200, CreatorID: "c2"}, true)
		ctrl := newController(t, Dependencies{GroupJoinAlerts: usecase.NewGroupJoinAlertsUpdateUseCase(store, nil)})
		req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-200/join-alerts", "-200", []byte(`{"enabled":false}`))
		rec := httptest.NewRecorder()
		ctrl.GroupJoinAlerts(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("not-owner status=%d body=%s, want 403", rec.Code, rec.Body.String())
		}
	})

	t.Run("not_managed", func(t *testing.T) {
		t.Parallel()
		store := newTestGroupsStore("c1", core.ManagedGroup{}, false)
		ctrl := newController(t, Dependencies{GroupJoinAlerts: usecase.NewGroupJoinAlertsUpdateUseCase(store, nil)})
		req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-300/join-alerts", "-300", []byte(`{"enabled":false}`))
		rec := httptest.NewRecorder()
		ctrl.GroupJoinAlerts(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("not-managed status=%d body=%s, want 404", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid_body", func(t *testing.T) {
		t.Parallel()
		store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
		ctrl := newController(t, Dependencies{GroupJoinAlerts: usecase.NewGroupJoinAlertsUpdateUseCase(store, nil)})
		req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/join-alerts", "-100", []byte(`{not-json`))
		rec := httptest.NewRecorder()
		ctrl.GroupJoinAlerts(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid-body status=%d body=%s, want 400", rec.Code, rec.Body.String())
		}
	})

	t.Run("service_unavailable", func(t *testing.T) {
		t.Parallel()
		ctrl := newController(t, Dependencies{})
		req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/join-alerts", "-100", []byte(`{"enabled":false}`))
		rec := httptest.NewRecorder()
		ctrl.GroupJoinAlerts(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("unconfigured status=%d body=%s, want 503", rec.Code, rec.Body.String())
		}
	})
}

func TestHandleGroupUnregisterUnregistered(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
	uc := usecase.NewGroupUnregistrationUseCase(store, nil, core.NewGodAccessChecker(), nil)
	ctrl := newController(t, Dependencies{GroupUnregister: uc})

	req := requestWithChatID(t, http.MethodDelete, "/app/creator/api/groups/-100", "-100", []byte(`{"action":"keep_members"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupUnregister(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unregistered"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleGroupUnregisterInvalidAction(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
	uc := usecase.NewGroupUnregistrationUseCase(store, nil, core.NewGodAccessChecker(), nil)
	ctrl := newController(t, Dependencies{GroupUnregister: uc})

	req := requestWithChatID(t, http.MethodDelete, "/app/creator/api/groups/-100", "-100", []byte(`{"action":"delete_everything"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupUnregister(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandleGroupPolicyRejectsInvalidPolicy(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
	uc := usecase.NewGroupPolicyUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupPolicy: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/policy", "-100", []byte(`{"policy":"bogus"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupPolicy(rec, req)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_policy"`) {
		t.Fatalf("status=%d body=%s, want 400 invalid_policy", rec.Code, rec.Body.String())
	}
}

func TestHandleGroupGraceRejectsInvalidGrace(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
	uc := usecase.NewGroupGraceUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupGrace: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/grace", "-100", []byte(`{"grace":"999h"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupGrace(rec, req)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_grace"`) {
		t.Fatalf("status=%d body=%s, want 400 invalid_grace", rec.Code, rec.Body.String())
	}
}

func TestHandleGroupLanguageRejectsInvalidLanguage(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1"}, true)
	uc := usecase.NewGroupLanguageUpdateUseCase(store, nil)
	ctrl := newController(t, Dependencies{GroupLanguage: uc})

	req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/language", "-100", []byte(`{"language":"klingon"}`))
	rec := httptest.NewRecorder()
	ctrl.GroupLanguage(rec, req)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_language"`) {
		t.Fatalf("status=%d body=%s, want 400 invalid_language", rec.Code, rec.Body.String())
	}
}

func TestHandleGroupMemberTagsChecksPermissionAndDispatchesSyncHook(t *testing.T) {
	t.Parallel()

	store := newTestGroupsStore("c1", core.ManagedGroup{ChatID: -100, CreatorID: "c1", MemberTagSyncEnabled: false}, true)
	uc := usecase.NewGroupMemberTagUpdateUseCase(store, nil)

	t.Run("missing_bot_permission", func(t *testing.T) {
		t.Parallel()
		ctrl := newController(t, Dependencies{
			GroupMemberTags: uc,
			CanManageTags:   func(context.Context, int64) (bool, error) { return false, nil },
		})
		req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/member-tags", "-100", []byte(`{"enabled":true}`))
		rec := httptest.NewRecorder()
		ctrl.GroupMemberTags(rec, req)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"missing_bot_permission"`) {
			t.Fatalf("status=%d body=%s, want 409 missing_bot_permission", rec.Code, rec.Body.String())
		}
	})

	t.Run("dispatches_sync_on_enable", func(t *testing.T) {
		t.Parallel()
		var hookChatID int64
		var hookEnabled, hookCalled bool
		ctrl := newController(t, Dependencies{
			GroupMemberTags: uc,
			CanManageTags:   func(context.Context, int64) (bool, error) { return true, nil },
			OnMemberTagsChanged: func(_ context.Context, chatID int64, enabled bool) {
				hookCalled = true
				hookChatID = chatID
				hookEnabled = enabled
			},
		})
		req := requestWithChatID(t, http.MethodPut, "/app/creator/api/groups/-100/member-tags", "-100", []byte(`{"enabled":true}`))
		rec := httptest.NewRecorder()
		ctrl.GroupMemberTags(rec, req)
		if rec.Code != http.StatusOK || !hookCalled || hookChatID != -100 || !hookEnabled {
			t.Fatalf("status=%d hook=(%v,%d,%v), want 200 (true,-100,true)", rec.Code, hookCalled, hookChatID, hookEnabled)
		}
	})
}

func TestHandleGroupHealth(t *testing.T) {
	t.Parallel()

	statusUC := usecase.NewCreatorStatusUseCase(creatorStatusServiceStub{
		ownedCreatorFn: func(context.Context, int64) (core.Creator, bool, error) {
			return core.Creator{ID: "c1"}, true, nil
		},
		groupsFn: func(context.Context, string) ([]core.ManagedGroup, error) {
			return []core.ManagedGroup{{ChatID: -100, CreatorID: "c1"}}, nil
		},
		statusFn: func(context.Context, core.Creator) (core.Status, error) {
			return core.Status{}, nil
		},
	}, nil)

	t.Run("owned_group_returns_health", func(t *testing.T) {
		t.Parallel()
		ctrl := newController(t, Dependencies{
			CreatorStatus: statusUC,
			InspectGroupHealth: func(_ context.Context, chatID int64) (core.GroupHealth, error) {
				if chatID != -100 {
					t.Fatalf("chatID = %d, want -100", chatID)
				}
				return core.GroupHealth{
					IsAdmin:            true,
					CanInviteUsers:     true,
					CanRestrictMembers: true,
					CanManageTags:      false,
					IsPublic:           false,
					JoinByRequest:      true,
				}, nil
			},
		})
		req := requestWithChatID(t, http.MethodGet, "/app/creator/api/groups/-100/health", "-100", nil)
		rec := httptest.NewRecorder()
		ctrl.GroupHealth(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"can_manage_tags":false`) || !strings.Contains(rec.Body.String(), `"join_by_request":true`) {
			t.Fatalf("body = %s, missing expected health flags", rec.Body.String())
		}
	})

	t.Run("unowned_group_returns_forbidden", func(t *testing.T) {
		t.Parallel()
		ctrl := newController(t, Dependencies{
			CreatorStatus: statusUC,
			InspectGroupHealth: func(context.Context, int64) (core.GroupHealth, error) {
				t.Fatal("InspectGroupHealth must not run for unowned group")
				return core.GroupHealth{}, nil
			},
		})
		req := requestWithChatID(t, http.MethodGet, "/app/creator/api/groups/-999/health", "-999", nil)
		rec := httptest.NewRecorder()
		ctrl.GroupHealth(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})

	t.Run("inspector_error_returns_502", func(t *testing.T) {
		t.Parallel()
		ctrl := newController(t, Dependencies{
			CreatorStatus: statusUC,
			InspectGroupHealth: func(context.Context, int64) (core.GroupHealth, error) {
				return core.GroupHealth{}, errors.New("telegram timeout")
			},
		})
		req := requestWithChatID(t, http.MethodGet, "/app/creator/api/groups/-100/health", "-100", nil)
		rec := httptest.NewRecorder()
		ctrl.GroupHealth(rec, req)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
	})
}
