package bot

import (
	"testing"

	"imsub/internal/core"
)

func TestParseCallbackAction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want callbackAction
		ok   bool
	}{
		{name: "viewer refresh", in: "viewer:refresh", want: callbackAction{domain: callbackDomainViewer, verb: callbackVerbRefresh}, ok: true},
		{name: "viewer open", in: "viewer:open", want: callbackAction{domain: callbackDomainViewer, verb: callbackVerbOpen}, ok: true},
		{name: "viewer verify", in: "viewer:verify:-1001:0123456789abcdef", want: callbackAction{domain: callbackDomainViewer, verb: callbackVerbVerify, chatID: -1001, toggle: "0123456789abcdef"}, ok: true},
		{name: "viewer verify missing sig rejected", in: "viewer:verify:-1001", ok: false},
		{name: "viewer verify bad hex rejected", in: "viewer:verify:-1001:zzzzzzzzzzzzzzzz", ok: false},
		{name: "creator refresh", in: "creator:refresh", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbRefresh}, ok: true},
		{name: "creator reconnect", in: "creator:reconnect", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbReconnect}, ok: true},
		{name: "creator menu", in: "creator:menu", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbMenu}, ok: true},
		{name: "creator open groups", in: "creator:open:groups", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGroups}, ok: true},
		{name: "creator open link_group", in: "creator:open:link_group", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetLinkGroup}, ok: true},
		{name: "creator open link_retry", in: "creator:open:link_retry:-1001", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetLinkRetry, chatID: -1001}, ok: true},
		{name: "creator open grace", in: "creator:open:grace", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGrace}, ok: true},
		{name: "creator open unregister confirm", in: "creator:open:group_confirm:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGroupConfirm, chatID: 123}, ok: true},
		{name: "creator pick group", in: "creator:pick:group:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbPick, target: creatorCallbackTargetGroup, chatID: 123}, ok: true},
		{name: "creator open group policy", in: "creator:open:policy:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetPolicy, chatID: 123}, ok: true},
		{name: "creator open group language", in: "creator:open:language:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetLanguage, chatID: 123}, ok: true},
		{name: "creator back groups", in: "creator:back:groups", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbBack, target: creatorCallbackTargetGroups}, ok: true},
		{name: "creator execute blocklist", in: "creator:exec:blocklist", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetBlocklist}, ok: true},
		{name: "creator execute link_group", in: "creator:exec:link_group:grace_7d:-1001", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetLinkGroup, policy: core.GroupPolicyGraceWeek, chatID: -1001}, ok: true},
		{name: "creator execute group unregister action", in: "creator:exec:group:kick_tracked_members:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetGroup, resetAction: core.CreatorResetKickTrackedMembers, chatID: 123}, ok: true},
		{name: "creator pick group policy", in: "creator:pick:policy:kick:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbPick, target: creatorCallbackTargetPolicy, policy: core.GroupPolicyKick, chatID: 123}, ok: true},
		{name: "creator execute group policy", in: "creator:exec:policy:grace_7d:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetPolicy, policy: core.GroupPolicyGraceWeek, chatID: 123}, ok: true},
		{name: "creator execute group language", in: "creator:exec:language:it:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetLanguage, language: "it", chatID: 123}, ok: true},
		{name: "creator execute member tags", in: "creator:exec:member_tags:on:123", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetMemberTags, toggle: "on", chatID: 123}, ok: true},
		{name: "creator execute join alerts", in: "creator:exec:join_alerts:off:-1001", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetJoinAlerts, toggle: "off", chatID: -1001}, ok: true},
		{name: "creator execute grace", in: "creator:exec:grace:48h", want: callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetGrace, grace: core.SubscriptionEndGrace48h}, ok: true},
		{name: "group pick policy", in: "group:pick:observe:-100", want: callbackAction{domain: callbackDomainGroup, verb: callbackVerbPick, policy: core.GroupPolicyObserve, chatID: -100}, ok: true},
		{name: "group pick policy with thread", in: "group:pick:observe_warn:-100:321", want: callbackAction{domain: callbackDomainGroup, verb: callbackVerbPick, policy: core.GroupPolicyObserveWarn, chatID: -100, threadID: 321}, ok: true},
		{name: "reset open", in: "reset:open", want: callbackAction{domain: callbackDomainReset, verb: callbackVerbOpen}, ok: true},
		{name: "reset back", in: "reset:back", want: callbackAction{domain: callbackDomainReset, verb: callbackVerbBack}, ok: true},
		{name: "reset menu", in: "reset:menu", want: callbackAction{domain: callbackDomainReset, verb: callbackVerbMenu}, ok: true},
		{name: "reset export", in: "reset:export", want: callbackAction{domain: callbackDomainReset, verb: callbackVerbExport}, ok: true},
		{name: "reset pick both", in: "reset:pick:both", want: callbackAction{domain: callbackDomainReset, verb: callbackVerbPick, scope: resetScopeBoth}, ok: true},
		{name: "reset execute viewer", in: "reset:exec:viewer", want: callbackAction{domain: callbackDomainReset, verb: callbackVerbExecute, scope: resetScopeViewer}, ok: true},
		{name: "reset execute feedback", in: "reset:exec:feedback", want: callbackAction{domain: callbackDomainReset, verb: callbackVerbExecute, scope: resetScopeFeedback}, ok: true},
		{name: "reset execute creator action", in: "reset:exec:both:keep_members", want: callbackAction{domain: callbackDomainReset, verb: callbackVerbExecute, scope: resetScopeBoth, resetAction: core.CreatorResetKeepMembers}, ok: true},
		{name: "reset execute feedback with creator action rejected", in: "reset:exec:feedback:keep_members", ok: false},
		{name: "report open", in: "report:open", want: callbackAction{domain: callbackDomainReport, verb: callbackVerbOpen}, ok: true},
		{name: "report cancel", in: "report:cancel", want: callbackAction{domain: callbackDomainReport, verb: callbackVerbCancel}, ok: true},
		{name: "invalid domain", in: "other:refresh", ok: false},
		{name: "invalid creator target", in: "creator:open:other", ok: false},
		{name: "invalid creator policy", in: "creator:pick:policy:nope:123", ok: false},
		{name: "invalid creator language", in: "creator:exec:language:garbage:-1001", ok: false},
		{name: "invalid group exec removed", in: "group:exec:keep_members:-100", ok: false},
		{name: "invalid reset scope", in: "reset:pick:nope", ok: false},
		{name: "invalid reset action", in: "reset:exec:creator:nope", ok: false},
		{name: "legacy reset with origin rejected", in: "reset:pick:viewer:both", ok: false},
		{name: "invalid legacy reset open origin rejected", in: "reset:open:garbage", ok: false},
	}

	for _, legacy := range []string{"reset:open:viewer", "reset:open:creator", "reset:open:reset"} {
		got, ok := parseCallbackAction(legacy)
		if !ok || got != (callbackAction{domain: callbackDomainReset, verb: callbackVerbOpen}) {
			t.Fatalf("parseCallbackAction(%q) = (%+v, %t), want (reset:open, true)", legacy, got, ok)
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := parseCallbackAction(tt.in)
			if ok != tt.ok {
				t.Fatalf("parseCallbackAction(%q) ok = %t, want %t", tt.in, ok, tt.ok)
			}
			if !tt.ok {
				return
			}
			if got != tt.want {
				t.Fatalf("parseCallbackAction(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
			// Round-trip guarantee: encoding the parsed action must reproduce the exact callback string.
			if encoded := got.String(); encoded != tt.in {
				t.Fatalf("(%+v).String() = %q, want %q", got, encoded, tt.in)
			}
		})
	}
}

func TestAllCallbackBuildersRoundTrip(t *testing.T) {
	t.Parallel()

	built := []string{
		viewerRefreshCallback(),
		viewerOpenCallback(),
		viewerVerifyCallback(-1001, "0123456789abcdef"),
		creatorRefreshCallback(),
		creatorReconnectCallback(),
		creatorManageGroupsCallback(),
		creatorLinkGroupOpenCallback(),
		creatorLinkGroupRetryCallback(-1001),
		creatorLinkGroupExecuteCallback(-1001, core.GroupPolicyObserve),
		creatorGraceOpenCallback(),
		creatorGroupPickCallback(-1001),
		creatorGroupPolicyOpenCallback(-1001),
		creatorGroupLanguageOpenCallback(-1001),
		creatorGroupConfirmCallback(-1001),
		creatorGroupPolicyPickCallback(-1001, core.GroupPolicyKick),
		creatorGroupPolicyExecuteCallback(-1001, core.GroupPolicyGraceWeek),
		creatorGroupLanguageExecuteCallback(-1001, "it"),
		creatorGroupBackCallback(),
		creatorMenuCallback(),
		creatorGroupExecuteWithActionCallback(-1001, core.CreatorResetKickTrackedMembers),
		creatorBlocklistToggleCallback(),
		creatorGraceExecuteCallback(core.SubscriptionEndGrace72h),
		creatorGroupMemberTagsExecuteCallback(-1001, "on"),
		creatorGroupJoinAlertsExecuteCallback(-1001, "off"),
		groupRegisterPolicyCallback(-1001, 0, core.GroupPolicyObserve),
		groupRegisterPolicyCallback(-1001, 42, core.GroupPolicyKick),
		resetOpenCallback(),
		resetPickCallback(resetScopeBoth),
		resetBackCallback(),
		resetMenuCallback(),
		resetExecuteCallback(resetScopeViewer),
		resetExecuteCallback(resetScopeFeedback),
		resetExecuteWithActionCallback(resetScopeCreator, core.CreatorResetKeepMembers),
		resetExportCallback(),
		reportOpenCallback(),
		reportCancelCallback(),
	}

	for _, raw := range built {
		parsed, ok := parseCallbackAction(raw)
		if !ok {
			t.Fatalf("parseCallbackAction(%q) ok = false, want true", raw)
		}
		if got := parsed.String(); got != raw {
			t.Fatalf("round-trip(%q) = %q, want %q", raw, got, raw)
		}
	}
}
