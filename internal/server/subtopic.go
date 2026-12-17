package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func (s *Server) handleSpawnSubtopic(w http.ResponseWriter, r *http.Request) {
	sourceTopicID := strings.TrimSpace(r.PathValue("id"))
	var body engine.SpawnSubtopicRequest
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	body.SourceTopicID = sourceTopicID
	res, err := s.engine.SpawnSubtopic(r.Context(), body)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) handleListTopicRelations(w http.ResponseWriter, r *http.Request) {
	topicID := strings.TrimSpace(r.PathValue("id"))
	rels, err := s.engine.ListSubtopicRelations(r.Context(), topicID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if rels == nil {
		rels = []store.TopicRelation{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"relations": rels})
}

func (s *Server) handleSetTopicTags(w http.ResponseWriter, r *http.Request) {
	topicID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Tags []string `json:"tags"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.store.SetTopicTags(r.Context(), topicID, body.Tags)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	ev := engine.SSEEvent{Type: "topic_updated", Data: updated}
	s.engine.Broker().Publish(updated.ID, ev)
	s.engine.Broker().Publish(engine.GlobalTopicKey, ev)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleArchiveTopicSubtree(w http.ResponseWriter, r *http.Request) {
	topicID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		TagPrefix string `json:"tagPrefix"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	res, err := s.engine.ArchiveTopicSubtree(r.Context(), topicID, body.TagPrefix)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleArchiveTagBranch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TagPrefix string `json:"tagPrefix"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	tagPrefix := store.NormalizeTagPath(body.TagPrefix)
	if tagPrefix == "" {
		writeErr(w, http.StatusBadRequest, errors.New("tagPrefix is required"))
		return
	}
	res, err := s.engine.ArchiveTopicSubtree(r.Context(), "", tagPrefix)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUnarchiveTopicsBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TopicIDs []string `json:"topicIds"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	restored, err := s.engine.UnarchiveTopics(r.Context(), body.TopicIDs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"topics": restored})
}
