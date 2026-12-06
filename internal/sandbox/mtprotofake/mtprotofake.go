package mtprotofake

import (
	"context"
	"fmt"
	"sync"

	"imsub/internal/sandbox/tgfake"
	"imsub/internal/transport/telegram/mtproto"

	"github.com/mymmrac/telego"
)

// Client implements app.MTProtoPort directly over tgfake membership state.
type Client struct {
	mu          sync.Mutex
	tg          *tgfake.Client
	selfUserID  int64
	failCount   int
	failErr     error
	inviteDumps int
	chatDumps   int
}

// New builds an MTProto fake bound to tg with a dedicated operator user ID.
func New(tg *tgfake.Client, selfUserID int64) *Client {
	if selfUserID == 0 {
		selfUserID = 999001
	}
	tg.UpsertUser(tgfake.User{
		ID:           selfUserID,
		Username:     "imsub_mtproto_operator",
		FirstName:    "MTProto",
		LastName:     "Operator",
		LanguageCode: "en",
	})
	return &Client{
		tg:         tg,
		selfUserID: selfUserID,
	}
}

// SelfUserID returns the operator user ID (auto-added to godAccess by app.Build).
func (c *Client) SelfUserID() int64 {
	return c.selfUserID
}

// FailNextDumps injects transient dump errors for the next count calls.
func (c *Client) FailNextDumps(count int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failCount = count
	c.failErr = err
}

// DumpMembersViaInvite resolves inviteLink in tgfake and returns all active group members.
func (c *Client) DumpMembersViaInvite(_ context.Context, inviteLink string) ([]mtproto.Member, error) {
	c.mu.Lock()
	if c.failCount > 0 && c.failErr != nil {
		c.failCount--
		err := c.failErr
		c.mu.Unlock()
		return nil, err
	}
	c.inviteDumps++
	c.mu.Unlock()

	inv, err := c.tg.ResolveInviteLink(inviteLink)
	if err != nil {
		return nil, fmt.Errorf("resolve bootstrap invite link: %w", err)
	}
	return c.dumpChat(inv.ChatID), nil
}

// DumpMembersByChatID returns all active group members in chatID from tgfake.
func (c *Client) DumpMembersByChatID(_ context.Context, chatID int64) ([]mtproto.Member, error) {
	c.mu.Lock()
	if c.failCount > 0 && c.failErr != nil {
		c.failCount--
		err := c.failErr
		c.mu.Unlock()
		return nil, err
	}
	c.chatDumps++
	c.mu.Unlock()

	return c.dumpChat(chatID), nil
}

func (c *Client) dumpChat(chatID int64) []mtproto.Member {
	members := c.tg.GroupMembers(chatID)
	out := make([]mtproto.Member, 0, len(members))
	for _, mem := range members {
		u, ok := c.tg.User(mem.UserID)
		if !ok {
			u = tgfake.User{ID: mem.UserID, FirstName: fmt.Sprintf("User %d", mem.UserID)}
		}
		role := mtproto.MemberRoleMember
		switch mem.Status {
		case telego.MemberStatusCreator:
			role = mtproto.MemberRoleCreator
		case telego.MemberStatusAdministrator:
			role = mtproto.MemberRoleAdmin
		case telego.MemberStatusRestricted:
			role = mtproto.MemberRoleRestricted
		}
		out = append(out, mtproto.Member{
			TelegramUserID: mem.UserID,
			Username:       u.Username,
			DisplayName:    u.DisplayName(),
			IsBot:          u.IsBot,
			Role:           role,
		})
	}
	return out
}
