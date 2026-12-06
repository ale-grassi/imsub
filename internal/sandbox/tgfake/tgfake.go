package tgfake

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"imsub/internal/platform/clock"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
)

const (
	chatTypePrivate    = "private"
	chatTypeGroup      = "group"
	chatTypeSupergroup = "supergroup"
)

var (
	errUnknownInviteLink = errors.New("tgfake: unknown invite link")
	errInviteLinkExpired = errors.New("tgfake: invite link expired")
	errUnknownChat       = errors.New("tgfake: unknown chat")
	errUnknownUser       = errors.New("tgfake: unknown user")
)

// User represents a simulated Telegram user or bot.
type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name,omitempty"`
	LanguageCode string `json:"language_code"`
	IsBot        bool   `json:"is_bot"`
}

// DisplayName returns a human-readable label for the user.
func (u User) DisplayName() string {
	name := strings.TrimSpace(u.FirstName + " " + u.LastName)
	if name != "" {
		return name
	}
	if u.Username != "" {
		return "@" + u.Username
	}
	return strconv.FormatInt(u.ID, 10)
}

// TelegoUser converts User into a telego.User.
func (u User) TelegoUser() telego.User {
	return telego.User{
		ID:           u.ID,
		IsBot:        u.IsBot,
		FirstName:    u.FirstName,
		LastName:     u.LastName,
		Username:     u.Username,
		LanguageCode: u.LanguageCode,
	}
}

// Chat represents a simulated Telegram private chat or group/supergroup.
type Chat struct {
	ID            int64  `json:"id"`
	Type          string `json:"type"`
	Title         string `json:"title,omitempty"`
	Username      string `json:"username,omitempty"`
	IsForum       bool   `json:"is_forum,omitempty"`
	JoinByRequest bool   `json:"join_by_request,omitempty"`
}

// TelegoChat converts Chat into a telego.Chat.
func (c Chat) TelegoChat() telego.Chat {
	return telego.Chat{
		ID:       c.ID,
		Type:     c.Type,
		Title:    c.Title,
		Username: c.Username,
		IsForum:  c.IsForum,
	}
}

// Member stores a user's membership, admin rights, and Bot API 10.x member tag in a group.
type Member struct {
	UserID             int64  `json:"user_id"`
	Status             string `json:"status"` // creator, administrator, member, restricted, left, kicked
	CanInviteUsers     bool   `json:"can_invite_users,omitempty"`
	CanRestrictMembers bool   `json:"can_restrict_members,omitempty"`
	CanManageTags      bool   `json:"can_manage_tags,omitempty"`
	Tag                string `json:"tag,omitempty"`
	BannedUntil        int64  `json:"banned_until,omitempty"`
}

// InlineButton is a simplified inline-keyboard button captured from send/edit calls.
type InlineButton struct {
	Text              string `json:"text"`
	Kind              string `json:"kind"` // callback, url, copy, disabled
	Target            string `json:"target,omitempty"`
	Style             string `json:"style,omitempty"`
	IconCustomEmojiID string `json:"icon_custom_emoji_id,omitempty"`
}

// RequestChatSpec captures a KeyboardButtonRequestChat button in a reply keyboard.
type RequestChatSpec struct {
	RequestID int32  `json:"request_id"`
	Label     string `json:"label"`
	IsChannel bool   `json:"is_channel,omitempty"`
}

// Message represents one rendered message in a private or group chat.
type Message struct {
	ID              int               `json:"id"`
	ChatID          int64             `json:"chat_id"`
	ThreadID        int               `json:"thread_id,omitempty"`
	ReplyToID       int               `json:"reply_to_id,omitempty"`
	FromID          int64             `json:"from_id"`
	FromName        string            `json:"from_name"`
	IsBot           bool              `json:"is_bot"`
	Text            string            `json:"text"`
	Edited          bool              `json:"edited,omitempty"`
	Deleted         bool              `json:"deleted,omitempty"`
	EphemeralUserID int64             `json:"ephemeral_user_id,omitempty"`
	Buttons         [][]InlineButton  `json:"buttons,omitempty"`
	RequestChats    []RequestChatSpec `json:"request_chats,omitempty"`
	KeyboardRemoved bool              `json:"keyboard_removed,omitempty"`
	DocumentName    string            `json:"document_name,omitempty"`
	DocumentBody    string            `json:"document_body,omitempty"`
	CreatedAt       time.Time         `json:"created_at"`
}

// InviteLink tracks one Telegram invite link created by the bot.
type InviteLink struct {
	URL                string `json:"url"`
	ChatID             int64  `json:"chat_id"`
	Name               string `json:"name"`
	CreatesJoinRequest bool   `json:"creates_join_request"`
	MemberLimit        int    `json:"member_limit,omitempty"`
	ExpireDate         int64  `json:"expire_date,omitempty"`
	UsedCount          int    `json:"used_count,omitempty"`
}

// CallbackAnswer records one answerCallbackQuery toast/alert from the bot.
type CallbackAnswer struct {
	Seq        int       `json:"seq"`
	At         time.Time `json:"at"`
	CallbackID string    `json:"callback_id"`
	Text       string    `json:"text"`
	ShowAlert  bool      `json:"show_alert"`
}

// APICall logs one Bot API call intercepted by tgfake.
type APICall struct {
	Seq     int       `json:"seq"`
	At      time.Time `json:"at"`
	Method  string    `json:"method"`
	Summary string    `json:"summary"`
	Ok      bool      `json:"ok"`
	Error   string    `json:"error,omitempty"`
	Unknown bool      `json:"unknown,omitempty"`
}

// CommandSet records one setMyCommands call (scope + language + commands).
type CommandSet struct {
	Scope    string              `json:"scope"`
	Language string              `json:"language"`
	Commands []telego.BotCommand `json:"commands"`
}

// Snapshot is a full deterministic copy of tgfake state.
type Snapshot struct {
	BotUser         User                        `json:"bot_user"`
	Users           []User                      `json:"users"`
	Chats           []Chat                      `json:"chats"`
	Members         map[int64][]Member          `json:"members"`
	Messages        map[int64][]Message         `json:"messages"`
	InviteLinks     []InviteLink                `json:"invite_links"`
	CallbackAnswers []CallbackAnswer            `json:"callback_answers"`
	APICalls        []APICall                   `json:"api_calls"`
	CommandSets     []CommandSet                `json:"command_sets"`
	PendingJoins    map[int64][]int64           `json:"pending_joins"`
	ActiveKeyboards map[int64][]RequestChatSpec `json:"active_keyboards"`
}

// Client implements telegoapi.Caller over an in-memory simulated Telegram world.
type Client struct {
	mu              sync.Mutex
	botUser         User
	users           map[int64]User
	chats           map[int64]Chat
	members         map[int64]map[int64]Member
	messages        map[int64][]Message
	inviteLinks     map[string]InviteLink
	pendingJoins    map[int64]map[int64]bool
	activeKeyboards map[int64][]RequestChatSpec
	callbackAnswers []CallbackAnswer
	apiCalls        []APICall
	commandSets     []CommandSet
	errByMethod     map[string]error
	rejectEphemeral bool
	nextMsgID       int
	nextUpdateID    int
	nextCallbackID  int
	nextInviteSeq   int
	nextCallSeq     int
}

// New creates a new tgfake client with default bot identity.
func New() *Client {
	bot := User{
		ID:           999,
		Username:     "imsub_sandbox_bot",
		FirstName:    "ImSub",
		LanguageCode: "en",
		IsBot:        true,
	}
	c := &Client{
		botUser:         bot,
		users:           map[int64]User{bot.ID: bot},
		chats:           make(map[int64]Chat),
		members:         make(map[int64]map[int64]Member),
		messages:        make(map[int64][]Message),
		inviteLinks:     make(map[string]InviteLink),
		pendingJoins:    make(map[int64]map[int64]bool),
		activeKeyboards: make(map[int64][]RequestChatSpec),
		errByMethod:     make(map[string]error),
	}
	return c
}

// BotUser returns the bot's Telegram identity.
func (c *Client) BotUser() User {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.botUser
}

// SetMethodError injects a synthetic error for a Bot API method (nil clears it).
func (c *Client) SetMethodError(method string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		delete(c.errByMethod, method)
		return
	}
	c.errByMethod[method] = err
}

// SetRejectEphemeral configures whether sendMessage with ephemeral_message_parameters fails with a Bad Request.
func (c *Client) SetRejectEphemeral(reject bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rejectEphemeral = reject
}

// UpsertUser registers or updates a Telegram user and ensures their private DM chat exists.
func (c *Client) UpsertUser(u User) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if u.LanguageCode == "" {
		u.LanguageCode = "en"
	}
	c.users[u.ID] = u
	if _, exists := c.chats[u.ID]; !exists && !u.IsBot {
		c.chats[u.ID] = Chat{ID: u.ID, Type: chatTypePrivate, Title: u.DisplayName()}
	}
}

// UpsertChat registers or updates a Telegram group/supergroup chat.
func (c *Client) UpsertChat(chat Chat) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if chat.Type == "" {
		chat.Type = chatTypeSupergroup
	}
	c.chats[chat.ID] = chat
	if c.members[chat.ID] == nil {
		c.members[chat.ID] = make(map[int64]Member)
	}
}

// SetMember sets a user's membership and rights in a group.
func (c *Client) SetMember(chatID int64, m Member) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.members[chatID] == nil {
		c.members[chatID] = make(map[int64]Member)
	}
	c.members[chatID][m.UserID] = m
}

// Member returns a user's current membership record in chatID.
func (c *Client) Member(chatID, userID int64) (Member, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.members[chatID][userID]
	return m, ok
}

// Chat returns a chat record if present.
func (c *Client) Chat(chatID int64) (Chat, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.chats[chatID]
	return ch, ok
}

// User returns a user record if present.
func (c *Client) User(userID int64) (User, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	u, ok := c.users[userID]
	return u, ok
}

// GroupMembers returns active members (non-left, non-kicked) in chatID sorted by UserID.
func (c *Client) GroupMembers(chatID int64) []Member {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeMembersLocked(chatID)
}

func (c *Client) activeMembersLocked(chatID int64) []Member {
	var out []Member
	for _, m := range c.members[chatID] {
		if isActiveStatus(m.Status) {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b Member) int {
		switch {
		case a.UserID < b.UserID:
			return -1
		case a.UserID > b.UserID:
			return 1
		default:
			return 0
		}
	})
	return out
}

// ResolveInviteLink resolves a synthetic invite link URL to its chat ID and validates expiry.
func (c *Client) ResolveInviteLink(linkURL string) (InviteLink, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	inv, ok := c.inviteLinks[linkURL]
	if !ok {
		return InviteLink{}, fmt.Errorf("%w: %q", errUnknownInviteLink, linkURL)
	}
	if inv.ExpireDate > 0 && clock.Now().Unix() > inv.ExpireDate {
		return InviteLink{}, fmt.Errorf("%w: %q", errInviteLinkExpired, linkURL)
	}
	return inv, nil
}

// RecordUserMessage appends a user-authored message to chatID and returns a telego.Update.
func (c *Client) RecordUserMessage(userID, chatID int64, threadID int, text string) (telego.Update, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	user, ok := c.users[userID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownUser, userID)
	}
	chat, ok := c.chats[chatID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, chatID)
	}

	c.nextMsgID++
	c.nextUpdateID++
	msgID := c.nextMsgID
	now := clock.Now()

	c.messages[chatID] = append(c.messages[chatID], Message{
		ID:        msgID,
		ChatID:    chatID,
		ThreadID:  threadID,
		FromID:    user.ID,
		FromName:  user.DisplayName(),
		IsBot:     user.IsBot,
		Text:      text,
		CreatedAt: now,
	})

	tgUser := user.TelegoUser()
	tgMsg := &telego.Message{
		MessageID:       msgID,
		From:            &tgUser,
		Date:            now.Unix(),
		Chat:            chat.TelegoChat(),
		Text:            text,
		MessageThreadID: threadID,
		IsTopicMessage:  threadID > 0,
	}
	if strings.HasPrefix(text, "/") {
		cmdEnd := strings.IndexAny(text, " \t\n")
		if cmdEnd < 0 {
			cmdEnd = len(text)
		}
		tgMsg.Entities = []telego.MessageEntity{{
			Type:   telego.EntityTypeBotCommand,
			Offset: 0,
			Length: cmdEnd,
		}}
	}
	return telego.Update{
		UpdateID: c.nextUpdateID,
		Message:  tgMsg,
	}, nil
}

// BuildCallbackUpdate creates a telego.Update for a user clicking an inline callback button.
func (c *Client) BuildCallbackUpdate(userID, chatID int64, msgID int, data string) (telego.Update, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	user, ok := c.users[userID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownUser, userID)
	}
	chat, ok := c.chats[chatID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, chatID)
	}
	c.nextUpdateID++
	c.nextCallbackID++
	return telego.Update{
		UpdateID: c.nextUpdateID,
		CallbackQuery: &telego.CallbackQuery{
			ID:   fmt.Sprintf("cb-%d", c.nextCallbackID),
			From: user.TelegoUser(),
			Message: &telego.Message{
				MessageID: msgID,
				Chat:      chat.TelegoChat(),
			},
			Data: data,
		},
	}, nil
}

// BuildJoinViaInviteUpdate simulates a user opening an invite link.
// If the link uses join requests, it emits ChatJoinRequest; otherwise it adds the member and emits ChatMember.
func (c *Client) BuildJoinViaInviteUpdate(userID int64, inviteURL string) (telego.Update, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	user, ok := c.users[userID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownUser, userID)
	}
	inv, ok := c.inviteLinks[inviteURL]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %q", errUnknownInviteLink, inviteURL)
	}
	if inv.ExpireDate > 0 && clock.Now().Unix() > inv.ExpireDate {
		return telego.Update{}, fmt.Errorf("%w: %q", errInviteLinkExpired, inviteURL)
	}
	chat, ok := c.chats[inv.ChatID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, inv.ChatID)
	}
	inv.UsedCount++
	c.inviteLinks[inviteURL] = inv
	c.nextUpdateID++
	now := clock.Now().Unix()

	if inv.CreatesJoinRequest {
		if c.pendingJoins[inv.ChatID] == nil {
			c.pendingJoins[inv.ChatID] = make(map[int64]bool)
		}
		c.pendingJoins[inv.ChatID][userID] = true
		return telego.Update{
			UpdateID: c.nextUpdateID,
			ChatJoinRequest: &telego.ChatJoinRequest{
				Chat:       chat.TelegoChat(),
				From:       user.TelegoUser(),
				UserChatID: user.ID,
				Date:       now,
				InviteLink: &telego.ChatInviteLink{
					InviteLink:         inv.URL,
					Name:               inv.Name,
					CreatesJoinRequest: true,
					ExpireDate:         inv.ExpireDate,
				},
			},
		}, nil
	}

	return c.setMemberAndEmitLocked(chat, user, Member{UserID: user.ID, Status: telego.MemberStatusMember}), nil
}

// BuildDirectJoinUpdate adds a user directly to chatID (bypassing an invite link) and emits ChatMember.
func (c *Client) BuildDirectJoinUpdate(chatID, userID int64) (telego.Update, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	user, ok := c.users[userID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownUser, userID)
	}
	chat, ok := c.chats[chatID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, chatID)
	}
	return c.setMemberAndEmitLocked(chat, user, Member{UserID: user.ID, Status: telego.MemberStatusMember}), nil
}

// BuildMemberLeaveUpdate marks a user as left in chatID and emits ChatMember.
func (c *Client) BuildMemberLeaveUpdate(chatID, userID int64) (telego.Update, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	user, ok := c.users[userID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownUser, userID)
	}
	chat, ok := c.chats[chatID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, chatID)
	}
	return c.setMemberAndEmitLocked(chat, user, Member{UserID: user.ID, Status: telego.MemberStatusLeft}), nil
}

// BuildBotRightsUpdate updates the bot's membership/rights in chatID and emits MyChatMember.
func (c *Client) BuildBotRightsUpdate(chatID, actorUserID int64, newMember Member) (telego.Update, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	chat, ok := c.chats[chatID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, chatID)
	}
	actor, ok := c.users[actorUserID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownUser, actorUserID)
	}
	if c.members[chatID] == nil {
		c.members[chatID] = make(map[int64]Member)
	}
	oldMem, hadOld := c.members[chatID][c.botUser.ID]
	if !hadOld {
		oldMem = Member{UserID: c.botUser.ID, Status: telego.MemberStatusLeft}
	}
	newMember.UserID = c.botUser.ID
	c.members[chatID][c.botUser.ID] = newMember
	c.nextUpdateID++
	return telego.Update{
		UpdateID: c.nextUpdateID,
		MyChatMember: &telego.ChatMemberUpdated{
			Chat:          chat.TelegoChat(),
			From:          actor.TelegoUser(),
			Date:          clock.Now().Unix(),
			OldChatMember: memberToTelego(oldMem, c.botUser),
			NewChatMember: memberToTelego(newMember, c.botUser),
		},
	}, nil
}

// BuildChatSharedUpdate simulates a user picking a group via KeyboardButtonRequestChat in DM.
// It also adds the bot to the selected group with invite+restrict rights (matching Telegram's native dialog).
func (c *Client) BuildChatSharedUpdate(userID int64, requestID int32, sharedChatID int64, grantManageTags bool) (telego.Update, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	user, ok := c.users[userID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownUser, userID)
	}
	dmChat, ok := c.chats[userID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, userID)
	}
	sharedChat, ok := c.chats[sharedChatID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, sharedChatID)
	}
	if c.members[sharedChatID] == nil {
		c.members[sharedChatID] = make(map[int64]Member)
	}
	callerMember := c.members[sharedChatID][userID]
	if callerMember.Status == telego.MemberStatusCreator || callerMember.Status == telego.MemberStatusAdministrator {
		existingBot := c.members[sharedChatID][c.botUser.ID]
		c.members[sharedChatID][c.botUser.ID] = Member{
			UserID:             c.botUser.ID,
			Status:             telego.MemberStatusAdministrator,
			CanInviteUsers:     true,
			CanRestrictMembers: true,
			CanManageTags:      existingBot.CanManageTags || grantManageTags,
		}
	}
	c.nextMsgID++
	c.nextUpdateID++
	tgUser := user.TelegoUser()
	return telego.Update{
		UpdateID: c.nextUpdateID,
		Message: &telego.Message{
			MessageID: c.nextMsgID,
			From:      &tgUser,
			Date:      clock.Now().Unix(),
			Chat:      dmChat.TelegoChat(),
			ChatShared: &telego.ChatShared{
				RequestID: int(requestID),
				ChatID:    sharedChat.ID,
				Title:     sharedChat.Title,
			},
		},
	}, nil
}

// BuildMigrateToSupergroupUpdate migrates a basic group to a new supergroup chat ID and emits migrate_to_chat_id.
func (c *Client) BuildMigrateToSupergroupUpdate(oldChatID, newChatID, actorUserID int64) (telego.Update, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	oldChat, ok := c.chats[oldChatID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownChat, oldChatID)
	}
	actor, ok := c.users[actorUserID]
	if !ok {
		return telego.Update{}, fmt.Errorf("%w: %d", errUnknownUser, actorUserID)
	}
	newChat := oldChat
	newChat.ID = newChatID
	newChat.Type = chatTypeSupergroup
	c.chats[newChatID] = newChat
	c.members[newChatID] = make(map[int64]Member, len(c.members[oldChatID]))
	maps.Copy(c.members[newChatID], c.members[oldChatID])
	c.nextMsgID++
	c.nextUpdateID++
	tgActor := actor.TelegoUser()
	return telego.Update{
		UpdateID: c.nextUpdateID,
		Message: &telego.Message{
			MessageID:       c.nextMsgID,
			From:            &tgActor,
			Date:            clock.Now().Unix(),
			Chat:            oldChat.TelegoChat(),
			MigrateToChatID: newChatID,
		},
	}, nil
}

func (c *Client) setMemberAndEmitLocked(chat Chat, user User, next Member) telego.Update {
	if c.members[chat.ID] == nil {
		c.members[chat.ID] = make(map[int64]Member)
	}
	prev, hadPrev := c.members[chat.ID][user.ID]
	if !hadPrev {
		prev = Member{UserID: user.ID, Status: telego.MemberStatusLeft}
	}
	c.members[chat.ID][user.ID] = next
	c.nextUpdateID++
	return telego.Update{
		UpdateID: c.nextUpdateID,
		ChatMember: &telego.ChatMemberUpdated{
			Chat:          chat.TelegoChat(),
			From:          user.TelegoUser(),
			Date:          clock.Now().Unix(),
			OldChatMember: memberToTelego(prev, user),
			NewChatMember: memberToTelego(next, user),
		},
	}
}

// Call implements telegoapi.Caller for all Bot API methods used by imsub.
func (c *Client) Call(_ context.Context, rawURL string, data *telegoapi.RequestData) (*telegoapi.Response, error) {
	method := rawURL[strings.LastIndex(rawURL, "/")+1:]

	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.errByMethod[method]; err != nil {
		c.logCallLocked(method, "", false, err.Error(), false)
		return nil, err
	}

	switch method {
	case "getMe":
		c.logCallLocked(method, "", true, "", false)
		return okResponse(c.botUser.TelegoUser()), nil
	case "sendMessage":
		return c.handleSendMessageLocked(data)
	case "sendRichMessage":
		return c.handleSendRichMessageLocked(data)
	case "editMessageText":
		return c.handleEditMessageTextLocked(data)
	case "editMessageReplyMarkup":
		return c.handleEditReplyMarkupLocked(data)
	case "deleteMessage":
		return c.handleDeleteMessageLocked(data)
	case "answerCallbackQuery":
		return c.handleAnswerCallbackLocked(data)
	case "sendDocument":
		return c.handleSendDocumentLocked(data), nil
	case "getChat":
		return c.handleGetChatLocked(data)
	case "getChatMember":
		return c.handleGetChatMemberLocked(data)
	case "getChatMemberCount":
		return c.handleGetChatMemberCountLocked(data)
	case "getChatAdministrators":
		return c.handleGetChatAdminsLocked(data)
	case "createChatInviteLink":
		return c.handleCreateInviteLinkLocked(data)
	case "approveChatJoinRequest":
		return c.handleApproveJoinRequestLocked(data)
	case "declineChatJoinRequest":
		return c.handleDeclineJoinRequestLocked(data)
	case "banChatMember":
		return c.handleBanChatMemberLocked(data)
	case "unbanChatMember":
		return c.handleUnbanChatMemberLocked(data)
	case "setChatMemberTag":
		return c.handleSetChatMemberTagLocked(data)
	case "setMyCommands":
		return c.handleSetMyCommandsLocked(data)
	case "deleteMyCommands", "setMyShortDescription", "setMyDescription", "setMySettings", "setChatMenuButton", "setWebhook", "editEphemeralMessageText", "deleteEphemeralMessage":
		c.logCallLocked(method, "", true, "", false)
		return okResponse(true), nil
	default:
		c.logCallLocked(method, "unhandled method", true, "", true)
		return okResponse(true), nil
	}
}

func (c *Client) handleSendMessageLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID          any             `json:"chat_id"`
		MessageThreadID int             `json:"message_thread_id"`
		Text            string          `json:"text"`
		ReplyMarkup     json.RawMessage `json:"reply_markup"`
		ReplyParameters *struct {
			MessageID int `json:"message_id"`
		} `json:"reply_parameters"`
		Ephemeral *struct {
			ReceiverUserID int64 `json:"receiver_user_id"`
		} `json:"ephemeral_message_parameters"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode sendMessage: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	var ephemeralUID int64
	if params.Ephemeral != nil {
		if c.rejectEphemeral {
			c.logCallLocked("sendMessage", fmt.Sprintf("chat=%d ephemeral rejected", chatID), false, "Bad Request: ephemeral message rejected", false)
			return &telegoapi.Response{
				Ok:    false,
				Error: &telegoapi.Error{ErrorCode: 400, Description: "Bad Request: ephemeral message not supported"},
			}, nil
		}
		ephemeralUID = params.Ephemeral.ReceiverUserID
	}

	buttons, reqChats, kbRemoved := parseReplyMarkup(params.ReplyMarkup)
	if len(reqChats) > 0 {
		c.activeKeyboards[chatID] = append([]RequestChatSpec(nil), reqChats...)
	}
	if kbRemoved {
		delete(c.activeKeyboards, chatID)
	}

	c.nextMsgID++
	msgID := c.nextMsgID
	var replyToID int
	if params.ReplyParameters != nil {
		replyToID = params.ReplyParameters.MessageID
	}
	msg := Message{
		ID:              msgID,
		ChatID:          chatID,
		ThreadID:        params.MessageThreadID,
		ReplyToID:       replyToID,
		FromID:          c.botUser.ID,
		FromName:        c.botUser.DisplayName(),
		IsBot:           true,
		Text:            params.Text,
		EphemeralUserID: ephemeralUID,
		Buttons:         buttons,
		RequestChats:    reqChats,
		KeyboardRemoved: kbRemoved,
		CreatedAt:       clock.Now(),
	}
	c.messages[chatID] = append(c.messages[chatID], msg)

	summary := fmt.Sprintf("chat=%d msg=%d", chatID, msgID)
	if ephemeralUID != 0 {
		summary += fmt.Sprintf(" ephemeral=%d", ephemeralUID)
	}
	c.logCallLocked("sendMessage", summary, true, "", false)

	// Per Telegram Bot API 10.2, ephemeral sends return message_id 0 on the standard message namespace.
	returnedID := msgID
	if ephemeralUID != 0 {
		returnedID = 0
	}
	chat := c.chats[chatID]
	if chat.ID == 0 {
		chat = Chat{ID: chatID, Type: chatTypePrivate}
	}
	return okResponse(telego.Message{
		MessageID: returnedID,
		Date:      msg.CreatedAt.Unix(),
		Chat:      chat.TelegoChat(),
		Text:      params.Text,
	}), nil
}

func (c *Client) handleSendRichMessageLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var (
		chatID          int64
		threadID        int
		replyToID       int
		ephemeralUID    int64
		hasEphemeral    bool
		rawRichMessage  json.RawMessage
		rawReplyMarkup  json.RawMessage
		attachedFiles   = make(map[string]string)
		firstFileName   string
		firstFileBody   string
	)

	if mediaType, mediaParams, parseErr := mime.ParseMediaType(data.ContentType); parseErr == nil && strings.HasPrefix(mediaType, "multipart/") {
		var reader io.Reader
		if len(data.BodyRaw) > 0 {
			reader = bytes.NewReader(data.BodyRaw)
		} else if data.BodyStream != nil {
			reader = data.BodyStream
		}
		if reader != nil {
			mr := multipart.NewReader(reader, mediaParams["boundary"])
			for {
				part, partErr := mr.NextPart()
				if partErr != nil {
					break
				}
				raw, _ := io.ReadAll(part)
				switch part.FormName() {
				case "chat_id":
					chatID, _ = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
				case "message_thread_id":
					threadID, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
				case "rich_message":
					rawRichMessage = append(json.RawMessage(nil), raw...)
				case "reply_markup":
					rawReplyMarkup = append(json.RawMessage(nil), raw...)
				case "ephemeral_message_parameters":
					var eph struct {
						ReceiverUserID int64 `json:"receiver_user_id"`
					}
					if json.Unmarshal(raw, &eph) == nil {
						hasEphemeral = true
						ephemeralUID = eph.ReceiverUserID
					}
				default:
					if fn := part.FileName(); fn != "" {
						attachedFiles[fn] = string(raw)
						if firstFileName == "" {
							firstFileName = fn
							firstFileBody = string(raw)
						}
					}
				}
				_ = part.Close()
			}
		}
	} else {
		var params struct {
			ChatID          any             `json:"chat_id"`
			MessageThreadID int             `json:"message_thread_id"`
			RichMessage     json.RawMessage `json:"rich_message"`
			ReplyMarkup     json.RawMessage `json:"reply_markup"`
			ReplyParameters *struct {
				MessageID int `json:"message_id"`
			} `json:"reply_parameters"`
			Ephemeral *struct {
				ReceiverUserID int64 `json:"receiver_user_id"`
			} `json:"ephemeral_message_parameters"`
		}
		if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
			return nil, fmt.Errorf("decode sendRichMessage: %w", err)
		}
		chatID = parseChatIDAny(params.ChatID)
		threadID = params.MessageThreadID
		rawRichMessage = params.RichMessage
		rawReplyMarkup = params.ReplyMarkup
		if params.ReplyParameters != nil {
			replyToID = params.ReplyParameters.MessageID
		}
		if params.Ephemeral != nil {
			hasEphemeral = true
			ephemeralUID = params.Ephemeral.ReceiverUserID
		}
	}

	if hasEphemeral && c.rejectEphemeral {
		c.logCallLocked("sendRichMessage", fmt.Sprintf("chat=%d ephemeral rejected", chatID), false, "Bad Request: ephemeral message rejected", false)
		return &telegoapi.Response{
			Ok:    false,
			Error: &telegoapi.Error{ErrorCode: 400, Description: "Bad Request: ephemeral message not supported"},
		}, nil
	}

	text, docName, docBody := extractRichMessageSummary(rawRichMessage, attachedFiles)
	if docName == "" && firstFileName != "" {
		docName = firstFileName
		docBody = firstFileBody
	}
	buttons, reqChats, kbRemoved := parseReplyMarkup(rawReplyMarkup)
	if len(reqChats) > 0 {
		c.activeKeyboards[chatID] = append([]RequestChatSpec(nil), reqChats...)
	}
	if kbRemoved {
		delete(c.activeKeyboards, chatID)
	}

	c.nextMsgID++
	msgID := c.nextMsgID
	msg := Message{
		ID:              msgID,
		ChatID:          chatID,
		ThreadID:        threadID,
		ReplyToID:       replyToID,
		FromID:          c.botUser.ID,
		FromName:        c.botUser.DisplayName(),
		IsBot:           true,
		Text:            text,
		EphemeralUserID: ephemeralUID,
		Buttons:         buttons,
		RequestChats:    reqChats,
		KeyboardRemoved: kbRemoved,
		DocumentName:    docName,
		DocumentBody:    docBody,
		CreatedAt:       clock.Now(),
	}
	c.messages[chatID] = append(c.messages[chatID], msg)

	summary := fmt.Sprintf("chat=%d msg=%d", chatID, msgID)
	if ephemeralUID != 0 {
		summary += fmt.Sprintf(" ephemeral=%d", ephemeralUID)
	}
	if docName != "" {
		summary += fmt.Sprintf(" file=%s", docName)
	}
	c.logCallLocked("sendRichMessage", summary, true, "", false)

	returnedID := msgID
	if ephemeralUID != 0 {
		returnedID = 0
	}
	chat := c.chats[chatID]
	if chat.ID == 0 {
		chat = Chat{ID: chatID, Type: chatTypePrivate}
	}
	return okResponse(telego.Message{
		MessageID: returnedID,
		Date:      msg.CreatedAt.Unix(),
		Chat:      chat.TelegoChat(),
		Text:      text,
	}), nil
}

func extractRichMessageSummary(raw json.RawMessage, attachedFiles map[string]string) (text, docName, docBody string) {
	if len(raw) == 0 {
		return "", "", ""
	}
	var rm struct {
		HTML   string            `json:"html"`
		Blocks []json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &rm); err != nil {
		return "", "", ""
	}
	if rm.HTML != "" {
		return rm.HTML, "", ""
	}
	var parts []string
	for _, rawBlock := range rm.Blocks {
		var blk struct {
			Type    string          `json:"type"`
			Text    json.RawMessage `json:"text"`
			Caption *struct {
				Text json.RawMessage `json:"text"`
			} `json:"caption"`
			Document *struct {
				Media string `json:"media"`
			} `json:"document"`
		}
		if err := json.Unmarshal(rawBlock, &blk); err != nil {
			continue
		}
		switch blk.Type {
		case "paragraph":
			if plain := extractRichTextPlain(blk.Text); plain != "" {
				parts = append(parts, plain)
			}
		case "document":
			if blk.Document != nil && strings.HasPrefix(blk.Document.Media, "attach://") {
				name := strings.TrimPrefix(blk.Document.Media, "attach://")
				docName = name
				docBody = attachedFiles[name]
			}
			if docName == "" && blk.Caption != nil {
				docName = extractRichTextPlain(blk.Caption.Text)
			}
		}
	}
	return strings.Join(parts, "\n\n"), docName, docBody
}

func extractRichTextPlain(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var plain string
	if err := json.Unmarshal(raw, &plain); err == nil {
		return plain
	}
	var obj struct {
		Text json.RawMessage `json:"text"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && len(obj.Text) > 0 {
		return extractRichTextPlain(obj.Text)
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err == nil {
		var b strings.Builder
		for _, item := range arr {
			b.WriteString(extractRichTextPlain(item))
		}
		return b.String()
	}
	return ""
}

func (c *Client) handleEditMessageTextLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID      any             `json:"chat_id"`
		MessageID   int             `json:"message_id"`
		Text        string          `json:"text"`
		RichMessage json.RawMessage `json:"rich_message"`
		ReplyMarkup json.RawMessage `json:"reply_markup"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode editMessageText: %w", err)
	}
	text := params.Text
	if text == "" && len(params.RichMessage) > 0 {
		text, _, _ = extractRichMessageSummary(params.RichMessage, nil)
	}
	chatID := parseChatIDAny(params.ChatID)
	buttons, _, _ := parseReplyMarkup(params.ReplyMarkup)
	list := c.messages[chatID]
	for i := range list {
		if list[i].ID == params.MessageID {
			list[i].Text = text
			list[i].Buttons = buttons
			list[i].Edited = true
			break
		}
	}
	c.messages[chatID] = list
	c.logCallLocked("editMessageText", fmt.Sprintf("chat=%d msg=%d", chatID, params.MessageID), true, "", false)
	chat := c.chats[chatID]
	if chat.ID == 0 {
		chat = Chat{ID: chatID, Type: chatTypePrivate}
	}
	return okResponse(telego.Message{
		MessageID: params.MessageID,
		Date:      clock.Now().Unix(),
		Chat:      chat.TelegoChat(),
		Text:      text,
	}), nil
}

func (c *Client) handleEditReplyMarkupLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID      any             `json:"chat_id"`
		MessageID   int             `json:"message_id"`
		ReplyMarkup json.RawMessage `json:"reply_markup"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode editMessageReplyMarkup: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	buttons, _, _ := parseReplyMarkup(params.ReplyMarkup)
	list := c.messages[chatID]
	for i := range list {
		if list[i].ID == params.MessageID {
			list[i].Buttons = buttons
			list[i].Edited = true
			break
		}
	}
	c.messages[chatID] = list
	c.logCallLocked("editMessageReplyMarkup", fmt.Sprintf("chat=%d msg=%d", chatID, params.MessageID), true, "", false)
	return okResponse(true), nil
}

func (c *Client) handleDeleteMessageLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID    any `json:"chat_id"`
		MessageID int `json:"message_id"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode deleteMessage: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	list := c.messages[chatID]
	for i := range list {
		if list[i].ID == params.MessageID {
			list[i].Deleted = true
			break
		}
	}
	c.messages[chatID] = list
	c.logCallLocked("deleteMessage", fmt.Sprintf("chat=%d msg=%d", chatID, params.MessageID), true, "", false)
	return okResponse(true), nil
}

func (c *Client) handleAnswerCallbackLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		CallbackQueryID string `json:"callback_query_id"`
		Text            string `json:"text"`
		ShowAlert       bool   `json:"show_alert"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode answerCallbackQuery: %w", err)
	}
	c.callbackAnswers = append(c.callbackAnswers, CallbackAnswer{
		Seq:        len(c.callbackAnswers) + 1,
		At:         clock.Now(),
		CallbackID: params.CallbackQueryID,
		Text:       params.Text,
		ShowAlert:  params.ShowAlert,
	})
	c.logCallLocked("answerCallbackQuery", fmt.Sprintf("alert=%t text=%q", params.ShowAlert, params.Text), true, "", false)
	return okResponse(true), nil
}

func (c *Client) handleSendDocumentLocked(data *telegoapi.RequestData) *telegoapi.Response {
	var chatID int64
	var caption, filename, body string

	var reader io.Reader
	if len(data.BodyRaw) > 0 {
		reader = bytes.NewReader(data.BodyRaw)
	} else if data.BodyStream != nil {
		reader = data.BodyStream
	}
	if reader != nil {
		if mediaType, mediaParams, parseErr := mime.ParseMediaType(data.ContentType); parseErr == nil && strings.HasPrefix(mediaType, "multipart/") {
			mr := multipart.NewReader(reader, mediaParams["boundary"])
			for {
				part, partErr := mr.NextPart()
				if partErr != nil {
					break
				}
				raw, _ := io.ReadAll(part)
				switch part.FormName() {
				case "chat_id":
					chatID, _ = strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
				case "caption":
					caption = string(raw)
				case "document":
					filename = part.FileName()
					body = string(raw)
				}
				_ = part.Close()
			}
		}
	}

	c.nextMsgID++
	msgID := c.nextMsgID
	msg := Message{
		ID:           msgID,
		ChatID:       chatID,
		FromID:       c.botUser.ID,
		FromName:     c.botUser.DisplayName(),
		IsBot:        true,
		Text:         caption,
		DocumentName: filename,
		DocumentBody: body,
		CreatedAt:    clock.Now(),
	}
	c.messages[chatID] = append(c.messages[chatID], msg)
	c.logCallLocked("sendDocument", fmt.Sprintf("chat=%d file=%s", chatID, filename), true, "", false)
	return okResponse(telego.Message{
		MessageID: msgID,
		Date:      msg.CreatedAt.Unix(),
		Chat:      telego.Chat{ID: chatID, Type: chatTypePrivate},
	})
}

func (c *Client) handleGetChatLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID any `json:"chat_id"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode getChat: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	chat, ok := c.chats[chatID]
	if !ok {
		c.logCallLocked("getChat", fmt.Sprintf("chat=%d not found", chatID), false, "chat not found", false)
		return &telegoapi.Response{Ok: false, Error: &telegoapi.Error{ErrorCode: 400, Description: "Bad Request: chat not found"}}, nil
	}
	c.logCallLocked("getChat", fmt.Sprintf("chat=%d", chatID), true, "", false)
	return okResponse(telego.ChatFullInfo{
		ID:            chat.ID,
		Type:          chat.Type,
		Title:         chat.Title,
		Username:      chat.Username,
		IsForum:       chat.IsForum,
		JoinByRequest: chat.JoinByRequest,
	}), nil
}

func (c *Client) handleGetChatMemberLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID any   `json:"chat_id"`
		UserID int64 `json:"user_id"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode getChatMember: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	user := c.users[params.UserID]
	if user.ID == 0 {
		user = User{ID: params.UserID, FirstName: fmt.Sprintf("User %d", params.UserID)}
	}
	mem, ok := c.members[chatID][params.UserID]
	if !ok {
		mem = Member{UserID: params.UserID, Status: telego.MemberStatusLeft}
	}
	c.logCallLocked("getChatMember", fmt.Sprintf("chat=%d user=%d status=%s", chatID, params.UserID, mem.Status), true, "", false)
	return okResponse(memberToTelego(mem, user)), nil
}

func (c *Client) handleGetChatMemberCountLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID any `json:"chat_id"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode getChatMemberCount: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	count := len(c.activeMembersLocked(chatID))
	c.logCallLocked("getChatMemberCount", fmt.Sprintf("chat=%d count=%d", chatID, count), true, "", false)
	return okResponse(count), nil
}

func (c *Client) handleGetChatAdminsLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID any `json:"chat_id"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode getChatAdministrators: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	var admins []telego.ChatMember
	for _, mem := range c.activeMembersLocked(chatID) {
		if mem.Status != telego.MemberStatusAdministrator && mem.Status != telego.MemberStatusCreator {
			continue
		}
		user := c.users[mem.UserID]
		if user.ID == 0 {
			user = User{ID: mem.UserID, FirstName: fmt.Sprintf("User %d", mem.UserID)}
		}
		admins = append(admins, memberToTelego(mem, user))
	}
	c.logCallLocked("getChatAdministrators", fmt.Sprintf("chat=%d count=%d", chatID, len(admins)), true, "", false)
	return okResponse(admins), nil
}

func (c *Client) handleCreateInviteLinkLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID             any    `json:"chat_id"`
		Name               string `json:"name"`
		ExpireDate         int64  `json:"expire_date"`
		MemberLimit        int    `json:"member_limit"`
		CreatesJoinRequest bool   `json:"creates_join_request"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode createChatInviteLink: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	c.nextInviteSeq++
	linkURL := fmt.Sprintf("https://t.me/+sandbox_%d_%d", absInt64(chatID), c.nextInviteSeq)
	inv := InviteLink{
		URL:                linkURL,
		ChatID:             chatID,
		Name:               params.Name,
		CreatesJoinRequest: params.CreatesJoinRequest,
		MemberLimit:        params.MemberLimit,
		ExpireDate:         params.ExpireDate,
	}
	c.inviteLinks[linkURL] = inv
	c.logCallLocked("createChatInviteLink", fmt.Sprintf("chat=%d name=%s url=%s", chatID, params.Name, linkURL), true, "", false)
	return okResponse(telego.ChatInviteLink{
		InviteLink:         inv.URL,
		Name:               inv.Name,
		CreatesJoinRequest: inv.CreatesJoinRequest,
		MemberLimit:        inv.MemberLimit,
		ExpireDate:         inv.ExpireDate,
	}), nil
}

func (c *Client) handleApproveJoinRequestLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID any   `json:"chat_id"`
		UserID int64 `json:"user_id"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode approveChatJoinRequest: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	delete(c.pendingJoins[chatID], params.UserID)
	if c.members[chatID] == nil {
		c.members[chatID] = make(map[int64]Member)
	}
	c.members[chatID][params.UserID] = Member{
		UserID: params.UserID,
		Status: telego.MemberStatusMember,
	}
	c.logCallLocked("approveChatJoinRequest", fmt.Sprintf("chat=%d user=%d", chatID, params.UserID), true, "", false)
	return okResponse(true), nil
}

func (c *Client) handleDeclineJoinRequestLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID any   `json:"chat_id"`
		UserID int64 `json:"user_id"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode declineChatJoinRequest: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	delete(c.pendingJoins[chatID], params.UserID)
	c.logCallLocked("declineChatJoinRequest", fmt.Sprintf("chat=%d user=%d", chatID, params.UserID), true, "", false)
	return okResponse(true), nil
}

func (c *Client) handleBanChatMemberLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID    any   `json:"chat_id"`
		UserID    int64 `json:"user_id"`
		UntilDate int64 `json:"until_date"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode banChatMember: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	botMem := c.members[chatID][c.botUser.ID]
	if botMem.Status != telego.MemberStatusCreator && (botMem.Status != telego.MemberStatusAdministrator || !botMem.CanRestrictMembers) {
		c.logCallLocked("banChatMember", fmt.Sprintf("chat=%d user=%d forbidden", chatID, params.UserID), false, "Bad Request: not enough rights", false)
		return &telegoapi.Response{Ok: false, Error: &telegoapi.Error{ErrorCode: 400, Description: "Bad Request: not enough rights to restrict/unrestrict chat member"}}, nil
	}
	if c.members[chatID] == nil {
		c.members[chatID] = make(map[int64]Member)
	}
	mem := c.members[chatID][params.UserID]
	mem.UserID = params.UserID
	mem.Status = telego.MemberStatusBanned
	mem.Tag = ""
	mem.BannedUntil = params.UntilDate
	c.members[chatID][params.UserID] = mem
	c.logCallLocked("banChatMember", fmt.Sprintf("chat=%d user=%d", chatID, params.UserID), true, "", false)
	return okResponse(true), nil
}

func (c *Client) handleUnbanChatMemberLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID any   `json:"chat_id"`
		UserID int64 `json:"user_id"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode unbanChatMember: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	if mem, ok := c.members[chatID][params.UserID]; ok && mem.Status == telego.MemberStatusBanned {
		mem.Status = telego.MemberStatusLeft
		mem.BannedUntil = 0
		c.members[chatID][params.UserID] = mem
	}
	c.logCallLocked("unbanChatMember", fmt.Sprintf("chat=%d user=%d", chatID, params.UserID), true, "", false)
	return okResponse(true), nil
}

func (c *Client) handleSetChatMemberTagLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		ChatID any    `json:"chat_id"`
		UserID int64  `json:"user_id"`
		Tag    string `json:"tag"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode setChatMemberTag: %w", err)
	}
	chatID := parseChatIDAny(params.ChatID)
	botMem := c.members[chatID][c.botUser.ID]
	if botMem.Status != telego.MemberStatusCreator && (botMem.Status != telego.MemberStatusAdministrator || !botMem.CanManageTags) {
		c.logCallLocked("setChatMemberTag", fmt.Sprintf("chat=%d user=%d no tag right", chatID, params.UserID), false, "Bad Request: not enough rights to manage tags", false)
		return &telegoapi.Response{Ok: false, Error: &telegoapi.Error{ErrorCode: 400, Description: "Bad Request: not enough rights to manage tags"}}, nil
	}
	if c.members[chatID] == nil {
		c.members[chatID] = make(map[int64]Member)
	}
	mem := c.members[chatID][params.UserID]
	mem.UserID = params.UserID
	mem.Tag = params.Tag
	c.members[chatID][params.UserID] = mem
	c.logCallLocked("setChatMemberTag", fmt.Sprintf("chat=%d user=%d tag=%q", chatID, params.UserID, params.Tag), true, "", false)
	return okResponse(true), nil
}

func (c *Client) handleSetMyCommandsLocked(data *telegoapi.RequestData) (*telegoapi.Response, error) {
	var params struct {
		Commands     []telego.BotCommand `json:"commands"`
		LanguageCode string              `json:"language_code"`
		Scope        struct {
			Type string `json:"type"`
		} `json:"scope"`
	}
	if err := json.Unmarshal(data.BodyRaw, &params); err != nil {
		return nil, fmt.Errorf("decode setMyCommands: %w", err)
	}
	scope := params.Scope.Type
	if scope == "" {
		scope = "default"
	}
	c.commandSets = append(c.commandSets, CommandSet{
		Scope:    scope,
		Language: params.LanguageCode,
		Commands: append([]telego.BotCommand(nil), params.Commands...),
	})
	c.logCallLocked("setMyCommands", fmt.Sprintf("scope=%s lang=%s count=%d", scope, params.LanguageCode, len(params.Commands)), true, "", false)
	return okResponse(true), nil
}

func (c *Client) logCallLocked(method, summary string, ok bool, errText string, unknown bool) {
	c.nextCallSeq++
	c.apiCalls = append(c.apiCalls, APICall{
		Seq:     c.nextCallSeq,
		At:      clock.Now(),
		Method:  method,
		Summary: summary,
		Ok:      ok,
		Error:   errText,
		Unknown: unknown,
	})
}

// Snapshot returns a deterministic deep copy of tgfake state.
func (c *Client) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	users := make([]User, 0, len(c.users))
	for _, u := range c.users {
		users = append(users, u)
	}
	slices.SortFunc(users, func(a, b User) int { return compareInt64(a.ID, b.ID) })

	chats := make([]Chat, 0, len(c.chats))
	for _, ch := range c.chats {
		chats = append(chats, ch)
	}
	slices.SortFunc(chats, func(a, b Chat) int { return compareInt64(a.ID, b.ID) })

	members := make(map[int64][]Member, len(c.members))
	for cid, mset := range c.members {
		list := make([]Member, 0, len(mset))
		for _, m := range mset {
			list = append(list, m)
		}
		slices.SortFunc(list, func(a, b Member) int { return compareInt64(a.UserID, b.UserID) })
		members[cid] = list
	}

	messages := make(map[int64][]Message, len(c.messages))
	for cid, list := range c.messages {
		cp := make([]Message, len(list))
		copy(cp, list)
		messages[cid] = cp
	}

	links := make([]InviteLink, 0, len(c.inviteLinks))
	for _, inv := range c.inviteLinks {
		links = append(links, inv)
	}
	slices.SortFunc(links, func(a, b InviteLink) int { return strings.Compare(a.URL, b.URL) })

	pending := make(map[int64][]int64, len(c.pendingJoins))
	for cid, set := range c.pendingJoins {
		var uids []int64
		for uid, v := range set {
			if v {
				uids = append(uids, uid)
			}
		}
		slices.Sort(uids)
		if len(uids) > 0 {
			pending[cid] = uids
		}
	}

	kbs := make(map[int64][]RequestChatSpec, len(c.activeKeyboards))
	for cid, specs := range c.activeKeyboards {
		kbs[cid] = append([]RequestChatSpec(nil), specs...)
	}

	return Snapshot{
		BotUser:         c.botUser,
		Users:           users,
		Chats:           chats,
		Members:         members,
		Messages:        messages,
		InviteLinks:     links,
		CallbackAnswers: append([]CallbackAnswer(nil), c.callbackAnswers...),
		APICalls:        append([]APICall(nil), c.apiCalls...),
		CommandSets:     append([]CommandSet(nil), c.commandSets...),
		PendingJoins:    pending,
		ActiveKeyboards: kbs,
	}
}

// Restore replaces tgfake mutable state from a Snapshot.
func (c *Client) Restore(snap Snapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.botUser = snap.BotUser
	c.users = make(map[int64]User, len(snap.Users))
	for _, u := range snap.Users {
		c.users[u.ID] = u
	}
	c.chats = make(map[int64]Chat, len(snap.Chats))
	for _, ch := range snap.Chats {
		c.chats[ch.ID] = ch
	}
	c.members = make(map[int64]map[int64]Member, len(snap.Members))
	for cid, list := range snap.Members {
		m := make(map[int64]Member, len(list))
		for _, item := range list {
			m[item.UserID] = item
		}
		c.members[cid] = m
	}
	c.messages = make(map[int64][]Message, len(snap.Messages))
	maxMsgID := 0
	for cid, list := range snap.Messages {
		cp := make([]Message, len(list))
		copy(cp, list)
		c.messages[cid] = cp
		for _, msg := range list {
			if msg.ID > maxMsgID {
				maxMsgID = msg.ID
			}
		}
	}
	c.nextMsgID = maxMsgID
	c.inviteLinks = make(map[string]InviteLink, len(snap.InviteLinks))
	for _, inv := range snap.InviteLinks {
		c.inviteLinks[inv.URL] = inv
	}
	c.pendingJoins = make(map[int64]map[int64]bool, len(snap.PendingJoins))
	for cid, uids := range snap.PendingJoins {
		set := make(map[int64]bool, len(uids))
		for _, uid := range uids {
			set[uid] = true
		}
		c.pendingJoins[cid] = set
	}
	c.activeKeyboards = make(map[int64][]RequestChatSpec, len(snap.ActiveKeyboards))
	for cid, specs := range snap.ActiveKeyboards {
		c.activeKeyboards[cid] = append([]RequestChatSpec(nil), specs...)
	}
	c.callbackAnswers = append([]CallbackAnswer(nil), snap.CallbackAnswers...)
	c.apiCalls = append([]APICall(nil), snap.APICalls...)
	c.commandSets = append([]CommandSet(nil), snap.CommandSets...)
	c.nextCallSeq = len(c.apiCalls)
}

func parseReplyMarkup(raw json.RawMessage) ([][]InlineButton, []RequestChatSpec, bool) {
	if len(raw) == 0 {
		return nil, nil, false
	}
	var payload struct {
		InlineKeyboard [][]struct {
			Text              string    `json:"text"`
			CallbackData      string    `json:"callback_data"`
			URL               string    `json:"url"`
			Style             string    `json:"style"`
			IconCustomEmojiID string    `json:"icon_custom_emoji_id"`
			Disabled          *struct{} `json:"disabled"`
			CopyText *struct {
				Text string `json:"text"`
			} `json:"copy_text"`
			WebApp *struct {
				URL string `json:"url"`
			} `json:"web_app"`
		} `json:"inline_keyboard"`
		Keyboard [][]struct {
			Text        string `json:"text"`
			RequestChat *struct {
				RequestID     int32 `json:"request_id"`
				ChatIsChannel bool  `json:"chat_is_channel"`
			} `json:"request_chat"`
		} `json:"keyboard"`
		RemoveKeyboard bool `json:"remove_keyboard"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, nil, false
	}
	var buttons [][]InlineButton
	for _, row := range payload.InlineKeyboard {
		btnRow := make([]InlineButton, 0, len(row))
		for _, b := range row {
			kind := "callback"
			target := b.CallbackData
			switch {
			case b.Disabled != nil:
				kind = "disabled"
				target = ""
			case b.URL != "":
				kind = "url"
				target = b.URL
			case b.CopyText != nil:
				kind = "copy"
				target = b.CopyText.Text
			case b.WebApp != nil:
				kind = "webapp"
				target = b.WebApp.URL
			}
			btnRow = append(btnRow, InlineButton{
				Text:              b.Text,
				Kind:              kind,
				Target:            target,
				Style:             b.Style,
				IconCustomEmojiID: b.IconCustomEmojiID,
			})
		}
		if len(btnRow) > 0 {
			buttons = append(buttons, btnRow)
		}
	}
	var reqChats []RequestChatSpec
	for _, row := range payload.Keyboard {
		for _, b := range row {
			if b.RequestChat != nil {
				reqChats = append(reqChats, RequestChatSpec{
					RequestID: b.RequestChat.RequestID,
					Label:     b.Text,
					IsChannel: b.RequestChat.ChatIsChannel,
				})
			}
		}
	}
	return buttons, reqChats, payload.RemoveKeyboard
}

func memberToTelego(m Member, u User) telego.ChatMember {
	tgUser := u.TelegoUser()
	switch m.Status {
	case telego.MemberStatusCreator:
		return &telego.ChatMemberOwner{Status: telego.MemberStatusCreator, User: tgUser}
	case telego.MemberStatusAdministrator:
		return &telego.ChatMemberAdministrator{
			Status:             telego.MemberStatusAdministrator,
			User:               tgUser,
			CanInviteUsers:     m.CanInviteUsers,
			CanRestrictMembers: m.CanRestrictMembers,
			CanManageTags:      m.CanManageTags,
		}
	case telego.MemberStatusRestricted:
		return &telego.ChatMemberRestricted{Status: telego.MemberStatusRestricted, User: tgUser, IsMember: true}
	case telego.MemberStatusBanned:
		return &telego.ChatMemberBanned{Status: telego.MemberStatusBanned, User: tgUser, UntilDate: m.BannedUntil}
	case telego.MemberStatusLeft:
		return &telego.ChatMemberLeft{Status: telego.MemberStatusLeft, User: tgUser}
	default:
		return &telego.ChatMemberMember{Status: telego.MemberStatusMember, User: tgUser}
	}
}

func isActiveStatus(status string) bool {
	switch status {
	case telego.MemberStatusCreator, telego.MemberStatusAdministrator, telego.MemberStatusMember, telego.MemberStatusRestricted:
		return true
	default:
		return false
	}
}

func parseChatIDAny(v any) int64 {
	switch val := v.(type) {
	case float64:
		return int64(val)
	case int64:
		return val
	case string:
		id, _ := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
		return id
	default:
		return 0
	}
}

func okResponse(v any) *telegoapi.Response {
	raw, err := json.Marshal(v)
	if err != nil {
		raw = json.RawMessage(`true`)
	}
	return &telegoapi.Response{Ok: true, Result: raw}
}

func compareInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
