package webapp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestRequireInitDataValid(t *testing.T) {
	t.Parallel()

	now := time.Now()
	raw := signInitData(t, testBotToken, defaultFields(now))

	var sawUserID int64
	var sawOK bool
	h := requireInitData(testBotToken, nil, func(w http.ResponseWriter, r *http.Request) {
		sawUserID, sawOK = telegramUserIDFromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/status", nil)
	req.Header.Set("X-Telegram-Init-Data", raw)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if !sawOK || sawUserID != 42 {
		t.Fatalf("sawUserID=%d sawOK=%v, want 42/true", sawUserID, sawOK)
	}
}

func TestRequireInitDataMissingHeader(t *testing.T) {
	t.Parallel()

	called := false
	h := requireInitData(testBotToken, nil, func(http.ResponseWriter, *http.Request) {
		called = true
	})

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if called {
		t.Fatal("handler called with no init data header")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if body := rec.Body.String(); !containsInvalidInitDataCode(body) {
		t.Fatalf("body = %q, want invalid_init_data error code", body)
	}
}

func TestRequireInitDataInvalidHeaderReturnsGenericError(t *testing.T) {
	t.Parallel()

	now := time.Now()
	fields := defaultFields(now.Add(-48 * time.Hour))
	fields["auth_date"] = strconv.FormatInt(now.Add(-48*time.Hour).Unix(), 10)
	expired := signInitData(t, testBotToken, fields)

	tampered := signInitData(t, testBotToken, defaultFields(now))
	tampered = tampered[:len(tampered)-1] + "0"

	for name, raw := range map[string]string{"expired": expired, "tampered": tampered} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			called := false
			h := requireInitData(testBotToken, nil, func(http.ResponseWriter, *http.Request) {
				called = true
			})

			req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/status", nil)
			req.Header.Set("X-Telegram-Init-Data", raw)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if called {
				t.Fatal("handler called with invalid init data")
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
			}
			if body := rec.Body.String(); !containsInvalidInitDataCode(body) {
				t.Fatalf("body = %q, want generic invalid_init_data error code (no leak of specific reason)", body)
			}
		})
	}
}

func containsInvalidInitDataCode(body string) bool {
	return len(body) > 0 && (body == `{"error":"invalid_init_data"}`+"\n" || body == `{"error":"invalid_init_data"}`)
}
