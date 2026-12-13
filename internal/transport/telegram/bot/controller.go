package bot

import (
	"context"
	"fmt"
	"imsub/internal/platform/clock"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"
	"imsub/internal/platform/config"
	"imsub/internal/platform/ratelimit"
	"imsub/internal/transport/telegram/client"
	telegramgroups "imsub/internal/transport/telegram/groups"
	"imsub/internal/usecase"

	"github.com/mymmrac/telego"
	tghandler "github.com/mymmrac/telego/telegohandler"
)

const (
	// General.
	msgErrLoadStatus   = "err_load_status"
	msgUserGenericName = "user_generic_name"

	// Help commands.
	msgCmdHelp        = "cmd_help"
	msgCmdHelpBoth    = "cmd_help_both"
	msgCmdHelpCreator = "cmd_help_creator"
	msgCmdHelpViewer  = "cmd_help_viewer"

	// Info command.
	msgCmdInfoHTML = "cmd_info_html"

	// Group registration.
	msgGroupNotGroup              = "group_not_group"
	msgGroupNotAdmin              = "group_not_admin"
	msgGroupNotCreator            = "group_not_creator"
	msgGroupRegistered            = "group_registered"
	msgGroupAlreadyLinked         = "group_already_linked"
	msgGroupTakenByOther          = "group_taken_by_other"
	msgGroupWarnPublic            = "group_warn_public"          //nolint:gosec // i18n key, not a credential
	msgGroupWarnJoinByReq         = "group_warn_join_by_request" //nolint:gosec // i18n key, not a credential
	msgGroupWarnUntrackedUsers    = "group_warn_untracked_users" //nolint:gosec // i18n key, not a credential
	msgGroupWarnBotNotAdmin       = "group_warn_bot_not_admin"   //nolint:gosec // i18n key, not a credential
	msgGroupWarnBotNoInvite       = "group_warn_bot_no_invite"   //nolint:gosec // i18n key, not a credential
	msgGroupWarnBotNoRestrict     = "group_warn_bot_no_restrict" //nolint:gosec // i18n key, not a credential
	msgGroupWarnSettingsIntro     = "group_warn_settings_intro"  //nolint:gosec // i18n key, not a credential
	msgGroupRegisteredLinks       = "group_registered_links"
	msgGroupSetupPermissions      = "group_setup_permissions_html"
	msgGroupPermissionsBlocked    = "group_permissions_blocked_html"
	msgGroupCompromised           = "group_functionality_compromised_html"
	msgGroupCompromisedOwnerDM    = "group_functionality_compromised_owner_dm_html"
	msgGroupPolicyPrompt          = "group_policy_prompt_html"
	msgGroupPolicyExistingMembers = "group_policy_existing_members_html"
	msgGroupPolicyExistingTitle   = "group_policy_existing_members_title"
	msgGroupPolicyExistingDetail  = "group_policy_existing_members_detail"
	msgGroupPolicyObserveLine     = "group_policy_observe_line"
	msgGroupPolicyObserveWarnLine = "group_policy_observe_warn_line"
	msgGroupPolicyKickLine        = "group_policy_kick_line"
	msgGroupPolicyGraceLine       = "group_policy_grace_line"
	msgGroupUntrackedJoinWarning  = "group_untracked_join_warning_html"
	msgGroupJoinNoticeUserAllow   = "group_join_notice_user_allow_html"
	msgGroupJoinNoticeUserGrace   = "group_join_notice_user_grace_html"
	msgGroupJoinNoticeUserKickDM  = "group_join_notice_user_kick_dm_html"
	msgGroupJoinNoticeAdminGrace  = "group_join_notice_admin_grace_html"
	msgGroupJoinNoticeAdminKick   = "group_join_notice_admin_kick_html"
	msgGroupUnlinkDMPrompt        = "group_unlink_dm_prompt_html"
	msgGroupCheckingSettings      = "group_checking_settings"
	msgGroupBotRemovedOwnerDM     = "group_bot_removed_owner_dm"
	msgGroupUnregistered          = "group_unregistered"
	msgGroupUnregisterPrompt      = "group_unregister_prompt_html"
	msgGroupUnregisterNotOwner    = "group_unregister_not_owner"
	msgCleanupResetWarningDM      = "cleanup_reset_warning_dm_html"
	msgCbGroupRegistered          = "cb_group_registered"
	msgCbGroupAlreadyLinked       = "cb_group_already_linked"
	msgCbGroupTakenByOther        = "cb_group_taken_by_other"

	// Buttons.
	btnBack                 = "btn_back"
	btnCopyLink             = "btn_copy_link"
	btnCopyAuthLink         = "btn_copy_auth_link"
	btnTryAgain             = "btn_try_again"
	btnChooseAnotherGroup   = "btn_choose_another_group"
	btnOpenCreatorDashboard = "btn_open_creator_dashboard"
	btnOpenViewerDashboard  = "btn_open_viewer_dashboard"
	btnMenuSettings         = "btn_menu_settings"
	btnOpenGroupSettings    = "btn_open_group_settings"
	btnCheckAgain           = "btn_check_again"
	btnWrongAccount         = "btn_wrong_account"
	btnSubscribeCreator     = "btn_subscribe_creator"
	btnLinkGroup            = "btn_link_group"
	btnPickGroupToLink      = "btn_pick_group_to_link"
	btnVerifySubscription   = "btn_verify_subscription"
	btnOpenUnlinkDM         = "btn_open_unlink_dm"
	btnGroupPolicyObserve   = "btn_group_policy_observe"
	btnGroupPolicyKick      = "btn_group_policy_kick"
	btnGroupPolicyGrace     = "btn_group_policy_grace"
	btnMemberTagSyncEnable  = "btn_member_tag_sync_enable"
	btnMemberTagSyncDisable = "btn_member_tag_sync_disable"
	btnJoinAlertsEnable     = "btn_join_alerts_enable"
	btnJoinAlertsDisable    = "btn_join_alerts_disable"
	btnPrivacyPolicy        = "btn_privacy_policy"
)

// Dependencies configure Telegram bot construction.
type Dependencies struct {
	Config                 config.Config
	Store                  controllerStore
	TelegramLimiter        *ratelimit.RateLimiter
	Logger                 *slog.Logger
	TelegramBot            *telego.Bot
	TelegramHandler        *tghandler.BotHandler
	TelegramClient         *client.Client
	TelegramGroups         *telegramgroups.Client
	CreatorStatus          *usecase.CreatorStatusUseCase
	CreatorBlocklist       *core.CreatorBlocklistService
	CreatorBlocklistUpdate *usecase.CreatorBlocklistUpdateUseCase
	CreatorGraceUpdate     *usecase.CreatorGraceUpdateUseCase
	GodAccess              *core.GodAccessChecker
	ViewerOAuth            *usecase.ViewerOAuthUseCase
	CreatorOAuth           *usecase.CreatorOAuthUseCase
	ViewerAccess           *usecase.ViewerAccessUseCase
	GroupRegistration      *usecase.GroupRegistrationUseCase
	GroupUnregistration    *usecase.GroupUnregistrationUseCase
	GroupPolicyUpdate      *usecase.GroupPolicyUpdateUseCase
	GroupLanguageUpdate    *usecase.GroupLanguageUpdateUseCase
	GroupMemberTagSync     *usecase.GroupMemberTagUpdateUseCase
	GroupJoinAlertsUpdate  *usecase.GroupJoinAlertsUpdateUseCase
	GroupGraceUpdate       *usecase.GroupGraceUpdateUseCase
	GroupBootstrap         *core.GroupBootstrapService
	CreatorActivation      *usecase.CreatorActivationUseCase
	SubscriptionEnd        *usecase.SubscriptionEndUseCase
	Reset                  *usecase.ResetUseCase
	Privacy                *usecase.PrivacyUseCase
	Feedback               *usecase.FeedbackUseCase
	MemberTagSync          *core.MemberTagSyncService
	Events                 events.EventSink
}

type controllerStore interface {
	UserIdentity(ctx context.Context, telegramUserID int64) (core.UserIdentity, bool, error)
	SaveOAuthState(ctx context.Context, state string, payload core.OAuthStatePayload, ttl time.Duration) error
	UpdateOAuthState(ctx context.Context, state string, payload core.OAuthStatePayload, ttl time.Duration) error
	DeleteOAuthState(ctx context.Context, state string) (core.OAuthStatePayload, error)
	Creator(ctx context.Context, creatorID string) (core.Creator, bool, error)
	OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (core.Creator, bool, error)
	UpdateCreatorSubscriptionEndGrace(ctx context.Context, creatorID string, grace core.SubscriptionEndGrace) error
	ResolveTelegramUserIDByTwitch(ctx context.Context, twitchUserID string) (int64, bool, error)
	DeleteSubscriptionEndGrace(ctx context.Context, creatorID, twitchUserID string) error
	ManagedGroupByChatID(ctx context.Context, chatID int64) (core.ManagedGroup, bool, error)
	ListManagedGroups(ctx context.Context) ([]core.ManagedGroup, error)
	ListTrackedGroupMemberIDs(ctx context.Context, chatID int64) ([]int64, error)
	DeleteManagedGroup(ctx context.Context, chatID int64) error
	IsCreatorBlocked(ctx context.Context, creatorID, twitchUserID string) (bool, error)
	IsCreatorSubscriber(ctx context.Context, creatorID, twitchUserID string) (bool, error)
	ListTrackedGroupIDsForUser(ctx context.Context, telegramUserID int64) ([]int64, error)
	CountUntrackedGroupMembers(ctx context.Context, chatID int64) (int, error)
	IsTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) (bool, error)
	AddTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64, source string, at time.Time) error
	RemoveTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) error
	UpsertUntrackedGroupMember(ctx context.Context, chatID, telegramUserID int64, source, status string, at time.Time) error
	RemoveUntrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) error
	ListUntrackedGroupMembers(ctx context.Context, chatID int64) ([]core.UntrackedGroupMember, error)
	TrackTelegramActiveUser(ctx context.Context, telegramUserID int64, at time.Time) error
}

// Bot owns Telegram bot flows and callback orchestration.
type Bot struct {
	cfg       config.Config
	store     controllerStore
	tgLimiter *ratelimit.RateLimiter
	logger    *slog.Logger

	tg             *telego.Bot
	tgHandler      *tghandler.BotHandler
	telegramClient *client.Client
	telegramGroups *telegramgroups.Client

	creatorStatus          *usecase.CreatorStatusUseCase
	creatorBlocklist       *core.CreatorBlocklistService
	creatorBlocklistUpdate *usecase.CreatorBlocklistUpdateUseCase
	creatorGraceUpdate     *usecase.CreatorGraceUpdateUseCase
	godAccess              *core.GodAccessChecker
	viewerOAuth            *usecase.ViewerOAuthUseCase
	creatorOAuth           *usecase.CreatorOAuthUseCase
	viewerAccess           *usecase.ViewerAccessUseCase
	groupRegistration      *usecase.GroupRegistrationUseCase
	groupUnregistration    *usecase.GroupUnregistrationUseCase
	groupPolicyUpdate      *usecase.GroupPolicyUpdateUseCase
	groupLanguageUpdate    *usecase.GroupLanguageUpdateUseCase
	groupMemberTagSync     *usecase.GroupMemberTagUpdateUseCase
	groupJoinAlertsUpdate  *usecase.GroupJoinAlertsUpdateUseCase
	groupGraceUpdate       *usecase.GroupGraceUpdateUseCase
	groupBootstrap         *core.GroupBootstrapService
	creatorActivation      *usecase.CreatorActivationUseCase
	subscriptionEnd        *usecase.SubscriptionEndUseCase
	reset                  *usecase.ResetUseCase
	privacy                *usecase.PrivacyUseCase
	feedback               *usecase.FeedbackUseCase
	memberTagSync          *core.MemberTagSyncService
	events                 events.EventSink

	backgroundWG sync.WaitGroup

	botUsernameMu     sync.Mutex
	botUsernameCached string

	msgDebounceMu      sync.Mutex
	msgDebounce        map[groupMemberKey]time.Time
	msgDebounceSweptAt time.Time

	dauThrottleMu      sync.Mutex
	dauLastTracked     map[int64]time.Time
	dauThrottleSweptAt time.Time

	groupAdminsMu sync.RWMutex
	groupAdmins   map[int64]cachedGroupAdmins

	now func() time.Time
}

// New creates a Telegram bot from dependencies.
func New(deps Dependencies) *Bot {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	c := &Bot{
		cfg:                    deps.Config,
		store:                  deps.Store,
		tgLimiter:              deps.TelegramLimiter,
		logger:                 logger,
		tg:                     deps.TelegramBot,
		tgHandler:              deps.TelegramHandler,
		telegramClient:         deps.TelegramClient,
		telegramGroups:         deps.TelegramGroups,
		creatorStatus:          deps.CreatorStatus,
		creatorBlocklist:       deps.CreatorBlocklist,
		creatorBlocklistUpdate: deps.CreatorBlocklistUpdate,
		creatorGraceUpdate:     deps.CreatorGraceUpdate,
		godAccess:              deps.GodAccess,
		viewerOAuth:            deps.ViewerOAuth,
		creatorOAuth:           deps.CreatorOAuth,
		viewerAccess:           deps.ViewerAccess,
		groupRegistration:      deps.GroupRegistration,
		groupUnregistration:    deps.GroupUnregistration,
		groupPolicyUpdate:      deps.GroupPolicyUpdate,
		groupLanguageUpdate:    deps.GroupLanguageUpdate,
		groupMemberTagSync:     deps.GroupMemberTagSync,
		groupJoinAlertsUpdate:  deps.GroupJoinAlertsUpdate,
		groupGraceUpdate:       deps.GroupGraceUpdate,
		groupBootstrap:         deps.GroupBootstrap,
		creatorActivation:      deps.CreatorActivation,
		subscriptionEnd:        deps.SubscriptionEnd,
		reset:                  deps.Reset,
		privacy:                deps.Privacy,
		feedback:               deps.Feedback,
		memberTagSync:          deps.MemberTagSync,
		events:                 events.EnsureSink(deps.Events),
	}
	return c
}

func (c *Bot) log() *slog.Logger {
	if c == nil || c.logger == nil {
		return slog.Default()
	}
	return c.logger
}

func (c *Bot) clock() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return clock.Now()
}

// SetViewerAccessUseCase wires the Telegram viewer access use case after controller construction.
func (c *Bot) SetViewerAccessUseCase(uc *usecase.ViewerAccessUseCase) {
	if c == nil {
		return
	}
	c.viewerAccess = uc
}

// SetResetUseCase wires the Telegram reset use case after controller construction.
func (c *Bot) SetResetUseCase(uc *usecase.ResetUseCase) {
	if c == nil {
		return
	}
	c.reset = uc
}

// SetPrivacyUseCase wires privacy helpers after controller construction.
func (c *Bot) SetPrivacyUseCase(uc *usecase.PrivacyUseCase) {
	if c == nil {
		return
	}
	c.privacy = uc
}

func (c *Bot) runBackground(ctx context.Context, fn func(context.Context)) {
	if c == nil || fn == nil {
		return
	}
	c.backgroundWG.Go(func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				c.log().Error("telegram background task panicked", "panic", recovered, "stack", string(debug.Stack()))
			}
		}()
		fn(ctx)
	})
}

// WaitBackground blocks until detached Telegram follow-up work completes or ctx ends.
func (c *Bot) WaitBackground(ctx context.Context) error {
	if c == nil {
		return nil
	}
	done := make(chan struct{})
	go func() {
		c.backgroundWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("context done: %w", ctx.Err())
	}
}

type viewerGroupOps struct {
	controller *Bot
}

func (g viewerGroupOps) IsGroupMember(ctx context.Context, groupChatID, telegramUserID int64) bool {
	return g.controller.isGroupMember(ctx, groupChatID, telegramUserID)
}

func (g viewerGroupOps) CreateInviteLink(ctx context.Context, groupChatID int64, telegramUserID int64, name string) (string, error) {
	return g.controller.createInviteLink(ctx, groupChatID, telegramUserID, name)
}

// ViewerGroupOps returns group operations used by viewer business logic.
func (c *Bot) ViewerGroupOps() core.GroupOps {
	return viewerGroupOps{controller: c}
}
