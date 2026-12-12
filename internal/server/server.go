package server

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

//go:embed all:webdist
var embeddedWeb embed.FS

type Server struct {
	store   *store.Store
	engine  *engine.Engine
	runners *runtime.Registry
	mux     *http.ServeMux
}

func New(st *store.Store, eng *engine.Engine, runners *runtime.Registry) *Server {
	s := &Server{
		store:   st,
		engine:  eng,
		runners: runners,
		mux:     http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return corsMiddleware(s.mux)
}

func (s *Server) registerRoutes() {
	// Health & meta
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)

	// Agents
	s.mux.HandleFunc("GET /api/v1/agents", s.handleListAgents)
	s.mux.HandleFunc("POST /api/v1/agents", s.handleCreateAgent)
	s.mux.HandleFunc("PATCH /api/v1/agents/{id}", s.handleUpdateAgent)
	s.mux.HandleFunc("DELETE /api/v1/agents/{id}", s.handleDeleteAgent)

	// Threads
	s.mux.HandleFunc("GET /api/v1/threads", s.handleListThreads)
	s.mux.HandleFunc("POST /api/v1/threads", s.handleCreateThread)
	s.mux.HandleFunc("GET /api/v1/threads/{id}", s.handleGetThread)
	s.mux.HandleFunc("PATCH /api/v1/threads/{id}", s.handleUpdateThread)
	s.mux.HandleFunc("DELETE /api/v1/threads/{id}", s.handleDeleteThread)

	// Messages, routing preview, cancel, and SSE stream
	s.mux.HandleFunc("GET /api/v1/threads/{id}/messages", s.handleListMessages)
	s.mux.HandleFunc("POST /api/v1/threads/{id}/messages", s.handlePostMessage)
	s.mux.HandleFunc("POST /api/v1/threads/{id}/routing/preview", s.handlePreviewRouting)
	s.mux.HandleFunc("POST /api/v1/threads/{id}/cancel", s.handleCancel)
	s.mux.HandleFunc("GET /api/v1/threads/{id}/events", s.handleThreadEvents)

	// Memories
	s.mux.HandleFunc("GET /api/v1/memories", s.handleListMemories)
	s.mux.HandleFunc("PUT /api/v1/memories", s.handlePutMemory)
	s.mux.HandleFunc("DELETE /api/v1/memories", s.handleDeleteMemory)

	// Local directory listing for workspace picker
	s.mux.HandleFunc("GET /api/v1/fs/dirs", s.handleListDirs)

	// Embedded Web UI fallback
	s.mux.Handle("/", s.staticUIHandler())
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	adapters := s.runners.Adapters()
	sort.Strings(adapters)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"adapters": adapters,
	})
}

// --- Agents ---

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := s.store.ListAgents(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	var in store.Agent
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("name is required"))
		return
	}
	if _, err := s.runners.Get(in.Adapter); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	created, err := s.store.CreateAgent(r.Context(), in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.store.GetAgent(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	var patch store.Agent
	if err := decodeJSON(r, &patch); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	patch.ID = existing.ID
	if patch.Name == "" {
		patch.Name = existing.Name
	}
	if patch.DisplayName == "" {
		patch.DisplayName = existing.DisplayName
	}
	if patch.Color == "" {
		patch.Color = existing.Color
	}
	if patch.Adapter == "" {
		patch.Adapter = existing.Adapter
	}
	if _, err := s.runners.Get(patch.Adapter); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	updated, err := s.store.UpdateAgent(r.Context(), patch)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	err := s.store.DeleteAgent(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Threads ---

func (s *Server) handleListThreads(w http.ResponseWriter, r *http.Request) {
	threads, err := s.store.ListThreads(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (s *Server) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	var in store.Thread
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.ProjectPath) == "" {
		if wd, err := os.Getwd(); err == nil {
			in.ProjectPath = wd
		}
	}
	created, err := s.store.CreateThread(r.Context(), in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetThread(w http.ResponseWriter, r *http.Request) {
	th, err := s.store.GetThread(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"thread":       th,
		"activeAgents": s.engine.ActiveAgents(th.ID),
	})
}

func (s *Server) handleUpdateThread(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.store.GetThread(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	var body struct {
		Title             *string  `json:"title"`
		ProjectPath       *string  `json:"projectPath"`
		PreferredAgentIDs []string `json:"preferredAgentIds"`
		Pinned            *bool    `json:"pinned"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if body.Title != nil {
		existing.Title = strings.TrimSpace(*body.Title)
	}
	if body.ProjectPath != nil {
		existing.ProjectPath = strings.TrimSpace(*body.ProjectPath)
	}
	if body.PreferredAgentIDs != nil {
		existing.PreferredAgentIDs = body.PreferredAgentIDs
	}
	if body.Pinned != nil {
		existing.Pinned = *body.Pinned
	}

	updated, err := s.store.UpdateThread(r.Context(), existing)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteThread(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.engine.Cancel(id, "")
	err := s.store.DeleteThread(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Messages & SSE ---

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	threadID := r.PathValue("id")
	if _, err := s.store.GetThread(r.Context(), threadID); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var afterSeq int64
	if raw := r.URL.Query().Get("afterSeq"); raw != "" {
		afterSeq, _ = strconv.ParseInt(raw, 10, 64)
	}
	msgs, err := s.store.ListMessages(r.Context(), threadID, afterSeq)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages":     msgs,
		"activeAgents": s.engine.ActiveAgents(threadID),
	})
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	threadID := r.PathValue("id")
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, err := s.engine.PostUserMessage(r.Context(), engine.PostInput{
		ThreadID: threadID,
		Content:  body.Content,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if errors.Is(err, engine.ErrQueueFull) {
		writeErr(w, http.StatusTooManyRequests, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handlePreviewRouting(w http.ResponseWriter, r *http.Request) {
	threadID := r.PathValue("id")
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dec, err := s.engine.PreviewRouting(r.Context(), threadID, body.Content)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, dec)
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	threadID := r.PathValue("id")
	var body struct {
		AgentID string `json:"agentId"`
	}
	_ = decodeJSON(r, &body)
	s.engine.Cancel(threadID, body.AgentID)
	writeJSON(w, http.StatusOK, map[string]any{"canceled": true})
}

func (s *Server) handleThreadEvents(w http.ResponseWriter, r *http.Request) {
	threadID := r.PathValue("id")
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.engine.Broker().Subscribe(threadID)
	defer unsub()

	// Initial hello event so EventSource transitions to OPEN immediately.
	fmt.Fprintf(w, "event: ready\ndata: {\"threadId\":%q}\n\n", threadID)
	flusher.Flush()

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-ch:
			payload, err := json.Marshal(ev.Data)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, payload)
			flusher.Flush()
		}
	}
}

// --- Memories ---

func (s *Server) handleListMemories(w http.ResponseWriter, r *http.Request) {
	var scopes []string
	if raw := strings.TrimSpace(r.URL.Query().Get("scope")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				scopes = append(scopes, p)
			}
		}
	}
	mems, err := s.store.ListMemories(r.Context(), scopes...)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"memories": mems})
}

func (s *Server) handlePutMemory(w http.ResponseWriter, r *http.Request) {
	var in store.Memory
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.Scope) == "" || strings.TrimSpace(in.Key) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("scope and key are required"))
		return
	}
	saved, err := s.store.PutMemory(r.Context(), in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteMemory(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if scope == "" || key == "" {
		writeErr(w, http.StatusBadRequest, errors.New("scope and key query params are required"))
		return
	}
	err := s.store.DeleteMemory(r.Context(), scope, key)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Filesystem directory browser ---

func (s *Server) handleListDirs(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.URL.Query().Get("path"))
	if target == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			target = "/"
		} else {
			target = home
		}
	}
	clean := filepath.Clean(target)
	entries, err := os.ReadDir(clean)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	type dirItem struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	dirs := []dirItem{}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dirs = append(dirs, dirItem{
			Name: entry.Name(),
			Path: filepath.Join(clean, entry.Name()),
		})
	}
	parent := filepath.Dir(clean)
	if parent == clean {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":   clean,
		"parent": parent,
		"dirs":   dirs,
	})
}

// --- Static UI ---

func (s *Server) staticUIHandler() http.Handler {
	sub, err := fs.Sub(embeddedWeb, "webdist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeErr(w, http.StatusNotFound, errors.New("api route not found"))
			return
		}
		// Check if embedded index.html exists (dev mode without `make build` shows a helpful hint).
		if _, err := fs.Stat(sub, "index.html"); err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Clowder AI v2 API is running. Run Vite dev server in web/ or `make build` to embed UI.\n"))
			return
		}
		reqPath := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
		if reqPath == "" || reqPath == "." {
			reqPath = "index.html"
		}
		if _, err := fs.Stat(sub, reqPath); err != nil {
			// SPA fallback
			r.URL.Path = "/"
		}
		fileServer.ServeHTTP(w, r)
	})
}

// --- Helpers ---

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && (strings.HasPrefix(origin, "http://localhost:") || strings.HasPrefix(origin, "http://127.0.0.1:")) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
