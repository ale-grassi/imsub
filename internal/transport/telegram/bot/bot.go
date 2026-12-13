package bot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/client"
	"imsub/internal/transport/telegram/ui"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	tghandler "github.com/mymmrac/telego/telegohandler"
	tu "github.com/mymmrac/telego/telegoutil"
)

const msgCbRefreshed = "cb_refreshed"

const (
	telegramChatTypePrivate = "private"
	telegramChatTypeGroup   = "group"
	telegramChatTypeOther   = "other"
)

type telegramCommandResponseKey struct{}
type telegramCallbackResponseKey struct{}
type callbackFeedback struct {
	ackText   string
	showAlert bool
}

type telegramCommandResponseState struct {
	command  string
	chatType string
	started  time.Time
	result   string
	once     sync.Once
}

type telegramCallbackResponseState struct {
	domain  string
	verb    string
	started time.Time
	result  string
	once    sync.Once
}

func withTelegramCommandResponse(ctx context.Context, command, chatType string, started time.Time) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, telegramCommandResponseKey{}, &telegramCommandResponseState{
		command:  strings.TrimSpace(command),
		chatType: normalizeTelegramChatType(chatType),
		started:  started.UTC(),
	})
}

func withTelegramCallbackResponse(ctx context.Context, domain, verb string, started time.Time) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, telegramCallbackResponseKey{}, &telegramCallbackResponseState{
		domain:  strings.TrimSpace(domain),
		verb:    strings.TrimSpace(verb),
		started: started.UTC(),
	})
}

func noCallbackFeedback() callbackFeedback {
	return callbackFeedback{}
}

func callbackAlert(text string) callbackFeedback {
	return callbackFeedback{ackText: strings.TrimSpace(text), showAlert: true}
}

func callbackAck(text string) callbackFeedback {
	return callbackFeedback{ackText: strings.TrimSpace(text), showAlert: false}
}

func callbackNoAckAfterRender(_ string) callbackFeedback {
	return noCallbackFeedback()
}

func (c *Bot) oauthStartURL(state string) string {
	return c.cfg.PublicBaseURL + "/auth/start/" + url.PathEscape(state)
}

// webAppURL returns the public URL for the creator settings Mini App,
// or empty when either PublicBaseURL or WebAppPath is unconfigured.
func (c *Bot) webAppURL() string {
	return c.cfg.WebAppURL()
}

// ResetCreatorMenuButton restores a private chat's menu button back to the
// standard Commands menu after a creator setup is deleted.
func (c *Bot) ResetCreatorMenuButton(ctx context.Context, telegramUserID int64) {
	c.syncCreatorMenuButton(ctx, telegramUserID, "", false)
}

// syncCreatorMenuButton sets the private-chat menu button to the Creator
// Settings Mini App for registered creators, or restores the default Commands
// menu button when a creator unlinks via /reset. Global viewers keep the
// standard Commands menu button.
func (c *Bot) syncCreatorMenuButton(ctx context.Context, telegramUserID int64, lang string, enabled bool) {
	if c == nil || c.tg == nil || telegramUserID <= 0 {
		return
	}
	webAppURL := c.webAppURL()
	if enabled && webAppURL == "" {
		return
	}
	menuLabel := i18n.Translate(lang, btnMenuSettings)
	c.runBackground(context.WithoutCancel(ctx), func(bgCtx context.Context) {
		menuCtx, cancel := context.WithTimeout(bgCtx, 5*time.Second)
		defer cancel()
		if c.tgLimiter != nil {
			if err := c.tgLimiter.Wait(menuCtx, telegramUserID); err != nil {
				return
			}
		}
		var button telego.MenuButton
		if enabled {
			button = &telego.MenuButtonWebApp{
				Type: telego.ButtonTypeWebApp,
				Text: menuLabel,
				WebApp: telego.WebAppInfo{
					URL: webAppURL,
				},
			}
		} else {
			button = &telego.MenuButtonCommands{
				Type: telego.ButtonTypeCommands,
			}
		}
		if err := c.tg.SetChatMenuButton(menuCtx, &telego.SetChatMenuButtonParams{
			ChatID:     telegramUserID,
			MenuButton: button,
		}); err != nil {
			c.log().Debug("set creator chat menu button failed", "telegram_user_id", telegramUserID, "enabled", enabled, "error", err)
		}
	})
}

// sendMsg sends a Telegram message and returns its editable message ID, or 0
// on failure or when sending a Bot API 10.2 ephemeral message.
func (c *Bot) sendMsg(ctx context.Context, chatID int64, text string, opts *client.MessageOptions) int {
	if c == nil || c.telegramClient == nil {
		return 0
	}
	messageID, ok := c.telegramClient.SendWithStatus(ctx, chatID, text, opts)
	if ok {
		c.observeTelegramCommandResponse(ctx, "ok")
		c.observeTelegramCallbackResponse(ctx, "ok")
		return messageID
	}
	c.observeTelegramCommandResponse(ctx, "send_failed")
	c.observeTelegramCallbackResponse(ctx, "send_failed")
	return messageID
}

func (c *Bot) reply(ctx context.Context, chatID int64, messageID int, text string, opts *client.MessageOptions) {
	if c == nil || c.telegramClient == nil {
		return
	}
	_, ok := c.telegramClient.ReplyWithStatus(ctx, chatID, messageID, text, opts)
	if ok {
		c.observeTelegramCommandResponse(ctx, "ok")
		c.observeTelegramCallbackResponse(ctx, "ok")
		return
	}
	c.observeTelegramCommandResponse(ctx, "send_failed")
	c.observeTelegramCallbackResponse(ctx, "send_failed")
}

func (c *Bot) deleteMessage(ctx context.Context, chatID int64, messageID int) {
	if c == nil || c.telegramClient == nil {
		return
	}
	c.telegramClient.Delete(ctx, chatID, messageID)
}

func (c *Bot) createInviteLink(ctx context.Context, groupChatID int64, telegramUserID int64, name string) (string, error) {
	if c == nil || c.telegramGroups == nil {
		return "", errTelegramBotNotConfigured
	}
	link, err := c.telegramGroups.CreateInviteLink(ctx, groupChatID, telegramUserID, name)
	if err != nil {
		return "", fmt.Errorf("create invite link from group ops: %w", err)
	}
	return link, nil
}

// BotUsername returns the cached Telegram username of the running bot.
func (c *Bot) BotUsername(ctx context.Context) string {
	if c == nil || c.tg == nil {
		return ""
	}
	c.botUsernameMu.Lock()
	cached := c.botUsernameCached
	c.botUsernameMu.Unlock()
	if cached != "" {
		return cached
	}
	me, err := c.tg.GetMe(ctx)
	if err != nil {
		c.log().Warn("GetMe failed while resolving bot username", "error", err)
		return ""
	}
	username := strings.TrimSpace(me.Username)
	c.botUsernameMu.Lock()
	c.botUsernameCached = username
	c.botUsernameMu.Unlock()
	return username
}

func (c *Bot) kickDisplacedUser(ctx context.Context, telegramUserID int64) {
	if c == nil || c.telegramGroups == nil {
		return
	}
	c.telegramGroups.KickDisplacedUser(ctx, telegramUserID)
}

func (c *Bot) isGroupMember(ctx context.Context, groupChatID, telegramUserID int64) bool {
	if c == nil || c.telegramGroups == nil {
		return false
	}
	return c.telegramGroups.IsGroupMember(ctx, groupChatID, telegramUserID)
}

// KickFromGroup removes a Telegram user from a managed group for a specific workflow reason.
func (c *Bot) KickFromGroup(ctx context.Context, groupChatID int64, telegramUserID int64, reason core.KickReason) error {
	if c == nil || c.telegramGroups == nil {
		return nil
	}
	c.clearGroupMessageDebounce(groupChatID, telegramUserID)
	if err := c.telegramGroups.KickFromGroup(ctx, groupChatID, telegramUserID, reason); err != nil {
		return fmt.Errorf("kick from group via group ops: %w", err)
	}
	return nil
}

const (
	dauThrottleWindow     = 30 * time.Minute
	maxDAUThrottleEntries = 20_000
)

func (c *Bot) trackTelegramActiveUser(ctx context.Context, telegramUserID int64) {
	if c == nil || c.store == nil || telegramUserID == 0 {
		return
	}
	now := c.clock()
	c.dauThrottleMu.Lock()
	if c.dauLastTracked != nil {
		if last, ok := c.dauLastTracked[telegramUserID]; ok && now.Sub(last) < dauThrottleWindow {
			c.dauThrottleMu.Unlock()
			return
		}
	}
	c.dauThrottleMu.Unlock()

	if err := c.store.TrackTelegramActiveUser(ctx, telegramUserID, now); err != nil {
		c.log().Warn("track telegram active user failed", "telegram_user_id", telegramUserID, "error", err)
		return
	}

	c.dauThrottleMu.Lock()
	if c.dauLastTracked == nil {
		c.dauLastTracked = make(map[int64]time.Time)
	}
	if _, exists := c.dauLastTracked[telegramUserID]; !exists && len(c.dauLastTracked) >= maxDAUThrottleEntries {
		if c.dauThrottleSweptAt.IsZero() || now.Sub(c.dauThrottleSweptAt) >= botCacheSweepMinInterval {
			for uid, ts := range c.dauLastTracked {
				if now.Sub(ts) >= dauThrottleWindow {
					delete(c.dauLastTracked, uid)
				}
			}
			c.dauThrottleSweptAt = now
		}
		if len(c.dauLastTracked) >= maxDAUThrottleEntries {
			clear(c.dauLastTracked)
		}
	}
	c.dauLastTracked[telegramUserID] = now
	c.dauThrottleMu.Unlock()
}

func (c *Bot) recordTelegramCommand(ctx context.Context, telegramUserID int64, command, chatType string) {
	c.trackTelegramActiveUser(ctx, telegramUserID)
	if c == nil || c.events == nil {
		return
	}
	fields := map[string]string{
		"command":   strings.TrimSpace(command),
		"chat_type": normalizeTelegramChatType(chatType),
	}
	if telegramUserID != 0 {
		fields["user_id"] = strconv.FormatInt(telegramUserID, 10)
	}
	c.events.Emit(ctx, events.Event{
		Name:   events.NameTelegramCommand,
		Fields: fields,
	})
}

func (c *Bot) observeTelegramCommandResponse(ctx context.Context, result string) {
	if c == nil || c.events == nil || ctx == nil {
		return
	}
	state, ok := ctx.Value(telegramCommandResponseKey{}).(*telegramCommandResponseState)
	if !ok || state == nil || state.started.IsZero() {
		return
	}
	state.once.Do(func() {
		result = strings.TrimSpace(result)
		if (result == "" || result == "ok") && state.result != "" {
			result = state.result
		}
		if result == "" {
			result = "ok"
		}
		c.events.Emit(ctx, events.Event{
			Name:    events.NameTelegramCommandResponse,
			Outcome: result,
			Fields: map[string]string{
				"command":   state.command,
				"chat_type": state.chatType,
			},
			Duration: time.Since(state.started),
		})
	})
}

func setTelegramCommandResponseResult(ctx context.Context, result string) {
	if ctx == nil {
		return
	}
	state, ok := ctx.Value(telegramCommandResponseKey{}).(*telegramCommandResponseState)
	if !ok || state == nil {
		return
	}
	if trimmed := strings.TrimSpace(result); trimmed != "" {
		state.result = trimmed
	}
}

func (c *Bot) recordTelegramCallback(ctx context.Context, telegramUserID int64, action callbackAction) {
	c.trackTelegramActiveUser(ctx, telegramUserID)
	if c == nil || c.events == nil {
		return
	}
	c.events.Emit(ctx, events.Event{
		Name: events.NameTelegramCallback,
		Fields: map[string]string{
			"domain": strings.TrimSpace(string(action.domain)),
			"verb":   strings.TrimSpace(string(action.verb)),
		},
	})
}

func setTelegramCallbackResponseResult(ctx context.Context, result string) {
	if ctx == nil {
		return
	}
	state, ok := ctx.Value(telegramCallbackResponseKey{}).(*telegramCallbackResponseState)
	if !ok || state == nil {
		return
	}
	if trimmed := strings.TrimSpace(result); trimmed != "" {
		state.result = trimmed
	}
}

func (c *Bot) observeTelegramCallbackResponse(ctx context.Context, result string) {
	if c == nil || c.events == nil || ctx == nil {
		return
	}
	state, ok := ctx.Value(telegramCallbackResponseKey{}).(*telegramCallbackResponseState)
	if !ok || state == nil || state.started.IsZero() {
		return
	}
	state.once.Do(func() {
		result = strings.TrimSpace(result)
		if (result == "" || result == "ok") && state.result != "" {
			result = state.result
		}
		if result == "" {
			result = "ok"
		}
		c.events.Emit(ctx, events.Event{
			Name:    events.NameTelegramCallbackResponse,
			Outcome: result,
			Fields: map[string]string{
				"domain": state.domain,
				"verb":   state.verb,
			},
			Duration: time.Since(state.started),
		})
	})
}

func normalizeTelegramChatType(chatType string) string {
	switch chatType {
	case telego.ChatTypePrivate:
		return telegramChatTypePrivate
	case telego.ChatTypeGroup, telego.ChatTypeSupergroup:
		return telegramChatTypeGroup
	default:
		return telegramChatTypeOther
	}
}

func (c *Bot) answerCallback(ctx context.Context, callbackID, text string) {
	c.answerCallbackOpts(ctx, callbackID, text, false)
}

func (c *Bot) answerCallbackOpts(ctx context.Context, callbackID, text string, showAlert bool) {
	if c == nil || c.telegramClient == nil {
		return
	}
	c.telegramClient.AnswerCallback(ctx, callbackID, text, showAlert)
}

func (c *Bot) createOAuthState(ctx context.Context, payload *core.OAuthStatePayload, ttl time.Duration) (string, error) {
	state, err := NewSecureToken(24)
	if err != nil {
		return "", fmt.Errorf("generate secure token: %w", err)
	}
	if payload.CodeVerifier == "" {
		verifier, err := NewSecureToken(32)
		if err != nil {
			return "", fmt.Errorf("generate pkce verifier: %w", err)
		}
		payload.CodeVerifier = verifier
	}
	if err := c.store.SaveOAuthState(ctx, state, *payload, ttl); err != nil {
		return "", fmt.Errorf("save oauth state: %w", err)
	}
	return state, nil
}

func (c *Bot) invalidateOAuthState(ctx context.Context, state string) {
	if state == "" {
		return
	}
	cleanupCtx := context.WithoutCancel(ctx)
	if _, err := c.store.DeleteOAuthState(cleanupCtx, state); err != nil {
		c.log().Warn("deleteOAuthState cleanup failed", "state", state, "error", err)
	}
}

// RegisterTelegramHandlers binds Telegram commands, callbacks, and join-request handlers.
func (c *Bot) RegisterTelegramHandlers() {
	if c.tgHandler == nil {
		return
	}

	privateOnly := func(_ context.Context, update telego.Update) bool {
		return update.Message != nil && update.Message.Chat.Type == telego.ChatTypePrivate && update.Message.From != nil
	}
	groupOnly := func(_ context.Context, update telego.Update) bool {
		return update.Message != nil && update.Message.Chat.Type != telego.ChatTypePrivate && update.Message.From != nil
	}
	trackedCommand := func(command, chatType string, handler func(*tghandler.Context, telego.Message) error) func(*tghandler.Context, telego.Message) error {
		return func(ctx *tghandler.Context, msg telego.Message) error {
			baseCtx := events.WithForegroundOperationContext(ctx, "telegram_command_"+strings.TrimSpace(command))
			ctx = ctx.WithContext(withTelegramCommandResponse(baseCtx, command, chatType, time.Now())) //nolint:forbidigo // Wall-clock latency measurement.
			if msg.From != nil {
				c.recordTelegramCommand(ctx, msg.From.ID, command, chatType)
			}
			err := handler(ctx, msg)
			if err != nil {
				c.observeTelegramCommandResponse(ctx, "error")
				return err
			}
			return nil
		}
	}

	// NOTE: the DM/group chat scopes below are part of the public bot contract;
	// changing them also affects the i18n slash-command wrapping rule (see
	// i18n_authoring.go). If you relax a privateOnly handler, update
	// dmSlashCommands and the affected i18n keys accordingly.
	c.tgHandler.HandleMessage(trackedCommand("linkgroup", "group", c.onRegisterGroup), tghandler.CommandEqual("linkgroup"))
	c.tgHandler.HandleMessage(trackedCommand("unlinkgroup", "group", c.onUnregisterCommand), tghandler.And(tghandler.CommandEqual("unlinkgroup"), groupOnly))
	c.tgHandler.HandleMessage(trackedCommand("start", "private", c.onStartCommand), tghandler.And(tghandler.CommandEqual("start"), privateOnly))
	c.tgHandler.HandleMessage(trackedCommand("creator", "private", c.onCreatorCommand), tghandler.And(tghandler.CommandEqual("creator"), privateOnly))
	c.tgHandler.HandleMessage(trackedCommand("reset", "private", c.onResetCommand), tghandler.And(tghandler.CommandEqual("reset"), privateOnly))
	c.tgHandler.HandleMessage(trackedCommand("info", "private", c.onInfoCommand), tghandler.And(tghandler.CommandEqual("info"), privateOnly))
	c.tgHandler.HandleMessage(trackedCommand("report", "private", c.onReportCommand), tghandler.And(tghandler.CommandEqual("report"), privateOnly))
	c.tgHandler.HandleCallbackQuery(func(ctx *tghandler.Context, query telego.CallbackQuery) error {
		c.onCallbackQuery(ctx, query)
		return nil
	}, tghandler.AnyCallbackQuery())
	c.tgHandler.HandleChatJoinRequest(func(ctx *tghandler.Context, req telego.ChatJoinRequest) error {
		return c.onChatJoinRequest(ctx.WithContext(events.WithForegroundOperationContext(ctx, "telegram_join_request")), req)
	})
	c.tgHandler.HandleChatMember(func(ctx *tghandler.Context, update telego.ChatMemberUpdated) error {
		return c.onChatMemberUpdated(ctx.WithContext(events.WithForegroundOperationContext(ctx, "telegram_chat_member_update")), update)
	})
	c.tgHandler.HandleMyChatMember(func(ctx *tghandler.Context, update telego.ChatMemberUpdated) error {
		return c.onMyChatMemberUpdated(ctx.WithContext(events.WithForegroundOperationContext(ctx, "telegram_my_chat_member_update")), update)
	})
	c.tgHandler.HandleMessage(func(ctx *tghandler.Context, msg telego.Message) error {
		return c.onGroupMigrated(ctx.WithContext(events.WithForegroundOperationContext(ctx, "telegram_group_migrated")), msg)
	}, func(_ context.Context, update telego.Update) bool {
		return update.Message != nil && (update.Message.MigrateToChatID != 0 || update.Message.MigrateFromChatID != 0)
	})
	c.tgHandler.HandleMessage(func(ctx *tghandler.Context, msg telego.Message) error {
		return c.onGroupMessage(ctx.WithContext(events.WithForegroundOperationContext(ctx, "telegram_group_message")), msg)
	}, tghandler.And(tghandler.AnyMessage(), groupOnly))
	c.tgHandler.HandleMessage(func(ctx *tghandler.Context, msg telego.Message) error {
		return c.onCreatorChatShared(ctx.WithContext(events.WithForegroundOperationContext(ctx, "telegram_chat_shared")), msg)
	}, tghandler.And(func(_ context.Context, update telego.Update) bool {
		return update.Message != nil && update.Message.ChatShared != nil
	}, privateOnly))
	c.tgHandler.HandleMessage(func(ctx *tghandler.Context, msg telego.Message) error {
		return c.onUnknownMessage(ctx.WithContext(events.WithForegroundOperationContext(ctx, "telegram_private_message")), msg)
	}, tghandler.And(tghandler.AnyMessage(), privateOnly))
}

func (c *Bot) onCallbackQuery(ctx context.Context, q telego.CallbackQuery) {
	lang := i18n.NormalizeLanguage(q.From.LanguageCode)
	exec := callbackExecution{
		userID: q.From.ID,
		lang:   lang,
	}
	if q.Message != nil {
		exec.editMsgID = q.Message.GetMessageID()
		exec.editChatID = q.Message.GetChat().ID
		exec.editChatTitle = q.Message.GetChat().Title
	}

	action, ok := parseCallbackAction(q.Data)
	if !ok {
		ctx = events.WithForegroundOperationContext(ctx, "telegram_callback_unknown")
		c.trackTelegramActiveUser(ctx, q.From.ID)
		c.log().Warn("ignore unknown callback data", "telegram_user_id", q.From.ID, "data", q.Data)
		c.answerCallback(ctx, q.ID, "")
		return
	}

	exec.action = action
	if action.domain != callbackDomainReport {
		c.clearPendingReport(ctx, q.From.ID)
	}
	ctx = events.WithForegroundOperationContext(ctx, "telegram_callback_"+string(action.domain)+"_"+string(action.verb))
	ctx = withTelegramCallbackResponse(ctx, string(action.domain), string(action.verb), time.Now()) //nolint:forbidigo // Wall-clock latency measurement.
	c.recordTelegramCallback(ctx, q.From.ID, action)
	feedback := c.dispatchCallbackAction(ctx, exec)
	if feedback.ackText == "" && (action.verb == callbackVerbRefresh || action.verb == callbackVerbVerify) {
		feedback = callbackAck(i18n.Translate(exec.lang, msgCbRefreshed))
	}
	if feedback.ackText != "" {
		c.log().Info("sending callback acknowledgement", "telegram_user_id", q.From.ID, "callback_data", q.Data, "domain", action.domain, "verb", action.verb, "ack_len", utf8.RuneCountInString(feedback.ackText), "show_alert", feedback.showAlert)
		c.answerCallbackOpts(ctx, q.ID, feedback.ackText, feedback.showAlert)
		c.observeTelegramCallbackResponse(ctx, "ok")
		return
	}
	c.answerCallback(ctx, q.ID, "")
	c.observeTelegramCallbackResponse(ctx, "ok")
}

type callbackExecution struct {
	userID        int64
	editChatID    int64
	editChatTitle string
	editMsgID     int
	lang          string
	action        callbackAction
}

func (c *Bot) dispatchCallbackAction(ctx context.Context, exec callbackExecution) callbackFeedback {
	switch exec.action.domain {
	case callbackDomainViewer:
		if exec.action.verb == callbackVerbVerify {
			if c.validVerifyGroupToken(exec.action.chatID, exec.userID, exec.action.toggle) {
				return callbackNoAckAfterRender(c.handleViewerVerifyGroup(ctx, exec.userID, exec.editMsgID, exec.lang, "", exec.action.chatID))
			}
			return callbackNoAckAfterRender(c.handleViewerStart(ctx, exec.userID, exec.editMsgID, exec.lang))
		}
		editMsgID := exec.editMsgID
		if exec.action.verb == callbackVerbOpen {
			editMsgID = 0
		}
		return callbackNoAckAfterRender(c.handleViewerStart(ctx, exec.userID, editMsgID, exec.lang))
	case callbackDomainCreator:
		return c.handleCreatorCallback(ctx, exec.userID, exec.editMsgID, exec.lang, exec.action)
	case callbackDomainGroup:
		return c.handleGroupCallback(ctx, exec.userID, exec.editChatID, exec.editChatTitle, exec.editMsgID, exec.lang, exec.action)
	case callbackDomainReset:
		return c.handleResetAction(ctx, exec.userID, exec.editMsgID, exec.lang, exec.action)
	case callbackDomainReport:
		return c.handleReportCallback(ctx, exec.userID, exec.editMsgID, exec.lang, exec.action)
	}
	c.log().Warn("unsupported callback action", "telegram_user_id", exec.userID, "data", exec.action.String())
	return noCallbackFeedback()
}

func (c *Bot) onInfoCommand(ctx *tghandler.Context, msg telego.Message) error {
	lang := i18n.NormalizeLanguage(msg.From.LanguageCode)
	c.clearPendingReport(ctx, msg.From.ID)
	view := buildInfoView(lang, c.cfg.PrivacyPolicyURL)
	c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts)
	return nil
}

func (c *Bot) onUnknownMessage(ctx *tghandler.Context, message telego.Message) error {
	lang := i18n.NormalizeLanguage(message.From.LanguageCode)
	if c.handlePendingReportMessage(ctx, message, lang) {
		return nil
	}
	key := msgCmdHelp
	if message.From != nil {
		var err error
		key, err = c.helpMessageKey(ctx, message.From.ID)
		if err != nil {
			c.log().Warn("Resolve help message key failed", "telegram_user_id", message.From.ID, "error", err)
			key = msgCmdHelp
		}
	}
	view := buildHelpView(lang, key, c.cfg.PrivacyPolicyURL)
	c.sendMsg(ctx, message.Chat.ID, view.text, &view.opts)
	return nil
}

func (c *Bot) helpMessageKey(ctx context.Context, telegramUserID int64) (string, error) {
	_, hasViewer, err := c.viewerAccess.LoadIdentity(ctx, telegramUserID)
	if err != nil {
		return "", fmt.Errorf("load viewer identity for help message: %w", err)
	}
	_, hasCreator, err := c.creatorStatus.LoadOwnedCreator(ctx, telegramUserID)
	if err != nil {
		return "", fmt.Errorf("load owned creator for help message: %w", err)
	}
	switch {
	case hasViewer && hasCreator:
		return msgCmdHelpBoth, nil
	case hasCreator:
		return msgCmdHelpCreator, nil
	case hasViewer:
		return msgCmdHelpViewer, nil
	default:
		return msgCmdHelp, nil
	}
}

func (c *Bot) onChatJoinRequest(ctx *tghandler.Context, req telego.ChatJoinRequest) error {
	if req.InviteLink == nil || !strings.HasPrefix(req.InviteLink.Name, "imsub-") {
		return nil
	}

	parts := strings.SplitN(req.InviteLink.Name, "-", 3)
	if len(parts) < 3 {
		return nil
	}
	linkUserID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || linkUserID != req.From.ID {
		linkUserLabel := "invalid"
		if err == nil {
			linkUserLabel = strconv.FormatInt(linkUserID, 10)
		}
		c.log().Info("join request denied", "link_user", linkUserLabel, "requester_id", req.From.ID, "chat_id", req.Chat.ID)
		if waitErr := c.tgLimiter.Wait(ctx, req.Chat.ID); waitErr != nil {
			c.log().Warn("Decline join request rate limit wait failed", "error", waitErr)
			return nil
		}
		if err := c.tg.DeclineChatJoinRequest(ctx, &telego.DeclineChatJoinRequestParams{
			ChatID: tu.ID(req.Chat.ID),
			UserID: req.From.ID,
		}); err != nil {
			c.log().Warn("Decline join request failed", "user_id", req.From.ID, "chat_id", req.Chat.ID, "error", err)
		}
		return nil
	}

	if waitErr := c.tgLimiter.Wait(ctx, req.Chat.ID); waitErr != nil {
		c.log().Warn("Approve join request rate limit wait failed", "error", waitErr)
		return nil
	}
	if c.shouldDeclineJoinRequest(ctx, req.Chat.ID, req.From.ID) {
		if err := c.tg.DeclineChatJoinRequest(ctx, &telego.DeclineChatJoinRequestParams{
			ChatID: tu.ID(req.Chat.ID),
			UserID: req.From.ID,
		}); err != nil {
			c.log().Warn("Decline blocked join request failed", "user_id", req.From.ID, "chat_id", req.Chat.ID, "error", err)
		}
		return nil
	}
	err = c.tg.ApproveChatJoinRequest(ctx, &telego.ApproveChatJoinRequestParams{
		ChatID: tu.ID(req.Chat.ID),
		UserID: req.From.ID,
	})
	if err != nil {
		c.log().Warn("Approve join request failed", "user_id", req.From.ID, "chat_id", req.Chat.ID, "error", err)
		return nil
	}
	c.clearGroupMessageDebounce(req.Chat.ID, req.From.ID)
	if group, ok, loadErr := c.store.ManagedGroupByChatID(ctx, req.Chat.ID); loadErr != nil {
		c.log().Warn("ManagedGroupByChatID after join approval failed", "chat_id", req.Chat.ID, "telegram_user_id", req.From.ID, "error", loadErr)
	} else if ok {
		c.applyTrackedMemberTag(ctx, group, req.From.ID)
	}
	return nil
}

func (c *Bot) shouldDeclineJoinRequest(ctx context.Context, chatID, telegramUserID int64) bool {
	if c == nil || c.store == nil {
		return false
	}
	group, ok, err := c.store.ManagedGroupByChatID(ctx, chatID)
	if err != nil {
		c.log().Warn("ManagedGroupByChatID for join request failed", "chat_id", chatID, "error", err)
		return false
	}
	if !ok {
		return false
	}
	creator, creatorFound, err := c.store.Creator(ctx, group.CreatorID)
	if err != nil {
		c.log().Warn("Creator for join request failed", "creator_id", group.CreatorID, "error", err)
		return false
	}
	if !creatorFound || !creator.BlocklistSyncEnabled {
		return false
	}
	identity, found, err := c.store.UserIdentity(ctx, telegramUserID)
	if err != nil {
		c.log().Warn("UserIdentity for join request failed", "telegram_user_id", telegramUserID, "error", err)
		return false
	}
	if !found {
		return false
	}
	blocked, err := c.store.IsCreatorBlocked(ctx, group.CreatorID, identity.TwitchUserID)
	if err != nil {
		c.log().Warn("IsCreatorBlocked for join request failed", "creator_id", group.CreatorID, "twitch_user_id", identity.TwitchUserID, "error", err)
		return false
	}
	return blocked
}

func (c *Bot) applyTrackedMemberTag(ctx context.Context, group core.ManagedGroup, telegramUserID int64) {
	if c == nil || c.memberTagSync == nil || !group.MemberTagSyncEnabled {
		return
	}
	if err := c.memberTagSync.ApplyTrackedMemberTag(ctx, group, telegramUserID); err != nil {
		if core.IsMemberTagSyncDisabledError(err) {
			return
		}
		c.log().Warn("apply tracked member tag failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
	}
}

func (c *Bot) applyUntrackedMemberTag(ctx context.Context, group core.ManagedGroup, telegramUserID int64) {
	if c == nil || c.memberTagSync == nil || !group.MemberTagSyncEnabled {
		return
	}
	if err := c.memberTagSync.ApplyUntrackedMemberTag(ctx, group, telegramUserID); err != nil {
		if core.IsMemberTagSyncDisabledError(err) {
			return
		}
		c.log().Warn("apply untracked member tag failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
	}
}

const (
	resultSaveFailed          = "save_failed"
	resultStoreFailed         = "store_failed"
	resultTokenExchangeFailed = "token_exchange_failed"
	resultUserInfoFailed      = "userinfo_failed"
	resultLoadStatusFailed    = "load_status_failed"
	resultScopeMissing        = "scope_missing"
	resultSuccess             = "success"
)

var errReconnectNotificationSend = errors.New("send reconnect-required notification")

const telegramEventSubFollowUpTimeout = 30 * time.Second

// HandleSubscriptionStart cancels any pending grace window synchronously and
// dispatches proactive invite DMs in the background so EventSub webhooks can
// acknowledge Twitch quickly without being cancelled if Twitch disconnects.
func (c *Bot) HandleSubscriptionStart(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, _ string) error {
	ctx = events.WithForegroundOperationContext(ctx, "eventsub_subscription_start")
	if c.viewerAccess == nil || c.store == nil {
		return nil
	}
	telegramUserID, found, err := c.store.ResolveTelegramUserIDByTwitch(ctx, twitchUserID)
	if err != nil {
		return fmt.Errorf("resolve telegram user by twitch: %w", err)
	}
	if !found {
		c.log().Debug("skip subscription start dm for unlinked twitch user", "broadcaster_id", broadcasterID, "twitch_user_id", twitchUserID)
		return nil
	}
	if c.subscriptionEnd != nil {
		if err := c.subscriptionEnd.CancelGrace(ctx, broadcasterID, twitchUserID); err != nil {
			c.log().Warn("cancel subscription-end grace failed", "broadcaster_id", broadcasterID, "twitch_user_id", twitchUserID, "error", err)
		}
	}
	if c.godAccess != nil && c.godAccess.IsGodTelegramUser(telegramUserID) {
		return nil
	}

	c.runBackground(context.WithoutCancel(ctx), func(bgCtx context.Context) {
		followCtx, cancel := context.WithTimeout(bgCtx, telegramEventSubFollowUpTimeout)
		defer cancel()
		c.sendSubscriptionStartDM(followCtx, broadcasterID, broadcasterLogin, telegramUserID)
	})
	return nil
}

func (c *Bot) sendSubscriptionStartDM(ctx context.Context, broadcasterID, broadcasterLogin string, telegramUserID int64) {
	access, err := c.viewerAccess.LoadAccessForCreator(ctx, broadcasterID, telegramUserID)
	if err != nil {
		c.log().Warn("load viewer access for subscription start dm failed", "broadcaster_id", broadcasterID, "telegram_user_id", telegramUserID, "error", err)
		return
	}
	if !access.HasIdentity || len(access.Targets.JoinLinks) == 0 {
		return
	}

	lang := "en"
	if access.Identity.Language != "" {
		lang = i18n.NormalizeLanguage(access.Identity.Language)
	}
	creatorName := broadcasterLogin
	if creatorName == "" && len(access.Targets.ActiveCreatorNames) > 0 {
		creatorName = access.Targets.ActiveCreatorNames[0]
	}
	targets := access.Targets
	if len(targets.ActiveCreatorNames) == 0 && strings.TrimSpace(creatorName) != "" {
		targets.ActiveCreatorNames = []string{creatorName}
	}
	view := buildSubscriptionStartView(lang, access.Identity, creatorName, targets)
	if messageID := c.sendMsg(ctx, telegramUserID, view.text, &view.opts); messageID == 0 {
		c.log().Warn("send subscription start dm failed", "broadcaster_id", broadcasterID, "telegram_user_id", telegramUserID)
	}
}

// HandleSubscriptionEnd records subscription revocation state and performs
// immediate-mode group kicks synchronously (so access revocation cannot be
// dropped during deploy shutdown), while dispatching best-effort Telegram DMs
// in the background so EventSub webhook replies stay fast.
func (c *Bot) HandleSubscriptionEnd(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string) error {
	return c.runSubscriptionEnd(ctx, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin, false)
}

// HandleReconciledSubscriptionEnd enforces a lapsed subscriber detected during
// periodic reconciliation without mutating the subscriber set (preventing races
// with concurrent channel.subscribe events) and returns any kick/untrack errors.
func (c *Bot) HandleReconciledSubscriptionEnd(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string) error {
	return c.runSubscriptionEnd(ctx, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin, true)
}

func (c *Bot) runSubscriptionEnd(ctx context.Context, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin string, fromReconcile bool) error {
	op := "eventsub_subscription_end"
	if fromReconcile {
		op = "reconcile_subscription_end"
	}
	ctx = events.WithForegroundOperationContext(ctx, op)
	var (
		res usecase.SubscriptionEndResult
		err error
	)
	if fromReconcile {
		res, err = c.subscriptionEnd.PrepareFromReconcile(ctx, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin)
	} else {
		res, err = c.subscriptionEnd.Prepare(ctx, broadcasterID, broadcasterLogin, twitchUserID, twitchLogin)
	}
	if err != nil {
		c.log().Warn("process subscription end failed", "from_reconcile", fromReconcile, "error", err)
		return fmt.Errorf("prepare subscription end: %w", err)
	}
	if !res.Prepared.Found {
		return nil
	}

	prepared := res.Prepared
	var trackedSet map[int64]struct{}
	if c.store != nil && prepared.TelegramUserID != 0 {
		if trackedIDs, trackErr := c.store.ListTrackedGroupIDsForUser(ctx, prepared.TelegramUserID); trackErr == nil {
			trackedSet = make(map[int64]struct{}, len(trackedIDs))
			for _, id := range trackedIDs {
				trackedSet[id] = struct{}{}
			}
		}
	}
	if len(prepared.ImmediateGroupChatIDs) > 0 {
		var kickErrs []error
		for _, groupChatID := range prepared.ImmediateGroupChatIDs {
			if err := c.KickFromGroup(ctx, groupChatID, prepared.TelegramUserID, core.KickReasonSubscriptionEnd); err != nil {
				c.log().Warn("kickFromGroup failed", "telegram_user_id", prepared.TelegramUserID, "group_chat_id", groupChatID, "error", err)
				kickErrs = append(kickErrs, fmt.Errorf("kick group %d: %w", groupChatID, err))
				continue
			}
			if c.store != nil {
				if err := c.store.RemoveTrackedGroupMember(ctx, groupChatID, prepared.TelegramUserID); err != nil {
					c.log().Warn("remove tracked member after immediate sub-end kick failed", "telegram_user_id", prepared.TelegramUserID, "group_chat_id", groupChatID, "error", err)
					kickErrs = append(kickErrs, fmt.Errorf("untrack group %d: %w", groupChatID, err))
				}
			}
		}
		if len(kickErrs) > 0 {
			if fromReconcile {
				return errors.Join(kickErrs...)
			}
			// If no grace buckets were scheduled either, avoid sending a
			// misleading immediate-revocation DM when every kick failed.
			if len(prepared.GraceBuckets) == 0 {
				return nil
			}
		}
	}

	if len(prepared.ImmediateGroupChatIDs) == 0 && len(prepared.GraceBuckets) == 0 {
		return nil
	}

	c.runBackground(context.WithoutCancel(ctx), func(bgCtx context.Context) {
		followCtx, cancel := context.WithTimeout(bgCtx, telegramEventSubFollowUpTimeout)
		defer cancel()
		c.sendSubscriptionEndDM(followCtx, prepared, trackedSet)
	})
	return nil
}

func (c *Bot) sendSubscriptionEndDM(ctx context.Context, prepared core.PreparedEnd, trackedSet map[int64]struct{}) {
	now := c.clock()
	if len(prepared.GraceBuckets) > 0 {
		buckets := append([]core.GraceBucket(nil), prepared.GraceBuckets...)
		slices.SortFunc(buckets, func(a, b core.GraceBucket) int {
			if a.DueAt.Before(b.DueAt) {
				return -1
			}
			if a.DueAt.After(b.DueAt) {
				return 1
			}
			return strings.Compare(string(a.Grace), string(b.Grace))
		})
		graceUntil := buckets[0].DueAt

		type bucketDisplay struct {
			dueAt time.Time
			names []string
		}
		var activeBuckets []bucketDisplay
		for _, bucket := range buckets {
			names := c.resolveManagedGroupNames(ctx, filterTrackedChatIDs(bucket.ChatIDs, trackedSet))
			if len(names) > 0 {
				activeBuckets = append(activeBuckets, bucketDisplay{dueAt: bucket.DueAt, names: names})
			}
		}
		var details []ui.DetailItem
		if removedNames := c.resolveManagedGroupNames(ctx, filterTrackedChatIDs(prepared.ImmediateGroupChatIDs, trackedSet)); len(removedNames) > 0 {
			details = append(details, ui.DetailItem{
				Label:     i18n.Translate(prepared.Language, labelRemovedImmediately) + ":",
				ValueHTML: ui.EscapeHTML(formatAffectedGroupNames(removedNames)),
			})
		}
		if len(activeBuckets) == 1 {
			details = append(details, ui.DetailItem{
				Label:     i18n.Translate(prepared.Language, labelAffectedGroups) + ":",
				ValueHTML: ui.EscapeHTML(formatAffectedGroupNames(activeBuckets[0].names)),
			})
		} else {
			for _, b := range activeBuckets {
				details = append(details, ui.DetailItem{
					Label:     fmt.Sprintf(i18n.Translate(prepared.Language, labelGraceBucket), graceRemainingHours(b.dueAt, now)) + ":",
					ValueHTML: ui.EscapeHTML(formatAffectedGroupNames(b.names)),
				})
			}
		}
		view := buildSubscriptionGraceStartViewWithDetails(prepared.Language, prepared.BroadcasterLogin, graceUntil, now, details)
		c.sendMsg(ctx, prepared.TelegramUserID, view.text, &view.opts)
		return
	}

	groupNames := c.resolveManagedGroupNames(ctx, filterTrackedChatIDs(prepared.ImmediateGroupChatIDs, trackedSet))
	view := buildSubscriptionEndView(prepared.Language, prepared.BroadcasterLogin, groupNames)
	c.sendMsg(ctx, prepared.TelegramUserID, view.text, &view.opts)
}

func filterTrackedChatIDs(chatIDs []int64, trackedSet map[int64]struct{}) []int64 {
	if len(chatIDs) == 0 || trackedSet == nil {
		return chatIDs
	}
	out := make([]int64, 0, len(chatIDs))
	for _, id := range chatIDs {
		if _, ok := trackedSet[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

func (c *Bot) verifyTokenSecret() string {
	if c == nil {
		return ""
	}
	if tok := strings.TrimSpace(c.cfg.TelegramBotToken); tok != "" {
		return tok
	}
	if c.tg != nil {
		return strings.TrimSpace(c.tg.Token())
	}
	return ""
}

func (c *Bot) verifyGroupToken(chatID, telegramUserID int64) string {
	secret := c.verifyTokenSecret()
	if secret == "" || chatID == 0 || telegramUserID == 0 {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(mac, "imsub:verify:%d:%d", chatID, telegramUserID)
	return hex.EncodeToString(mac.Sum(nil)[:8])
}

func (c *Bot) validVerifyGroupToken(chatID, telegramUserID int64, sig string) bool {
	expected := c.verifyGroupToken(chatID, telegramUserID)
	if expected == "" || len(sig) != len(expected) {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(expected))
}

func (c *Bot) resolveManagedGroupNames(ctx context.Context, chatIDs []int64) []string {
	if c == nil || c.store == nil || len(chatIDs) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(chatIDs))
	names := make([]string, 0, len(chatIDs))
	for _, chatID := range chatIDs {
		if chatID == 0 {
			continue
		}
		if _, dup := seen[chatID]; dup {
			continue
		}
		seen[chatID] = struct{}{}
		group, ok, err := c.store.ManagedGroupByChatID(ctx, chatID)
		if err != nil || !ok {
			continue
		}
		if name := strings.TrimSpace(group.GroupName); name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
