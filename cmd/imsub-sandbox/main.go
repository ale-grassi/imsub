// Command imsub-sandbox runs an interactive local flow simulator executing the
// real imsub Go packages against miniredis and stateful Telegram/Twitch/MTProto fakes.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"imsub/internal/sandbox"
	"imsub/internal/sandbox/tgfake"
	"imsub/internal/transport/telegram/preview"

	"github.com/mymmrac/telego"
)

//go:embed web/*
var webFS embed.FS

var errMissingRequiredField = errors.New("missing required field")

type sandboxServer struct {
	mu            sync.RWMutex
	publicBaseURL string
	world         *sandbox.World
	indexHTML     []byte
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "imsub-sandbox: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("imsub-sandbox", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	addrFlag := fs.String("addr", "127.0.0.1:4310", "listen address (host:port)")
	publicURLFlag := fs.String("public-url", "", "public base URL (defaults to http://<addr>)")
	presetFlag := fs.String("preset", sandbox.PlaygroundScenarioID, "initial preset scenario ID")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}

	publicURL := strings.TrimRight(strings.TrimSpace(*publicURLFlag), "/")
	if publicURL == "" {
		publicURL = "http://" + *addrFlag
	}

	srv, err := newSandboxServer(context.Background(), publicURL, *presetFlag)
	if err != nil {
		return err
	}
	defer srv.close()

	httpSrv := &http.Server{
		Addr:              *addrFlag,
		Handler:           srv.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		_, _ = fmt.Fprintf(os.Stdout, "imsub-sandbox listening on http://%s (public=%s, preset=%s)\n", *addrFlag, publicURL, *presetFlag)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("listen and serve: %w", err)
		}
		return nil
	}
}

func buildWorld(ctx context.Context, publicURL, preset string) (*sandbox.World, error) {
	opts := sandbox.Options{PublicBaseURL: publicURL}
	if preset == sandbox.PlaygroundScenarioID {
		w, err := sandbox.NewPlayground(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("init playground: %w", err)
		}
		return w, nil
	}
	w, err := sandbox.RunScenario(ctx, preset, opts)
	if err != nil {
		return nil, fmt.Errorf("init preset %q: %w", preset, err)
	}
	return w, nil
}

func newSandboxServer(ctx context.Context, publicURL, preset string) (*sandboxServer, error) {
	w, err := buildWorld(ctx, publicURL, preset)
	if err != nil {
		return nil, err
	}

	rawTmpl, err := webFS.ReadFile("web/index.html")
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("read index.html: %w", err)
	}
	tmpl, err := template.New("index").Funcs(template.FuncMap{
		"messageCSS": func() template.CSS {
			return template.CSS(preview.MessageCSS) // #nosec G203 -- static internal CSS constant.
		},
	}).Parse(string(rawTmpl))
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("parse index.html: %w", err)
	}
	var buf strings.Builder
	if err := tmpl.Execute(&buf, nil); err != nil {
		w.Close()
		return nil, fmt.Errorf("render index.html: %w", err)
	}

	return &sandboxServer{
		publicBaseURL: publicURL,
		world:         w,
		indexHTML:     []byte(buf.String()),
	}, nil
}

func (s *sandboxServer) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.world != nil {
		s.world.Close()
		s.world = nil
	}
}

func (s *sandboxServer) currentWorld() *sandbox.World {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.world
}

func (s *sandboxServer) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(s.indexHTML)
	})
	mux.HandleFunc("GET /static/style.css", serveEmbedded("web/style.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /static/app.js", serveEmbedded("web/app.js", "application/javascript; charset=utf-8"))

	// Mount real /auth/start/{state}, /auth/callback, and /app/creator for browser inspection.
	mux.HandleFunc("GET /auth/start/{state}", func(w http.ResponseWriter, r *http.Request) {
		s.currentWorld().HTTPHandler().ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
		s.currentWorld().HTTPHandler().ServeHTTP(w, r)
	})
	mux.HandleFunc("/app/creator", func(w http.ResponseWriter, r *http.Request) {
		s.currentWorld().HTTPHandler().ServeHTTP(w, r)
	})
	mux.HandleFunc("/app/creator/", func(w http.ResponseWriter, r *http.Request) {
		s.currentWorld().HTTPHandler().ServeHTTP(w, r)
	})

	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("GET /api/presets", s.handlePresets)
	mux.HandleFunc("GET /api/events", s.handleSSE)
	mux.HandleFunc("POST /api/preset", s.handleLoadPreset)
	mux.HandleFunc("POST /api/message", s.handleSendMessage)
	mux.HandleFunc("POST /api/callback", s.handleCallback)
	mux.HandleFunc("POST /api/oauth", s.handleOAuth)
	mux.HandleFunc("POST /api/invite", s.handleOpenInvite)
	mux.HandleFunc("POST /api/group/join", s.handleDirectJoin)
	mux.HandleFunc("POST /api/group/leave", s.handleLeaveGroup)
	mux.HandleFunc("POST /api/group/bot-rights", s.handleBotRights)
	mux.HandleFunc("POST /api/group/share", s.handleShareGroup)
	mux.HandleFunc("POST /api/group/migrate", s.handleMigrateGroup)
	mux.HandleFunc("POST /api/twitch/truth", s.handleTwitchTruth)
	mux.HandleFunc("POST /api/twitch/tokens", s.handleTwitchTokens)
	mux.HandleFunc("POST /api/eventsub", s.handleEventSub)
	mux.HandleFunc("POST /api/eventsub/replay", s.handleEventSubReplay)
	mux.HandleFunc("POST /api/clock/advance", s.handleClockAdvance)
	mux.HandleFunc("POST /api/clock/jump-grace", s.handleJumpGrace)
	mux.HandleFunc("POST /api/job/run", s.handleRunJob)
	mux.HandleFunc("POST /api/snapshot/save", s.handleSaveSnapshot)
	mux.HandleFunc("POST /api/snapshot/restore", s.handleRestoreSnapshot)
	return mux
}

func serveEmbedded(path, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		data, err := webFS.ReadFile(path)
		if err != nil {
			http.NotFound(w, nil)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(data)
	}
}

func (s *sandboxServer) handleState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.currentWorld().State())
}

func (s *sandboxServer) handlePresets(w http.ResponseWriter, _ *http.Request) {
	all := make([]sandbox.Scenario, 0, len(sandbox.PresetScenarios())+1)
	all = append(all, sandbox.Scenario{
		ID:          sandbox.PlaygroundScenarioID,
		Title:       "Start Fresh (Interactive Playground)",
		Description: "Clean slate: Alice, Bob, Dave, and VIP Lounge are ready, Bob subscribes to Alice on Twitch, and nothing is linked yet.",
	})
	all = append(all, sandbox.PresetScenarios()...)
	writeJSON(w, http.StatusOK, all)
}

func (s *sandboxServer) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := s.currentWorld().Subscribe()
	defer unsub()

	send := func() {
		_, _ = fmt.Fprint(w, "data: update\n\n")
		flusher.Flush()
	}
	send()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			send()
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *sandboxServer) handleLoadPreset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	next, err := buildWorld(r.Context(), s.publicBaseURL, body.ID)
	if err != nil {
		writeBadRequest(w, err)
		return
	}
	s.mu.Lock()
	old := s.world
	s.world = next
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	writeJSON(w, http.StatusOK, next.State())
}

func (s *sandboxServer) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID   int64  `json:"user_id"`
		ChatID   int64  `json:"chat_id"`
		ThreadID int    `json:"thread_id"`
		Text     string `json:"text"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	if err := world.SendMessage(r.Context(), body.UserID, body.ChatID, body.ThreadID, body.Text); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleCallback(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID    int64  `json:"user_id"`
		ChatID    int64  `json:"chat_id"`
		MessageID int    `json:"message_id"`
		Data      string `json:"data"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	if err := world.ClickCallback(r.Context(), body.UserID, body.ChatID, body.MessageID, body.Data); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleOAuth(w http.ResponseWriter, r *http.Request) {
	var body struct {
		State        string   `json:"state"`
		TwitchUserID string   `json:"twitch_user_id"`
		Scopes       []string `json:"scopes"`
		Deny         bool     `json:"deny"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	res, err := world.CompleteOAuth(r.Context(), body.State, body.TwitchUserID, body.Scopes, body.Deny)
	if err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"http": res, "state": world.State()})
}

func (s *sandboxServer) handleOpenInvite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID    int64  `json:"user_id"`
		InviteURL string `json:"invite_url"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	if err := world.OpenInviteLink(r.Context(), body.UserID, body.InviteURL); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleDirectJoin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChatID int64 `json:"chat_id"`
		UserID int64 `json:"user_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	if err := world.DirectJoinGroup(r.Context(), body.ChatID, body.UserID); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleLeaveGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChatID int64 `json:"chat_id"`
		UserID int64 `json:"user_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	if err := world.LeaveGroup(r.Context(), body.ChatID, body.UserID); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleBotRights(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ChatID             int64  `json:"chat_id"`
		ActorUserID        int64  `json:"actor_user_id"`
		Status             string `json:"status"`
		CanInviteUsers     bool   `json:"can_invite_users"`
		CanRestrictMembers bool   `json:"can_restrict_members"`
		CanManageTags      bool   `json:"can_manage_tags"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	if body.ActorUserID == 0 {
		body.ActorUserID = sandbox.AliceTGID
	}
	if body.Status == "" {
		body.Status = telego.MemberStatusAdministrator
	}
	world := s.currentWorld()
	err := world.UpdateBotRights(r.Context(), body.ChatID, body.ActorUserID, tgfake.Member{
		Status:             body.Status,
		CanInviteUsers:     body.CanInviteUsers,
		CanRestrictMembers: body.CanRestrictMembers,
		CanManageTags:      body.CanManageTags,
	})
	if err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleShareGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID          int64 `json:"user_id"`
		RequestID       int32 `json:"request_id"`
		SharedChatID    int64 `json:"shared_chat_id"`
		GrantManageTags bool  `json:"grant_manage_tags"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	if err := world.ShareGroup(r.Context(), body.UserID, body.RequestID, body.SharedChatID, body.GrantManageTags); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleMigrateGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OldChatID   int64 `json:"old_chat_id"`
		NewChatID   int64 `json:"new_chat_id"`
		ActorUserID int64 `json:"actor_user_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	if body.ActorUserID == 0 {
		body.ActorUserID = sandbox.AliceTGID
	}
	world := s.currentWorld()
	if err := world.MigrateGroup(r.Context(), body.OldChatID, body.NewChatID, body.ActorUserID); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleTwitchTruth(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind          string `json:"kind"` // sub or ban
		BroadcasterID string `json:"broadcaster_id"`
		UserID        string `json:"user_id"`
		Enabled       bool   `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	switch body.Kind {
	case "sub":
		world.Twitch().SetSubscribed(body.BroadcasterID, body.UserID, body.Enabled)
	case "ban":
		world.Twitch().SetBanned(body.BroadcasterID, body.UserID, body.Enabled)
	default:
		writeBadRequest(w, fmt.Errorf("%w: kind=%q", errMissingRequiredField, body.Kind))
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleTwitchTokens(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string `json:"action"` // expire or revoke
		UserID string `json:"user_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	switch body.Action {
	case "expire":
		world.Twitch().ExpireAccessTokens(body.UserID)
	case "revoke":
		world.Twitch().RevokeUserTokens(body.UserID)
	default:
		writeBadRequest(w, fmt.Errorf("%w: action=%q", errMissingRequiredField, body.Action))
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleEventSub(w http.ResponseWriter, r *http.Request) {
	var req sandbox.EventSubRequest
	if err := decodeJSON(r, &req); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	res, err := world.SendEventSub(r.Context(), req)
	if err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"http": res, "state": world.State()})
}

func (s *sandboxServer) handleEventSubReplay(w http.ResponseWriter, r *http.Request) {
	world := s.currentWorld()
	res, err := world.ReplayLastEventSub(r.Context())
	if err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"http": res, "state": world.State()})
}

func (s *sandboxServer) handleClockAdvance(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Duration       string `json:"duration"`
		RunElapsedJobs bool   `json:"run_elapsed_jobs"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	d, err := time.ParseDuration(body.Duration)
	if err != nil {
		writeBadRequest(w, fmt.Errorf("parse duration: %w", err))
		return
	}
	world := s.currentWorld()
	if err := world.AdvanceClock(r.Context(), d, body.RunElapsedJobs); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleJumpGrace(w http.ResponseWriter, r *http.Request) {
	world := s.currentWorld()
	if err := world.JumpToNextGraceDue(r.Context()); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleRunJob(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	if err := world.RunJob(r.Context(), body.Name); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleSaveSnapshot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = "snap-" + time.Now().Format("150405")
	}
	world := s.currentWorld()
	if _, err := world.SaveSnapshot(r.Context(), name); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func (s *sandboxServer) handleRestoreSnapshot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeBadRequest(w, err)
		return
	}
	world := s.currentWorld()
	if err := world.RestoreSnapshot(r.Context(), body.Name); err != nil {
		writeBadRequest(w, err)
		return
	}
	writeJSON(w, http.StatusOK, world.State())
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decode request body: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeBadRequest(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}
