package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/applog"
)

func TestHTTPLogMiddlewareCaptures5xxAndPanicSkips2xx(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	restore := applog.SetOutputForTest(&buf)
	defer restore()

	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/fail", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "db locked"})
	})
	mux.HandleFunc("/boom", func(w http.ResponseWriter, r *http.Request) {
		panic("unexpected nil pointer")
	})

	h := httpLogMiddleware(mux)

	// 2xx stays silent
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if buf.Len() != 0 {
		t.Fatalf("expected 2xx request to log nothing, got: %s", buf.String())
	}

	// 5xx logs method, path, status, and error snippet
	recFail := httptest.NewRecorder()
	h.ServeHTTP(recFail, httptest.NewRequest(http.MethodPost, "/fail", nil))
	if recFail.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", recFail.Code)
	}
	if !strings.Contains(buf.String(), "ERR [http] request.5xx method=POST path=/fail status=500") || !strings.Contains(buf.String(), "db locked") {
		t.Fatalf("unexpected 5xx log: %s", buf.String())
	}

	// Panic is recovered, returns 500 JSON, and logs compact stack
	buf.Reset()
	recBoom := httptest.NewRecorder()
	h.ServeHTTP(recBoom, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if recBoom.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic, got %d", recBoom.Code)
	}
	if !strings.Contains(buf.String(), "ERR [http] panic method=GET path=/boom") || !strings.Contains(buf.String(), "unexpected nil pointer") {
		t.Fatalf("unexpected panic log: %s", buf.String())
	}
}
