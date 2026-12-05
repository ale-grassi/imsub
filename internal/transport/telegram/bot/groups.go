package bot

import (
	"context"
	"strconv"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/i18n"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	tghandler "github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

const groupBootstrapTimeout = 30 * time.Second

// onRegisterGroup handles /linkgroup by linking the current Telegram group
// to the caller's creator account. The caller must be a group admin and have
// a linked creator record.
func (c *Bot) onRegisterGroup(ctx *tghandler.Context, msg telego.Message) error {
	if msg.From == nil {
		return nil
	}
	lang := i18n.NormalizeLanguage(msg.From.LanguageCode)
	threadID := groupMessageThreadID(msg)

	if msg.Chat.Type == telego.ChatTypePrivate {
		_, ok, err := c.creatorStatus.LoadOwnedCreator(ctx, msg.From.ID)
		if err != nil {
			setTelegramCommandResponseResult(ctx, "error")
			c.observeTelegramCommandResponse(ctx, "error")
			c.log().Warn("OnRegisterGroup getOwnedCreator failed", "error", err)
			return nil
		}
		if !ok {
			setTelegramCommandResponseResult(ctx, "not_creator")
			c.observeTelegramCommandResponse(ctx, "not_creator")
			return nil
		}
		setTelegramCommandResponseResult(ctx, "private_chat")
		view := buildGroupReplyView(lang, msgGroupNotGroup, msg.MessageID)
		view.opts.MessageThreadID = threadID
		c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts)
		return nil
	}

	if waitErr := c.tgLimiter.Wait(ctx, msg.Chat.ID); waitErr != nil {
		c.log().Warn("Get chat member rate limit wait failed", "error", waitErr)
		view := buildGroupReplyView(lang, msgGroupNotAdmin, msg.MessageID)
		view.opts.MessageThreadID = threadID
		view.opts.EphemeralUserID = ephemeralReplyUserID(msg)
		c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts)
		return nil
	}
	member, err := c.tg.GetChatMember(ctx, &telego.GetChatMemberParams{
		ChatID: telegoutil.ID(msg.Chat.ID),
		UserID: msg.From.ID,
	})
	isAdmin := err == nil && IsAdmin(member)

	_, ok, err := c.creatorStatus.LoadOwnedCreator(ctx, msg.From.ID)
	if err != nil {
		setTelegramCommandResponseResult(ctx, "error")
		c.observeTelegramCommandResponse(ctx, "error")
		c.log().Warn("OnRegisterGroup getOwnedCreator failed", "error", err)
		return nil
	}

	if !isAdmin && !ok {
		setTelegramCommandResponseResult(ctx, "ignored")
		c.observeTelegramCommandResponse(ctx, "ignored")
		return nil
	}
	if !isAdmin {
		setTelegramCommandResponseResult(ctx, "not_admin")
		view := buildGroupReplyView(lang, msgGroupNotAdmin, msg.MessageID)
		view.opts.MessageThreadID = threadID
		view.opts.EphemeralUserID = ephemeralReplyUserID(msg)
		c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts)
		return nil
	}
	if !ok || c.groupRegistration == nil {
		_, managed, managedErr := c.store.ManagedGroupByChatID(ctx, msg.Chat.ID)
		if managedErr != nil {
			setTelegramCommandResponseResult(ctx, "error")
			c.observeTelegramCommandResponse(ctx, "error")
			c.log().Warn("ManagedGroupByChatID failed before not-creator reply", "chat_id", msg.Chat.ID, "error", managedErr)
			return nil
		}
		if managed {
			setTelegramCommandResponseResult(ctx, "managed_noop")
			c.observeTelegramCommandResponse(ctx, "managed_noop")
			return nil
		}
		setTelegramCommandResponseResult(ctx, "not_creator")
		view := buildGroupReplyView(lang, msgGroupNotCreator, msg.MessageID)
		view.opts.MessageThreadID = threadID
		view.opts.EphemeralUserID = ephemeralReplyUserID(msg)
		c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts)
		return nil
	}
	if eval := c.evaluateBotGroupCapabilities(ctx, msg.Chat.ID); len(eval.issues(lang)) > 0 {
		setTelegramCommandResponseResult(ctx, "capability_warning")
		view := buildGroupPermissionsBlockedView(lang, msg.MessageID)
		view.opts.MessageThreadID = threadID
		view.opts.EphemeralUserID = ephemeralReplyUserID(msg)
		c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts)
		return nil
	}

	estimatedMembers := c.estimateExistingNonAdminMembers(ctx, msg.Chat.ID)
	setTelegramCommandResponseResult(ctx, "prompted_policy")
	view := buildGroupRegistrationPolicyPromptView(lang, msg.MessageID, msg.Chat.ID, threadID, estimatedMembers)
	view.opts.MessageThreadID = threadID
	if messageID := c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts); messageID != 0 {
		c.log().Info("group registration policy prompt rendered", "chat_id", msg.Chat.ID, "owner_telegram_id", msg.From.ID, "thread_id", threadID, "estimated_non_admin_members", estimatedMembers)
	}
	return nil
}

func (c *Bot) handleGroupCallback(ctx context.Context, userID, chatID int64, chatTitle string, editMsgID int, lang string, action callbackAction) callbackFeedback {
	lang = c.groupChatLanguage(ctx, chatID, lang)
	if chatID == 0 || action.chatID == 0 || action.chatID != chatID {
		setTelegramCallbackResponseResult(ctx, "chat_mismatch")
		c.log().Warn("group callback chat mismatch", "telegram_user_id", userID, "callback_chat_id", action.chatID, "message_chat_id", chatID)
		return noCallbackFeedback()
	}
	if !c.userCanRegisterGroup(ctx, userID, chatID) {
		setTelegramCallbackResponseResult(ctx, "not_admin")
		return callbackAlert(i18n.Translate(lang, msgGroupNotAdmin))
	}
	_, ok, err := c.creatorStatus.LoadOwnedCreator(ctx, userID)
	if err != nil {
		setTelegramCallbackResponseResult(ctx, "error")
		c.log().Warn("group callback getOwnedCreator failed", "chat_id", chatID, "owner_telegram_id", userID, "error", err)
		return noCallbackFeedback()
	}
	if !ok {
		_, managed, managedErr := c.store.ManagedGroupByChatID(ctx, chatID)
		if managedErr != nil {
			setTelegramCallbackResponseResult(ctx, "error")
			c.log().Warn("ManagedGroupByChatID failed before group not-creator callback", "chat_id", chatID, "owner_telegram_id", userID, "error", managedErr)
			return noCallbackFeedback()
		}
		if managed {
			setTelegramCallbackResponseResult(ctx, "managed_noop")
			return noCallbackFeedback()
		}
		setTelegramCallbackResponseResult(ctx, "not_creator")
		return callbackAlert(i18n.Translate(lang, msgGroupNotCreator))
	}
	switch action.verb {
	case callbackVerbPick:
		if action.policy == "" || c.groupRegistration == nil {
			setTelegramCallbackResponseResult(ctx, "unsupported")
			c.log().Warn("unsupported group registration callback action", "telegram_user_id", userID, "verb", action.verb, "policy", action.policy, "chat_id", action.chatID)
			return noCallbackFeedback()
		}
		c.log().Info("group registration callback received", "chat_id", chatID, "owner_telegram_id", userID, "policy", action.policy, "thread_id", action.threadID)
		if eval := c.evaluateBotGroupCapabilities(ctx, chatID); len(eval.issues(lang)) > 0 {
			setTelegramCallbackResponseResult(ctx, "capability_warning")
			view := buildGroupPermissionsBlockedView(lang, editMsgID)
			c.reply(ctx, chatID, editMsgID, view.text, &view.opts)
			return noCallbackFeedback()
		}
		regRes, err := c.groupRegistration.RegisterGroup(ctx, userID, chatID, chatTitle, lang, action.policy, action.threadID)
		if err != nil {
			setTelegramCallbackResponseResult(ctx, "error")
			c.log().Warn("RegisterGroup from callback failed", "chat_id", chatID, "owner_telegram_id", userID, "policy", action.policy, "error", err)
			return noCallbackFeedback()
		}
		c.log().Info("group registration callback completed", "chat_id", chatID, "owner_telegram_id", userID, "policy", action.policy, "outcome", regRes.Outcome)
		switch regRes.Outcome {
		case usecase.RegisterGroupOutcomeRegistered:
			setTelegramCallbackResponseResult(ctx, "registered")
		case usecase.RegisterGroupOutcomeAlreadyLinked:
			setTelegramCallbackResponseResult(ctx, "already_linked")
			return callbackAck(i18n.Translate(lang, msgCbGroupAlreadyLinked))
		case usecase.RegisterGroupOutcomeTakenByOther:
			setTelegramCallbackResponseResult(ctx, "taken_by_other")
			return callbackAlert(i18n.Translate(lang, msgCbGroupTakenByOther))
		case usecase.RegisterGroupOutcomeNotCreator:
			setTelegramCallbackResponseResult(ctx, "not_creator")
		default:
			setTelegramCallbackResponseResult(ctx, "unsupported")
		}
		view, ok := buildGroupRegistrationView(lang, editMsgID, c.botUsername(ctx), regRes)
		if !ok {
			switch regRes.Outcome {
			case usecase.RegisterGroupOutcomeAlreadyLinked, usecase.RegisterGroupOutcomeTakenByOther:
				return noCallbackFeedback()
			case usecase.RegisterGroupOutcomeNotCreator, usecase.RegisterGroupOutcomeRegistered:
				c.log().Warn("unexpected empty group registration view", "chat_id", chatID, "outcome", regRes.Outcome)
				return noCallbackFeedback()
			default:
				c.log().Warn("unsupported group registration outcome from callback", "chat_id", chatID, "outcome", regRes.Outcome)
				return noCallbackFeedback()
			}
		}
		c.reply(ctx, chatID, editMsgID, view.text, &view.opts)
		if view.dispatchFollowUp {
			c.dispatchGroupRegistrationFollowUp(ctx, lang, regRes)
		}
		return callbackAck(i18n.Translate(lang, msgCbGroupRegistered))
	case callbackVerbExecute:
		if action.resetAction == "" || c.groupUnregistration == nil {
			setTelegramCallbackResponseResult(ctx, "unsupported")
			c.log().Warn("unsupported group unregister callback action", "telegram_user_id", userID, "verb", action.verb, "action", action.resetAction, "chat_id", action.chatID)
			return noCallbackFeedback()
		}
		res, err := c.groupUnregistration.UnregisterGroup(ctx, userID, chatID, action.resetAction)
		if err != nil {
			setTelegramCallbackResponseResult(ctx, "error")
			c.log().Warn("UnregisterGroup from group callback failed", "chat_id", chatID, "owner_telegram_id", userID, "action", action.resetAction, "error", err)
			return noCallbackFeedback()
		}
		switch res.Outcome {
		case usecase.UnregisterGroupOutcomeNotManaged:
			setTelegramCallbackResponseResult(ctx, "managed_noop")
			return noCallbackFeedback()
		case usecase.UnregisterGroupOutcomeNotOwner:
			setTelegramCallbackResponseResult(ctx, "not_owner")
			return callbackAlert(i18n.Translate(lang, msgGroupUnregisterNotOwner))
		case usecase.UnregisterGroupOutcomeUnregistered, usecase.UnregisterGroupOutcomeUnregisteredCleanupLag:
			setTelegramCallbackResponseResult(ctx, "unregistered")
		default:
			setTelegramCallbackResponseResult(ctx, "unsupported")
			c.log().Warn("unsupported group unregistration outcome from callback", "chat_id", chatID, "outcome", res.Outcome)
			return noCallbackFeedback()
		}
		view := buildGroupUnregisteredView(lang, editMsgID)
		c.reply(ctx, chatID, editMsgID, view.text, &view.opts)
		return noCallbackFeedback()
	case callbackVerbRefresh, callbackVerbRegister, callbackVerbReconnect, callbackVerbOpen, callbackVerbBack, callbackVerbMenu, callbackVerbCancel, callbackVerbExport:
		setTelegramCallbackResponseResult(ctx, "unsupported")
		c.log().Warn("known but unsupported group callback verb", "telegram_user_id", userID, "verb", action.verb, "chat_id", action.chatID)
		return noCallbackFeedback()
	default:
		setTelegramCallbackResponseResult(ctx, "unsupported")
		c.log().Warn("unknown group callback action", "telegram_user_id", userID, "verb", action.verb, "chat_id", action.chatID)
		return noCallbackFeedback()
	}
}

func (c *Bot) userCanRegisterGroup(ctx context.Context, userID, chatID int64) bool {
	if c.tgLimiter != nil {
		if waitErr := c.tgLimiter.Wait(ctx, chatID); waitErr != nil {
			c.log().Warn("Get chat member rate limit wait failed", "chat_id", chatID, "error", waitErr)
			return false
		}
	}
	member, err := c.tg.GetChatMember(ctx, &telego.GetChatMemberParams{
		ChatID: telegoutil.ID(chatID),
		UserID: userID,
	})
	return err == nil && IsAdmin(member)
}

// onUnregisterCommand handles /unlinkgroup by unlinking the current Telegram group.
func (c *Bot) onUnregisterCommand(ctx *tghandler.Context, msg telego.Message) error {
	if msg.From == nil {
		return nil
	}
	lang := c.groupMessageLanguage(ctx, msg, i18n.NormalizeLanguage(msg.From.LanguageCode))
	threadID := groupMessageThreadID(msg)
	view := buildGroupReplyView(lang, msgGroupUnregisterNotOwner, msg.MessageID)
	view.opts.MessageThreadID = threadID

	if msg.Chat.Type == telego.ChatTypePrivate {
		creator, ok, err := c.store.OwnedCreatorForUser(ctx, msg.From.ID)
		if err != nil {
			c.log().Warn("OwnedCreatorForUser failed before unlink prompt", "owner_telegram_id", msg.From.ID, "error", err)
			return nil
		}
		if !ok || creator.ID == "" {
			return nil
		}
		notGroup := buildGroupReplyView(lang, msgGroupNotGroup, msg.MessageID)
		notGroup.opts.MessageThreadID = threadID
		c.sendMsg(ctx, msg.Chat.ID, notGroup.text, &notGroup.opts)
		return nil
	}

	if c.groupUnregistration == nil {
		c.log().Warn("group unregistration use case unavailable")
		return nil
	}

	group, managed, err := c.store.ManagedGroupByChatID(ctx, msg.Chat.ID)
	if err != nil {
		c.log().Warn("ManagedGroupByChatID failed before unregister prompt", "chat_id", msg.Chat.ID, "error", err)
		return nil
	}
	if !managed {
		return nil
	}
	creator, ok, err := c.store.OwnedCreatorForUser(ctx, msg.From.ID)
	if err != nil {
		c.log().Warn("OwnedCreatorForUser failed before unregister prompt", "chat_id", msg.Chat.ID, "owner_telegram_id", msg.From.ID, "error", err)
		return nil
	}
	if !ok || group.CreatorID != creator.ID {
		view.opts.EphemeralUserID = ephemeralReplyUserID(msg)
		c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts)
		return nil
	}

	prompt := buildGroupUnregisterPromptView(lang, msg.MessageID, msg.Chat.ID)
	prompt.opts.MessageThreadID = threadID
	c.sendMsg(ctx, msg.Chat.ID, prompt.text, &prompt.opts)
	return nil
}

func (c *Bot) activateCreatorOnFirstGroupRegistration(parent context.Context, creator core.Creator, lang string) {
	if parent == nil {
		c.log().Warn("Activate creator called with nil context", "creator_id", creator.ID)
		return
	}
	baseCtx := context.WithoutCancel(parent)
	ctx, cancel := context.WithTimeout(baseCtx, 3*time.Minute)
	defer cancel()
	res, err := c.creatorActivation.Activate(ctx, creator)
	if err != nil {
		c.log().Warn("creator activation failed after first group registration", "creator_id", creator.ID, "error", err)
		if notifyErr := c.sendCreatorReconnectPrompt(baseCtx, creator.OwnerTelegramID, lang); notifyErr != nil {
			c.log().Warn("creator reconnect prompt failed after first group registration", "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "error", notifyErr)
		}
		return
	}
	c.log().Info("creator activated on first group registration", "creator_id", creator.ID, "subscriber_count", res.SubscriberCount)
}

func (c *Bot) dispatchGroupRegistrationFollowUp(ctx context.Context, lang string, regRes usecase.RegisterGroupResult) {
	shouldBootstrap := regRes.Outcome == usecase.RegisterGroupOutcomeRegistered
	if !regRes.FollowUp.NeedsActivation && !regRes.FollowUp.NeedsSettingsCheck && !shouldBootstrap {
		return
	}
	if regRes.FollowUp.NeedsActivation && c.creatorActivation != nil {
		c.runBackground(context.WithoutCancel(ctx), func(bg context.Context) {
			c.activateCreatorOnFirstGroupRegistration(bg, regRes.Creator, lang)
		})
	}
	if !shouldBootstrap {
		return
	}
	if c.groupBootstrap == nil {
		c.emitGroupBootstrapOutcome(ctx, regRes.ExistingGroup, "disabled", "mtproto_not_configured")
		c.log().Info("group mtproto bootstrap skipped", "chat_id", regRes.ExistingGroup.ChatID, "creator_id", regRes.ExistingGroup.CreatorID, "reason", "mtproto_not_configured")
		return
	}
	if supported, reason := c.groupBootstrapSupport(ctx, regRes.ExistingGroup); !supported {
		c.emitGroupBootstrapOutcome(ctx, regRes.ExistingGroup, "unsupported", reason)
		c.log().Info("group mtproto bootstrap skipped", "chat_id", regRes.ExistingGroup.ChatID, "creator_id", regRes.ExistingGroup.CreatorID, "reason", reason)
		return
	}
	c.runBackground(context.WithoutCancel(ctx), func(bg context.Context) {
		bootstrapCtx, cancel := context.WithTimeout(bg, groupBootstrapTimeout)
		defer cancel()
		if err := c.groupBootstrap.BootstrapGroup(bootstrapCtx, regRes.ExistingGroup); err != nil {
			c.log().Warn("group mtproto bootstrap failed", "chat_id", regRes.ExistingGroup.ChatID, "creator_id", regRes.ExistingGroup.CreatorID, "error", err)
		}
	})
}

func (c *Bot) emitGroupBootstrapOutcome(ctx context.Context, group core.ManagedGroup, outcome, reason string) {
	if c == nil || c.events == nil {
		return
	}
	fields := map[string]string{
		"chat_id":    strconv.FormatInt(group.ChatID, 10),
		"creator_id": group.CreatorID,
		"policy":     string(group.Policy),
	}
	if reason != "" {
		fields["reason"] = reason
	}
	c.events.Emit(ctx, events.Event{
		Name:    events.NameTelegramMTProtoBootstrap,
		Outcome: outcome,
		Fields:  fields,
	})
}

func ephemeralReplyUserID(msg telego.Message) int64 {
	if msg.From == nil || msg.From.IsBot || msg.SenderChat != nil {
		return 0
	}
	return msg.From.ID
}
