package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"

	"imsub/internal/events"
	"imsub/internal/transport/telegram"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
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
	RichMessage        *telego.InputRichMessage
	DisablePreview     bool
	EnablePreview      bool
	MessageThreadID    int
	ReplyToMessageID   int
}

// Client wraps Telegram send/edit/delete/callback operations with limiter and
// error-tolerant behavior.
type Client struct {
	bot     *telego.Bot
	api     telegoapi.Caller
	limiter limiter
	logger  *slog.Logger
	events  events.EventSink
}

const telegramCallbackAnswerMaxRunes = 200

var errTelegramAPIUnsuccessfulResponse = errors.New("telegram API returned an unsuccessful response")

// New creates a Telegram client wrapper with optional logger fallback.
func New(bot *telego.Bot, lim limiter, logger *slog.Logger, callers ...telegoapi.Caller) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	apiCaller := telegoapi.Caller(telegoapi.DefaultFastHTTPCaller)
	if len(callers) > 0 && callers[0] != nil {
		apiCaller = callers[0]
	}
	return &Client{
		bot:     bot,
		api:     apiCaller,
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

// Send sends a Telegram message and returns its message ID, or 0 on failure.
func (c *Client) Send(ctx context.Context, chatID int64, text string, opts *MessageOptions) int {
	if c == nil || c.bot == nil {
		return 0
	}
	if opts != nil && opts.RichMessage != nil {
		return c.sendRich(ctx, chatID, opts)
	}
	text = transformOutgoingText(text, opts)
	params := tu.Message(tu.ID(chatID), text)
	params.WithParseMode(telego.ModeHTML)
	params.WithLinkPreviewOptions(&telego.LinkPreviewOptions{IsDisabled: true})
	if opts != nil {
		if opts.Markup != nil {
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
		if opts.ReplyToMessageID > 0 {
			params.WithReplyParameters((&telego.ReplyParameters{}).
				WithMessageID(opts.ReplyToMessageID).
				WithAllowSendingWithoutReply())
		}
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Send message rate limit wait failed", "chat_id", chatID, "error", err)
			return 0
		}
	}
	msg, err := c.bot.SendMessage(ctx, params)
	if err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Send message failed", "chat_id", chatID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "send_message", err)
		return 0
	}
	if msg == nil {
		return 0
	}
	return msg.MessageID
}

func (c *Client) sendRich(ctx context.Context, chatID int64, opts *MessageOptions) int {
	params := &telego.SendRichMessageParams{
		ChatID:      tu.ID(chatID),
		RichMessage: *opts.RichMessage,
	}
	if opts.Markup != nil {
		params.ReplyMarkup = opts.Markup
	}
	if opts.MessageThreadID > 0 {
		params.MessageThreadID = opts.MessageThreadID
	}
	if opts.ReplyToMessageID > 0 {
		params.ReplyParameters = (&telego.ReplyParameters{}).
			WithMessageID(opts.ReplyToMessageID).
			WithAllowSendingWithoutReply()
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Send rich message rate limit wait failed", "chat_id", chatID, "error", err)
			return 0
		}
	}
	msg, err := c.bot.SendRichMessage(ctx, params)
	if err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Send rich message failed", "chat_id", chatID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "send_rich_message", err)
		return 0
	}
	if msg == nil {
		return 0
	}
	return msg.MessageID
}

// Edit edits a Telegram message in place and returns the edited message ID, or 0 on failure.
func (c *Client) Edit(ctx context.Context, chatID int64, messageID int, text string, opts *MessageOptions) int {
	if c == nil || c.bot == nil {
		return 0
	}
	text = transformOutgoingText(text, opts)
	params := &telego.EditMessageTextParams{
		ChatID:             tu.ID(chatID),
		MessageID:          messageID,
		Text:               text,
		ParseMode:          telego.ModeHTML,
		LinkPreviewOptions: &telego.LinkPreviewOptions{IsDisabled: true},
	}
	if opts != nil {
		if opts.RichMessage != nil {
			params.Text = ""
			params.ParseMode = ""
			params.RichMessage = opts.RichMessage
		}
		if opts.Markup != nil {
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
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Edit message rate limit wait failed", "chat_id", chatID, "error", err)
			return 0
		}
	}
	_, err := c.bot.EditMessageText(ctx, params)
	if err != nil {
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
	if messageID != 0 {
		if c == nil || c.bot == nil {
			return messageID
		}
		return c.Edit(ctx, chatID, messageID, text, opts)
	}
	return c.Send(ctx, chatID, text, opts)
}

// SendEphemeral sends a message visible only to receiverUserID and returns its
// ephemeral message ID, or 0 when Telegram does not create the message.
func (c *Client) SendEphemeral(
	ctx context.Context,
	chatID, receiverUserID int64,
	callbackQueryID string,
	replaceCallbackMessage bool,
	text string,
	opts *MessageOptions,
) int {
	if c == nil || c.bot == nil || receiverUserID <= 0 || int64(int(receiverUserID)) != receiverUserID {
		return 0
	}
	ephemeral := &telego.EphemeralMessageParameters{
		ReceiverUserID:              int(receiverUserID),
		CallbackQueryID:             strings.TrimSpace(callbackQueryID),
		ReplaceCallbackQueryMessage: replaceCallbackMessage,
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Send ephemeral message rate limit wait failed", "chat_id", chatID, "receiver_user_id", receiverUserID, "error", err)
			return 0
		}
	}
	var (
		msg    *telego.Message
		err    error
		method string
	)
	if opts != nil && opts.RichMessage != nil {
		method = "send_rich_message_ephemeral"
		params := &telego.SendRichMessageParams{
			ChatID:                     tu.ID(chatID),
			RichMessage:                *opts.RichMessage,
			EphemeralMessageParameters: ephemeral,
			MessageThreadID:            opts.MessageThreadID,
		}
		if opts.Markup != nil {
			params.ReplyMarkup = opts.Markup
		}
		msg, err = c.bot.SendRichMessage(ctx, params)
	} else {
		method = "send_message_ephemeral"
		text = transformOutgoingText(text, opts)
		params := tu.Message(tu.ID(chatID), text).
			WithParseMode(telego.ModeHTML).
			WithEphemeralMessageParameters(ephemeral)
		if opts != nil {
			if opts.Markup != nil {
				params.WithReplyMarkup(opts.Markup)
			}
			if opts.DisableHTML {
				params.ParseMode = ""
			}
			if opts.MessageThreadID > 0 {
				params.WithMessageThreadID(opts.MessageThreadID)
			}
		}
		msg, err = c.bot.SendMessage(ctx, params)
	}
	if err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Send ephemeral message failed", "chat_id", chatID, "receiver_user_id", receiverUserID, "error", err)
		}
		c.emitTelegramAPIError(ctx, method, err)
		return 0
	}
	if msg == nil {
		return 0
	}
	return msg.EphemeralMessageID
}

// EditEphemeral edits an ephemeral text or rich message and returns its ID on success.
func (c *Client) EditEphemeral(
	ctx context.Context,
	chatID, receiverUserID int64,
	ephemeralMessageID int,
	text string,
	opts *MessageOptions,
) int {
	if c == nil || c.bot == nil || receiverUserID <= 0 || ephemeralMessageID <= 0 {
		return 0
	}
	text = transformOutgoingText(text, opts)
	params := &telego.EditEphemeralMessageTextParams{
		ChatID:             tu.ID(chatID),
		ReceiverUserID:     receiverUserID,
		EphemeralMessageID: ephemeralMessageID,
		Text:               text,
		ParseMode:          telego.ModeHTML,
	}
	if opts != nil {
		params.ReplyMarkup = opts.Markup
		if opts.DisableHTML {
			params.ParseMode = ""
		}
		if opts.RichMessage != nil {
			params.Text = ""
			params.ParseMode = ""
			params.RichMessage = opts.RichMessage
		}
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			return 0
		}
	}
	if err := c.bot.EditEphemeralMessageText(ctx, params); err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Edit ephemeral message failed", "chat_id", chatID, "receiver_user_id", receiverUserID, "ephemeral_message_id", ephemeralMessageID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "edit_ephemeral_message_text", err)
		return 0
	}
	return ephemeralMessageID
}

// EditEphemeralMedia replaces an ephemeral message with media and returns its
// ID on success. Telego 1.12.1 does not mark these parameters as file-compatible,
// so uploads use an explicit multipart request until the generated SDK is fixed.
func (c *Client) EditEphemeralMedia(
	ctx context.Context,
	chatID, receiverUserID int64,
	ephemeralMessageID int,
	media telego.InputMedia,
	markup *telego.InlineKeyboardMarkup,
) int {
	if c == nil || c.bot == nil || receiverUserID <= 0 || ephemeralMessageID <= 0 || media == nil {
		return 0
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			return 0
		}
	}

	stagedMedia, files := stageEphemeralMediaUploads(media)
	if len(files) == 0 {
		err := c.bot.EditEphemeralMessageMedia(ctx, &telego.EditEphemeralMessageMediaParams{
			ChatID:             tu.ID(chatID),
			ReceiverUserID:     receiverUserID,
			EphemeralMessageID: ephemeralMessageID,
			Media:              media,
			ReplyMarkup:        markup,
		})
		if err != nil {
			c.handleEditEphemeralMediaError(ctx, chatID, receiverUserID, ephemeralMessageID, err)
			return 0
		}
		return ephemeralMessageID
	}

	params, err := ephemeralMediaMultipartParams(chatID, receiverUserID, ephemeralMessageID, stagedMedia, markup)
	if err == nil {
		var request *telegoapi.RequestData
		request, err = (telegoapi.DefaultConstructor{}).MultipartRequest(params, files)
		if err == nil {
			var response *telegoapi.Response
			response, err = c.api.Call(
				ctx,
				"https://api.telegram.org/bot"+c.bot.Token()+"/editEphemeralMessageMedia",
				request,
			)
			if err == nil && (response == nil || !response.Ok) {
				if response != nil && response.Error != nil {
					err = response.Error
				} else {
					err = errTelegramAPIUnsuccessfulResponse
				}
			}
		}
	}
	if err != nil {
		c.handleEditEphemeralMediaError(ctx, chatID, receiverUserID, ephemeralMessageID, err)
		return 0
	}
	return ephemeralMessageID
}

func (c *Client) handleEditEphemeralMediaError(
	ctx context.Context, chatID, receiverUserID int64, ephemeralMessageID int, err error,
) {
	if !telegram.IsForbidden(err) {
		c.logger.Warn("Edit ephemeral message media failed", "chat_id", chatID, "receiver_user_id", receiverUserID,
			"ephemeral_message_id", ephemeralMessageID, "error", err)
	}
	c.emitTelegramAPIError(ctx, "edit_ephemeral_message_media", err)
}

func ephemeralMediaMultipartParams(
	chatID, receiverUserID int64,
	ephemeralMessageID int,
	media telego.InputMedia,
	markup *telego.InlineKeyboardMarkup,
) (map[string]string, error) {
	mediaJSON, err := json.Marshal(media)
	if err != nil {
		return nil, fmt.Errorf("marshal ephemeral media: %w", err)
	}
	params := map[string]string{
		"chat_id":              strconv.FormatInt(chatID, 10),
		"receiver_user_id":     strconv.FormatInt(receiverUserID, 10),
		"ephemeral_message_id": strconv.Itoa(ephemeralMessageID),
		"media":                string(mediaJSON),
	}
	if markup != nil {
		markupJSON, marshalErr := json.Marshal(markup)
		if marshalErr != nil {
			return nil, fmt.Errorf("marshal ephemeral reply markup: %w", marshalErr)
		}
		params["reply_markup"] = string(markupJSON)
	}
	return params, nil
}

func stageEphemeralMediaUploads(media telego.InputMedia) (telego.InputMedia, map[string]telegoapi.NamedReader) {
	files := make(map[string]telegoapi.NamedReader)
	stage := func(file telego.InputFile) telego.InputFile {
		if file.File == nil {
			return file
		}
		name := file.File.Name()
		files[name] = file.File
		return tu.FileFromID("attach://" + name)
	}
	stageThumbnail := func(file *telego.InputFile) *telego.InputFile {
		if file == nil {
			return nil
		}
		staged := stage(*file)
		return &staged
	}

	switch value := media.(type) {
	case *telego.InputMediaAnimation:
		staged := *value
		staged.Media, staged.Thumbnail = stage(staged.Media), stageThumbnail(staged.Thumbnail)
		return &staged, files
	case *telego.InputMediaAudio:
		staged := *value
		staged.Media, staged.Thumbnail = stage(staged.Media), stageThumbnail(staged.Thumbnail)
		return &staged, files
	case *telego.InputMediaDocument:
		staged := *value
		staged.Media, staged.Thumbnail = stage(staged.Media), stageThumbnail(staged.Thumbnail)
		return &staged, files
	case *telego.InputMediaLivePhoto:
		staged := *value
		staged.Media = stage(staged.Media)
		return &staged, files
	case *telego.InputMediaPhoto:
		staged := *value
		staged.Media = stage(staged.Media)
		return &staged, files
	case *telego.InputMediaVideo:
		staged := *value
		staged.Media, staged.Thumbnail = stage(staged.Media), stageThumbnail(staged.Thumbnail)
		return &staged, files
	default:
		return media, files
	}
}

// DeleteEphemeral removes an ephemeral message before it expires.
func (c *Client) DeleteEphemeral(ctx context.Context, chatID, receiverUserID int64, ephemeralMessageID int) {
	if c == nil || c.bot == nil || receiverUserID <= 0 || ephemeralMessageID <= 0 {
		return
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			return
		}
	}
	err := c.bot.DeleteEphemeralMessage(ctx, &telego.DeleteEphemeralMessageParams{
		ChatID:             tu.ID(chatID),
		ReceiverUserID:     receiverUserID,
		EphemeralMessageID: ephemeralMessageID,
	})
	if err != nil {
		if !telegram.IsBadRequest(err) && !telegram.IsForbidden(err) {
			c.logger.Warn("Delete ephemeral message failed", "chat_id", chatID, "receiver_user_id", receiverUserID, "ephemeral_message_id", ephemeralMessageID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "delete_ephemeral_message", err)
	}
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

// SendDraft streams a partial message draft to a private chat.
// The draft is shown as a typing indicator with text that updates in place.
func (c *Client) SendDraft(ctx context.Context, chatID int64, draftID int, text string, opts *MessageOptions) {
	if c == nil || c.bot == nil {
		return
	}
	text = transformOutgoingText(text, opts)
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, chatID); err != nil {
			c.logger.Warn("Send draft rate limit wait failed", "chat_id", chatID, "error", err)
			return
		}
	}
	params := &telego.SendMessageDraftParams{
		ChatID:    chatID,
		DraftID:   draftID,
		Text:      text,
		ParseMode: telego.ModeHTML,
	}
	if opts != nil {
		if opts.DisableHTML {
			params.ParseMode = ""
		}
		if opts.MessageThreadID > 0 {
			params.MessageThreadID = opts.MessageThreadID
		}
	}
	if err := c.bot.SendMessageDraft(ctx, params); err != nil {
		if !telegram.IsForbidden(err) {
			c.logger.Warn("Send draft failed", "chat_id", chatID, "draft_id", draftID, "error", err)
		}
		c.emitTelegramAPIError(ctx, "send_message_draft", err)
	}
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
