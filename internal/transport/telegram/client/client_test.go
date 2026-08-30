package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"imsub/internal/events"

	"github.com/mymmrac/telego"
	"github.com/mymmrac/telego/telegoapi"
	tu "github.com/mymmrac/telego/telegoutil"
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
	c.SendEphemeral(t.Context(), 100, 42, "callback", true, "text", nil)
	c.EditEphemeral(t.Context(), 100, 42, 1, "text", nil)
	c.EditEphemeralMedia(t.Context(), 100, 42, 1, tu.MediaDocument(tu.FileFromID("file-id")), nil)
	c.DeleteEphemeral(t.Context(), 100, 42, 1)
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
	c.SendEphemeral(t.Context(), 100, 42, "callback", true, "text", nil)
	c.EditEphemeral(t.Context(), 100, 42, 1, "text", nil)
	c.EditEphemeralMedia(t.Context(), 100, 42, 1, tu.MediaDocument(tu.FileFromID("file-id")), nil)
	c.DeleteEphemeral(t.Context(), 100, 42, 1)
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

func TestSendRichMessage(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendRichMessage": json.RawMessage(`{"message_id":101,"date":0,"chat":{"id":100,"type":"private"}}`),
		},
	}
	c := newTestClient(t, caller)
	rich := &telego.InputRichMessage{HTML: "<h1>Status</h1><p>Ready</p>"}

	got := c.Send(t.Context(), 100, "regular fallback", &MessageOptions{
		RichMessage:      rich,
		MessageThreadID:  123,
		ReplyToMessageID: 9,
	})
	if got != 101 {
		t.Fatalf("Send() rich message id = %d, want 101", got)
	}
	caller.assertJSONField(t, "sendRichMessage", "chat_id", float64(100))
	caller.assertJSONField(t, "sendRichMessage", "message_thread_id", float64(123))
	if _, called := caller.request["sendMessage"]; called {
		t.Fatal("Send() called sendMessage for rich content")
	}
	payload := caller.request["sendRichMessage"]
	richPayload, ok := payload["rich_message"].(map[string]any)
	if !ok {
		t.Fatalf("sendRichMessage rich_message = %#v, want object", payload["rich_message"])
	}
	if gotHTML := richPayload["html"]; gotHTML != rich.HTML {
		t.Fatalf("sendRichMessage rich_message.html = %#v, want %q", gotHTML, rich.HTML)
	}
	reply, ok := payload["reply_parameters"].(map[string]any)
	if !ok || reply["message_id"] != float64(9) {
		t.Fatalf("sendRichMessage reply_parameters = %#v, want message_id 9", payload["reply_parameters"])
	}
}

func TestSendRichMessageUploadsDocumentBlock(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{results: map[string]json.RawMessage{
		"sendRichMessage": json.RawMessage(`{"message_id":102,"date":0,"chat":{"id":100,"type":"private"}}`),
	}}
	c := newTestClient(t, caller)
	document := tu.RichBlockDocument(*tu.MediaDocument(tu.FileFromBytes([]byte(`{"viewer":true}`), "imsub-export.json")))
	rich := &telego.InputRichMessage{Blocks: []telego.InputRichBlock{document}}

	if got := c.Send(t.Context(), 100, "fallback", &MessageOptions{RichMessage: rich}); got != 102 {
		t.Fatalf("Send() uploaded rich document message ID = %d, want 102", got)
	}
	if !strings.HasPrefix(caller.contentTypes["sendRichMessage"], "multipart/form-data;") {
		t.Fatalf("sendRichMessage content type = %q, want multipart", caller.contentTypes["sendRichMessage"])
	}
	body := string(caller.rawBodies["sendRichMessage"])
	for _, want := range []string{"imsub-export.json", `{"viewer":true}`, `"type":"document"`} {
		if !strings.Contains(body, want) {
			t.Errorf("sendRichMessage multipart body does not contain %q", want)
		}
	}
}

func TestSendDraftIncludesMessageThreadID(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessageDraft": json.RawMessage(`true`),
		},
	}
	c := newTestClient(t, caller)

	c.SendDraft(t.Context(), 100, 7, "draft", &MessageOptions{
		MessageThreadID: 456,
	})

	caller.assertJSONField(t, "sendMessageDraft", "message_thread_id", float64(456))
	caller.assertJSONField(t, "sendMessageDraft", "parse_mode", telego.ModeHTML)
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

func TestEditUsesRichMessageInsteadOfRegularText(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"editMessageText": json.RawMessage(`true`),
		},
	}
	c := newTestClient(t, caller)
	rich := &telego.InputRichMessage{HTML: "<h1>Updated</h1>"}

	got := c.Edit(t.Context(), 100, 10, "regular fallback", &MessageOptions{RichMessage: rich})
	if got != 10 {
		t.Fatalf("Edit() rich message id = %d, want 10", got)
	}
	caller.assertJSONFieldMissing(t, "editMessageText", "text")
	caller.assertJSONFieldMissing(t, "editMessageText", "parse_mode")
	payload := caller.request["editMessageText"]
	richPayload, ok := payload["rich_message"].(map[string]any)
	if !ok || richPayload["html"] != rich.HTML {
		t.Fatalf("editMessageText rich_message = %#v, want html %q", payload["rich_message"], rich.HTML)
	}
}

func TestSendEphemeralRichReplacement(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{results: map[string]json.RawMessage{
		"sendRichMessage": json.RawMessage(`{"message_id":0,"ephemeral_message_id":17,"date":0,"chat":{"id":-100,"type":"supergroup"}}`),
	}}
	c := newTestClient(t, caller)
	rich := &telego.InputRichMessage{HTML: "<p>Private settings</p>"}

	got := c.SendEphemeral(t.Context(), -100, 42, "callback-id", true, "fallback", &MessageOptions{RichMessage: rich})
	if got != 17 {
		t.Fatalf("SendEphemeral() = %d, want 17", got)
	}
	payload := caller.request["sendRichMessage"]
	ephemeral, ok := payload["ephemeral_message_parameters"].(map[string]any)
	if !ok {
		t.Fatalf("ephemeral_message_parameters = %#v, want object", payload["ephemeral_message_parameters"])
	}
	replaced, _ := ephemeral["replace_callback_query_message"].(bool)
	if ephemeral["receiver_user_id"] != float64(42) || ephemeral["callback_query_id"] != "callback-id" || !replaced {
		t.Fatalf("ephemeral_message_parameters = %#v, want receiver, callback, and replacement", ephemeral)
	}
}

func TestEditAndDeleteEphemeral(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{results: map[string]json.RawMessage{
		"editEphemeralMessageText": json.RawMessage(`true`),
		"deleteEphemeralMessage":   json.RawMessage(`true`),
	}}
	c := newTestClient(t, caller)
	rich := &telego.InputRichMessage{HTML: "<p>Updated</p>"}

	if got := c.EditEphemeral(t.Context(), -100, 42, 17, "fallback", &MessageOptions{RichMessage: rich}); got != 17 {
		t.Fatalf("EditEphemeral() = %d, want 17", got)
	}
	c.DeleteEphemeral(t.Context(), -100, 42, 17)
	for _, method := range []string{"editEphemeralMessageText", "deleteEphemeralMessage"} {
		caller.assertJSONField(t, method, "chat_id", float64(-100))
		caller.assertJSONField(t, method, "receiver_user_id", float64(42))
		caller.assertJSONField(t, method, "ephemeral_message_id", float64(17))
	}
	caller.assertJSONFieldMissing(t, "editEphemeralMessageText", "text")
	caller.assertJSONFieldMissing(t, "editEphemeralMessageText", "parse_mode")
}

func TestEditEphemeralMediaReusesUploadedFile(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{results: map[string]json.RawMessage{
		"editEphemeralMessageMedia": json.RawMessage(`true`),
	}}
	c := newTestClient(t, caller)

	if got := c.EditEphemeralMedia(t.Context(), -100, 42, 17, tu.MediaDocument(tu.FileFromID("document-id")), nil); got != 17 {
		t.Fatalf("EditEphemeralMedia() = %d, want 17", got)
	}
	caller.assertJSONField(t, "editEphemeralMessageMedia", "chat_id", float64(-100))
	caller.assertJSONField(t, "editEphemeralMessageMedia", "receiver_user_id", float64(42))
	caller.assertJSONField(t, "editEphemeralMessageMedia", "ephemeral_message_id", float64(17))
}

func TestEditEphemeralMediaUploadsNewFile(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{results: map[string]json.RawMessage{
		"editEphemeralMessageMedia": json.RawMessage(`true`),
	}}
	c := newTestClient(t, caller)
	media := tu.MediaDocument(tu.FileFromBytes([]byte("export"), "export.json"))

	if got := c.EditEphemeralMedia(t.Context(), -100, 42, 17, media, nil); got != 17 {
		t.Fatalf("EditEphemeralMedia() = %d, want 17", got)
	}
	body := string(caller.rawBodies["editEphemeralMessageMedia"])
	for _, want := range []string{"export.json", "export", `"media":"attach://export.json"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("multipart body missing %q: %s", want, body)
		}
	}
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

func TestSendDraftCanDisableHTML(t *testing.T) {
	t.Parallel()

	caller := &recordingCaller{
		results: map[string]json.RawMessage{
			"sendMessageDraft": json.RawMessage(`true`),
		},
	}
	c := newTestClient(t, caller)

	c.SendDraft(t.Context(), 100, 7, "draft", &MessageOptions{DisableHTML: true})

	caller.assertJSONFieldMissing(t, "sendMessageDraft", "parse_mode")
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

func newTestClient(t *testing.T, caller telegoapi.Caller) *Client {
	t.Helper()

	bot, err := telego.NewBot("123456:"+strings.Repeat("a", 35), telego.WithAPICaller(caller))
	if err != nil {
		t.Fatalf("telego.NewBot() error = %v", err)
	}
	return New(bot, nil, nil, caller)
}

type recordingCaller struct {
	results      map[string]json.RawMessage
	request      map[string]map[string]any
	errs         map[string]error
	rawBodies    map[string][]byte
	contentTypes map[string]string
}

func (c *recordingCaller) Call(_ context.Context, url string, data *telegoapi.RequestData) (*telegoapi.Response, error) {
	method := url[strings.LastIndex(url, "/")+1:]
	if c.rawBodies == nil {
		c.rawBodies = make(map[string][]byte)
	}
	if c.contentTypes == nil {
		c.contentTypes = make(map[string]string)
	}
	c.contentTypes[method] = data.ContentType
	if data.BodyStream != nil {
		body, err := io.ReadAll(data.BodyStream)
		if err != nil {
			return nil, err
		}
		c.rawBodies[method] = body
	} else {
		c.rawBodies[method] = append([]byte(nil), data.BodyRaw...)
	}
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
