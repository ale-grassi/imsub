package bot

import (
	"context"
	"fmt"
	"html"
	"strings"
	"unicode"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/ui"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	tghandler "github.com/mymmrac/telego/telegohandler"
)

const (
	msgReportPromptTitle       = "report_prompt_title"
	msgReportPromptBody        = "report_prompt_body_html"
	msgReportSavedTitle        = "report_saved_title"
	msgReportSavedBody         = "report_saved_body_html"
	msgReportCancelledHTML     = "report_cancelled_html"
	msgReportEmptyHTML         = "report_empty_html"
	msgReportTooLongHTML       = "report_too_long_html"
	msgReportRateLimited       = "report_rate_limited_html"
	msgReportErrorHTML         = "report_error_html"
	msgCbReportNothingToCancel = "cb_report_nothing_to_cancel"

	labelReportID   = "label_report_id"
	btnCancel       = "btn_cancel"
	btnSendFeedback = "btn_send_feedback"
)

// onReportCommand handles /report (both inline `/report <message>` and interactive `/report`).
func (c *Bot) onReportCommand(ctx *tghandler.Context, msg telego.Message) error {
	lang := i18n.NormalizeLanguage(msg.From.LanguageCode)
	if c.feedback == nil {
		view := buildReportErrorView(lang)
		c.sendMsg(ctx, msg.Chat.ID, view.text, &view.opts)
		return nil
	}
	remainder := extractCommandRemainder(msg.Text)
	if remainder == "" {
		c.startInteractiveReport(ctx, msg.From.ID, 0, lang)
		return nil
	}
	c.submitFeedbackMessage(ctx, msg.From.ID, 0, lang, remainder, false)
	return nil
}

func (c *Bot) handleReportCallback(ctx context.Context, userID int64, editMsgID int, lang string, action callbackAction) callbackFeedback {
	if c.feedback == nil {
		view := buildReportErrorView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return noCallbackFeedback()
	}
	switch action.verb {
	case callbackVerbOpen:
		// Open as a fresh prompt so /info remains readable above.
		c.startInteractiveReport(ctx, userID, 0, lang)
		return noCallbackFeedback()
	case callbackVerbCancel:
		wasPending, err := c.feedback.ConsumePending(ctx, userID)
		if err != nil {
			c.log().Warn("cancel interactive feedback failed", "telegram_user_id", userID, "error", err)
			view := buildReportErrorView(lang)
			c.reply(ctx, userID, editMsgID, view.text, &view.opts)
			return noCallbackFeedback()
		}
		if !wasPending {
			return callbackAck(i18n.Translate(lang, msgCbReportNothingToCancel))
		}
		view := buildReportCancelledView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return noCallbackFeedback()
	case callbackVerbRefresh, callbackVerbReconnect, callbackVerbPick, callbackVerbBack, callbackVerbMenu, callbackVerbExecute, callbackVerbExport, callbackVerbVerify:
		c.log().Warn("unsupported report callback verb", "telegram_user_id", userID, "verb", action.verb)
		return noCallbackFeedback()
	default:
		c.log().Warn("unsupported report callback verb", "telegram_user_id", userID, "verb", action.verb)
		return noCallbackFeedback()
	}
}

func (c *Bot) startInteractiveReport(ctx context.Context, userID int64, editMsgID int, lang string) {
	allowed, err := c.feedback.StartInteractive(ctx, userID)
	if err != nil {
		c.log().Warn("start interactive feedback failed", "telegram_user_id", userID, "error", err)
		view := buildReportErrorView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	if !allowed {
		view := buildReportRateLimitedView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	view := buildReportPromptView(lang)
	c.reply(ctx, userID, editMsgID, view.text, &view.opts)
}

func (c *Bot) clearPendingReport(ctx context.Context, userID int64) {
	if c == nil || c.feedback == nil || userID <= 0 {
		return
	}
	if err := c.feedback.CancelInteractive(ctx, userID); err != nil {
		c.log().Debug("clear pending feedback failed", "telegram_user_id", userID, "error", err)
	}
}

func (c *Bot) handlePendingReportMessage(ctx context.Context, msg telego.Message, lang string) bool {
	if c == nil || c.feedback == nil || msg.From == nil {
		return false
	}
	trimmedText := strings.TrimSpace(msg.Text)
	if strings.HasPrefix(trimmedText, "/") {
		c.clearPendingReport(ctx, msg.From.ID)
		return false
	}
	raw := trimmedText
	if raw == "" {
		raw = strings.TrimSpace(msg.Caption)
		if strings.HasPrefix(raw, "/") {
			if !isReportSlashCommand(raw) {
				c.clearPendingReport(ctx, msg.From.ID)
				return false
			}
			raw = extractCommandRemainder(raw)
		}
	}
	pending, err := c.feedback.ConsumePending(ctx, msg.From.ID)
	if err != nil {
		c.log().Warn("consume pending feedback failed", "telegram_user_id", msg.From.ID, "error", err)
		return false
	}
	if !pending {
		return false
	}
	c.submitFeedbackMessage(ctx, msg.From.ID, 0, lang, raw, true)
	return true
}

func isReportSlashCommand(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	const prefix = "/report"
	if !strings.HasPrefix(lower, prefix) {
		return false
	}
	if len(lower) == len(prefix) {
		return true
	}
	next := lower[len(prefix)]
	return next == '@' || unicode.IsSpace(rune(next))
}

func (c *Bot) submitFeedbackMessage(ctx context.Context, userID int64, editMsgID int, lang, rawText string, interactive bool) {
	res, err := c.feedback.Submit(ctx, userID, lang, rawText)
	if err != nil {
		c.log().Warn("submit feedback failed", "telegram_user_id", userID, "error", err)
		view := buildReportErrorView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
		return
	}
	switch res.Outcome {
	case usecase.FeedbackOutcomeSubmitted:
		view := buildReportSavedView(lang, res.Report.ID)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
	case usecase.FeedbackOutcomeEmpty:
		if interactive {
			if allowed, armErr := c.feedback.StartInteractive(ctx, userID); armErr != nil {
				c.log().Warn("re-arm interactive feedback after empty failed", "telegram_user_id", userID, "error", armErr)
			} else if !allowed {
				view := buildReportRateLimitedView(lang)
				c.reply(ctx, userID, editMsgID, view.text, &view.opts)
				return
			}
			view := buildReportEmptyView(lang)
			c.reply(ctx, userID, editMsgID, view.text, &view.opts)
			return
		}
		c.startInteractiveReport(ctx, userID, editMsgID, lang)
	case usecase.FeedbackOutcomeTooLong:
		withCancel := interactive
		if interactive {
			if allowed, armErr := c.feedback.StartInteractive(ctx, userID); armErr != nil {
				c.log().Warn("re-arm interactive feedback after too_long failed", "telegram_user_id", userID, "error", armErr)
			} else if !allowed {
				view := buildReportRateLimitedView(lang)
				c.reply(ctx, userID, editMsgID, view.text, &view.opts)
				return
			}
		}
		view := buildReportTooLongView(lang, withCancel)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
	case usecase.FeedbackOutcomeRateLimited:
		view := buildReportRateLimitedView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
	case usecase.FeedbackOutcomeFailed:
		view := buildReportErrorView(lang)
		c.reply(ctx, userID, editMsgID, view.text, &view.opts)
	}
}

func extractCommandRemainder(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	idx := strings.IndexFunc(trimmed, unicode.IsSpace)
	if idx < 0 {
		return ""
	}
	return strings.TrimSpace(trimmed[idx+1:])
}

func buildReportPromptView(lang string) sharedView {
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich: true,
		Header: ui.HeaderSection{
			Emoji:    "💬",
			Title:    i18n.Translate(lang, msgReportPromptTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgReportPromptBody)),
		},
		Actions: []ui.ActionGroup{{Items: []ui.ActionItem{
			callbackActionItem(i18n.Translate(lang, btnCancel), reportCancelCallback()),
		}}},
		DisablePreview: true,
	}))
}

func buildReportSavedView(lang, reportID string) sharedView {
	var details []ui.DetailItem
	if id := strings.TrimSpace(reportID); id != "" {
		details = []ui.DetailItem{{
			Label:     i18n.Translate(lang, labelReportID) + ":",
			ValueHTML: ui.TrustedHTML("<code>" + html.EscapeString(id) + "</code>"),
		}}
	}
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich:           true,
		DetailsAsTable: true,
		Header: ui.HeaderSection{
			Emoji:    "✅",
			Title:    i18n.Translate(lang, msgReportSavedTitle),
			BodyHTML: ui.TrustedHTML(i18n.Translate(lang, msgReportSavedBody)),
		},
		Details:        ui.DetailsSection{Items: details},
		DisablePreview: true,
	}))
}

func buildReportCancelledView(lang string) sharedView {
	return sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, msgReportCancelledHTML)), nil, nil, true)
}

func buildReportEmptyView(lang string) sharedView {
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(i18n.Translate(lang, msgReportEmptyHTML)),
		[]ui.ActionGroup{{Items: []ui.ActionItem{
			callbackActionItem(i18n.Translate(lang, btnCancel), reportCancelCallback()),
		}}},
		nil,
		true,
	)
}

func buildReportTooLongView(lang string, withCancel bool) sharedView {
	var actions []ui.ActionGroup
	if withCancel {
		actions = []ui.ActionGroup{{Items: []ui.ActionItem{
			callbackActionItem(i18n.Translate(lang, btnCancel), reportCancelCallback()),
		}}}
	}
	return sharedScreenViewFromHTML(
		ui.TrustedHTML(fmt.Sprintf(i18n.Translate(lang, msgReportTooLongHTML), core.MaxFeedbackMessageRunes)),
		actions,
		nil,
		true,
	)
}

func buildReportRateLimitedView(lang string) sharedView {
	return sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, msgReportRateLimited)), nil, nil, true)
}

func buildReportErrorView(lang string) sharedView {
	return sharedScreenViewFromHTML(ui.TrustedHTML(i18n.Translate(lang, msgReportErrorHTML)), nil, nil, true)
}
