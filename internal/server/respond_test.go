package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestRespondWriteErrAndHelpers(t *testing.T) {
	t.Run("writeErr maps MaxBytesError to 413", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeErr(rec, http.StatusBadRequest, fmt.Errorf("wrap: %w", &http.MaxBytesError{Limit: 128}))
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if body["error"] != "request body exceeds 128 bytes limit" {
			t.Fatalf("error = %q", body["error"])
		}
	})

	t.Run("writeErr maps >=500 context.Canceled to 499", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeErr(rec, http.StatusInternalServerError, fmt.Errorf("db: %w", context.Canceled))
		if rec.Code != statusClientClosedRequest {
			t.Fatalf("status = %d, want %d", rec.Code, statusClientClosedRequest)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if body["error"] != "request canceled" {
			t.Fatalf("error = %q, want %q", body["error"], "request canceled")
		}
	})

	t.Run("writeErr keeps 4xx context.Canceled as 4xx", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeErr(rec, http.StatusBadRequest, context.Canceled)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("writeErr handles nil error safely", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeErr(rec, http.StatusBadGateway, nil)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if body["error"] != http.StatusText(http.StatusBadGateway) {
			t.Fatalf("error = %q", body["error"])
		}
	})

	t.Run("writeErrOrNotFound maps wrapped ErrNotFound to 404 and preserves fallback", func(t *testing.T) {
		rec404 := httptest.NewRecorder()
		writeErrOrNotFound(rec404, http.StatusInternalServerError, fmt.Errorf("topic: %w", store.ErrNotFound))
		if rec404.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec404.Code)
		}

		rec400 := httptest.NewRecorder()
		writeErrOrNotFound(rec400, http.StatusBadRequest, errors.New("bad input"))
		if rec400.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec400.Code)
		}

		rec499 := httptest.NewRecorder()
		writeErrOrNotFound(rec499, http.StatusInternalServerError, context.Canceled)
		if rec499.Code != statusClientClosedRequest {
			t.Fatalf("status = %d, want %d", rec499.Code, statusClientClosedRequest)
		}
	})

	t.Run("writeErrOrNotFoundMsg preserves custom 404 message", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeErrOrNotFoundMsg(rec, http.StatusInternalServerError, store.ErrNotFound, "定时任务不存在")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", rec.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if body["error"] != "定时任务不存在" {
			t.Fatalf("error = %q, want %q", body["error"], "定时任务不存在")
		}
	})

	t.Run("writeStoreErr maps validation, not-found, canceled, and internal errors", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
			want int
		}{
			{"field too long", store.ErrFieldTooLong, http.StatusBadRequest},
			{"invalid topic status", store.ErrInvalidTopicStatus, http.StatusBadRequest},
			{"not found", store.ErrNotFound, http.StatusNotFound},
			{"canceled", context.Canceled, statusClientClosedRequest},
			{"other", errors.New("boom"), http.StatusInternalServerError},
		}
		for _, tc := range cases {
			rec := httptest.NewRecorder()
			writeStoreErr(rec, tc.err)
			if rec.Code != tc.want {
				t.Fatalf("%s: status = %d, want %d", tc.name, rec.Code, tc.want)
			}
		}
	})

	t.Run("decode helpers enforce optional, strict, trailing data, and body limit", func(t *testing.T) {
		var dst struct {
			Name string `json:"name"`
		}
		reqEmpty := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(""))
		if err := decodeOptionalJSON(reqEmpty, &dst); err != nil {
			t.Fatalf("decodeOptionalJSON empty: %v", err)
		}

		reqUnknown := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"a","extra":1}`))
		if err := decodeStrictJSON(reqUnknown, &dst); err == nil {
			t.Fatalf("decodeStrictJSON expected error on unknown field")
		}

		reqTrailing := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"a"} {"name":"b"}`))
		if err := decodeJSON(reqTrailing, &dst); err == nil {
			t.Fatalf("decodeJSON expected error on trailing data")
		}

		reqTooLarge := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"0123456789"}`))
		err := decodeJSONWithLimit(reqTooLarge, &dst, 8)
		if _, ok := isRequestBodyTooLarge(err); !ok {
			t.Fatalf("decodeJSONWithLimit err = %v, want MaxBytesError", err)
		}
		rec := httptest.NewRecorder()
		writeDecodeErr(rec, err, "fallback")
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("writeDecodeErr status = %d, want 413", rec.Code)
		}
	})
}
