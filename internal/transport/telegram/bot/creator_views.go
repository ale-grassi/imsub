package bot

import (
	"fmt"
	"html"
	"strconv"
	"strings"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/client"
	"imsub/internal/transport/telegram/ui"

	"github.com/mymmrac/telego"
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
				tu.InlineKeyboardRow(ui.CopyLinkButton(i18n.Translate(lang, btnCopyAuthLink), authURL)),
			),
		},
	}
}

func buildCreatorUnlinkedCleanedUpView(lang, creatorLabel string) sharedView {
	setupBtn := creatorIconActionItem(i18n.Translate(lang, btnRegisterCreatorOpen), creatorMenuCallback(), iconGroupItem)
	setupBtn.Style = ui.StylePrimary
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgCreatorUnlinkedCleanedUp), html.EscapeString(creatorLabel))),
		[]ui.ActionGroup{{Items: []ui.ActionItem{setupBtn}}},
		nil,
		true,
	)
}

func buildCreatorReconnectFinalWarningView(lang, creatorLabel string, groupNames []string, remainingDays int, authURL string) sharedView {
	groupList := strings.Join(groupNames, ", ")
	if strings.TrimSpace(groupList) == "" {
		groupList = "-"
	}
	return sharedView{
		text: fmt.Sprintf(
			i18n.Translate(lang, msgCreatorReconnectFinalWarning),
			html.EscapeString(creatorLabel),
			html.EscapeString(groupList),
			remainingDays,
		),
		opts: client.MessageOptions{
			Markup: tu.InlineKeyboard(
				tu.InlineKeyboardRow(ui.LinkButton(i18n.Translate(lang, btnReconnectCreator), authURL)),
				tu.InlineKeyboardRow(ui.CopyLinkButton(i18n.Translate(lang, btnCopyAuthLink), authURL)),
			),
		},
	}
}

func buildCreatorReconnectCleanedUpView(lang, creatorLabel string, groupNames []string) sharedView {
	groupList := strings.Join(groupNames, ", ")
	if strings.TrimSpace(groupList) == "" {
		groupList = "-"
	}
	setupBtn := creatorIconActionItem(i18n.Translate(lang, btnRegisterCreatorOpen), creatorMenuCallback(), iconGroupItem)
	setupBtn.Style = ui.StylePrimary
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(fmt.Sprintf(
			i18n.Translate(lang, msgCreatorReconnectCleanedUp),
			html.EscapeString(creatorLabel),
			html.EscapeString(groupList),
		)),
		[]ui.ActionGroup{{Items: []ui.ActionItem{setupBtn}}},
		nil,
		true,
	)
}

func buildCreatorLinkGroupPromptView(lang string) sharedView {
	requiredRights := &telego.ChatAdministratorRights{
		CanInviteUsers:     true,
		CanRestrictMembers: true,
	}
	boolTrue := true
	keyboard := &telego.ReplyKeyboardMarkup{
		Keyboard: [][]telego.KeyboardButton{{
			{
				Text: i18n.Translate(lang, btnPickGroupToLink),
				RequestChat: &telego.KeyboardButtonRequestChat{
					RequestID:               requestChatLinkGroupID,
					ChatIsChannel:           false,
					UserAdministratorRights: requiredRights,
					BotAdministratorRights:  requiredRights,
					BotIsMember:             &boolTrue,
					RequestTitle:            &boolTrue,
				},
			},
		}},
		ResizeKeyboard:  true,
		OneTimeKeyboard: true,
	}
	view := sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, msgCreatorLinkGroupPromptHTML)), nil, nil, true)
	view.opts.ReplyMarkup = keyboard
	return view
}

func buildCreatorGroupPermissionsBlockedView(lang string, chatID int64, groupTitle string, issues []string) sharedView {
	groupLabel := strings.TrimSpace(groupTitle)
	if groupLabel == "" {
		groupLabel = strconv.FormatInt(chatID, 10)
	}
	issuesText := strings.Join(issues, "\n")
	text := fmt.Sprintf(
		i18n.Translate(lang, msgCreatorLinkPermissionsBlocked),
		html.EscapeString(groupLabel),
		issuesText,
	)
	retryBtn := creatorIconActionItem(i18n.Translate(lang, btnTryAgain), creatorLinkGroupRetryCallback(chatID), iconRefresh)
	retryBtn.Style = ui.StylePrimary
	actions := []ui.ActionGroup{
		{Items: []ui.ActionItem{retryBtn}},
		{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnChooseAnotherGroup), creatorLinkGroupOpenCallback(), iconGroupItem)}},
	}
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(text),
		actions,
		[]ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorMenuCallback()}},
		true,
	)
}

func buildCreatorLinkGroupPolicyPickerView(lang string, chatID int64, groupTitle string, estimatedMembers int) sharedView {
	groupLabel := strings.TrimSpace(groupTitle)
	if groupLabel == "" {
		groupLabel = strconv.FormatInt(chatID, 10)
	}
	body := i18n.Translate(lang, msgGroupPolicyPrompt)
	var quotes []ui.ExpandableQuote
	if estimatedMembers > 0 {
		body = joinNonEmptySections(
			textSection{text: body},
			textSection{text: fmt.Sprintf(i18n.Translate(lang, msgGroupPolicyExistingTitle), estimatedMembers)},
		)
		quotes = []ui.ExpandableQuote{{Text: i18n.Translate(lang, msgGroupPolicyExistingDetail)}}
	}
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich: true,
		Header: ui.HeaderSection{
			Emoji:    "🛡️",
			Title:    i18n.Translate(lang, msgCreatorGroupPolicyTitle),
			BodyHTML: ui.TrustedHTML(body),
		},
		Details: ui.DetailsSection{
			Title: plainTranslatedText(lang, "creator_dashboard_current_data"),
			Items: []ui.DetailItem{
				{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
			},
		},
		Quotes: quotes,
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnGroupPolicyObserve), creatorLinkGroupExecuteCallback(chatID, core.GroupPolicyObserve), iconPolicyAllow)}},
			{Items: []ui.ActionItem{creatorDangerActionItem(i18n.Translate(lang, btnGroupPolicyGrace), creatorLinkGroupExecuteCallback(chatID, core.GroupPolicyGraceWeek), iconPolicyGrace)}},
			{Items: []ui.ActionItem{creatorDangerActionItem(i18n.Translate(lang, btnGroupPolicyKick), creatorLinkGroupExecuteCallback(chatID, core.GroupPolicyKick), iconPolicyShield)}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorMenuCallback()}},
	}))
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

func creatorStatusDetailItems(lang string, creator core.Creator, status core.Status, active bool) []ui.DetailItem {
	items := []ui.DetailItem{{
		Label:     i18n.Translate(lang, labelAccount) + ":",
		ValueHTML: ui.TrustedHTML(ui.TwitchProfileHTML(creator.TwitchLogin, creator.TwitchDisplayName)),
	}}
	if active {
		graceHTML := "⏸️ <b>" + html.EscapeString(formatCreatorGraceValue(lang, core.SubscriptionEndGraceOff)) + "</b>"
		if creator.SubscriptionEndGrace.Enabled() {
			graceHTML = "▶️ <b>" + html.EscapeString(formatCreatorGraceValue(lang, creator.SubscriptionEndGrace)) + "</b>"
		}
		items = append(items, ui.DetailItem{
			Label:     i18n.Translate(lang, labelAfterSubEnds) + ":",
			ValueHTML: ui.TrustedHTML(graceHTML),
		})

		blocklistHTML := "⏸️ <b>" + html.EscapeString(i18n.Translate(lang, valueDisabled)) + "</b>"
		if creator.BlocklistSyncEnabled {
			blocklistHTML = "▶️ <b>" + html.EscapeString(i18n.Translate(lang, valueEnabled)) + "</b>"
		}
		items = append(items, ui.DetailItem{
			Label:     i18n.Translate(lang, labelRemoveBannedUsers) + ":",
			ValueHTML: ui.TrustedHTML(blocklistHTML),
		})
	}
	if status.HasSubscriberCount {
		items = append(items, ui.DetailItem{
			Label:     i18n.Translate(lang, labelActiveSubscribers) + ":",
			ValueHTML: ui.TrustedHTML(creatorSubscriberStatusText(status, lang)),
		})
	}
	if status.HasBannedUserCount {
		items = append(items, ui.DetailItem{
			Label:     i18n.Translate(lang, labelSyncedBannedUsers) + ":",
			ValueHTML: ui.TrustedHTML(fmt.Sprintf("<b>%d</b>", status.BannedUserCount)),
		})
	}
	return items
}

func buildCreatorStatusView(lang, reconnectURL, botUsername, webAppURL, notice string, creator core.Creator, status core.Status, groups []core.ManagedGroup) sharedView {
	requirements := creatorStatusRequirements(lang, status, groups)
	isActive := len(groups) > 0
	managedGroupsBody := CreatorGroupLines(lang, groups)
	detailItems := creatorStatusDetailItems(lang, creator, status, isActive)

	actions := make([]ui.ActionGroup, 0, 7)
	if trimmedReconnectURL := strings.TrimSpace(reconnectURL); trimmedReconnectURL != "" {
		actions = append(actions,
			ui.ActionGroup{Items: []ui.ActionItem{{
				Kind:        ui.ActionKindURL,
				Label:       i18n.Translate(lang, "btn_reconnect_creator"),
				Target:      trimmedReconnectURL,
				IconEmojiID: iconExternalLink,
				Style:       ui.StylePrimary,
				Available:   true,
			}}},
			ui.ActionGroup{Items: []ui.ActionItem{{
				Kind:      ui.ActionKindCopy,
				Label:     i18n.Translate(lang, btnCopyAuthLink),
				Target:    trimmedReconnectURL,
				Available: true,
			}}},
		)
	} else if status.Auth == core.CreatorAuthReconnectRequired {
		reconnectBtn := creatorIconActionItem(i18n.Translate(lang, "btn_reconnect_creator"), creatorReconnectCallback(), iconRefresh)
		reconnectBtn.Style = ui.StylePrimary
		actions = append(actions, ui.ActionGroup{Items: []ui.ActionItem{reconnectBtn}})
	}

	if len(groups) == 0 {
		linkBtn := creatorIconActionItem(i18n.Translate(lang, btnLinkGroup), creatorLinkGroupOpenCallback(), iconGroupItem)
		linkBtn.Style = ui.StylePrimary
		actions = append(actions, ui.ActionGroup{Items: []ui.ActionItem{linkBtn}})
	} else {
		actions = append(actions, ui.ActionGroup{Items: []ui.ActionItem{
			creatorIconActionItem(i18n.Translate(lang, "btn_manage_groups"), creatorManageGroupsCallback(), iconGroupItem),
		}})
	}

	if target := strings.TrimSpace(webAppURL); target != "" {
		actions = append(actions, ui.ActionGroup{Items: []ui.ActionItem{{
			Kind:      ui.ActionKindWebApp,
			Label:     i18n.Translate(lang, "btn_open_settings_app"),
			Target:    target,
			Style:     ui.StyleSuccess,
			Available: true,
		}}})
	}

	if len(groups) > 0 {
		grace := creatorIconActionItem(i18n.Translate(lang, "btn_grace_period"), creatorGraceOpenCallback(), iconPolicyShield)
		if creator.SubscriptionEndGrace.Enabled() {
			grace.Style = ui.StyleSuccess
		}
		blocklist := creatorIconActionItem(i18n.Translate(lang, "btn_blocklist_sync"), creatorBlocklistToggleCallback(), iconBlocklist)
		if creator.BlocklistSyncEnabled {
			blocklist.Style = ui.StyleSuccess
		}
		actions = append(actions, ui.ActionGroup{Items: []ui.ActionItem{grace, blocklist}})
		if _, link := botEntryLinks(botUsername); link != "" {
			actions = append(actions, ui.ActionGroup{Items: []ui.ActionItem{{
				Kind:      ui.ActionKindCopy,
				Label:     i18n.Translate(lang, btnCopyLink),
				Target:    "https://" + link,
				Available: true,
			}}})
		}
	}

	actions = append(actions, ui.ActionGroup{Items: []ui.ActionItem{
		creatorIconActionItem(i18n.Translate(lang, "btn_refresh"), creatorRefreshCallback(), iconRefresh),
		creatorIconActionItem(i18n.Translate(lang, "btn_reset"), resetOpenCallback(), iconManage),
	}})

	bodySections := []ui.BodySection{{
		Title:    plainTranslatedText(lang, msgCreatorSectionManagedGroups),
		TextHTML: ui.TrustedHTML(managedGroupsBody),
	}}
	if len(groups) == 0 {
		return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
			Rich:           true,
			DetailsAsTable: true,
			Header: ui.HeaderSection{
				NoticeHTML: ui.TrustedHTML(notice),
				Emoji:      "⚠️",
				Title:      i18n.Translate(lang, msgCreatorRegisteredNoGroupTitle),
				BodyHTML:   ui.TrustedHTML(i18n.Translate(lang, msgCreatorRegisteredNoGroupBody)),
			},
			Requirements:   ui.RequirementsSection{Title: plainTranslatedText(lang, "creator_dashboard_setup_status"), Items: requirements},
			Details:        ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: detailItems},
			Body:           bodySections,
			Actions:        actions,
			DisablePreview: true,
		}))
	}

	if finalStepBlock := creatorFinalStepText(lang, botUsername); finalStepBlock != "" {
		managedGroupsBody = joinNonEmptyLines(managedGroupsBody, "", finalStepBlock)
	}
	bodySections[0].TextHTML = ui.TrustedHTML(managedGroupsBody)

	headerEmoji := "✅"
	if status.Auth == core.CreatorAuthReconnectRequired {
		headerEmoji = "⚠️"
	}

	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich:           true,
		DetailsAsTable: true,
		Header: ui.HeaderSection{
			NoticeHTML: ui.TrustedHTML(notice),
			Emoji:      headerEmoji,
			Title:      i18n.Translate(lang, msgCreatorRegisteredTitle),
			BodyHTML:   ui.TrustedHTML(i18n.Translate(lang, msgCreatorRegisteredBody)),
		},
		Requirements:   ui.RequirementsSection{Title: plainTranslatedText(lang, "creator_dashboard_setup_status"), Items: requirements},
		Details:        ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: detailItems},
		Body:           bodySections,
		Actions:        actions,
		DisablePreview: true,
	}))
}

func creatorStatusRequirements(lang string, status core.Status, groups []core.ManagedGroup) []ui.RequirementItem {
	items := make([]ui.RequirementItem, 0, 2)
	if status.Auth == core.CreatorAuthReconnectRequired {
		detail := "<b>" + html.EscapeString(i18n.Translate(lang, valueReconnectRequired)) + "</b>"
		items = append(items, ui.RequirementItem{
			Label:      plainTranslatedText(lang, labelTwitchConnection),
			State:      ui.RequirementStateBlocked,
			DetailHTML: ui.TrustedHTML(joinNonEmptyLines(detail, creatorStatusDetailsText(status, lang))),
		})
	} else {
		items = append(items, ui.RequirementItem{
			Label:      plainTranslatedText(lang, labelTwitchConnection),
			State:      ui.RequirementStateReady,
			DetailHTML: ui.TrustedHTML("<b>" + html.EscapeString(i18n.Translate(lang, valueConnected)) + "</b>"),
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
	actionGroups := make([]ui.ActionGroup, 0, len(groups)+1)
	nameCounts := creatorManagedGroupNameCounts(groups)
	for _, group := range groups {
		actionGroups = append(actionGroups, ui.ActionGroup{
			Items: []ui.ActionItem{creatorGroupedActionItem(creatorManagedGroupButtonLabel(group, nameCounts), creatorGroupPickCallback(group.ChatID))},
		})
	}
	linkBtn := creatorIconActionItem(i18n.Translate(lang, btnLinkGroup), creatorLinkGroupOpenCallback(), iconGroupItem)
	if len(groups) == 0 {
		linkBtn.Style = ui.StylePrimary
	}
	actionGroups = append(actionGroups, ui.ActionGroup{Items: []ui.ActionItem{linkBtn}})

	bodyKey := msgCreatorManageGroupsBody
	if len(groups) == 0 {
		bodyKey = msgCreatorManageGroupsEmpty
	}
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			NoticeHTML: ui.TrustedHTML(notice),
			Emoji:      "🗂️",
			Title:      i18n.Translate(lang, msgCreatorManageGroupsTitle),
			BodyHTML:   ui.TrustedHTML(i18n.Translate(lang, bodyKey)),
		},
		Actions:    actionGroups,
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorMenuCallback()}},
	}))
}

func buildCreatorGroupSettingsView(lang string, creator core.Creator, group core.ManagedGroup, backCallback, notice string) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich:           true,
		DetailsAsTable: true,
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
			{Label: i18n.Translate(lang, labelAdminJoinAlerts) + ":", ValueHTML: ui.EscapeHTML(formatCreatorGroupJoinAlertsState(lang, group.AdminJoinAlertsEnabled()))},
			{Label: i18n.Translate(lang, labelCurrentGrace) + ":", ValueHTML: ui.EscapeHTML(formatGroupGraceValue(lang, group, creator))},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnChangeGroupPolicy), creatorGroupPolicyOpenCallback(group.ChatID), iconPolicyShield)}},
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnChangeGroupLanguage), creatorGroupLanguageOpenCallback(group.ChatID), iconLanguage)}},
			{Items: []ui.ActionItem{creatorGroupMemberTagActionItem(lang, group)}},
			{Items: []ui.ActionItem{creatorGroupJoinAlertsActionItem(lang, group)}},
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnChangeGroupGrace), creatorGroupGraceOpenCallback(group.ChatID), iconPolicyGrace)}},
			{Items: []ui.ActionItem{creatorDangerActionItem(i18n.Translate(lang, btnUnregisterGroup), creatorGroupConfirmCallback(group.ChatID), iconUnlink)}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: backCallback}},
	}))
}

func buildCreatorGroupGracePickerView(lang string, creator core.Creator, group core.ManagedGroup) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji:    "⏳",
			Title:    i18n.Translate(lang, msgCreatorGroupGraceTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorGroupGraceBody)),
		},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{
			{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
			{Label: i18n.Translate(lang, labelCurrentGrace) + ":", ValueHTML: ui.EscapeHTML(formatGroupGraceValue(lang, group, creator))},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(fmt.Sprintf(i18n.Translate(lang, btnGracePeriodInherit), formatCreatorGraceValue(lang, creator.SubscriptionEndGrace)), creatorGroupGraceExecuteCallback(group.ChatID, groupGraceInheritToken)), group.SubscriptionEndGraceOverride == "")}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnGracePeriodOff), creatorGroupGraceExecuteCallback(group.ChatID, string(core.SubscriptionEndGraceOff))), group.SubscriptionEndGraceOverride == core.SubscriptionEndGraceOff)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnGracePeriod24h), creatorGroupGraceExecuteCallback(group.ChatID, string(core.SubscriptionEndGrace24h))), group.SubscriptionEndGraceOverride == core.SubscriptionEndGrace24h)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnGracePeriod48h), creatorGroupGraceExecuteCallback(group.ChatID, string(core.SubscriptionEndGrace48h))), group.SubscriptionEndGraceOverride == core.SubscriptionEndGrace48h)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorCallbackActionItem(i18n.Translate(lang, btnGracePeriod72h), creatorGroupGraceExecuteCallback(group.ChatID, string(core.SubscriptionEndGrace72h))), group.SubscriptionEndGraceOverride == core.SubscriptionEndGrace72h)}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorGroupPickCallback(group.ChatID)}},
	}))
}

const (
	toggleOn  = "on"
	toggleOff = "off"
)

func buildCreatorGroupMemberTagsConfirmView(lang string, group core.ManagedGroup, notice string) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	toggle := toggleOn
	buttonKey := btnMemberTagSyncEnable
	if group.MemberTagSyncEnabled {
		toggle = toggleOff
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
		Rich:           true,
		DetailsAsTable: true,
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
				item := creatorIconActionItem(i18n.Translate(lang, buttonKey), creatorGroupMemberTagsExecuteCallback(group.ChatID, toggle), iconMemberTags)
				item.Disabled = strings.TrimSpace(notice) != ""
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

func isAllowGroupPolicy(policy core.GroupPolicy) bool {
	return policy == "" || policy == core.GroupPolicyObserve || policy == core.GroupPolicyObserveWarn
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
			// Safe transition: one-tap execute directly with no confirmation screen.
			{Items: []ui.ActionItem{markSelectedActionItem(creatorIconActionItem(i18n.Translate(lang, btnGroupPolicyObserve), creatorGroupPolicyExecuteCallback(group.ChatID, core.GroupPolicyObserve), iconPolicyAllow), isAllowGroupPolicy(group.Policy))}},
			// Destructive transitions: open confirmation with affected member count.
			{Items: []ui.ActionItem{markSelectedActionItem(creatorDangerActionItem(i18n.Translate(lang, btnGroupPolicyGrace), creatorGroupPolicyPickCallback(group.ChatID, core.GroupPolicyGraceWeek), iconPolicyGrace), group.Policy == core.GroupPolicyGraceWeek)}},
			{Items: []ui.ActionItem{markSelectedActionItem(creatorDangerActionItem(i18n.Translate(lang, btnGroupPolicyKick), creatorGroupPolicyPickCallback(group.ChatID, core.GroupPolicyKick), iconPolicyShield), group.Policy == core.GroupPolicyKick)}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorGroupPickCallback(group.ChatID)}},
	}))
}

func buildCreatorGroupPolicyConfirmView(lang string, group core.ManagedGroup, selectedPolicy core.GroupPolicy, untrackedCount int) sharedView {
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
			{Label: i18n.Translate(lang, labelAffectedUnverified) + ":", ValueHTML: ui.TrustedHTML(fmt.Sprintf("<b>%d</b>", untrackedCount))},
		}},
		Actions: []ui.ActionGroup{
			{Items: []ui.ActionItem{creatorDangerActionItem(i18n.Translate(lang, btnConfirmGroupPolicy), creatorGroupPolicyExecuteCallback(group.ChatID, selectedPolicy), iconPolicyShield)}},
		},
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: creatorGroupPolicyOpenCallback(group.ChatID)}},
	}))
}

func buildCreatorGroupUnregisterConfirmView(lang string, group core.ManagedGroup, trackedCount int, backCallback string) sharedView {
	groupLabel := singleManagedGroupLabel(group)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Header: ui.HeaderSection{
			Emoji:    "⚠️",
			Title:    i18n.Translate(lang, msgCreatorUnregisterTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgCreatorUnregisterBody)),
		},
		Details: ui.DetailsSection{Title: plainTranslatedText(lang, "creator_dashboard_current_data"), Items: []ui.DetailItem{
			{Label: i18n.Translate(lang, labelGroup) + ":", ValueHTML: ui.EscapeHTML(groupLabel)},
			{Label: i18n.Translate(lang, labelAffectedTracked) + ":", ValueHTML: ui.TrustedHTML(fmt.Sprintf("<b>%d</b>", trackedCount))},
		}},
		Actions: memberRemovalActionGroups(
			i18n.Translate(lang, btnResetKeepMembers),
			i18n.Translate(lang, btnResetKickTrackedMembers),
			creatorGroupExecuteWithActionCallback(group.ChatID, core.CreatorResetKeepMembers),
			creatorGroupExecuteWithActionCallback(group.ChatID, core.CreatorResetKickTrackedMembers),
		),
		Navigation: []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: backCallback}},
	}))
}

func memberRemovalActionGroups(keepLabel, kickLabel, keepTarget, kickTarget string) []ui.ActionGroup {
	return []ui.ActionGroup{
		{Items: []ui.ActionItem{creatorCallbackActionItem(keepLabel, keepTarget)}},
		{Items: []ui.ActionItem{creatorDangerActionItem(kickLabel, kickTarget, iconPolicyShield)}},
	}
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
	return creatorIconActionItem(label, callback, iconGroupItem)
}

func creatorGroupMemberTagActionItem(lang string, group core.ManagedGroup) ui.ActionItem {
	toggle := toggleOn
	if group.MemberTagSyncEnabled {
		toggle = toggleOff
	}
	item := creatorIconActionItem(groupMemberTagButtonText(lang, group.MemberTagSyncEnabled), creatorGroupMemberTagsExecuteCallback(group.ChatID, toggle), iconMemberTags)
	if group.MemberTagSyncEnabled {
		item.Style = ui.StyleSuccess
	}
	return item
}

func creatorGroupJoinAlertsActionItem(lang string, group core.ManagedGroup) ui.ActionItem {
	enabled := group.AdminJoinAlertsEnabled()
	toggle := toggleOn
	labelKey := btnJoinAlertsEnable
	if enabled {
		toggle = toggleOff
		labelKey = btnJoinAlertsDisable
	}
	item := creatorIconActionItem(i18n.Translate(lang, labelKey), creatorGroupJoinAlertsExecuteCallback(group.ChatID, toggle), iconManage)
	if enabled {
		item.Style = ui.StyleSuccess
	}
	return item
}

func formatCreatorGroupPolicyValue(lang string, policy core.GroupPolicy) string {
	switch policy {
	case core.GroupPolicyObserve, core.GroupPolicyObserveWarn:
		return i18n.Translate(lang, btnGroupPolicyObserve)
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

func formatCreatorGroupJoinAlertsState(lang string, enabled bool) string {
	if enabled {
		return i18n.Translate(lang, msgCreatorGroupJoinAlertsState)
	}
	return i18n.Translate(lang, msgCreatorGroupJoinAlertsOffState)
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
