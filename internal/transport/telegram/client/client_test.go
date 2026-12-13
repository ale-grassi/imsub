package client

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"imsub/internal/events"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
)

func TestClientNilSafety(t *testing.T) {
	t.Parallel()

	var c *Client
	if got := c.Send(t.Context(), 100, "hello", nil); got != 0 {
		t.Errorf("(*Client).Send(nil, 100, %q, nil) = %d, want 0", "hello", got)
	}
	c.Edit(t.Context(), 100, 10, "text", nil)
	if got := c.Reply(t.Context(), 100, 10, "text", nil); got != 10 {
		t.Errorf("(*Client).Reply(nil, 100, 10, %q, nil) = %d, want 10", "text", got)
	}
	if got := c.Reply(t.Context(), 100, 0, "text", nil); got != 0 {
		t.Errorf("(*Client).Reply(nil, 100, 0, %q, nil) = %d, want 0", "text", got)
	}
	c.Delete(t.Context(), 100, 10)
	c.AnswerCallback(t.Context(), "cb-id", "ok", true)
}

func TestClientEmptySafety(t *testing.T) {
	t.Parallel()

	c := &Client{}
	if got := c.Send(t.Context(), 100, "hello", nil); got != 0 {
		t.Errorf("(*Client).Send(empty, 100, %q, nil) = %d, want 0", "hello", got)
	}
	c.Edit(t.Context(), 100, 10, "text", nil)
	if got := c.Reply(t.Context(), 100, 10, "text", nil); got != 10 {
		t.Errorf("(*Client).Reply(empty, 100, 10, %q, nil) = %d, want 10", "text", got)
	}
	if got := c.Reply(t.Context(), 100, 0, "text", nil); got != 0 {
		t.Errorf("(*Client).Reply(empty, 100, 0, %q, nil) = %d, want 0", "text", got)
	}
	c.Delete(t.Context(), 100, 10)
	c.AnswerCallback(t.Context(), "cb-id", "ok", true)
}

func TestSendIncludesMessageThreadID(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":99,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)

	got := c.Send(t.Context(), 100, "hello", &MessageOptions{MessageThreadID: 123})
	if got != 99 {
		t.Fatalf("Send() message id = %d, want 99", got)
	}
	caller.assertJSONField(t, "sendMessage", "message_thread_id", float64(123))
	caller.assertJSONField(t, "sendMessage", "parse_mode", telego.ModeHTML)
}

func TestSendEphemeralMessageIncludesParametersAndReturnsZeroID(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":0,"ephemeral_message_id":42,"date":0,"chat":{"id":-1001,"type":"supergroup"}}`),
		},
	}
	c := newTestClient(t, caller)

	got := c.Send(t.Context(), -1001, "private notice", &MessageOptions{EphemeralUserID: 77})
	if got != 0 {
		t.Fatalf("Send() ephemeral message id = %d, want 0 to avoid conflating ephemeral and regular IDs", got)
	}
	eph, ok := caller.request["sendMessage"]["ephemeral_message_parameters"].(map[string]any)
	if !ok {
		t.Fatalf("sendMessage ephemeral_message_parameters = %#v, want object", caller.request["sendMessage"]["ephemeral_message_parameters"])
	}
	if gotID := eph["receiver_user_id"]; gotID != float64(77) {
		t.Fatalf("receiver_user_id = %#v, want 77", gotID)
	}
}

func TestSendEphemeralMessageDoesNotFallbackOnUnrelatedBadRequest(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		firstErrFor: map[string]error{
			"sendMessage": errors.New("Bad Request: message thread not found"),
		},
	}
	c := newTestClient(t, caller)

	got := c.Send(t.Context(), -1001, "bad thread", &MessageOptions{EphemeralUserID: 77})
	if got != 0 {
		t.Fatalf("Send() message id = %d, want 0", got)
	}
	if len(caller.requests) != 1 {
		t.Fatalf("sendMessage call count = %d, want 1 (no fallback on unrelated bad request)", len(caller.requests))
	}
}

func TestSendEphemeralMessageFallsBackOnBadRequest(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		firstErrFor: map[string]error{
			"sendMessage": errors.New("Bad Request: ephemeral messages are not supported in this chat"),
		},
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":88,"date":0,"chat":{"id":-1001,"type":"group"}}`),
		},
	}
	c := newTestClient(t, caller)

	got := c.Send(t.Context(), -1001, "fallback notice", &MessageOptions{EphemeralUserID: 77})
	if got != 88 {
		t.Fatalf("Send() fallback message id = %d, want 88", got)
	}
	if len(caller.requests) != 2 {
		t.Fatalf("sendMessage call count = %d, want 2 (ephemeral attempt + standard fallback)", len(caller.requests))
	}
	if _, ok := caller.requests[0]["ephemeral_message_parameters"]; !ok {
		t.Fatalf("first sendMessage missing ephemeral_message_parameters: %#v", caller.requests[0])
	}
	if _, ok := caller.requests[1]["ephemeral_message_parameters"]; ok {
		t.Fatalf("fallback sendMessage still included ephemeral_message_parameters: %#v", caller.requests[1])
	}
}

func TestSendEphemeralStrictNeverFallsBackToPublic(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		firstErrFor: map[string]error{
			"sendMessage": errors.New("Bad Request: ephemeral messages are not supported in this chat"),
		},
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":88,"date":0,"chat":{"id":-1001,"type":"group"}}`),
		},
	}
	c := newTestClient(t, caller)

	got := c.Send(t.Context(), -1001, "private-only notice", &MessageOptions{
		EphemeralUserID: 77,
		EphemeralStrict: true,
	})
	if got != 0 {
		t.Fatalf("Send() strict ephemeral id = %d, want 0", got)
	}
	if len(caller.requests) != 1 {
		t.Fatalf("sendMessage call count = %d, want 1 (no public fallback)", len(caller.requests))
	}
}

func TestSendEphemeralStrictWithZeroUserNeverSendsPublic(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":88,"date":0,"chat":{"id":-1001,"type":"group"}}`),
		},
	}
	c := newTestClient(t, caller)

	id, ok := c.SendWithStatus(t.Context(), -1001, "private-only notice", &MessageOptions{
		EphemeralUserID: 0,
		EphemeralStrict: true,
	})
	if id != 0 || ok {
		t.Fatalf("SendWithStatus() = (%d, %v), want (0, false)", id, ok)
	}
	if len(caller.requests) != 0 {
		t.Fatalf("sendMessage call count = %d, want 0 (must not leak public message)", len(caller.requests))
	}
}

func TestSendWithStatusReportsOKForSuccessfulEphemeralMessage(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":0,"ephemeral_message_id":42,"date":0,"chat":{"id":-1001,"type":"supergroup"}}`),
		},
	}
	c := newTestClient(t, caller)

	id, ok := c.SendWithStatus(t.Context(), -1001, "ephemeral reply", &MessageOptions{
		EphemeralUserID:           77,
		EphemeralStrict:           true,
		ReplyToEphemeralMessageID: 19,
	})
	if id != 0 || !ok {
		t.Fatalf("SendWithStatus() = (%d, %v), want (0, true)", id, ok)
	}
	rp, hasRP := caller.request["sendMessage"]["reply_parameters"].(map[string]any)
	if !hasRP || rp["ephemeral_message_id"] != float64(19) {
		t.Fatalf("reply_parameters = %#v, want ephemeral_message_id=19", caller.request["sendMessage"]["reply_parameters"])
	}
}

func TestSendSupportsCustomReplyMarkup(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":55,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)

	got := c.Send(t.Context(), 100, "pick a group", &MessageOptions{
		ReplyMarkup: &telego.ReplyKeyboardRemove{RemoveKeyboard: true},
	})
	if got != 55 {
		t.Fatalf("Send() message id = %d, want 55", got)
	}
	rm, ok := caller.request["sendMessage"]["reply_markup"].(map[string]any)
	removeKB, _ := rm["remove_keyboard"].(bool)
	if !ok || !removeKB {
		t.Fatalf("reply_markup = %#v, want remove_keyboard=true", caller.request["sendMessage"]["reply_markup"])
	}
}

func TestSendTransformsConfiguredEmojiForHTMLByDefault(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":99,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)

	c.Send(t.Context(), 100, "⏳ Checking", nil)

	caller.assertJSONFieldContains(t, "sendMessage", "text", `<tg-emoji emoji-id="5386367538735104399">⏳</tg-emoji>`)
	caller.assertJSONField(t, "sendMessage", "parse_mode", telego.ModeHTML)
}

func TestSendTransformsPlayPauseEmojiForHTML(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":99,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)

	c.Send(t.Context(), 100, "▶️ Start ⏸️ Stop", nil)

	caller.assertJSONFieldContains(t, "sendMessage", "text", `<tg-emoji emoji-id="5348125953090403204">▶️</tg-emoji>`)
	caller.assertJSONFieldContains(t, "sendMessage", "text", `<tg-emoji emoji-id="5359543311897998264">⏸️</tg-emoji>`)
}

func TestSendTransformsCombinedWarningEmojiForHTML(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":99,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)

	c.Send(t.Context(), 100, "‼️⚠️ Something went wrong", nil)

	caller.assertJSONFieldContains(t, "sendMessage", "text", `<tg-emoji emoji-id="5420323339723881652">⚠️</tg-emoji>`)
	caller.assertJSONFieldNotContains(t, "sendMessage", "text", `<tg-emoji emoji-id="5447644880824181073">⚠️</tg-emoji>`)
}

func TestSendPreservesTelegramDateTimeTag(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":99,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)

	c.Send(t.Context(), 100, `• Last sync: <tg-time unix="1710247200" format="Dt">2026-03-12 16:00 UTC</tg-time>`, nil)

	caller.assertJSONFieldContains(t, "sendMessage", "text", `<tg-time unix="1710247200" format="Dt">2026-03-12 16:00 UTC</tg-time>`)
	caller.assertJSONField(t, "sendMessage", "parse_mode", telego.ModeHTML)
}

func TestSendLeavesPlainTextEmojiUntouched(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":99,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)

	c.Send(t.Context(), 100, "⏳ Checking", &MessageOptions{DisableHTML: true})

	caller.assertJSONField(t, "sendMessage", "text", "⏳ Checking")
	caller.assertJSONFieldMissing(t, "sendMessage", "parse_mode")
}

func TestSendLeavesHTMLEmojiUntouchedWhenDisabled(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessage": json.RawMessage(`{"message_id":99,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)

	c.Send(t.Context(), 100, "⏳ Checking", &MessageOptions{
		DisableCustomEmoji: true,
	})

	caller.assertJSONField(t, "sendMessage", "text", "⏳ Checking")
	caller.assertJSONField(t, "sendMessage", "parse_mode", telego.ModeHTML)
}

func TestEditUsesHTMLByDefault(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"editMessageText": json.RawMessage(`true`),
		},
	}
	c := newTestClient(t, caller)

	c.Edit(t.Context(), 100, 10, "hello", nil)

	caller.assertJSONField(t, "editMessageText", "parse_mode", telego.ModeHTML)
}

func TestEditCanDisableHTML(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"editMessageText": json.RawMessage(`true`),
		},
	}
	c := newTestClient(t, caller)

	c.Edit(t.Context(), 100, 10, "hello", &MessageOptions{DisableHTML: true})

	caller.assertJSONFieldMissing(t, "editMessageText", "parse_mode")
}

func TestAnswerCallbackEmitsNormalizedAPIError(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		errs: map[string]error{
			"answerCallbackQuery": errors.New(`request call: 400 "Bad Request: MESSAGE_TOO_LONG"`),
		},
	}
	c := newTestClient(t, caller)
	sink := &testEventSink{}
	c.SetObserver(sink)

	c.AnswerCallback(t.Context(), "cb-id", "way too long", true)

	evts := sink.snapshot()
	if len(evts) != 1 {
		t.Fatalf("emitted events = %d, want 1", len(evts))
	}
	if evts[0].Name != events.NameTelegramAPIError {
		t.Fatalf("event name = %q, want %q", evts[0].Name, events.NameTelegramAPIError)
	}
	if got := evts[0].Fields["method"]; got != "answer_callback_query" {
		t.Fatalf("event method = %q, want answer_callback_query", got)
	}
	if got := evts[0].Fields["reason"]; got != "message_too_long" {
		t.Fatalf("event reason = %q, want message_too_long", got)
	}
}

func TestAnswerCallbackTruncatesOverlongTextBeforeSend(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"answerCallbackQuery": json.RawMessage(`true`),
		},
	}
	c := newTestClient(t, caller)
	longText := strings.Repeat("界", 205)

	c.AnswerCallback(t.Context(), "cb-id", longText, true)

	payload, ok := caller.request["answerCallbackQuery"]
	if !ok {
		t.Fatal("answerCallbackQuery payload not recorded")
	}
	got, ok := payload["text"].(string)
	if !ok {
		t.Fatalf("answerCallbackQuery text = %#v, want string", payload["text"])
	}
	if utf8.RuneCountInString(got) > telegramCallbackAnswerMaxRunes {
		t.Fatalf("answerCallbackQuery text rune count = %d, want <= %d", utf8.RuneCountInString(got), telegramCallbackAnswerMaxRunes)
	}
	if got == longText {
		t.Fatal("answerCallbackQuery text was not truncated")
	}
}

func TestEditForbiddenReturnsZeroAndEmitsForbiddenAPIError(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		errs: map[string]error{
			"editMessageText": errors.New(`request call: 403 "Forbidden: message can't be edited"`),
		},
	}
	c := newTestClient(t, caller)
	sink := &testEventSink{}
	c.SetObserver(sink)

	if got := c.Edit(t.Context(), 100, 10, "hello", nil); got != 0 {
		t.Fatalf("Edit() = %d, want 0 on forbidden", got)
	}

	evts := sink.snapshot()
	if len(evts) != 1 {
		t.Fatalf("emitted events = %d, want 1", len(evts))
	}
	if evts[0].Name != events.NameTelegramAPIError {
		t.Fatalf("event name = %q, want %q", evts[0].Name, events.NameTelegramAPIError)
	}
	if got := evts[0].Fields["method"]; got != "edit_message_text" {
		t.Fatalf("event method = %q, want edit_message_text", got)
	}
	if got := evts[0].Fields["reason"]; got != "forbidden" {
		t.Fatalf("event reason = %q, want forbidden", got)
	}
}

func TestEditMessageNotModifiedReturnsMessageIDWithoutAPIError(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		errs: map[string]error{
			"editMessageText": &telegoapi.Error{
				ErrorCode:   400,
				Description: "Bad Request: message is not modified: specified new message content and reply markup are exactly the same",
			},
		},
	}
	c := newTestClient(t, caller)
	sink := &testEventSink{}
	c.SetObserver(sink)

	if got := c.Edit(t.Context(), 100, 10, "hello", nil); got != 10 {
		t.Fatalf("Edit() = %d, want 10 on benign message-not-modified", got)
	}
	if evts := sink.snapshot(); len(evts) != 0 {
		t.Fatalf("emitted events = %+v, want 0 on message-not-modified", evts)
	}
}

func newTestClient(t *testing.T, caller telegoapi.Caller) *Client {
	t.Helper()

	bot, err := telego.NewBot("123456:"+strings.Repeat("a", 35), telego.WithAPICaller(caller))
	if err != nil {
		t.Fatalf("telego.NewBot() error = %v", err)
	}
	return New(bot, nil, nil)
}

type recordingCaller struct {
	results     map[string]json.RawMessage
	request     map[string]map[string]any
	requests    []map[string]any
	errs        map[string]error
	firstErrFor map[string]error
}

func (c *recordingCaller) Call(_ context.Context, url string, data *telegoapi.RequestData) (*telegoapi.Response, error) {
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
		c.requests = append(c.requests, payload)
	}
	if err, ok := c.firstErrFor[method]; ok {
		delete(c.firstErrFor, method)
		return nil, err
	}
	if err, ok := c.errs[method]; ok {
		return nil, err
	}

	result := json.RawMessage(`true`)
	if got, ok := c.results[method]; ok {
		result = got
	}
	return &telegoapi.Response{Ok: true, Result: result}, nil
}

func (c *recordingCaller) assertJSONField(t *testing.T, method, field string, want any) {
	t.Helper()

	payload, ok := c.request[method]
	if !ok {
		t.Fatalf("request for method %q not recorded", method)
	}
	if got, ok := payload[field]; !ok || got != want {
		t.Fatalf("%s payload[%q] = %#v, want %#v", method, field, got, want)
	}
}

type testEventSink struct {
	mu     sync.Mutex
	events []events.Event
}

func (s *testEventSink) Emit(_ context.Context, evt events.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, evt)
}

func (s *testEventSink) snapshot() []events.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]events.Event(nil), s.events...)
}

func (c *recordingCaller) assertJSONFieldContains(t *testing.T, method, field, wantSubstring string) {
	t.Helper()

	payload, ok := c.request[method]
	if !ok {
		t.Fatalf("request for method %q not recorded", method)
	}
	got, ok := payload[field].(string)
	if !ok {
		t.Fatalf("%s payload[%q] = %#v, want string containing %q", method, field, payload[field], wantSubstring)
	}
	if !strings.Contains(got, wantSubstring) {
		t.Fatalf("%s payload[%q] = %q, want substring %q", method, field, got, wantSubstring)
	}
}

func (c *recordingCaller) assertJSONFieldNotContains(t *testing.T, method, field, wantSubstring string) {
	t.Helper()

	payload, ok := c.request[method]
	if !ok {
		t.Fatalf("request for method %q not recorded", method)
	}
	got, ok := payload[field].(string)
	if !ok {
		t.Fatalf("%s payload[%q] = %#v, want string not containing %q", method, field, payload[field], wantSubstring)
	}
	if strings.Contains(got, wantSubstring) {
		t.Fatalf("%s payload[%q] = %q, did not expect substring %q", method, field, got, wantSubstring)
	}
}

func (c *recordingCaller) assertJSONFieldMissing(t *testing.T, method, field string) {
	t.Helper()

	payload, ok := c.request[method]
	if !ok {
		t.Fatalf("request for method %q not recorded", method)
	}
	if got, ok := payload[field]; ok {
		t.Fatalf("%s payload[%q] = %#v, want field omitted", method, field, got)
	}
}

func TestSendRichMessagePreservesStrictEphemeralAndTransformsEmojiTagSafely(t *testing.T) {
	t.Parallel()

	t.Run("strict_ephemeral_without_receiver_skips_send", func(t *testing.T) {
		t.Parallel()
		caller := &recordingCaller{}
		c := newTestClient(t, caller)
		id, ok := c.SendWithStatus(t.Context(), -1001, "", &MessageOptions{
			RichMessage:     &telego.InputRichMessage{HTML: "<p>Secret</p>"},
			EphemeralStrict: true,
		})
		if id != 0 || ok {
			t.Fatalf("SendWithStatus() = (%d, %v), want (0, false)", id, ok)
		}
		if len(caller.requests) != 0 {
			t.Fatalf("sendRichMessage calls = %d, want 0", len(caller.requests))
		}
	})

	t.Run("tag_safe_custom_emoji_and_external_markup", func(t *testing.T) {
		t.Parallel()
		caller := &recordingCaller{
			results: map[string]json.RawMessage{
				"sendRichMessage": json.RawMessage(`{"message_id":77,"date":0,"chat":{"id":100,"type":"private"}}`),
			},
		}
		c := newTestClient(t, caller)
		markup := &telego.InlineKeyboardMarkup{
			InlineKeyboard: [][]telego.InlineKeyboardButton{{{Text: "Back", CallbackData: "cb:back"}}},
		}
		id, ok := c.SendWithStatus(t.Context(), 100, "", &MessageOptions{
			RichMessage: &telego.InputRichMessage{
				HTML: `<p>⚙️ <b>Settings</b> <tg-emoji emoji-id="999">✅</tg-emoji></p>`,
			},
			Markup: markup,
		})
		if id != 77 || !ok {
			t.Fatalf("SendWithStatus() = (%d, %v), want (77, true)", id, ok)
		}
		rich, _ := caller.request["sendRichMessage"]["rich_message"].(map[string]any)
		gotHTML, _ := rich["html"].(string)
		if !strings.Contains(gotHTML, `<tg-emoji emoji-id="5341715473882955310">⚙️</tg-emoji>`) {
			t.Fatalf("rich html = %q, want ⚙️ replaced with tg-emoji", gotHTML)
		}
		if strings.Count(gotHTML, `<tg-emoji emoji-id="999">✅</tg-emoji>`) != 1 {
			t.Fatalf("rich html = %q, existing tg-emoji must not be double-wrapped", gotHTML)
		}
		if _, hasMarkup := caller.request["sendRichMessage"]["reply_markup"]; !hasMarkup {
			t.Fatalf("sendRichMessage missing reply_markup")
		}
	})

	t.Run("edit_rich_message_clears_text_and_link_preview", func(t *testing.T) {
		t.Parallel()
		caller := &recordingCaller{
			results: map[string]json.RawMessage{
				"editMessageText": json.RawMessage(`{"message_id":42,"date":0,"chat":{"id":100,"type":"private"}}`),
			},
		}
		c := newTestClient(t, caller)
		id := c.Edit(t.Context(), 100, 42, "fallback", &MessageOptions{
			RichMessage: &telego.InputRichMessage{HTML: `<table bordered><tr><th>A</th><td>B</td></tr></table>`},
		})
		if id != 42 {
			t.Fatalf("Edit() = %d, want 42", id)
		}
		caller.assertJSONFieldMissing(t, "editMessageText", "text")
		caller.assertJSONFieldMissing(t, "editMessageText", "parse_mode")
		caller.assertJSONFieldMissing(t, "editMessageText", "link_preview_options")
		if _, hasRich := caller.request["editMessageText"]["rich_message"]; !hasRich {
			t.Fatalf("editMessageText missing rich_message")
		}
	})
}
