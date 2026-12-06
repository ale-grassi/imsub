package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"imsub/internal/platform/clock"

	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/ui"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

const (
	msgExportSentHTML   = "export_sent_html"
	msgExportFailedHTML = "export_failed_html"
	btnExportData       = "btn_export_data"
)

func (c *Bot) exportMyData(ctx context.Context, telegramUserID int64, lang string) callbackFeedback {
	if c.privacy == nil {
		return callbackAlert(i18n.Translate(lang, msgExportFailedHTML))
	}
	exportData, err := c.privacy.Export(ctx, telegramUserID)
	if err != nil {
		c.log().Warn("privacy export failed", "telegram_user_id", telegramUserID, "error", err)
		return callbackAlert(i18n.Translate(lang, msgExportFailedHTML))
	}
	body, err := json.MarshalIndent(exportData, "", "  ")
	if err != nil {
		c.log().Warn("privacy export marshal failed", "telegram_user_id", telegramUserID, "error", err)
		return callbackAlert(i18n.Translate(lang, msgExportFailedHTML))
	}
	filename := fmt.Sprintf("imsub-export-%d-%s.json", telegramUserID, clock.Now().UTC().Format("20060102T150405Z"))
	view := buildPrivacyExportView(lang, filename, body)
	if c.telegramClient.Send(ctx, telegramUserID, view.text, &view.opts) == 0 {
		// Fall back to standard SendDocument if Rich Message upload fails so
		// GDPR data export remains reliable on every client/API version.
		if c.telegramClient.SendDocument(ctx, telegramUserID, filename, body, "") == 0 {
			return callbackAlert(i18n.Translate(lang, msgExportFailedHTML))
		}
	}
	return callbackAlert(i18n.Translate(lang, msgExportSentHTML))
}

func buildPrivacyExportView(lang, filename string, body []byte) sharedView {
	message := i18n.Translate(lang, msgExportSentHTML)
	return sharedViewFromRendered(ui.RenderScreen(ui.Screen{
		Rich: true,
		Body: []ui.BodySection{{TextHTML: ui.EscapeHTML(message)}},
		RichBlocks: []telego.InputRichBlock{
			tu.RichBlockParagraph(tu.RichTextPlain(message)),
		},
		Documents: []ui.DocumentSection{{
			File:    tu.FileFromBytes(body, filename),
			Caption: filename,
		}},
	}))
}
