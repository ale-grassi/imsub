package bot

import (
	"fmt"
	"strconv"
	"strings"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/client"
	"imsub/internal/transport/telegram/ui"

	tu "github.com/mymmrac/telego/telegoutil"
)

func findCreatorManagedGroup(groups []core.ManagedGroup, groupChatID int64) (core.ManagedGroup, bool) {
	for _, group := range groups {
		if group.ChatID == groupChatID {
			return group, true
		}
	}
	return core.ManagedGroup{}, false
}

func creatorManagedGroupButtonLabel(group core.ManagedGroup, counts map[string]int) string {
	name := strings.TrimSpace(group.GroupName)
	if name == "" {
		name = strconv.FormatInt(group.ChatID, 10)
	}
	if counts[name] > 1 {
		return fmt.Sprintf("%s (%d)", name, group.ChatID)
	}
	return name
}

func singleManagedGroupLabel(group core.ManagedGroup) string {
	return creatorManagedGroupButtonLabel(group, map[string]int{group.GroupName: 1})
}

func buildCreatorPromptView(lang, authURL string, reconnect bool) sharedView {
	openKey := btnRegisterCreatorOpen
	textKey := msgCreatorRegisterInfo
	if reconnect {
		openKey = btnReconnectCreator
		textKey = msgCreatorReconnectInfo
	}

	return sharedView{
		text: i18n.Translate(lang, textKey),
		opts: client.MessageOptions{
			Markup: tu.InlineKeyboard(
				tu.InlineKeyboardRow(ui.LinkButton(i18n.Translate(lang, openKey), authURL)),
				tu.InlineKeyboardRow(ui.CopyLinkButton(i18n.Translate(lang, btnCopyLink), authURL)),
			),
		},
	}
}

func splitScreenText(text string) (emoji, title, body string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", ""
	}
	headerLine, rest, hasBody := strings.Cut(text, "\n\n")
	headerLine = strings.TrimSpace(headerLine)
	if hasBody {
		body = strings.TrimSpace(rest)
	}
	title = headerLine
	if before, after, found := strings.Cut(headerLine, "<b>"); found {
		emoji = strings.TrimSpace(before)
		if boldTitle, headerBody, closed := strings.Cut(after, "</b>"); closed {
			title = boldTitle
			if headerBody = strings.TrimSpace(headerBody); headerBody != "" {
				body = joinNonEmptySections(textSection{text: headerBody}, textSection{text: body})
			}
		}
	}
	title = htmlTagPattern.ReplaceAllString(title, "")
	return strings.TrimSpace(emoji), strings.TrimSpace(title), body
}

func plainTranslatedText(lang, key string) string {
	return strings.TrimSpace(i18n.Translate(lang, key))
}

func creatorDetailItem(text string) (ui.DetailItem, bool) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return ui.DetailItem{}, false
	}
	raw = strings.TrimPrefix(raw, "• ")
	rawLabel, rawValue, found := strings.Cut(raw, ":")
	if !found {
		return ui.DetailItem{ValueHTML: ui.TrustedHTML(raw)}, true
	}
	label := strings.TrimSpace(htmlTagPattern.ReplaceAllString(rawLabel, ""))
	value := strings.TrimSpace(rawValue)
	if label == "" && value == "" {
		return ui.DetailItem{}, false
	}
	if label != "" {
		label += ":"
	}
	return ui.DetailItem{Label: label, ValueHTML: ui.TrustedHTML(value)}, true
}

func buildCreatorStatusView(lang, reconnectURL, botUsername string, creator core.Creator, status core.Status, groups []core.ManagedGroup) sharedView {
	profileDisplay := ui.TwitchProfileHTML(creator.TwitchLogin, creator.TwitchDisplayName)
	requirements := creatorStatusRequirements(lang, status, groups)
	isActive := len(groups) > 0
	managedGroupsBody := CreatorGroupLines(lang, groups)
	detailItems := []ui.DetailItem{{
		Label:     i18n.Translate(lang, labelAccount) + ":",
		ValueHTML: ui.TrustedHTML(profileDisplay),
	}}
	for _, line := range []string{
		creatorGraceStatusText(lang, creator, isActive),
		creatorBlocklistStatusText(lang, creator, isActive),
	} {
		if item, ok := creatorDetailItem(line); ok {
			detailItems = append(detailItems, item)
		}
	}
	for line := range strings.SplitSeq(creatorCacheSummaryText(status, lang), "\n") {
		if item, ok := creatorDetailItem(line); ok {
			detailItems = append(detailItems, item)
		}
	}
	var extraRows []ui.ActionItem
	if len(groups) == 1 {
		label := fmt.Sprintf(i18n.Translate(lang, btnManageGroup), singleManagedGroupLabel(groups[0]))
		extraRows = append(extraRows, creatorGroupedActionItem(label, creatorManageGroupsCallback()))
	}
	menuItems := make([]ui.ActionItem, 0, 5)
	if strings.TrimSpace(reconnectURL) != "" {
		menuItems = append(menuItems, ui.ActionItem{
			Kind:        ui.ActionKindURL,
			Label:       i18n.Translate(lang, "btn_reconnect_creator"),
			Target:      reconnectURL,
			IconEmojiID: "5257991477358763590",
			Style:       ui.StylePrimary,
			Available:   true,
		})
	} else {
		menuItems = append(menuItems, creatorIconActionItem(i18n.Translate(lang, "btn_refresh"), creatorRefreshCallback(), "5258420634785947640"))
	}
	if len(groups) > 1 {
		menuItems = append(menuItems, creatorIconActionItem(i18n.Translate(lang, "btn_manage_groups"), creatorManageGroupsCallback(), "5258096772776991776"))
	}
	if len(groups) > 0 {
		grace := creatorIconActionItem(i18n.Translate(lang, "btn_grace_period"), creatorGraceOpenCallback(), "5258318620722733379")
		if creator.SubscriptionEndGrace.Enabled() {
			grace.Style = ui.StyleSuccess
		}
		menuItems = append(menuItems, grace)
		blocklist := creatorIconActionItem(i18n.Translate(lang, "btn_blocklist_sync"), creatorBlocklistToggleCallback(), "5275969776668134187")
		if creator.BlocklistSyncEnabled {
			blocklist.Style = ui.StyleSuccess
		}
		menuItems = append(menuItems, blocklist)
	}
	menuItems = append(menuItems, creatorIconActionItem(i18n.Translate(lang, "btn_reset"), resetOpenCallback(resetOriginCreator), "5258096772776991776"))

	bodySections := []ui.BodySection{{
		Title:    plainTranslatedText(lang, msgCreatorSectionManagedGroups),
		TextHTML: ui.TrustedHTML(managedGroupsBody),
	}}
	if len(groups) == 0 {
		return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
			Header: ui.HeaderSection{
				Emoji:    "⚠️",
				Title:    i18n.Translate(lang, msgCreatorRegisteredNoGroupTitle),
				BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorRegisteredNoGroupBody)),
			},
			Requirements: ui.RequirementsSection{Title: plainTranslatedText(lang, "creator_dashboard_setup_status"), Items: requirements},
			Details:      ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: detailItems},
			Body:         bodySections,
			Actions: []ui.ActionGroup{
				{Items: extraRows},
				{Items: menuItems},
			},
			DisablePreview: true,
		}))
	}

	if finalStepBlock := creatorFinalStepText(lang, botUsername); finalStepBlock != "" {
		managedGroupsBody = joinNonEmptyLines(managedGroupsBody, "", finalStepBlock)
	}
	bodySections[0].TextHTML = ui.TrustedHTML(managedGroupsBody)

	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji:    "✅",
			Title:    i18n.Translate(lang, msgCreatorRegisteredTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorRegisteredBody)),
		},
		Requirements: ui.RequirementsSection{Title: plainTranslatedText(lang, "creator_dashboard_setup_status"), Items: requirements},
		Details:      ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: detailItems},
		Body:         bodySections,
		Actions: []ui.ActionGroup{
			{Items: extraRows},
			{Items: menuItems},
		},
		DisablePreview: true,
	}))
}

func creatorStatusRequirements(lang string, status core.Status, groups []core.ManagedGroup) []ui.RequirementItem {
	items := make([]ui.RequirementItem, 0, 3)
	authLine := creatorAuthStatusText(status, lang)
	authItem, ok := creatorDetailItem(authLine)
	switch {
	case status.Auth == core.CreatorAuthReconnectRequired && ok:
		items = append(items, ui.RequirementItem{
			Label:      strings.TrimSuffix(authItem.Label, ":"),
			State:      ui.RequirementStateBlocked,
			DetailHTML: ui.TrustedHTML(joinNonEmptyLines(string(authItem.ValueHTML), creatorStatusDetailsText(status, lang))),
		})
	case ok:
		items = append(items, ui.RequirementItem{
			Label:      strings.TrimSuffix(authItem.Label, ":"),
			State:      ui.RequirementStateReady,
			DetailHTML: authItem.ValueHTML,
		})
	}
	if len(groups) == 0 {
		items = append(items, ui.RequirementItem{
			Label:      plainTranslatedText(lang, msgCreatorSectionManagedGroups),
			State:      ui.RequirementStateAttention,
			DetailHTML: ui.TrustedHTML(joinNonEmptyLines(i18n.Translate(lang, msgCreatorGroupsNone), creatorSyncDisabledText(lang))),
		})
	}
	return items
}

func markSelectedActionItem(item ui.ActionItem, selected bool) ui.ActionItem {
	if !selected {
		return item
	}
	item.Disabled = true
	item.Style = ui.StyleSuccess
	return item
}

func buildCreatorGracePickerView(lang string, creator core.Creator) sharedView {
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji:    "⏳",
			Title:    i18n.Translate(lang, msgCreatorGraceTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorGraceBody)),
		},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{{
			Label:     i18n.Translate(lang, labelCurrentSetting) + ":",
			ValueHTML: ui.EscapeHTML(formatCreatorGraceValue(lang, creator.SubscriptionEndGrace)),
		}}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnGracePeriodOff), creatorGraceExecuteCallback(core.SubscriptionEndGraceOff)), creator.SubscriptionEndGrace == core.SubscriptionEndGraceOff)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnGracePeriod24h), creatorGraceExecuteCallback(core.SubscriptionEndGrace24h)), creator.SubscriptionEndGrace == core.SubscriptionEndGrace24h)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnGracePeriod48h), creatorGraceExecuteCallback(core.SubscriptionEndGrace48h)), creator.SubscriptionEndGrace == core.SubscriptionEndGrace48h)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnGracePeriod72h), creatorGraceExecuteCallback(core.SubscriptionEndGrace72h)), creator.SubscriptionEndGrace == core.SubscriptionEndGrace72h)}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorMenuCallback()}},
	}))
}

func buildCreatorManagedGroupsView(lang string, groups []core.ManagedGroup, notice string) sharedView {
	rows := make([]ui.ActionItem, 0, len(groups))
	nameCounts := creatorManagedGroupNameCounts(groups)
	for _, group := range groups {
		rows = append(rows, creatorGroupedActionItem(creatorManagedGroupButtonLabel(group, nameCounts), creatorGroupPickCallback(group.ChatID)))
	}
	actionGroups := make([]ui.ActionGroup, 0, len(rows))
	for _, row := range rows {
		actionGroups = append(actionGroups, ui.ActionGroup{Items: []ui.ActionItem{row}})
	}
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			NoticeHTML: ui.TrustedHTML(notice),
			Emoji:      "🗂️",
			Title:      i18n.Translate(lang, msgCreatorManageGroupsTitle),
			BodyHTML:   ui.TrustedHTML(i18n.Translate(lang, msgCreatorManageGroupsBody)),
		},
		Actions:    actionGroups,
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorMenuCallback()}},
	}))
}

func buildCreatorGroupSettingsView(lang string, group core.ManagedGroup, backCallback, notice string) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			NoticeHTML: ui.TrustedHTML(notice),
			Emoji:      "⚙️",
			Title:      i18n.Translate(lang, msgCreatorGroupSettingsTitle),
		},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{
			{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
			{Label: i18n.Translate(lang, labelCurrentPolicy) + ":", ValueHTML: ui.EscapeHTML(formatCreatorGroupPolicyValue(lang, group.Policy))},
			{Label: i18n.Translate(lang, labelCurrentLanguage) + ":", ValueHTML: ui.EscapeHTML(formatGroupLanguageValue(lang, group.Language))},
			{Label: i18n.Translate(lang, labelMemberTags) + ":", ValueHTML: ui.EscapeHTML(formatCreatorGroupMemberTagsState(lang, group.MemberTagSyncEnabled))},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnChangeGroupPolicy), creatorGroupPolicyOpenCallback(group.ChatID), "5258318620722733379")}},
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnChangeGroupLanguage), creatorGroupLanguageOpenCallback(group.ChatID), "5879585266426973039")}},
			{Items: []ui.ActionItem{creatorGroupMemberTagActionItem(lang, group)}},
			{Items: []ui.ActionItem{creatorDangerActionItem(i18n.Translate(lang, btnUnregisterGroup), creatorGroupConfirmCallback(group.ChatID), "5258084656674250503")}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: backCallback}},
	}))
}

func buildCreatorGroupMemberTagsConfirmView(lang string, group core.ManagedGroup, notice string) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	toggle := "on"
	buttonKey := btnMemberTagSyncEnable
	if group.MemberTagSyncEnabled {
		toggle = "off"
		buttonKey = btnMemberTagSyncDisable
	}
	requirements := []ui.RequirementItem(nil)
	if strings.TrimSpace(notice) != "" {
		_, requirementTitle, requirementBody := splitScreenText(notice)
		requirements = append(requirements, ui.RequirementItem{
			Label:      requirementTitle,
			State:      ui.RequirementStateBlocked,
			DetailHTML: ui.TrustedHTML(requirementBody),
		})
	}
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji:    "🏷️",
			Title:    i18n.Translate(lang, msgCreatorGroupMemberTagsTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorGroupMemberTagsBody)),
		},
		Requirements: ui.RequirementsSection{Title: plainTranslatedText(lang, "creator_dashboard_setup_status"), Items: requirements},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{
			{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
			{Label: i18n.Translate(lang, labelCurrentSetting) + ":", ValueHTML: ui.EscapeHTML(formatCreatorGroupMemberTagsState(lang, group.MemberTagSyncEnabled))},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{func() ui.ActionItem {
				item := creatorIconActionItem(i18n.Translate(lang, buttonKey), creatorGroupMemberTagsExecuteCallback(group.ChatID, toggle), "5296348778012361146")
				item.Available = strings.TrimSpace(notice) == ""
				return item
			}()}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorGroupPickCallback(group.ChatID)}},
	}))
}

func buildCreatorGroupLanguagePickerView(lang string, group core.ManagedGroup) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	currentLang := i18n.NormalizeLanguage(group.Language)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji:    "🌐",
			Title:    i18n.Translate(lang, msgCreatorGroupLanguageTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorGroupLanguageBody)),
		},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{
			{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
			{Label: i18n.Translate(lang, labelCurrentLanguage) + ":", ValueHTML: ui.EscapeHTML(formatGroupLanguageValue(lang, group.Language))},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnLanguageEnglish), creatorGroupLanguageExecuteCallback(group.ChatID, "en")), currentLang == "en")}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnLanguageItalian), creatorGroupLanguageExecuteCallback(group.ChatID, "it")), currentLang == "it")}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorGroupPickCallback(group.ChatID)}},
	}))
}

func buildCreatorGroupPolicyPickerView(lang string, group core.ManagedGroup) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji:    "🛡️",
			Title:    i18n.Translate(lang, msgCreatorGroupPolicyTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorGroupPolicyBody)),
		},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{
			{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
			{Label: i18n.Translate(lang, labelCurrentPolicy) + ":", ValueHTML: ui.EscapeHTML(formatCreatorGroupPolicyValue(lang, group.Policy))},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{markSelectedActionItem(creatorIconActionItem(i18n.Translate(lang, btnGroupPolicyObserve), creatorGroupPolicyPickCallback(group.ChatID, core.GroupPolicyObserve), "5253959125838090076"), group.Policy == core.GroupPolicyObserve)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorIconActionItem(i18n.Translate(lang, btnGroupPolicyObserveWarn), creatorGroupPolicyPickCallback(group.ChatID, core.GroupPolicyObserveWarn), "5253959125838090076"), group.Policy == core.GroupPolicyObserveWarn)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorDangerActionItem(i18n.Translate(lang, btnGroupPolicyKick), creatorGroupPolicyPickCallback(group.ChatID, core.GroupPolicyKick), "5258318620722733379"), group.Policy == core.GroupPolicyKick)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorDangerActionItem(i18n.Translate(lang, btnGroupPolicyGrace), creatorGroupPolicyPickCallback(group.ChatID, core.GroupPolicyGraceWeek), "5258123337149717894"), group.Policy == core.GroupPolicyGraceWeek)}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorGroupPickCallback(group.ChatID)}},
	}))
}

func buildCreatorGroupPolicyConfirmView(lang string, group core.ManagedGroup, selectedPolicy core.GroupPolicy) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji: "⚠️",
			Title: i18n.Translate(lang, msgCreatorGroupPolicyConfirmTitle),
		},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{
			{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
			{Label: i18n.Translate(lang, labelCurrentPolicy) + ":", ValueHTML: ui.EscapeHTML(formatCreatorGroupPolicyValue(lang, group.Policy))},
			{Label: i18n.Translate(lang, labelNewPolicy) + ":", ValueHTML: ui.EscapeHTML(formatCreatorGroupPolicyValue(lang, selectedPolicy))},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{creatorCallbackActionItem(i18n.Translate(lang, btnConfirmGroupPolicy), creatorGroupPolicyExecuteCallback(group.ChatID, selectedPolicy))}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorGroupPolicyOpenCallback(group.ChatID)}},
	}))
}

func buildCreatorGroupUnregisterConfirmView(lang string, group core.ManagedGroup, backCallback string) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji:    "⚠️",
			Title:    i18n.Translate(lang, msgCreatorUnregisterTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorUnregisterBody)),
		},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{
			{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{creatorCallbackActionItem(i18n.Translate(lang, btnResetKeepMembers), creatorGroupExecuteWithActionCallback(group.ChatID, core.CreatorResetKeepMembers))}},
			{Items: []ui.ActionItem{creatorDangerActionItem(i18n.Translate(lang, btnResetKickTrackedMembers), creatorGroupExecuteWithActionCallback(group.ChatID, core.CreatorResetKickTrackedMembers), "5258318620722733379")}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: backCallback}},
	}))
}

func creatorCallbackActionItem(label, callback string) ui.ActionItem {
	return ui.ActionItem{
		Kind:      ui.ActionKindCallback,
		Label:     label,
		Target:    callback,
		Available: true,
	}
}

func creatorIconActionItem(label, callback, icon string) ui.ActionItem {
	return ui.ActionItem{
		Kind:        ui.ActionKindCallback,
		Label:       label,
		Target:      callback,
		IconEmojiID: icon,
		Available:   true,
	}
}

func creatorDangerActionItem(label, callback, icon string) ui.ActionItem {
	item := creatorIconActionItem(label, callback, icon)
	item.Style = ui.StyleDanger
	return item
}

func creatorGroupedActionItem(label, callback string) ui.ActionItem {
	return creatorIconActionItem(label, callback, "5258513401784573443")
}

func creatorGroupMemberTagActionItem(lang string, group core.ManagedGroup) ui.ActionItem {
	item := creatorIconActionItem(groupMemberTagButtonText(lang, group.MemberTagSyncEnabled), creatorGroupMemberTagsOpenCallback(group.ChatID), "5296348778012361146")
	if group.MemberTagSyncEnabled {
		item.Style = ui.StyleSuccess
	}
	return item
}

func formatCreatorGroupPolicyValue(lang string, policy core.GroupPolicy) string {
	switch policy {
	case core.GroupPolicyObserve:
		return i18n.Translate(lang, btnGroupPolicyObserve)
	case core.GroupPolicyObserveWarn:
		return i18n.Translate(lang, btnGroupPolicyObserveWarn)
	case core.GroupPolicyKick:
		return i18n.Translate(lang, btnGroupPolicyKick)
	case core.GroupPolicyGraceWeek:
		return i18n.Translate(lang, btnGroupPolicyGrace)
	default:
		return i18n.Translate(lang, btnGroupPolicyObserve)
	}
}

func formatCreatorGroupMemberTagsState(lang string, enabled bool) string {
	if enabled {
		return i18n.Translate(lang, msgCreatorGroupMemberTagsState)
	}
	return i18n.Translate(lang, msgCreatorGroupMemberTagsOffState)
}

func groupMemberTagButtonText(lang string, enabled bool) string {
	if enabled {
		return i18n.Translate(lang, btnMemberTagSyncDisable)
	}
	return i18n.Translate(lang, btnMemberTagSyncEnable)
}

func formatGroupLanguageValue(lang, groupLang string) string {
	switch groupLang {
	case "it":
		return i18n.Translate(lang, btnLanguageItalian)
	default:
		return i18n.Translate(lang, btnLanguageEnglish)
	}
}

func creatorManagedGroupNameCounts(groups []core.ManagedGroup) map[string]int {
	counts := make(map[string]int, len(groups))
	for _, group := range groups {
		name := strings.TrimSpace(group.GroupName)
		if name == "" {
			continue
		}
		counts[name]++
	}
	return counts
}
