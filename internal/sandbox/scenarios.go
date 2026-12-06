package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/sandbox/tgfake"
	"imsub/internal/sandbox/twitchfake"

	"github.com/mymmrac/telego"
)

// Standard sandbox actor and chat IDs shared across presets and the interactive UI.
const (
	AliceTGID   int64 = 100
	BobTGID     int64 = 200
	CharlieTGID int64 = 300
	DaveTGID    int64 = 400
	EveTGID     int64 = 500
	GodTGID     int64 = 777

	VIPChatID     int64 = -1001
	PatronsChatID int64 = -1002
	ForumChatID   int64 = -1003

	AliceTwitchID   = "tw-alice"
	BobTwitchID     = "tw-bob"
	CharlieTwitchID = "tw-charlie"
)

var (
	errOAuthCallbackStatus    = errors.New("sandbox: oauth callback failed")
	errCallbackButtonNotFound = errors.New("sandbox: callback button not found")

	creatorFullScopes = []string{
		core.ScopeChannelReadSubscriptions,
		core.ScopeModerationRead,
		core.ScopeChannelModerate,
	}
)

// Scenario describes one named preset that drives real imsub flows end-to-end.
type Scenario struct {
	ID          string                              `json:"id"`
	Title       string                              `json:"title"`
	Description string                              `json:"description"`
	Options     func() Options                      `json:"-"`
	Run         func(context.Context, *World) error `json:"-"`
}

// PresetScenarios returns the ordered catalog of deterministic real-flow scenarios.
func PresetScenarios() []Scenario {
	return []Scenario{
		{
			ID:          "baseline",
			Title:       "Baseline (Creator + VIP + Subscribed Viewer)",
			Description: "Alice links Twitch & VIP (Allow), Bob subscribes, links Twitch, and joins VIP.",
			Run:         runBaseline,
		},
		{
			ID:          "subend-immediate",
			Title:       "Sub End — Immediate Kick",
			Description: "channel.subscription.end arrives with grace=off; Bob is kicked synchronously and DMed.",
			Run:         runSubEndImmediate,
		},
		{
			ID:          "subend-grace-24h",
			Title:       "Sub End — 24h Grace Expiry",
			Description: "Alice sets 24h grace, sub ends, clock advances +25h, grace job kicks Bob and sends DM.",
			Run:         runSubEndGrace24h,
		},
		{
			ID:          "resub-during-grace",
			Title:       "Resubscribe During Grace",
			Description: "Bob's sub ends under 24h grace, then channel.subscribe cancels grace before deadline.",
			Run:         runResubDuringGrace,
		},
		{
			ID:          "grace-then-start",
			Title:       "Grace + /start + Chat (Bug #3)",
			Description: "Bob runs /start during 24h grace in a kick-policy group, then chats in VIP.",
			Run:         runGraceThenStart,
		},
		{
			ID:          "bootstrap-kick-policy",
			Title:       "MTProto Bootstrap (Kick Policy)",
			Description: "5 existing members (sub, non-sub, unlinked, admin, bot) classified when VIP links with kick.",
			Run:         runBootstrapKickPolicy,
		},
		{
			ID:          "policy-grace7d",
			Title:       "Group Policy — 7-Day Untracked Sweep",
			Description: "Dave joins VIP unverified under grace_7d; +7d1h advance + sweep kicks Dave.",
			Run:         runPolicyGrace7d,
		},
		{
			ID:          "policy-switch-to-kick",
			Title:       "Policy Switch to Kick (Retroactive)",
			Description: "Dave joins under observe; Alice switches policy to kick in DM and 15m sweep kicks Dave.",
			Run:         runPolicySwitchToKick,
		},
		{
			ID:          "missed-subend-webhook",
			Title:       "Missed Sub-End Webhook + Reconcile",
			Description: "Twitch silently drops Bob's sub without sending EventSub, then reconcile_subscribers runs.",
			Run:         runMissedSubEndWebhook,
		},
		{
			ID:          "displaced-twitch-account",
			Title:       "Displaced Twitch Account",
			Description: "Eve links Bob's same Twitch account; Bob is kicked from VIP and Eve gets fresh invite.",
			Run:         runDisplacedTwitchAccount,
		},
		{
			ID:          "creator-revoke-and-reconnect",
			Title:       "Creator Revoke & Reconnect (Bug #1)",
			Description: "Alice enables blocklist + 48h grace, Twitch revokes auth, Alice reconnects via OAuth.",
			Run:         runCreatorRevokeAndReconnect,
		},
		{
			ID:          "blocklist",
			Title:       "Blocklist Ban, Timeout & Unban",
			Description: "Permanent ban kicks Bob, temporary timeout is ignored (204), unban removes Bob from blocklist.",
			Run:         runBlocklist,
		},
		{
			ID:          "bot-rights-and-removal",
			Title:       "Bot Rights Downgraded & Removed",
			Description: "Bot loses restrict permission (compromised alerts), then is removed (auto-unregister + owner DM).",
			Run:         runBotRightsAndRemoval,
		},
		{
			ID:          "multi-group-unlink-one",
			Title:       "Multi-Group Unlink One (Bug #2)",
			Description: "Alice links VIP & Patrons, then unlinks VIP in DM; inspects remaining EventSubs.",
			Run:         runMultiGroupUnlinkOne,
		},
		{
			ID:          "reset-viewer-and-creator",
			Title:       "Reset Viewer + Creator Cleanup (Bug #4)",
			Description: "Bob resets viewer data; Alice resets creator with kick_tracked_members + cleanup job.",
			Run:         runResetViewerAndCreator,
		},
		{
			ID:          "god-user-and-forum-link",
			Title:       "God User & Forum Topic Link",
			Description: "God-listed user uses /start without Twitch; Alice links Forum topic thread 42.",
			Options: func() Options {
				return Options{GodTelegramUserIDs: []int64{GodTGID}}
			},
			Run: runGodUserAndForumLink,
		},
		{
			ID:          "request-chat-link",
			Title:       "Native RequestChat DM Group Link",
			Description: "Alice taps Link a group in DM, shares VIP Lounge via RequestChat, and picks Remove after 7 days privately.",
			Run:         runRequestChatLink,
		},
		{
			ID:          "ephemeral-join-notices",
			Title:       "Ephemeral Join Notices (All 3 Policies)",
			Description: "Unverified joins under Allow, Remove after 7 days, and Remove now notify user + human admins privately with zero public group spam.",
			Run:         runEphemeralJoinNotices,
		},
		{
			ID:          "group-migration",
			Title:       "Basic Group → Supergroup Migration",
			Description: "Alice links basic group -42, Bob joins, then migrate_to_chat_id upgrades to supergroup -1000000000042 preserving Redis state.",
			Run:         runGroupMigration,
		},
	}
}

// PlaygroundScenarioID is the interactive blank-slate sandbox mode.
const PlaygroundScenarioID = "playground"

// NewPlayground initializes a clean blank-slate World with seeded Telegram
// users/groups and Bob already subscribed to Alice on Twitch, but zero Redis
// state or messages so the user can walk through every flow interactively.
func NewPlayground(ctx context.Context, opts Options) (*World, error) {
	w, err := NewWorld(ctx, opts)
	if err != nil {
		return nil, err
	}
	w.scenarioName = PlaygroundScenarioID
	seedDefaultActors(w)
	w.Twitch().SetSubscribed(AliceTwitchID, BobTwitchID, true)
	return w, nil
}

// RunScenario creates a fresh World configured for scenarioID and executes its real flow.
func RunScenario(ctx context.Context, scenarioID string, baseOpts Options) (*World, error) {
	for _, sc := range PresetScenarios() {
		if sc.ID != scenarioID {
			continue
		}
		opts := baseOpts
		if sc.Options != nil {
			extra := sc.Options()
			if len(extra.GodTelegramUserIDs) > 0 {
				opts.GodTelegramUserIDs = append([]int64(nil), extra.GodTelegramUserIDs...)
			}
			if extra.DisableMTProto {
				opts.DisableMTProto = true
			}
		}
		w, err := NewWorld(ctx, opts)
		if err != nil {
			return nil, err
		}
		w.scenarioName = sc.ID
		seedDefaultActors(w)
		if err := sc.Run(ctx, w); err != nil {
			w.Close()
			return nil, fmt.Errorf("run scenario %s: %w", sc.ID, err)
		}
		return w, nil
	}
	return nil, fmt.Errorf("%w: %q", errInvalidScenario, scenarioID)
}

// seedDefaultActors creates standard Telegram users, Twitch accounts, and groups (no Redis writes).
func seedDefaultActors(w *World) {
	tg := w.Telegram()
	tg.UpsertUser(tgfake.User{ID: AliceTGID, Username: "alice_creator", FirstName: "Alice", LanguageCode: "en"})
	tg.UpsertUser(tgfake.User{ID: BobTGID, Username: "bob_viewer", FirstName: "Bob", LanguageCode: "en"})
	tg.UpsertUser(tgfake.User{ID: CharlieTGID, Username: "charlie_viewer", FirstName: "Charlie", LanguageCode: "it"})
	tg.UpsertUser(tgfake.User{ID: DaveTGID, Username: "dave_unlinked", FirstName: "Dave", LanguageCode: "en"})
	tg.UpsertUser(tgfake.User{ID: EveTGID, Username: "eve_viewer", FirstName: "Eve", LanguageCode: "en"})
	tg.UpsertUser(tgfake.User{ID: GodTGID, Username: "operator_god", FirstName: "Operator", LanguageCode: "en"})

	botID := tg.BotUser().ID
	for _, grp := range []tgfake.Chat{
		{ID: VIPChatID, Type: "supergroup", Title: "VIP Lounge", JoinByRequest: true},
		{ID: PatronsChatID, Type: "supergroup", Title: "Patrons", JoinByRequest: true},
		{ID: ForumChatID, Type: "supergroup", Title: "Creator Forum", IsForum: true, JoinByRequest: true},
	} {
		tg.UpsertChat(grp)
		tg.SetMember(grp.ID, tgfake.Member{UserID: AliceTGID, Status: telego.MemberStatusCreator, CanInviteUsers: true, CanRestrictMembers: true, CanManageTags: true})
		tg.SetMember(grp.ID, tgfake.Member{UserID: botID, Status: telego.MemberStatusAdministrator, CanInviteUsers: true, CanRestrictMembers: true, CanManageTags: true})
	}

	tw := w.Twitch()
	tw.UpsertUser(twitchfake.User{ID: AliceTwitchID, Login: "alice_tv", DisplayName: "AliceTV"})
	tw.UpsertUser(twitchfake.User{ID: BobTwitchID, Login: "bob_sub", DisplayName: "BobSub"})
	tw.UpsertUser(twitchfake.User{ID: CharlieTwitchID, Login: "charlie_tv", DisplayName: "CharlieTV"})
}

func linkAliceCreatorViaFlow(ctx context.Context, w *World) error {
	if err := w.SendMessage(ctx, AliceTGID, AliceTGID, 0, "/creator"); err != nil {
		return err
	}
	state, err := w.LatestOAuthState(AliceTGID)
	if err != nil {
		return err
	}
	res, err := w.CompleteOAuth(ctx, state, AliceTwitchID, creatorFullScopes, false)
	if err != nil {
		return err
	}
	if res.Status >= 400 {
		return fmt.Errorf("%w: creator status=%d body=%s", errOAuthCallbackStatus, res.Status, res.Body)
	}
	return nil
}

func linkAliceGroupViaCommand(ctx context.Context, w *World, chatID int64, threadID int, policy core.GroupPolicy) error {
	if err := w.SendMessage(ctx, AliceTGID, chatID, threadID, "/linkgroup"); err != nil {
		return err
	}
	msgID := w.LatestMessageID(chatID)
	cb := fmt.Sprintf("group:pick:%s:%d", policy, chatID)
	if threadID > 0 {
		cb = fmt.Sprintf("group:pick:%s:%d:%d", policy, chatID, threadID)
	}
	return w.ClickCallback(ctx, AliceTGID, chatID, msgID, cb)
}

func linkViewerAndJoinVIP(ctx context.Context, w *World, tgID int64, twitchID string) error {
	if err := w.SendMessage(ctx, tgID, tgID, 0, "/start"); err != nil {
		return err
	}
	state, err := w.LatestOAuthState(tgID)
	if err != nil {
		return err
	}
	res, err := w.CompleteOAuth(ctx, state, twitchID, nil, false)
	if err != nil {
		return err
	}
	if res.Status >= 400 {
		return fmt.Errorf("%w: viewer status=%d body=%s", errOAuthCallbackStatus, res.Status, res.Body)
	}
	inv, err := w.LatestInviteLink(tgID)
	if err != nil {
		return err
	}
	return w.OpenInviteLink(ctx, tgID, inv)
}

func clickLatestDMButtonPrefix(ctx context.Context, w *World, userID int64, cbPrefix string) error {
	snap := w.Telegram().Snapshot()
	msgs := snap.Messages[userID]
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Deleted || !msgs[i].IsBot {
			continue
		}
		for _, row := range msgs[i].Buttons {
			for _, btn := range row {
				if btn.Kind == "callback" && strings.HasPrefix(btn.Target, cbPrefix) {
					return w.ClickCallback(ctx, userID, userID, msgs[i].ID, btn.Target)
				}
			}
		}
	}
	return fmt.Errorf("%w: prefix=%q dm=%d", errCallbackButtonNotFound, cbPrefix, userID)
}

func runBaseline(ctx context.Context, w *World) error {
	w.Twitch().SetSubscribed(AliceTwitchID, BobTwitchID, true)
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	if err := linkAliceGroupViaCommand(ctx, w, VIPChatID, 0, core.GroupPolicyObserve); err != nil {
		return err
	}
	return linkViewerAndJoinVIP(ctx, w, BobTGID, BobTwitchID)
}

func runSubEndImmediate(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	_, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeChannelSubEnd,
		BroadcasterUserID: AliceTwitchID,
		UserID:            BobTwitchID,
		MutateTwitchTruth: true,
	})
	return err
}

func setCreatorGrace(ctx context.Context, w *World, grace core.SubscriptionEndGrace) error {
	if err := w.SendMessage(ctx, AliceTGID, AliceTGID, 0, "/creator"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:open:grace"); err != nil {
		return err
	}
	return clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:exec:grace:"+string(grace))
}

func runSubEndGrace24h(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	if err := setCreatorGrace(ctx, w, core.SubscriptionEndGrace24h); err != nil {
		return err
	}
	if _, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeChannelSubEnd,
		BroadcasterUserID: AliceTwitchID,
		UserID:            BobTwitchID,
		MutateTwitchTruth: true,
	}); err != nil {
		return err
	}
	if err := w.AdvanceClock(ctx, 25*time.Hour, false); err != nil {
		return err
	}
	return w.RunJob(ctx, "process_subscription_end_grace")
}

func runResubDuringGrace(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	if err := setCreatorGrace(ctx, w, core.SubscriptionEndGrace24h); err != nil {
		return err
	}
	if _, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeChannelSubEnd,
		BroadcasterUserID: AliceTwitchID,
		UserID:            BobTwitchID,
		MutateTwitchTruth: true,
	}); err != nil {
		return err
	}
	if err := w.AdvanceClock(ctx, 12*time.Hour, false); err != nil {
		return err
	}
	if _, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeChannelSubscribe,
		BroadcasterUserID: AliceTwitchID,
		UserID:            BobTwitchID,
		MutateTwitchTruth: true,
	}); err != nil {
		return err
	}
	if err := w.AdvanceClock(ctx, 24*time.Hour, false); err != nil {
		return err
	}
	return w.RunJob(ctx, "process_subscription_end_grace")
}

func runGraceThenStart(ctx context.Context, w *World) error {
	w.Twitch().SetSubscribed(AliceTwitchID, BobTwitchID, true)
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	if err := linkAliceGroupViaCommand(ctx, w, VIPChatID, 0, core.GroupPolicyKick); err != nil {
		return err
	}
	if err := linkViewerAndJoinVIP(ctx, w, BobTGID, BobTwitchID); err != nil {
		return err
	}
	if err := setCreatorGrace(ctx, w, core.SubscriptionEndGrace24h); err != nil {
		return err
	}
	if _, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeChannelSubEnd,
		BroadcasterUserID: AliceTwitchID,
		UserID:            BobTwitchID,
		MutateTwitchTruth: true,
	}); err != nil {
		return err
	}
	if err := w.AdvanceClock(ctx, 1*time.Hour, false); err != nil {
		return err
	}
	if err := w.SendMessage(ctx, BobTGID, BobTGID, 0, "/start"); err != nil {
		return err
	}
	return w.SendMessage(ctx, BobTGID, VIPChatID, 0, "hello during grace")
}

func runBootstrapKickPolicy(ctx context.Context, w *World) error {
	w.Twitch().SetSubscribed(AliceTwitchID, BobTwitchID, true)
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	// Link Bob (subscriber) and Charlie (non-subscriber) before VIP is linked.
	for _, pair := range []struct {
		tg int64
		tw string
	}{
		{BobTGID, BobTwitchID},
		{CharlieTGID, CharlieTwitchID},
	} {
		if err := w.SendMessage(ctx, pair.tg, pair.tg, 0, "/start"); err != nil {
			return err
		}
		state, err := w.LatestOAuthState(pair.tg)
		if err != nil {
			return err
		}
		if _, err := w.CompleteOAuth(ctx, state, pair.tw, nil, false); err != nil {
			return err
		}
	}
	// Pre-populate VIP with Bob (linked sub), Charlie (linked non-sub), Dave (unlinked); Alice (creator) + bot already present.
	w.Telegram().SetMember(VIPChatID, tgfake.Member{UserID: BobTGID, Status: telego.MemberStatusMember})
	w.Telegram().SetMember(VIPChatID, tgfake.Member{UserID: CharlieTGID, Status: telego.MemberStatusMember})
	w.Telegram().SetMember(VIPChatID, tgfake.Member{UserID: DaveTGID, Status: telego.MemberStatusMember})

	return linkAliceGroupViaCommand(ctx, w, VIPChatID, 0, core.GroupPolicyKick)
}

func runPolicyGrace7d(ctx context.Context, w *World) error {
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	if err := linkAliceGroupViaCommand(ctx, w, VIPChatID, 0, core.GroupPolicyGraceWeek); err != nil {
		return err
	}
	if err := w.DirectJoinGroup(ctx, VIPChatID, DaveTGID); err != nil {
		return err
	}
	if err := w.AdvanceClock(ctx, 7*24*time.Hour+time.Hour, false); err != nil {
		return err
	}
	return w.RunJob(ctx, "enforce_group_grace_policy")
}

func runPolicySwitchToKick(ctx context.Context, w *World) error {
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	if err := linkAliceGroupViaCommand(ctx, w, VIPChatID, 0, core.GroupPolicyObserve); err != nil {
		return err
	}
	if err := w.DirectJoinGroup(ctx, VIPChatID, DaveTGID); err != nil {
		return err
	}
	if err := w.SendMessage(ctx, AliceTGID, AliceTGID, 0, "/creator"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:open:groups"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:pick:group:%d", VIPChatID)); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:open:policy:"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:pick:policy:kick:"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:exec:policy:kick:"); err != nil {
		return err
	}
	return w.RunJob(ctx, "enforce_group_kick_policy")
}

func runMissedSubEndWebhook(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	// Silently remove Bob's Twitch subscription without delivering EventSub.
	w.Twitch().SetSubscribed(AliceTwitchID, BobTwitchID, false)
	return w.RunJob(ctx, "reconcile_subscribers")
}

func runDisplacedTwitchAccount(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	if err := w.SendMessage(ctx, EveTGID, EveTGID, 0, "/start"); err != nil {
		return err
	}
	state, err := w.LatestOAuthState(EveTGID)
	if err != nil {
		return err
	}
	if _, err := w.CompleteOAuth(ctx, state, BobTwitchID, nil, false); err != nil {
		return err
	}
	return nil
}

func runCreatorRevokeAndReconnect(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	if err := setCreatorGrace(ctx, w, core.SubscriptionEndGrace48h); err != nil {
		return err
	}
	if err := w.SendMessage(ctx, AliceTGID, AliceTGID, 0, "/creator"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:exec:blocklist"); err != nil {
		return err
	}
	if _, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeUserAuthorizationRevoke,
		UserID:            AliceTwitchID,
		MutateTwitchTruth: true,
	}); err != nil {
		return err
	}
	state, err := w.LatestOAuthState(AliceTGID)
	if err != nil {
		return err
	}
	_, err = w.CompleteOAuth(ctx, state, AliceTwitchID, creatorFullScopes, false)
	return err
}

func runBlocklist(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	if err := w.SendMessage(ctx, AliceTGID, AliceTGID, 0, "/creator"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:exec:blocklist"); err != nil {
		return err
	}
	// Permanent ban kicks Bob.
	if _, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeChannelBan,
		BroadcasterUserID: AliceTwitchID,
		UserID:            BobTwitchID,
		IsPermanent:       true,
		MutateTwitchTruth: true,
	}); err != nil {
		return err
	}
	// Temporary timeout is ignored before Redis dedupe.
	if _, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeChannelBan,
		BroadcasterUserID: AliceTwitchID,
		UserID:            CharlieTwitchID,
		IsPermanent:       false,
	}); err != nil {
		return err
	}
	// Unban removes Bob from blocklist (without auto-reinviting).
	_, err := w.SendEventSub(ctx, EventSubRequest{
		SubscriptionType:  core.EventTypeChannelUnban,
		BroadcasterUserID: AliceTwitchID,
		UserID:            BobTwitchID,
		MutateTwitchTruth: true,
	})
	return err
}

func runBotRightsAndRemoval(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	if err := w.UpdateBotRights(ctx, VIPChatID, AliceTGID, tgfake.Member{
		Status:             telego.MemberStatusAdministrator,
		CanInviteUsers:     true,
		CanRestrictMembers: false,
	}); err != nil {
		return err
	}
	return w.UpdateBotRights(ctx, VIPChatID, AliceTGID, tgfake.Member{
		Status: telego.MemberStatusLeft,
	})
}

func runMultiGroupUnlinkOne(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	if err := linkAliceGroupViaCommand(ctx, w, PatronsChatID, 0, core.GroupPolicyObserve); err != nil {
		return err
	}
	if err := w.SendMessage(ctx, AliceTGID, AliceTGID, 0, "/creator"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:open:groups"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:pick:group:%d", VIPChatID)); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:open:group_confirm:%d", VIPChatID)); err != nil {
		return err
	}
	return clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:exec:group:keep_members:%d", VIPChatID))
}

func runResetViewerAndCreator(ctx context.Context, w *World) error {
	if err := runBaseline(ctx, w); err != nil {
		return err
	}
	// Also put Charlie in VIP as a tracked subscriber so creator cleanup job has a target after Bob resets.
	w.Twitch().SetSubscribed(AliceTwitchID, CharlieTwitchID, true)
	if err := w.RunJob(ctx, "reconcile_subscribers"); err != nil {
		return err
	}
	if err := linkViewerAndJoinVIP(ctx, w, CharlieTGID, CharlieTwitchID); err != nil {
		return err
	}

	// Viewer reset (Bob): single-role viewer lands directly on confirm (1 tap).
	if err := w.SendMessage(ctx, BobTGID, BobTGID, 0, "/reset"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, BobTGID, "reset:exec:viewer"); err != nil {
		return err
	}

	// Creator reset (Alice): single-role creator lands directly on confirm with inline keep/kick buttons (1 tap).
	if err := w.SendMessage(ctx, AliceTGID, AliceTGID, 0, "/reset"); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "reset:exec:creator:kick_tracked_members"); err != nil {
		return err
	}
	return w.RunJob(ctx, "process_member_cleanup_jobs")
}

func runGodUserAndForumLink(ctx context.Context, w *World) error {
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	if err := linkAliceGroupViaCommand(ctx, w, ForumChatID, 42, core.GroupPolicyObserve); err != nil {
		return err
	}
	return w.SendMessage(ctx, GodTGID, GodTGID, 0, "/start")
}

func runRequestChatLink(ctx context.Context, w *World) error {
	w.Twitch().SetSubscribed(AliceTwitchID, BobTwitchID, true)
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:open:link_group"); err != nil {
		return err
	}
	if err := w.ShareGroup(ctx, AliceTGID, 1, VIPChatID, true); err != nil {
		return err
	}
	return clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:exec:link_group:%s:%d", core.GroupPolicyGraceWeek, VIPChatID))
}

func runEphemeralJoinNotices(ctx context.Context, w *World) error {
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, "creator:open:link_group"); err != nil {
		return err
	}
	if err := w.ShareGroup(ctx, AliceTGID, 1, VIPChatID, false); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:exec:link_group:%s:%d", core.GroupPolicyObserve, VIPChatID)); err != nil {
		return err
	}
	// 1) Allow policy: Dave joins unverified -> ephemeral notice to Dave + ephemeral notice to Alice.
	if err := w.DirectJoinGroup(ctx, VIPChatID, DaveTGID); err != nil {
		return err
	}
	// 2) Switch to Remove after 7 days: Eve joins unverified -> 7d ephemeral notice to Eve + admin notice to Alice.
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:open:policy:%d", VIPChatID)); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:pick:policy:%s:%d", core.GroupPolicyGraceWeek, VIPChatID)); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:exec:policy:%s:%d", core.GroupPolicyGraceWeek, VIPChatID)); err != nil {
		return err
	}
	if err := w.DirectJoinGroup(ctx, VIPChatID, EveTGID); err != nil {
		return err
	}
	// 3) Switch to Remove now: Charlie joins unverified -> kicked + best-effort DM to Charlie + admin notice to Alice.
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:open:policy:%d", VIPChatID)); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:pick:policy:%s:%d", core.GroupPolicyKick, VIPChatID)); err != nil {
		return err
	}
	if err := clickLatestDMButtonPrefix(ctx, w, AliceTGID, fmt.Sprintf("creator:exec:policy:%s:%d", core.GroupPolicyKick, VIPChatID)); err != nil {
		return err
	}
	return w.DirectJoinGroup(ctx, VIPChatID, CharlieTGID)
}

func runGroupMigration(ctx context.Context, w *World) error {
	const (
		basicChatID      int64 = -42
		supergroupChatID int64 = -1000000000042
	)
	tg := w.Telegram()
	botID := tg.BotUser().ID
	tg.UpsertChat(tgfake.Chat{ID: basicChatID, Type: "group", Title: "Basic VIP", JoinByRequest: true})
	tg.SetMember(basicChatID, tgfake.Member{UserID: AliceTGID, Status: telego.MemberStatusCreator, CanInviteUsers: true, CanRestrictMembers: true, CanManageTags: true})
	tg.SetMember(basicChatID, tgfake.Member{UserID: botID, Status: telego.MemberStatusAdministrator, CanInviteUsers: true, CanRestrictMembers: true, CanManageTags: true})

	w.Twitch().SetSubscribed(AliceTwitchID, BobTwitchID, true)
	if err := linkAliceCreatorViaFlow(ctx, w); err != nil {
		return err
	}
	if err := linkAliceGroupViaCommand(ctx, w, basicChatID, 0, core.GroupPolicyObserve); err != nil {
		return err
	}
	if err := linkViewerAndJoinVIP(ctx, w, BobTGID, BobTwitchID); err != nil {
		return err
	}
	return w.MigrateGroup(ctx, basicChatID, supergroupChatID, AliceTGID)
}
