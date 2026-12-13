package bot

import (
	"fmt"
	"html"
	"strings"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/client"
	telegramui "imsub/internal/transport/telegram/ui"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
)

func buildGroupReplyView(lang, key string, replyToMessageID int) sharedView {
	view := buildTextView(lang, key)
	view.opts = client.MessageOptions{ReplyToMessageID: replyToMessageID}
	return view
}

func buildGroupRegistrationPolicyPromptView(lang string, replyToMessageID int, chatID int64, threadID int, estimatedMembers int) sharedView {
	text := i18n.Translate(lang, msgGroupPolicyPrompt)
	var quotes []telegramui.ExpandableQuote
	if estimatedMembers > 0 {
		text = joinNonEmptySections(
			textSection{text: text},
			textSection{text: fmt.Sprintf(i18n.Translate(lang, msgGroupPolicyExistingTitle), estimatedMembers)},
		)
		quotes = []telegramui.ExpandableQuote{{Text: i18n.Translate(lang, msgGroupPolicyExistingDetail)}}
	}

	emoji, title, body := splitScreenText(text)
	view := sharedViewFromRendered(telegramui.RenderScreen(telegramui.Screen{
		Rich:   true,
		Header: telegramui.HeaderSection{Emoji: emoji, Title: title, BodyHTML: telegramui.TrustedHTML(body)},
		Quotes: quotes,
		Actions: []telegramui.ActionGroup{
			groupPolicyActionGroup(i18n.Translate(lang, btnGroupPolicyObserve), groupRegisterPolicyCallback(chatID, threadID, core.GroupPolicyObserve), iconPolicyAllow, ""),
			groupPolicyActionGroup(i18n.Translate(lang, btnGroupPolicyGrace), groupRegisterPolicyCallback(chatID, threadID, core.GroupPolicyGraceWeek), iconPolicyGrace, telegramui.StyleDanger),
			groupPolicyActionGroup(i18n.Translate(lang, btnGroupPolicyKick), groupRegisterPolicyCallback(chatID, threadID, core.GroupPolicyKick), iconPolicyShield, telegramui.StyleDanger),
		},
	}))
	view.opts.ReplyToMessageID = replyToMessageID
	return view
}

func groupPolicyActionGroup(label, target, icon, style string) telegramui.ActionGroup {
	return telegramui.ActionGroup{Items: []telegramui.ActionItem{{
		Kind:        telegramui.ActionKindCallback,
		Label:       label,
		Target:      target,
		IconEmojiID: icon,
		Style:       style,
		Available:   true,
	}}}
}

func buildGroupSettingWarningsView(lang string, replyToMessageID int, issues []string) sharedView {
	view := sharedScreenViewFromHTML(telegramui.TrustedHTML(formatGroupSettingWarnings(lang, issues)), nil, nil, false)
	view.opts.ReplyToMessageID = replyToMessageID
	return view
}

func buildGroupSetupPermissionsView(lang string) sharedView {
	return sharedScreenViewFromHTML(telegramui.TrustedHTML(i18n.Translate(lang, msgGroupSetupPermissions)), nil, nil, false)
}

func buildGroupPermissionsBlockedView(lang string, replyToMessageID int, issues []string) sharedView {
	issuesText := strings.Join(issues, "\n")
	if strings.TrimSpace(issuesText) == "" {
		issuesText = strings.Join([]string{
			i18n.Translate(lang, msgGroupWarnBotNotAdmin),
			i18n.Translate(lang, msgGroupWarnBotNoInvite),
			i18n.Translate(lang, msgGroupWarnBotNoRestrict),
		}, "\n")
	}
	view := sharedScreenViewFromHTML(
		telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupPermissionsBlocked), issuesText)),
		nil,
		nil,
		false,
	)
	view.opts.ReplyToMessageID = replyToMessageID
	return view
}

func buildGroupCompromisedView(lang, missing string) sharedView {
	return sharedScreenViewFromHTML(telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupCompromised), missing)), nil, nil, false)
}

func buildGroupCompromisedOwnerView(lang string, chatID int64, groupName, missing, webAppURL string) sharedView {
	var actions []telegramui.ActionGroup
	if chatID != 0 {
		openSettingsBtn := creatorIconActionItem(i18n.Translate(lang, btnOpenGroupSettings), creatorGroupPickCallback(chatID), iconManage)
		openSettingsBtn.Style = telegramui.StylePrimary
		actions = append(actions, telegramui.ActionGroup{Items: []telegramui.ActionItem{openSettingsBtn}})
		if target := strings.TrimSpace(webAppURL); target != "" {
			actions = append(actions, telegramui.ActionGroup{Items: []telegramui.ActionItem{{
				Kind:      telegramui.ActionKindWebApp,
				Label:     i18n.Translate(lang, "btn_open_settings_app"),
				Target:    fmt.Sprintf("%s/?group=%d", strings.TrimRight(target, "/"), chatID),
				Style:     telegramui.StyleSuccess,
				Available: true,
			}}})
		}
	}
	return sharedScreenViewFromHTML(
		telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupCompromisedOwnerDM), html.EscapeString(groupName), missing)),
		actions,
		nil,
		true,
	)
}

func formatMissingRequiredPermissions(lang string, caps membershipCapabilitySnapshot) string {
	missing := caps.missingRequiredPermissions()
	lines := make([]string, 0, len(missing))
	for _, item := range missing {
		switch item {
		case "admin":
			lines = append(lines, "• "+permissionShortLabel(lang, msgGroupWarnBotNotAdmin))
		case "invite":
			lines = append(lines, "• "+permissionShortLabel(lang, msgGroupWarnBotNoInvite))
		case "restrict":
			lines = append(lines, "• "+permissionShortLabel(lang, msgGroupWarnBotNoRestrict))
		}
	}
	return strings.Join(lines, "\n")
}

func permissionShortLabel(lang, key string) string {
	text := i18n.Translate(lang, key)
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "• ")
	text = strings.TrimPrefix(text, "•")
	return text
}

func verifyDeepLinkTarget(botUsername string, chatID int64, verifyToken string) string {
	_, link := botEntryLinks(botUsername)
	if link == "" {
		return ""
	}
	if chatID != 0 && strings.TrimSpace(verifyToken) != "" {
		return fmt.Sprintf("https://%s?start=verify_%d_%s", link, chatID, verifyToken)
	}
	return "https://" + link + "?start=verify"
}

func buildGroupJoinNoticeUserView(lang string, chatID int64, policy core.GroupPolicy, botUsername, verifyToken string) sharedView {
	key := msgGroupJoinNoticeUserAllow
	if policy == core.GroupPolicyGraceWeek {
		key = msgGroupJoinNoticeUserGrace
	}
	var actions []telegramui.ActionGroup
	if target := verifyDeepLinkTarget(botUsername, chatID, verifyToken); target != "" {
		actions = []telegramui.ActionGroup{{Items: []telegramui.ActionItem{{
			Kind:        telegramui.ActionKindURL,
			Label:       i18n.Translate(lang, btnVerifySubscription),
			Target:      target,
			IconEmojiID: iconExternalLink,
			Style:       telegramui.StylePrimary,
			Available:   true,
		}}}}
	}
	return sharedScreenViewFromHTML(telegramui.TrustedHTML(i18n.Translate(lang, key)), actions, nil, true)
}

func buildGroupJoinNoticeUserKickDMView(lang string, chatID int64, groupName, botUsername, verifyToken string) sharedView {
	groupName = strings.TrimSpace(groupName)
	if groupName == "" {
		groupName = "-"
	}
	var actions []telegramui.ActionGroup
	if target := verifyDeepLinkTarget(botUsername, chatID, verifyToken); target != "" {
		actions = []telegramui.ActionGroup{{Items: []telegramui.ActionItem{{
			Kind:        telegramui.ActionKindURL,
			Label:       i18n.Translate(lang, btnVerifySubscription),
			Target:      target,
			IconEmojiID: iconExternalLink,
			Style:       telegramui.StylePrimary,
			Available:   true,
		}}}}
	}
	return sharedScreenViewFromHTML(telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupJoinNoticeUserKickDM), html.EscapeString(groupName))), actions, nil, true)
}

func buildGroupJoinNoticeAdminView(lang string, policy core.GroupPolicy, memberUserID int64, memberLabel string) sharedView {
	memberLabel = strings.TrimSpace(memberLabel)
	if memberLabel == "" {
		memberLabel = i18n.Translate(lang, msgUserGenericName)
	}
	key := msgGroupUntrackedJoinWarning
	switch policy {
	case core.GroupPolicyGraceWeek:
		key = msgGroupJoinNoticeAdminGrace
	case core.GroupPolicyKick:
		key = msgGroupJoinNoticeAdminKick
	case core.GroupPolicyObserve, core.GroupPolicyObserveWarn:
		key = msgGroupUntrackedJoinWarning
	}
	return sharedScreenViewFromHTML(telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, key), telegramUserMentionHTML(memberUserID, memberLabel))), nil, nil, true)
}

func telegramUserMentionHTML(userID int64, label string) string {
	return fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, userID, html.EscapeString(label))
}

func buildGroupUnlinkDMPromptView(lang string, replyToMessageID int, chatID int64, groupName, botUsername string) sharedView {
	groupName = strings.TrimSpace(groupName)
	if groupName == "" {
		groupName = "-"
	}
	var actions []telegramui.ActionGroup
	if _, link := botEntryLinks(botUsername); link != "" {
		actions = []telegramui.ActionGroup{{Items: []telegramui.ActionItem{{
			Kind:        telegramui.ActionKindURL,
			Label:       i18n.Translate(lang, btnOpenUnlinkDM),
			Target:      fmt.Sprintf("https://%s?start=unlink_%d", link, chatID),
			IconEmojiID: iconUnlink,
			Style:       telegramui.StyleDanger,
			Available:   true,
		}}}}
	}
	view := sharedScreenViewFromHTML(
		telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupUnlinkDMPrompt), html.EscapeString(groupName))),
		actions,
		nil,
		true,
	)
	view.opts.ReplyToMessageID = replyToMessageID
	return view
}

func formatGroupPolicyLine(lang string, policy core.GroupPolicy) string {
	switch policy {
	case core.GroupPolicyObserve, core.GroupPolicyObserveWarn:
		return i18n.Translate(lang, msgGroupPolicyObserveLine)
	case core.GroupPolicyKick:
		return i18n.Translate(lang, msgGroupPolicyKickLine)
	case core.GroupPolicyGraceWeek:
		return i18n.Translate(lang, msgGroupPolicyGraceLine)
	default:
		return i18n.Translate(lang, msgGroupPolicyObserveLine)
	}
}

func groupMessageThreadID(msg telego.Message) int {
	if msg.IsTopicMessage && msg.MessageThreadID > 0 {
		return msg.MessageThreadID
	}
	return 0
}

type groupRegistrationView struct {
	text             string
	opts             client.MessageOptions
	dispatchFollowUp bool
}

func buildGroupRegistrationView(lang string, replyToMessageID int, botUsername string, regRes usecase.RegisterGroupResult) (groupRegistrationView, bool) {
	view := groupRegistrationView{opts: client.MessageOptions{ReplyToMessageID: replyToMessageID}}
	policyLine := formatGroupPolicyLine(lang, regRes.ExistingGroup.Policy)

	switch regRes.Outcome {
	case usecase.RegisterGroupOutcomeNotCreator:
		shared := buildGroupReplyView(lang, msgGroupNotCreator, replyToMessageID)
		view.text = shared.text
		view.opts = shared.opts
	case usecase.RegisterGroupOutcomeTakenByOther:
		return groupRegistrationView{}, false
	case usecase.RegisterGroupOutcomeAlreadyLinked:
		return groupRegistrationView{}, false
	case usecase.RegisterGroupOutcomeRegistered:
		handle, link := botEntryLinks(botUsername)
		linksLine := ""
		if handle != "" && link != "" {
			linksLine = fmt.Sprintf(i18n.Translate(lang, msgGroupRegisteredLinks), html.EscapeString(handle), html.EscapeString(link))
		}
		text := joinNonEmptySections(
			textSection{text: i18n.Translate(lang, msgGroupRegistered)},
			textSection{text: linksLine},
			textSection{text: policyLine},
		)
		var actions []telegramui.ActionGroup
		if link != "" {
			actions = []telegramui.ActionGroup{{Items: []telegramui.ActionItem{{
				Kind:      telegramui.ActionKindCopy,
				Label:     i18n.Translate(lang, btnCopyLink),
				Target:    "https://" + link,
				Available: true,
			}}}}
		}
		shared := sharedScreenViewFromHTML(telegramui.TrustedHTML(text), actions, nil, false)
		view.text = shared.text
		view.opts = shared.opts
		view.opts.ReplyToMessageID = replyToMessageID
		view.dispatchFollowUp = true
	default:
		return groupRegistrationView{}, false
	}

	return view, true
}
