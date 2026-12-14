package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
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

	pickDirFn func(ctx context.Context) (string, error)

	harnessesMu    sync.Mutex
	harnessesCache []runtime.DetectedHarness
}

func New(st *store.Store, eng *engine.Engine, runners *runtime.Registry) *Server {
	s := &Server{
		store:     st,
		engine:    eng,
		runners:   runners,
		mux:       http.NewServeMux(),
		pickDirFn: pickLocalFolderOS,
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return corsMiddleware(s.mux)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/harnesses", s.handleListHarnesses)

	// Agents
	s.mux.HandleFunc("GET /api/v1/agents", s.handleListAgents)
	s.mux.HandleFunc("POST /api/v1/agents", s.handleCreateAgent)
	s.mux.HandleFunc("PATCH /api/v1/agents/{id}", s.handleUpdateAgent)
	s.mux.HandleFunc("DELETE /api/v1/agents/{id}", s.handleDeleteAgent)

	// Projects
	s.mux.HandleFunc("GET /api/v1/projects", s.handleListProjects)
	s.mux.HandleFunc("POST /api/v1/projects", s.handleCreateProject)
	s.mux.HandleFunc("DELETE /api/v1/projects/{id}", s.handleDeleteProject)

	// Topics (M:N with Projects)
	s.mux.HandleFunc("GET /api/v1/topics", s.handleListTopics)
	s.mux.HandleFunc("POST /api/v1/topics", s.handleCreateTopic)
	s.mux.HandleFunc("GET /api/v1/topics/{id}", s.handleGetTopic)
	s.mux.HandleFunc("PATCH /api/v1/topics/{id}", s.handleUpdateTopic)
	s.mux.HandleFunc("PUT /api/v1/topics/{id}/projects", s.handleSetTopicProjects)
	s.mux.HandleFunc("DELETE /api/v1/topics/{id}", s.handleDeleteTopic)

	// Messages, peer DMs, decisions, routing preview, cancel, and SSE stream
	s.mux.HandleFunc("GET /api/v1/topics/{id}/messages", s.handleListMessages)
	s.mux.HandleFunc("POST /api/v1/topics/{id}/messages", s.handlePostMessage)
	s.mux.HandleFunc("POST /api/v1/topics/{id}/dm", s.handleSendPeerDM)
	s.mux.HandleFunc("POST /api/v1/topics/{id}/decisions/{msgId}/resolve", s.handleResolveDecision)
	s.mux.HandleFunc("POST /api/v1/topics/{id}/routing/preview", s.handlePreviewRouting)
	s.mux.HandleFunc("POST /api/v1/topics/{id}/cancel", s.handleCancel)
	s.mux.HandleFunc("GET /api/v1/topics/{id}/events", s.handleTopicEvents)

	// Right Scene (live git diffs + shared checklist)
	s.mux.HandleFunc("GET /api/v1/topics/{id}/scene", s.handleGetScene)
	s.mux.HandleFunc("POST /api/v1/topics/{id}/checklist", s.handleCreateChecklist)
	s.mux.HandleFunc("PATCH /api/v1/topics/{id}/checklist/{itemId}", s.handleUpdateChecklist)
	s.mux.HandleFunc("DELETE /api/v1/topics/{id}/checklist/{itemId}", s.handleDeleteChecklist)

	// Memories & Decision API Settings
	s.mux.HandleFunc("GET /api/v1/memories", s.handleListMemories)
	s.mux.HandleFunc("PUT /api/v1/memories", s.handlePutMemory)
	s.mux.HandleFunc("DELETE /api/v1/memories", s.handleDeleteMemory)
	s.mux.HandleFunc("GET /api/v1/settings/decision", s.handleGetDecisionConfig)
	s.mux.HandleFunc("PUT /api/v1/settings/decision", s.handleSaveDecisionConfig)

	// Local directory picker & repo file tree
	s.mux.HandleFunc("GET /api/v1/fs/dirs", s.handleListDirs)
	s.mux.HandleFunc("GET /api/v1/fs/tree", s.handleListTree)
	s.mux.HandleFunc("POST /api/v1/fs/pick", s.handlePickFolder)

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

func (s *Server) handleListHarnesses(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"

	s.harnessesMu.Lock()
	cached := s.harnessesCache
	s.harnessesMu.Unlock()

	if refresh || len(cached) == 0 {
		detected := runtime.DetectLocalHarnesses(r.Context())
		s.harnessesMu.Lock()
		s.harnessesCache = detected
		s.harnessesMu.Unlock()
		cached = detected
	}
	writeJSON(w, http.StatusOK, map[string]any{"harnesses": cached})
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

// --- Projects ---

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.ListProjects(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": projects})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	p, err := s.store.EnsureProject(r.Context(), body.Name, body.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	err := s.store.DeleteProject(r.Context(), r.PathValue("id"))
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

// --- Topics ---

func (s *Server) handleListTopics(w http.ResponseWriter, r *http.Request) {
	topics, err := s.store.ListTopics(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"topics": topics})
}

func (s *Server) handleCreateTopic(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title             string   `json:"title"`
		LeadAgentID       *string  `json:"leadAgentId"`
		ProjectIDs        []string `json:"projectIds"`
		ProjectPaths      []string `json:"projectPaths"`
		PreferredAgentIDs []string `json:"preferredAgentIds"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	leadID := ""
	if body.LeadAgentID != nil {
		leadID = strings.TrimSpace(*body.LeadAgentID)
	} else if cfg, err := s.store.GetDecisionConfig(r.Context()); err == nil {
		leadID = cfg.DefaultLeadAgentID
	}

	pids := append([]string{}, body.ProjectIDs...)
	for _, rawPath := range body.ProjectPaths {
		if strings.TrimSpace(rawPath) == "" {
			continue
		}
		p, err := s.store.EnsureProject(r.Context(), "", rawPath)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		pids = append(pids, p.ID)
	}

	created, err := s.store.CreateTopic(r.Context(), store.Topic{
		Title:             body.Title,
		Status:            store.TopicNeedsReply,
		StatusNote:        "等待第一条消息",
		LeadAgentID:       leadID,
		PreferredAgentIDs: body.PreferredAgentIDs,
	}, pids)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetTopic(w http.ResponseWriter, r *http.Request) {
	tp, err := s.store.GetTopic(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"topic":        tp,
		"activeAgents": s.engine.ActiveAgents(tp.ID),
	})
}

func (s *Server) handleUpdateTopic(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, err := s.store.GetTopic(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	var body struct {
		Title             *string            `json:"title"`
		Status            *store.TopicStatus `json:"status"`
		StatusNote        *string            `json:"statusNote"`
		LeadAgentID       *string            `json:"leadAgentId"`
		PreferredAgentIDs []string           `json:"preferredAgentIds"`
		Pinned            *bool              `json:"pinned"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if body.Title != nil {
		existing.Title = strings.TrimSpace(*body.Title)
	}
	if body.Status != nil {
		existing.Status = *body.Status
	}
	if body.StatusNote != nil {
		existing.StatusNote = strings.TrimSpace(*body.StatusNote)
	}
	if body.LeadAgentID != nil {
		existing.LeadAgentID = strings.TrimSpace(*body.LeadAgentID)
	}
	if body.PreferredAgentIDs != nil {
		existing.PreferredAgentIDs = body.PreferredAgentIDs
	}
	if body.Pinned != nil {
		existing.Pinned = *body.Pinned
	}

	updated, err := s.store.UpdateTopic(r.Context(), existing)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.engine.Broker().Publish(updated.ID, engine.SSEEvent{Type: "topic_updated", Data: updated})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleSetTopicProjects(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		ProjectIDs   []string `json:"projectIds"`
		ProjectPaths []string `json:"projectPaths"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	pids := append([]string{}, body.ProjectIDs...)
	for _, rawPath := range body.ProjectPaths {
		if strings.TrimSpace(rawPath) == "" {
			continue
		}
		p, err := s.store.EnsureProject(r.Context(), "", rawPath)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		pids = append(pids, p.ID)
	}
	updated, err := s.store.SetTopicProjects(r.Context(), id, pids)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.engine.Broker().Publish(updated.ID, engine.SSEEvent{Type: "topic_updated", Data: updated})
	s.engine.Broker().Publish(updated.ID, engine.SSEEvent{Type: "scene_updated", Data: map[string]string{"topicId": updated.ID}})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteTopic(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.engine.Cancel(id, "")
	err := s.store.DeleteTopic(r.Context(), id)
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

// --- Messages, Decisions & SSE ---

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	if _, err := s.store.GetTopic(r.Context(), topicID); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	var afterSeq int64
	if raw := r.URL.Query().Get("afterSeq"); raw != "" {
		afterSeq, _ = strconv.ParseInt(raw, 10, 64)
	}
	msgs, err := s.store.ListMessages(r.Context(), topicID, afterSeq)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"messages":     msgs,
		"activeAgents": s.engine.ActiveAgents(topicID),
	})
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	var body struct {
		SenderName string `json:"senderName"`
		Content    string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, err := s.engine.PostUserMessage(r.Context(), engine.PostInput{
		TopicID:    topicID,
		SenderName: body.SenderName,
		Content:    body.Content,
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

func (s *Server) handleSendPeerDM(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	var body struct {
		FromAgentID string `json:"fromAgentId"`
		ToAgentID   string `json:"toAgentId"`
		Content     string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	res, err := s.engine.SendPeerDM(r.Context(), engine.PeerDMInput{
		TopicID:     topicID,
		FromAgentID: body.FromAgentID,
		ToAgentID:   body.ToAgentID,
		Content:     body.Content,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if errors.Is(err, engine.ErrQueueFull) || errors.Is(err, engine.ErrDMQuotaReached) {
		writeErr(w, http.StatusTooManyRequests, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleResolveDecision(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	msgID := r.PathValue("msgId")
	var body struct {
		Option     string `json:"option"`
		ResolvedBy string `json:"resolvedBy"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	msg, err := s.engine.ResolveDecision(r.Context(), topicID, msgID, body.Option, body.ResolvedBy)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, msg)
}

func (s *Server) handlePreviewRouting(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	var body struct {
		Content string `json:"content"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dec, err := s.engine.PreviewRouting(r.Context(), topicID, body.Content)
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
	topicID := r.PathValue("id")
	var body struct {
		AgentID string `json:"agentId"`
	}
	_ = decodeJSON(r, &body)
	s.engine.Cancel(topicID, body.AgentID)
	writeJSON(w, http.StatusOK, map[string]any{"canceled": true})
}

func (s *Server) handleTopicEvents(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.engine.Broker().Subscribe(topicID)
	defer unsub()

	fmt.Fprintf(w, "event: ready\ndata: {\"topicId\":%q}\n\n", topicID)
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

// --- Right Scene (Git diffs + Checklist) ---

func (s *Server) handleGetScene(w http.ResponseWriter, r *http.Request) {
	scene, err := s.engine.GetScene(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, scene)
}

func (s *Server) handleCreateChecklist(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	var body struct {
		Text    string `json:"text"`
		OwnerID string `json:"ownerId"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("text is required"))
		return
	}
	item, err := s.store.CreateChecklistItem(r.Context(), store.ChecklistItem{
		TopicID: topicID,
		Text:    strings.TrimSpace(body.Text),
		OwnerID: strings.TrimSpace(body.OwnerID),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.engine.Broker().Publish(topicID, engine.SSEEvent{Type: "scene_updated", Data: map[string]string{"topicId": topicID}})
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleUpdateChecklist(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	itemID := r.PathValue("itemId")
	var body struct {
		Text    *string `json:"text"`
		Done    *bool   `json:"done"`
		OwnerID *string `json:"ownerId"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	item, err := s.store.UpdateChecklistItem(r.Context(), topicID, itemID, body.Text, body.Done, body.OwnerID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.engine.Broker().Publish(topicID, engine.SSEEvent{Type: "scene_updated", Data: map[string]string{"topicId": topicID}})
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteChecklist(w http.ResponseWriter, r *http.Request) {
	topicID := r.PathValue("id")
	itemID := r.PathValue("itemId")
	err := s.store.DeleteChecklistItem(r.Context(), topicID, itemID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.engine.Broker().Publish(topicID, engine.SSEEvent{Type: "scene_updated", Data: map[string]string{"topicId": topicID}})
	w.WriteHeader(http.StatusNoContent)
}

// --- Memories & Decision API Settings ---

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

func (s *Server) handleGetDecisionConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.GetDecisionConfig(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cfg.APIKey = "" // Never echo stored secret back to client.
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleSaveDecisionConfig(w http.ResponseWriter, r *http.Request) {
	var in store.DecisionAPIConfig
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.store.SaveDecisionConfig(r.Context(), in)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	saved.APIKey = ""
	writeJSON(w, http.StatusOK, saved)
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

var (
	errFolderPickerCanceled    = errors.New("folder picker canceled")
	errFolderPickerUnsupported = errors.New("native folder picker unsupported")
)

var ignoredTreeEntries = map[string]bool{
	".git":         true,
	"node_modules": true,
	".next":        true,
	".DS_Store":    true,
	"__pycache__":  true,
	".venv":        true,
	"dist":         true,
}

func (s *Server) handleListTree(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.URL.Query().Get("path"))
	if target == "" {
		writeErr(w, http.StatusBadRequest, errors.New("path is required"))
		return
	}
	clean := filepath.Clean(target)
	entries, err := os.ReadDir(clean)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	type treeEntry struct {
		Name  string `json:"name"`
		Path  string `json:"path"`
		IsDir bool   `json:"isDir"`
	}
	items := make([]treeEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if ignoredTreeEntries[name] {
			continue
		}
		items = append(items, treeEntry{
			Name:  name,
			Path:  filepath.Join(clean, name),
			IsDir: entry.IsDir(),
		})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	const maxTreeEntries = 200
	truncated := false
	if len(items) > maxTreeEntries {
		items = items[:maxTreeEntries]
		truncated = true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":      clean,
		"entries":   items,
		"truncated": truncated,
	})
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	picker := s.pickDirFn
	if picker == nil {
		picker = pickLocalFolderOS
	}
	picked, err := picker(r.Context())
	if err != nil {
		switch {
		case errors.Is(err, errFolderPickerCanceled):
			writeJSON(w, http.StatusOK, map[string]any{"canceled": true})
			return
		case errors.Is(err, errFolderPickerUnsupported):
			writeJSON(w, http.StatusOK, map[string]any{"unsupported": true})
			return
		default:
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	clean := filepath.Clean(picked)
	writeJSON(w, http.StatusOK, map[string]any{
		"path": clean,
		"name": filepath.Base(clean),
	})
}

func pickLocalFolderOS(ctx context.Context) (string, error) {
	if goruntime.GOOS != "darwin" {
		return "", errFolderPickerUnsupported
	}
	cmd := exec.CommandContext(
		ctx,
		"osascript",
		"-e",
		`POSIX path of (choose folder with prompt "选择本地文件夹")`,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "-128") || strings.Contains(strings.ToLower(msg), "user canceled") {
			return "", errFolderPickerCanceled
		}
		return "", fmt.Errorf("open Finder folder picker: %s", msg)
	}
	picked := strings.TrimSpace(string(out))
	if picked == "" {
		return "", errFolderPickerCanceled
	}
	return filepath.Clean(picked), nil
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
