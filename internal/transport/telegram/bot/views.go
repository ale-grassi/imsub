package bot

import (
	"fmt"
	"html"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/client"
	"imsub/internal/transport/telegram/ui"
)

type sharedView struct {
	text string
	opts client.MessageOptions
}

type textSection struct {
	text string
}

func sharedViewFromRendered(rendered ui.RenderedScreen) sharedView {
	return sharedView{text: rendered.Text, opts: rendered.Opts}
}

func sharedScreenViewFromHTML(textHTML ui.HTML, actions []ui.ActionGroup, navigation []ui.NavigationItem, disablePreview bool) sharedView {
	emoji, title, bodyHTML := splitScreenText(string(textHTML))
	screen := ui.Screen{
		Actions:        actions,
		Navigation:     navigation,
		DisablePreview: disablePreview,
	}
	if emoji != "" && title != "" {
		screen.Header = ui.HeaderSection{Emoji: emoji, Title: title, BodyHTML: ui.TrustedHTML(bodyHTML)}
	} else {
		screen.Body = []ui.BodySection{{TextHTML: textHTML}}
	}
	return sharedViewFromRendered(ui.RenderScreen(screen))
}

func buildTextView(lang, key string) sharedView {
	return sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, key)), nil, nil, false)
}

func buildMainMenuTextView(lang, key string) sharedView {
	return sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, key)), viewerMainMenuActionGroups(lang), nil, false)
}

func buildHelpView(lang, key, privacyPolicyURL string) sharedView {
	var actions []ui.ActionGroup
	switch key {
	case msgCmdHelpCreator:
		actions = []ui.ActionGroup{
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnOpenCreatorDashboard), creatorMenuCallback(), iconGroupItem)}},
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, "btn_reset"), resetOpenCallback(), iconManage)}},
		}
	case msgCmdHelpBoth:
		actions = []ui.ActionGroup{
			{Items: []ui.ActionItem{
				creatorIconActionItem(i18n.Translate(lang, btnOpenViewerDashboard), viewerRefreshCallback(), iconRefresh),
				creatorIconActionItem(i18n.Translate(lang, btnOpenCreatorDashboard), creatorMenuCallback(), iconGroupItem),
			}},
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, "btn_reset"), resetOpenCallback(), iconManage)}},
		}
	case msgCmdHelpViewer:
		actions = viewerMainMenuActionGroups(lang)
	default:
		connectBtn := creatorCallbackActionItem(i18n.Translate(lang, btnLinkTwitch), viewerRefreshCallback())
		connectBtn.Style = ui.StylePrimary
		actions = []ui.ActionGroup{
			{Items: []ui.ActionItem{connectBtn}},
			{Items: []ui.ActionItem{creatorIconActionItem(i18n.Translate(lang, btnRegisterCreatorOpen), creatorMenuCallback(), iconGroupItem)}},
		}
	}
	if group, ok := privacyPolicyActionGroup(lang, privacyPolicyURL); ok {
		actions = append(actions, group)
	}
	return sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, key)), actions, nil, false)
}

func buildViewerErrorView(lang string) sharedView {
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(i18n.Translate(lang, msgViewerError)),
		[]ui.ActionGroup{{Items: []ui.ActionItem{{
			Kind:        ui.ActionKindCallback,
			Label:       i18n.Translate(lang, "btn_refresh"),
			Target:      viewerRefreshCallback(),
			IconEmojiID: iconRefresh,
			Available:   true,
		}}}},
		nil,
		false,
	)
}

func buildViewerGodView(lang string, targets core.JoinTargets) sharedView {
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, "viewer_god_html"), renderCreatorNames(targets.ActiveCreatorNames))),
		viewerMainMenuActionGroups(lang),
		nil,
		true,
	)
}

func buildInfoView(lang, privacyPolicyURL string) sharedView {
	actions := []ui.ActionGroup{
		{Items: []ui.ActionItem{
			{
				Kind:        ui.ActionKindCallback,
				Label:       i18n.Translate(lang, btnExportData),
				Target:      resetExportCallback(),
				IconEmojiID: iconExportData,
				Available:   true,
			},
			callbackActionItem(i18n.Translate(lang, btnSendFeedback), reportOpenCallback()),
		}},
	}
	if group, ok := privacyPolicyActionGroup(lang, privacyPolicyURL); ok {
		actions = append(actions, group)
	}
	emoji, title, bodyHTML := splitScreenText(i18n.Translate(lang, msgCmdInfoHTML))
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich: true,
		Header: ui.HeaderSection{
			Emoji:    emoji,
			Title:    title,
			BodyHTML: ui.TrustedHTML(bodyHTML),
		},
		Actions:        actions,
		DisablePreview: true,
	}))
}

func privacyPolicyActionGroup(lang, rawURL string) (ui.ActionGroup, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ui.ActionGroup{}, false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return ui.ActionGroup{}, false
	}
	return ui.ActionGroup{Items: []ui.ActionItem{{
		Kind:      ui.ActionKindURL,
		Label:     i18n.Translate(lang, btnPrivacyPolicy),
		Target:    trimmed,
		Available: true,
	}}}, true
}

func buildCreatorStatusErrorView(lang string) sharedView {
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(i18n.Translate(lang, msgErrLoadStatus)),
		[]ui.ActionGroup{{Items: []ui.ActionItem{
			creatorIconActionItem(i18n.Translate(lang, "btn_refresh"), creatorRefreshCallback(), iconRefresh),
		}}},
		nil,
		false,
	)
}

func buildCreatorLinkErrorView(lang string) sharedView {
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(i18n.Translate(lang, msgErrCreatorLink)),
		[]ui.ActionGroup{{Items: []ui.ActionItem{
			creatorIconActionItem(i18n.Translate(lang, btnTryAgain), creatorRefreshCallback(), iconRefresh),
		}}},
		nil,
		false,
	)
}

const (
	labelAffectedGroups     = "label_affected_groups"
	labelRemovedImmediately = "label_removed_immediately"
	labelGraceBucket        = "label_grace_bucket"

	maxDisplayedAffectedGroups = 5
)

func buildSubscriptionEndView(lang, broadcasterLogin string, groupNames []string) sharedView {
	return buildSubscriptionNoticeView(
		fmt.Sprintf(i18n.Translate(lang, msgSubEndPartial), html.EscapeString(broadcasterLogin)),
		lang,
		broadcasterLogin,
		affectedGroupsDetailItems(lang, groupNames),
	)
}

func buildSubscriptionGraceStartViewAt(lang, broadcasterLogin string, dueAt, now time.Time, groupNames []string) sharedView {
	return buildSubscriptionGraceStartViewWithDetails(lang, broadcasterLogin, dueAt, now, affectedGroupsDetailItems(lang, groupNames))
}

func buildSubscriptionGraceStartViewWithDetails(lang, broadcasterLogin string, dueAt, now time.Time, details []ui.DetailItem) sharedView {
	remainingHours := graceRemainingHours(dueAt, now)
	return buildSubscriptionNoticeView(
		fmt.Sprintf(
			i18n.Translate(lang, msgSubGraceStart),
			html.EscapeString(broadcasterLogin),
			remainingHours,
		),
		lang,
		broadcasterLogin,
		details,
	)
}

func affectedGroupsDetailItems(lang string, groupNames []string) []ui.DetailItem {
	formatted := formatAffectedGroupNames(groupNames)
	if formatted == "" {
		return nil
	}
	return []ui.DetailItem{{
		Label:     i18n.Translate(lang, labelAffectedGroups) + ":",
		ValueHTML: ui.EscapeHTML(formatted),
	}}
}

func buildSubscriptionGraceExpiredView(lang, broadcasterLogin string, groupNames []string) sharedView {
	return buildSubscriptionEndView(lang, broadcasterLogin, groupNames)
}

func buildSubscriptionStartView(lang string, identity core.UserIdentity, broadcasterLogin string, targets core.JoinTargets) sharedView {
	joinActions := viewerJoinActionGroups(targets, lang)
	emoji, title, _ := splitScreenText(i18n.Translate(lang, msgSubStartHeading))
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich:           true,
		DetailsAsTable: true,
		Header: ui.HeaderSection{
			Emoji: emoji,
			Title: title,
		},
		Details: ui.DetailsSection{
			Items: []ui.DetailItem{{
				Label:     i18n.Translate(lang, labelAccount) + ":",
				ValueHTML: ui.TrustedHTML(ui.TwitchProfileHTML(identity.TwitchLogin, identity.TwitchDisplayName)),
			}},
		},
		Body: []ui.BodySection{
			{TextHTML: ui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgSubStartBodyHTML), html.EscapeString(broadcasterLogin)))},
			{TextHTML: ui.TrustedHTML(ui.LinkedStatusDetailsHTML(lang, targets.ActiveCreatorNames, len(joinActions) > 0))},
		},
		Actions:        append(joinActions, viewerMainMenuActionGroups(lang)...),
		DisablePreview: true,
	}))
}

func buildSubscriptionNoticeView(textHTML, lang, broadcasterLogin string, details []ui.DetailItem) sharedView {
	emoji, title, bodyHTML := splitScreenText(textHTML)
	actions := make([]ui.ActionGroup, 0, 2)
	if subGroup := subscribeActionGroup(lang, broadcasterLogin); len(subGroup.Items) > 0 {
		actions = append(actions, subGroup)
	}
	actions = append(actions, ui.ActionGroup{Items: []ui.ActionItem{
		creatorIconActionItem(i18n.Translate(lang, btnOpenViewerDashboard), viewerOpenCallback(), iconRefresh),
	}})
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich:           true,
		DetailsAsTable: true,
		Header: ui.HeaderSection{
			Emoji:    emoji,
			Title:    title,
			BodyHTML: ui.TrustedHTML(bodyHTML),
		},
		Details: ui.DetailsSection{Items: details},
		Actions: actions,
	}))
}

func formatAffectedGroupNames(groupNames []string) string {
	if len(groupNames) == 0 {
		return ""
	}
	seen := make(map[string]struct{}, len(groupNames))
	cleaned := make([]string, 0, len(groupNames))
	for _, name := range groupNames {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		cleaned = append(cleaned, trimmed)
	}
	if len(cleaned) == 0 {
		return ""
	}
	slices.Sort(cleaned)
	if len(cleaned) > maxDisplayedAffectedGroups {
		return fmt.Sprintf("%s +%d", strings.Join(cleaned[:maxDisplayedAffectedGroups], ", "), len(cleaned)-maxDisplayedAffectedGroups)
	}
	return strings.Join(cleaned, ", ")
}

func subscribeActionGroup(lang, broadcasterLogin string) ui.ActionGroup {
	login := strings.TrimSpace(broadcasterLogin)
	if login == "" {
		return ui.ActionGroup{}
	}
	return ui.ActionGroup{Items: []ui.ActionItem{{
		Kind:        ui.ActionKindURL,
		Label:       i18n.Translate(lang, "btn_subscribe"),
		Target:      "https://www.twitch.tv/subs/" + url.PathEscape(login),
		IconEmojiID: iconExternalLink,
		Available:   true,
	}}}
}

func buildGroupBotRemovedOwnerView(lang, groupName string) sharedView {
	linkBtn := creatorIconActionItem(i18n.Translate(lang, btnLinkGroup), creatorLinkGroupOpenCallback(), iconGroupItem)
	linkBtn.Style = ui.StylePrimary
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgGroupBotRemovedOwnerDM), html.EscapeString(groupName))),
		[]ui.ActionGroup{{Items: []ui.ActionItem{linkBtn}}},
		nil,
		true,
	)
}

func joinNonEmptyLines(lines ...string) string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func joinNonEmptySections(sections ...textSection) string {
	out := make([]string, 0, len(sections))
	for _, section := range sections {
		text := strings.TrimSpace(section.text)
		if text == "" {
			continue
		}
		out = append(out, text)
	}
	return strings.Join(out, "\n\n")
}

func renderWarningBlock(title string, warnings []string) string {
	if len(warnings) == 0 {
		return ""
	}
	lines := make([]string, 0, len(warnings)+1)
	lines = append(lines, title)
	lines = append(lines, warnings...)
	return joinNonEmptyLines(lines...)
}

func graceRemainingHours(dueAt, now time.Time) int {
	if dueAt.IsZero() {
		return 0
	}
	remaining := dueAt.UTC().Sub(now.UTC())
	if remaining <= 0 {
		return 0
	}
	return int(math.Ceil(remaining.Hours()))
}

func renderCreatorNames(names []string) string {
	lines := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		lines = append(lines, "• "+html.EscapeString(name))
	}
	if len(lines) == 0 {
		return "• -"
	}
	return strings.Join(lines, "\n")
}

func callbackActionItem(label, callback string) ui.ActionItem {
	return ui.ActionItem{Kind: ui.ActionKindCallback, Label: label, Target: callback, Available: true}
}

func botEntryLinks(botUsername string) (handle string, link string) {
	botUsername = strings.TrimSpace(strings.TrimPrefix(botUsername, "@"))
	if botUsername == "" {
		return "", ""
	}
	return "@" + botUsername, "t.me/" + botUsername
}
