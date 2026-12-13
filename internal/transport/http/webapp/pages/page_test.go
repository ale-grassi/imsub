package pages

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewServesIndex(t *testing.T) {
	t.Parallel()

	index, _, _ := New("/app/creator")

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator/", nil)
	rec := httptest.NewRecorder()
	index(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want text/html", ct)
	}
	if !strings.Contains(rec.Body.String(), "Creator Settings") {
		t.Fatalf("body missing expected title, got %q", rec.Body.String())
	}
}

func TestNewRedirectsBasePathToIndex(t *testing.T) {
	t.Parallel()

	_, redirect, _ := New("/app/creator")

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator", nil)
	rec := httptest.NewRecorder()
	redirect(rec, req)

	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMovedPermanently)
	}
	if loc := rec.Header().Get("Location"); loc != "/app/creator/" {
		t.Fatalf("Location = %q, want %q", loc, "/app/creator/")
	}
}

func TestNewServesAsset(t *testing.T) {
	t.Parallel()

	_, _, assets := New("/app/creator")

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator/assets/app.css", nil)
	req.SetPathValue("file", "app.css")
	rec := httptest.NewRecorder()
	assets(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/css") {
		t.Fatalf("Content-Type = %q, want text/css", ct)
	}
}

func TestNewServesNestedAsset(t *testing.T) {
	t.Parallel()

	_, _, assets := New("/app/creator")

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator/assets/views/dashboard.js", nil)
	req.SetPathValue("file", "views/dashboard.js")
	rec := httptest.NewRecorder()
	assets(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestNewAssetRejectsPathTraversal(t *testing.T) {
	t.Parallel()

	_, _, assets := New("/app/creator")

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator/assets/../../secret", nil)
	req.SetPathValue("file", "../../secret")
	rec := httptest.NewRecorder()
	assets(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestNewAssetNotFound(t *testing.T) {
	t.Parallel()

	_, _, assets := New("/app/creator")

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator/assets/does-not-exist.js", nil)
	req.SetPathValue("file", "does-not-exist.js")
	rec := httptest.NewRecorder()
	assets(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestNewServesI18nAndToastAssets(t *testing.T) {
	t.Parallel()

	_, _, assets := New("/app/creator")
	for _, file := range []string{"i18n.js", "toast.js"} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/app/creator/assets/"+file, nil)
		req.SetPathValue("file", file)
		rec := httptest.NewRecorder()
		assets(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", file, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Fatalf("GET %s Content-Type = %q, want javascript", file, ct)
		}
	}
}
