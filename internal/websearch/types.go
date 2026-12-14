package websearch

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultCount = 5
	MaxCount     = 20

	defaultSearchTimeout = 25 * time.Second
	defaultFetchTimeout  = 25 * time.Second
	defaultFetchChars    = 20000
	maxFetchChars        = 100000
	maxFetchBodyBytes    = 5 << 20
	maxSnippetRunes      = 1200
)

// SearchAPI represents an optional user-configured search API backend
// (SearXNG URL or Tavily / Brave / Exa / Jina API key).
type SearchAPI struct {
	Vendor string `json:"vendor"` // searxng | tavily | brave | exa | jina
	Key    string `json:"key,omitempty"`
	URL    string `json:"url,omitempty"`
	Off    bool   `json:"off,omitempty"`
}

// Config holds persisted settings for Clowder Web Search.
type Config struct {
	DefaultCount      int         `json:"defaultCount"`
	CodexEnabled      bool        `json:"codexEnabled"`
	ContextDevEnabled bool        `json:"contextDevEnabled"`
	YouFreeEnabled    bool        `json:"youFreeEnabled"`
	APIs              []SearchAPI `json:"apis"`
}

// DefaultConfig enables keyless backends out of the box (Codex subscription search
// first when signed in, then Context.dev and You.com keyless fallbacks).
func DefaultConfig() Config {
	return Config{
		DefaultCount:      DefaultCount,
		CodexEnabled:      true,
		ContextDevEnabled: true,
		YouFreeEnabled:    true,
		APIs:              []SearchAPI{},
	}
}

// Normalize ensures sane bounds and non-nil slices for JSON serialization.
func (c Config) Normalize() Config {
	if c.DefaultCount <= 0 {
		c.DefaultCount = DefaultCount
	}
	if c.DefaultCount > MaxCount {
		c.DefaultCount = MaxCount
	}
	apis := make([]SearchAPI, 0, len(c.APIs))
	for _, a := range c.APIs {
		v := strings.ToLower(strings.TrimSpace(a.Vendor))
		if v == "" {
			continue
		}
		apis = append(apis, SearchAPI{
			Vendor: v,
			Key:    strings.TrimSpace(a.Key),
			URL:    strings.TrimSpace(a.URL),
			Off:    a.Off,
		})
	}
	c.APIs = apis
	return c
}

// SearchRequest is the normalized input to web_search.
type SearchRequest struct {
	Query          string   `json:"query"`
	Count          int      `json:"count,omitempty"`
	RecencyDays    int      `json:"recency_days,omitempty"`
	AllowedDomains []string `json:"allowed_domains,omitempty"`
	BlockedDomains []string `json:"blocked_domains,omitempty"`
}

// SearchResult is a single hit returned by any search backend.
type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

// SearchResponse summarizes one completed search call.
type SearchResponse struct {
	Query     string         `json:"query"`
	Source    string         `json:"source"`
	ElapsedMs int64          `json:"elapsedMs"`
	Results   []SearchResult `json:"results"`
}

// FetchRequest is the input to web_fetch.
type FetchRequest struct {
	URL      string `json:"url"`
	MaxChars int    `json:"max_chars,omitempty"`
	Offset   int    `json:"offset,omitempty"`
}

// FetchResponse is the extracted text/Markdown result of web_fetch.
type FetchResponse struct {
	URL         string `json:"url"`
	ContentType string `json:"contentType"`
	Text        string `json:"text"`
	Offset      int    `json:"offset"`
	TotalChars  int    `json:"totalChars"`
	NextOffset  int    `json:"nextOffset,omitempty"`
}

// StatusSnapshot reports live keyless detection and current config for Web UI / CLI.
type StatusSnapshot struct {
	Ready         bool     `json:"ready"`
	ActiveBackend string   `json:"activeBackend"`
	Backends      []string `json:"backends"`
	CodexDetected bool     `json:"codexDetected"`
	CodexAccount  string   `json:"codexAccount,omitempty"`
	Config        Config   `json:"config"`
}

// Service owns web_search and web_fetch execution and configuration.
type Service struct {
	mu           sync.Mutex
	cfg          Config
	httpClient   *http.Client
	codexHomeFn  func() string
	codexBaseURL string
	contextURL   string
	youFreeURL   string

	// allowPrivateFetch is only set in unit tests targeting httptest servers on loopback.
	allowPrivateFetch bool
}

// NewService constructs a Service with default keyless search backends enabled.
func NewService() *Service {
	return &Service{
		cfg: DefaultConfig(),
		httpClient: &http.Client{
			Timeout: defaultSearchTimeout,
		},
		codexHomeFn:  defaultCodexHome,
		codexBaseURL: "https://chatgpt.com/backend-api/codex",
		contextURL:   "https://api.context.dev/v1/web/search",
		youFreeURL:   "https://api.you.com/v1/agents/search",
	}
}

func defaultCodexHome() string {
	if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func (s *Service) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Normalize()
}

func (s *Service) SetConfig(cfg Config) Config {
	norm := cfg.Normalize()
	s.mu.Lock()
	s.cfg = norm
	s.mu.Unlock()
	return norm
}

func (s *Service) Status() StatusSnapshot {
	cfg := s.Config()
	codexOK, codexAcct := s.probeCodexAuth()

	backends := make([]string, 0, 6)
	if cfg.CodexEnabled && codexOK {
		backends = append(backends, "Codex 订阅搜索")
	}
	for _, a := range cfg.APIs {
		if a.Off {
			continue
		}
		if a.Vendor == "searxng" && a.URL != "" {
			backends = append(backends, "SearXNG")
		} else if a.Key != "" {
			backends = append(backends, vendorLabel(a.Vendor))
		}
	}
	if cfg.ContextDevEnabled {
		backends = append(backends, "Context.dev")
	}
	if cfg.YouFreeEnabled {
		backends = append(backends, "You.com")
	}

	active := ""
	if len(backends) > 0 {
		active = backends[0]
	}

	return StatusSnapshot{
		Ready:         len(backends) > 0,
		ActiveBackend: active,
		Backends:      backends,
		CodexDetected: codexOK,
		CodexAccount:  codexAcct,
		Config:        cfg,
	}
}

func vendorLabel(v string) string {
	switch v {
	case "tavily":
		return "Tavily"
	case "brave":
		return "Brave Search"
	case "exa":
		return "Exa"
	case "jina":
		return "Jina"
	case "searxng":
		return "SearXNG"
	default:
		return v
	}
}

func (s *Service) client() *http.Client {
	if s.httpClient != nil {
		return s.httpClient
	}
	return &http.Client{Timeout: defaultSearchTimeout}
}

func (s *Service) doContext(ctx context.Context, req *http.Request) (*http.Response, error) {
	return s.client().Do(req.WithContext(ctx))
}
