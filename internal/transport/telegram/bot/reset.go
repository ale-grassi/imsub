package bot

import (
	"context"
	"fmt"
	"html"
	"strings"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/ui"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	tghandler "github.com/mymmrac/telego/telegohandler"
)

const (
	msgErrReset                       = "err_reset"
	msgResetNothingHTML               = "reset_nothing_html"
	msgResetDoneViewerHTML            = "reset_done_viewer_html"
	msgResetDoneCreatorHTML           = "reset_done_creator_html"
	msgResetDoneBothHTML              = "reset_done_both_html"
	msgResetDoneFeedbackHTML          = "reset_done_feedback_html"
	msgResetChooseScopeHTML           = "reset_choose_scope_html"
	msgResetConfirmViewerHTML         = "reset_confirm_viewer_html"
	msgResetConfirmCreatorHTML        = "reset_confirm_creator_html"
	msgResetConfirmBothHTML           = "reset_confirm_both_html"
	msgResetConfirmFeedbackHTML       = "reset_confirm_feedback_html"
	msgResetPartialCleanupWarningHTML = "reset_partial_cleanup_warning_html" //nolint:gosec // i18n key, not a credential
	msgResetActionKeepLine            = "reset_action_keep_line"
	msgResetActionKickLine            = "reset_action_kick_line"
	msgResetCreatorKickTargetsLine    = "reset_creator_kick_targets_line"
	msgResetCreatorKickFailuresLine   = "reset_creator_kick_failures_line"
	btnResetViewerData                = "btn_reset_viewer_data"
	btnResetCreatorData               = "btn_reset_creator_data"
	btnResetAllData                   = "btn_reset_all_data"
	btnResetConfirm                   = "btn_reset_confirm"
	btnResetKeepMembers               = "btn_reset_keep_members"
	btnResetKickTrackedMembers        = "btn_reset_kick_tracked_members"
	btnResetDeleteKeep                = "btn_reset_delete_keep"
	btnResetDeleteKick                = "btn_reset_delete_kick"
)

type resetConfirmView struct{ text string }

// onResetCommand handles /reset by launching the 2-step deletion flow.
func (c *Bot) onResetCommand(ctx *tghandler.Context, message telego.Message) error {
	lang := i18n.NormalizeLanguage(message.From.LanguageCode)
	c.clearPendingReport(ctx, message.From.ID)
	c.renderResetPrompt(ctx, message.From.ID, 0, lang)
	return nil
}

func (c *Bot) handleResetAction(ctx context.Context, telegramUserID int64, editMsgID int, lang string, action callbackAction) callbackFeedback {
	switch action.verb {
	case callbackVerbOpen:
		return callbackNoAckAfterRender(c.renderResetPrompt(ctx, telegramUserID, editMsgID, lang))
	case callbackVerbPick:
		return callbackNoAckAfterRender(c.renderResetConfirm(ctx, telegramUserID, editMsgID, lang, action.scope))
	case callbackVerbBack:
		return callbackNoAckAfterRender(c.handleResetBack(ctx, telegramUserID, editMsgID, lang))
	case callbackVerbMenu:
		return callbackNoAckAfterRender(c.handleResetBackToMenu(ctx, telegramUserID, editMsgID, lang))
	case callbackVerbExecute:
		return callbackNoAckAfterRender(c.executeReset(ctx, telegramUserID, editMsgID, lang, action.scope, action.resetAction))
	case callbackVerbExport:
		return c.exportMyData(ctx, telegramUserID, lang)
	case callbackVerbRefresh, callbackVerbReconnect, callbackVerbVerify, callbackVerbCancel:
		c.log().Warn("unsupported reset callback verb", "telegram_user_id", telegramUserID, "verb", action.verb)
		return noCallbackFeedback()
	default:
		c.log().Warn("unsupported reset callback verb", "telegram_user_id", telegramUserID, "verb", action.verb)
		return noCallbackFeedback()
	}
}

func (c *Bot) renderResetPrompt(ctx context.Context, telegramUserID int64, editMsgID int, lang string) string {
	scopes, err := c.reset.LoadScopes(ctx, telegramUserID)
	if err != nil {
		view := buildResetErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}

	switch {
	case !scopes.HasIdentity && !scopes.HasCreator:
		if c.privacy != nil {
			reportCount, countErr := c.privacy.CountUserFeedbackReports(ctx, telegramUserID)
			if countErr != nil {
				c.log().Warn("count user feedback reports for reset failed", "telegram_user_id", telegramUserID, "error", countErr)
				view := buildResetErrorView(lang)
				c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
				return view.text
			}
			if reportCount > 0 {
				view := buildResetConfirmFeedbackView(lang, reportCount)
				c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
				return ""
			}
		}
		view := buildResetEmptyView(lang, resetMenuNavigation(lang))
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return ""
	case scopes.HasIdentity && !scopes.HasCreator:
		return c.renderResetConfirmWithScopes(ctx, telegramUserID, editMsgID, lang, scopes, resetScopeViewer)
	case !scopes.HasIdentity && scopes.HasCreator:
		return c.renderResetConfirmWithScopes(ctx, telegramUserID, editMsgID, lang, scopes, resetScopeCreator)
	default:
		view := buildResetPromptView(lang, scopes)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return ""
	}
}

func (c *Bot) renderResetConfirm(ctx context.Context, telegramUserID int64, editMsgID int, lang string, scope resetScope) string {
	if scope == resetScopeFeedback {
		if c.privacy == nil {
			emptyView := buildResetEmptyView(lang, resetMenuNavigation(lang))
			c.reply(ctx, telegramUserID, editMsgID, emptyView.text, &emptyView.opts)
			return ""
		}
		reportCount, err := c.privacy.CountUserFeedbackReports(ctx, telegramUserID)
		if err != nil {
			c.log().Warn("count user feedback reports for reset confirm failed", "telegram_user_id", telegramUserID, "error", err)
			view := buildResetErrorView(lang)
			c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
			return view.text
		}
		if reportCount <= 0 {
			emptyView := buildResetEmptyView(lang, resetMenuNavigation(lang))
			c.reply(ctx, telegramUserID, editMsgID, emptyView.text, &emptyView.opts)
			return ""
		}
		view := buildResetConfirmFeedbackView(lang, reportCount)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return ""
	}
	scopes, err := c.reset.LoadScopes(ctx, telegramUserID)
	if err != nil {
		view := buildResetErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}
	return c.renderResetConfirmWithScopes(ctx, telegramUserID, editMsgID, lang, scopes, scope)
}

func (c *Bot) renderResetConfirmWithScopes(ctx context.Context, telegramUserID int64, editMsgID int, lang string, scopes core.ScopeState, scope resetScope) string {
	view := c.buildResetConfirmView(ctx, telegramUserID, lang, scopes, scope)
	if view.text == "" {
		emptyView := buildResetEmptyView(lang, resetMenuNavigation(lang))
		c.reply(ctx, telegramUserID, editMsgID, emptyView.text, &emptyView.opts)
		return ""
	}
	needsCreatorAction := c.scopeNeedsCreatorAction(ctx, telegramUserID, scope, scopes)
	trackedCount := 0
	if needsCreatorAction {
		trackedCount = c.resetCreatorTrackedMemberCount(ctx, telegramUserID)
	}
	replyView := buildResetConfirmReplyView(lang, view, scope, needsCreatorAction, trackedCount)
	c.reply(ctx, telegramUserID, editMsgID, replyView.text, &replyView.opts)
	return ""
}

func (c *Bot) handleResetBack(ctx context.Context, telegramUserID int64, editMsgID int, lang string) string {
	scopes, err := c.reset.LoadScopes(ctx, telegramUserID)
	if err != nil {
		view := buildMainMenuTextView(lang, msgErrReset)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}
	if scopes.HasIdentity && scopes.HasCreator {
		view := buildResetPromptView(lang, scopes)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return ""
	}
	return c.handleResetBackToMenuForScopes(ctx, telegramUserID, editMsgID, lang, scopes)
}

func (c *Bot) handleResetBackToMenu(ctx context.Context, telegramUserID int64, editMsgID int, lang string) string {
	scopes, err := c.reset.LoadScopes(ctx, telegramUserID)
	if err != nil {
		return c.handleViewerStart(ctx, telegramUserID, editMsgID, lang)
	}
	return c.handleResetBackToMenuForScopes(ctx, telegramUserID, editMsgID, lang, scopes)
}

func (c *Bot) handleResetBackToMenuForScopes(ctx context.Context, telegramUserID int64, editMsgID int, lang string, scopes core.ScopeState) string {
	if scopes.HasCreator && !scopes.HasIdentity {
		return c.handleCreatorStart(ctx, telegramUserID, editMsgID, lang)
	}
	return c.handleViewerStart(ctx, telegramUserID, editMsgID, lang)
}

func (c *Bot) executeReset(ctx context.Context, telegramUserID int64, editMsgID int, lang string, scope resetScope, action core.CreatorResetGroupAction) string {
	switch scope {
	case resetScopeViewer:
		return c.handleResetViewerCommand(ctx, telegramUserID, editMsgID, lang)
	case resetScopeCreator:
		if action == "" {
			action = core.CreatorResetKeepMembers
		}
		return c.handleResetCreatorCommand(ctx, telegramUserID, editMsgID, lang, action)
	case resetScopeBoth:
		if action == "" {
			action = core.CreatorResetKeepMembers
		}
		return c.handleResetBothCommand(ctx, telegramUserID, editMsgID, lang, action)
	case resetScopeFeedback:
		return c.handleResetFeedbackCommand(ctx, telegramUserID, editMsgID, lang)
	default:
		c.log().Warn("unsupported reset execute scope", "telegram_user_id", telegramUserID, "scope", scope)
		return ""
	}
}

func (c *Bot) handleResetFeedbackCommand(ctx context.Context, telegramUserID int64, editMsgID int, lang string) string {
	if c.privacy == nil {
		view := buildResetEmptyView(lang, resetMenuNavigation(lang))
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return ""
	}
	deleted, receipt, err := c.privacy.DeleteFeedbackOnly(ctx, telegramUserID)
	if err != nil {
		c.log().Warn("delete feedback-only reset failed", "telegram_user_id", telegramUserID, "error", err)
		view := buildResetErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}
	if deleted == 0 {
		view := buildResetEmptyView(lang, resetMenuNavigation(lang))
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return ""
	}
	view := buildResetFeedbackDoneView(lang, deleted, receipt)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func (c *Bot) handleResetViewerCommand(ctx context.Context, telegramUserID int64, editMsgID int, lang string) string {
	return c.executeResetScope(ctx, telegramUserID, editMsgID, lang, usecase.ResetScopeViewer, "")
}

func (c *Bot) handleResetCreatorCommand(ctx context.Context, telegramUserID int64, editMsgID int, lang string, action core.CreatorResetGroupAction) string {
	return c.executeResetScope(ctx, telegramUserID, editMsgID, lang, usecase.ResetScopeCreator, action)
}

func (c *Bot) handleResetBothCommand(ctx context.Context, telegramUserID int64, editMsgID int, lang string, action core.CreatorResetGroupAction) string {
	return c.executeResetScope(ctx, telegramUserID, editMsgID, lang, usecase.ResetScopeBoth, action)
}

func (c *Bot) executeResetScope(ctx context.Context, telegramUserID int64, editMsgID int, lang string, scope usecase.ResetScope, action core.CreatorResetGroupAction) string {
	res, err := c.reset.Execute(ctx, telegramUserID, scope, action)
	if err != nil {
		view := buildResetErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}
	if res.Empty {
		view := buildResetEmptyView(lang, resetMenuNavigation(lang))
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return ""
	}
	if c.privacy != nil {
		receipt, err := c.privacy.RecordDeletionReceipt(ctx, telegramUserID, res)
		if err != nil {
			c.log().Warn("record deletion receipt failed", "telegram_user_id", telegramUserID, "scope", scope, "error", err)
			res.PartialCleanupFailed = true
		} else {
			res.Receipt = receipt
		}
	}
	if scope == usecase.ResetScopeCreator || scope == usecase.ResetScopeBoth {
		c.syncCreatorMenuButton(ctx, telegramUserID, "", false)
	}
	view := buildResetExecutionView(lang, res)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func resetChooseScopeText(lang string) string {
	return i18n.Translate(lang, msgResetChooseScopeHTML)
}

func (c *Bot) buildResetConfirmView(ctx context.Context, telegramUserID int64, lang string, scopes core.ScopeState, scope resetScope) resetConfirmView {
	var viewerGroups, creatorGroups []string
	switch scope {
	case resetScopeViewer:
		if scopes.HasIdentity {
			viewerGroups = c.resetViewerGroupNames(ctx, telegramUserID)
		}
	case resetScopeCreator:
		if scopes.HasCreator {
			creatorGroups = c.resetCreatorGroupNames(ctx, telegramUserID)
		}
	case resetScopeBoth:
		if scopes.HasIdentity || scopes.HasCreator {
			viewerGroups = c.resetViewerGroupNames(ctx, telegramUserID)
			creatorGroups = c.resetCreatorGroupNames(ctx, telegramUserID)
		}
	case resetScopeFeedback:
		return resetConfirmView{}
	default:
		c.log().Warn("unsupported reset scope", "telegram_user_id", telegramUserID, "scope", scope)
		return resetConfirmView{}
	}
	return resetConfirmViewText(lang, scopes, scope, viewerGroups, creatorGroups)
}

func resetConfirmViewText(lang string, scopes core.ScopeState, scope resetScope, viewerGroups, creatorGroups []string) resetConfirmView {
	switch scope {
	case resetScopeViewer:
		if !scopes.HasIdentity {
			return resetConfirmView{}
		}
		return resetConfirmView{
			text: fmt.Sprintf(
				i18n.Translate(lang, msgResetConfirmViewerHTML),
				twitchProfileHTML(scopes.Identity.TwitchLogin, scopes.Identity.TwitchDisplayName),
				resetGroupSection(lang, i18n.Translate(lang, "reset_subscriber_groups_title"), viewerGroups),
				resetViewerConsequenceLine(lang, len(viewerGroups)),
			),
		}
	case resetScopeCreator:
		if !scopes.HasCreator {
			return resetConfirmView{}
		}
		return resetConfirmView{text: fmt.Sprintf(
			i18n.Translate(lang, msgResetConfirmCreatorHTML),
			twitchProfileHTML(scopes.Creator.TwitchLogin, scopes.Creator.TwitchDisplayName),
			resetGroupSection(lang, i18n.Translate(lang, "reset_managed_groups_title"), creatorGroups),
			resetCreatorConsequenceLine(lang, len(creatorGroups)),
			"",
		)}
	case resetScopeBoth:
		if !scopes.HasIdentity && !scopes.HasCreator {
			return resetConfirmView{}
		}
		viewerName := "-"
		if scopes.HasIdentity {
			viewerName = twitchProfileHTML(scopes.Identity.TwitchLogin, scopes.Identity.TwitchDisplayName)
		}
		creatorName := "-"
		if scopes.HasCreator {
			creatorName = twitchProfileHTML(scopes.Creator.TwitchLogin, scopes.Creator.TwitchDisplayName)
		}
		return resetConfirmView{
			text: fmt.Sprintf(
				i18n.Translate(lang, msgResetConfirmBothHTML),
				viewerName,
				resetGroupSection(lang, i18n.Translate(lang, "reset_subscriber_groups_title"), viewerGroups),
				creatorName,
				resetGroupSection(lang, i18n.Translate(lang, "reset_managed_groups_title"), creatorGroups),
				resetViewerConsequenceLine(lang, len(viewerGroups)),
				resetCreatorConsequenceLine(lang, len(creatorGroups)),
				"",
			),
		}
	case resetScopeFeedback:
		return resetConfirmView{}
	default:
		return resetConfirmView{}
	}
}

func (c *Bot) resetViewerGroupNames(ctx context.Context, telegramUserID int64) []string {
	names, err := c.reset.ViewerGroupNames(ctx, telegramUserID)
	if err != nil {
		c.log().Warn("load viewer group names failed", "telegram_user_id", telegramUserID, "error", err)
		return nil
	}
	return names
}

func (c *Bot) resetCreatorGroupNames(ctx context.Context, telegramUserID int64) []string {
	names, err := c.reset.CreatorGroupNames(ctx, telegramUserID)
	if err != nil {
		c.log().Warn("load creator group names failed", "telegram_user_id", telegramUserID, "error", err)
		return nil
	}
	return names
}

func (c *Bot) resetCreatorGroupCount(ctx context.Context, telegramUserID int64) int {
	groupCount, err := c.reset.CountCreatorGroups(ctx, telegramUserID)
	if err != nil {
		c.log().Warn("count creator groups failed", "telegram_user_id", telegramUserID, "error", err)
		return 0
	}
	return groupCount
}

func (c *Bot) resetCreatorTrackedMemberCount(ctx context.Context, telegramUserID int64) int {
	if c == nil || c.store == nil {
		return 0
	}
	creator, ok, err := c.store.OwnedCreatorForUser(ctx, telegramUserID)
	if err != nil || !ok {
		return 0
	}
	groups, err := c.store.ListManagedGroups(ctx)
	if err != nil {
		return 0
	}
	total := 0
	for _, group := range groups {
		if group.CreatorID != creator.ID {
			continue
		}
		total += c.countTrackedMembers(ctx, group.ChatID)
	}
	return total
}

func buildResetPromptView(lang string, scopes core.ScopeState) sharedView {
	if !scopes.HasIdentity && !scopes.HasCreator {
		return buildResetEmptyView(lang, resetMenuNavigation(lang))
	}
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(resetChooseScopeText(lang)),
		resetPromptActionGroups(lang, scopes),
		resetMenuNavigation(lang),
		false,
	)
}

func buildResetConfirmReplyView(lang string, view resetConfirmView, scope resetScope, needsCreatorAction bool, trackedCount int) sharedView {
	text := strings.TrimRight(view.text, "\n")
	var actions []ui.ActionGroup
	if needsCreatorAction {
		if trackedCount >= 0 {
			text += fmt.Sprintf("\n\n<b>%s:</b> <b>%d</b>", html.EscapeString(i18n.Translate(lang, labelAffectedTracked)), trackedCount)
		}
		actions = memberRemovalActionGroups(
			i18n.Translate(lang, btnResetDeleteKeep),
			i18n.Translate(lang, btnResetDeleteKick),
			resetExecuteWithActionCallback(scope, core.CreatorResetKeepMembers),
			resetExecuteWithActionCallback(scope, core.CreatorResetKickTrackedMembers),
		)
	} else {
		actions = []ui.ActionGroup{{
			Items: []ui.ActionItem{{
				Kind:        ui.ActionKindCallback,
				Label:       i18n.Translate(lang, btnResetConfirm),
				Target:      resetExecuteCallback(scope),
				IconEmojiID: iconDeleteTrash,
				Style:       ui.StyleDanger,
				Available:   true,
			}},
		}}
	}
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(text),
		actions,
		[]ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: resetBackCallback()}},
		false,
	)
}

func buildResetErrorView(lang string) sharedView {
	return sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, msgErrReset)), viewerMainMenuActionGroups(lang), nil, false)
}

func buildResetEmptyView(lang string, navigation []ui.NavigationItem) sharedView {
	return sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, msgResetNothingHTML)), nil, navigation, false)
}

func buildResetExecutionView(lang string, res usecase.ResetResult) sharedView {
	return sharedScreenViewFromHTML(ui.TrustedHTML(renderResetExecutionResult(lang, res)), nil, nil, false)
}

func buildResetConfirmFeedbackView(lang string, reportCount int) sharedView {
	text := fmt.Sprintf(i18n.Translate(lang, msgResetConfirmFeedbackHTML), reportCount)
	actions := []ui.ActionGroup{{
		Items: []ui.ActionItem{{
			Kind:        ui.ActionKindCallback,
			Label:       i18n.Translate(lang, btnResetConfirm),
			Target:      resetExecuteCallback(resetScopeFeedback),
			IconEmojiID: iconDeleteTrash,
			Style:       ui.StyleDanger,
			Available:   true,
		}},
	}}
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(text),
		actions,
		resetMenuNavigation(lang),
		false,
	)
}

func buildResetFeedbackDoneView(lang string, deletedCount int, receipt core.PrivacyReceipt) sharedView {
	text := fmt.Sprintf(i18n.Translate(lang, msgResetDoneFeedbackHTML), deletedCount)
	if receipt.ID != "" {
		text += "\n\n" + html.EscapeString(i18n.Translate(lang, labelReceiptID)) + ": <code>" + html.EscapeString(receipt.ID) + "</code>"
	}
	return sharedScreenViewFromHTML(ui.TrustedHTML(text), nil, nil, false)
}

func resetPromptActionGroups(lang string, scopes core.ScopeState) []ui.ActionGroup {
	groups := make([]ui.ActionGroup, 0, 3)
	switch {
	case scopes.HasIdentity && scopes.HasCreator:
		groups = append(groups,
			resetDeleteActionGroup(i18n.Translate(lang, btnResetViewerData)+": "+twitchAccountLabel(scopes.Identity.TwitchLogin, scopes.Identity.TwitchDisplayName), resetPickCallback(resetScopeViewer)),
			resetDeleteActionGroup(i18n.Translate(lang, btnResetCreatorData)+": "+twitchAccountLabel(scopes.Creator.TwitchLogin, scopes.Creator.TwitchDisplayName), resetPickCallback(resetScopeCreator)),
			resetDeleteActionGroup(i18n.Translate(lang, btnResetAllData), resetPickCallback(resetScopeBoth)),
		)
	case scopes.HasIdentity:
		groups = append(groups, resetDeleteActionGroup(i18n.Translate(lang, btnResetViewerData)+": "+twitchAccountLabel(scopes.Identity.TwitchLogin, scopes.Identity.TwitchDisplayName), resetPickCallback(resetScopeViewer)))
	case scopes.HasCreator:
		groups = append(groups, resetDeleteActionGroup(i18n.Translate(lang, btnResetCreatorData)+": "+twitchAccountLabel(scopes.Creator.TwitchLogin, scopes.Creator.TwitchDisplayName), resetPickCallback(resetScopeCreator)))
	}
	return groups
}

func resetDeleteActionGroup(label, target string) ui.ActionGroup {
	return ui.ActionGroup{Items: []ui.ActionItem{{
		Kind:        ui.ActionKindCallback,
		Label:       label,
		Target:      target,
		IconEmojiID: iconDeleteTrash,
		Style:       ui.StyleDanger,
		Available:   true,
	}}}
}

func resetMenuNavigation(lang string) []ui.NavigationItem {
	return []ui.NavigationItem{{Label: i18n.Translate(lang, btnBack), Target: resetMenuCallback()}}
}

func (c *Bot) scopeNeedsCreatorAction(ctx context.Context, telegramUserID int64, scope resetScope, scopes core.ScopeState) bool {
	if scope != resetScopeCreator && scope != resetScopeBoth {
		return false
	}
	if !scopes.HasCreator {
		return false
	}
	return c.resetCreatorGroupCount(ctx, telegramUserID) > 0
}

func renderResetExecutionResult(lang string, res usecase.ResetResult) string {
	suffix := ""
	if res.PartialCleanupFailed {
		suffix += "\n\n" + i18n.Translate(lang, msgResetPartialCleanupWarningHTML)
	}
	if res.Receipt.ID != "" {
		suffix += "\n\n" + html.EscapeString(i18n.Translate(lang, labelReceiptID)) + ": <code>" + html.EscapeString(res.Receipt.ID) + "</code>"
	}
	switch res.Scope {
	case usecase.ResetScopeViewer:
		return fmt.Sprintf(i18n.Translate(lang, msgResetDoneViewerHTML), twitchProfileHTML(res.ViewerLogin, res.ViewerDisplayName), renderResetViewerGroups(lang, res.GroupNames)) + suffix
	case usecase.ResetScopeCreator:
		return fmt.Sprintf(
			i18n.Translate(lang, msgResetDoneCreatorHTML),
			twitchProfileHTML(res.CreatorLogin, res.CreatorDisplayName),
			renderResetViewerGroups(lang, res.CreatorCleanup.GroupNames),
			renderResetCreatorCleanupResult(lang, res.CreatorCleanup),
		) + suffix
	case usecase.ResetScopeBoth:
		viewerName := "-"
		if res.ViewerLogin != "" {
			viewerName = twitchProfileHTML(res.ViewerLogin, res.ViewerDisplayName)
		}
		return fmt.Sprintf(
			i18n.Translate(lang, msgResetDoneBothHTML),
			viewerName,
			renderResetViewerGroups(lang, res.GroupNames),
			twitchProfileHTML(res.CreatorLogin, res.CreatorDisplayName),
			renderResetViewerGroups(lang, res.CreatorCleanup.GroupNames),
			renderResetCreatorCleanupResult(lang, res.CreatorCleanup),
		) + suffix
	default:
		return i18n.Translate(lang, msgErrReset)
	}
}

func twitchProfileHTML(login, displayName string) string {
	return ui.TwitchProfileHTML(login, displayName)
}

func twitchAccountLabel(login, displayName string) string {
	name := strings.TrimSpace(displayName)
	if name != "" {
		return name
	}
	return strings.TrimSpace(login)
}

func renderResetCreatorCleanupResult(lang string, cleanup core.CreatorGroupCleanupSummary) string {
	lines := []string{}
	if cleanup.Action == core.CreatorResetKickTrackedMembers {
		if cleanup.QueueFailed {
			lines = append(lines, i18n.Translate(lang, "reset_creator_cleanup_queue_failed"))
		} else if cleanup.Queued || cleanup.TargetedMembershipCount > 0 {
			lines = append(lines, i18n.Translate(lang, msgResetCreatorKickTargetsLine))
		}
	} else {
		lines = append(lines, i18n.Translate(lang, msgResetActionKeepLine))
	}
	return strings.Join(compactNonEmpty(lines), "\n")
}

func compactNonEmpty(lines []string) []string {
	out := lines[:0]
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}

func renderResetViewerGroups(lang string, names []string) string {
	if len(names) == 0 {
		return i18n.Translate(lang, "reset_no_groups_line")
	}
	items := make([]string, 0, len(names))
	for _, name := range names {
		items = append(items, "• "+html.EscapeString(name))
	}
	return strings.Join(items, "\n")
}

func resetViewerConsequenceLine(lang string, groupCount int) string {
	if groupCount == 0 {
		return "\n" + i18n.Translate(lang, "reset_viewer_no_groups_line")
	}
	return "\n" + i18n.Translate(lang, "reset_viewer_remove_groups_line")
}

func resetCreatorConsequenceLine(lang string, groupCount int) string {
	if groupCount == 0 {
		return "\n" + i18n.Translate(lang, "reset_creator_no_groups_line")
	}
	return "\n" + strings.Join([]string{
		i18n.Translate(lang, "reset_creator_stop_checks_line"),
		i18n.Translate(lang, "reset_creator_stop_control_line"),
	}, "\n")
}

func resetGroupSection(lang, title string, names []string) string {
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("\n<b>%s:</b>\n%s", title, renderResetViewerGroups(lang, names))
}
