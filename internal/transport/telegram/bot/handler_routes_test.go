package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
)

type answerCallbackRequest struct {
	Text      string `json:"text"`
	ShowAlert bool   `json:"show_alert"`
}

func TestRegisterTelegramHandlersStartCommand(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 1,
		Message: &telego.Message{
			MessageID: 10,
			Text:      "/start",
			Chat: telego.Chat{
				ID:   42,
				Type: telego.ChatTypePrivate,
			},
			From: &telego.User{
				ID:           42,
				FirstName:    "Viewer",
				LanguageCode: "en",
			},
		},
	})

	h.assertOAuthPromptSaved(t, 2, core.OAuthModeViewer, 42, 101)
	h.caller.assertExactMethods(t, "sendMessage")
}

func TestRegisterTelegramHandlersCreatorCommand(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 2,
		Message: &telego.Message{
			MessageID: 11,
			Text:      "/creator",
			Chat: telego.Chat{
				ID:   77,
				Type: telego.ChatTypePrivate,
			},
			From: &telego.User{
				ID:           77,
				LanguageCode: "en",
			},
		},
	})

	h.assertOAuthPromptSaved(t, 2, core.OAuthModeCreator, 77, 101)
	h.caller.assertExactMethods(t, "sendMessage")
}

func TestRegisterTelegramHandlersStartCommandSendFailureInvalidatesOAuthState(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.caller.setMethodError("sendMessage", errors.New("telegram down"))

	h.handleUpdate(t, telego.Update{
		UpdateID: 100,
		Message: &telego.Message{
			MessageID: 10,
			Text:      "/start",
			Chat: telego.Chat{
				ID:   42,
				Type: telego.ChatTypePrivate,
			},
			From: &telego.User{
				ID:           42,
				FirstName:    "Viewer",
				LanguageCode: "en",
			},
		},
	})

	if got := h.store.saveOAuthStateCallCount(); got != 1 {
		t.Fatalf("SaveOAuthState call count = %d, want 1", got)
	}
	if got := h.store.deleteOAuthStateCallCount(); got != 1 {
		t.Fatalf("DeleteOAuthState call count = %d, want 1", got)
	}
	h.caller.assertExactMethods(t, "sendMessage")
}

func TestRegisterTelegramHandlersRefreshViewerCallback(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 3,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-1",
			Data: viewerRefreshCallback(),
			From: telego.User{
				ID:           55,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 44,
				Chat: telego.Chat{
					ID:   55,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	h.assertOAuthPromptSaved(t, 1, core.OAuthModeViewer, 55, 44)
	h.caller.assertExactMethods(t, "editMessageText", "answerCallbackQuery")
}

func TestRegisterTelegramHandlersReconnectCreatorCallback(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 33,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-reconnect",
			Data: creatorReconnectCallback(),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 88,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	h.assertOAuthPromptSaved(t, 1, core.OAuthModeCreator, 77, 88)
	if !h.store.lastSavedStatePayload().Reconnect {
		t.Fatal("last saved payload reconnect = false, want true")
	}
	h.caller.assertExactMethods(t, "editMessageText", "answerCallbackQuery")
}

func TestRegisterTelegramHandlersCreatorManageGroupsFlow(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1001,
		CreatorID: "creator-1",
		GroupName: "VIP One",
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1002,
		CreatorID: "creator-1",
		GroupName: "VIP Two",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 34,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-groups-open",
			Data: creatorManageGroupsCallback(),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 90,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, creatorGroupPickCallback(-1001))
	h.assertEditMessageHasCallback(t, body, creatorGroupPickCallback(-1002))
	h.assertEditMessageHasCallback(t, body, creatorMenuCallback())
	h.assertEditMessageTextContains(t, body, "Manage groups")

	h.handleUpdate(t, telego.Update{
		UpdateID: 35,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-groups-pick",
			Data: creatorGroupPickCallback(-1001),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 90,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body = h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, creatorGroupPolicyOpenCallback(-1001))
	h.assertEditMessageHasCallback(t, body, creatorGroupConfirmCallback(-1001))
	h.assertEditMessageHasCallback(t, body, creatorGroupBackCallback())
	h.assertEditMessageTextContains(t, body, "Group settings")
	h.assertEditMessageTextContains(t, body, "VIP One")

	h.handleUpdate(t, telego.Update{
		UpdateID: 36,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-group-policy-open",
			Data: creatorGroupPolicyOpenCallback(-1001),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 90,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body = h.caller.lastEditMessageBody()
	// Allow is already active for -1001 so it is disabled; grace and kick open confirm.
	h.assertEditMessageHasCallback(t, body, creatorGroupPolicyPickCallback(-1001, core.GroupPolicyKick))
	h.assertEditMessageHasCallback(t, body, creatorGroupPolicyPickCallback(-1001, core.GroupPolicyGraceWeek))
	h.assertEditMessageHasCallback(t, body, creatorGroupPickCallback(-1001))
	h.assertEditMessageTextContains(t, body, "Unverified members")

	h.handleUpdate(t, telego.Update{
		UpdateID: 37,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-groups-confirm-open",
			Data: creatorGroupConfirmCallback(-1001),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 90,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body = h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, creatorGroupExecuteWithActionCallback(-1001, core.CreatorResetKeepMembers))
	h.assertEditMessageHasCallback(t, body, creatorGroupExecuteWithActionCallback(-1001, core.CreatorResetKickTrackedMembers))
	h.assertEditMessageHasCallback(t, body, creatorGroupPickCallback(-1001))
	h.assertEditMessageTextContains(t, body, "Unlink this group?")

	h.handleUpdate(t, telego.Update{
		UpdateID: 38,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-groups-exec",
			Data: creatorGroupExecuteWithActionCallback(-1001, core.CreatorResetKeepMembers),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 90,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body = h.caller.lastEditMessageBody()
	h.assertEditMessageLacksCallback(t, body, creatorGroupPickCallback(-1001))
	h.assertEditMessageHasCallback(t, body, creatorGroupPickCallback(-1002))
	h.assertEditMessageHasCallback(t, body, creatorLinkGroupOpenCallback())
	h.assertEditMessageHasCallback(t, body, creatorMenuCallback())
	h.assertEditMessageTextContains(t, body, "Manage groups")
	if h.store.hasManagedGroup(-1001) {
		t.Fatal("managed group -1001 still present after creator menu unregister")
	}
}

func TestRegisterTelegramHandlersCreatorManageGroupsAlwaysShowsGroupList(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1001,
		CreatorID: "creator-1",
		GroupName: "VIP One",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 37,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-single-group-open",
			Data: creatorManageGroupsCallback(),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 91,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, creatorGroupPickCallback(-1001))
	h.assertEditMessageHasCallback(t, body, creatorLinkGroupOpenCallback())
	h.assertEditMessageHasCallback(t, body, creatorMenuCallback())
	h.assertEditMessageTextContains(t, body, "Manage groups")
}

func TestRegisterTelegramHandlersCreatorGroupPolicyUpdateFlow(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1003,
		CreatorID: "creator-1",
		GroupName: "VIP Policy",
		Policy:    core.GroupPolicyObserve,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 38,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-policy-settings",
			Data: creatorGroupPickCallback(-1003),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 92,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 39,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-policy-picker",
			Data: creatorGroupPolicyOpenCallback(-1003),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 92,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, creatorGroupPolicyPickCallback(-1003, core.GroupPolicyKick))

	h.handleUpdate(t, telego.Update{
		UpdateID: 40,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-policy-confirm-open",
			Data: creatorGroupPolicyPickCallback(-1003, core.GroupPolicyKick),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 92,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})

	body = h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, creatorGroupPolicyExecuteCallback(-1003, core.GroupPolicyKick))
	h.assertEditMessageTextContains(t, body, "Apply stricter policy?")
	h.assertEditMessageTextContains(t, body, "Affected unverified members")

	h.handleUpdate(t, telego.Update{
		UpdateID: 41,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-policy-confirm",
			Data: creatorGroupPolicyExecuteCallback(-1003, core.GroupPolicyKick),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 92,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})

	group, ok, err := h.store.ManagedGroupByChatID(t.Context(), -1003)
	if err != nil || !ok {
		t.Fatalf("ManagedGroupByChatID() = %+v, %t, %v; want stored group", group, ok, err)
	}
	if group.Policy != core.GroupPolicyKick {
		t.Fatalf("group policy = %q, want %q", group.Policy, core.GroupPolicyKick)
	}
	body = h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, creatorGroupPolicyOpenCallback(-1003))
	h.assertEditMessageTextContains(t, body, "Group policy saved")
}

func TestRegisterTelegramHandlersGroupRegisterPolicyCallbackShowsWarningsInMessageNotAlert(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.caller.setBotUserID()
	h.caller.setChatMember(77, mustMarshalJSON(map[string]any{
		"status": "administrator",
		"user":   map[string]any{"id": 77, "is_bot": false, "first_name": "Owner"},
	}))
	h.caller.setChatMember(999, mustMarshalJSON(map[string]any{
		"status":               "administrator",
		"user":                 map[string]any{"id": 999, "is_bot": true, "first_name": "ImSub"},
		"can_invite_users":     false,
		"can_restrict_members": false,
	}))

	h.handleUpdate(t, telego.Update{
		UpdateID: 401,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-group-warnings",
			Data: groupRegisterPolicyCallback(-1007, 0, core.GroupPolicyGraceWeek),
			From: telego.User{ID: 77, LanguageCode: "en"},
			Message: &telego.Message{
				MessageID: 120,
				Chat: telego.Chat{
					ID:    -1007,
					Type:  telego.ChatTypeSupergroup,
					Title: "VIP Group",
				},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageTextContains(t, body, "Missing bot permissions")
	h.assertEditMessageTextContains(t, body, "Invite Users")
	h.assertEditMessageTextContains(t, body, "Ban Users")

	callbackBody := h.caller.lastAnswerCallbackBody()
	var ack answerCallbackRequest
	if err := json.Unmarshal(callbackBody, &ack); err != nil {
		t.Fatalf("json.Unmarshal(answerCallbackQuery body) error = %v, body = %s", err, callbackBody)
	}
	if ack.Text != "" {
		t.Fatalf("answerCallbackQuery text = %q, want empty text when warnings are shown in message", ack.Text)
	}
	if ack.ShowAlert {
		t.Fatal("answerCallbackQuery show_alert = true, want false")
	}
}

func TestRegisterTelegramHandlersCreatorGroupPolicyUpdateNotManaged(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 42,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-policy-not-managed",
			Data: creatorGroupPolicyExecuteCallback(-1999, core.GroupPolicyKick),
			From: telego.User{ID: 77, LanguageCode: "en"},
			Message: &telego.Message{
				MessageID: 93,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageTextContains(t, body, "Manage groups")
	h.assertEditMessageHasCallback(t, body, creatorLinkGroupOpenCallback())
}

func TestRegisterTelegramHandlersCreatorGroupPolicyUpdateNotOwner(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1004,
		CreatorID: "creator-2",
		GroupName: "Foreign",
		Policy:    core.GroupPolicyObserve,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 43,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-policy-not-owner",
			Data: creatorGroupPolicyExecuteCallback(-1004, core.GroupPolicyKick),
			From: telego.User{ID: 77, LanguageCode: "en"},
			Message: &telego.Message{
				MessageID: 94,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageTextContains(t, body, "Manage groups")
	h.assertEditMessageHasCallback(t, body, creatorLinkGroupOpenCallback())
}

func TestRegisterTelegramHandlersCreatorGroupPolicyUpdateUnchanged(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1005,
		CreatorID: "creator-1",
		GroupName: "VIP Same",
		Policy:    core.GroupPolicyObserveWarn,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 44,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-policy-unchanged",
			Data: creatorGroupPolicyExecuteCallback(-1005, core.GroupPolicyObserveWarn),
			From: telego.User{ID: 77, LanguageCode: "en"},
			Message: &telego.Message{
				MessageID: 95,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageTextContains(t, body, "Group policy saved")
	h.assertEditMessageHasCallback(t, body, creatorGroupPolicyOpenCallback(-1005))
}

func TestRegisterTelegramHandlersResetBothRolesBackReturnsViewerMenu(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 55,
		TwitchUserID:   "viewer-1",
		TwitchLogin:    "viewer_login",
	})
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 55,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 34,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-reset-viewer",
			Data: resetOpenCallback(),
			From: telego.User{
				ID:           55,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 90,
				Chat: telego.Chat{
					ID:   55,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, resetPickCallback(resetScopeViewer))
	h.assertEditMessageHasCallback(t, body, resetPickCallback(resetScopeCreator))
	h.assertEditMessageHasCallback(t, body, resetPickCallback(resetScopeBoth))
	h.assertEditMessageLacksCallback(t, body, resetExportCallback())
	h.assertEditMessageHasCallback(t, body, resetMenuCallback())

	h.handleUpdate(t, telego.Update{
		UpdateID: 35,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-reset-viewer-back",
			Data: resetMenuCallback(),
			From: telego.User{
				ID:           55,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 90,
				Chat: telego.Chat{
					ID:   55,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body = h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, viewerRefreshCallback())
	h.assertEditMessageLacksCallback(t, body, creatorRefreshCallback())
}

func TestRegisterTelegramHandlersResetCreatorOnlyGoesStraightToConfirmAndBackReturnsCreatorMenu(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 36,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-reset-creator",
			Data: resetOpenCallback(),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 91,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, resetExecuteCallback(resetScopeCreator))
	h.assertEditMessageHasCallback(t, body, resetBackCallback())

	h.handleUpdate(t, telego.Update{
		UpdateID: 37,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-reset-creator-back",
			Data: resetBackCallback(),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 91,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body = h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, creatorRefreshCallback())
	h.assertEditMessageLacksCallback(t, body, viewerRefreshCallback())
}

func TestRegisterTelegramHandlersResetCreatorConfirmShowsKeepAndKickWhenManagedGroupsExist(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1001,
		CreatorID: "creator-1",
		GroupName: "VIP",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 38,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-reset-creator-pick",
			Data: resetPickCallback(resetScopeCreator),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 92,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, resetExecuteWithActionCallback(resetScopeCreator, core.CreatorResetKeepMembers))
	h.assertEditMessageHasCallback(t, body, resetExecuteWithActionCallback(resetScopeCreator, core.CreatorResetKickTrackedMembers))
}

func TestRegisterTelegramHandlersResetCreatorWithoutGroupsShowsSingleConfirmButton(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 39,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-reset-creator-pick-no-groups",
			Data: resetPickCallback(resetScopeCreator),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 93,
				Chat: telego.Chat{
					ID:   77,
					Type: telego.ChatTypePrivate,
				},
			},
		},
	})

	body := h.caller.lastEditMessageBody()
	h.assertEditMessageHasCallback(t, body, resetExecuteCallback(resetScopeCreator))
	h.assertEditMessageLacksCallback(t, body, resetExecuteWithActionCallback(resetScopeCreator, core.CreatorResetKeepMembers))
}

func TestRegisterTelegramHandlersApprovesJoinRequest(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 4,
		ChatJoinRequest: &telego.ChatJoinRequest{
			Chat: telego.Chat{ID: -1001},
			From: telego.User{ID: 99},
			InviteLink: &telego.ChatInviteLink{
				Name: "imsub-99-creator",
			},
		},
	})

	h.caller.assertExactMethods(t, "approveChatJoinRequest")
}

func TestRegisterTelegramHandlersApprovesJoinRequestAndSetsTrackedMemberTag(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.controller.memberTagSync = core.NewMemberTagSyncService(h.store, h.controller.telegramGroups, nil, nil, nil)
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:               -1011,
		CreatorID:            "creator-1",
		GroupName:            "VIP",
		MemberTagSyncEnabled: true,
	})
	h.store.setViewerIdentity(core.UserIdentity{
		TelegramUserID:    99,
		TwitchDisplayName: "Viewer Display",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 4001,
		ChatJoinRequest: &telego.ChatJoinRequest{
			Chat: telego.Chat{ID: -1011},
			From: telego.User{ID: 99},
			InviteLink: &telego.ChatInviteLink{
				Name: "imsub-99-creator",
			},
		},
	})

	h.caller.assertExactMethods(t, "approveChatJoinRequest", "setChatMemberTag")
	var body struct {
		ChatID int64  `json:"chat_id"`
		UserID int64  `json:"user_id"`
		Tag    string `json:"tag"`
	}
	if err := json.Unmarshal(h.caller.lastSetChatMemberTagBody(), &body); err != nil {
		t.Fatalf("json.Unmarshal(setChatMemberTag body) error = %v", err)
	}
	if body.ChatID != -1011 || body.UserID != 99 || body.Tag != "Viewer Display" {
		t.Fatalf("setChatMemberTag body = %+v, want chat_id=-1011 user_id=99 tag=%q", body, "Viewer Display")
	}
}

func TestRegisterTelegramHandlersApprovesJoinRequestInForumSupergroup(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 40,
		ChatJoinRequest: &telego.ChatJoinRequest{
			Chat: telego.Chat{
				ID:      -1003,
				Type:    telego.ChatTypeSupergroup,
				IsForum: true,
			},
			From: telego.User{ID: 101},
			InviteLink: &telego.ChatInviteLink{
				Name: "imsub-101-creator",
			},
		},
	})

	h.caller.assertExactMethods(t, "approveChatJoinRequest")
}

func TestRegisterTelegramHandlersDeclinesMismatchedJoinRequest(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 5,
		ChatJoinRequest: &telego.ChatJoinRequest{
			Chat: telego.Chat{ID: -1002},
			From: telego.User{ID: 100},
			InviteLink: &telego.ChatInviteLink{
				Name: "imsub-99-creator",
			},
		},
	})

	h.caller.assertExactMethods(t, "declineChatJoinRequest")
}

func TestRegisterTelegramHandlersDeclinesBlockedJoinRequest(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:                   "creator-1",
		OwnerTelegramID:      77,
		BlocklistSyncEnabled: true,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1005,
		CreatorID: "creator-1",
		GroupName: "VIP",
	})
	h.store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 102,
		TwitchUserID:   "tw-102",
		TwitchLogin:    "viewer102",
	})
	h.store.setCreatorBlocked("creator-1", "tw-102")

	h.handleUpdate(t, telego.Update{
		UpdateID: 42,
		ChatJoinRequest: &telego.ChatJoinRequest{
			Chat: telego.Chat{ID: -1005},
			From: telego.User{ID: 102},
			InviteLink: &telego.ChatInviteLink{
				Name: "imsub-102-creator",
			},
		},
	})

	h.caller.assertExactMethods(t, "declineChatJoinRequest")
}

func TestRegisterTelegramHandlersRegisterGroupBlocksWhenBotLacksRequiredPermissions(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.caller.setBotUserID()
	h.caller.setChatMember(77, routeTestAdminMemberJSON(77, false, true, true))
	h.caller.setChatMember(999, routeTestAdminMemberJSON(999, true, false, false))

	h.handleUpdate(t, telego.Update{
		UpdateID: 6,
		Message: &telego.Message{
			MessageID: 12,
			Text:      "/linkgroup",
			Chat: telego.Chat{
				ID:    -10077,
				Type:  telego.ChatTypeSupergroup,
				Title: "VIP",
			},
			From: &telego.User{
				ID:           77,
				LanguageCode: "en",
			},
		},
	})

	h.caller.assertExactMethods(t, "getChatMember", "getMe", "getChatMember", "sendMessage")
	var body map[string]any
	if err := json.Unmarshal(h.caller.lastSendMessageBody(), &body); err != nil {
		t.Fatalf("json.Unmarshal(sendMessage body) error = %v", err)
	}
	eph, ok := body["ephemeral_message_parameters"].(map[string]any)
	if !ok || eph["receiver_user_id"] != float64(77) {
		t.Fatalf("sendMessage ephemeral_message_parameters = %#v, want receiver_user_id=77", body["ephemeral_message_parameters"])
	}
}

func TestRegisterTelegramHandlersRegisterGroupRepliesInSameForumTopic(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.caller.setChatMemberCount(2)
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"administrator","user":{"id":77,"is_bot":false,"first_name":"Admin"}},
		{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"ImSub"}}
	]`))
	h.caller.setChatMember(77, routeTestAdminMemberJSON(77, false, true, true))

	h.handleUpdate(t, telego.Update{
		UpdateID: 41,
		Message: &telego.Message{
			MessageID:       12,
			MessageThreadID: 321,
			IsTopicMessage:  true,
			Text:            "/linkgroup",
			Chat: telego.Chat{
				ID:      -1004,
				Type:    telego.ChatTypeSupergroup,
				Title:   "VIP Forum",
				IsForum: true,
			},
			From: &telego.User{
				ID:           77,
				LanguageCode: "en",
			},
		},
	})

	var body map[string]any
	if err := json.Unmarshal(h.caller.lastSendMessageBody(), &body); err != nil {
		t.Fatalf("json.Unmarshal(sendMessage body) error = %v", err)
	}
	if got := body["message_thread_id"]; got != float64(321) {
		t.Fatalf("sendMessage message_thread_id = %v, want 321", got)
	}
}

func TestRegisterTelegramHandlersRegisterGroupAlwaysPromptsForPolicy(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.caller.setBotUserID()
	h.caller.setChatMemberCount(2)
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"administrator","user":{"id":77,"is_bot":false,"first_name":"Admin"}},
		{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"ImSub"}}
	]`))
	h.caller.setChatMember(77, routeTestAdminMemberJSON(77, false, true, true))
	h.caller.setChatMember(999, routeTestAdminMemberJSON(999, true, true, true))

	h.handleUpdate(t, telego.Update{
		UpdateID: 49,
		Message: &telego.Message{
			MessageID: 12,
			Text:      "/linkgroup",
			Chat: telego.Chat{
				ID:    -1005,
				Type:  telego.ChatTypeSupergroup,
				Title: "VIP",
			},
			From: &telego.User{
				ID:           77,
				LanguageCode: "en",
			},
		},
	})

	body := h.caller.lastSendMessageBody()
	h.assertEditMessageTextContains(t, body, "Choose how to handle unverified members")
	h.assertEditMessageLacksCallback(t, body, creatorRefreshCallback())
	h.assertEditMessageHasCallback(t, body, groupRegisterPolicyCallback(-1005, 0, core.GroupPolicyObserve))
	h.assertEditMessageHasCallback(t, body, groupRegisterPolicyCallback(-1005, 0, core.GroupPolicyKick))
	h.assertEditMessageHasCallback(t, body, groupRegisterPolicyCallback(-1005, 0, core.GroupPolicyGraceWeek))
	h.assertEmittedEvent(t, events.NameTelegramCommand, "", map[string]string{"command": "linkgroup", "chat_type": "group"})
	h.assertEmittedEvent(t, events.NameTelegramCommandResponse, "prompted_policy", map[string]string{"command": "linkgroup", "chat_type": "group"})
	if h.store.hasManagedGroup(-1005) {
		t.Fatal("group should not be registered before choosing a policy")
	}
}

func TestRegisterTelegramHandlersRegisterGroupPromptIncludesExistingMemberWarningWhenNeeded(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.caller.setBotUserID()
	h.caller.setChatMemberCount(6)
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"administrator","user":{"id":77,"is_bot":false,"first_name":"Admin"}},
		{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"ImSub"}}
	]`))
	h.caller.setChatMember(77, routeTestAdminMemberJSON(77, false, true, true))
	h.caller.setChatMember(999, routeTestAdminMemberJSON(999, true, true, true))

	h.handleUpdate(t, telego.Update{
		UpdateID: 50,
		Message: &telego.Message{
			MessageID: 12,
			Text:      "/linkgroup",
			Chat: telego.Chat{
				ID:    -1006,
				Type:  telego.ChatTypeSupergroup,
				Title: "VIP",
			},
			From: &telego.User{
				ID:           77,
				LanguageCode: "en",
			},
		},
	})

	body := h.caller.lastSendMessageBody()
	h.assertEditMessageTextContains(t, body, "Choose how to handle unverified members")
	h.assertEditMessageTextContains(t, body, "4 existing non-admin members detected")
	h.assertEditMessageHasCallback(t, body, groupRegisterPolicyCallback(-1006, 0, core.GroupPolicyObserve))
	h.assertEditMessageHasCallback(t, body, groupRegisterPolicyCallback(-1006, 0, core.GroupPolicyKick))
	h.assertEditMessageHasCallback(t, body, groupRegisterPolicyCallback(-1006, 0, core.GroupPolicyGraceWeek))
	if h.store.hasManagedGroup(-1006) {
		t.Fatal("group should not be registered before choosing a policy")
	}
}

func TestRegisterTelegramHandlersRegisterGroupPolicyCallbackRegistersGroup(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.caller.setBotUserID()
	h.caller.setChatMember(77, routeTestAdminMemberJSON(77, false, true, true))
	h.caller.setChatMember(999, routeTestAdminMemberJSON(999, true, true, true))

	h.handleUpdate(t, telego.Update{
		UpdateID: 51,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-group-policy",
			Data: groupRegisterPolicyCallback(-1007, 0, core.GroupPolicyGraceWeek),
			From: telego.User{
				ID:           77,
				LanguageCode: "en",
			},
			Message: &telego.Message{
				MessageID: 44,
				Chat: telego.Chat{
					ID:    -1007,
					Type:  telego.ChatTypeSupergroup,
					Title: "VIP",
				},
			},
		},
	})

	group, ok, err := h.store.ManagedGroupByChatID(t.Context(), -1007)
	if err != nil || !ok {
		t.Fatalf("ManagedGroupByChatID() = %+v, %t, %v; want stored group", group, ok, err)
	}
	if group.Policy != core.GroupPolicyGraceWeek {
		t.Fatalf("group policy = %q, want %q", group.Policy, core.GroupPolicyGraceWeek)
	}
	if body := h.caller.lastEditMessageBody(); len(body) == 0 {
		t.Fatal("expected registration callback to edit the policy message")
	}
	if ackBody := h.caller.lastAnswerCallbackBody(); len(ackBody) == 0 {
		t.Fatal("expected registration callback to acknowledge the callback query")
	}
	h.assertEmittedEvent(t, events.NameTelegramCallback, "", map[string]string{"domain": "group", "verb": "pick"})
	h.assertEmittedEvent(t, events.NameTelegramCallbackResponse, "registered", map[string]string{"domain": "group", "verb": "pick"})
	h.assertEmittedEvent(t, events.NameGroupRegistration, "registered", nil)
}

func TestRegisterTelegramHandlersUnregisterGroupCommandSendsEphemeralDMDeepLink(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.caller.setBotUserID()
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10077,
		CreatorID: "creator-1",
		GroupName: "VIP",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 61,
		Message: &telego.Message{
			MessageID: 13,
			Text:      "/unlinkgroup",
			Chat: telego.Chat{
				ID:    -10077,
				Type:  telego.ChatTypeSupergroup,
				Title: "VIP",
			},
			From: &telego.User{
				ID:           77,
				LanguageCode: "en",
			},
		},
	})

	h.caller.assertExactMethods(t, "getMe", "sendMessage")
	var body map[string]any
	if err := json.Unmarshal(h.caller.lastSendMessageBody(), &body); err != nil {
		t.Fatalf("json.Unmarshal(sendMessage body) error = %v", err)
	}
	eph, ok := body["ephemeral_message_parameters"].(map[string]any)
	if !ok || eph["receiver_user_id"] != float64(77) {
		t.Fatalf("ephemeral_message_parameters = %#v, want receiver_user_id=77", body["ephemeral_message_parameters"])
	}
	if !strings.Contains(string(h.caller.lastSendMessageBody()), "start=unlink_-10077") {
		t.Fatalf("sendMessage body = %s, want start=unlink_-10077 deep link", string(h.caller.lastSendMessageBody()))
	}
}

func TestRegisterTelegramHandlersChatMemberJoinTracksUntrackedUser(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -10033, CreatorID: "creator-1", GroupName: "VIP"})

	h.handleUpdate(t, telego.Update{
		UpdateID: 7,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10033, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 700, IsBot: false},
			OldChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 700, IsBot: false},
			},
			NewChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 700, IsBot: false},
			},
		},
	})

	if got := h.store.lastUntrackedMemberUpsert(); got.telegramUserID != 700 || got.source != "chat_member" {
		t.Fatalf("last untracked upsert = %+v, want telegram_user_id=700 source=chat_member", got)
	}
}

func TestRegisterTelegramHandlersChatMemberJoinSetsUntrackedTagWhenEnabled(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.controller.memberTagSync = core.NewMemberTagSyncService(h.store, h.controller.telegramGroups, nil, nil, nil)
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:               -10036,
		CreatorID:            "creator-1",
		GroupName:            "VIP",
		MemberTagSyncEnabled: true,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 7001,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10036, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 704, IsBot: false},
			OldChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 704, IsBot: false},
			},
			NewChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 704, IsBot: false},
			},
		},
	})

	h.caller.assertExactMethods(t, "setChatMemberTag", "getMe", "sendMessage", "getChatAdministrators")
	var body struct {
		UserID int64  `json:"user_id"`
		Tag    string `json:"tag"`
	}
	if err := json.Unmarshal(h.caller.lastSetChatMemberTagBody(), &body); err != nil {
		t.Fatalf("json.Unmarshal(setChatMemberTag body) error = %v", err)
	}
	if body.UserID != 704 || body.Tag != "Untracked" {
		t.Fatalf("setChatMemberTag body = %+v, want user_id=704 tag=%q", body, "Untracked")
	}
}

func TestRegisterTelegramHandlersChatMemberJoinKicksObservedUnverifiedUserWhenPolicyIsKick(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}},
		{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"ImSub"}}
	]`))
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10034,
		CreatorID: "creator-1",
		GroupName: "VIP",
		Policy:    core.GroupPolicyKick,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 71,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10034, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 702, IsBot: false},
			OldChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 702, IsBot: false},
			},
			NewChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 702, IsBot: false},
			},
		},
	})

	// Expect ban + unban + getMe (for Verify deep link) + best-effort DM to 702 + getChatAdministrators + ephemeral admin notice to 77.
	h.caller.assertExactMethods(t, "banChatMember", "unbanChatMember", "getMe", "sendMessage", "getChatAdministrators", "sendMessage")
	var lastBody map[string]any
	if err := json.Unmarshal(h.caller.lastSendMessageBody(), &lastBody); err != nil {
		t.Fatalf("json.Unmarshal(admin notice) error = %v", err)
	}
	eph, ok := lastBody["ephemeral_message_parameters"].(map[string]any)
	if !ok || eph["receiver_user_id"] != float64(77) {
		t.Fatalf("admin notice ephemeral = %#v, want receiver_user_id=77", lastBody["ephemeral_message_parameters"])
	}
}

func TestRegisterTelegramHandlersChatMemberJoinSendsEphemeralNoticesInRegistrationThread(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.caller.setBotUserID()
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}},
		{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"ImSub"}}
	]`))
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 77,
		Language:       "it",
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:               -10035,
		CreatorID:            "creator-1",
		GroupName:            "VIP",
		Policy:               core.GroupPolicyObserveWarn,
		RegistrationThreadID: 321,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 72,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10035, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 703, IsBot: false},
			OldChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 703, IsBot: false},
			},
			NewChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 703, IsBot: false},
			},
		},
	})

	// Expect getMe + ephemeral user notice + getChatAdministrators + ephemeral admin notice (no public posts!).
	h.caller.assertExactMethods(t, "getMe", "sendMessage", "getChatAdministrators", "sendMessage")
	var body map[string]any
	if err := json.Unmarshal(h.caller.lastSendMessageBody(), &body); err != nil {
		t.Fatalf("json.Unmarshal(sendMessage body) error = %v", err)
	}
	if got := body["message_thread_id"]; got != float64(321) {
		t.Fatalf("sendMessage message_thread_id = %v, want 321", got)
	}
	eph, ok := body["ephemeral_message_parameters"].(map[string]any)
	if !ok || eph["receiver_user_id"] != float64(77) {
		t.Fatalf("admin notice ephemeral = %#v, want receiver_user_id=77", body["ephemeral_message_parameters"])
	}
	if text, _ := body["text"].(string); !strings.Contains(text, `<a href="tg://user?id=703">amico</a>`) {
		t.Fatalf("sendMessage text = %q, want localized Italian warning copy", text)
	}
}

func TestRegisterTelegramHandlersGroupMessageTracksUntrackedUser(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -10044, CreatorID: "creator-1", GroupName: "VIP"})

	h.handleUpdate(t, telego.Update{
		UpdateID: 8,
		Message: &telego.Message{
			MessageID: 30,
			Text:      "hello",
			Chat: telego.Chat{
				ID:   -10044,
				Type: telego.ChatTypeSupergroup,
			},
			From: &telego.User{
				ID:    701,
				IsBot: false,
			},
		},
	})

	if got := h.store.lastUntrackedMemberUpsert(); got.telegramUserID != 701 || got.source != "message" {
		t.Fatalf("last untracked upsert = %+v, want telegram_user_id=701 source=message", got)
	}
}

func TestRegisterTelegramHandlersGroupMessageShortCircuitsTrackedMember(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.controller.memberTagSync = core.NewMemberTagSyncService(h.store, h.controller.telegramGroups, nil, nil, nil)
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:               -10045,
		CreatorID:            "creator-1",
		GroupName:            "VIP",
		MemberTagSyncEnabled: true,
	})
	if err := h.store.AddTrackedGroupMember(t.Context(), -10045, 710, "seed", time.Now().UTC()); err != nil {
		t.Fatalf("seed tracked member: %v", err)
	}
	beforeAdds := h.store.trackedAddCount()

	h.handleUpdate(t, telego.Update{
		UpdateID: 81,
		Message: &telego.Message{
			MessageID: 31,
			Text:      "hi everyone",
			Chat:      telego.Chat{ID: -10045, Type: telego.ChatTypeSupergroup},
			From:      &telego.User{ID: 710, IsBot: false},
		},
	})

	if got := h.store.trackedAddCount(); got != beforeAdds {
		t.Fatalf("AddTrackedGroupMember calls = %d, want %d (no write on tracked message)", got, beforeAdds)
	}
	h.caller.assertExactMethods(t)
}

func TestRegisterTelegramHandlersGroupMessageShortCircuitsTrackedGodUser(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.controller.godAccess = core.NewGodAccessChecker(711)
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -10046, CreatorID: "creator-1", GroupName: "VIP"})
	if err := h.store.AddTrackedGroupMember(t.Context(), -10046, 711, core.SourceGodList, time.Now().UTC()); err != nil {
		t.Fatalf("seed tracked god member: %v", err)
	}
	beforeAdds := h.store.trackedAddCount()

	h.handleUpdate(t, telego.Update{
		UpdateID: 82,
		Message: &telego.Message{
			MessageID: 32,
			Text:      "god message",
			Chat:      telego.Chat{ID: -10046, Type: telego.ChatTypeSupergroup},
			From:      &telego.User{ID: 711, IsBot: false},
		},
	})

	if got := h.store.trackedAddCount(); got != beforeAdds {
		t.Fatalf("AddTrackedGroupMember calls = %d, want %d (no write on tracked god message)", got, beforeAdds)
	}
}

func TestRegisterTelegramHandlersObserveKicksBlockedLinkedUserRegardlessOfPolicy(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:                   "creator-1",
		TwitchLogin:          "streamer",
		OwnerTelegramID:      77,
		BlocklistSyncEnabled: true,
	})
	h.store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 712,
		TwitchUserID:   "tw-blocked",
		TwitchLogin:    "baduser",
	})
	h.store.setCreatorBlocked("creator-1", "tw-blocked")
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10047,
		CreatorID: "creator-1",
		GroupName: "VIP",
		Policy:    core.GroupPolicyObserve,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 83,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10047, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 712, IsBot: false},
			OldChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 712, IsBot: false},
			},
			NewChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 712, IsBot: false},
			},
		},
	})

	h.caller.assertExactMethods(t, "banChatMember", "unbanChatMember")
	if got := h.store.lastUntrackedMemberUpsert(); got.telegramUserID != 0 {
		t.Fatalf("unexpected untracked upsert %+v for kicked blocked user", got)
	}
}

func TestRegisterTelegramHandlersGroupMessageDebouncesNonKickAndClearsOnChatMember(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	h.controller.now = func() time.Time { return now }
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10048,
		CreatorID: "creator-1",
		GroupName: "VIP",
		Policy:    core.GroupPolicyObserve,
	})

	sendMsg := func(id int) {
		h.handleUpdate(t, telego.Update{
			UpdateID: id,
			Message: &telego.Message{
				MessageID: id,
				Text:      "hello",
				Chat:      telego.Chat{ID: -10048, Type: telego.ChatTypeSupergroup},
				From:      &telego.User{ID: 720, IsBot: false},
			},
		})
	}

	sendMsg(101)
	sendMsg(102) // debounced
	if got := h.store.untrackedUpsertCount(); got != 1 {
		t.Fatalf("untracked upsert count after debounced message = %d, want 1", got)
	}

	// A chat_member update must clear the debounce so subsequent messages observe again.
	h.handleUpdate(t, telego.Update{
		UpdateID: 103,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10048, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 720, IsBot: false},
			OldChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 720, IsBot: false},
			},
			NewChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 720, IsBot: false},
			},
		},
	})

	sendMsg(104)
	if got := h.store.untrackedUpsertCount(); got != 2 {
		t.Fatalf("untracked upsert count after chat_member cleared debounce = %d, want 2", got)
	}
}

func TestRegisterTelegramHandlersGroupMessageNeverDebouncesKickPolicy(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	h.controller.now = func() time.Time { return now }
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10049,
		CreatorID: "creator-1",
		GroupName: "VIP",
		Policy:    core.GroupPolicyKick,
	})
	// Seed user as tracked, send message, then untrack them (simulating viewer sync).
	if err := h.store.AddTrackedGroupMember(t.Context(), -10049, 721, "seed", now); err != nil {
		t.Fatalf("seed tracked member: %v", err)
	}
	h.handleUpdate(t, telego.Update{
		UpdateID: 201,
		Message: &telego.Message{
			MessageID: 201,
			Text:      "still tracked",
			Chat:      telego.Chat{ID: -10049, Type: telego.ChatTypeSupergroup},
			From:      &telego.User{ID: 721, IsBot: false},
		},
	})
	if err := h.store.RemoveTrackedGroupMember(t.Context(), -10049, 721); err != nil {
		t.Fatalf("untrack member: %v", err)
	}
	// Next message immediately afterwards MUST NOT be debounced and must enforce kick.
	h.handleUpdate(t, telego.Update{
		UpdateID: 202,
		Message: &telego.Message{
			MessageID: 202,
			Text:      "now untracked",
			Chat:      telego.Chat{ID: -10049, Type: telego.ChatTypeSupergroup},
			From:      &telego.User{ID: 721, IsBot: false},
		},
	})

	h.caller.assertExactMethods(t, "getChatAdministrators", "banChatMember", "unbanChatMember")
}

func TestRegisterTelegramHandlersGroupMessageSkipsGroupAdminInKickGroup(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	h.controller.now = func() time.Time { return now }
	h.controller.memberTagSync = core.NewMemberTagSyncService(h.store, h.controller.telegramGroups, nil, nil, nil)
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}},
		{"status":"administrator","user":{"id":88,"is_bot":false,"first_name":"Mod"}}
	]`))
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:               -10050,
		CreatorID:            "creator-1",
		GroupName:            "VIP",
		Policy:               core.GroupPolicyKick,
		MemberTagSyncEnabled: true,
	})

	// First message by chat owner checks cached admin list, does NOT upsert untracked, tag, or kick.
	h.handleUpdate(t, telego.Update{
		UpdateID: 210,
		Message: &telego.Message{
			MessageID: 210,
			Text:      "hello from owner",
			Chat:      telego.Chat{ID: -10050, Type: telego.ChatTypeSupergroup},
			From:      &telego.User{ID: 77, IsBot: false},
		},
	})
	// Second message within debounce window should short-circuit without any Telegram calls.
	h.handleUpdate(t, telego.Update{
		UpdateID: 211,
		Message: &telego.Message{
			MessageID: 211,
			Text:      "second message",
			Chat:      telego.Chat{ID: -10050, Type: telego.ChatTypeSupergroup},
			From:      &telego.User{ID: 77, IsBot: false},
		},
	})

	h.caller.assertExactMethods(t, "getChatAdministrators")
	if got := h.store.untrackedUpsertCount(); got != 0 {
		t.Fatalf("untracked upsert count for group owner = %d, want 0", got)
	}
}

func TestRegisterTelegramHandlersChatMemberLeaveForgetsTagWithoutTelegramCall(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.controller.memberTagSync = core.NewMemberTagSyncService(h.store, h.controller.telegramGroups, nil, nil, nil)
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:               -10052,
		CreatorID:            "creator-1",
		GroupName:            "VIP",
		MemberTagSyncEnabled: true,
	})
	if err := h.store.UpsertManagedMemberTag(t.Context(), core.ManagedMemberTag{
		ChatID:         -10052,
		TelegramUserID: 725,
		Tag:            "Viewer",
	}); err != nil {
		t.Fatalf("seed managed tag: %v", err)
	}

	h.handleUpdate(t, telego.Update{
		UpdateID: 215,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10052, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 725, IsBot: false},
			OldChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 725, IsBot: false},
			},
			NewChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 725, IsBot: false},
			},
		},
	})

	// Must NOT call setChatMemberTag on a departed user (avoids 400 USER_NOT_PARTICIPANT).
	h.caller.assertExactMethods(t)
	tags, err := h.store.ListManagedMemberTags(t.Context(), -10052)
	if err != nil {
		t.Fatalf("ListManagedMemberTags() error = %v", err)
	}
	if len(tags) != 0 {
		t.Fatalf("remaining managed tags after leave = %+v, want empty", tags)
	}
}

func TestRegisterTelegramHandlersObserveMessageBlocklistKickRespectsSyncFlag(t *testing.T) {
	t.Parallel()

	t.Run("sync enabled kicks on message", func(t *testing.T) {
		t.Parallel()

		h := newRouteTestHarness(t)
		h.store.setOwnedCreator(core.Creator{
			ID:                   "creator-1",
			TwitchLogin:          "streamer",
			OwnerTelegramID:      77,
			BlocklistSyncEnabled: true,
		})
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID: 730,
			TwitchUserID:   "tw-blocked",
			TwitchLogin:    "baduser",
		})
		h.store.setCreatorBlocked("creator-1", "tw-blocked")
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -10051,
			CreatorID: "creator-1",
			GroupName: "VIP",
			Policy:    core.GroupPolicyObserve,
		})

		h.handleUpdate(t, telego.Update{
			UpdateID: 301,
			Message: &telego.Message{
				MessageID: 301,
				Text:      "hi",
				Chat:      telego.Chat{ID: -10051, Type: telego.ChatTypeSupergroup},
				From:      &telego.User{ID: 730, IsBot: false},
			},
		})
		h.caller.assertExactMethods(t, "banChatMember", "unbanChatMember")
	})

	t.Run("sync disabled does not kick on message", func(t *testing.T) {
		t.Parallel()

		h := newRouteTestHarness(t)
		h.store.setOwnedCreator(core.Creator{
			ID:                   "creator-2",
			TwitchLogin:          "streamer",
			OwnerTelegramID:      77,
			BlocklistSyncEnabled: false,
		})
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID: 731,
			TwitchUserID:   "tw-blocked",
			TwitchLogin:    "baduser",
		})
		h.store.setCreatorBlocked("creator-2", "tw-blocked")
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -10052,
			CreatorID: "creator-2",
			GroupName: "VIP",
			Policy:    core.GroupPolicyObserve,
		})

		h.handleUpdate(t, telego.Update{
			UpdateID: 302,
			Message: &telego.Message{
				MessageID: 302,
				Text:      "hi",
				Chat:      telego.Chat{ID: -10052, Type: telego.ChatTypeSupergroup},
				From:      &telego.User{ID: 731, IsBot: false},
			},
		})
		h.caller.assertExactMethods(t, "getChatAdministrators")
		if got := h.store.lastUntrackedMemberUpsert(); got.telegramUserID != 731 {
			t.Fatalf("last untracked upsert = %+v, want user 731 observed as untracked", got)
		}
	})
}

func TestRegisterTelegramHandlersKickGroupBacksOffAfterFailedKick(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	h.controller.now = func() time.Time { return now }
	h.caller.mu.Lock()
	h.caller.errByMethod = map[string]error{"banChatMember": errors.New("user is chat administrator")}
	h.caller.mu.Unlock()
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10053,
		CreatorID: "creator-1",
		GroupName: "VIP",
		Policy:    core.GroupPolicyKick,
	})

	sendMsg := func(id int) {
		h.handleUpdate(t, telego.Update{
			UpdateID: id,
			Message: &telego.Message{
				MessageID: id,
				Text:      "admin chat",
				Chat:      telego.Chat{ID: -10053, Type: telego.ChatTypeSupergroup},
				From:      &telego.User{ID: 740, IsBot: false},
			},
		})
	}

	sendMsg(401)
	now = now.Add(30 * time.Second)
	sendMsg(402) // backed off within 2m window
	h.caller.assertExactMethods(t, "getChatAdministrators", "banChatMember")

	now = now.Add(2 * time.Minute)
	sendMsg(403) // backoff expired -> retries kick (admin list still cached within 5m TTL)
	h.caller.assertExactMethods(t, "getChatAdministrators", "banChatMember", "banChatMember")
}

func TestRegisterTelegramHandlersMyChatMemberRemovalAutoUnregistersManagedGroup(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 77,
		Language:       "en",
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10088,
		CreatorID: "creator-1",
		GroupName: "VIP",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 90,
		MyChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10088, Type: telego.ChatTypeSupergroup, Title: "VIP"},
			From: telego.User{ID: 700, LanguageCode: "en"},
			OldChatMember: &telego.ChatMemberAdministrator{
				Status: telego.MemberStatusAdministrator,
				User:   telego.User{ID: 999, IsBot: true},
			},
			NewChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 999, IsBot: true},
			},
		},
	})

	if h.store.hasManagedGroup(-10088) {
		t.Fatal("managed group still present after bot removal, want auto-unregister")
	}
	h.caller.assertExactMethods(t, "sendMessage")
	body := parseSendMessageRequest(t, h.caller.lastSendMessageBody())
	if got := body.ChatID; got != 77 {
		t.Fatalf("sendMessage chat_id = %d, want owner DM chat_id 77", got)
	}
	if !strings.Contains(body.Text, "Group unlinked automatically") {
		t.Fatalf("sendMessage text = %q, want auto-unregister owner notice", body.Text)
	}
}

func TestRegisterTelegramHandlersMyChatMemberRemovalIgnoresUnmanagedGroup(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 91,
		MyChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10089, Type: telego.ChatTypeSupergroup, Title: "VIP"},
			From: telego.User{ID: 700, LanguageCode: "en"},
			OldChatMember: &telego.ChatMemberAdministrator{
				Status: telego.MemberStatusAdministrator,
				User:   telego.User{ID: 999, IsBot: true},
			},
			NewChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 999, IsBot: true},
			},
		},
	})

	h.caller.assertExactMethods(t)
}

func TestRegisterTelegramHandlersMyChatMemberRemovalCleanupLagStillNotifiesOwner(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarnessWithCleaner(t, routeTestCleaner{
		deleteEventSubsFn: func(_ context.Context, creatorID string) error {
			if creatorID != "creator-1" {
				t.Fatalf("DeleteEventSubsForCreator(%q), want creator-1", creatorID)
			}
			return errors.New("cleanup lag")
		},
	})
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setViewerIdentity(core.UserIdentity{
		TelegramUserID: 77,
		Language:       "en",
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10090,
		CreatorID: "creator-1",
		GroupName: "VIP",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 92,
		MyChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10090, Type: telego.ChatTypeSupergroup, Title: "VIP"},
			From: telego.User{ID: 700, LanguageCode: "en"},
			OldChatMember: &telego.ChatMemberAdministrator{
				Status: telego.MemberStatusAdministrator,
				User:   telego.User{ID: 999, IsBot: true},
			},
			NewChatMember: &telego.ChatMemberBanned{
				Status: telego.MemberStatusBanned,
				User:   telego.User{ID: 999, IsBot: true},
			},
		},
	})

	if h.store.hasManagedGroup(-10090) {
		t.Fatal("managed group still present after bot removal with cleanup lag, want auto-unregister")
	}
	h.caller.assertExactMethods(t, "sendMessage")
	body := parseSendMessageRequest(t, h.caller.lastSendMessageBody())
	if !strings.Contains(body.Text, "Group unlinked automatically") {
		t.Fatalf("sendMessage text = %q, want owner notice", body.Text)
	}
}

func TestRegisterTelegramHandlersMyChatMemberIgnoresNoStatusChange(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)

	h.handleUpdate(t, telego.Update{
		UpdateID: 95,
		MyChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10091, Type: telego.ChatTypeSupergroup, Title: "VIP"},
			From: telego.User{ID: 77, LanguageCode: "en"},
			OldChatMember: &telego.ChatMemberAdministrator{
				Status: telego.MemberStatusAdministrator,
				User:   telego.User{ID: 999, IsBot: true},
			},
			NewChatMember: &telego.ChatMemberAdministrator{
				Status: telego.MemberStatusAdministrator,
				User:   telego.User{ID: 999, IsBot: true},
			},
		},
	})

	if got := h.caller.lastSendMessageBody(); got != nil {
		t.Fatalf("sendMessage body = %s, want nil", got)
	}
}

func TestRegisterTelegramHandlersCreatorChatSharedOpensPrivatePolicyPicker(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.caller.setBotUserID()
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.caller.setChatMemberCount(4)
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}},
		{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"ImSub"}}
	]`))
	h.caller.setChatMember(77, routeTestAdminMemberJSON(77, false, true, true))
	h.caller.setChatMember(999, routeTestAdminMemberJSON(999, true, true, true))

	h.handleUpdate(t, telego.Update{
		UpdateID: 120,
		Message: &telego.Message{
			MessageID: 55,
			Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			From:      &telego.User{ID: 77, LanguageCode: "en"},
			ChatShared: &telego.ChatShared{
				RequestID: int(requestChatLinkGroupID),
				ChatID:    -10081,
				Title:     "Private VIP",
			},
		},
	})

	body := h.caller.lastSendMessageBody()
	h.assertSendMessageHasCallback(t, body, creatorLinkGroupExecuteCallback(-10081, core.GroupPolicyObserve))
	h.assertSendMessageHasCallback(t, body, creatorLinkGroupExecuteCallback(-10081, core.GroupPolicyGraceWeek))
	h.assertSendMessageHasCallback(t, body, creatorLinkGroupExecuteCallback(-10081, core.GroupPolicyKick))
}

func TestRegisterTelegramHandlersStartDeepLinks(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10082,
		CreatorID: "creator-1",
		GroupName: "DeepLink VIP",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 121,
		Message: &telego.Message{
			MessageID: 56,
			Text:      "/start unlink_-10082",
			Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			From:      &telego.User{ID: 77, LanguageCode: "en"},
		},
	})

	body := h.caller.lastSendMessageBody()
	h.assertSendMessageHasCallback(t, body, creatorGroupExecuteWithActionCallback(-10082, core.CreatorResetKeepMembers))
	h.assertSendMessageHasCallback(t, body, creatorGroupExecuteWithActionCallback(-10082, core.CreatorResetKickTrackedMembers))
}

func TestRegisterTelegramHandlersChatMemberRestrictedNonMemberAndPermissionEdit(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.caller.setBotUserID()
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}}
	]`))
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -10083,
		CreatorID: "creator-1",
		GroupName: "VIP",
		Policy:    core.GroupPolicyObserve,
	})

	// Restricted with IsMember == false is a left/non-member, not a join.
	h.handleUpdate(t, telego.Update{
		UpdateID: 130,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10083, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 77},
			OldChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 705, FirstName: "Bob"},
			},
			NewChatMember: &telego.ChatMemberRestricted{
				Status:   telego.MemberStatusRestricted,
				IsMember: false,
				User:     telego.User{ID: 705, FirstName: "Bob"},
			},
		},
	})
	if h.caller.lastSendMessageBody() != nil {
		t.Fatalf("restricted non-member triggered sendMessage: %s", h.caller.lastSendMessageBody())
	}

	// Muting an already-present unverified member (member -> restricted IsMember=true)
	// must NOT re-announce them as a fresh join.
	h.handleUpdate(t, telego.Update{
		UpdateID: 131,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10083, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 77},
			OldChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 706, FirstName: "Eve"},
			},
			NewChatMember: &telego.ChatMemberRestricted{
				Status:   telego.MemberStatusRestricted,
				IsMember: true,
				User:     telego.User{ID: 706, FirstName: "Eve"},
			},
		},
	})
	if h.caller.lastSendMessageBody() != nil {
		t.Fatalf("existing member permission edit triggered join notice: %s", h.caller.lastSendMessageBody())
	}
}

func TestRegisterTelegramHandlersCreatorChatSharedRejectsWrongRequestIDAndChannel(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.caller.setBotUserID()
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
	})

	// Wrong RequestID must be ignored completely (no sendMessage).
	h.handleUpdate(t, telego.Update{
		UpdateID: 132,
		Message: &telego.Message{
			MessageID: 60,
			Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			From:      &telego.User{ID: 77, LanguageCode: "en"},
			ChatShared: &telego.ChatShared{
				RequestID: 999,
				ChatID:    -10084,
				Title:     "Wrong Request",
			},
		},
	})
	if h.caller.lastSendMessageBody() != nil {
		t.Fatalf("wrong RequestID triggered sendMessage: %s", h.caller.lastSendMessageBody())
	}

	// Broadcast channel must be rejected even with matching RequestID.
	h.caller.mu.Lock()
	h.caller.getChatResult = json.RawMessage(`{"id":-10085,"type":"channel","title":"Announcements"}`)
	h.caller.mu.Unlock()
	h.handleUpdate(t, telego.Update{
		UpdateID: 133,
		Message: &telego.Message{
			MessageID: 61,
			Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			From:      &telego.User{ID: 77, LanguageCode: "en"},
			ChatShared: &telego.ChatShared{
				RequestID: int(requestChatLinkGroupID),
				ChatID:    -10085,
				Title:     "Announcements",
			},
		},
	})
	body := parseSendMessageRequest(t, h.caller.lastSendMessageBody())
	if !strings.Contains(body.Text, "Use this command in a group") {
		t.Fatalf("channel rejection text = %q, want group-only error", body.Text)
	}
}

func TestRegisterTelegramHandlersMigrateFromChatIDDoesNotTriggerGroupMessage(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:    -1000000000086,
		CreatorID: "creator-1",
		GroupName: "Upgraded VIP",
		Policy:    core.GroupPolicyKick,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 134,
		Message: &telego.Message{
			MessageID:         70,
			Chat:              telego.Chat{ID: -1000000000086, Type: telego.ChatTypeSupergroup},
			From:              &telego.User{ID: 77, FirstName: "Owner"},
			MigrateFromChatID: -86,
		},
	})
	// Must NOT call banChatMember or sendMessage for the paired migration service message.
	h.caller.assertExactMethods(t)
}

func TestRegisterTelegramHandlersCreatorLinkRetryFlow(t *testing.T) {
	t.Parallel()

	t.Run("edits_in_place_to_policy_picker_when_permissions_granted", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setOwnedCreator(core.Creator{ID: "creator-1", TwitchLogin: "streamer", OwnerTelegramID: 77})
		h.caller.setBotUserID()
		h.caller.mu.Lock()
		h.caller.getChatResult = json.RawMessage(`{"id":-10091,"type":"supergroup","title":"Retry VIP"}`)
		h.caller.mu.Unlock()
		h.caller.setChatMember(77, json.RawMessage(`{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}}`))
		h.caller.setChatMember(999, json.RawMessage(`{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"ImSub"},"can_invite_users":true,"can_restrict_members":true}`))

		h.handleUpdate(t, telego.Update{
			UpdateID: 140,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-retry-ok",
				Data: creatorLinkGroupRetryCallback(-10091),
				From: telego.User{ID: 77, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 88,
					Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
				},
			},
		})
		if h.caller.lastSendMessageBody() != nil {
			t.Fatalf("expected edit in place, got sendMessage: %s", h.caller.lastSendMessageBody())
		}
		editBody := string(h.caller.lastEditMessageBody())
		if !strings.Contains(editBody, "Retry VIP") || !strings.Contains(editBody, "creator:exec:link_group:observe:-10091") {
			t.Fatalf("editMessageText body = %s, want policy picker for Retry VIP", editBody)
		}
	})

	t.Run("already_linked_redirects_to_group_settings_in_place", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setOwnedCreator(core.Creator{ID: "creator-1", TwitchLogin: "streamer", OwnerTelegramID: 77})
		h.store.setManagedGroup(core.ManagedGroup{ChatID: -10092, CreatorID: "creator-1", GroupName: "Already VIP", Policy: core.GroupPolicyObserve})
		h.caller.mu.Lock()
		h.caller.getChatResult = json.RawMessage(`{"id":-10092,"type":"supergroup","title":"Already VIP"}`)
		h.caller.mu.Unlock()
		h.caller.setChatMember(77, json.RawMessage(`{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}}`))

		h.handleUpdate(t, telego.Update{
			UpdateID: 141,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-retry-linked",
				Data: creatorLinkGroupRetryCallback(-10092),
				From: telego.User{ID: 77, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 89,
					Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
				},
			},
		})
		if h.caller.lastSendMessageBody() != nil {
			t.Fatalf("expected edit in place, got sendMessage: %s", h.caller.lastSendMessageBody())
		}
		if editBody := string(h.caller.lastEditMessageBody()); !strings.Contains(editBody, "Group already linked") {
			t.Fatalf("editMessageText body = %s, want already-linked notice", editBody)
		}
	})

	t.Run("taken_by_other_edits_in_place_with_notice", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setOwnedCreator(core.Creator{ID: "creator-1", TwitchLogin: "streamer", OwnerTelegramID: 77})
		h.store.setManagedGroup(core.ManagedGroup{ChatID: -10093, CreatorID: "other-creator", GroupName: "Other VIP", Policy: core.GroupPolicyObserve})
		h.caller.mu.Lock()
		h.caller.getChatResult = json.RawMessage(`{"id":-10093,"type":"supergroup","title":"Other VIP"}`)
		h.caller.mu.Unlock()
		h.caller.setChatMember(77, json.RawMessage(`{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}}`))

		h.handleUpdate(t, telego.Update{
			UpdateID: 142,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-retry-taken",
				Data: creatorLinkGroupRetryCallback(-10093),
				From: telego.User{ID: 77, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 90,
					Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
				},
			},
		})
		if h.caller.lastSendMessageBody() != nil {
			t.Fatalf("expected edit in place, got sendMessage: %s", h.caller.lastSendMessageBody())
		}
		if editBody := string(h.caller.lastEditMessageBody()); !strings.Contains(editBody, "linked to another creator") {
			t.Fatalf("editMessageText body = %s, want taken-by-other notice", editBody)
		}
	})
}

func TestRegisterTelegramHandlersChatMemberJoinSkipsAdminAlertsWhenDisabled(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.caller.setChatAdministrators(json.RawMessage(`[
		{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}}
	]`))
	h.store.setManagedGroup(core.ManagedGroup{
		ChatID:                  -10094,
		CreatorID:               "creator-1",
		GroupName:               "Quiet VIP",
		Policy:                  core.GroupPolicyObserve,
		AdminJoinAlertsDisabled: true,
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 143,
		ChatMember: &telego.ChatMemberUpdated{
			Chat: telego.Chat{ID: -10094, Type: telego.ChatTypeSupergroup},
			From: telego.User{ID: 705, IsBot: false},
			OldChatMember: &telego.ChatMemberLeft{
				Status: telego.MemberStatusLeft,
				User:   telego.User{ID: 705, IsBot: false},
			},
			NewChatMember: &telego.ChatMemberMember{
				Status: telego.MemberStatusMember,
				User:   telego.User{ID: 705, IsBot: false},
			},
		},
	})

	// Expect only getMe + joining user's ephemeral notice; NO getChatAdministrators or admin sendMessage!
	h.caller.assertExactMethods(t, "getMe", "sendMessage")
	var body map[string]any
	if err := json.Unmarshal(h.caller.lastSendMessageBody(), &body); err != nil {
		t.Fatalf("json.Unmarshal(user notice) error = %v", err)
	}
	eph, ok := body["ephemeral_message_parameters"].(map[string]any)
	if !ok || eph["receiver_user_id"] != float64(705) {
		t.Fatalf("user notice ephemeral = %#v, want receiver_user_id=705", body["ephemeral_message_parameters"])
	}
}

func TestRegisterTelegramHandlersCreatorJoinAlertsCallbackTogglesFlag(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setOwnedCreator(core.Creator{ID: "creator-1", TwitchLogin: "streamer", OwnerTelegramID: 77})
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -10095, CreatorID: "creator-1", GroupName: "VIP", Policy: core.GroupPolicyObserve})

	h.handleUpdate(t, telego.Update{
		UpdateID: 144,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-alerts-off",
			Data: creatorGroupJoinAlertsExecuteCallback(-10095, "off"),
			From: telego.User{ID: 77, LanguageCode: "en"},
			Message: &telego.Message{
				MessageID: 91,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})

	group, ok, err := h.store.ManagedGroupByChatID(t.Context(), -10095)
	if err != nil || !ok || !group.AdminJoinAlertsDisabled {
		t.Fatalf("ManagedGroupByChatID after off = (%+v, %t, %v), want AdminJoinAlertsDisabled=true", group, ok, err)
	}
	if editBody := string(h.caller.lastEditMessageBody()); !strings.Contains(editBody, "Admin join alerts disabled") || !strings.Contains(editBody, "creator:exec:join_alerts:on:-10095") {
		t.Fatalf("editMessageText body = %s, want disabled notice and enable callback", editBody)
	}

	// Re-enable ("on" direction).
	h.handleUpdate(t, telego.Update{
		UpdateID: 1441,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-alerts-on",
			Data: creatorGroupJoinAlertsExecuteCallback(-10095, "on"),
			From: telego.User{ID: 77, LanguageCode: "en"},
			Message: &telego.Message{
				MessageID: 91,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			},
		},
	})
	group, ok, err = h.store.ManagedGroupByChatID(t.Context(), -10095)
	if err != nil || !ok || group.AdminJoinAlertsDisabled {
		t.Fatalf("ManagedGroupByChatID after on = (%+v, %t, %v), want AdminJoinAlertsDisabled=false", group, ok, err)
	}
	if editBody := string(h.caller.lastEditMessageBody()); !strings.Contains(editBody, "Admin join alerts enabled") || !strings.Contains(editBody, "creator:exec:join_alerts:off:-10095") {
		t.Fatalf("editMessageText body = %s, want enabled notice and disable callback", editBody)
	}

	// Forged callback from non-owner must not mutate the group.
	h.store.setOwnedCreator(core.Creator{ID: "creator-other", TwitchLogin: "other", OwnerTelegramID: 888})
	h.handleUpdate(t, telego.Update{
		UpdateID: 1442,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-alerts-forged",
			Data: creatorGroupJoinAlertsExecuteCallback(-10095, "off"),
			From: telego.User{ID: 888, LanguageCode: "en"},
			Message: &telego.Message{
				MessageID: 92,
				Chat:      telego.Chat{ID: 888, Type: telego.ChatTypePrivate},
			},
		},
	})
	group, ok, err = h.store.ManagedGroupByChatID(t.Context(), -10095)
	if err != nil || !ok || group.AdminJoinAlertsDisabled {
		t.Fatalf("ManagedGroupByChatID after forged callback = (%+v, %t, %v), want unchanged AdminJoinAlertsDisabled=false", group, ok, err)
	}
}

func TestRegisterTelegramHandlersMyChatMemberCompromisedPermissionsSendsAdminEphemeralAndOwnerDM(t *testing.T) {
	t.Parallel()

	t.Run("owner_dm_and_admin_ephemerals", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.controller.cfg.WebAppPath = "/app/creator"
		h.caller.setChatAdministrators(json.RawMessage(`[
			{"status":"creator","user":{"id":77,"is_bot":false,"first_name":"Owner"}},
			{"status":"administrator","user":{"id":88,"is_bot":false,"first_name":"Mod"}},
			{"status":"administrator","user":{"id":999,"is_bot":true,"first_name":"ImSub"}}
		]`))
		h.store.setOwnedCreator(core.Creator{ID: "creator-1", TwitchLogin: "streamer", OwnerTelegramID: 77})
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:               -10096,
			CreatorID:            "creator-1",
			GroupName:            "VIP",
			Policy:               core.GroupPolicyObserve,
			RegistrationThreadID: 44,
		})

		h.handleUpdate(t, telego.Update{
			UpdateID: 145,
			MyChatMember: &telego.ChatMemberUpdated{
				Chat: telego.Chat{ID: -10096, Type: telego.ChatTypeSupergroup, Title: "VIP"},
				From: telego.User{ID: 77, LanguageCode: "en"},
				OldChatMember: &telego.ChatMemberAdministrator{
					Status:             telego.MemberStatusAdministrator,
					User:               telego.User{ID: 999, IsBot: true},
					CanInviteUsers:     true,
					CanRestrictMembers: true,
				},
				NewChatMember: &telego.ChatMemberAdministrator{
					Status:             telego.MemberStatusAdministrator,
					User:               telego.User{ID: 999, IsBot: true},
					CanInviteUsers:     true,
					CanRestrictMembers: false,
				},
			},
		})

		// Expect owner DM + getChatAdministrators + 2 strict-ephemeral admin notices (zero public group posts).
		h.caller.assertExactMethods(t, "sendMessage", "getChatAdministrators", "sendMessage", "sendMessage")
		h.caller.mu.Lock()
		bodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendMessage"]...)
		h.caller.mu.Unlock()
		if len(bodies) != 3 {
			t.Fatalf("sendMessage count = %d, want 3", len(bodies))
		}
		var dm map[string]any
		if err := json.Unmarshal(bodies[0], &dm); err != nil {
			t.Fatalf("unmarshal owner DM: %v", err)
		}
		if dm["chat_id"] != float64(77) {
			t.Fatalf("owner DM chat_id = %v, want 77", dm["chat_id"])
		}
		if !strings.Contains(string(bodies[0]), "creator:pick:group:-10096") || !strings.Contains(string(bodies[0]), "?group=-10096") {
			t.Fatalf("owner DM = %s, want Open group settings callback and Settings App ?group=-10096 link", bodies[0])
		}
		for i := 1; i <= 2; i++ {
			var msg map[string]any
			if err := json.Unmarshal(bodies[i], &msg); err != nil {
				t.Fatalf("unmarshal admin msg[%d]: %v", i, err)
			}
			if msg["chat_id"] != float64(-10096) || msg["message_thread_id"] != float64(44) {
				t.Fatalf("admin msg[%d] chat/thread = (%v,%v), want (-10096, 44)", i, msg["chat_id"], msg["message_thread_id"])
			}
			if _, ok := msg["ephemeral_message_parameters"].(map[string]any); !ok {
				t.Fatalf("admin msg[%d] missing ephemeral_message_parameters: %s", i, bodies[i])
			}
		}
	})

	t.Run("admin_lookup_error_still_sends_owner_dm_without_public_spam", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.caller.setMethodError("getChatAdministrators", errors.New("telegram timeout"))
		h.store.setOwnedCreator(core.Creator{ID: "creator-1", TwitchLogin: "streamer", OwnerTelegramID: 77})
		h.store.setManagedGroup(core.ManagedGroup{ChatID: -10098, CreatorID: "creator-1", GroupName: "VIP", Policy: core.GroupPolicyObserve})

		h.handleUpdate(t, telego.Update{
			UpdateID: 1451,
			MyChatMember: &telego.ChatMemberUpdated{
				Chat: telego.Chat{ID: -10098, Type: telego.ChatTypeSupergroup, Title: "VIP"},
				From: telego.User{ID: 77, LanguageCode: "en"},
				OldChatMember: &telego.ChatMemberAdministrator{
					Status:             telego.MemberStatusAdministrator,
					User:               telego.User{ID: 999, IsBot: true},
					CanInviteUsers:     true,
					CanRestrictMembers: true,
				},
				NewChatMember: &telego.ChatMemberAdministrator{
					Status:             telego.MemberStatusAdministrator,
					User:               telego.User{ID: 999, IsBot: true},
					CanInviteUsers:     false,
					CanRestrictMembers: true,
				},
			},
		})

		h.caller.assertExactMethods(t, "sendMessage", "getChatAdministrators")
	})

	t.Run("admin_lookup_error_without_owner_falls_back_to_group_post", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.caller.setMethodError("getChatAdministrators", errors.New("telegram timeout"))
		h.store.setManagedGroup(core.ManagedGroup{ChatID: -10099, CreatorID: "missing-creator", GroupName: "VIP", Policy: core.GroupPolicyObserve})

		h.handleUpdate(t, telego.Update{
			UpdateID: 1452,
			MyChatMember: &telego.ChatMemberUpdated{
				Chat: telego.Chat{ID: -10099, Type: telego.ChatTypeSupergroup, Title: "VIP"},
				From: telego.User{ID: 77, LanguageCode: "en"},
				OldChatMember: &telego.ChatMemberAdministrator{
					Status:             telego.MemberStatusAdministrator,
					User:               telego.User{ID: 999, IsBot: true},
					CanInviteUsers:     true,
					CanRestrictMembers: true,
				},
				NewChatMember: &telego.ChatMemberAdministrator{
					Status:             telego.MemberStatusAdministrator,
					User:               telego.User{ID: 999, IsBot: true},
					CanInviteUsers:     false,
					CanRestrictMembers: true,
				},
			},
		})

		h.caller.assertExactMethods(t, "getChatAdministrators", "sendMessage")
		var msg map[string]any
		if err := json.Unmarshal(h.caller.lastSendMessageBody(), &msg); err != nil {
			t.Fatalf("unmarshal fallback group msg: %v", err)
		}
		if msg["chat_id"] != float64(-10099) {
			t.Fatalf("fallback msg chat_id = %v, want -10099", msg["chat_id"])
		}
	})
}

func TestRegisterTelegramHandlersViewerOpenCallbackSendsNewMessagePreservingNotice(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.store.setViewerIdentity(core.UserIdentity{
		TelegramUserID:    55,
		TwitchUserID:      "tw-55",
		TwitchLogin:       "viewer55",
		TwitchDisplayName: "Viewer55",
	})

	h.handleUpdate(t, telego.Update{
		UpdateID: 147,
		CallbackQuery: &telego.CallbackQuery{
			ID:   "cb-viewer-open",
			Data: viewerOpenCallback(),
			From: telego.User{ID: 55, LanguageCode: "en"},
			Message: &telego.Message{
				MessageID: 99,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
			},
		},
	})

	if h.caller.lastEditMessageBody() != nil {
		t.Fatalf("viewer:open edited notice in place (%s), want new message so notice is preserved", h.caller.lastEditMessageBody())
	}
	h.caller.mu.Lock()
	richCount := len(h.caller.requestBodies["sendRichMessage"])
	sendCount := len(h.caller.requestBodies["sendMessage"])
	h.caller.mu.Unlock()
	if richCount+sendCount != 1 {
		t.Fatalf("send count = %d (rich=%d, plain=%d), want 1 new viewer dashboard message", richCount+sendCount, richCount, sendCount)
	}
}

func TestRegisterTelegramHandlersCreatorReconnectRequiredShowsFullDashboardAndLocalizedMenuButton(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	h.controller.cfg.WebAppPath = "/app/creator"
	h.store.setOwnedCreator(core.Creator{
		ID:              "creator-1",
		TwitchLogin:     "streamer",
		OwnerTelegramID: 77,
		AuthStatus:      core.CreatorAuthReconnectRequired,
		AuthStatusAt:    time.Date(2026, time.March, 11, 9, 30, 0, 0, time.UTC),
	})
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -10097, CreatorID: "creator-1", GroupName: "VIP", Policy: core.GroupPolicyObserve})

	h.handleUpdate(t, telego.Update{
		UpdateID: 146,
		Message: &telego.Message{
			MessageID: 12,
			Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
			From:      &telego.User{ID: 77, LanguageCode: "it"},
			Text:      "/creator",
		},
	})

	h.caller.mu.Lock()
	menuBodies := append([]json.RawMessage(nil), h.caller.requestBodies["setChatMenuButton"]...)
	richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
	h.caller.mu.Unlock()

	if len(menuBodies) != 1 || !strings.Contains(string(menuBodies[0]), `"text":"Impostazioni"`) {
		t.Fatalf("setChatMenuButton bodies = %s, want localized Italian Impostazioni label", menuBodies)
	}
	if len(richBodies) != 1 {
		t.Fatalf("sendRichMessage count = %d, want 1 rich creator dashboard", len(richBodies))
	}
	dash := string(richBodies[0])
	if !strings.Contains(dash, "Ricollega Twitch") || !strings.Contains(dash, "Copia link di accesso") || !strings.Contains(dash, "creator:open:groups") || !strings.Contains(dash, "reset:open") {
		t.Fatalf("creator dashboard during reconnect_required = %s, want Reconnect + Copy login link + Manage groups + Reset", dash)
	}
}

func TestRegisterTelegramHandlersStartVerifyDeepLink(t *testing.T) {
	t.Parallel()

	t.Run("unsigned_or_forged_verify_link_rejected_without_enumeration", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID:    55,
			TwitchUserID:      "tw-55",
			TwitchLogin:       "viewer55",
			TwitchDisplayName: "Viewer55",
		})
		h.store.setOwnedCreator(core.Creator{
			ID:                "creator-1",
			TwitchLogin:       "alpha_tv",
			TwitchDisplayName: "AlphaTV",
			OwnerTelegramID:   77,
		})
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -100201,
			CreatorID: "creator-1",
			GroupName: "Secret VIP Room",
			Policy:    core.GroupPolicyKick,
		})
		otherUserSig := h.controller.verifyGroupToken(-100201, 9999)

		for _, payload := range []string{"/start verify_-100201", "/start verify_-100201_0000000000000000", "/start verify_-100201_" + otherUserSig} {
			h.handleUpdate(t, telego.Update{
				UpdateID: 1470,
				Message: &telego.Message{
					MessageID: 14,
					Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
					From:      &telego.User{ID: 55, FirstName: "Bob", LanguageCode: "en"},
					Text:      payload,
				},
			})
		}

		h.caller.mu.Lock()
		richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
		h.caller.mu.Unlock()
		if len(richBodies) != 3 {
			t.Fatalf("sendRichMessage count = %d, want 3 generic dashboards", len(richBodies))
		}
		for i, raw := range richBodies {
			if strings.Contains(string(raw), "alpha_tv") || strings.Contains(string(raw), "Secret VIP Room") {
				t.Fatalf("forged verify probe[%d] leaked creator or group: %s", i, raw)
			}
		}
	})

	t.Run("linked_non_member_not_subscribed_hides_private_group_title", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID:    55,
			TwitchUserID:      "tw-55",
			TwitchLogin:       "viewer55",
			TwitchDisplayName: "Viewer55",
		})
		h.store.setOwnedCreator(core.Creator{
			ID:                "creator-1",
			TwitchLogin:       "alpha_tv",
			TwitchDisplayName: "AlphaTV",
			OwnerTelegramID:   77,
		})
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -100201,
			CreatorID: "creator-1",
			GroupName: "Secret VIP Room",
			Policy:    core.GroupPolicyKick,
		})
		h.caller.setChatMember(55, json.RawMessage(`{"status":"left","user":{"id":55,"is_bot":false,"first_name":"Bob"}}`))
		sig := h.controller.verifyGroupToken(-100201, 55)

		h.handleUpdate(t, telego.Update{
			UpdateID: 148,
			Message: &telego.Message{
				MessageID: 15,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, FirstName: "Bob", LanguageCode: "en"},
				Text:      "/start verify_-100201_" + sig,
			},
		})

		h.caller.mu.Lock()
		richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
		h.caller.mu.Unlock()
		if len(richBodies) != 1 {
			t.Fatalf("sendRichMessage count = %d, want 1", len(richBodies))
		}
		got := string(richBodies[0])
		if !strings.Contains(got, "https://www.twitch.tv/subs/alpha_tv") || !strings.Contains(got, "viewer:verify:-100201:"+sig) {
			t.Fatalf("verify prompt = %s, want Twitch subscribe link and signed viewer:verify callback", got)
		}
		if strings.Contains(got, "Secret VIP Room") {
			t.Fatalf("verify prompt leaked private group title to non-member: %s", got)
		}
	})

	t.Run("linked_member_not_subscribed_shows_group_and_subscribe_cta", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID:    55,
			TwitchUserID:      "tw-55",
			TwitchLogin:       "viewer55",
			TwitchDisplayName: "Viewer55",
		})
		h.store.setOwnedCreator(core.Creator{
			ID:                "creator-1",
			TwitchLogin:       "alpha_tv",
			TwitchDisplayName: "AlphaTV",
			OwnerTelegramID:   77,
		})
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -100202,
			CreatorID: "creator-1",
			GroupName: "VIP Lounge",
			Policy:    core.GroupPolicyGraceWeek,
		})
		h.caller.setChatMember(55, json.RawMessage(`{"status":"member","user":{"id":55,"is_bot":false,"first_name":"Bob"}}`))
		sig := h.controller.verifyGroupToken(-100202, 55)

		h.handleUpdate(t, telego.Update{
			UpdateID: 149,
			Message: &telego.Message{
				MessageID: 16,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, FirstName: "Bob", LanguageCode: "en"},
				Text:      "/start verify_-100202_" + sig,
			},
		})

		h.caller.mu.Lock()
		richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
		h.caller.mu.Unlock()
		if len(richBodies) != 1 {
			t.Fatalf("sendRichMessage count = %d, want 1", len(richBodies))
		}
		got := string(richBodies[0])
		if !strings.Contains(got, "VIP Lounge") || !strings.Contains(got, "https://www.twitch.tv/subs/alpha_tv") {
			t.Fatalf("verify prompt for member = %s, want VIP Lounge and subscribe URL", got)
		}
	})

	t.Run("linked_god_user_gets_verified_notice_not_subscribe_prompt", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		god := core.NewGodAccessChecker(55)
		h.controller.godAccess = god
		h.controller.SetViewerAccessUseCase(usecase.NewViewerAccessUseCase(core.NewViewerService(h.store, h.controller.ViewerGroupOps(), god, nil, nil), god, h.events))
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID:    55,
			TwitchUserID:      "tw-55",
			TwitchLogin:       "godviewer",
			TwitchDisplayName: "GodViewer",
		})
		h.store.setOwnedCreator(core.Creator{
			ID:                "creator-1",
			TwitchLogin:       "alpha_tv",
			TwitchDisplayName: "AlphaTV",
			OwnerTelegramID:   77,
		})
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -100206,
			CreatorID: "creator-1",
			GroupName: "VIP Lounge",
			Policy:    core.GroupPolicyObserve,
		})
		h.caller.setChatMember(55, json.RawMessage(`{"status":"member","user":{"id":55,"is_bot":false,"first_name":"God"}}`))
		sig := h.controller.verifyGroupToken(-100206, 55)

		h.handleUpdate(t, telego.Update{
			UpdateID: 1491,
			Message: &telego.Message{
				MessageID: 161,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, FirstName: "God", LanguageCode: "en"},
				Text:      "/start verify_-100206_" + sig,
			},
		})

		h.caller.mu.Lock()
		richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
		h.caller.mu.Unlock()
		if len(richBodies) != 1 {
			t.Fatalf("sendRichMessage count = %d, want 1", len(richBodies))
		}
		got := string(richBodies[0])
		if strings.Contains(got, "Subscription required") || !strings.Contains(got, "Subscription verified") {
			t.Fatalf("linked god user verify response = %s, want Subscription verified notice without Subscription required", got)
		}
	})

	t.Run("creator_owner_opening_own_verify_link_not_prompted_to_subscribe", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID:    77,
			TwitchUserID:      "tw-77",
			TwitchLogin:       "alpha_tv",
			TwitchDisplayName: "AlphaTV",
		})
		h.store.setOwnedCreator(core.Creator{
			ID:                "creator-1",
			TwitchLogin:       "alpha_tv",
			TwitchDisplayName: "AlphaTV",
			OwnerTelegramID:   77,
		})
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -100207,
			CreatorID: "creator-1",
			GroupName: "VIP Lounge",
			Policy:    core.GroupPolicyObserve,
		})
		sig := h.controller.verifyGroupToken(-100207, 77)

		h.handleUpdate(t, telego.Update{
			UpdateID: 1492,
			Message: &telego.Message{
				MessageID: 162,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 77, FirstName: "Owner", LanguageCode: "en"},
				Text:      "/start verify_-100207_" + sig,
			},
		})

		h.caller.mu.Lock()
		richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
		h.caller.mu.Unlock()
		if len(richBodies) != 1 || strings.Contains(string(richBodies[0]), "https://www.twitch.tv/subs/alpha_tv") {
			t.Fatalf("creator owner verify response = %s, should not tell owner to subscribe to themselves", richBodies)
		}
	})

	t.Run("linked_blocked_user_does_not_get_subscribe_prompt", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID:    55,
			TwitchUserID:      "tw-55",
			TwitchLogin:       "viewer55",
			TwitchDisplayName: "Viewer55",
		})
		h.store.setOwnedCreator(core.Creator{
			ID:                   "creator-1",
			TwitchLogin:          "alpha_tv",
			TwitchDisplayName:    "AlphaTV",
			OwnerTelegramID:      77,
			BlocklistSyncEnabled: true,
		})
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -100203,
			CreatorID: "creator-1",
			GroupName: "VIP Lounge",
			Policy:    core.GroupPolicyKick,
		})
		h.store.setCreatorBlocked("creator-1", "tw-55")
		sig := h.controller.verifyGroupToken(-100203, 55)

		h.handleUpdate(t, telego.Update{
			UpdateID: 150,
			Message: &telego.Message{
				MessageID: 17,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, FirstName: "Bob", LanguageCode: "en"},
				Text:      "/start verify_-100203_" + sig,
			},
		})

		h.caller.mu.Lock()
		richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
		h.caller.mu.Unlock()
		if len(richBodies) != 1 {
			t.Fatalf("sendRichMessage count = %d, want 1", len(richBodies))
		}
		if strings.Contains(string(richBodies[0]), "https://www.twitch.tv/subs/alpha_tv") {
			t.Fatalf("blocked user should not receive subscribe prompt: %s", richBodies[0])
		}
	})

	t.Run("unlinked_viewer_persists_verify_chat_id_in_oauth_state", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		sig := h.controller.verifyGroupToken(-100204, 55)

		h.handleUpdate(t, telego.Update{
			UpdateID: 151,
			Message: &telego.Message{
				MessageID: 18,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, FirstName: "Bob", LanguageCode: "en"},
				Text:      "/start verify_-100204_" + sig,
			},
		})

		if got := h.store.lastSavedStatePayload().VerifyChatID; got != -100204 {
			t.Fatalf("saved OAuthStatePayload.VerifyChatID = %d, want -100204", got)
		}
	})

	t.Run("viewer_verify_callback_rechecks_in_place_and_acks_refreshed", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setViewerIdentity(core.UserIdentity{
			TelegramUserID:    55,
			TwitchUserID:      "tw-55",
			TwitchLogin:       "viewer55",
			TwitchDisplayName: "Viewer55",
		})
		h.store.setOwnedCreator(core.Creator{
			ID:                "creator-1",
			TwitchLogin:       "alpha_tv",
			TwitchDisplayName: "AlphaTV",
			OwnerTelegramID:   77,
		})
		h.store.setManagedGroup(core.ManagedGroup{
			ChatID:    -100205,
			CreatorID: "creator-1",
			GroupName: "VIP Lounge",
			Policy:    core.GroupPolicyObserve,
		})
		sig := h.controller.verifyGroupToken(-100205, 55)

		h.handleUpdate(t, telego.Update{
			UpdateID: 152,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-verify-recheck",
				Data: viewerVerifyCallback(-100205, sig),
				From: telego.User{ID: 55, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 95,
					Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				},
			},
		})

		if editBody := string(h.caller.lastEditMessageBody()); !strings.Contains(editBody, "https://www.twitch.tv/subs/alpha_tv") {
			t.Fatalf("editMessageText = %s, want subscribe CTA on recheck", editBody)
		}
		h.caller.mu.Lock()
		ackBodies := append([]json.RawMessage(nil), h.caller.requestBodies["answerCallbackQuery"]...)
		h.caller.mu.Unlock()
		if len(ackBodies) != 1 || !strings.Contains(string(ackBodies[0]), "Status refreshed") {
			t.Fatalf("answerCallbackQuery = %s, want Status refreshed ack", ackBodies)
		}
	})
}

func TestSendSubscriptionEndDMTrackedFilteringAndMixedBuckets(t *testing.T) {
	t.Parallel()

	h := newRouteTestHarness(t)
	now := time.Date(2026, time.March, 11, 10, 0, 0, 0, time.UTC)
	h.controller.now = func() time.Time { return now }
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -1001, CreatorID: "c1", GroupName: "Immediate VIP"})
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -1002, CreatorID: "c1", GroupName: "Grace 24h"})
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -1003, CreatorID: "c1", GroupName: "Grace 72h"})
	h.store.setManagedGroup(core.ManagedGroup{ChatID: -1004, CreatorID: "c1", GroupName: "Never Joined"})

	trackedSet := map[int64]struct{}{
		-1001: {},
		-1002: {},
		-1003: {},
	}
	h.controller.sendSubscriptionEndDM(t.Context(), core.PreparedEnd{
		Found:                 true,
		TelegramUserID:        55,
		Language:              "en",
		BroadcasterLogin:      "alpha_tv",
		ImmediateGroupChatIDs: []int64{-1001, -1004},
		GraceBuckets: []core.GraceBucket{
			{Grace: core.SubscriptionEndGrace72h, ChatIDs: []int64{-1003}, DueAt: now.Add(72 * time.Hour)},
			{Grace: core.SubscriptionEndGrace24h, ChatIDs: []int64{-1002, -1004}, DueAt: now.Add(24 * time.Hour)},
		},
	}, trackedSet)

	h.caller.mu.Lock()
	richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
	h.caller.mu.Unlock()
	if len(richBodies) != 1 {
		t.Fatalf("sendRichMessage count = %d, want 1", len(richBodies))
	}
	got := string(richBodies[0])
	if !strings.Contains(got, "Removed immediately") || !strings.Contains(got, "Immediate VIP") {
		t.Fatalf("DM missing immediate-removal row: %s", got)
	}
	if !strings.Contains(got, "Grace (24h left)") || !strings.Contains(got, "Grace 24h") {
		t.Fatalf("DM missing 24h grace bucket row: %s", got)
	}
	if !strings.Contains(got, "Grace (72h left)") || !strings.Contains(got, "Grace 72h") {
		t.Fatalf("DM missing 72h grace bucket row: %s", got)
	}
	if strings.Contains(got, "Never Joined") {
		t.Fatalf("DM listed untracked group viewer was never in: %s", got)
	}
}

func TestRegisterTelegramHandlersReportFlow(t *testing.T) {
	t.Parallel()

	t.Run("inline_report_saves_multiline_feedback_and_confirms", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setOwnedCreator(core.Creator{ID: "c1", TwitchLogin: "alpha_tv", OwnerTelegramID: 77})

		h.handleUpdate(t, telego.Update{
			UpdateID: 201,
			Message: &telego.Message{
				MessageID: 1,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 77, LanguageCode: "en"},
				Text:      "/report First line\nSecond line",
			},
		})

		h.store.mu.Lock()
		reports := append([]core.FeedbackReport(nil), h.store.feedbackReports...)
		h.store.mu.Unlock()
		if len(reports) != 1 || reports[0].ID != "rpt-1" || reports[0].Role != core.FeedbackRoleCreator || reports[0].Message != "First line\nSecond line" {
			t.Fatalf("saved reports = %+v", reports)
		}
		h.caller.mu.Lock()
		richBodies := append([]json.RawMessage(nil), h.caller.requestBodies["sendRichMessage"]...)
		h.caller.mu.Unlock()
		if len(richBodies) != 1 || !strings.Contains(string(richBodies[0]), "rpt-1") {
			t.Fatalf("confirmation = %s, want rpt-1", richBodies)
		}
	})

	t.Run("interactive_report_captures_next_message_and_handles_cancel", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.store.setViewerIdentity(core.UserIdentity{TelegramUserID: 55, TwitchUserID: "tw-55", TwitchLogin: "viewer55"})

		// 1. /report with no body opens interactive prompt.
		h.handleUpdate(t, telego.Update{
			UpdateID: 202,
			Message: &telego.Message{
				MessageID: 10,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, LanguageCode: "it"},
				Text:      "/report",
			},
		})
		// 2. Next plain message is captured as feedback.
		h.handleUpdate(t, telego.Update{
			UpdateID: 203,
			Message: &telego.Message{
				MessageID: 11,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, LanguageCode: "it"},
				Text:      "Ottimo lavoro con la mini app!",
			},
		})

		h.store.mu.Lock()
		reports := append([]core.FeedbackReport(nil), h.store.feedbackReports...)
		h.store.mu.Unlock()
		if len(reports) != 1 || reports[0].Role != core.FeedbackRoleViewer || reports[0].Message != "Ottimo lavoro con la mini app!" {
			t.Fatalf("interactive saved reports = %+v", reports)
		}

		// 3. Subsequent message is NOT captured (normal help fallback).
		h.handleUpdate(t, telego.Update{
			UpdateID: 204,
			Message: &telego.Message{
				MessageID: 12,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, LanguageCode: "it"},
				Text:      "hello?",
			},
		})
		h.store.mu.Lock()
		countAfter := len(h.store.feedbackReports)
		h.store.mu.Unlock()
		if countAfter != 1 {
			t.Fatalf("subsequent plain message was wrongly captured as report: count=%d", countAfter)
		}

		// 4. Open via callback (e.g. from /info), then cancel.
		h.handleUpdate(t, telego.Update{
			UpdateID: 205,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-report-open",
				Data: reportOpenCallback(),
				From: telego.User{ID: 55, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 13,
					Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				},
			},
		})
		h.handleUpdate(t, telego.Update{
			UpdateID: 206,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-report-cancel",
				Data: reportCancelCallback(),
				From: telego.User{ID: 55, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 14,
					Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				},
			},
		})
		if editBody := string(h.caller.lastEditMessageBody()); !strings.Contains(editBody, "Feedback cancelled") {
			t.Fatalf("cancel edit body = %s, want Feedback cancelled", editBody)
		}
	})

	t.Run("running_other_command_clears_pending_report", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.handleUpdate(t, telego.Update{
			UpdateID: 207,
			Message: &telego.Message{
				MessageID: 20,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, LanguageCode: "en"},
				Text:      "/report",
			},
		})
		h.handleUpdate(t, telego.Update{
			UpdateID: 208,
			Message: &telego.Message{
				MessageID: 21,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, LanguageCode: "en"},
				Text:      "/info",
			},
		})
		h.handleUpdate(t, telego.Update{
			UpdateID: 209,
			Message: &telego.Message{
				MessageID: 22,
				Chat:      telego.Chat{ID: 55, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 55, LanguageCode: "en"},
				Text:      "Not a feedback message",
			},
		})
		h.store.mu.Lock()
		got := len(h.store.feedbackReports)
		h.store.mu.Unlock()
		if got != 0 {
			t.Fatalf("feedbackReports = %d, want 0 after /info cleared pending state", got)
		}
	})

	t.Run("bot_mention_caption_sticker_too_long_rate_limit_and_navigation_edge_cases", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)

		// 1. /report@imsub_bot text saves inline cleanly.
		h.handleUpdate(t, telego.Update{
			UpdateID: 210,
			Message: &telego.Message{
				MessageID: 30,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      "/report@imsub_bot Mentioned feedback",
			},
		})
		h.store.mu.Lock()
		if len(h.store.feedbackReports) != 1 || h.store.feedbackReports[0].Message != "Mentioned feedback" {
			t.Fatalf("after /report@bot = %+v", h.store.feedbackReports)
		}
		h.store.mu.Unlock()

		// 2. Stale Cancel button after successful submission acks "Nothing to cancel" without editing.
		editsBefore := h.caller.methodCount("editMessageText")
		h.handleUpdate(t, telego.Update{
			UpdateID: 211,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-stale-cancel",
				Data: reportCancelCallback(),
				From: telego.User{ID: 66, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 31,
					Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				},
			},
		})
		if h.caller.methodCount("editMessageText") != editsBefore {
			t.Fatal("stale cancel should not edit old prompt message")
		}
		var ack answerCallbackRequest
		if err := json.Unmarshal(h.caller.lastAnswerCallbackBody(), &ack); err != nil {
			t.Fatalf("unmarshal stale cancel ack: %v", err)
		}
		if !strings.Contains(ack.Text, "Nothing to cancel") {
			t.Fatalf("stale cancel ack = %q, want Nothing to cancel", ack.Text)
		}

		// 3. Arm interactive, send sticker (empty -> re-arm), send too-long (re-arm), then photo with `/report ...` caption.
		h.handleUpdate(t, telego.Update{
			UpdateID: 212,
			Message: &telego.Message{
				MessageID: 32,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      "/report",
			},
		})
		h.handleUpdate(t, telego.Update{
			UpdateID: 213,
			Message: &telego.Message{
				MessageID: 33,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
			},
		})
		if body := string(h.caller.lastSendMessageBody()); !strings.Contains(body, "Please send a text message") {
			t.Fatalf("sticker reply = %s, want empty validation", body)
		}
		h.handleUpdate(t, telego.Update{
			UpdateID: 214,
			Message: &telego.Message{
				MessageID: 34,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      strings.Repeat("x", core.MaxFeedbackMessageRunes+10),
			},
		})
		if body := string(h.caller.lastSendMessageBody()); !strings.Contains(body, "Message too long") {
			t.Fatalf("too long reply = %s, want too long validation", body)
		}
		h.handleUpdate(t, telego.Update{
			UpdateID: 215,
			Message: &telego.Message{
				MessageID: 35,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Caption:   "/report Bug visible in screenshot",
			},
		})
		h.store.mu.Lock()
		if len(h.store.feedbackReports) != 2 || h.store.feedbackReports[1].Message != "Bug visible in screenshot" {
			t.Fatalf("photo caption report = %+v", h.store.feedbackReports)
		}
		h.store.mu.Unlock()

		// 4. Arm interactive, then tap a non-report callback (viewer:refresh) -> clears pending state.
		h.handleUpdate(t, telego.Update{
			UpdateID: 216,
			Message: &telego.Message{
				MessageID: 36,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      "/report",
			},
		})
		h.handleUpdate(t, telego.Update{
			UpdateID: 217,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-viewer-nav",
				Data: viewerRefreshCallback(),
				From: telego.User{ID: 66, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 37,
					Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				},
			},
		})
		h.handleUpdate(t, telego.Update{
			UpdateID: 218,
			Message: &telego.Message{
				MessageID: 38,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      "Should not be captured after viewer button",
			},
		})
		h.store.mu.Lock()
		if len(h.store.feedbackReports) != 2 {
			t.Fatalf("non-report callback failed to clear pending state: reports=%d", len(h.store.feedbackReports))
		}
		h.store.mu.Unlock()

		// 5. Arm interactive, then send unknown /foo command -> clears pending state.
		h.handleUpdate(t, telego.Update{
			UpdateID: 219,
			Message: &telego.Message{
				MessageID: 39,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      "/report",
			},
		})
		h.handleUpdate(t, telego.Update{
			UpdateID: 220,
			Message: &telego.Message{
				MessageID: 40,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      "/unknowncmd",
			},
		})
		h.handleUpdate(t, telego.Update{
			UpdateID: 221,
			Message: &telego.Message{
				MessageID: 41,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      "Also not feedback",
			},
		})
		h.store.mu.Lock()
		if len(h.store.feedbackReports) != 2 {
			t.Fatalf("unknown slash command failed to clear pending state: reports=%d", len(h.store.feedbackReports))
		}
		// 6. Rate-limited user gets rate-limited immediately on interactive /report before typing.
		h.store.feedbackSubmissions[66] = core.FeedbackRateLimitMax
		h.store.mu.Unlock()
		h.handleUpdate(t, telego.Update{
			UpdateID: 222,
			Message: &telego.Message{
				MessageID: 42,
				Chat:      telego.Chat{ID: 66, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 66, LanguageCode: "en"},
				Text:      "/report",
			},
		})
		if body := string(h.caller.lastSendMessageBody()); !strings.Contains(body, "Too many reports") {
			t.Fatalf("rate-limited /report reply = %s, want Too many reports", body)
		}
	})

	t.Run("reset_erases_feedback_only_user_and_surfaces_partial_cleanup_failure", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)

		// Feedback-only user (no viewer, no creator) submits a report.
		h.handleUpdate(t, telego.Update{
			UpdateID: 230,
			Message: &telego.Message{
				MessageID: 50,
				Chat:      telego.Chat{ID: 88, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 88, LanguageCode: "en"},
				Text:      "/report Please delete this later",
			},
		})

		// /reset offers feedback-only deletion confirmation.
		h.handleUpdate(t, telego.Update{
			UpdateID: 231,
			Message: &telego.Message{
				MessageID: 51,
				Chat:      telego.Chat{ID: 88, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 88, LanguageCode: "en"},
				Text:      "/reset",
			},
		})
		if body := string(h.caller.lastSendMessageBody()); !strings.Contains(body, "Delete feedback data?") || !strings.Contains(body, resetExecuteCallback(resetScopeFeedback)) {
			t.Fatalf("feedback-only /reset prompt = %s", body)
		}

		// Confirm reset:exec:feedback permanently deletes reports and records receipt.
		h.handleUpdate(t, telego.Update{
			UpdateID: 232,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-reset-feedback",
				Data: resetExecuteCallback(resetScopeFeedback),
				From: telego.User{ID: 88, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 52,
					Chat:      telego.Chat{ID: 88, Type: telego.ChatTypePrivate},
				},
			},
		})
		if body := string(h.caller.lastEditMessageBody()); !strings.Contains(body, "Feedback data deleted") || !strings.Contains(body, "Receipt ID") {
			t.Fatalf("feedback-only reset completion = %s", body)
		}
		h.store.mu.Lock()
		remaining := len(h.store.feedbackReports)
		h.store.mu.Unlock()
		if remaining != 0 {
			t.Fatalf("feedback reports remaining after feedback reset = %d, want 0", remaining)
		}

		// Partial failure during linked viewer reset surfaces warning instead of silent success.
		h.store.setViewerIdentity(core.UserIdentity{TelegramUserID: 99, TwitchUserID: "tw-99", TwitchLogin: "v99"})
		h.store.mu.Lock()
		h.store.deleteFeedbackErr = errors.New("redis write failed")
		h.store.mu.Unlock()
		h.handleUpdate(t, telego.Update{
			UpdateID: 233,
			CallbackQuery: &telego.CallbackQuery{
				ID:   "cb-reset-viewer-partial",
				Data: resetExecuteCallback(resetScopeViewer),
				From: telego.User{ID: 99, LanguageCode: "en"},
				Message: &telego.Message{
					MessageID: 53,
					Chat:      telego.Chat{ID: 99, Type: telego.ChatTypePrivate},
				},
			},
		})
		if body := string(h.caller.lastEditMessageBody()); !strings.Contains(body, "could not be fully cleared") {
			t.Fatalf("partial cleanup failure body = %s, want warning", body)
		}
	})

	t.Run("nil_feedback_usecase_returns_error_view", func(t *testing.T) {
		t.Parallel()
		h := newRouteTestHarness(t)
		h.controller.feedback = nil

		h.handleUpdate(t, telego.Update{
			UpdateID: 240,
			Message: &telego.Message{
				MessageID: 60,
				Chat:      telego.Chat{ID: 77, Type: telego.ChatTypePrivate},
				From:      &telego.User{ID: 77, LanguageCode: "en"},
				Text:      "/report hi",
			},
		})
		if body := string(h.caller.lastSendMessageBody()); !strings.Contains(body, "save feedback") {
			t.Fatalf("nil feedback reply = %s, want error view", body)
		}
	})
}
