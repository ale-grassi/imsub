package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"imsub/internal/sandbox"
)

func TestSandboxRoutesServeIndexAndCreatorMiniApp(t *testing.T) {
	srv, err := newSandboxServer(context.Background(), "http://127.0.0.1:4310", sandbox.PlaygroundScenarioID)
	if err != nil {
		t.Fatalf("newSandboxServer() error = %v", err)
	}
	defer srv.close()

	handler := srv.routes()

	for _, tc := range []struct {
		path       string
		wantStatus int
	}{
		{"/", http.StatusOK},
		{"/api/state", http.StatusOK},
		{"/app/creator", http.StatusMovedPermanently},
		{"/app/creator/", http.StatusOK},
		{"/app/creator/assets/app.js", http.StatusOK},
		{"/app/creator/api/status", http.StatusUnauthorized},
	} {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus {
			t.Errorf("GET %s status = %d, want %d", tc.path, rec.Code, tc.wantStatus)
		}
	}
}
