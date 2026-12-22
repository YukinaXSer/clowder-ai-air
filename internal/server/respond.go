package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/meow-club/clowder-ai-air/internal/store"
)

const (
	defaultJSONBodyLimitBytes int64 = 1 << 20 // 1 MiB for standard JSON write endpoints
	largeJSONBodyLimitBytes   int64 = 4 << 20 // 4 MiB for large text/instructions/avatar JSON endpoints
)

func decodeJSONWithOptions(r *http.Request, dst any, limit int64, optional, disallowUnknown bool) error {
	if r == nil || r.Body == nil {
		if optional {
			return nil
		}
		return io.EOF
	}
	defer r.Body.Close()
	if limit <= 0 {
		limit = defaultJSONBodyLimitBytes
	}
	rawW := responseWriterFromRequest(r)
	if r.ContentLength > limit {
		if rawW != nil && r.Body != http.NoBody {
			var probe [1]byte
			_, _ = http.MaxBytesReader(rawW, r.Body, 0).Read(probe[:])
		}
		return &http.MaxBytesError{Limit: limit}
	}
	dec := json.NewDecoder(http.MaxBytesReader(rawW, r.Body, limit))
	if disallowUnknown {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		if optional && errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON data")
		}
		return err
	}
	return nil
}

func decodeJSON(r *http.Request, dst any) error {
	return decodeJSONWithOptions(r, dst, defaultJSONBodyLimitBytes, false, false)
}

func decodeJSONWithLimit(r *http.Request, dst any, limit int64) error {
	return decodeJSONWithOptions(r, dst, limit, false, false)
}

func decodeStrictJSON(r *http.Request, dst any) error {
	return decodeJSONWithOptions(r, dst, defaultJSONBodyLimitBytes, false, true)
}

func decodeStrictJSONWithLimit(r *http.Request, dst any, limit int64) error {
	return decodeJSONWithOptions(r, dst, limit, false, true)
}

// decodeOptionalJSON decodes an optional JSON request body into dst.
// An absent or empty/whitespace-only body returns nil; malformed JSON,
// field type mismatches, and trailing tokens return an error.
func decodeOptionalJSON(r *http.Request, dst any) error {
	return decodeJSONWithOptions(r, dst, defaultJSONBodyLimitBytes, true, false)
}

func decodeOptionalJSONWithLimit(r *http.Request, dst any, limit int64) error {
	return decodeJSONWithOptions(r, dst, limit, true, false)
}

func isRequestBodyTooLarge(err error) (*http.MaxBytesError, bool) {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return maxErr, true
	}
	return nil, false
}

func writeDecodeErr(w http.ResponseWriter, err error, fallback string) {
	if _, ok := isRequestBodyTooLarge(err); ok {
		writeErr(w, http.StatusRequestEntityTooLarge, err)
		return
	}
	if strings.TrimSpace(fallback) != "" {
		writeErr(w, http.StatusBadRequest, errors.New(fallback))
		return
	}
	if err == nil {
		err = errors.New("invalid json body")
	}
	writeErr(w, http.StatusBadRequest, err)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

const statusClientClosedRequest = 499

func writeErr(w http.ResponseWriter, status int, err error) {
	if maxErr, ok := isRequestBodyTooLarge(err); ok {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{
			"error": fmt.Sprintf("request body exceeds %d bytes limit", maxErr.Limit),
		})
		return
	}
	if status >= http.StatusInternalServerError && errors.Is(err, context.Canceled) {
		writeJSON(w, statusClientClosedRequest, map[string]string{"error": "request canceled"})
		return
	}
	if err == nil {
		writeJSON(w, status, map[string]string{"error": http.StatusText(status)})
		return
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// writeErrOrNotFound writes 404 when err matches store.ErrNotFound,
// otherwise writes fallbackStatus via writeErr.
func writeErrOrNotFound(w http.ResponseWriter, fallbackStatus int, err error) {
	writeErrOrNotFoundMsg(w, fallbackStatus, err, "")
}

// writeErrOrNotFoundMsg writes 404 when err matches store.ErrNotFound (using
// notFoundMsg when non-empty to preserve route-specific messages), otherwise
// writes fallbackStatus via writeErr.
func writeErrOrNotFoundMsg(w http.ResponseWriter, fallbackStatus int, err error, notFoundMsg string) {
	if errors.Is(err, store.ErrNotFound) {
		if notFoundMsg != "" {
			writeErr(w, http.StatusNotFound, errors.New(notFoundMsg))
			return
		}
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeErr(w, fallbackStatus, err)
}

// writeStoreErr maps standard store validation/not-found errors to HTTP responses:
// ErrFieldTooLong / ErrInvalidTopicStatus -> 400, ErrNotFound -> 404, others -> 500.
func writeStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrFieldTooLong) || errors.Is(err, store.ErrInvalidTopicStatus) {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeErrOrNotFound(w, http.StatusInternalServerError, err)
}
