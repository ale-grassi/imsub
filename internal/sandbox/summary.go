package sandbox

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"imsub/internal/core"
	"imsub/internal/sandbox/tgfake"
	"imsub/internal/sandbox/twitchfake"
)

// WorldSummary provides human-readable live ImSub state derived from Redis,
// Twitch, and Telegram fakes so the interactive UI can surface status without
// requiring users to decode raw Redis keys.
type WorldSummary struct {
	Creators     []CreatorSummary `json:"creators"`
	Groups       []GroupSummary   `json:"groups"`
	Users        []UserSummary    `json:"users"`
	PendingGrace []GraceSummary   `json:"pending_grace"`
	PendingOAuth []OAuthSummary   `json:"pending_oauth"`
}

// CreatorSummary describes a linked Twitch creator and their settings.
type CreatorSummary struct {
	ID              string `json:"id"`
	OwnerTelegramID int64  `json:"owner_telegram_id"`
	Login           string `json:"login"`
	DisplayName     string `json:"display_name"`
	Grace           string `json:"grace"`
	BlocklistSync   bool   `json:"blocklist_sync"`
	AuthStatus      string `json:"auth_status"`
	SubscriberCount int    `json:"subscriber_count"`
	BlockedCount    int    `json:"blocked_count"`
	GroupCount      int    `json:"group_count"`
}

// GroupSummary describes a Telegram group and its ImSub management state.
type GroupSummary struct {
	ChatID                  int64  `json:"chat_id"`
	Title                   string `json:"title"`
	Type                    string `json:"type"`
	IsForum                 bool   `json:"is_forum"`
	Linked                  bool   `json:"linked"`
	CreatorID               string `json:"creator_id,omitempty"`
	CreatorLogin            string `json:"creator_login,omitempty"`
	OwnerTelegramID         int64  `json:"owner_telegram_id,omitempty"`
	Policy                  string `json:"policy,omitempty"`
	Language                string `json:"language,omitempty"`
	MemberTags              bool   `json:"member_tags"`
	AdminJoinAlertsDisabled bool   `json:"admin_join_alerts_disabled"`
	TrackedCount            int    `json:"tracked_count"`
	UntrackedCount          int    `json:"untracked_count"`
	ActiveMemberCount       int    `json:"active_member_count"`
	BotStatus               string `json:"bot_status"`
	BotCanInvite            bool   `json:"bot_can_invite"`
	BotCanRestrict          bool   `json:"bot_can_restrict"`
	BotCanManageTags        bool   `json:"bot_can_manage_tags"`
}

// UserSummary describes a Telegram user's linked Twitch identity, creator status,
// subscriptions, bans, pending grace deadline, and group memberships.
type UserSummary struct {
	TelegramID        int64      `json:"telegram_id"`
	Name              string     `json:"name"`
	Username          string     `json:"username"`
	IsCreator         bool       `json:"is_creator"`
	LinkedTwitchID    string     `json:"linked_twitch_id,omitempty"`
	LinkedTwitchLogin string     `json:"linked_twitch_login,omitempty"`
	SubscribedTo      []string   `json:"subscribed_to,omitempty"`
	BannedBy          []string   `json:"banned_by,omitempty"`
	PendingGraceDueAt *time.Time `json:"pending_grace_due_at,omitempty"`
	InGroups          []int64    `json:"in_groups,omitempty"`
	KickedFromGroups  []int64    `json:"kicked_from_groups,omitempty"`
}

// GraceSummary describes a pending subscription-end grace job awaiting expiry.
type GraceSummary struct {
	JobID          string    `json:"job_id"`
	CreatorID      string    `json:"creator_id"`
	CreatorLogin   string    `json:"creator_login"`
	TwitchUserID   string    `json:"twitch_user_id"`
	TelegramUserID int64     `json:"telegram_user_id"`
	UserName       string    `json:"user_name"`
	DueAt          time.Time `json:"due_at"`
}

// OAuthSummary describes an active, unconsumed OAuth state token.
type OAuthSummary struct {
	State          string `json:"state"`
	Mode           string `json:"mode"`
	TelegramUserID int64  `json:"telegram_user_id"`
}

func (w *World) buildSummaryLocked(tgSnap tgfake.Snapshot, twSnap twitchfake.Snapshot) WorldSummary {
	userNames := make(map[int64]string, len(tgSnap.Users))
	for _, u := range tgSnap.Users {
		userNames[u.ID] = u.DisplayName()
	}

	twLogins := make(map[string]string, len(twSnap.Users))
	for _, u := range twSnap.Users {
		twLogins[u.ID] = u.Login
	}

	// 1. Creators from Redis.
	creatorIDs, _ := w.mr.Members("imsub:creators")
	slices.Sort(creatorIDs)
	creators := make([]CreatorSummary, 0, len(creatorIDs))
	creatorByID := make(map[string]CreatorSummary, len(creatorIDs))
	creatorByOwner := make(map[int64]CreatorSummary, len(creatorIDs))
	for _, cid := range creatorIDs {
		key := "imsub:creator:" + cid
		if !w.mr.Exists(key) {
			continue
		}
		ownerID, _ := strconv.ParseInt(w.mr.HGet(key, "owner_telegram_id"), 10, 64)
		login := w.mr.HGet(key, "twitch_login")
		if login == "" {
			login = w.mr.HGet(key, "name")
		}
		display := w.mr.HGet(key, "twitch_display_name")
		if display == "" {
			display = login
		}
		grace := w.mr.HGet(key, "subscription_end_grace")
		if grace == "" {
			grace = string(core.SubscriptionEndGraceOff)
		}
		authStatus := w.mr.HGet(key, "auth_status")
		if authStatus == "" {
			authStatus = string(core.CreatorAuthHealthy)
		}
		subs, _ := w.mr.Members("imsub:creator:subscribers:" + cid)
		blocked, _ := w.mr.Members("imsub:creator:blocked:" + cid)
		grps, _ := w.mr.Members("imsub:groups:by_creator:" + cid)

		cs := CreatorSummary{
			ID:              cid,
			OwnerTelegramID: ownerID,
			Login:           login,
			DisplayName:     display,
			Grace:           grace,
			BlocklistSync:   w.mr.HGet(key, "blocklist_sync_enabled") == "1",
			AuthStatus:      authStatus,
			SubscriberCount: len(subs),
			BlockedCount:    len(blocked),
			GroupCount:      len(grps),
		}
		creators = append(creators, cs)
		creatorByID[cid] = cs
		if ownerID != 0 {
			creatorByOwner[ownerID] = cs
		}
	}

	// 2. Groups from tgfake chats enriched with Redis managed-group metadata.
	groups := make([]GroupSummary, 0, len(tgSnap.Chats))
	for _, ch := range tgSnap.Chats {
		if ch.Type == chatTypePrivate {
			continue
		}
		members := tgSnap.Members[ch.ID]
		activeCount := 0
		var botMem tgfake.Member
		for _, m := range members {
			if m.UserID == tgSnap.BotUser.ID {
				botMem = m
			}
			if m.Status != "left" && m.Status != "kicked" {
				activeCount++
			}
		}
		gs := GroupSummary{
			ChatID:            ch.ID,
			Title:             ch.Title,
			Type:              ch.Type,
			IsForum:           ch.IsForum,
			ActiveMemberCount: activeCount,
			BotStatus:         botMem.Status,
			BotCanInvite:      botMem.CanInviteUsers,
			BotCanRestrict:    botMem.CanRestrictMembers,
			BotCanManageTags:  botMem.CanManageTags,
		}
		gKey := "imsub:group:" + strconv.FormatInt(ch.ID, 10)
		if w.mr.Exists(gKey) {
			cid := w.mr.HGet(gKey, "creator_id")
			gs.Linked = true
			gs.CreatorID = cid
			if c, ok := creatorByID[cid]; ok {
				gs.CreatorLogin = c.Login
				gs.OwnerTelegramID = c.OwnerTelegramID
			}
			gs.Policy = w.mr.HGet(gKey, "policy")
			gs.Language = w.mr.HGet(gKey, "language")
			gs.MemberTags = w.mr.HGet(gKey, "member_tag_sync_enabled") == "1"
			gs.AdminJoinAlertsDisabled = w.mr.HGet(gKey, "admin_join_alerts_disabled") == "1"
			tracked, _ := w.mr.Members("imsub:group:tracked:" + strconv.FormatInt(ch.ID, 10))
			untracked, _ := w.mr.Members("imsub:group:untracked:" + strconv.FormatInt(ch.ID, 10))
			gs.TrackedCount = len(tracked)
			gs.UntrackedCount = len(untracked)
		}
		groups = append(groups, gs)
	}

	// 3. Pending subscription-end grace jobs from Redis.
	graceMembers, _ := w.mr.ZMembers("imsub:sub_end_grace:due")
	pendingGrace := make([]GraceSummary, 0, len(graceMembers))
	graceByTG := make(map[int64]time.Time)
	for _, jobID := range graceMembers {
		score, err := w.mr.ZScore("imsub:sub_end_grace:due", jobID)
		if err != nil {
			continue
		}
		dueAt := time.Unix(int64(score), 0).UTC()
		gs := GraceSummary{
			JobID: jobID,
			DueAt: dueAt,
		}
		if raw, gErr := w.mr.Get("imsub:sub_end_grace:" + jobID); gErr == nil {
			var job core.PendingSubscriptionEndGrace
			if json.Unmarshal([]byte(raw), &job) == nil {
				gs.CreatorID = job.CreatorID
				gs.TwitchUserID = job.TwitchUserID
				gs.TelegramUserID = job.TelegramUserID
				if !job.DueAt.IsZero() {
					gs.DueAt = job.DueAt.UTC()
				}
			}
		}
		if gs.CreatorID == "" {
			if parts := strings.Split(jobID, ":"); len(parts) >= 2 {
				gs.CreatorID = parts[0]
				gs.TwitchUserID = parts[1]
			}
		}
		if gs.TelegramUserID == 0 && gs.TwitchUserID != "" {
			if rawTG, tErr := w.mr.Get("imsub:twitch_to_tg:" + gs.TwitchUserID); tErr == nil {
				gs.TelegramUserID, _ = strconv.ParseInt(rawTG, 10, 64)
			}
		}
		if c, ok := creatorByID[gs.CreatorID]; ok {
			gs.CreatorLogin = c.Login
		} else {
			gs.CreatorLogin = twLogins[gs.CreatorID]
		}
		if gs.TelegramUserID != 0 {
			gs.UserName = userNames[gs.TelegramUserID]
			if prev, exists := graceByTG[gs.TelegramUserID]; !exists || gs.DueAt.Before(prev) {
				graceByTG[gs.TelegramUserID] = gs.DueAt
			}
		}
		pendingGrace = append(pendingGrace, gs)
	}
	slices.SortFunc(pendingGrace, func(a, b GraceSummary) int {
		if a.DueAt.Before(b.DueAt) {
			return -1
		}
		if a.DueAt.After(b.DueAt) {
			return 1
		}
		return strings.Compare(a.JobID, b.JobID)
	})

	// 4. Pending OAuth states so the modal can auto-detect mode & user.
	pendingOAuth := make([]OAuthSummary, 0)
	for _, key := range w.mr.Keys() {
		stateTok, ok := strings.CutPrefix(key, "imsub:oauth:")
		if !ok {
			continue
		}
		raw, gErr := w.mr.Get(key)
		if gErr != nil {
			continue
		}
		var payload core.OAuthStatePayload
		if json.Unmarshal([]byte(raw), &payload) != nil {
			continue
		}
		pendingOAuth = append(pendingOAuth, OAuthSummary{
			State:          stateTok,
			Mode:           string(payload.Mode),
			TelegramUserID: payload.TelegramUserID,
		})
	}
	slices.SortFunc(pendingOAuth, func(a, b OAuthSummary) int {
		return strings.Compare(a.State, b.State)
	})

	// 5. Human user summaries combining Redis identity, Twitch truth, and Telegram group state.
	users := make([]UserSummary, 0, len(tgSnap.Users))
	for _, u := range tgSnap.Users {
		if u.IsBot || u.ID == 999001 {
			continue
		}
		us := UserSummary{
			TelegramID: u.ID,
			Name:       u.DisplayName(),
			Username:   u.Username,
		}
		if c, isCreator := creatorByOwner[u.ID]; isCreator {
			us.IsCreator = true
			us.LinkedTwitchID = c.ID
			us.LinkedTwitchLogin = c.Login
		}
		uKey := "imsub:user:" + strconv.FormatInt(u.ID, 10)
		if w.mr.Exists(uKey) {
			if twID := w.mr.HGet(uKey, "twitch_user_id"); twID != "" {
				us.LinkedTwitchID = twID
			}
			if twLogin := w.mr.HGet(uKey, "twitch_login"); twLogin != "" {
				us.LinkedTwitchLogin = twLogin
			}
		}
		if us.LinkedTwitchID != "" {
			for bID, subList := range twSnap.Subscribers {
				if slices.Contains(subList, us.LinkedTwitchID) {
					label := twLogins[bID]
					if label == "" {
						label = bID
					}
					us.SubscribedTo = append(us.SubscribedTo, label)
				}
			}
			slices.Sort(us.SubscribedTo)
			for bID, banList := range twSnap.Bans {
				if slices.Contains(banList, us.LinkedTwitchID) {
					label := twLogins[bID]
					if label == "" {
						label = bID
					}
					us.BannedBy = append(us.BannedBy, label)
				}
			}
			slices.Sort(us.BannedBy)
		}
		if dueAt, hasGrace := graceByTG[u.ID]; hasGrace {
			d := dueAt
			us.PendingGraceDueAt = &d
		}
		for _, ch := range tgSnap.Chats {
			if ch.Type == chatTypePrivate {
				continue
			}
			for _, m := range tgSnap.Members[ch.ID] {
				if m.UserID != u.ID {
					continue
				}
				switch m.Status {
				case "kicked", "left":
					us.KickedFromGroups = append(us.KickedFromGroups, ch.ID)
				default:
					us.InGroups = append(us.InGroups, ch.ID)
				}
			}
		}
		users = append(users, us)
	}

	return WorldSummary{
		Creators:     creators,
		Groups:       groups,
		Users:        users,
		PendingGrace: pendingGrace,
		PendingOAuth: pendingOAuth,
	}
}
