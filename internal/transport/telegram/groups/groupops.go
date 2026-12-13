package groups

import (
	"context"
	"errors"
	"fmt"
	"imsub/internal/platform/clock"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/transport/telegram"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	tu "github.com/mymmrac/telego/telegoutil"
)

var (
	errBotNotInitialized = errors.New("telegram bot not initialized")
	errEmptyInviteLink   = errors.New("telegram returned empty invite link")
)

type limiter interface {
	Wait(ctx context.Context, chatID int64) error
}

type creatorStore interface {
	ListManagedGroups(ctx context.Context) ([]core.ManagedGroup, error)
}

// Client wraps Telegram group-level operations used by business flows.
type Client struct {
	bot       *telego.Bot
	limiter   limiter
	logger    *slog.Logger
	store     creatorStore
	events    events.EventSink
	botUserID atomic.Int64
}

// New creates a Telegram group operations client.
func New(bot *telego.Bot, lim limiter, logger *slog.Logger, store creatorStore, sink events.EventSink) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	return &Client{
		bot:     bot,
		limiter: lim,
		logger:  logger,
		store:   store,
		events:  events.EnsureSink(sink),
	}
}

// CreateInviteLink creates a single-use, join-request invite link for
// groupChatID that expires after the viewer invite-link TTL.
func (c *Client) CreateInviteLink(ctx context.Context, groupChatID int64, telegramUserID int64, name string) (string, error) {
	return c.buildInviteLink(ctx, groupChatID, fmt.Sprintf("imsub-%d-%s", telegramUserID, name), true, 0)
}

// CreateBootstrapInviteLink creates a single-use direct invite link for the MTProto bootstrap user.
func (c *Client) CreateBootstrapInviteLink(ctx context.Context, groupChatID int64) (string, error) {
	return c.buildInviteLink(ctx, groupChatID, "imsub-bootstrap", false, 1)
}

func (c *Client) buildInviteLink(ctx context.Context, groupChatID int64, linkName string, createsJoinRequest bool, memberLimit int) (string, error) {
	if c == nil || c.bot == nil {
		return "", &core.InviteLinkError{Reason: core.InviteLinkErrorReasonUnknown, Err: errBotNotInitialized}
	}
	expire := clock.Now().Add(core.ViewerInviteLinkTTL).Unix()
	if memberLimit > 0 {
		expire = clock.Now().Add(core.BootstrapInviteLinkTTL).Unix()
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, groupChatID); err != nil {
			return "", &core.InviteLinkError{
				Reason: core.InviteLinkErrorReasonRateLimited,
				Err:    fmt.Errorf("limiter wait: %w", err),
			}
		}
	}
	params := &telego.CreateChatInviteLinkParams{
		ChatID:             tu.ID(groupChatID),
		CreatesJoinRequest: createsJoinRequest,
		ExpireDate:         expire,
		Name:               linkName,
	}
	if memberLimit > 0 {
		params.MemberLimit = memberLimit
	}
	result, err := c.bot.CreateChatInviteLink(ctx, params)
	if err != nil {
		return "", &core.InviteLinkError{
			Reason: classifyInviteLinkError(err),
			Err:    fmt.Errorf("create chat invite link: %w", err),
		}
	}
	if result == nil || result.InviteLink == "" {
		return "", &core.InviteLinkError{Reason: core.InviteLinkErrorReasonUnknown, Err: errEmptyInviteLink}
	}
	return result.InviteLink, nil
}

func classifyInviteLinkError(err error) core.InviteLinkErrorReason {
	switch {
	case telegram.IsForbidden(err):
		return core.InviteLinkErrorReasonForbidden
	case telegram.IsBadRequest(err):
		return core.InviteLinkErrorReasonBadRequest
	case telegram.IsTooManyRequests(err):
		return core.InviteLinkErrorReasonRateLimited
	case err != nil && strings.Contains(strings.ToLower(err.Error()), "rate limit"):
		return core.InviteLinkErrorReasonRateLimited
	default:
		return core.InviteLinkErrorReasonUnknown
	}
}

// IsGroupMember reports whether telegramUserID is a member/admin/creator/restricted in groupChatID.
func (c *Client) IsGroupMember(ctx context.Context, groupChatID, telegramUserID int64) bool {
	if c == nil || c.bot == nil {
		return false
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, groupChatID); err != nil {
			return false
		}
	}
	member, err := c.bot.GetChatMember(ctx, &telego.GetChatMemberParams{
		ChatID: tu.ID(groupChatID),
		UserID: telegramUserID,
	})
	if err != nil {
		return false
	}
	if restricted, ok := member.(*telego.ChatMemberRestricted); ok {
		return restricted.IsMember
	}
	switch member.MemberStatus() {
	case telego.MemberStatusMember, telego.MemberStatusAdministrator, telego.MemberStatusCreator:
		return true
	}
	return false
}

// InspectBotGroupPresence checks whether the bot is still present in groupChatID.
// It returns GroupPresenceDead only when Telegram definitively reports the bot
// left/was kicked or the chat no longer exists; transient errors and supergroup
// migrations return GroupPresenceUnknown or GroupPresenceAlive so live groups
// are never accidentally unregistered.
func (c *Client) InspectBotGroupPresence(ctx context.Context, groupChatID int64) (core.GroupPresence, error) {
	if c == nil || c.bot == nil {
		return core.GroupPresenceUnknown, errBotNotInitialized
	}
	botID, err := c.resolveBotUserID(ctx)
	if err != nil {
		return core.GroupPresenceUnknown, err
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, groupChatID); err != nil {
			return core.GroupPresenceUnknown, fmt.Errorf("limiter wait for getChatMember: %w", err)
		}
	}
	member, err := c.bot.GetChatMember(ctx, &telego.GetChatMemberParams{
		ChatID: tu.ID(groupChatID),
		UserID: botID,
	})
	if err != nil {
		presence := classifyBotGroupPresenceError(err)
		if presence == core.GroupPresenceUnknown {
			return core.GroupPresenceUnknown, fmt.Errorf("get bot chat member: %w", err)
		}
		return presence, nil
	}
	if member == nil {
		return core.GroupPresenceUnknown, nil
	}
	switch member.MemberStatus() {
	case telego.MemberStatusLeft, telego.MemberStatusBanned:
		return core.GroupPresenceDead, nil
	default:
		return core.GroupPresenceAlive, nil
	}
}

func (c *Client) resolveBotUserID(ctx context.Context) (int64, error) {
	if id := c.botUserID.Load(); id > 0 {
		return id, nil
	}
	me, err := c.bot.GetMe(ctx)
	if err != nil {
		return 0, fmt.Errorf("get bot profile: %w", err)
	}
	if me == nil || me.ID <= 0 {
		return 0, errBotNotInitialized
	}
	c.botUserID.Store(me.ID)
	return me.ID, nil
}

func classifyBotGroupPresenceError(err error) core.GroupPresence {
	var apiErr *telegoapi.Error
	if !errors.As(err, &apiErr) {
		return core.GroupPresenceUnknown
	}
	if apiErr.Parameters != nil && apiErr.Parameters.MigrateToChatID != 0 {
		return core.GroupPresenceAlive
	}
	if !telegram.IsForbidden(err) && !telegram.IsBadRequest(err) {
		return core.GroupPresenceUnknown
	}
	desc := strings.ToLower(strings.TrimSpace(apiErr.Description))
	for _, needle := range []string{
		"chat not found",
		"chat_id_invalid",
		"bot was kicked",
		"bot is not a member",
		"chat was deleted",
		"group chat was deactivated",
		"channel_private",
	} {
		if strings.Contains(desc, needle) {
			return core.GroupPresenceDead
		}
	}
	return core.GroupPresenceUnknown
}

// KickFromGroup bans and immediately unbans telegramUserID from groupChatID.
func (c *Client) KickFromGroup(ctx context.Context, groupChatID int64, telegramUserID int64, reason core.KickReason) error {
	if c == nil || c.bot == nil {
		return nil
	}
	until := clock.Now().Add(60 * time.Second).Unix()
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, groupChatID); err != nil {
			c.recordKick(ctx, reason, "failed")
			return fmt.Errorf("limiter wait for ban: %w", err)
		}
	}
	err := c.bot.BanChatMember(ctx, &telego.BanChatMemberParams{
		ChatID:    tu.ID(groupChatID),
		UserID:    telegramUserID,
		UntilDate: until,
	})
	if err != nil {
		if telegram.IsForbidden(err) || telegram.IsBadRequest(err) {
			skipReason := classifyKickSkipError(err)
			c.recordKick(ctx, reason, "skipped_"+string(skipReason))
			c.recordTelegramAPIError(ctx, "ban_chat_member", string(skipReason))
			if skipReason == core.KickSkipReasonNotMember {
				c.logger.Debug("ban chat member skipped: target not in chat", "group_chat_id", groupChatID, "telegram_user_id", telegramUserID, "kick_reason", reason, "skip_reason", skipReason)
				return nil
			}
			c.logger.Warn("ban chat member skipped by telegram", "group_chat_id", groupChatID, "telegram_user_id", telegramUserID, "kick_reason", reason, "skip_reason", skipReason, "error", err)
			return &core.KickSkippedError{Reason: skipReason, Err: err}
		}
		c.recordKick(ctx, reason, "failed")
		return fmt.Errorf("ban chat member: %w", err)
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, groupChatID); err != nil {
			c.recordKick(ctx, reason, "failed")
			return fmt.Errorf("limiter wait for unban: %w", err)
		}
	}
	err = c.bot.UnbanChatMember(ctx, &telego.UnbanChatMemberParams{
		ChatID:       tu.ID(groupChatID),
		UserID:       telegramUserID,
		OnlyIfBanned: true,
	})
	if err != nil {
		if telegram.IsForbidden(err) || telegram.IsBadRequest(err) {
			c.logger.Warn("unban after kick returned permanent telegram error; treating kick as completed", "group_chat_id", groupChatID, "telegram_user_id", telegramUserID, "error", err)
			c.recordKick(ctx, reason, "ok")
			return nil
		}
		c.recordKick(ctx, reason, "failed")
		return fmt.Errorf("unban chat member: %w", err)
	}
	c.recordKick(ctx, reason, "ok")
	return nil
}

// KickDisplacedUser removes telegramUserID from every managed group.
func (c *Client) KickDisplacedUser(ctx context.Context, telegramUserID int64) {
	if c == nil || c.store == nil {
		return
	}
	groups, err := c.store.ListManagedGroups(ctx)
	if err != nil {
		c.logger.Warn("kick displaced user ListManagedGroups failed", "error", err)
		return
	}
	for _, group := range groups {
		if err := c.KickFromGroup(ctx, group.ChatID, telegramUserID, core.KickReasonDisplacedUser); err != nil {
			c.logger.Warn("kick displaced user from group failed", "group_chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
		}
	}
}

// SetMemberTag sets or clears the Telegram member tag for a regular group member.
func (c *Client) SetMemberTag(ctx context.Context, groupChatID, telegramUserID int64, tag string) error {
	if c == nil || c.bot == nil {
		return nil
	}
	if c.limiter != nil {
		if err := c.limiter.Wait(ctx, groupChatID); err != nil {
			return fmt.Errorf("limiter wait for set member tag: %w", err)
		}
	}
	err := c.bot.SetChatMemberTag(ctx, (&telego.SetChatMemberTagParams{}).
		WithChatID(tu.ID(groupChatID)).
		WithUserID(telegramUserID).
		WithTag(tag))
	if err != nil {
		return fmt.Errorf("set chat member tag: %w", err)
	}
	return nil
}

func classifyKickSkipError(err error) core.KickSkipReason {
	var apiErr *telegoapi.Error
	if !errors.As(err, &apiErr) {
		if telegram.IsForbidden(err) {
			return core.KickSkipReasonForbidden
		}
		return core.KickSkipReasonBadRequest
	}
	desc := strings.ToLower(strings.TrimSpace(apiErr.Description))
	for _, needle := range []string{
		"bot was kicked",
		"bot is not a member",
		"chat not found",
		"chat_id_invalid",
		"chat was deleted",
		"group chat was deactivated",
		"channel_private",
	} {
		if strings.Contains(desc, needle) {
			return core.KickSkipReasonChatGone
		}
	}
	for _, needle := range []string{
		"not enough rights",
		"chat_admin_required",
		"need administrator rights",
		"administrator rights",
		"right_forbidden",
		"have no rights",
	} {
		if strings.Contains(desc, needle) {
			return core.KickSkipReasonNoRights
		}
	}
	for _, needle := range []string{
		"user is an administrator",
		"can't remove chat owner",
		"can't ban chat owner",
		"can't restrict chat owner",
		"can't restrict self",
		"user_creator",
	} {
		if strings.Contains(desc, needle) {
			return core.KickSkipReasonTargetAdmin
		}
	}
	for _, needle := range []string{
		"user_not_participant",
		"user not found",
		"member not found",
		"user is not a member",
		"not a member",
		"participant_id_invalid",
		"user_id_invalid",
		"peer_id_invalid",
		"user_is_deactivated",
		"user is deactivated",
		"input_user_deactivated",
	} {
		if strings.Contains(desc, needle) {
			return core.KickSkipReasonNotMember
		}
	}
	if telegram.IsForbidden(err) {
		return core.KickSkipReasonForbidden
	}
	return core.KickSkipReasonBadRequest
}

func (c *Client) recordKick(ctx context.Context, reason core.KickReason, result string) {
	if c == nil || c.events == nil {
		return
	}
	c.events.Emit(ctx, events.Event{
		Name:    events.NameTelegramKickAction,
		Outcome: result,
		Fields: map[string]string{
			"reason": string(reason),
		},
	})
}

func (c *Client) recordTelegramAPIError(ctx context.Context, method, reason string) {
	if c == nil || c.events == nil {
		return
	}
	c.events.Emit(ctx, events.Event{
		Name: events.NameTelegramAPIError,
		Fields: map[string]string{
			"method": method,
			"reason": reason,
		},
	})
}
