package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/liu-zhengdong/clowder-ai/internal/browser"
	"github.com/liu-zhengdong/clowder-ai/internal/library"
)

const browserConfigSettingKey = "clowder_browser_config"

// SetBrowserEnv configures the local server URL and executable path used when
// installing the Chrome extension and registering the clowder-browser MCP server.
func (s *Server) SetBrowserEnv(serverURL, binPath string) {
	s.browserURL = strings.TrimRight(strings.TrimSpace(serverURL), "/")
	s.browserBin = strings.TrimSpace(binPath)
	if s.browserURL != "" {
		browser.Refresh(s.browserURL)
	}
}

func (s *Server) browserServerURL() string {
	if s.browserURL != "" {
		return s.browserURL
	}
	return "http://127.0.0.1:3030"
}

func (s *Server) browserBinPath() string {
	if s.browserBin != "" {
		return s.browserBin
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		return exe
	}
	return "clowder"
}

func (s *Server) loadBrowserConfig() {
	if s.store == nil || s.browser == nil {
		return
	}
	raw, err := s.store.GetSetting(context.Background(), browserConfigSettingKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return
	}
	var cfg browser.Config
	if json.Unmarshal([]byte(raw), &cfg) == nil {
		s.browser.SetConfig(cfg)
	}
}

func (s *Server) handleBrowserWS(w http.ResponseWriter, r *http.Request) {
	s.browser.ServeWS(w, r)
}

func (s *Server) handleBrowserMCP(w http.ResponseWriter, r *http.Request) {
	s.browser.ServeMCP(w, r)
}

func (s *Server) handleBrowserCloseSession(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSpace(r.PathValue("id"))
	closed := s.browser.CloseSession(r.Context(), sid)
	writeJSON(w, http.StatusOK, map[string]any{"closed": closed})
}

func (s *Server) handleBrowserStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.browserStatusPayload())
}

func (s *Server) browserStatusPayload() map[string]any {
	st := s.browser.Status()
	return map[string]any{
		"connected":        st.Connected,
		"browsers":         st.Browsers,
		"managedCount":     st.ManagedCount,
		"activeSessions":   st.ActiveSessions,
		"extensionId":      st.ExtensionID,
		"extensionVersion": st.ExtensionVersion,
		"extensionDir":     st.ExtensionDir,
		"extensionWritten": st.ExtensionWritten,
		"config":           st.Config,
		"binPath":          s.browserBinPath(),
		"serverUrl":        s.browserServerURL(),
	}
}

func (s *Server) handleBrowserInstall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Dir string `json:"dir"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	dir := strings.TrimSpace(body.Dir)
	if dir == "" {
		dir = browser.DefaultDir()
	}
	if err := browser.Write(dir, s.browserServerURL()); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, s.browserStatusPayload())
}

func (s *Server) handleBrowserClean(w http.ResponseWriter, r *http.Request) {
	closed := s.browser.CleanAll(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"closed": closed,
		"status": s.browserStatusPayload(),
	})
}

func (s *Server) handleBrowserConfig(w http.ResponseWriter, r *http.Request) {
	var cfg browser.Config
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	applied := s.browser.SetConfig(cfg)
	if s.store != nil {
		if b, err := json.Marshal(applied); err == nil {
			_ = s.store.SetSetting(r.Context(), browserConfigSettingKey, string(b))
		}
	}
	writeJSON(w, http.StatusOK, s.browserStatusPayload())
}

// handleBrowserEnableMCP registers or updates the built-in `clowder-browser`
// stdio MCP server in the Library and syncs it to installed MCP-capable agents.
func (s *Server) handleBrowserEnableMCP(w http.ResponseWriter, r *http.Request) {
	mgr := s.libMgr()
	view, err := mgr.View()
	if err != nil {
		writeLibError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var agents []string
	for _, srv := range view.MCP {
		if srv.Name == "clowder-browser" {
			agents = srv.Agents
			break
		}
	}
	if len(agents) == 0 {
		for _, t := range view.Targets {
			if t.CanMCP {
				agents = append(agents, t.ID)
			}
		}
	}

	res, err := mgr.UpsertMCP(library.MCPServer{
		Name:      "clowder-browser",
		Transport: "stdio",
		Command:   s.browserBinPath(),
		Args:      []string{"mcp", "browser"},
		Agents:    agents,
		Local:     true,
		Disabled:  false,
		Note:      "猫咖原生 Chrome 浏览器工具（复用本机登录态 + 空闲与退出自动回收标签页）",
	})
	if err != nil {
		writeLibError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updatedView, err := mgr.View()
	if err != nil {
		writeLibError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updatedView.Problems = res.Problems
	writeJSON(w, http.StatusOK, map[string]any{
		"sync":   res,
		"view":   updatedView,
		"status": s.browserStatusPayload(),
	})
}
