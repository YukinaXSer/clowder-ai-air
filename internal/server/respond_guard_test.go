package server

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var known5xxStatusNames = map[string]bool{
	"StatusInternalServerError":           true,
	"StatusNotImplemented":                true,
	"StatusBadGateway":                    true,
	"StatusServiceUnavailable":            true,
	"StatusGatewayTimeout":                true,
	"StatusHTTPVersionNotSupported":       true,
	"StatusVariantAlsoNegotiates":         true,
	"StatusInsufficientStorage":           true,
	"StatusLoopDetected":                  true,
	"StatusNotExtended":                   true,
	"StatusNetworkAuthenticationRequired": true,
}

var knownNon5xxStatusNames = map[string]bool{
	"StatusOK":                    true,
	"StatusCreated":               true,
	"StatusAccepted":              true,
	"StatusNoContent":             true,
	"StatusPartialContent":        true,
	"StatusMovedPermanently":      true,
	"StatusFound":                 true,
	"StatusSeeOther":              true,
	"StatusNotModified":           true,
	"StatusTemporaryRedirect":     true,
	"StatusPermanentRedirect":     true,
	"StatusBadRequest":            true,
	"StatusUnauthorized":          true,
	"StatusForbidden":             true,
	"StatusNotFound":              true,
	"StatusMethodNotAllowed":      true,
	"StatusRequestTimeout":        true,
	"StatusConflict":              true,
	"StatusGone":                  true,
	"StatusRequestEntityTooLarge": true,
	"StatusUnsupportedMediaType":  true,
	"StatusUnprocessableEntity":   true,
	"StatusLocked":                true,
	"StatusTooManyRequests":       true,
	"statusClientClosedRequest":   true,
}

type statusClass int

const (
	statusClassUnknown statusClass = iota
	statusClassNon5xx
	statusClass5xx
)

func classifyHTTPStatusExpr(expr ast.Expr) statusClass {
	switch v := expr.(type) {
	case *ast.BasicLit:
		if v.Kind == token.INT {
			n, err := strconv.Atoi(v.Value)
			if err == nil {
				if n >= 500 && n <= 599 {
					return statusClass5xx
				}
				return statusClassNon5xx
			}
		}
	case *ast.Ident:
		if known5xxStatusNames[v.Name] {
			return statusClass5xx
		}
		if knownNon5xxStatusNames[v.Name] {
			return statusClassNon5xx
		}
	case *ast.SelectorExpr:
		if pkg, ok := v.X.(*ast.Ident); ok && pkg.Name == "http" {
			if known5xxStatusNames[v.Sel.Name] {
				return statusClass5xx
			}
			if knownNon5xxStatusNames[v.Sel.Name] {
				return statusClassNon5xx
			}
		}
	}
	return statusClassUnknown
}

func exprContainsDotErrorCall(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Error" {
			found = true
			return false
		}
		return true
	})
	return found
}

func exprContainsFmtFormatCall(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "fmt" {
				if sel.Sel.Name == "Sprintf" || sel.Sel.Name == "Errorf" || sel.Sel.Name == "Sprint" {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func checkRespondBypassInFile(fset *token.FileSet, file *ast.File, filename string) []string {
	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		// 1. Disallow http.Error(..., 5xx) or http.Error with dynamic status in server production code.
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "http" && sel.Sel.Name == "Error" && len(call.Args) == 3 {
				sc := classifyHTTPStatusExpr(call.Args[2])
				if sc == statusClass5xx || sc == statusClassUnknown {
					pos := fset.Position(call.Pos())
					violations = append(violations, fmt.Sprintf("%s:%d: http.Error bypasses writeErr for 5xx/dynamic status", filename, pos.Line))
				}
			}
		}

		// 2. Disallow writeJSON(w, 5xx/dynamic, body) outputting raw err.Error() or fmt-formatted error strings.
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "writeJSON" && len(call.Args) == 3 {
			sc := classifyHTTPStatusExpr(call.Args[1])
			body := call.Args[2]
			hasDotError := exprContainsDotErrorCall(body)
			hasFmt := exprContainsFmtFormatCall(body)
			if sc == statusClass5xx && (hasDotError || hasFmt) {
				pos := fset.Position(call.Pos())
				violations = append(violations, fmt.Sprintf("%s:%d: writeJSON(5xx) must route error payloads through writeErr/writeErrWithFields instead of raw err.Error()/fmt formatting", filename, pos.Line))
			} else if sc == statusClassUnknown && hasDotError {
				pos := fset.Position(call.Pos())
				violations = append(violations, fmt.Sprintf("%s:%d: writeJSON(dynamic status) must not emit raw err.Error(); use writeErr/writeErrWithFields", filename, pos.Line))
			}
		}
		return true
	})
	return violations
}

// TestRespondErrorExitGuard enforces that production code in internal/server
// does not bypass writeErr / writeErrWithFields when emitting 5xx error responses,
// ensuring 499/504 status mapping and 5xx sensitive-detail redaction stay universal.
func TestRespondErrorExitGuard(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	fset := token.NewFileSet()
	var violations []string
	parsedCount := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "respond.go" {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		parsedCount++
		violations = append(violations, checkRespondBypassInFile(fset, file, name)...)
	}
	if parsedCount == 0 {
		t.Fatal("expected to inspect at least one production .go file in internal/server")
	}
	if len(violations) > 0 {
		t.Fatalf("respond.go error-exit guard violations:\n%s", strings.Join(violations, "\n"))
	}
}

func TestRespondErrorExitGuardSelfCheck(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		src       string
		wantCount int
	}{
		{
			name: "blocks http.Error 500",
			src: `package server
import "net/http"
func f(w http.ResponseWriter, err error) {
	http.Error(w, err.Error(), http.StatusInternalServerError)
}`,
			wantCount: 1,
		},
		{
			name: "blocks http.Error 502 literal",
			src: `package server
import "net/http"
func f(w http.ResponseWriter) {
	http.Error(w, "bad gateway", 502)
}`,
			wantCount: 1,
		},
		{
			name: "blocks writeJSON 500 with err.Error()",
			src: `package server
import "net/http"
func f(w http.ResponseWriter, err error) {
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
}`,
			wantCount: 1,
		},
		{
			name: "blocks writeJSON 500 with fmt.Sprintf",
			src: `package server
import (
	"fmt"
	"net/http"
)
func f(w http.ResponseWriter, err error) {
	writeJSON(w, 500, map[string]string{"error": fmt.Sprintf("fail: %v", err)})
}`,
			wantCount: 1,
		},
		{
			name: "blocks writeJSON dynamic status with err.Error()",
			src: `package server
import "net/http"
func f(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}`,
			wantCount: 1,
		},
		{
			name: "allows writeErr, writeErrWithFields, static 500, and 400 writeJSON",
			src: `package server
import "net/http"
func f(w http.ResponseWriter, err error) {
	writeErr(w, http.StatusInternalServerError, err)
	writeErrWithFields(w, http.StatusInternalServerError, err, map[string]any{"code": "x"})
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}`,
			wantCount: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "sample.go", tc.src, 0)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			got := checkRespondBypassInFile(fset, file, "sample.go")
			if len(got) != tc.wantCount {
				t.Fatalf("got %d violations (%v), want %d", len(got), got, tc.wantCount)
			}
		})
	}
}
