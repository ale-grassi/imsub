package bot

import (
	"strings"
	"testing"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
)

func TestCreatorGroupLineEscapesHTML(t *testing.T) {
	t.Parallel()

	line := CreatorGroupLines("en", []core.ManagedGroup{{GroupName: `group "x"`}})
	if !strings.Contains(line, "group &#34;x&#34;") {
		t.Errorf("CreatorGroupLines() = %q, want escaped group name", line)
	}
}

func TestBuildCreatorPromptView(t *testing.T) {
	t.Parallel()

	view := buildCreatorPromptView("en", "https://example.com", false)
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorPromptView() = %+v, want non-empty text and markup", view)
	}
	if got, want := view.opts.Markup.InlineKeyboard[1][0].Text, i18n.Translate("en", btnCopyAuthLink); got != want {
		t.Fatalf("buildCreatorPromptView() copy button label = %q, want %q", got, want)
	}
}

func TestBuildCreatorStatusViewNoGroups(t *testing.T) {
	t.Parallel()

	view := buildCreatorStatusView("en", "", "imsub_bot", "", "", core.Creator{TwitchLogin: "creator"}, core.Status{}, nil)
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorStatusView() = %+v, want non-empty text and markup", view)
	}
	if strings.Contains(view.text, i18n.Translate("en", msgCreatorBlocklistDisabled)) {
		t.Fatalf("buildCreatorStatusView() text = %q, want no blocklist status for inactive creator", view.text)
	}
	if strings.Contains(view.text, "Cached banned users") {
		t.Fatalf("buildCreatorStatusView() text = %q, want no banned user count for inactive creator", view.text)
	}
	for _, row := range view.opts.Markup.InlineKeyboard {
		for _, button := range row {
			if button.CallbackData == creatorBlocklistToggleCallback() {
				t.Fatalf("buildCreatorStatusView() markup = %+v, want no blocklist toggle for inactive creator", view.opts.Markup.InlineKeyboard)
			}
		}
	}
}

func TestBuildCreatorStatusViewWithSingleGroup(t *testing.T) {
	t.Parallel()

	view := buildCreatorStatusView("en", "", "imsub_bot", "", "", core.Creator{TwitchLogin: "creator"}, core.Status{HasBannedUserCount: true, BannedUserCount: 2}, []core.ManagedGroup{{ChatID: 1, GroupName: "VIP"}})
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorStatusView() = %+v, want non-empty text and markup", view)
	}
	if !strings.Contains(view.text, i18n.Translate("en", msgCreatorBlocklistDisabled)) {
		if !strings.Contains(view.text, "Remove Twitch-banned users") || !strings.Contains(view.text, "Disabled") {
			t.Fatalf("buildCreatorStatusView() text = %q, want disabled blocklist status", view.text)
		}
	}
	if !strings.Contains(view.text, "Synced banned users") {
		t.Fatalf("buildCreatorStatusView() text = %q, want synced banned users line", view.text)
	}
	for i, row := range view.opts.Markup.InlineKeyboard {
		if len(row) > 2 {
			t.Fatalf("buildCreatorStatusView() row %d has %d buttons, want at most 2 for mobile legibility", i, len(row))
		}
	}
	foundCopyBot := false
	for _, row := range view.opts.Markup.InlineKeyboard {
		for _, button := range row {
			if button.CopyText != nil && button.CopyText.Text == "https://t.me/imsub_bot" {
				foundCopyBot = true
			}
		}
	}
	if !foundCopyBot {
		t.Fatalf("buildCreatorStatusView() markup = %+v, want copy bot link button", view.opts.Markup.InlineKeyboard)
	}
}

func TestBuildCreatorStatusViewNoticePropagatesToRichMessage(t *testing.T) {
	t.Parallel()

	notice := i18n.Translate("en", msgCreatorBlocklistOnNotice)
	view := buildCreatorStatusView("en", "", "imsub_bot", "", notice, core.Creator{
		TwitchLogin:          "creator",
		BlocklistSyncEnabled: true,
	}, core.Status{}, []core.ManagedGroup{{ChatID: 1, GroupName: "VIP"}})
	if !strings.Contains(view.text, "Remove Twitch-banned users enabled") {
		t.Fatalf("buildCreatorStatusView() text = %q, want notice", view.text)
	}
	if view.opts.RichMessage == nil || !strings.Contains(view.opts.RichMessage.HTML, "Remove Twitch-banned users enabled") {
		t.Fatalf("buildCreatorStatusView() rich HTML = %+v, want notice propagated into RichMessage", view.opts.RichMessage)
	}
}

func TestBuildCreatorStatusViewWithMultipleGroups(t *testing.T) {
	t.Parallel()

	view := buildCreatorStatusView("en", "", "imsub_bot", "", "", core.Creator{TwitchLogin: "creator"}, core.Status{}, []core.ManagedGroup{{ChatID: 1, GroupName: "VIP"}, {ChatID: 2, GroupName: "Patrons"}})
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorStatusView() = %+v, want non-empty text and markup", view)
	}
}

func TestBuildCreatorStatusViewWithBlocklistEnabled(t *testing.T) {
	t.Parallel()

	view := buildCreatorStatusView("en", "", "imsub_bot", "", "", core.Creator{
		TwitchLogin:          "creator",
		BlocklistSyncEnabled: true,
	}, core.Status{HasBannedUserCount: true, BannedUserCount: 4}, []core.ManagedGroup{{ChatID: 1, GroupName: "VIP"}})
	if !strings.Contains(view.text, i18n.Translate("en", msgCreatorBlocklistEnabled)) {
		if !strings.Contains(view.text, "Remove Twitch-banned users") || !strings.Contains(view.text, "Enabled") {
			t.Fatalf("buildCreatorStatusView() text = %q, want enabled blocklist status", view.text)
		}
	}
	if !strings.Contains(view.text, "<b>4</b>") {
		t.Fatalf("buildCreatorStatusView() text = %q, want banned user count", view.text)
	}
	if view.opts.Markup == nil || len(view.opts.Markup.InlineKeyboard) == 0 {
		t.Fatalf("buildCreatorStatusView() markup = %+v, want creator status menu", view.opts.Markup)
	}
	found := false
	for _, row := range view.opts.Markup.InlineKeyboard {
		for _, button := range row {
			if button.CallbackData == creatorBlocklistToggleCallback() {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("buildCreatorStatusView() markup = %+v, want blocklist toggle callback", view.opts.Markup.InlineKeyboard)
	}
}

func TestBuildCreatorStatusViewWithGraceEnabled(t *testing.T) {
	t.Parallel()

	view := buildCreatorStatusView("en", "", "imsub_bot", "", "", core.Creator{
		TwitchLogin:          "creator",
		SubscriptionEndGrace: core.SubscriptionEndGrace48h,
	}, core.Status{}, []core.ManagedGroup{{ChatID: 1, GroupName: "VIP"}})
	if !strings.Contains(view.text, "Keep 2 days") {
		t.Fatalf("buildCreatorStatusView() text = %q, want grace period line", view.text)
	}
	found := false
	for _, row := range view.opts.Markup.InlineKeyboard {
		for _, button := range row {
			if button.CallbackData == creatorGraceOpenCallback() {
				found = true
				if button.Style != "success" {
					t.Fatalf("grace button style = %q, want success", button.Style)
				}
				if button.IconCustomEmojiID != "5258318620722733379" {
					t.Fatalf("grace button icon = %q, want %q", button.IconCustomEmojiID, "5258318620722733379")
				}
			}
		}
	}
	if !found {
		t.Fatalf("buildCreatorStatusView() markup = %+v, want grace button", view.opts.Markup.InlineKeyboard)
	}
}

func TestBuildCreatorStatusViewWithWebAppButton(t *testing.T) {
	t.Parallel()

	view := buildCreatorStatusView("en", "", "imsub_bot", "https://example.com/app/creator/", "", core.Creator{TwitchLogin: "creator"}, core.Status{}, []core.ManagedGroup{{ChatID: 1, GroupName: "VIP"}})
	found := false
	for _, row := range view.opts.Markup.InlineKeyboard {
		for _, button := range row {
			if button.WebApp != nil && button.WebApp.URL == "https://example.com/app/creator/" {
				found = true
				if button.Style != "success" {
					t.Errorf("webapp button style = %q, want success", button.Style)
				}
			}
		}
	}
	if !found {
		t.Fatalf("buildCreatorStatusView() markup = %+v, want webapp button", view.opts.Markup.InlineKeyboard)
	}
}

func TestBuildCreatorGroupPermissionsBlockedView(t *testing.T) {
	t.Parallel()

	issues := []string{
		i18n.Translate("en", msgGroupWarnBotNoInvite),
		i18n.Translate("en", msgGroupWarnBotNoRestrict),
	}
	view := buildCreatorGroupPermissionsBlockedView("en", -1001, "VIP <Lounge>", issues)
	if !strings.Contains(view.text, "VIP &lt;Lounge&gt;") {
		t.Fatalf("text = %q, want escaped group title", view.text)
	}
	if !strings.Contains(view.text, "Invite Users") || !strings.Contains(view.text, "Ban Users") {
		t.Fatalf("text = %q, want specific missing permissions", view.text)
	}
	if view.opts.Markup == nil || len(view.opts.Markup.InlineKeyboard) != 3 {
		t.Fatalf("markup = %+v, want retry, choose another, and back rows", view.opts.Markup)
	}
	if got := view.opts.Markup.InlineKeyboard[0][0].CallbackData; got != creatorLinkGroupRetryCallback(-1001) {
		t.Fatalf("retry callback = %q, want %q", got, creatorLinkGroupRetryCallback(-1001))
	}
	if got := view.opts.Markup.InlineKeyboard[1][0].CallbackData; got != creatorLinkGroupOpenCallback() {
		t.Fatalf("choose-another callback = %q, want %q", got, creatorLinkGroupOpenCallback())
	}
}

func TestBuildCreatorGracePickerView(t *testing.T) {
	t.Parallel()

	view := buildCreatorGracePickerView("en", core.Creator{TwitchLogin: "creator", SubscriptionEndGrace: core.SubscriptionEndGrace24h})
	if !strings.Contains(view.text, "Keep 1 day") {
		t.Fatalf("buildCreatorGracePickerView() text = %q, want current grace", view.text)
	}
	if view.opts.Markup == nil || len(view.opts.Markup.InlineKeyboard) != 5 {
		t.Fatalf("buildCreatorGracePickerView() markup = %+v, want 5 rows", view.opts.Markup)
	}
	selected := view.opts.Markup.InlineKeyboard[1][0]
	if selected.Disabled == nil || selected.CallbackData != "" || selected.Style != "success" {
		t.Fatalf("buildCreatorGracePickerView() active 24h button = %+v, want disabled success button", selected)
	}
	if got := view.opts.Markup.InlineKeyboard[2][0].CallbackData; got != creatorGraceExecuteCallback(core.SubscriptionEndGrace48h) {
		t.Fatalf("buildCreatorGracePickerView() 48h callback = %q, want %q", got, creatorGraceExecuteCallback(core.SubscriptionEndGrace48h))
	}
}

func TestBuildCreatorManagedGroupsView(t *testing.T) {
	t.Parallel()

	view := buildCreatorManagedGroupsView("en", []core.ManagedGroup{{ChatID: 1, GroupName: "VIP"}}, "")
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorManagedGroupsView() = %+v, want non-empty text and markup", view)
	}
}

func TestBuildCreatorGroupSettingsView(t *testing.T) {
	t.Parallel()

	view := buildCreatorGroupSettingsView("en", core.Creator{SubscriptionEndGrace: core.SubscriptionEndGrace24h}, core.ManagedGroup{ChatID: 1, GroupName: "VIP", Language: "it", Policy: core.GroupPolicyObserveWarn, MemberTagSyncEnabled: true}, creatorMenuCallback(), "notice")
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorGroupSettingsView() = %+v, want non-empty text and markup", view)
	}
	if !strings.Contains(view.text, "notice") || !strings.Contains(view.text, "Allow") || !strings.Contains(view.text, "Italiano") || !strings.Contains(view.text, "Enabled") || !strings.Contains(view.text, "Keep 1 day (inherited)") {
		t.Fatalf("buildCreatorGroupSettingsView() text = %q, want notice and current policy/language/tag/grace state", view.text)
	}
	if got := view.opts.Markup.InlineKeyboard[0][0].IconCustomEmojiID; got != iconPolicyShield {
		t.Fatalf("buildCreatorGroupSettingsView() change policy icon = %q, want %q", got, iconPolicyShield)
	}
	if got := view.opts.Markup.InlineKeyboard[1][0].CallbackData; got != creatorGroupLanguageOpenCallback(1) {
		t.Fatalf("buildCreatorGroupSettingsView() language callback = %q, want %q", got, creatorGroupLanguageOpenCallback(1))
	}
	if got := view.opts.Markup.InlineKeyboard[2][0].CallbackData; got != creatorGroupMemberTagsExecuteCallback(1, "off") {
		t.Fatalf("buildCreatorGroupSettingsView() member tags callback = %q, want %q", got, creatorGroupMemberTagsExecuteCallback(1, "off"))
	}
	if got := view.opts.Markup.InlineKeyboard[3][0].CallbackData; got != creatorGroupJoinAlertsExecuteCallback(1, "off") {
		t.Fatalf("buildCreatorGroupSettingsView() join alerts callback = %q, want %q", got, creatorGroupJoinAlertsExecuteCallback(1, "off"))
	}
	if got := view.opts.Markup.InlineKeyboard[4][0].CallbackData; got != creatorGroupGraceOpenCallback(1) {
		t.Fatalf("buildCreatorGroupSettingsView() grace callback = %q, want %q", got, creatorGroupGraceOpenCallback(1))
	}
}

func TestBuildCreatorGroupMemberTagsConfirmView(t *testing.T) {
	t.Parallel()

	view := buildCreatorGroupMemberTagsConfirmView("en", core.ManagedGroup{ChatID: 1, GroupName: "VIP", MemberTagSyncEnabled: false}, "")
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView() = %+v, want non-empty text and markup", view)
	}
	if !strings.Contains(view.text, "overwrite existing member tags") {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView() text = %q, want overwrite warning", view.text)
	}
	if got := view.opts.Markup.InlineKeyboard[0][0].CallbackData; got != creatorGroupMemberTagsExecuteCallback(1, "on") {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView() callback = %q, want %q", got, creatorGroupMemberTagsExecuteCallback(1, "on"))
	}
}

func TestBuildCreatorGroupMemberTagsConfirmViewNoticeShowsRequirementAndHidesAction(t *testing.T) {
	t.Parallel()

	view := buildCreatorGroupMemberTagsConfirmView("en", core.ManagedGroup{ChatID: 1, GroupName: "VIP", MemberTagSyncEnabled: false}, i18n.Translate("en", msgCreatorGroupMemberTagsNeedTags))
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView(..., notice) = %+v, want non-empty text and markup", view)
	}
	if !strings.Contains(view.text, "Member tag sync unavailable") {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView(..., notice) text = %q, want warning requirement", view.text)
	}
	if !strings.Contains(view.text, "<b>Setup status</b>") {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView(..., notice) text = %q, want setup status requirement section", view.text)
	}
	if len(view.opts.Markup.InlineKeyboard) != 2 {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView(..., notice) markup = %+v, want disabled action plus back navigation", view.opts.Markup.InlineKeyboard)
	}
	if view.opts.Markup.InlineKeyboard[0][0].Disabled == nil {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView(..., notice) first button = %+v, want disabled button", view.opts.Markup.InlineKeyboard[0][0])
	}
	if got := view.opts.Markup.InlineKeyboard[1][0].CallbackData; got != creatorGroupPickCallback(1) {
		t.Fatalf("buildCreatorGroupMemberTagsConfirmView(..., notice) callback = %q, want %q", got, creatorGroupPickCallback(1))
	}
}

func TestBuildCreatorGroupLanguagePickerView(t *testing.T) {
	t.Parallel()

	view := buildCreatorGroupLanguagePickerView("en", core.ManagedGroup{ChatID: 1, GroupName: "VIP", Language: "it"})
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorGroupLanguagePickerView() = %+v, want non-empty text and markup", view)
	}
	if !strings.Contains(view.text, "Current language") || !strings.Contains(view.text, "Italiano") {
		t.Fatalf("buildCreatorGroupLanguagePickerView() text = %q, want current language", view.text)
	}
	if got := view.opts.Markup.InlineKeyboard[0][0].CallbackData; got != creatorGroupLanguageExecuteCallback(1, "en") {
		t.Fatalf("buildCreatorGroupLanguagePickerView() callback = %q, want %q", got, creatorGroupLanguageExecuteCallback(1, "en"))
	}
	selectedLang := view.opts.Markup.InlineKeyboard[1][0]
	if selectedLang.Disabled == nil || selectedLang.CallbackData != "" || selectedLang.Style != "success" {
		t.Fatalf("buildCreatorGroupLanguagePickerView() active Italian button = %+v, want disabled success button", selectedLang)
	}
}

func TestBuildCreatorGroupPolicyPickerView(t *testing.T) {
	t.Parallel()

	view := buildCreatorGroupPolicyPickerView("en", core.ManagedGroup{ChatID: 1, GroupName: "VIP", Policy: core.GroupPolicyObserve})
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorGroupPolicyPickerView() = %+v, want non-empty text and markup", view)
	}
	if !strings.Contains(view.text, "Allow") {
		t.Fatalf("buildCreatorGroupPolicyPickerView() text = %q, want current policy line", view.text)
	}
	if len(view.opts.Markup.InlineKeyboard) != 4 {
		t.Fatalf("buildCreatorGroupPolicyPickerView() rows = %d, want 4 (3 policies + Back)", len(view.opts.Markup.InlineKeyboard))
	}
	selectedPolicy := view.opts.Markup.InlineKeyboard[0][0]
	if selectedPolicy.Disabled == nil || selectedPolicy.CallbackData != "" || selectedPolicy.Style != "success" {
		t.Fatalf("buildCreatorGroupPolicyPickerView() active observe button = %+v, want disabled success button", selectedPolicy)
	}
	if got := selectedPolicy.IconCustomEmojiID; got != iconPolicyAllow {
		t.Fatalf("buildCreatorGroupPolicyPickerView() allow icon = %q, want %q", got, iconPolicyAllow)
	}
	if got := view.opts.Markup.InlineKeyboard[1][0].IconCustomEmojiID; got != iconPolicyGrace {
		t.Fatalf("buildCreatorGroupPolicyPickerView() grace icon = %q, want %q", got, iconPolicyGrace)
	}
	if got := view.opts.Markup.InlineKeyboard[2][0].IconCustomEmojiID; got != iconPolicyShield {
		t.Fatalf("buildCreatorGroupPolicyPickerView() kick icon = %q, want %q", got, iconPolicyShield)
	}
}

func TestBuildCreatorGroupPolicyConfirmView(t *testing.T) {
	t.Parallel()

	view := buildCreatorGroupPolicyConfirmView("en", core.ManagedGroup{ChatID: 1, GroupName: "VIP", Policy: core.GroupPolicyObserve}, core.GroupPolicyGraceWeek, 7)
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorGroupPolicyConfirmView() = %+v, want non-empty text and markup", view)
	}
	if !strings.Contains(view.text, "Unverified members") || !strings.Contains(view.text, "Remove after 7 days") || !strings.Contains(view.text, "<b>7</b>") {
		t.Fatalf("buildCreatorGroupPolicyConfirmView() text = %q, want policy labels and affected count", view.text)
	}
}

func TestBuildCreatorGroupUnregisterConfirmView(t *testing.T) {
	t.Parallel()

	view := buildCreatorGroupUnregisterConfirmView("en", core.ManagedGroup{ChatID: 1, GroupName: "VIP"}, 5, creatorMenuCallback())
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildCreatorGroupUnregisterConfirmView() = %+v, want non-empty text and markup", view)
	}
	if !strings.Contains(view.text, "<b>5</b>") {
		t.Fatalf("buildCreatorGroupUnregisterConfirmView() text = %q, want tracked member count", view.text)
	}
}

func TestSplitScreenText(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		in    string
		emoji string
		title string
		body  string
	}{
		{name: "empty", in: "  ", emoji: "", title: "", body: ""},
		{name: "plain text without header", in: "just a line", emoji: "", title: "just a line", body: ""},
		{name: "header and body", in: "✅ <b>Done</b>\n\nAll good.", emoji: "✅", title: "Done", body: "All good."},
		{name: "header only", in: "✅ <b>Done</b>", emoji: "✅", title: "Done", body: ""},
		{name: "text after closing bold joins body", in: "✅ <b>Done</b> extra\n\nAll good.", emoji: "✅", title: "Done", body: "extra\n\nAll good."},
		{name: "tags stripped from title", in: "🔒 <b>Locked <i>now</i></b>\n\nBody", emoji: "🔒", title: "Locked now", body: "Body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			emoji, title, body := splitScreenText(tc.in)
			if emoji != tc.emoji || title != tc.title || body != tc.body {
				t.Fatalf("splitScreenText(%q) = (%q, %q, %q), want (%q, %q, %q)", tc.in, emoji, title, body, tc.emoji, tc.title, tc.body)
			}
		})
	}
}
