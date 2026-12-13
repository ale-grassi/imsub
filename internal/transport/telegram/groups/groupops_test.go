package groups

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/events"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
)

func TestClientNilSafety(t *testing.T) {
	t.Parallel()

	var nilClient *Client
	if err := nilClient.KickFromGroup(t.Context(), 1, 2, "test"); err != nil {
		t.Errorf("(*Client).KickFromGroup(nil, groupChatID=%d, telegramUserID=%d) returned error %v, want nil", 1, 2, err)
	}
	nilClient.KickDisplacedUser(t.Context(), 2)
	if nilClient.IsGroupMember(t.Context(), 1, 2) {
		t.Errorf("(*Client).IsGroupMember(nil, groupChatID=%d, telegramUserID=%d) = true, want false", 1, 2)
	}
	if _, err := nilClient.CreateInviteLink(t.Context(), 1, 2, "name"); err == nil {
		t.Error("(*Client).CreateInviteLink(nil, groupChatID=1, telegramUserID=2, name=\"name\") = nil error, want non-nil")
	}
	if _, err := nilClient.CreateBootstrapInviteLink(t.Context(), 1); err == nil {
		t.Error("(*Client).CreateBootstrapInviteLink(nil, groupChatID=1) = nil error, want non-nil")
	}

	c := &Client{}
	if err := c.KickFromGroup(t.Context(), 1, 2, "test"); err != nil {
		t.Errorf("(*Client).KickFromGroup(empty, groupChatID=%d, telegramUserID=%d) returned error %v, want nil", 1, 2, err)
	}
	c.KickDisplacedUser(t.Context(), 2)
	if c.IsGroupMember(t.Context(), 1, 2) {
		t.Errorf("(*Client).IsGroupMember(empty, groupChatID=%d, telegramUserID=%d) = true, want false", 1, 2)
	}
	if _, err := c.CreateInviteLink(t.Context(), 1, 2, "name"); err == nil {
		t.Error("(*Client).CreateInviteLink(empty, groupChatID=1, telegramUserID=2, name=\"name\") = nil error, want non-nil")
	}
	if _, err := c.CreateBootstrapInviteLink(t.Context(), 1); err == nil {
		t.Error("(*Client).CreateBootstrapInviteLink(empty, groupChatID=1) = nil error, want non-nil")
	}
}

func TestCreateInviteLinkUsesJoinRequestLink(t *testing.T) {
	t.Parallel()

	caller := &groupOpsRecordingCaller{
		results: map[string]json.RawMessage{
			"createChatInviteLink": json.RawMessage(`{"invite_link":"https://t.me/+invite"}`),
		},
	}
	bot, err := telego.NewBot("123456:"+strings.Repeat("a", 35), telego.WithAPICaller(caller))
	if err != nil {
		t.Fatalf("telego.NewBot() error = %v", err)
	}
	client := New(bot, nil, nil, nil, nil)

	if _, err := client.CreateInviteLink(t.Context(), 100, 200, "viewer"); err != nil {
		t.Fatalf("CreateInviteLink() error = %v", err)
	}
	caller.assertJSONField(t, "createChatInviteLink", "creates_join_request", true)
	caller.assertJSONField(t, "createChatInviteLink", "name", "imsub-200-viewer")
	caller.assertExpireDateNear(t, "createChatInviteLink", core.ViewerInviteLinkTTL)
	if _, ok := caller.request["createChatInviteLink"]["member_limit"]; ok {
		t.Fatal("createChatInviteLink payload unexpectedly included member_limit")
	}
}

func TestCreateBootstrapInviteLinkUsesSingleUseDirectLink(t *testing.T) {
	t.Parallel()

	caller := &groupOpsRecordingCaller{
		results: map[string]json.RawMessage{
			"createChatInviteLink": json.RawMessage(`{"invite_link":"https://t.me/+bootstrap"}`),
		},
	}
	bot, err := telego.NewBot("123456:"+strings.Repeat("a", 35), telego.WithAPICaller(caller))
	if err != nil {
		t.Fatalf("telego.NewBot() error = %v", err)
	}
	client := New(bot, nil, nil, nil, nil)

	if _, err := client.CreateBootstrapInviteLink(t.Context(), 100); err != nil {
		t.Fatalf("CreateBootstrapInviteLink() error = %v", err)
	}
	caller.assertJSONField(t, "createChatInviteLink", "member_limit", float64(1))
	caller.assertJSONField(t, "createChatInviteLink", "name", "imsub-bootstrap")
	caller.assertExpireDateNear(t, "createChatInviteLink", core.BootstrapInviteLinkTTL)
	if _, ok := caller.request["createChatInviteLink"]["creates_join_request"]; ok {
		t.Fatal("createChatInviteLink payload unexpectedly included creates_join_request=false")
	}
}

type groupOpsRecordingCaller struct {
	results map[string]json.RawMessage
	errs    map[string]error
	request map[string]map[string]any
}

func (c *groupOpsRecordingCaller) Call(_ context.Context, url string, data *telegoapi.RequestData) (*telegoapi.Response, error) {
	method := url[strings.LastIndex(url, "/")+1:]
	if c.request == nil {
		c.request = make(map[string]map[string]any)
	}
	if len(data.BodyRaw) > 0 {
		var payload map[string]any
		if err := json.Unmarshal(data.BodyRaw, &payload); err != nil {
			return nil, err
		}
		c.request[method] = payload
	}
	if err, ok := c.errs[method]; ok && err != nil {
		var apiErr *telegoapi.Error
		if errors.As(err, &apiErr) {
			return &telegoapi.Response{Ok: false, Error: apiErr}, nil
		}
		return nil, err
	}

	result := json.RawMessage(`true`)
	if got, ok := c.results[method]; ok {
		result = got
	}
	return &telegoapi.Response{Ok: true, Result: result}, nil
}

func (c *groupOpsRecordingCaller) assertJSONField(t *testing.T, method, field string, want any) {
	t.Helper()

	payload, ok := c.request[method]
	if !ok {
		t.Fatalf("request for method %q not recorded", method)
	}
	if got, ok := payload[field]; !ok || got != want {
		t.Fatalf("%s payload[%q] = %#v, want %#v", method, field, got, want)
	}
}

func (c *groupOpsRecordingCaller) assertExpireDateNear(t *testing.T, method string, ttl time.Duration) {
	t.Helper()

	payload, ok := c.request[method]
	if !ok {
		t.Fatalf("request for method %q not recorded", method)
	}
	raw, ok := payload["expire_date"].(float64)
	if !ok {
		t.Fatalf("%s payload missing expire_date: %#v", method, payload)
	}
	got := time.Unix(int64(raw), 0)
	want := time.Now().Add(ttl)
	diff := got.Sub(want)
	if diff < 0 {
		diff = -diff
	}
	if diff > 5*time.Second {
		t.Fatalf("%s expire_date = %v, want within 5s of %v", method, got, want)
	}
}

func TestClassifyBotGroupPresenceError(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		want core.GroupPresence
	}{
		{
			name: "bot_kicked_403",
			err:  &telegoapi.Error{ErrorCode: http.StatusForbidden, Description: "Forbidden: bot was kicked from the supergroup chat"},
			want: core.GroupPresenceDead,
		},
		{
			name: "chat_not_found_400",
			err:  &telegoapi.Error{ErrorCode: http.StatusBadRequest, Description: "Bad Request: chat not found"},
			want: core.GroupPresenceDead,
		},
		{
			name: "group_deactivated_400",
			err:  &telegoapi.Error{ErrorCode: http.StatusBadRequest, Description: "Bad Request: group chat was deactivated"},
			want: core.GroupPresenceDead,
		},
		{
			name: "supergroup_migration_keeps_alive",
			err: &telegoapi.Error{
				ErrorCode:   http.StatusBadRequest,
				Description: "Bad Request: group chat was upgraded to a supergroup chat",
				Parameters:  &telegoapi.ResponseParameters{MigrateToChatID: -100999},
			},
			want: core.GroupPresenceAlive,
		},
		{
			name: "rate_limit_429_unknown",
			err:  &telegoapi.Error{ErrorCode: http.StatusTooManyRequests, Description: "Too Many Requests: retry after 10"},
			want: core.GroupPresenceUnknown,
		},
		{
			name: "server_502_unknown",
			err:  &telegoapi.Error{ErrorCode: http.StatusBadGateway, Description: "Bad Gateway"},
			want: core.GroupPresenceUnknown,
		},
		{
			name: "unrelated_bad_request_unknown",
			err:  &telegoapi.Error{ErrorCode: http.StatusBadRequest, Description: "Bad Request: user_id_invalid"},
			want: core.GroupPresenceUnknown,
		},
		{
			name: "network_error_unknown",
			err:  errors.New("dial tcp: i/o timeout"),
			want: core.GroupPresenceUnknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := classifyBotGroupPresenceError(tc.err); got != tc.want {
				t.Fatalf("classifyBotGroupPresenceError(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestInspectBotGroupPresenceStatuses(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		status string
		want   core.GroupPresence
	}{
		{name: "admin_alive", status: "administrator", want: core.GroupPresenceAlive},
		{name: "member_alive", status: "member", want: core.GroupPresenceAlive},
		{name: "left_dead", status: "left", want: core.GroupPresenceDead},
		{name: "kicked_dead", status: "kicked", want: core.GroupPresenceDead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			caller := &groupOpsRecordingCaller{
				results: map[string]json.RawMessage{
					"getMe":         json.RawMessage(`{"id":123456,"is_bot":true,"first_name":"ImSub"}`),
					"getChatMember": json.RawMessage(`{"status":"` + tc.status + `","user":{"id":123456,"is_bot":true,"first_name":"ImSub"}}`),
				},
			}
			bot, err := telego.NewBot("123456:"+strings.Repeat("a", 35), telego.WithAPICaller(caller))
			if err != nil {
				t.Fatalf("telego.NewBot() error = %v", err)
			}
			client := New(bot, nil, nil, nil, nil)
			got, err := client.InspectBotGroupPresence(t.Context(), -1001)
			if err != nil {
				t.Fatalf("InspectBotGroupPresence() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("InspectBotGroupPresence() = %q, want %q", got, tc.want)
			}
		})
	}
}

type recordingEventSink struct {
	evts []events.Event
}

func (s *recordingEventSink) Emit(_ context.Context, evt events.Event) {
	s.evts = append(s.evts, evt)
}

func TestKickFromGroupClassifiesSkipReasons(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		apiErr         *telegoapi.Error
		wantNil        bool
		wantSkipReason core.KickSkipReason
		wantKickResult string
	}{
		{
			name:           "no_rights_returns_err_kick_skipped",
			apiErr:         &telegoapi.Error{ErrorCode: http.StatusBadRequest, Description: "Bad Request: not enough rights to restrict/unrestrict chat member"},
			wantSkipReason: core.KickSkipReasonNoRights,
			wantKickResult: "skipped_no_rights",
		},
		{
			name:           "target_admin_returns_err_kick_skipped",
			apiErr:         &telegoapi.Error{ErrorCode: http.StatusBadRequest, Description: "Bad Request: user is an administrator of the chat"},
			wantSkipReason: core.KickSkipReasonTargetAdmin,
			wantKickResult: "skipped_target_admin",
		},
		{
			name:           "chat_owner_returns_target_admin",
			apiErr:         &telegoapi.Error{ErrorCode: http.StatusBadRequest, Description: "Bad Request: can't remove chat owner"},
			wantSkipReason: core.KickSkipReasonTargetAdmin,
			wantKickResult: "skipped_target_admin",
		},
		{
			name:           "bot_kicked_returns_chat_gone",
			apiErr:         &telegoapi.Error{ErrorCode: http.StatusForbidden, Description: "Forbidden: bot was kicked from the supergroup chat"},
			wantSkipReason: core.KickSkipReasonChatGone,
			wantKickResult: "skipped_chat_gone",
		},
		{
			name:           "not_member_returns_nil",
			apiErr:         &telegoapi.Error{ErrorCode: http.StatusBadRequest, Description: "Bad Request: USER_NOT_PARTICIPANT"},
			wantNil:        true,
			wantSkipReason: core.KickSkipReasonNotMember,
			wantKickResult: "skipped_not_member",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			caller := &groupOpsRecordingCaller{
				errs: map[string]error{"banChatMember": tc.apiErr},
			}
			bot, err := telego.NewBot("123456:"+strings.Repeat("a", 35), telego.WithAPICaller(caller))
			if err != nil {
				t.Fatalf("telego.NewBot() error = %v", err)
			}
			sink := &recordingEventSink{}
			client := New(bot, nil, slog.New(slog.DiscardHandler), nil, sink)

			err = client.KickFromGroup(t.Context(), -1001, 42, core.KickReasonGroupPolicy)
			if tc.wantNil {
				if err != nil {
					t.Fatalf("KickFromGroup() error = %v, want nil", err)
				}
			} else {
				gotReason, ok := core.KickSkipReasonOf(err)
				if !ok || gotReason != tc.wantSkipReason {
					t.Fatalf("KickSkipReasonOf(%v) = (%q, %v), want (%q, true)", err, gotReason, ok, tc.wantSkipReason)
				}
			}

			var sawKick, sawAPI bool
			for _, evt := range sink.evts {
				if evt.Name == events.NameTelegramKickAction && evt.Outcome == tc.wantKickResult && evt.Fields["reason"] == string(core.KickReasonGroupPolicy) {
					sawKick = true
				}
				if evt.Name == events.NameTelegramAPIError && evt.Fields["method"] == "ban_chat_member" && evt.Fields["reason"] == string(tc.wantSkipReason) {
					sawAPI = true
				}
			}
			if !sawKick {
				t.Fatalf("missing kick metric event with outcome %q in %+v", tc.wantKickResult, sink.evts)
			}
			if !sawAPI {
				t.Fatalf("missing telegram_api_error event for ban_chat_member/%q in %+v", tc.wantSkipReason, sink.evts)
			}
		})
	}
}
