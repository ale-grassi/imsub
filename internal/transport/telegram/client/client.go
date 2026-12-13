package client

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"unicode/utf8"

	"imsub/internal/events"
	"imsub/internal/transport/telegram"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

type limiter interface {
	Wait(ctx context.Context, chatID int64) error
}

type namedBytesReader struct {
	*bytes.Reader
	name string
}

func (r namedBytesReader) Name() string { return r.name }

// MessageOptions configures send/edit operations.
type MessageOptions struct {
	DisableHTML        bool
	DisableCustomEmoji bool
	Markup             *telego.InlineKeyboardMarkup
	// RichMessage sends or edits a Bot API 10.3+ rich message instead of a
	// standard text message while preserving ReplyMarkup, EphemeralUserID, and
	// EphemeralStrict behavior.
	RichMessage *telego.InputRichMessage
	// ReplyMarkup sends any Telegram ReplyMarkup (e.g. ReplyKeyboardMarkup or
	// ReplyKeyboardRemove). When set on Send, it takes precedence over Markup.
	ReplyMarkup               telego.ReplyMarkup
	DisablePreview            bool
	EnablePreview             bool
	MessageThreadID           int
	ReplyToMessageID          int
	ReplyToEphemeralMessageID int
	// EphemeralUserID sends a Bot API 10.2 ephemeral message visible only to
	// this Telegram user. Send returns 0 for ephemeral messages so their
	// separate EphemeralMessageID namespace cannot be passed to Edit/Delete.
	EphemeralUserID int64
	// EphemeralStrict disables the public-message fallback when Telegram
	// rejects an ephemeral send (e.g. offline recipient or unsupported chat),
	// and suppresses the send entirely when EphemeralUserID <= 0.
	EphemeralStrict bool
}

// Client wraps Telegram send/edit/delete/callback operations with limiter and
// error-tolerant behavior.
type Client struct {
	bot     *telego.Bot
	limiter limiter
	logger  *slog.Logger
	events  events.EventSink
}

const telegramCallbackAnswerMaxRunes = 200

// New creates a Telegram client wrapper with optional logger fallback.
func New(bot *telego.Bot, lim limiter, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	return &Client{
		bot:     bot,
		limiter: lim,
		logger:  logger,
	}
}

// SetObserver configures the optional event sink used for telemetry projection.
func (c *Client) SetObserver(sink events.EventSink) {
	if c == nil {
		return
	}
	c.events = events.EnsureSink(sink)
}

func (c *Client) emitTelegramAPIError(ctx context.Context, method string, err error) {
	if c == nil || c.events == nil || err == nil {
		return
	}
	c.events.Emit(ctx, events.Event{
		Name: events.NameTelegramAPIError,
		Fields: map[string]string{
			"method": method,
			"reason": normalizeTelegramAPIErrorReason(err),
		},
	})
}

func normalizeTelegramAPIErrorReason(err error) string {
	if err == nil {
		return "unknown"
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	switch {
	case strings.Contains(msg, "message_too_long"):
		return "message_too_long"
	case strings.Contains(msg, "too many requests"), strings.Contains(msg, "retry after"):
		return "rate_limited"
	case strings.Contains(msg, "forbidden"):
		return "forbidden"
	case strings.Contains(msg, "bad request"):
		return "bad_request"
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return "timeout"
	default:
		return "unknown"
	}
}

func isEphemeralSendRejected(err error) bool {
	if normalizeTelegramAPIErrorReason(err) != "bad_request" {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "ephemeral") ||
		strings.Contains(msg, "not enough rights") ||
		strings.Contains(msg, "chat_admin_required")
}

// Send sends a Telegram message and returns its message ID, or 0 on failure or
// when sending an ephemeral message (whose ID lives in a separate namespace).
func (c *Client) Send(ctx context.Context, chatID int64, text string, opts *MessageOptions) int {
	messageID, _ := c.SendWithStatus(ctx, chatID, text, opts)
	return messageID
}

// SendWithStatus sends a Telegram message and returns its editable message ID
// along with whether Telegram accepted the send. For Bot API 10.2 ephemeral
// messages, ok is true while messageID is 0 because ephemeral IDs live in a
// separate namespace that cannot be passed to Edit or Delete.
func (c *Client) SendWithStatus(ctx context.Context, chatID int64, text string, opts *MessageOptions) (int, bool) {
	if c == nil || c.bot == nil {
		return 0, false
	}
	if opts != nil && opts.EphemeralStrict && opts.EphemeralUserID <= 0 {
		c.logger.Debug("Strict ephemeral send skipped; missing receiver user ID", "chat_id", chatID)
		return 0, false
	}
	if opts != nil && opts.RichMessage != nil {
		return c.sendRichWithStatus(ctx, chatID, opts)
	}
	text = transformOutgoingText(text, opts)
	params := tu.Message(tu.ID(chatID), text)
	params.WithParseMode(telego.ModeHTML)
	params.WithLinkPreviewOptions(&telego.LinkPreviewOptions{IsDisabled: true})
	if opts != nil {
		if opts.ReplyMarkup != nil {
			params.WithReplyMarkup(opts.ReplyMarkup)
		} else if opts.Markup != nil {
			params.WithReplyMarkup(opts.Markup)
		}
		if opts.DisableHTML {
			params.ParseMode = ""
		}
		if opts.EnablePreview && !opts.DisablePreview {
			params.WithLinkPreviewOptions(&telego.LinkPreviewOptions{IsDisabled: false})
		} else if opts.DisablePreview {
			params.WithLinkPreviewOptions(&telego.LinkPreviewOptions{IsDisabled: true})
		}
		if opts.MessageThreadID > 0 {
			params.WithMessageThreadID(opts.MessageThreadID)
		}
		if opts.ReplyToEphemeralMessageID > 0 && opts.EphemeralUserID > 0 {
			params.WithReplyParameters((&telego.ReplyParameters{}).
				WithEphemeralMessageID(opts.ReplyToEphemeralMessageID))
		} else if opts.ReplyToMessageID > 0 {
			rp := (&telego.ReplyParameters{}).WithMessageID(opts.ReplyToMessageID)
			if opts.EphemeralUserID <= 0 {
				rp.WithAllowSendingWithoutReply()
			}
			params.WithReplyParameters(rp)
		}
		if opts.EphemeralUserID > 0 {
			params.WithEphemeralMessageParameters((&telego.EphemeralMessageParameters{}).
				WithReceiverUserID(int(opts.EphemeralUserID)))
		}
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Send message rate limit wait failed", "chat_id", chatID, "error", err)
			return 0, false
		}
	}
	msg, err := c.bot.SendMessage(ctx, params)
	if err != nil && params.EphemeralMessageParameters != nil && isEphemeralSendRejected(err) {
		if opts.EphemeralStrict {
			c.logger.Debug("Strict ephemeral send rejected; skipping public fallback", "chat_id", chatID, "receiver_user_id", opts.EphemeralUserID, "error", err)
			return 0, false
		}
		c.logger.Debug("Ephemeral send rejected; retrying as standard message", "chat_id", chatID, "receiver_user_id", opts.EphemeralUserID, "error", err)
		params.EphemeralMessageParameters = nil
		if opts.ReplyToEphemeralMessageID > 0 {
			params.ReplyParameters = nil
		}
		if c.limiter != nil {
			if waitErr := c.limiter.Wait(ctx, chatID); waitErr != nil {
				c.logger.Warn("Send message fallback rate limit wait failed", "chat_id", chatID, "error", waitErr)
				return 0, false
			}
		}
		msg, err = c.bot.SendMessage(ctx, params)
	}
	if err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Send message failed", "chat_id", chatID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "send_message", err)
		return 0, false
	}
	if msg == nil {
		return 0, false
	}
	return msg.MessageID, true
}

func (c *Client) sendRichWithStatus(ctx context.Context, chatID int64, opts *MessageOptions) (int, bool) {
	rich := *opts.RichMessage
	if rich.HTML != "" {
		rich.HTML = transformOutgoingRichHTML(rich.HTML, opts)
	}
	params := &telego.SendRichMessageParams{
		ChatID:      tu.ID(chatID),
		RichMessage: rich,
	}
	if opts.ReplyMarkup != nil {
		params.ReplyMarkup = opts.ReplyMarkup
	} else if opts.Markup != nil {
		params.ReplyMarkup = opts.Markup
	}
	if opts.MessageThreadID > 0 {
		params.MessageThreadID = opts.MessageThreadID
	}
	if opts.ReplyToEphemeralMessageID > 0 && opts.EphemeralUserID > 0 {
		params.ReplyParameters = (&telego.ReplyParameters{}).
			WithEphemeralMessageID(opts.ReplyToEphemeralMessageID)
	} else if opts.ReplyToMessageID > 0 {
		rp := (&telego.ReplyParameters{}).WithMessageID(opts.ReplyToMessageID)
		if opts.EphemeralUserID <= 0 {
			rp.WithAllowSendingWithoutReply()
		}
		params.ReplyParameters = rp
	}
	if opts.EphemeralUserID > 0 {
		params.EphemeralMessageParameters = (&telego.EphemeralMessageParameters{}).
			WithReceiverUserID(int(opts.EphemeralUserID))
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Send rich message rate limit wait failed", "chat_id", chatID, "error", err)
			return 0, false
		}
	}
	msg, err := c.bot.SendRichMessage(ctx, params)
	if err != nil && params.EphemeralMessageParameters != nil && isEphemeralSendRejected(err) {
		if opts.EphemeralStrict {
			c.logger.Debug("Strict ephemeral rich send rejected; skipping public fallback", "chat_id", chatID, "receiver_user_id", opts.EphemeralUserID, "error", err)
			return 0, false
		}
		c.logger.Debug("Ephemeral rich send rejected; retrying as standard rich message", "chat_id", chatID, "receiver_user_id", opts.EphemeralUserID, "error", err)
		params.EphemeralMessageParameters = nil
		if opts.ReplyToEphemeralMessageID > 0 {
			params.ReplyParameters = nil
		}
		if c.limiter != nil {
			if waitErr := c.limiter.Wait(ctx, chatID); waitErr != nil {
				c.logger.Warn("Send rich message fallback rate limit wait failed", "chat_id", chatID, "error", waitErr)
				return 0, false
			}
		}
		msg, err = c.bot.SendRichMessage(ctx, params)
	}
	if err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Send rich message failed", "chat_id", chatID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "send_rich_message", err)
		return 0, false
	}
	if msg == nil {
		return 0, false
	}
	return msg.MessageID, true
}

// Edit edits a Telegram message in place and returns the edited message ID, or 0 on failure.
func (c *Client) Edit(ctx context.Context, chatID int64, messageID int, text string, opts *MessageOptions) int {
	if c == nil || c.bot == nil {
		return 0
	}
	text = transformOutgoingText(text, opts)
	params := tu.EditMessageText(tu.ID(chatID), messageID, text)
	params.WithParseMode(telego.ModeHTML)
	params.WithLinkPreviewOptions(&telego.LinkPreviewOptions{IsDisabled: true})
	if opts != nil {
		if opts.RichMessage != nil {
			rich := *opts.RichMessage
			if rich.HTML != "" {
				rich.HTML = transformOutgoingRichHTML(rich.HTML, opts)
			}
			params.Text = ""
			params.ParseMode = ""
			params.LinkPreviewOptions = nil
			params.RichMessage = &rich
		}
		if opts.Markup != nil {
			params.WithReplyMarkup(opts.Markup)
		}
		if opts.DisableHTML && opts.RichMessage == nil {
			params.ParseMode = ""
		}
		if opts.RichMessage == nil {
			if opts.EnablePreview && !opts.DisablePreview {
				params.WithLinkPreviewOptions(&telego.LinkPreviewOptions{IsDisabled: false})
			} else if opts.DisablePreview {
				params.WithLinkPreviewOptions(&telego.LinkPreviewOptions{IsDisabled: true})
			}
		}
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Edit message rate limit wait failed", "chat_id", chatID, "error", err)
			return 0
		}
	}
	_, err := c.bot.EditMessageText(ctx, params)
	if err != nil {
		if telegram.IsMessageNotModified(err) {
			return messageID
		}
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Edit message failed", "message_id", messageID, "chat_id", chatID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "edit_message_text", err)
		return 0
	}
	return messageID
}

// Reply edits when messageID != 0, otherwise sends a new message.
func (c *Client) Reply(ctx context.Context, chatID int64, messageID int, text string, opts *MessageOptions) int {
	replyID, _ := c.ReplyWithStatus(ctx, chatID, messageID, text, opts)
	return replyID
}

// ReplyWithStatus edits when messageID != 0, otherwise sends a new message,
// reporting whether Telegram accepted the edit or send.
func (c *Client) ReplyWithStatus(ctx context.Context, chatID int64, messageID int, text string, opts *MessageOptions) (int, bool) {
	if messageID != 0 {
		if c == nil || c.bot == nil {
			return messageID, true
		}
		edited := c.Edit(ctx, chatID, messageID, text, opts)
		return edited, edited != 0
	}
	return c.SendWithStatus(ctx, chatID, text, opts)
}

// Delete deletes a Telegram message.
func (c *Client) Delete(ctx context.Context, chatID int64, messageID int) {
	if c == nil || c.bot == nil || chatID <= 0 || messageID <= 0 {
		return
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			return
		}
	}
	err := c.bot.DeleteMessage(ctx, &telego.DeleteMessageParams{
		ChatID:    tu.ID(chatID),
		MessageID: messageID,
	})
	if err != nil {
		if !telegram.IsBadRequest(err) && !telegram.IsForbidden(err) {
			c.logger.Warn("Delete message failed", "chat_id", chatID, "message_id", messageID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "delete_message", err)
	}
}

// SendDocument sends a small generated document to a Telegram chat.
func (c *Client) SendDocument(ctx context.Context, chatID int64, filename string, body []byte, caption string) int {
	if c == nil || c.bot == nil {
		return 0
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Send document rate limit wait failed", "chat_id", chatID, "error", err)
			return 0
		}
	}
	msg, err := c.bot.SendDocument(ctx, &telego.SendDocumentParams{
		ChatID: tu.ID(chatID),
		Document: telego.InputFile{
			File: namedBytesReader{
				Reader: bytes.NewReader(body),
				name:   filename,
			},
		},
		Caption: caption,
	})
	if err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Send document failed", "chat_id", chatID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "send_document", err)
		return 0
	}
	if msg == nil {
		return 0
	}
	return msg.MessageID
}

// AnswerCallback sends callback query acknowledgement.
func (c *Client) AnswerCallback(ctx context.Context, callbackID, text string, showAlert bool) {
	if c == nil || c.bot == nil {
		return
	}
	text, truncated, originalLen, sentLen := sanitizeCallbackAnswerText(text)
	if truncated {
		c.logger.Warn("Truncated callback answer text before Telegram API call", "method", "answer_callback_query", "original_len", originalLen, "sent_len", sentLen, "show_alert", showAlert)
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, 0); err != nil {
			c.logger.Warn("Answer callback rate limit wait failed", "error", err)
			return
		}
	}
	params := tu.CallbackQuery(callbackID)
	if text != "" {
		params.WithText(text)
	}
	if showAlert {
		params.WithShowAlert()
	}
	err := c.bot.AnswerCallbackQuery(ctx, params)
	if err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Answer callback failed", "error", err)
		}
		c.emitTelegramAPIError(ctx, "answer_callback_query", err)
	}
}

func sanitizeCallbackAnswerText(text string) (sanitized string, truncated bool, originalLen, sentLen int) {
	sanitized = strings.TrimSpace(text)
	originalLen = utf8.RuneCountInString(sanitized)
	if originalLen <= telegramCallbackAnswerMaxRunes {
		return sanitized, false, originalLen, originalLen
	}

	const ellipsis = "..."
	keepRunes := telegramCallbackAnswerMaxRunes - utf8.RuneCountInString(ellipsis)
	runes := []rune(sanitized)
	if keepRunes <= 0 {
		sanitized = string(runes[:telegramCallbackAnswerMaxRunes])
		sentLen = utf8.RuneCountInString(sanitized)
		return sanitized, true, originalLen, sentLen
	}
	sanitized = string(runes[:keepRunes]) + ellipsis
	sentLen = utf8.RuneCountInString(sanitized)
	return sanitized, true, originalLen, sentLen
}
