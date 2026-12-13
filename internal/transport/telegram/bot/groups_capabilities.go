package bot

import (
	"context"
	"errors"
	"fmt"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoutil"
)

type botGroupCapabilities struct {
	isAdmin            bool
	canInviteUsers     bool
	canRestrictMembers bool
	canManageTags      bool
}

var errTelegramBotNotConfigured = errors.New("telegram bot not configured")

func (c botGroupCapabilities) evaluation() groupCapabilityEvaluation {
	if !c.isAdmin {
		return groupCapabilityEvaluation{botMissing: true}
	}
	return groupCapabilityEvaluation{
		canInviteUsers:   c.canInviteUsers,
		canRestrictUsers: c.canRestrictMembers,
		canManageTags:    c.canManageTags,
	}
}

func (c *Bot) groupBootstrapSupport(ctx context.Context, group core.ManagedGroup) (bool, string) {
	caps, err := c.loadBotGroupCapabilities(ctx, group.ChatID)
	if err != nil {
		c.log().Warn("group mtproto bootstrap support check failed; proceeding", "chat_id", group.ChatID, "creator_id", group.CreatorID, "error", err)
		return true, ""
	}
	return bootstrapSupportForCapabilities(caps.evaluation(), group.Policy)
}

func bootstrapSupportForCapabilities(caps groupCapabilityEvaluation, policy core.GroupPolicy) (bool, string) {
	if caps.botMissing {
		return false, "bot_missing"
	}
	if !caps.canInviteUsers {
		return false, "bot_no_invite_rights"
	}
	if policy == core.GroupPolicyKick && !caps.canRestrictUsers {
		return false, "bot_no_restrict_rights"
	}
	return true, ""
}

func formatGroupSettingWarnings(lang string, issues []string) string {
	return renderWarningBlock(i18n.Translate(lang, msgGroupWarnSettingsIntro), issues)
}

type groupSettingsEvaluation struct {
	botCapabilities groupCapabilityEvaluation
	isPublic        bool
	joinByRequest   bool
	untrackedCount  int
}

type groupCapabilityEvaluation struct {
	botMissing       bool
	canInviteUsers   bool
	canRestrictUsers bool
	canManageTags    bool
}

type membershipCapabilitySnapshot struct {
	isAdmin            bool
	canInviteUsers     bool
	canRestrictMembers bool
	canManageTags      bool
}

func (s membershipCapabilitySnapshot) healthy() bool {
	return s.isAdmin && s.canInviteUsers && s.canRestrictMembers
}

func capabilitiesFromChatMember(member telego.ChatMember) membershipCapabilitySnapshot {
	switch m := member.(type) {
	case *telego.ChatMemberOwner:
		return membershipCapabilitySnapshot{isAdmin: true, canInviteUsers: true, canRestrictMembers: true, canManageTags: true}
	case *telego.ChatMemberAdministrator:
		return membershipCapabilitySnapshot{
			isAdmin:            true,
			canInviteUsers:     m.CanInviteUsers,
			canRestrictMembers: m.CanRestrictMembers,
			canManageTags:      m.CanManageTags,
		}
	default:
		return membershipCapabilitySnapshot{}
	}
}

func (s membershipCapabilitySnapshot) missingRequiredPermissions() []string {
	if !s.isAdmin {
		return []string{"admin", "invite", "restrict"}
	}
	var out []string
	if !s.canInviteUsers {
		out = append(out, "invite")
	}
	if !s.canRestrictMembers {
		out = append(out, "restrict")
	}
	return out
}

func (e groupCapabilityEvaluation) issues(lang string) []string {
	if e.botMissing {
		return []string{i18n.Translate(lang, msgGroupWarnBotNotAdmin)}
	}

	var issues []string
	if !e.canInviteUsers {
		issues = append(issues, i18n.Translate(lang, msgGroupWarnBotNoInvite))
	}
	if !e.canRestrictUsers {
		issues = append(issues, i18n.Translate(lang, msgGroupWarnBotNoRestrict))
	}
	return issues
}

func (e groupSettingsEvaluation) issues(lang string) []string {
	issues := e.botCapabilities.issues(lang)
	if e.isPublic {
		issues = append(issues, i18n.Translate(lang, msgGroupWarnPublic))
	}
	if !e.joinByRequest {
		issues = append(issues, i18n.Translate(lang, msgGroupWarnJoinByReq))
	}
	if e.untrackedCount > 0 {
		issues = append(issues, fmt.Sprintf(i18n.Translate(lang, msgGroupWarnUntrackedUsers), e.untrackedCount))
	}
	return issues
}

// InspectGroupHealth queries Telegram for the group's privacy flags and the
// bot's current admin capabilities for display in settings views.
func (c *Bot) InspectGroupHealth(ctx context.Context, chatID int64) (core.GroupHealth, error) {
	if c.tg == nil {
		return core.GroupHealth{}, errTelegramBotNotConfigured
	}
	caps, err := c.loadBotGroupCapabilities(ctx, chatID)
	if err != nil {
		return core.GroupHealth{}, err
	}
	if c.tgLimiter != nil {
		if waitErr := c.tgLimiter.Wait(ctx, chatID); waitErr != nil {
			return core.GroupHealth{}, fmt.Errorf("wait get chat: %w", waitErr)
		}
	}
	chat, err := c.tg.GetChat(ctx, &telego.GetChatParams{ChatID: telegoutil.ID(chatID)})
	if err != nil {
		return core.GroupHealth{}, fmt.Errorf("get chat: %w", err)
	}
	return core.GroupHealth{
		IsAdmin:            caps.isAdmin,
		CanInviteUsers:     caps.canInviteUsers,
		CanRestrictMembers: caps.canRestrictMembers,
		CanManageTags:      caps.canManageTags,
		IsPublic:           chat.Username != "" || len(chat.ActiveUsernames) > 0,
		JoinByRequest:      chat.JoinByRequest,
	}, nil
}

func (c *Bot) evaluateGroupSettings(ctx context.Context, chatID int64) groupSettingsEvaluation {
	if waitErr := c.tgLimiter.Wait(ctx, chatID); waitErr != nil {
		c.log().Warn("GetChat rate limit wait failed", "error", waitErr)
		return groupSettingsEvaluation{}
	}
	chat, err := c.tg.GetChat(ctx, &telego.GetChatParams{ChatID: telegoutil.ID(chatID)})
	if err != nil {
		c.log().Warn("GetChat for group settings check failed", "chat_id", chatID, "error", err)
		return groupSettingsEvaluation{}
	}

	return groupSettingsEvaluation{
		botCapabilities: c.evaluateBotGroupCapabilities(ctx, chatID),
		isPublic:        chat.Username != "" || len(chat.ActiveUsernames) > 0,
		joinByRequest:   chat.JoinByRequest,
		untrackedCount:  c.countUntrackedMembers(ctx, chatID),
	}
}

func (c *Bot) evaluateBotGroupCapabilities(ctx context.Context, chatID int64) groupCapabilityEvaluation {
	caps, err := c.loadBotGroupCapabilities(ctx, chatID)
	if err != nil {
		c.log().Warn("load bot group capabilities failed", "chat_id", chatID, "error", err)
		return groupCapabilityEvaluation{botMissing: true}
	}
	return caps.evaluation()
}

func (c *Bot) loadBotGroupCapabilities(ctx context.Context, chatID int64) (botGroupCapabilities, error) {
	if c.tg == nil {
		return botGroupCapabilities{}, errTelegramBotNotConfigured
	}
	me, err := c.tg.GetMe(ctx)
	if err != nil {
		return botGroupCapabilities{}, fmt.Errorf("get bot profile: %w", err)
	}
	if c.tgLimiter != nil {
		if waitErr := c.tgLimiter.Wait(ctx, chatID); waitErr != nil {
			return botGroupCapabilities{}, fmt.Errorf("wait get chat member: %w", waitErr)
		}
	}
	member, err := c.tg.GetChatMember(ctx, &telego.GetChatMemberParams{
		ChatID: telegoutil.ID(chatID),
		UserID: me.ID,
	})
	if err != nil {
		return botGroupCapabilities{}, fmt.Errorf("get bot chat member: %w", err)
	}

	switch m := member.(type) {
	case *telego.ChatMemberOwner:
		return botGroupCapabilities{isAdmin: true, canInviteUsers: true, canRestrictMembers: true, canManageTags: true}, nil
	case *telego.ChatMemberAdministrator:
		return botGroupCapabilities{
			isAdmin:            true,
			canInviteUsers:     m.CanInviteUsers,
			canRestrictMembers: m.CanRestrictMembers,
			canManageTags:      m.CanManageTags,
		}, nil
	default:
		return botGroupCapabilities{}, nil
	}
}

func (c *Bot) countUntrackedMembers(ctx context.Context, chatID int64) int {
	count, err := c.store.CountUntrackedGroupMembers(ctx, chatID)
	if err == nil {
		return count
	}
	c.log().Warn("CountUntrackedGroupMembers failed, falling back to estimate", "chat_id", chatID, "error", err)
	return c.estimateExistingNonAdminMembers(ctx, chatID)
}

func (c *Bot) estimateExistingNonAdminMembers(ctx context.Context, chatID int64) int {
	if waitErr := c.tgLimiter.Wait(ctx, chatID); waitErr != nil {
		c.log().Warn("GetChatMemberCount rate limit wait failed", "error", waitErr)
		return 0
	}
	total, err := c.tg.GetChatMemberCount(ctx, &telego.GetChatMemberCountParams{ChatID: telegoutil.ID(chatID)})
	if err != nil || total == nil {
		c.log().Warn("GetChatMemberCount failed", "chat_id", chatID, "error", err)
		return 0
	}
	if waitErr := c.tgLimiter.Wait(ctx, chatID); waitErr != nil {
		c.log().Warn("GetChatAdministrators rate limit wait failed", "error", waitErr)
		return 0
	}
	admins, err := c.tg.GetChatAdministrators(ctx, &telego.GetChatAdministratorsParams{ChatID: telegoutil.ID(chatID)})
	if err != nil {
		c.log().Warn("GetChatAdministrators failed", "chat_id", chatID, "error", err)
		return 0
	}
	untracked := *total - len(admins)
	if untracked < 0 {
		return 0
	}
	return untracked
}
