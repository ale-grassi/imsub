package bot

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/client"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	tghandler "github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

const requestChatLinkGroupID int32 = 1

func (c *Bot) handleCreatorLinkGroupPrompt(ctx context.Context, telegramUserID int64, editMsgID int, lang string) string {
	_, ok, err := c.creatorStatus.LoadOwnedCreator(ctx, telegramUserID)
	if err != nil {
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}
	if !ok {
		return c.replyCreatorOAuthPrompt(ctx, telegramUserID, editMsgID, lang, false)
	}
	view := buildCreatorLinkGroupPromptView(lang)
	c.sendMsg(ctx, telegramUserID, view.text, &view.opts)
	return ""
}

func (c *Bot) onCreatorChatShared(ctx *tghandler.Context, msg telego.Message) error {
	if msg.From == nil || msg.ChatShared == nil {
		return nil
	}
	if msg.ChatShared.RequestID != int(requestChatLinkGroupID) || msg.ChatShared.ChatID == 0 {
		return nil
	}
	lang := i18n.NormalizeLanguage(msg.From.LanguageCode)
	userID := msg.From.ID
	chatID := msg.ChatShared.ChatID
	groupTitle := strings.TrimSpace(msg.ChatShared.Title)

	// Dismiss the one-time RequestChat reply keyboard immediately and delete
	// this transient status message once the real DM follow-up has been sent.
	checkingMsgID := c.sendMsg(ctx, userID, i18n.Translate(lang, msgGroupCheckingSettings), &client.MessageOptions{
		ReplyMarkup: &telego.ReplyKeyboardRemove{RemoveKeyboard: true},
	})
	if checkingMsgID != 0 {
		defer c.deleteMessage(ctx, userID, checkingMsgID)
	}

	c.checkAndPromptCreatorLinkGroup(ctx, userID, 0, lang, chatID, groupTitle)
	return nil
}

func (c *Bot) retryCreatorLinkGroup(ctx context.Context, userID int64, editMsgID int, lang string, chatID int64) string {
	c.checkAndPromptCreatorLinkGroup(ctx, userID, editMsgID, lang, chatID, "")
	return ""
}

func (c *Bot) checkAndPromptCreatorLinkGroup(ctx context.Context, userID int64, editMsgID int, lang string, chatID int64, groupTitle string) {
	creator, ok, err := c.creatorStatus.LoadOwnedCreator(ctx, userID)
	if err != nil {
		c.log().Warn("LoadOwnedCreator for chat_shared failed", "telegram_user_id", userID, "chat_id", chatID, "error", err)
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	if !ok {
		c.replyCreatorOAuthPrompt(ctx, userID, editMsgID, lang, false)
		return
	}
	lookedUpTitle, chatType, chatFound := c.lookupGroupChat(ctx, chatID)
	if !chatFound || !isLinkableGroupChatType(chatType) {
		view := buildTextView(lang, msgGroupNotGroup)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	if groupTitle == "" {
		groupTitle = lookedUpTitle
	}
	if !c.userCanRegisterGroup(ctx, userID, chatID) {
		view := buildTextView(lang, msgGroupNotAdmin)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	existing, managed, managedErr := c.store.ManagedGroupByChatID(ctx, chatID)
	if managedErr != nil {
		c.log().Warn("ManagedGroupByChatID for chat_shared failed", "telegram_user_id", userID, "chat_id", chatID, "error", managedErr)
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	if managed {
		if existing.CreatorID == creator.ID {
			c.replyCreatorGroupSettings(ctx, userID, editMsgID, lang, chatID, i18n.Translate(lang, msgCbGroupAlreadyLinked))
			return
		}
		view := buildTextView(lang, msgCbGroupTakenByOther)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	if issues := c.evaluateBotGroupCapabilities(ctx, chatID).issues(lang); len(issues) > 0 {
		view := buildCreatorGroupPermissionsBlockedView(lang, chatID, groupTitle, issues)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	estimatedMembers := c.estimateExistingNonAdminMembers(ctx, chatID)
	view := buildCreatorLinkGroupPolicyPickerView(lang, chatID, groupTitle, estimatedMembers)
	c.reply(ctx, userID, editMsgID, view.text, &view.opts)
}

func (c *Bot) executeCreatorLinkGroup(ctx context.Context, userID int64, editMsgID int, lang string, groupChatID int64, policy core.GroupPolicy) callbackFeedback {
	if c.groupRegistration == nil || policy == "" {
		return noCallbackFeedback()
	}
	groupTitle, chatType, chatFound := c.lookupGroupChat(ctx, groupChatID)
	if !chatFound || !isLinkableGroupChatType(chatType) {
		return callbackAlert(i18n.Translate(lang, msgGroupNotGroup))
	}
	if !c.userCanRegisterGroup(ctx, userID, groupChatID) {
		return callbackAlert(i18n.Translate(lang, msgGroupNotAdmin))
	}
	if issues := c.evaluateBotGroupCapabilities(ctx, groupChatID).issues(lang); len(issues) > 0 {
		view := buildCreatorGroupPermissionsBlockedView(lang, groupChatID, groupTitle, issues)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return noCallbackFeedback()
	}
	regRes, err := c.groupRegistration.RegisterGroup(ctx, userID, groupChatID, groupTitle, lang, policy, 0)
	if err != nil {
		c.log().Warn("RegisterGroup from DM chat_shared failed", "chat_id", groupChatID, "owner_telegram_id", userID, "policy", policy, "error", err)
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return noCallbackFeedback()
	}
	switch regRes.Outcome {
	case usecase.RegisterGroupOutcomeAlreadyLinked:
		c.replyCreatorGroupSettings(ctx, userID, editMsgID, lang, groupChatID, "")
		return callbackAck(i18n.Translate(lang, msgCbGroupAlreadyLinked))
	case usecase.RegisterGroupOutcomeTakenByOther:
		return callbackAlert(i18n.Translate(lang, msgCbGroupTakenByOther))
	case usecase.RegisterGroupOutcomeNotCreator:
		c.replyCreatorOAuthPrompt(ctx, userID, editMsgID, lang, false)
		return noCallbackFeedback()
	case usecase.RegisterGroupOutcomeRegistered:
		c.dispatchGroupRegistrationFollowUp(ctx, lang, regRes)
		groupLabel := singleManagedGroupLabel(regRes.ExistingGroup)
		notice := fmt.Sprintf(
			i18n.Translate(lang, msgCreatorGroupLinkedDMNotice),
			html.EscapeString(groupLabel),
			html.EscapeString(formatCreatorGroupPolicyValue(lang, regRes.ExistingGroup.Policy)),
		)
		c.replyCreatorGroupSettings(ctx, userID, editMsgID, lang, groupChatID, notice)
		return callbackAck(i18n.Translate(lang, msgCbGroupRegistered))
	default:
		return noCallbackFeedback()
	}
}

func isLinkableGroupChatType(chatType string) bool {
	return chatType == telego.ChatTypeGroup || chatType == telego.ChatTypeSupergroup
}

func (c *Bot) lookupGroupChat(ctx context.Context, chatID int64) (title, chatType string, ok bool) {
	if c.tg == nil {
		return "", "", false
	}
	if c.tgLimiter != nil {
		if err := c.tgLimiter.Wait(ctx, chatID); err != nil {
			return "", "", false
		}
	}
	chat, err := c.tg.GetChat(ctx, &telego.GetChatParams{ChatID: telegoutil.ID(chatID)})
	if err != nil || chat == nil {
		return "", "", false
	}
	return strings.TrimSpace(chat.Title), chat.Type, true
}

func (c *Bot) replyCreatorManagedGroups(ctx context.Context, telegramUserID int64, editMsgID int, lang, notice string) string {
	res, ok := c.loadCreatorStatusResult(ctx, telegramUserID, lang, editMsgID)
	if !ok {
		return ""
	}
	view := buildCreatorManagedGroupsView(lang, res.Groups, notice)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func (c *Bot) replyCreatorGroupSettings(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64, notice string) string {
	res, ok := c.loadCreatorStatusResult(ctx, telegramUserID, lang, editMsgID)
	if !ok {
		return ""
	}
	return c.replyCreatorGroupSettingsForResult(ctx, telegramUserID, editMsgID, lang, res, groupChatID, notice)
}

func (c *Bot) replyCreatorGroupSettingsForResult(
	ctx context.Context,
	telegramUserID int64,
	editMsgID int,
	lang string,
	res usecase.CreatorStatusResult,
	groupChatID int64,
	notice string,
) string {
	group, found := findCreatorManagedGroup(res.Groups, groupChatID)
	if !found {
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	}

	view := buildCreatorGroupSettingsView(lang, res.Creator, group, creatorGroupBackCallback(), notice)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func (c *Bot) replyCreatorGroupPolicyPicker(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64) string {
	res, ok := c.loadCreatorStatusResult(ctx, telegramUserID, lang, editMsgID)
	if !ok {
		return ""
	}
	group, found := findCreatorManagedGroup(res.Groups, groupChatID)
	if !found {
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	}
	view := buildCreatorGroupPolicyPickerView(lang, group)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func (c *Bot) replyCreatorGroupPolicyConfirm(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64, policy core.GroupPolicy) string {
	res, ok := c.loadCreatorStatusResult(ctx, telegramUserID, lang, editMsgID)
	if !ok {
		return ""
	}
	group, found := findCreatorManagedGroup(res.Groups, groupChatID)
	if !found {
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	}
	untrackedCount := c.countUntrackedMembers(ctx, group.ChatID)
	view := buildCreatorGroupPolicyConfirmView(lang, group, policy, untrackedCount)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func (c *Bot) replyCreatorGroupLanguagePicker(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64) string {
	res, ok := c.loadCreatorStatusResult(ctx, telegramUserID, lang, editMsgID)
	if !ok {
		return ""
	}
	group, found := findCreatorManagedGroup(res.Groups, groupChatID)
	if !found {
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	}
	view := buildCreatorGroupLanguagePickerView(lang, group)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func (c *Bot) replyCreatorGroupGracePicker(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64) string {
	res, ok := c.loadCreatorStatusResult(ctx, telegramUserID, lang, editMsgID)
	if !ok {
		return ""
	}
	group, found := findCreatorManagedGroup(res.Groups, groupChatID)
	if !found {
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	}
	view := buildCreatorGroupGracePickerView(lang, res.Creator, group)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func (c *Bot) replyCreatorGroupUnregisterConfirm(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64) string {
	res, ok := c.loadCreatorStatusResult(ctx, telegramUserID, lang, editMsgID)
	if !ok {
		return ""
	}
	return c.replyCreatorGroupUnregisterConfirmForResult(ctx, telegramUserID, editMsgID, lang, res, groupChatID)
}

func (c *Bot) replyCreatorGroupUnregisterConfirmForResult(
	ctx context.Context,
	telegramUserID int64,
	editMsgID int,
	lang string,
	res usecase.CreatorStatusResult,
	groupChatID int64,
) string {
	group, found := findCreatorManagedGroup(res.Groups, groupChatID)
	if !found {
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	}

	trackedCount := c.countTrackedMembers(ctx, group.ChatID)
	backCallback := creatorGroupPickCallback(groupChatID)
	view := buildCreatorGroupUnregisterConfirmView(lang, group, trackedCount, backCallback)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

func (c *Bot) countTrackedMembers(ctx context.Context, chatID int64) int {
	if c == nil || c.store == nil {
		return 0
	}
	if counter, ok := c.store.(interface {
		CountTrackedGroupMembers(ctx context.Context, chatID int64) (int, error)
	}); ok {
		if n, err := counter.CountTrackedGroupMembers(ctx, chatID); err == nil {
			return n
		}
	}
	ids, err := c.store.ListTrackedGroupMemberIDs(ctx, chatID)
	if err != nil {
		c.log().Warn("ListTrackedGroupMemberIDs failed for confirmation count", "chat_id", chatID, "error", err)
		return 0
	}
	return len(ids)
}

func (c *Bot) executeCreatorGroupUnregister(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64, action core.CreatorResetGroupAction) string {
	if c.groupUnregistration == nil {
		c.log().Warn("group unregistration use case unavailable")
		return ""
	}

	res, err := c.groupUnregistration.UnregisterGroup(ctx, telegramUserID, groupChatID, action)
	if err != nil {
		c.log().Warn("UnregisterGroup from creator menu failed", "chat_id", groupChatID, "owner_telegram_id", telegramUserID, "error", err)
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}

	switch res.Outcome {
	case usecase.UnregisterGroupOutcomeNotManaged:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UnregisterGroupOutcomeNotOwner:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, i18n.Translate(lang, msgGroupUnregisterNotOwner))
	case usecase.UnregisterGroupOutcomeUnregistered, usecase.UnregisterGroupOutcomeUnregisteredCleanupLag:
		if res.CleanupFailed {
			c.log().Warn("group unregistered from creator menu but eventsub cleanup deferred to reconciliation", "creator_id", res.Creator.ID, "chat_id", groupChatID)
		}
		groupName := singleManagedGroupLabel(res.Group)
		notice := fmt.Sprintf(i18n.Translate(lang, msgCreatorGroupUnregistered), html.EscapeString(groupName))
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, notice)
	default:
		c.log().Warn("unsupported group unregistration outcome", "chat_id", groupChatID, "outcome", res.Outcome)
		return ""
	}
}

func (c *Bot) executeCreatorGroupPolicyUpdate(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64, policy core.GroupPolicy) string {
	if c.groupPolicyUpdate == nil {
		c.log().Warn("group policy update use case unavailable")
		return ""
	}

	res, err := c.groupPolicyUpdate.UpdateGroupPolicy(ctx, telegramUserID, groupChatID, policy)
	if err != nil {
		c.log().Warn("UpdateGroupPolicy from creator menu failed", "chat_id", groupChatID, "owner_telegram_id", telegramUserID, "policy", policy, "error", err)
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}

	switch res.Outcome {
	case usecase.UpdateGroupPolicyOutcomeNotManaged:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UpdateGroupPolicyOutcomeNotOwner:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UpdateGroupPolicyOutcomeUnchanged, usecase.UpdateGroupPolicyOutcomeUpdated:
		groupName := singleManagedGroupLabel(res.Group)
		notice := fmt.Sprintf(
			i18n.Translate(lang, msgCreatorGroupPolicyUpdated),
			html.EscapeString(groupName),
			html.EscapeString(formatCreatorGroupPolicyValue(lang, res.Group.Policy)),
		)
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, notice)
	default:
		c.log().Warn("unsupported group policy update outcome", "chat_id", groupChatID, "outcome", res.Outcome)
		return ""
	}
}

func (c *Bot) executeCreatorGroupLanguageUpdate(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64, language string) string {
	if c.groupLanguageUpdate == nil {
		c.log().Warn("group language update use case unavailable")
		return ""
	}

	res, err := c.groupLanguageUpdate.UpdateGroupLanguage(ctx, telegramUserID, groupChatID, language)
	if err != nil {
		c.log().Warn("UpdateGroupLanguage from creator menu failed", "chat_id", groupChatID, "owner_telegram_id", telegramUserID, "language", language, "error", err)
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}

	switch res.Outcome {
	case usecase.UpdateGroupLanguageOutcomeNotManaged:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UpdateGroupLanguageOutcomeNotOwner:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UpdateGroupLanguageOutcomeUnchanged, usecase.UpdateGroupLanguageOutcomeUpdated:
		groupName := singleManagedGroupLabel(res.Group)
		notice := fmt.Sprintf(
			i18n.Translate(lang, msgCreatorGroupLanguageUpdated),
			html.EscapeString(groupName),
			html.EscapeString(formatGroupLanguageValue(lang, res.Group.Language)),
		)
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, notice)
	default:
		c.log().Warn("unsupported group language update outcome", "chat_id", groupChatID, "outcome", res.Outcome)
		return ""
	}
}

func (c *Bot) executeCreatorGroupGraceUpdate(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64, toggle string) string {
	if c.groupGraceUpdate == nil {
		c.log().Warn("group grace update use case unavailable")
		return ""
	}

	var grace core.SubscriptionEndGrace
	if toggle != groupGraceInheritToken {
		grace = core.SubscriptionEndGrace(toggle)
	}
	res, err := c.groupGraceUpdate.UpdateGroupGrace(ctx, telegramUserID, groupChatID, grace)
	if err != nil {
		c.log().Warn("UpdateGroupGrace from creator menu failed", "chat_id", groupChatID, "owner_telegram_id", telegramUserID, "toggle", toggle, "error", err)
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}

	switch res.Outcome {
	case usecase.UpdateGroupGraceOutcomeNotManaged, usecase.UpdateGroupGraceOutcomeNotOwner:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UpdateGroupGraceOutcomeUnchanged, usecase.UpdateGroupGraceOutcomeUpdated:
		groupName := singleManagedGroupLabel(res.Group)
		notice := fmt.Sprintf(
			i18n.Translate(lang, msgCreatorGroupGraceUpdated),
			html.EscapeString(groupName),
			html.EscapeString(formatGroupGraceValue(lang, res.Group, res.Creator)),
		)
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, notice)
	default:
		c.log().Warn("unsupported group grace update outcome", "chat_id", groupChatID, "outcome", res.Outcome)
		return ""
	}
}

func (c *Bot) executeCreatorGroupMemberTagsUpdate(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64, toggle string) string {
	if c.groupMemberTagSync == nil {
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, "")
	}
	if toggle == "on" {
		if _, ok := c.loadCreatorGroupForMemberTags(ctx, telegramUserID, editMsgID, lang, groupChatID); !ok {
			return ""
		}
	}
	enable := toggle == "on"
	res, err := c.groupMemberTagSync.UpdateGroupMemberTagSync(ctx, telegramUserID, groupChatID, enable)
	if err != nil {
		c.log().Warn("UpdateGroupMemberTagSync from creator menu failed", "chat_id", groupChatID, "owner_telegram_id", telegramUserID, "toggle", toggle, "error", err)
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, "")
	}
	switch res.Outcome {
	case usecase.UpdateGroupMemberTagOutcomeNotManaged:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UpdateGroupMemberTagOutcomeNotOwner:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UpdateGroupMemberTagOutcomeUnchanged, usecase.UpdateGroupMemberTagOutcomeUpdated:
		noticeKey := msgCreatorGroupMemberTagsDisableNotice
		if res.Group.MemberTagSyncEnabled {
			noticeKey = msgCreatorGroupMemberTagsEnableNotice
		}
		c.DispatchMemberTagChange(ctx, res.Group.ChatID, res.Group.MemberTagSyncEnabled)
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, i18n.Translate(lang, noticeKey))
	default:
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, "")
	}
}

func (c *Bot) executeCreatorGroupJoinAlertsUpdate(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64, toggle string) string {
	if c.groupJoinAlertsUpdate == nil {
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, "")
	}
	enable := toggle == toggleOn
	res, err := c.groupJoinAlertsUpdate.UpdateGroupJoinAlerts(ctx, telegramUserID, groupChatID, enable)
	if err != nil {
		c.log().Warn("UpdateGroupJoinAlerts from creator menu failed", "chat_id", groupChatID, "owner_telegram_id", telegramUserID, "toggle", toggle, "error", err)
		view := buildCreatorStatusErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}
	switch res.Outcome {
	case usecase.UpdateGroupJoinAlertsOutcomeNotManaged, usecase.UpdateGroupJoinAlertsOutcomeNotOwner:
		return c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
	case usecase.UpdateGroupJoinAlertsOutcomeUnchanged, usecase.UpdateGroupJoinAlertsOutcomeUpdated:
		noticeKey := msgCreatorGroupJoinAlertsOffNotice
		if res.Group.AdminJoinAlertsEnabled() {
			noticeKey = msgCreatorGroupJoinAlertsOnNotice
		}
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, i18n.Translate(lang, noticeKey))
	default:
		return c.replyCreatorGroupSettings(ctx, telegramUserID, editMsgID, lang, groupChatID, "")
	}
}

// CanManageGroupTags checks whether the bot currently holds can_manage_tags in
// chatID, reused by the Creator Settings Mini App API.
func (c *Bot) CanManageGroupTags(ctx context.Context, chatID int64) (bool, error) {
	caps, err := c.loadBotGroupCapabilities(ctx, chatID)
	if err != nil {
		return false, err
	}
	return caps.canManageTags, nil
}

// DispatchMemberTagChange triggers an immediate background SyncGroup (on
// enable) or CleanupGroup (on disable), tracked by Bot's graceful shutdown WG.
func (c *Bot) DispatchMemberTagChange(ctx context.Context, chatID int64, enabled bool) {
	if c == nil || c.memberTagSync == nil {
		return
	}
	c.runBackground(context.WithoutCancel(ctx), func(bgctx context.Context) {
		syncCtx, cancel := context.WithTimeout(bgctx, 30*time.Second)
		defer cancel()
		if enabled {
			if _, syncErr := c.memberTagSync.SyncGroup(syncCtx, chatID, true); syncErr != nil {
				c.log().Warn("member tag enable sync failed", "chat_id", chatID, "error", syncErr)
			}
			return
		}
		if _, syncErr := c.memberTagSync.CleanupGroup(syncCtx, chatID); syncErr != nil {
			c.log().Warn("member tag disable cleanup failed", "chat_id", chatID, "error", syncErr)
		}
	})
}

func (c *Bot) loadCreatorGroupForMemberTags(ctx context.Context, telegramUserID int64, editMsgID int, lang string, groupChatID int64) (core.ManagedGroup, bool) {
	res, ok := c.loadCreatorStatusResult(ctx, telegramUserID, lang, editMsgID)
	if !ok {
		return core.ManagedGroup{}, false
	}
	group, found := findCreatorManagedGroup(res.Groups, groupChatID)
	if !found {
		c.replyCreatorManagedGroups(ctx, telegramUserID, editMsgID, lang, "")
		return core.ManagedGroup{}, false
	}
	caps, err := c.loadBotGroupCapabilities(ctx, group.ChatID)
	if err != nil {
		c.log().Warn("load bot group capabilities for member tags failed", "chat_id", group.ChatID, "error", err)
	}
	if !caps.canManageTags {
		view := buildCreatorGroupMemberTagsConfirmView(lang, group, i18n.Translate(lang, msgCreatorGroupMemberTagsNeedTags))
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return core.ManagedGroup{}, false
	}
	return group, true
}
