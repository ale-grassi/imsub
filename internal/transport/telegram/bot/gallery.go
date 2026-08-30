package bot

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/client"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
)

// PreviewButton is a gallery-friendly representation of one inline button.
type PreviewButton struct {
	Label             string
	Kind              string
	Target            string
	Style             string
	HasIcon           bool
	IconCustomEmojiID string
	Disabled          bool
}

const (
	previewButtonCallback = "callback"
	previewButtonURL      = "url"
	previewButtonCopy     = "copy"
	previewButtonWebApp   = "webapp"
	previewButtonDisabled = "disabled"
)

// PreviewView is a gallery-friendly render of one Telegram message state.
type PreviewView struct {
	Text           string
	DisablePreview bool
	Buttons        [][]PreviewButton
	RichMessage    *telego.InputRichMessage
}

// PreviewScenario describes one meaningful message state for gallery rendering.
type PreviewScenario struct {
	ID     string
	Group  string
	Title  string
	Notes  string
	Render func(lang string) PreviewView
}

// PreviewScenarios returns a curated catalog of Telegram message states.
func PreviewScenarios() []PreviewScenario {
	return []PreviewScenario{
		{
			ID:    "viewer-onboarding",
			Group: "Viewer",
			Title: "/start onboarding prompt",
			Notes: "Viewer has not linked Twitch yet.",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildViewerPromptView(lang, "Alex", "https://example.com/oauth/viewer"))
			},
		},
		{
			ID:    "viewer-linked-no-subs",
			Group: "Viewer",
			Title: "Linked account, no active subscriptions",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildViewerLinkedView(lang, core.UserIdentity{TwitchLogin: "viewer_name", TwitchDisplayName: "Viewer Name"}, core.JoinTargets{}))
			},
		},
		{
			ID:    "viewer-linked-with-groups",
			Group: "Viewer",
			Title: "Linked account, active subscriptions with join buttons",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildViewerLinkedView(lang, core.UserIdentity{TwitchLogin: "viewer_name", TwitchDisplayName: "Viewer Name"}, core.JoinTargets{
					ActiveCreatorNames: []string{"streamer_one", "streamer_two"},
					JoinLinks: []core.JoinLink{
						{CreatorName: "streamer_one", GroupName: "VIP Lounge", InviteLink: "https://t.me/+vip"},
						{CreatorName: "streamer_two", GroupName: "Patrons", InviteLink: "https://t.me/+patrons"},
					},
				}))
			},
		},
		{
			ID:    "viewer-linked-no-groups-yet",
			Group: "Viewer",
			Title: "Linked account, subscriptions found but no linked groups",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildViewerLinkedView(lang, core.UserIdentity{TwitchLogin: "viewer_name", TwitchDisplayName: "Viewer Name"}, core.JoinTargets{
					ActiveCreatorNames: []string{"streamer_one", "streamer_two"},
				}))
			},
		},
		{
			ID:    "viewer-error",
			Group: "Viewer",
			Title: "Generic viewer error",
			Notes: "Covers OAuth failures and status load failures while keeping Refresh and Reset available.",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildViewerErrorView(lang))
			},
		},
		{
			ID:    "subscription-start",
			Group: "Viewer",
			Title: "Subscription start notification",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildSubscriptionStartView(lang, core.UserIdentity{
					TwitchLogin:       "viewer_one",
					TwitchDisplayName: "Viewer One",
				}, "streamer_one", core.JoinTargets{
					ActiveCreatorNames: []string{"streamer_one"},
					JoinLinks: []core.JoinLink{
						{CreatorName: "streamer_one", GroupName: "VIP Lounge", InviteLink: "https://t.me/+vip"},
					},
				}))
			},
		},
		{
			ID:    "subscription-grace-start",
			Group: "Viewer",
			Title: "Grace period active",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildSubscriptionGraceStartView(lang, "streamer_one", sampleTime(72*time.Hour)))
			},
		},
		{
			ID:    "subscription-end",
			Group: "Viewer",
			Title: "Subscription expired",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildSubscriptionEndView(lang, "streamer_one"))
			},
		},
		{
			ID:    "creator-onboarding",
			Group: "Creator",
			Title: "/creator onboarding prompt",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorPromptView(lang, "https://example.com/oauth/creator", false))
			},
		},
		{
			ID:    "creator-reconnect-prompt",
			Group: "Creator",
			Title: "Creator reconnect prompt",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorPromptView(lang, "https://example.com/oauth/creator/reconnect", true))
			},
		},
		{
			ID:    "creator-status-no-groups",
			Group: "Creator",
			Title: "Creator dashboard with no linked groups",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorStatusView(lang, "", "imsub_bot", "https://example.com/app/creator", sampleCreator(), core.Status{
					Auth:         core.CreatorAuthHealthy,
					LastSyncAt:   sampleTime(0),
					AuthStatusAt: sampleTime(-24 * time.Hour),
				}, nil))
			},
		},
		{
			ID:    "creator-status-active-single-group",
			Group: "Creator",
			Title: "Creator dashboard with one linked group",
			Render: func(lang string) PreviewView {
				creator := sampleCreator()
				creator.BlocklistSyncEnabled = true
				creator.SubscriptionEndGrace = core.SubscriptionEndGrace48h
				return previewFromShared(buildCreatorStatusView(lang, "", "imsub_bot", "https://example.com/app/creator", creator, core.Status{
					EventSub:           core.EventSubActive,
					Auth:               core.CreatorAuthHealthy,
					LastSyncAt:         sampleTime(-2 * time.Hour),
					SubscriberCount:    128,
					HasSubscriberCount: true,
					BannedUserCount:    4,
					HasBannedUserCount: true,
				}, []core.ManagedGroup{sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserveWarn)}))
			},
		},
		{
			ID:    "creator-reconnect-mismatch",
			Group: "Creator",
			Title: "Creator reconnect mismatch",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextView(lang, msgCreatorReconnectMismatch))
			},
		},
		{
			ID:    "creator-manage-groups",
			Group: "Creator",
			Title: "Manage groups",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorManagedGroupsView(lang, []core.ManagedGroup{
					sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserveWarn),
					sampleGroup("Patrons", 1002, core.GroupPolicyKick),
				}, ""))
			},
		},
		{
			ID:    "creator-group-settings",
			Group: "Creator",
			Title: "Group settings",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupSettingsView(lang, core.Creator{}, sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserveWarn), creatorMenuCallback(), ""))
			},
		},
		{
			ID:    "creator-group-language-picker",
			Group: "Creator",
			Title: "Group language picker",
			Render: func(lang string) PreviewView {
				group := sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserveWarn)
				group.Language = "it"
				return previewFromShared(buildCreatorGroupLanguagePickerView(lang, group))
			},
		},
		{
			ID:    "creator-group-policy-picker",
			Group: "Creator",
			Title: "Group policy picker",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupPolicyPickerView(lang, sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserve)))
			},
		},
		{
			ID:    "creator-group-policy-confirm",
			Group: "Creator",
			Title: "Group policy change confirmation",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupPolicyConfirmView(lang, sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserve), core.GroupPolicyGraceWeek))
			},
		},
		{
			ID:    "creator-group-unregister-confirm",
			Group: "Creator",
			Title: "Creator unlink-group confirmation",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupUnregisterConfirmView(lang, sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserve), creatorMenuCallback()))
			},
		},
		{
			ID:    "creator-group-unregistered",
			Group: "Creator",
			Title: "Creator group unlinked result",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextViewWithArgs(lang, msgCreatorGroupUnregistered, "VIP Lounge"))
			},
		},
		{
			ID:    "creator-group-policy-updated",
			Group: "Creator",
			Title: "Group policy saved",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextViewWithArgs(lang, msgCreatorGroupPolicyUpdated, "VIP Lounge", formatCreatorGroupPolicyValue(lang, core.GroupPolicyKick)))
			},
		},
		{
			ID:    "creator-group-language-updated",
			Group: "Creator",
			Title: "Group language saved",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextViewWithArgs(lang, msgCreatorGroupLanguageUpdated, "VIP Lounge", formatGroupLanguageValue(lang, "it")))
			},
		},
		{
			ID:    "creator-grace-picker",
			Group: "Creator",
			Title: "Grace-period picker",
			Render: func(lang string) PreviewView {
				creator := sampleCreator()
				creator.SubscriptionEndGrace = core.SubscriptionEndGrace24h
				return previewFromShared(buildCreatorGracePickerView(lang, creator))
			},
		},
		{
			ID:    "creator-grace-updated",
			Group: "Creator",
			Title: "Grace-period updated",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextViewWithArgs(lang, msgCreatorGraceUpdated, formatCreatorGraceValue(lang, core.SubscriptionEndGrace48h)))
			},
		},
		{
			ID:    "creator-blocklist-on",
			Group: "Creator",
			Title: "Twitch ban sync enabled notice",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextView(lang, msgCreatorBlocklistOnNotice))
			},
		},
		{
			ID:    "creator-blocklist-off",
			Group: "Creator",
			Title: "Twitch ban sync disabled notice",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextView(lang, msgCreatorBlocklistOffNotice))
			},
		},
		{
			ID:    "group-not-group",
			Group: "Group/Admin",
			Title: "Command used outside a group",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextView(lang, msgGroupNotGroup))
			},
		},
		{
			ID:    "group-not-admin",
			Group: "Group/Admin",
			Title: "Non-admin tried group command",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextView(lang, msgGroupNotAdmin))
			},
		},
		{
			ID:    "group-not-creator",
			Group: "Group/Admin",
			Title: "Group registration without creator setup",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextView(lang, msgGroupNotCreator))
			},
		},
		{
			ID:    "group-policy-prompt",
			Group: "Group/Admin",
			Title: "Group policy prompt",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupRegistrationPolicyPromptView(lang, 0, -1001, 0, 0))
			},
		},
		{
			ID:    "group-policy-prompt-existing-members",
			Group: "Group/Admin",
			Title: "Group policy prompt with existing members",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupRegistrationPolicyPromptView(lang, 0, -1001, 0, 8))
			},
		},
		{
			ID:    "group-registration-registered",
			Group: "Group/Admin",
			Title: "Group linked result",
			Render: func(lang string) PreviewView {
				view, _ := buildGroupRegistrationView(lang, 0, "imsub_bot", usecase.RegisterGroupResult{
					Outcome: usecase.RegisterGroupOutcomeRegistered,
					Creator: sampleCreator(),
					ExistingGroup: core.ManagedGroup{
						GroupName: "VIP Lounge",
						Policy:    core.GroupPolicyObserveWarn,
					},
				})
				return previewFromGroupRegistration(view)
			},
		},
		{
			ID:    "group-settings-warnings",
			Group: "Group/Admin",
			Title: "Settings warnings block",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupSettingWarningsView(lang, 0, sampleGroupIssues(lang)))
			},
		},
		{
			ID:    "group-setup-permissions",
			Group: "Group/Admin",
			Title: "Step 3 permissions prompt",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupSetupPermissionsView(lang))
			},
		},
		{
			ID:    "group-permissions-blocked",
			Group: "Group/Admin",
			Title: "Step 3 permissions blocked on /linkgroup",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupPermissionsBlockedView(lang, 0))
			},
		},
		{
			ID:    "group-functionality-compromised",
			Group: "Group/Admin",
			Title: "Managed group permissions downgraded",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupCompromisedView(lang, formatMissingRequiredPermissions(lang, membershipCapabilitySnapshot{isAdmin: true, canInviteUsers: false, canRestrictMembers: true})))
			},
		},
		{
			ID:    "group-functionality-compromised-owner-dm",
			Group: "Group/Admin",
			Title: "Owner DM for compromised group permissions",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupCompromisedOwnerView(lang, "VIP Lounge", formatMissingRequiredPermissions(lang, membershipCapabilitySnapshot{isAdmin: true, canInviteUsers: true, canRestrictMembers: false})))
			},
		},
		{
			ID:    "group-untracked-join-warning",
			Group: "Group/Admin",
			Title: "Unverified member join warning",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupUntrackedJoinWarningView(lang, 42, "Alex"))
			},
		},
		{
			ID:    "group-unregister-prompt",
			Group: "Group/Admin",
			Title: "Group unlink confirmation",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupUnregisterPromptView(lang, 0, -1001))
			},
		},
		{
			ID:    "group-unregistered",
			Group: "Group/Admin",
			Title: "Group unlinked result",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupUnregisteredView(lang, 0))
			},
		},
		{
			ID:    "group-removed-owner-dm",
			Group: "Group/Admin",
			Title: "Bot removed from managed group",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupBotRemovedOwnerView(lang, "VIP Lounge"))
			},
		},
		{
			ID:    "reset-empty",
			Group: "Reset",
			Title: "Reset empty state",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildResetEmptyView(lang, nil))
			},
		},
		{
			ID:    "reset-scope-picker",
			Group: "Reset",
			Title: "Reset scope picker with viewer and creator data",
			Render: func(lang string) PreviewView {
				view := buildResetPromptView(lang, core.ScopeState{
					HasIdentity: true,
					Identity:    core.UserIdentity{TwitchLogin: "viewer_name", TwitchDisplayName: "Viewer Name"},
					HasCreator:  true,
					Creator:     sampleCreator(),
				}, resetOriginViewer)
				return previewFromShared(view)
			},
		},
		{
			ID:    "reset-scope-picker-viewer-only",
			Group: "Reset",
			Title: "Reset scope picker with only viewer data",
			Render: func(lang string) PreviewView {
				view := buildResetPromptView(lang, core.ScopeState{
					HasIdentity: true,
					Identity:    core.UserIdentity{TwitchLogin: "viewer_name", TwitchDisplayName: "Viewer Name"},
				}, resetOriginViewer)
				return previewFromShared(view)
			},
		},
		{
			ID:    "reset-scope-picker-creator-only",
			Group: "Reset",
			Title: "Reset scope picker with only creator data",
			Render: func(lang string) PreviewView {
				view := buildResetPromptView(lang, core.ScopeState{
					HasCreator: true,
					Creator:    sampleCreator(),
				}, resetOriginCreator)
				return previewFromShared(view)
			},
		},
		{
			ID:    "reset-creator-action-picker",
			Group: "Reset",
			Title: "Choose what to do with group members",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildResetCreatorActionView(lang, resetOriginViewer, resetScopeBoth))
			},
		},
		{
			ID:    "reset-confirm-viewer",
			Group: "Reset",
			Title: "Confirm viewer-data deletion",
			Render: func(lang string) PreviewView {
				scopes := core.ScopeState{
					HasIdentity: true,
					Identity:    core.UserIdentity{TwitchLogin: "viewer_name", TwitchDisplayName: "Viewer Name"},
				}
				view := resetConfirmViewText(lang, scopes, resetScopeViewer, core.CreatorResetKeepMembers, []string{"VIP Lounge", "Patrons", "Insiders"}, nil)
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetOriginViewer, resetScopeViewer, core.CreatorResetKeepMembers, false))
			},
		},
		{
			ID:    "reset-confirm-viewer-no-groups",
			Group: "Reset",
			Title: "Confirm viewer-data deletion with no groups",
			Render: func(lang string) PreviewView {
				scopes := core.ScopeState{
					HasIdentity: true,
					Identity:    core.UserIdentity{TwitchLogin: "viewer_name", TwitchDisplayName: "Viewer Name"},
				}
				view := resetConfirmViewText(lang, scopes, resetScopeViewer, core.CreatorResetKeepMembers, nil, nil)
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetOriginViewer, resetScopeViewer, core.CreatorResetKeepMembers, false))
			},
		},
		{
			ID:    "reset-confirm-creator",
			Group: "Reset",
			Title: "Confirm creator-data deletion",
			Render: func(lang string) PreviewView {
				scopes := core.ScopeState{HasCreator: true, Creator: sampleCreator()}
				view := resetConfirmViewText(lang, scopes, resetScopeCreator, core.CreatorResetKickTrackedMembers, nil, []string{"VIP Lounge", "Subscriber Chat"})
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetOriginCreator, resetScopeCreator, core.CreatorResetKickTrackedMembers, true))
			},
		},
		{
			ID:    "reset-confirm-creator-no-groups",
			Group: "Reset",
			Title: "Confirm creator-data deletion with no groups",
			Render: func(lang string) PreviewView {
				scopes := core.ScopeState{HasCreator: true, Creator: sampleCreator()}
				view := resetConfirmViewText(lang, scopes, resetScopeCreator, core.CreatorResetKickTrackedMembers, nil, nil)
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetOriginCreator, resetScopeCreator, core.CreatorResetKickTrackedMembers, false))
			},
		},
		{
			ID:    "reset-confirm-both",
			Group: "Reset",
			Title: "Confirm deleting all linked data",
			Render: func(lang string) PreviewView {
				scopes := core.ScopeState{
					HasIdentity: true,
					Identity:    core.UserIdentity{TwitchLogin: "viewer_name", TwitchDisplayName: "Viewer Name"},
					HasCreator:  true,
					Creator:     sampleCreator(),
				}
				view := resetConfirmViewText(lang, scopes, resetScopeBoth, core.CreatorResetKickTrackedMembers, []string{"VIP Lounge", "Patrons", "Insiders"}, []string{"VIP Lounge", "Subscriber Chat"})
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetOriginViewer, resetScopeBoth, core.CreatorResetKickTrackedMembers, true))
			},
		},
		{
			ID:    "reset-done-viewer",
			Group: "Reset",
			Title: "Viewer-data deleted",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildResetExecutionView(lang, usecase.ResetResult{
					Scope:             usecase.ResetScopeViewer,
					ViewerLogin:       "viewer_name",
					ViewerDisplayName: "Viewer Name",
					GroupNames:        []string{"VIP Lounge", "Patrons", "Insiders"},
				}))
			},
		},
		{
			ID:    "reset-done-creator",
			Group: "Reset",
			Title: "Creator-data deleted",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildResetExecutionView(lang, usecase.ResetResult{
					Scope:              usecase.ResetScopeCreator,
					DeletedCount:       1,
					DeletedNames:       []string{"streamer_one"},
					CreatorLogin:       "streamer_one",
					CreatorDisplayName: "Streamer One",
					CreatorCleanup: core.CreatorGroupCleanupSummary{
						Action:                  core.CreatorResetKickTrackedMembers,
						ManagedGroupCount:       2,
						GroupNames:              []string{"VIP Lounge", "Subscriber Chat"},
						TargetedMembershipCount: 14,
						Queued:                  true,
					},
				}))
			},
		},
		{
			ID:    "reset-done-both",
			Group: "Reset",
			Title: "All linked data deleted",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildResetExecutionView(lang, usecase.ResetResult{
					Scope:              usecase.ResetScopeBoth,
					ViewerLogin:        "viewer_name",
					ViewerDisplayName:  "Viewer Name",
					GroupNames:         []string{"VIP Lounge", "Patrons", "Insiders"},
					DeletedCount:       1,
					DeletedNames:       []string{"streamer_one"},
					CreatorLogin:       "streamer_one",
					CreatorDisplayName: "Streamer One",
					CreatorCleanup: core.CreatorGroupCleanupSummary{
						Action:                  core.CreatorResetKickTrackedMembers,
						ManagedGroupCount:       2,
						GroupNames:              []string{"VIP Lounge", "Subscriber Chat"},
						TargetedMembershipCount: 14,
						Queued:                  true,
					},
				}))
			},
		},
		{
			ID:    "reset-exit",
			Group: "Reset",
			Title: "Reset cancelled",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildTextView(lang, msgResetExitHTML))
			},
		},
		{
			ID:    "reset-error",
			Group: "Reset",
			Title: "Reset error",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildResetErrorView(lang))
			},
		},
		{
			ID:    "info",
			Group: "Info",
			Title: "/info about screen",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildInfoView(lang))
			},
		},
		{
			ID:    "privacy-export",
			Group: "Privacy",
			Title: "Rich privacy export document",
			Notes: "Exercises a newly uploaded document embedded in a rich message.",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildPrivacyExportView(lang, "imsub-export-preview.json", []byte("{\n  \"preview\": true\n}\n")))
			},
		},
		{
			ID:    "cleanup-reset-warning",
			Group: "Cleanup",
			Title: "Creator reset cleanup warning",
			Render: func(lang string) PreviewView {
				view, _ := buildMemberCleanupResultView(lang, core.MemberCleanupResult{
					Kind:              core.MemberCleanupKindCreatorReset,
					CreatorLogin:      "streamer_one",
					ManagedGroupCount: 2,
					GroupNames:        []string{"VIP Lounge", "Subscriber Chat"},
					TargetedCount:     14,
					SucceededCount:    10,
					FailedCount:       4,
				})
				return previewFromShared(view)
			},
		},
	}
}

func previewFromShared(view sharedView) PreviewView {
	return PreviewView{
		Text:           view.text,
		DisablePreview: view.opts.DisablePreview,
		Buttons:        previewMessageButtons(view.opts),
		RichMessage:    view.opts.RichMessage,
	}
}

func previewFromGroupRegistration(view groupRegistrationView) PreviewView {
	return PreviewView{
		Text:           view.text,
		DisablePreview: view.opts.DisablePreview,
		Buttons:        previewMessageButtons(view.opts),
		RichMessage:    view.opts.RichMessage,
	}
}

func previewMessageButtons(opts client.MessageOptions) [][]PreviewButton {
	if opts.RichMessage != nil {
		if buttons := previewRichButtons(opts.RichMessage); len(buttons) > 0 {
			return buttons
		}
	}
	return previewButtons(opts.Markup)
}

func previewRichButtons(message *telego.InputRichMessage) [][]PreviewButton {
	if message == nil {
		return nil
	}
	var rows [][]PreviewButton
	for _, block := range message.Blocks {
		buttonBlock, ok := block.(*telego.InputRichBlockButtons)
		if !ok {
			continue
		}
		row := make([]PreviewButton, 0, len(buttonBlock.Buttons))
		for _, button := range buttonBlock.Buttons {
			row = append(row, previewRichButton(button))
		}
		rows = append(rows, row)
	}
	for _, match := range richButtonRowPattern.FindAllStringSubmatch(message.HTML, -1) {
		row := make([]PreviewButton, 0)
		for _, buttonMatch := range richButtonPattern.FindAllStringSubmatch(match[1], -1) {
			attrs := richButtonAttributes(buttonMatch[1])
			body := buttonMatch[2]
			kind := attrs["type"]
			target := attrs["data"]
			switch kind {
			case previewButtonURL, "login_url":
				target = attrs["url"]
				kind = previewButtonURL
			case "web_app":
				target = attrs["url"]
				kind = previewButtonWebApp
			case "copy_text":
				target = attrs["text"]
				kind = previewButtonCopy
			case previewButtonDisabled:
				target = ""
			case "callback_data":
				kind = previewButtonCallback
			default:
				kind = previewButtonCallback
			}
			iconMatch := richEmojiIDPattern.FindStringSubmatch(body)
			iconID := ""
			if len(iconMatch) == 2 {
				iconID = html.UnescapeString(iconMatch[1])
			}
			label := html.UnescapeString(strings.TrimSpace(richTagPattern.ReplaceAllString(body, "")))
			row = append(row, PreviewButton{
				Label:             label,
				Kind:              kind,
				Target:            html.UnescapeString(target),
				Style:             html.UnescapeString(attrs["style"]),
				HasIcon:           iconID != "",
				IconCustomEmojiID: iconID,
				Disabled:          kind == previewButtonDisabled,
			})
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

func previewRichButton(button telego.RichMessageButton) PreviewButton {
	kind := previewButtonCallback
	target := button.CallbackData
	switch {
	case button.Disabled != nil:
		kind = previewButtonDisabled
		target = ""
	case button.URL != "":
		kind = previewButtonURL
		target = button.URL
	case button.CopyText != nil:
		kind = previewButtonCopy
		target = button.CopyText.Text
	case button.WebApp != nil:
		kind = previewButtonWebApp
		target = button.WebApp.URL
	}
	label, iconID := previewRichText(button.Text)
	return PreviewButton{Label: label, Kind: kind, Target: target, Style: button.Style, HasIcon: iconID != "", IconCustomEmojiID: iconID, Disabled: button.Disabled != nil}
}

func previewRichText(text telego.RichText) (label, iconID string) {
	switch value := text.(type) {
	case *telego.RichTextPlain:
		return string(*value), ""
	case *telego.RichTextCustomEmoji:
		return value.AlternativeText, value.CustomEmojiID
	case *telego.RichTextList:
		var labelBuilder strings.Builder
		for _, part := range *value {
			partLabel, partIconID := previewRichText(part)
			labelBuilder.WriteString(partLabel)
			if iconID == "" {
				iconID = partIconID
			}
		}
		return strings.TrimSpace(labelBuilder.String()), iconID
	default:
		return "", ""
	}
}

func richButtonAttributes(raw string) map[string]string {
	attrs := make(map[string]string)
	for _, match := range richAttributePattern.FindAllStringSubmatch(raw, -1) {
		attrs[match[1]] = match[2]
	}
	return attrs
}

var (
	richButtonRowPattern = regexp.MustCompile(`(?s)<tg-button-row\b[^>]*>(.*?)</tg-button-row>`)
	richButtonPattern    = regexp.MustCompile(`(?s)<tg-button\b([^>]*)>(.*?)</tg-button>`)
	richAttributePattern = regexp.MustCompile(`([a-z_-]+)="([^"]*)"`)
	richEmojiIDPattern   = regexp.MustCompile(`emoji-id="([^"]+)"`)
	richTagPattern       = regexp.MustCompile(`<[^>]+>`)
)

func previewButtons(markup *telego.InlineKeyboardMarkup) [][]PreviewButton {
	if markup == nil {
		return nil
	}
	rows := make([][]PreviewButton, 0, len(markup.InlineKeyboard))
	for _, row := range markup.InlineKeyboard {
		buttons := make([]PreviewButton, 0, len(row))
		for _, button := range row {
			kind := previewButtonCallback
			target := button.CallbackData
			switch {
			case strings.TrimSpace(button.URL) != "":
				kind = previewButtonURL
				target = button.URL
			case button.CopyText != nil:
				kind = previewButtonCopy
				target = button.CopyText.Text
			case button.WebApp != nil:
				kind = previewButtonWebApp
				target = button.WebApp.URL
			}
			buttons = append(buttons, PreviewButton{
				Label:             button.Text,
				Kind:              kind,
				Target:            target,
				Style:             button.Style,
				HasIcon:           strings.TrimSpace(button.IconCustomEmojiID) != "",
				IconCustomEmojiID: button.IconCustomEmojiID,
			})
		}
		rows = append(rows, buttons)
	}
	return rows
}

func buildTextViewWithArgs(lang, key string, args ...any) sharedView {
	return sharedView{text: fmt.Sprintf(i18n.Translate(lang, key), args...)}
}

func sampleCreator() core.Creator {
	return core.Creator{
		ID:                "creator-1",
		TwitchLogin:       "streamer_one",
		TwitchDisplayName: "Streamer One",
		OwnerTelegramID:   77,
	}
}

func sampleGroup(name string, chatID int64, policy core.GroupPolicy) core.ManagedGroup {
	return core.ManagedGroup{
		ChatID:    chatID,
		CreatorID: "creator-1",
		GroupName: name,
		Policy:    policy,
	}
}

func sampleGroupIssues(lang string) []string {
	return []string{
		i18n.Translate(lang, msgGroupWarnPublic),
		fmt.Sprintf(i18n.Translate(lang, msgGroupWarnUntrackedUsers), 4),
		i18n.Translate(lang, msgGroupWarnBotNoInvite),
	}
}

func sampleTime(offset time.Duration) time.Time {
	base := time.Date(2026, time.March, 11, 10, 0, 0, 0, time.UTC)
	return base.Add(offset)
}
