package bot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/client"
	"imsub/internal/transport/telegram/ui"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	tghandler "github.com/mymmrac/telego/telegohandler"
	tu "github.com/mymmrac/telego/telegoutil"
)

const (
	msgLinkPromptHTML   = "link_prompt_html"
	msgViewerError      = "err_viewer_generic"
	msgSubStartHeading  = "sub_start_heading"
	msgSubStartBodyHTML = "sub_start_body_html"
	msgSubEndPartial    = "sub_end_partial"
	msgSubGraceStart    = "sub_grace_start"

	btnLinkTwitch = "btn_link_twitch"
	btnJoin       = "btn_join"
)

// onStartCommand handles /start (including deep links like /start creator,
// /start link, /start unlink_<chatID>, and /start group_<chatID>).
func (c *Bot) onStartCommand(ctx *tghandler.Context, msg telego.Message) error {
	lang := i18n.NormalizeLanguage(msg.From.LanguageCode)
	payload := parseStartDeepLinkPayload(msg.Text)
	switch {
	case payload == "creator":
		c.handleCreatorStart(ctx, msg.From.ID, 0, lang)
		return nil
	case payload == "link":
		c.handleCreatorLinkGroupPrompt(ctx, msg.From.ID, 0, lang)
		return nil
	case strings.HasPrefix(payload, "unlink_"):
		if chatID, err := strconv.ParseInt(strings.TrimPrefix(payload, "unlink_"), 10, 64); err == nil && chatID != 0 {
			c.replyCreatorGroupUnregisterConfirm(ctx, msg.From.ID, 0, lang, chatID)
			return nil
		}
	case strings.HasPrefix(payload, "group_"):
		if chatID, err := strconv.ParseInt(strings.TrimPrefix(payload, "group_"), 10, 64); err == nil && chatID != 0 {
			c.replyCreatorGroupSettings(ctx, msg.From.ID, 0, lang, chatID, "")
			return nil
		}
	}
	c.handleViewerStartForUser(ctx, msg.From.ID, 0, lang, msg.From.FirstName)
	return nil
}

func parseStartDeepLinkPayload(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) < 2 {
		return ""
	}
	return strings.TrimSpace(fields[1])
}

func (c *Bot) handleViewerStart(ctx context.Context, telegramUserID int64, editMsgID int, lang string) string {
	return c.handleViewerStartForUser(ctx, telegramUserID, editMsgID, lang, "")
}

func (c *Bot) handleViewerStartForUser(ctx context.Context, telegramUserID int64, editMsgID int, lang, userName string) string {
	access, err := c.viewerAccess.LoadAccess(ctx, telegramUserID)
	if err != nil {
		view := buildViewerErrorView(lang)
		c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
		return view.text
	}

	if !access.HasIdentity {
		if access.AccessMode == usecase.ViewerAccessModeGod {
			view := buildViewerGodView(lang, access.Targets)
			c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
			return ""
		}
		payload := core.OAuthStatePayload{
			Mode:            core.OAuthModeViewer,
			TelegramUserID:  telegramUserID,
			Language:        lang,
			PromptMessageID: editMsgID,
		}
		state, err := c.createOAuthState(ctx, &payload, core.OAuthStateTTL)
		if err != nil {
			view := buildViewerErrorView(lang)
			c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
			return view.text
		}
		authURL := c.oauthStartURL(state)
		view := buildViewerPromptView(lang, userName, authURL)
		if editMsgID != 0 {
			c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
			return ""
		}
		messageID := c.sendMsg(ctx, telegramUserID, view.text, &view.opts)
		if messageID == 0 {
			c.invalidateOAuthState(ctx, state)
			return ""
		}
		payload.PromptMessageID = messageID
		if err := c.store.UpdateOAuthState(ctx, state, payload, core.OAuthStateTTL); err != nil {
			c.log().Warn("updateOAuthState prompt message update failed", "error", err)
		}
		return ""
	}

	view := buildViewerLinkedView(lang, access.Identity, access.Targets)
	c.reply(ctx, telegramUserID, editMsgID, view.text, &view.opts)
	return ""
}

// HandleViewerOAuthCallback executes viewer OAuth callback side effects and notifications.
func (c *Bot) HandleViewerOAuthCallback(ctx context.Context, code string, payload core.OAuthStatePayload, lang string) (label string, twitchDisplayName string, err error) {
	res, flowErr := c.viewerOAuth.Complete(ctx, code, payload, lang)
	if flowErr != nil {
		view := buildViewerErrorView(lang)
		wrappedErr := fmt.Errorf("viewer unexpected fail: %w", flowErr)
		var fe *core.FlowError
		if errors.As(flowErr, &fe) {
			switch fe.Kind {
			case core.KindTokenExchange:
				wrappedErr = fmt.Errorf("viewer token exchange failed: %w", flowErr)
			case core.KindUserInfo:
				wrappedErr = fmt.Errorf("viewer user info failed: %w", flowErr)
			case core.KindSave:
				wrappedErr = fmt.Errorf("viewer save failed: %w", flowErr)
			case core.KindScopeMissing, core.KindStore:
				wrappedErr = fmt.Errorf("viewer other fail: %w", flowErr)
			case core.KindCreatorMismatch:
				wrappedErr = fmt.Errorf("viewer creator mismatch fail: %w", flowErr)
			}
		}
		c.sendMsg(ctx, payload.TelegramUserID, view.text, &view.opts)
		return res.ResultLabel, "", wrappedErr
	}
	if res.DisplacedUserID != 0 {
		c.kickDisplacedUser(ctx, res.DisplacedUserID)
	}
	if payload.PromptMessageID != 0 {
		c.deleteMessage(ctx, payload.TelegramUserID, payload.PromptMessageID)
	}

	access, buildErr := c.viewerAccess.LoadAccess(ctx, payload.TelegramUserID)
	if buildErr != nil {
		c.log().Warn("load viewer access failed after viewer oauth callback", "telegram_user_id", payload.TelegramUserID, "error", buildErr)
		view := buildViewerErrorView(lang)
		c.sendMsg(ctx, payload.TelegramUserID, view.text, &view.opts)
		return resultLoadStatusFailed, res.TwitchDisplayName, fmt.Errorf("load viewer access: %w", buildErr)
	}
	view := buildViewerLinkedView(lang, access.Identity, access.Targets)
	c.reply(ctx, payload.TelegramUserID, 0, view.text, &view.opts)

	return res.ResultLabel, res.TwitchDisplayName, nil
}

func buildViewerPromptView(lang, userName, authURL string) sharedView {
	displayName := strings.TrimSpace(userName)
	if displayName == "" {
		displayName = i18n.Translate(lang, msgUserGenericName)
	}

	return sharedView{
		text: fmt.Sprintf(i18n.Translate(lang, msgLinkPromptHTML), html.EscapeString(displayName)),
		opts: client.MessageOptions{
			Markup: tu.InlineKeyboard(
				tu.InlineKeyboardRow(ui.LinkButton(i18n.Translate(lang, btnLinkTwitch), authURL)),
				tu.InlineKeyboardRow(ui.CopyLinkButton(i18n.Translate(lang, btnCopyAuthLink), authURL)),
			),
		},
	}
}

func buildViewerLinkedView(lang string, identity core.UserIdentity, targets core.JoinTargets) sharedView {
	joinActions := viewerJoinActionGroups(targets, lang)
	emoji, title, _ := splitScreenText(i18n.Translate(lang, "linked_status_heading_html"))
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
			{TextHTML: ui.TrustedHTML(ui.LinkedStatusDetailsHTML(lang, targets.ActiveCreatorNames, len(joinActions) > 0))},
		},
		Actions:        append(joinActions, viewerMainMenuActionGroups(lang)...),
		DisablePreview: true,
	}))
}

func viewerJoinActionGroups(targets core.JoinTargets, lang string) []ui.ActionGroup {
	groups := make([]ui.ActionGroup, 0, len(targets.JoinLinks))
	for _, link := range targets.JoinLinks {
		btnText := link.CreatorName + " - " + link.GroupName
		groups = append(groups, ui.ActionGroup{Items: []ui.ActionItem{{
			Kind:        ui.ActionKindURL,
			Label:       fmt.Sprintf(i18n.Translate(lang, btnJoin), btnText),
			Target:      link.InviteLink,
			IconEmojiID: iconExternalLink,
			Available:   true,
		}}})
	}
	return groups
}

func viewerMainMenuActionGroups(lang string) []ui.ActionGroup {
	return []ui.ActionGroup{
		{Items: []ui.ActionItem{{
			Kind:        ui.ActionKindCallback,
			Label:       i18n.Translate(lang, "btn_refresh"),
			Target:      viewerRefreshCallback(),
			IconEmojiID: iconRefresh,
			Available:   true,
		}}},
		{Items: []ui.ActionItem{{
			Kind:        ui.ActionKindCallback,
			Label:       i18n.Translate(lang, "btn_reset"),
			Target:      resetOpenCallback(),
			IconEmojiID: iconManage,
			Available:   true,
		}}},
	}
}
