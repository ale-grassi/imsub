package bot

import (
	"context"
	"slices"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	tghandler "github.com/mymmrac/telego/telegohandler"
	"github.com/mymmrac/telego/telegoutil"
)

const (
	groupObserveSourceChatMember = "chat_member"
	groupObserveSourceMessage    = "message"

	groupMsgDebounceTrackedTTL   = 15 * time.Minute
	groupMsgDebounceUntrackedTTL = 30 * time.Minute
	groupMsgKickFailBackoff      = 2 * time.Minute
	maxGroupMsgDebounceEntries   = 50_000
	botCacheSweepMinInterval     = 1 * time.Minute
	groupAdminsCacheTTL          = 5 * time.Minute
	maxGroupAdminsCacheEntries   = 4096
	groupJoinNoticeTimeout       = 15 * time.Second
)

type cachedGroupAdmins struct {
	ids []int64
	at  time.Time
}

type groupMemberKey struct {
	chatID int64
	userID int64
}

type groupObserveOutcome uint8

const (
	observeOutcomeFailed groupObserveOutcome = iota
	observeOutcomeTracked
	observeOutcomeUntracked
	observeOutcomeKicked
	observeOutcomeKickFailed
	observeOutcomeAdmin
)

func (c *Bot) onMyChatMemberUpdated(ctx *tghandler.Context, update telego.ChatMemberUpdated) error {
	if update.Chat.Type == telego.ChatTypePrivate {
		return nil
	}
	c.invalidateGroupAdminsCache(update.Chat.ID)

	oldCaps := capabilitiesFromChatMember(update.OldChatMember)
	newCaps := capabilitiesFromChatMember(update.NewChatMember)
	oldStatus := ""
	if update.OldChatMember != nil {
		oldStatus = update.OldChatMember.MemberStatus()
	}
	newStatus := update.NewChatMember.MemberStatus()

	switch newStatus {
	case telego.MemberStatusMember, telego.MemberStatusAdministrator, telego.MemberStatusCreator:
		lang := i18n.NormalizeLanguage(update.From.LanguageCode)
		group, managed, err := c.store.ManagedGroupByChatID(ctx, update.Chat.ID)
		if err != nil {
			c.log().Warn("ManagedGroupByChatID for chat-member update failed", "chat_id", update.Chat.ID, "error", err)
			return nil
		}
		if managed {
			lang = c.groupChatLanguage(ctx, group.ChatID, lang)
			if oldCaps.healthy() && !newCaps.healthy() {
				c.runBackground(context.WithoutCancel(ctx), func(bg context.Context) {
					c.notifyManagedGroupPermissionsCompromised(bg, group, lang, newCaps)
				})
				return nil
			}
			if oldStatus == newStatus {
				return nil
			}
			c.runBackground(context.WithoutCancel(ctx), func(bg context.Context) {
				warnings := c.evaluateGroupSettings(bg, update.Chat.ID).issues(lang)
				if len(warnings) == 0 {
					return
				}
				view := buildGroupSettingWarningsView(lang, 0, warnings)
				view.opts.MessageThreadID = group.RegistrationThreadID
				c.sendMsg(bg, update.Chat.ID, view.text, &view.opts)
			})
			return nil
		}
		if oldStatus == newStatus {
			return nil
		}
		c.runBackground(context.WithoutCancel(ctx), func(bg context.Context) {
			view := buildGroupSetupPermissionsView(lang)
			c.sendMsg(bg, update.Chat.ID, view.text, &view.opts)
		})
	case telego.MemberStatusLeft, telego.MemberStatusBanned:
		if oldStatus == newStatus {
			return nil
		}
		c.handleBotRemovedFromManagedGroup(ctx, update.Chat.ID, newStatus)
	default:
		if oldStatus == newStatus {
			return nil
		}
	}

	return nil
}

func (c *Bot) handleBotRemovedFromManagedGroup(ctx context.Context, chatID int64, newStatus string) {
	group, ok, err := c.store.ManagedGroupByChatID(ctx, chatID)
	if err != nil {
		c.log().Warn("ManagedGroupByChatID for bot removal failed", "chat_id", chatID, "error", err)
		return
	}
	if !ok {
		return
	}
	creator, ok, err := c.store.Creator(ctx, group.CreatorID)
	if err != nil {
		c.log().Warn("Creator lookup for bot removal failed", "chat_id", chatID, "creator_id", group.CreatorID, "error", err)
		return
	}
	if !ok {
		c.log().Warn("Creator missing for managed group on bot removal", "chat_id", chatID, "creator_id", group.CreatorID)
		return
	}
	if c.groupUnregistration == nil {
		c.log().Warn("group unregistration use case unavailable for bot removal", "chat_id", chatID, "creator_id", creator.ID)
		return
	}

	res, err := c.groupUnregistration.UnregisterGroup(ctx, creator.OwnerTelegramID, chatID, core.CreatorResetKeepMembers)
	if err != nil {
		c.log().Warn("auto-unregister after bot removal failed", "chat_id", chatID, "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "new_status", newStatus, "error", err)
		return
	}
	switch res.Outcome {
	case usecase.UnregisterGroupOutcomeNotManaged:
		return
	case usecase.UnregisterGroupOutcomeNotOwner:
		c.log().Warn("auto-unregister after bot removal rejected owner", "chat_id", chatID, "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID)
		return
	case usecase.UnregisterGroupOutcomeUnregistered, usecase.UnregisterGroupOutcomeUnregisteredCleanupLag:
	default:
		c.log().Warn("auto-unregister after bot removal returned unexpected outcome", "chat_id", chatID, "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "outcome", res.Outcome)
		return
	}

	c.log().Info("auto-unregistered managed group after bot removal", "chat_id", chatID, "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "new_status", newStatus, "cleanup_failed", res.CleanupFailed)
	c.notifyOwnerGroupAutoUnregistered(ctx, creator, res.Group)
}

// NotifyGroupAutoUnregistered sends the owner DM explaining that a managed
// group was automatically unlinked after the bot was removed or lost access.
func (c *Bot) NotifyGroupAutoUnregistered(ctx context.Context, creator core.Creator, group core.ManagedGroup) {
	c.notifyOwnerGroupAutoUnregistered(ctx, creator, group)
}

func (c *Bot) notifyOwnerGroupAutoUnregistered(ctx context.Context, creator core.Creator, group core.ManagedGroup) {
	lang := "en"
	if identity, ok, err := c.store.UserIdentity(ctx, creator.OwnerTelegramID); err == nil && ok && identity.Language != "" {
		lang = identity.Language
	}
	view := buildGroupBotRemovedOwnerView(lang, group.GroupName)
	if messageID := c.sendMsg(ctx, creator.OwnerTelegramID, view.text, &view.opts); messageID == 0 {
		c.log().Warn("send auto-unregister owner notification failed", "creator_id", creator.ID, "owner_telegram_id", creator.OwnerTelegramID, "chat_id", group.ChatID)
	}
}

func (c *Bot) notifyManagedGroupPermissionsCompromised(ctx context.Context, group core.ManagedGroup, lang string, caps membershipCapabilitySnapshot) {
	ownerDMSent := false
	creator, ok, err := c.store.Creator(ctx, group.CreatorID)
	if err != nil {
		c.log().Warn("load creator for compromised group notification failed", "creator_id", group.CreatorID, "chat_id", group.ChatID, "error", err)
	} else if ok {
		ownerLang := lang
		if identity, found, identityErr := c.store.UserIdentity(ctx, creator.OwnerTelegramID); identityErr == nil && found && identity.Language != "" {
			ownerLang = identity.Language
		}
		dmView := buildGroupCompromisedOwnerView(ownerLang, group.ChatID, group.GroupName, formatMissingRequiredPermissions(ownerLang, caps), c.webAppURL())
		ownerDMSent = c.sendMsg(ctx, creator.OwnerTelegramID, dmView.text, &dmView.opts) != 0
	}

	missing := formatMissingRequiredPermissions(lang, caps)
	view := buildGroupCompromisedView(lang, missing)
	if adminIDs := c.humanGroupAdminIDs(ctx, group.ChatID, 0); len(adminIDs) > 0 {
		for _, adminID := range adminIDs {
			opts := view.opts
			opts.MessageThreadID = group.RegistrationThreadID
			opts.EphemeralUserID = adminID
			opts.EphemeralStrict = true
			c.sendMsg(ctx, group.ChatID, view.text, &opts)
		}
		return
	}
	c.log().Warn("compromised group permissions: no human admins resolved for ephemeral notice", "chat_id", group.ChatID, "owner_dm_sent", ownerDMSent)
	if !ownerDMSent {
		opts := view.opts
		opts.MessageThreadID = group.RegistrationThreadID
		c.sendMsg(ctx, group.ChatID, view.text, &opts)
	}
}

func (c *Bot) onChatMemberUpdated(ctx *tghandler.Context, update telego.ChatMemberUpdated) error {
	if IsAdmin(update.OldChatMember) || IsAdmin(update.NewChatMember) {
		c.invalidateGroupAdminsCache(update.Chat.ID)
	}
	group, ok, err := c.store.ManagedGroupByChatID(ctx, update.Chat.ID)
	if err != nil {
		c.log().Warn("ManagedGroupByChatID for chat_member failed", "chat_id", update.Chat.ID, "error", err)
		return nil
	}
	if !ok {
		return nil
	}

	memberUser := update.NewChatMember.MemberUser()
	if memberUser.IsBot || IsAdmin(update.NewChatMember) {
		return nil
	}

	c.clearGroupMessageDebounce(group.ChatID, memberUser.ID)

	if isActiveChatMember(update.NewChatMember) {
		isNewJoin := !isActiveChatMember(update.OldChatMember)
		c.observeGroupMember(ctx, group, memberUser.ID, groupObserveSourceChatMember, update.NewChatMember.MemberStatus(), telegramUserDisplayName(memberUser), isNewJoin)
		return nil
	}
	c.removeObservedGroupMember(ctx, group.ChatID, memberUser.ID)
	return nil
}

func isActiveChatMember(member telego.ChatMember) bool {
	if member == nil {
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

func (c *Bot) onGroupMessage(ctx *tghandler.Context, msg telego.Message) error {
	if msg.From == nil || msg.From.IsBot || msg.SenderChat != nil || strings.HasPrefix(msg.Text, "/") {
		return nil
	}
	group, ok, err := c.store.ManagedGroupByChatID(ctx, msg.Chat.ID)
	if err != nil {
		c.log().Warn("ManagedGroupByChatID for group message failed", "chat_id", msg.Chat.ID, "error", err)
		return nil
	}
	if !ok {
		return nil
	}
	// Successful observations are never recorded in msgDebounce for kick-policy
	// groups (only short failed-kick backoffs are), so checking the map here
	// still ensures tracked/untracked users in kick groups are never debounced
	// while avoiding repeated Telegram kick calls against unkickable users.
	if c.shouldDebounceGroupMessage(group.ChatID, msg.From.ID) {
		return nil
	}
	outcome := c.observeGroupMember(ctx, group, msg.From.ID, groupObserveSourceMessage, telego.MemberStatusMember, telegramUserDisplayName(*msg.From), false)
	switch outcome {
	case observeOutcomeKickFailed:
		c.recordGroupMessageDebounce(group.ChatID, msg.From.ID, groupMsgKickFailBackoff)
	case observeOutcomeAdmin:
		c.recordGroupMessageDebounce(group.ChatID, msg.From.ID, groupMsgDebounceTrackedTTL)
	case observeOutcomeTracked:
		if group.Policy != core.GroupPolicyKick {
			c.recordGroupMessageDebounce(group.ChatID, msg.From.ID, groupMsgDebounceTrackedTTL)
		}
	case observeOutcomeUntracked:
		if group.Policy != core.GroupPolicyKick {
			c.recordGroupMessageDebounce(group.ChatID, msg.From.ID, groupMsgDebounceUntrackedTTL)
		}
	case observeOutcomeFailed, observeOutcomeKicked:
	}
	return nil
}

func (c *Bot) shouldDebounceGroupMessage(chatID, userID int64) bool {
	if c == nil {
		return false
	}
	now := c.clock()
	key := groupMemberKey{chatID: chatID, userID: userID}
	c.msgDebounceMu.Lock()
	defer c.msgDebounceMu.Unlock()
	if c.msgDebounce == nil {
		return false
	}
	expiresAt, ok := c.msgDebounce[key]
	if !ok {
		return false
	}
	if now.Before(expiresAt) {
		return true
	}
	delete(c.msgDebounce, key)
	return false
}

func (c *Bot) recordGroupMessageDebounce(chatID, userID int64, ttl time.Duration) {
	if c == nil || ttl <= 0 {
		return
	}
	now := c.clock()
	key := groupMemberKey{chatID: chatID, userID: userID}
	c.msgDebounceMu.Lock()
	defer c.msgDebounceMu.Unlock()
	if c.msgDebounce == nil {
		c.msgDebounce = make(map[groupMemberKey]time.Time)
	}
	if _, exists := c.msgDebounce[key]; !exists && len(c.msgDebounce) >= maxGroupMsgDebounceEntries {
		if c.msgDebounceSweptAt.IsZero() || now.Sub(c.msgDebounceSweptAt) >= botCacheSweepMinInterval {
			for k, exp := range c.msgDebounce {
				if !now.Before(exp) {
					delete(c.msgDebounce, k)
				}
			}
			c.msgDebounceSweptAt = now
		}
		if len(c.msgDebounce) >= maxGroupMsgDebounceEntries {
			clear(c.msgDebounce)
		}
	}
	c.msgDebounce[key] = now.Add(ttl)
}

func (c *Bot) clearGroupMessageDebounce(chatID, userID int64) {
	if c == nil {
		return
	}
	c.msgDebounceMu.Lock()
	defer c.msgDebounceMu.Unlock()
	delete(c.msgDebounce, groupMemberKey{chatID: chatID, userID: userID})
}

func (c *Bot) groupMessageLanguage(ctx context.Context, msg telego.Message, fallback string) string {
	if msg.Chat.Type == telego.ChatTypePrivate {
		return i18n.NormalizeLanguage(fallback)
	}
	return c.groupChatLanguage(ctx, msg.Chat.ID, fallback)
}

func (c *Bot) groupChatLanguage(ctx context.Context, chatID int64, fallback string) string {
	if group, ok, err := c.store.ManagedGroupByChatID(ctx, chatID); err == nil && ok {
		if group.Language != "" {
			return i18n.NormalizeLanguage(group.Language)
		}
		if creator, creatorOK, creatorErr := c.store.Creator(ctx, group.CreatorID); creatorErr == nil && creatorOK {
			if identity, found, identityErr := c.store.UserIdentity(ctx, creator.OwnerTelegramID); identityErr == nil && identity.Language != "" && found {
				return i18n.NormalizeLanguage(identity.Language)
			}
		}
		return i18n.DefaultLanguage
	}
	return i18n.NormalizeLanguage(fallback)
}

func telegramUserDisplayName(user telego.User) string {
	if user.Username != "" {
		return "@" + user.Username
	}
	fullName := strings.TrimSpace(user.FirstName + " " + user.LastName)
	if fullName != "" {
		return fullName
	}
	return ""
}

func (c *Bot) observeGroupMember(ctx context.Context, group core.ManagedGroup, telegramUserID int64, source, status, memberLabel string, isNewJoin bool) groupObserveOutcome {
	if c.godAccess != nil && c.godAccess.IsGodTelegramUser(telegramUserID) {
		if source == groupObserveSourceMessage {
			tracked, err := c.store.IsTrackedGroupMember(ctx, group.ChatID, telegramUserID)
			if err != nil {
				c.log().Warn("IsTrackedGroupMember god access failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
				return observeOutcomeFailed
			}
			if tracked {
				return observeOutcomeTracked
			}
		}
		now := c.clock()
		if err := c.store.AddTrackedGroupMember(ctx, group.ChatID, telegramUserID, core.SourceGodList, now); err != nil {
			c.log().Warn("AddTrackedGroupMember god access failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
			return observeOutcomeFailed
		}
		return observeOutcomeTracked
	}
	tracked, err := c.store.IsTrackedGroupMember(ctx, group.ChatID, telegramUserID)
	if err != nil {
		c.log().Warn("IsTrackedGroupMember failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
		return observeOutcomeFailed
	}
	now := c.clock()
	if tracked {
		if source == groupObserveSourceMessage {
			return observeOutcomeTracked
		}
		if err := c.store.AddTrackedGroupMember(ctx, group.ChatID, telegramUserID, source, now); err != nil {
			c.log().Warn("AddTrackedGroupMember refresh failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
			return observeOutcomeFailed
		}
		c.applyTrackedMemberTag(ctx, group, telegramUserID)
		return observeOutcomeTracked
	}
	if outcome, handled := c.handleObservedUntrackedIdentity(ctx, group, telegramUserID, source, now); handled {
		return outcome
	}
	if source == groupObserveSourceMessage && c.isHumanGroupAdmin(ctx, group.ChatID, telegramUserID) {
		return observeOutcomeAdmin
	}
	if err := c.store.UpsertUntrackedGroupMember(ctx, group.ChatID, telegramUserID, source, status, now); err != nil {
		c.log().Warn("UpsertUntrackedGroupMember failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "source", source, "error", err)
		return observeOutcomeFailed
	}
	c.applyUntrackedMemberTag(ctx, group, telegramUserID)
	if group.Policy != core.GroupPolicyKick {
		if source == groupObserveSourceChatMember && isNewJoin {
			c.dispatchGroupJoinEphemeralNotices(ctx, group, telegramUserID, memberLabel, false)
		}
		return observeOutcomeUntracked
	}
	if err := c.KickFromGroup(ctx, group.ChatID, telegramUserID, core.KickReasonGroupPolicy); err != nil {
		if skipReason, ok := core.KickSkipReasonOf(err); ok && skipReason == core.KickSkipReasonTargetAdmin {
			c.invalidateGroupAdminsCache(group.ChatID)
			if rmErr := c.store.RemoveUntrackedGroupMember(ctx, group.ChatID, telegramUserID); rmErr != nil {
				c.log().Warn("RemoveUntrackedGroupMember after target_admin skip failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", rmErr)
			}
			return observeOutcomeAdmin
		}
		c.log().Warn("kick unverified group member failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "source", source, "error", err)
		return observeOutcomeKickFailed
	}
	if err := c.store.RemoveUntrackedGroupMember(ctx, group.ChatID, telegramUserID); err != nil {
		c.log().Warn("RemoveUntrackedGroupMember after kick failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
	}
	if source == groupObserveSourceChatMember && isNewJoin {
		c.dispatchGroupJoinEphemeralNotices(ctx, group, telegramUserID, memberLabel, true)
	}
	return observeOutcomeKicked
}

func (c *Bot) handleObservedUntrackedIdentity(ctx context.Context, group core.ManagedGroup, telegramUserID int64, source string, now time.Time) (groupObserveOutcome, bool) {
	creator, found, err := c.store.Creator(ctx, group.CreatorID)
	if err != nil {
		c.log().Warn("load creator for observed group member failed", "chat_id", group.ChatID, "creator_id", group.CreatorID, "telegram_user_id", telegramUserID, "error", err)
		return observeOutcomeFailed, true
	}
	if !found {
		c.log().Warn("creator missing for observed group member", "chat_id", group.ChatID, "creator_id", group.CreatorID, "telegram_user_id", telegramUserID)
		return observeOutcomeFailed, false
	}
	identity, hasIdentity, err := c.store.UserIdentity(ctx, telegramUserID)
	if err != nil {
		c.log().Warn("load user identity for observed group member failed", "chat_id", group.ChatID, "creator_id", group.CreatorID, "telegram_user_id", telegramUserID, "error", err)
		return observeOutcomeFailed, true
	}
	if !hasIdentity || identity.TwitchUserID == "" {
		return observeOutcomeFailed, false
	}
	if creator.BlocklistSyncEnabled {
		blocked, err := c.store.IsCreatorBlocked(ctx, creator.ID, identity.TwitchUserID)
		if err != nil {
			c.log().Warn("check creator blocked for observed group member failed", "chat_id", group.ChatID, "creator_id", group.CreatorID, "telegram_user_id", telegramUserID, "error", err)
			return observeOutcomeFailed, true
		}
		if blocked {
			if err := c.KickFromGroup(ctx, group.ChatID, telegramUserID, core.KickReasonBlocklist); err != nil {
				c.log().Warn("kick blocked observed group member failed", "chat_id", group.ChatID, "creator_id", group.CreatorID, "telegram_user_id", telegramUserID, "source", source, "error", err)
				return observeOutcomeKickFailed, true
			}
			if err := c.store.RemoveUntrackedGroupMember(ctx, group.ChatID, telegramUserID); err != nil {
				c.log().Warn("RemoveUntrackedGroupMember after blocklist kick failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
			}
			return observeOutcomeKicked, true
		}
	}
	subscribed, err := c.store.IsCreatorSubscriber(ctx, creator.ID, identity.TwitchUserID)
	if err != nil {
		c.log().Warn("check creator subscriber for observed group member failed", "chat_id", group.ChatID, "creator_id", group.CreatorID, "telegram_user_id", telegramUserID, "error", err)
		return observeOutcomeFailed, true
	}
	if !subscribed {
		eff := group.EffectiveSubscriptionEndGrace(creator)
		var (
			inGrace  bool
			graceErr error
		)
		if bucketChecker, ok := c.store.(interface {
			HasPendingSubscriptionEndGraceForBucket(ctx context.Context, creatorID, twitchUserID string, grace core.SubscriptionEndGrace) (bool, error)
		}); ok {
			inGrace, graceErr = bucketChecker.HasPendingSubscriptionEndGraceForBucket(ctx, creator.ID, identity.TwitchUserID, eff)
		} else if eff.Enabled() {
			if graceChecker, ok := c.store.(interface {
				HasPendingSubscriptionEndGrace(ctx context.Context, creatorID, twitchUserID string) (bool, error)
			}); ok {
				inGrace, graceErr = graceChecker.HasPendingSubscriptionEndGrace(ctx, creator.ID, identity.TwitchUserID)
			}
		}
		if graceErr != nil {
			c.log().Warn("check pending grace for observed group member failed", "chat_id", group.ChatID, "creator_id", creator.ID, "telegram_user_id", telegramUserID, "error", graceErr)
			return observeOutcomeFailed, true
		}
		if !inGrace {
			return observeOutcomeFailed, false
		}
	}
	if err := c.store.AddTrackedGroupMember(ctx, group.ChatID, telegramUserID, core.SourceObservedExistingMember, now); err != nil {
		c.log().Warn("track observed group member failed", "chat_id", group.ChatID, "creator_id", group.CreatorID, "telegram_user_id", telegramUserID, "error", err)
		return observeOutcomeFailed, true
	}
	c.applyTrackedMemberTag(ctx, group, telegramUserID)
	return observeOutcomeTracked, true
}

func (c *Bot) dispatchGroupJoinEphemeralNotices(ctx context.Context, group core.ManagedGroup, telegramUserID int64, memberLabel string, kicked bool) {
	c.runBackground(context.WithoutCancel(ctx), func(bgCtx context.Context) {
		noticeCtx, cancel := context.WithTimeout(bgCtx, groupJoinNoticeTimeout)
		defer cancel()
		c.sendGroupJoinEphemeralNotices(noticeCtx, group, telegramUserID, memberLabel, kicked)
	})
}

// sendGroupJoinEphemeralNotices notifies the unverified joining user and every
// human group administrator without posting any public message in the group:
//   - Allow & Remove after 7 days: strict-ephemeral in-group notice to the
//     joining user (with /start verify button) + strict-ephemeral in-group
//     notice to each human admin.
//   - Remove now (kicked=true): best-effort DM to the removed user +
//     strict-ephemeral in-group notice to each human admin.
func (c *Bot) sendGroupJoinEphemeralNotices(ctx context.Context, group core.ManagedGroup, telegramUserID int64, memberLabel string, kicked bool) {
	lang := c.groupChatLanguage(ctx, group.ChatID, group.Language)
	botUsername := c.BotUsername(ctx)
	verifyToken := c.verifyGroupToken(group.ChatID, telegramUserID)
	if kicked {
		dmView := buildGroupJoinNoticeUserKickDMView(lang, group.ChatID, singleManagedGroupLabel(group), botUsername, verifyToken)
		c.sendMsg(ctx, telegramUserID, dmView.text, &dmView.opts)
	} else {
		userView := buildGroupJoinNoticeUserView(lang, group.ChatID, group.Policy, botUsername, verifyToken)
		userView.opts.MessageThreadID = group.RegistrationThreadID
		userView.opts.EphemeralUserID = telegramUserID
		userView.opts.EphemeralStrict = true
		c.sendMsg(ctx, group.ChatID, userView.text, &userView.opts)
	}

	if !group.AdminJoinAlertsEnabled() {
		return
	}
	adminIDs := c.humanGroupAdminIDs(ctx, group.ChatID, telegramUserID)
	if len(adminIDs) == 0 {
		return
	}
	adminView := buildGroupJoinNoticeAdminView(lang, group.Policy, telegramUserID, memberLabel)
	for _, adminID := range adminIDs {
		opts := adminView.opts
		opts.MessageThreadID = group.RegistrationThreadID
		opts.EphemeralUserID = adminID
		opts.EphemeralStrict = true
		c.sendMsg(ctx, group.ChatID, adminView.text, &opts)
	}
}

func (c *Bot) invalidateGroupAdminsCache(chatID int64) {
	if c == nil || chatID == 0 {
		return
	}
	c.groupAdminsMu.Lock()
	delete(c.groupAdmins, chatID)
	c.groupAdminsMu.Unlock()
}

func filterExcludedUserID(ids []int64, excludeUserID int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id != excludeUserID {
			out = append(out, id)
		}
	}
	return out
}

func (c *Bot) isHumanGroupAdmin(ctx context.Context, chatID, telegramUserID int64) bool {
	if telegramUserID == 0 {
		return false
	}
	return slices.Contains(c.humanGroupAdminIDs(ctx, chatID, 0), telegramUserID)
}

func (c *Bot) humanGroupAdminIDs(ctx context.Context, chatID, excludeUserID int64) []int64 {
	if c == nil || c.tg == nil {
		return nil
	}
	now := c.clock()
	c.groupAdminsMu.RLock()
	if entry, ok := c.groupAdmins[chatID]; ok && now.Sub(entry.at) < groupAdminsCacheTTL {
		cached := entry.ids
		c.groupAdminsMu.RUnlock()
		return filterExcludedUserID(cached, excludeUserID)
	}
	c.groupAdminsMu.RUnlock()

	if c.tgLimiter != nil {
		if waitErr := c.tgLimiter.Wait(ctx, chatID); waitErr != nil {
			c.log().Warn("GetChatAdministrators rate limit wait failed", "chat_id", chatID, "error", waitErr)
			return nil
		}
	}
	admins, err := c.tg.GetChatAdministrators(ctx, &telego.GetChatAdministratorsParams{
		ChatID: telegoutil.ID(chatID),
	})
	if err != nil {
		c.log().Warn("GetChatAdministrators failed", "chat_id", chatID, "error", err)
		return nil
	}
	ids := make([]int64, 0, len(admins))
	for _, member := range admins {
		if member == nil {
			continue
		}
		user := member.MemberUser()
		if user.IsBot || user.ID == 0 {
			continue
		}
		ids = append(ids, user.ID)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)

	c.groupAdminsMu.Lock()
	if c.groupAdmins == nil {
		c.groupAdmins = make(map[int64]cachedGroupAdmins)
	}
	if len(c.groupAdmins) >= maxGroupAdminsCacheEntries {
		clear(c.groupAdmins)
	}
	c.groupAdmins[chatID] = cachedGroupAdmins{ids: ids, at: now}
	c.groupAdminsMu.Unlock()
	return filterExcludedUserID(ids, excludeUserID)
}

func (c *Bot) removeObservedGroupMember(ctx context.Context, chatID, telegramUserID int64) {
	if err := c.store.RemoveTrackedGroupMember(ctx, chatID, telegramUserID); err != nil {
		c.log().Warn("RemoveTrackedGroupMember failed", "chat_id", chatID, "telegram_user_id", telegramUserID, "error", err)
	}
	if err := c.store.RemoveUntrackedGroupMember(ctx, chatID, telegramUserID); err != nil {
		c.log().Warn("RemoveUntrackedGroupMember failed", "chat_id", chatID, "telegram_user_id", telegramUserID, "error", err)
	}
	if c.memberTagSync != nil {
		if err := c.memberTagSync.ForgetManagedTag(ctx, chatID, telegramUserID); err != nil {
			c.log().Warn("ForgetManagedTag failed", "chat_id", chatID, "telegram_user_id", telegramUserID, "error", err)
		}
	}
}

// IsAdmin reports whether member has Administrator or Creator status.
func IsAdmin(member telego.ChatMember) bool {
	if member == nil {
		return false
	}
	switch member.MemberStatus() {
	case telego.MemberStatusAdministrator, telego.MemberStatusCreator:
		return true
	}
	return false
}

func (c *Bot) onGroupMigrated(ctx *tghandler.Context, msg telego.Message) error {
	var oldChatID, newChatID int64
	switch {
	case msg.MigrateToChatID != 0:
		oldChatID = msg.Chat.ID
		newChatID = msg.MigrateToChatID
	case msg.MigrateFromChatID != 0:
		oldChatID = msg.MigrateFromChatID
		newChatID = msg.Chat.ID
	}
	if oldChatID == 0 || newChatID == 0 || oldChatID == newChatID {
		return nil
	}
	c.invalidateGroupAdminsCache(oldChatID)
	c.invalidateGroupAdminsCache(newChatID)
	migrator, ok := c.store.(interface {
		MigrateManagedGroup(ctx context.Context, oldChatID, newChatID int64) (core.ManagedGroup, bool, error)
	})
	if !ok {
		return nil
	}
	migrated, found, err := migrator.MigrateManagedGroup(ctx, oldChatID, newChatID)
	if err != nil {
		c.log().Warn("migrate managed group failed", "old_chat_id", oldChatID, "new_chat_id", newChatID, "error", err)
		return nil
	}
	if !found {
		return nil
	}
	c.msgDebounceMu.Lock()
	for k := range c.msgDebounce {
		if k.chatID == oldChatID {
			delete(c.msgDebounce, k)
		}
	}
	c.msgDebounceMu.Unlock()
	c.log().Info("migrated managed group to supergroup", "old_chat_id", oldChatID, "new_chat_id", newChatID, "creator_id", migrated.CreatorID, "group_name", migrated.GroupName)
	return nil
}
