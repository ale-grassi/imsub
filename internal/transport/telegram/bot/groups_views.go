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
	if estimatedMembers > 0 {
		text = joinNonEmptySections(
			textSection{text: text},
			textSection{text: fmt.Sprintf(i18n.Translate(lang, msgGroupPolicyExistingMembers), estimatedMembers)},
		)
	}

	view := sharedScreenViewFromHTML(telegramui.TrustedHTML(text), []telegramui.ActionGroup{
		groupPolicyActionGroup(i18n.Translate(lang, btnGroupPolicyObserve), groupRegisterPolicyCallback(chatID, threadID, core.GroupPolicyObserve), "5253959125838090076", ""),
		groupPolicyActionGroup(i18n.Translate(lang, btnGroupPolicyObserveWarn), groupRegisterPolicyCallback(chatID, threadID, core.GroupPolicyObserveWarn), "5253959125838090076", ""),
		groupPolicyActionGroup(i18n.Translate(lang, btnGroupPolicyKick), groupRegisterPolicyCallback(chatID, threadID, core.GroupPolicyKick), "5258318620722733379", "danger"),
		groupPolicyActionGroup(i18n.Translate(lang, btnGroupPolicyGrace), groupRegisterPolicyCallback(chatID, threadID, core.GroupPolicyGraceWeek), "5258123337149717894", "danger"),
	}, nil, false)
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

func buildGroupPermissionsBlockedView(lang string, replyToMessageID int) sharedView {
	view := sharedScreenViewFromHTML(telegramui.TrustedHTML(i18n.Translate(lang, msgGroupPermissionsBlocked)), nil, nil, false)
	view.opts.ReplyToMessageID = replyToMessageID
	return view
}

func buildGroupCompromisedView(lang, missing string) sharedView {
	return sharedScreenViewFromHTML(telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupCompromised), missing)), nil, nil, false)
}

func buildGroupCompromisedOwnerView(lang, groupName, missing string) sharedView {
	return sharedScreenViewFromHTML(telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupCompromisedOwnerDM), html.EscapeString(groupName), missing)), nil, nil, false)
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

func buildGroupUntrackedJoinWarningView(lang string, memberUserID int64, memberLabel string) sharedView {
	memberLabel = strings.TrimSpace(memberLabel)
	if memberLabel == "" {
		memberLabel = i18n.Translate(lang, msgUserGenericName)
	}
	return sharedScreenViewFromHTML(telegramui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupUntrackedJoinWarning), telegramUserMentionHTML(memberUserID, memberLabel))), nil, nil, false)
}

func telegramUserMentionHTML(userID int64, label string) string {
	return fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, userID, html.EscapeString(label))
}

func buildGroupUnregisterPromptView(lang string, replyToMessageID int, chatID int64) sharedView {
	view := sharedScreenViewFromHTML(telegramui.TrustedHTML(i18n.Translate(lang, msgGroupUnregisterPrompt)), []telegramui.ActionGroup{
		{Items: []telegramui.ActionItem{{
			Kind:      telegramui.ActionKindCallback,
			Label:     i18n.Translate(lang, btnResetKeepMembers),
			Target:    groupUnregisterExecuteCallback(chatID, core.CreatorResetKeepMembers),
			Available: true,
		}}},
		{Items: []telegramui.ActionItem{{
			Kind:        telegramui.ActionKindCallback,
			Label:       i18n.Translate(lang, btnResetKickTrackedMembers),
			Target:      groupUnregisterExecuteCallback(chatID, core.CreatorResetKickTrackedMembers),
			IconEmojiID: "5258318620722733379",
			Style:       telegramui.StyleDanger,
			Available:   true,
		}}},
	}, nil, false)
	view.opts.ReplyToMessageID = replyToMessageID
	return view
}

func buildGroupUnregisteredView(lang string, replyToMessageID int) sharedView {
	view := buildTextView(lang, msgGroupUnregistered)
	view.opts.ReplyToMessageID = replyToMessageID
	return view
}

func formatGroupPolicyLine(lang string, policy core.GroupPolicy) string {
	switch policy {
	case core.GroupPolicyObserve:
		return i18n.Translate(lang, msgGroupPolicyObserveLine)
	case core.GroupPolicyObserveWarn:
		return i18n.Translate(lang, msgGroupPolicyObserveWarnLine)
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
