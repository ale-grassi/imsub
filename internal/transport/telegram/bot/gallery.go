package bot

import (
	"fmt"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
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
}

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
			ID:    "viewer-verify-not-subscribed",
			Group: "Viewer",
			Title: "Group verification deep link when not subscribed",
			Notes: "Privacy-safe subscribe prompt shown for /start verify_<chatID>_<sig> when the viewer is not subscribed to that group's creator.",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildViewerVerifyNotSubscribedView(lang, core.UserIdentity{
					TwitchLogin:       "viewer_name",
					TwitchDisplayName: "Viewer Name",
				}, core.JoinTargets{}, sampleCreator(), "VIP Lounge", -1001, "0123456789abcdef"))
			},
		},
		{
			ID:    "viewer-god",
			Group: "Viewer",
			Title: "God-listed user dashboard",
			Notes: "Operator-bypassed user sees all active creators without linking Twitch.",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildViewerGodView(lang, core.JoinTargets{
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
				return previewFromShared(buildSubscriptionGraceStartViewAt(lang, "streamer_one", sampleTime(72*time.Hour), sampleTime(0), []string{"VIP Lounge"}))
			},
		},
		{
			ID:    "subscription-grace-expired",
			Group: "Viewer",
			Title: "Grace period expired",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildSubscriptionGraceExpiredView(lang, "streamer_one", []string{"VIP Lounge"}))
			},
		},
		{
			ID:    "subscription-end",
			Group: "Viewer",
			Title: "Subscription expired",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildSubscriptionEndView(lang, "streamer_one", []string{"VIP Lounge"}))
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
				return previewFromShared(buildCreatorStatusView(lang, "", "imsub_bot", "https://example.com/app/creator/", "", sampleCreator(), core.Status{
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
				return previewFromShared(buildCreatorStatusView(lang, "", "imsub_bot", "https://example.com/app/creator/", "", creator, core.Status{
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
			ID:    "creator-status-multi-group",
			Group: "Creator",
			Title: "Creator dashboard with multiple linked groups",
			Render: func(lang string) PreviewView {
				creator := sampleCreator()
				return previewFromShared(buildCreatorStatusView(lang, "", "imsub_bot", "https://example.com/app/creator/", "", creator, core.Status{
					EventSub:           core.EventSubActive,
					Auth:               core.CreatorAuthHealthy,
					LastSyncAt:         sampleTime(-1 * time.Hour),
					SubscriberCount:    240,
					HasSubscriberCount: true,
				}, []core.ManagedGroup{
					sampleGroup("VIP Lounge", 1001, core.GroupPolicyGraceWeek),
					sampleGroup("Patrons", 1002, core.GroupPolicyKick),
				}))
			},
		},
		{
			ID:    "creator-status-reconnect-required",
			Group: "Creator",
			Title: "Creator dashboard requiring Twitch reconnect",
			Render: func(lang string) PreviewView {
				creator := sampleCreator()
				creator.AuthStatus = core.CreatorAuthReconnectRequired
				return previewFromShared(buildCreatorStatusView(lang, "https://example.com/oauth/creator/reconnect", "imsub_bot", "https://example.com/app/creator/", "", creator, core.Status{
					EventSub:     core.EventSubInactive,
					Auth:         core.CreatorAuthReconnectRequired,
					AuthStatusAt: sampleTime(-30 * time.Minute),
				}, []core.ManagedGroup{sampleGroup("VIP Lounge", 1001, core.GroupPolicyGraceWeek)}))
			},
		},
		{
			ID:    "creator-status-error",
			Group: "Creator",
			Title: "Creator status load error",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorStatusErrorView(lang))
			},
		},
		{
			ID:    "creator-link-error",
			Group: "Creator",
			Title: "Creator OAuth link error",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorLinkErrorView(lang))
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
			ID:    "creator-unlinked-cleaned-up",
			Group: "Creator",
			Title: "Inactive creator cleaned up (30d no groups)",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorUnlinkedCleanedUpView(lang, "AlphaCreator"))
			},
		},
		{
			ID:    "creator-reconnect-final-warning",
			Group: "Creator",
			Title: "Disconnected creator 30d final warning",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorReconnectFinalWarningView(lang, "AlphaCreator", []string{"VIP Lounge"}, 30, "https://imsub.example/auth/start/reconnect"))
			},
		},
		{
			ID:    "creator-reconnect-cleaned-up",
			Group: "Creator",
			Title: "Disconnected creator cleaned up (60d)",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorReconnectCleanedUpView(lang, "AlphaCreator", []string{"VIP Lounge"}))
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
				return previewFromShared(buildCreatorGroupSettingsView(lang, sampleCreator(), sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserveWarn), creatorMenuCallback(), ""))
			},
		},
		{
			ID:    "creator-group-grace-picker",
			Group: "Creator",
			Title: "Group grace period picker",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupGracePickerView(lang, sampleCreator(), sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserveWarn)))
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
			ID:    "creator-link-group-prompt",
			Group: "Creator",
			Title: "Native RequestChat group picker prompt",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorLinkGroupPromptView(lang))
			},
		},
		{
			ID:    "creator-link-group-permissions-blocked",
			Group: "Creator",
			Title: "DM missing permissions after chat_shared",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupPermissionsBlockedView(lang, -1001, "VIP Lounge", []string{
					i18n.Translate(lang, msgGroupWarnBotNoInvite),
					i18n.Translate(lang, msgGroupWarnBotNoRestrict),
				}))
			},
		},
		{
			ID:    "creator-link-group-policy-picker",
			Group: "Creator",
			Title: "Private DM policy picker after chat_shared",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorLinkGroupPolicyPickerView(lang, -1001, "VIP Lounge", 4))
			},
		},
		{
			ID:    "creator-group-policy-confirm",
			Group: "Creator",
			Title: "Group policy change confirmation",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupPolicyConfirmView(lang, sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserve), core.GroupPolicyGraceWeek, 5))
			},
		},
		{
			ID:    "creator-group-member-tags-confirm",
			Group: "Creator",
			Title: "Group member-tags missing permission screen",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupMemberTagsConfirmView(lang, sampleGroup("VIP Lounge", 1001, core.GroupPolicyGraceWeek), i18n.Translate(lang, msgCreatorGroupMemberTagsNeedTags)))
			},
		},
		{
			ID:    "creator-group-unregister-confirm",
			Group: "Creator",
			Title: "Creator unlink-group confirmation",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildCreatorGroupUnregisterConfirmView(lang, sampleGroup("VIP Lounge", 1001, core.GroupPolicyObserve), 12, creatorMenuCallback()))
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
				return previewFromShared(buildGroupReplyView(lang, msgGroupNotGroup, 0))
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
			Title: "Missing bot permissions on /linkgroup",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupPermissionsBlockedView(lang, 0, []string{
					i18n.Translate(lang, msgGroupWarnBotNoInvite),
					i18n.Translate(lang, msgGroupWarnBotNoRestrict),
				}))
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
				return previewFromShared(buildGroupCompromisedOwnerView(lang, -1001, "VIP Lounge", formatMissingRequiredPermissions(lang, membershipCapabilitySnapshot{isAdmin: true, canInviteUsers: true, canRestrictMembers: false}), "https://example.com/app/creator/"))
			},
		},
		{
			ID:    "group-untracked-join-warning",
			Group: "Group/Admin",
			Title: "Admin ephemeral notice for unverified join (Allow)",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupJoinNoticeAdminView(lang, core.GroupPolicyObserve, 42, "Alex"))
			},
		},
		{
			ID:    "group-join-notice-admin-grace",
			Group: "Group/Admin",
			Title: "Admin ephemeral notice for unverified join (Remove after 7 days)",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupJoinNoticeAdminView(lang, core.GroupPolicyGraceWeek, 42, "Alex"))
			},
		},
		{
			ID:    "group-join-notice-admin-kick",
			Group: "Group/Admin",
			Title: "Admin ephemeral notice for unverified join (Remove now)",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupJoinNoticeAdminView(lang, core.GroupPolicyKick, 42, "Alex"))
			},
		},
		{
			ID:    "group-join-notice-user-allow",
			Group: "Group/Admin",
			Title: "User ephemeral notice on unverified join (Allow)",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupJoinNoticeUserView(lang, -1001, core.GroupPolicyObserve, "imsub_bot", "0123456789abcdef"))
			},
		},
		{
			ID:    "group-join-notice-user-grace",
			Group: "Group/Admin",
			Title: "User ephemeral notice on unverified join (Remove after 7 days)",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupJoinNoticeUserView(lang, -1001, core.GroupPolicyGraceWeek, "imsub_bot", "0123456789abcdef"))
			},
		},
		{
			ID:    "group-join-notice-user-kick-dm",
			Group: "Group/Admin",
			Title: "Best-effort DM after immediate unverified kick",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupJoinNoticeUserKickDMView(lang, -1001, "VIP Lounge", "imsub_bot", "0123456789abcdef"))
			},
		},
		{
			ID:    "group-unregister-prompt",
			Group: "Group/Admin",
			Title: "Ephemeral /unlinkgroup deep-link to DM",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildGroupUnlinkDMPromptView(lang, 0, -1001, "VIP Lounge", "imsub_bot"))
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
				})
				return previewFromShared(view)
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
				view := resetConfirmViewText(lang, scopes, resetScopeViewer, []string{"VIP Lounge", "Patrons", "Insiders"}, nil)
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetScopeViewer, false, 0))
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
				view := resetConfirmViewText(lang, scopes, resetScopeViewer, nil, nil)
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetScopeViewer, false, 0))
			},
		},
		{
			ID:    "reset-confirm-creator",
			Group: "Reset",
			Title: "Confirm creator-data deletion",
			Render: func(lang string) PreviewView {
				scopes := core.ScopeState{HasCreator: true, Creator: sampleCreator()}
				view := resetConfirmViewText(lang, scopes, resetScopeCreator, nil, []string{"VIP Lounge", "Subscriber Chat"})
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetScopeCreator, true, 14))
			},
		},
		{
			ID:    "reset-confirm-creator-no-groups",
			Group: "Reset",
			Title: "Confirm creator-data deletion with no groups",
			Render: func(lang string) PreviewView {
				scopes := core.ScopeState{HasCreator: true, Creator: sampleCreator()}
				view := resetConfirmViewText(lang, scopes, resetScopeCreator, nil, nil)
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetScopeCreator, false, 0))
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
				view := resetConfirmViewText(lang, scopes, resetScopeBoth, []string{"VIP Lounge", "Patrons", "Insiders"}, []string{"VIP Lounge", "Subscriber Chat"})
				return previewFromShared(buildResetConfirmReplyView(lang, view, resetScopeBoth, true, 14))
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
			ID:    "reset-confirm-feedback",
			Group: "Reset",
			Title: "Confirm feedback-only data deletion",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildResetConfirmFeedbackView(lang, 2))
			},
		},
		{
			ID:    "reset-done-feedback",
			Group: "Reset",
			Title: "Feedback-only data deleted",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildResetFeedbackDoneView(lang, 2, core.PrivacyReceipt{ID: "1700000000-abcdef01"}))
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
			ID:    "reset-back-error",
			Group: "Reset",
			Title: "Reset back error with main menu buttons",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildMainMenuTextView(lang, msgErrReset))
			},
		},
		{
			ID:    "help-new-user",
			Group: "Info",
			Title: "Fallback help message for unlinked private message",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildHelpView(lang, msgCmdHelp, "https://example.com/privacy"))
			},
		},
		{
			ID:    "info",
			Group: "Info",
			Title: "/info about screen",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildInfoView(lang, "https://example.com/privacy"))
			},
		},
		{
			ID:    "privacy-export",
			Group: "Info",
			Title: "GDPR privacy export rich document",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildPrivacyExportView(lang, "imsub-export-42-20260311T100000Z.json", []byte(`{"telegram_user_id":42}`)))
			},
		},
		{
			ID:    "report-prompt",
			Group: "Feedback",
			Title: "Interactive /report feedback prompt",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildReportPromptView(lang))
			},
		},
		{
			ID:    "report-saved",
			Group: "Feedback",
			Title: "Feedback report saved confirmation",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildReportSavedView(lang, "rpt-12"))
			},
		},
		{
			ID:    "report-cancelled",
			Group: "Feedback",
			Title: "Interactive /report cancelled",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildReportCancelledView(lang))
			},
		},
		{
			ID:    "report-empty",
			Group: "Feedback",
			Title: "Empty /report text validation",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildReportEmptyView(lang))
			},
		},
		{
			ID:    "report-too-long",
			Group: "Feedback",
			Title: "Too-long /report validation",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildReportTooLongView(lang, true))
			},
		},
		{
			ID:    "report-rate-limited",
			Group: "Feedback",
			Title: "Rate-limited /report notice",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildReportRateLimitedView(lang))
			},
		},
		{
			ID:    "report-error",
			Group: "Feedback",
			Title: "Feedback save error",
			Render: func(lang string) PreviewView {
				return previewFromShared(buildReportErrorView(lang))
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
		Buttons:        previewButtons(view.opts.Markup),
		RichMessage:    view.opts.RichMessage,
	}
}

func previewFromGroupRegistration(view groupRegistrationView) PreviewView {
	return PreviewView{
		Text:           view.text,
		DisablePreview: view.opts.DisablePreview,
		Buttons:        previewButtons(view.opts.Markup),
		RichMessage:    view.opts.RichMessage,
	}
}

// PreviewButtonKindDisabled is the preview button kind for Bot API disabled buttons.
const PreviewButtonKindDisabled = "disabled"

func previewButtons(markup *telego.InlineKeyboardMarkup) [][]PreviewButton {
	if markup == nil {
		return nil
	}
	rows := make([][]PreviewButton, 0, len(markup.InlineKeyboard))
	for _, row := range markup.InlineKeyboard {
		buttons := make([]PreviewButton, 0, len(row))
		for _, button := range row {
			kind := "callback"
			target := button.CallbackData
			switch {
			case button.Disabled != nil:
				kind = PreviewButtonKindDisabled
				target = ""
			case strings.TrimSpace(button.URL) != "":
				kind = "url"
				target = button.URL
			case button.CopyText != nil:
				kind = "copy"
				target = button.CopyText.Text
			case button.WebApp != nil:
				kind = "webapp"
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
