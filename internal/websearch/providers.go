package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Search executes a web search across enabled backends in priority order:
//  1. Codex subscription search (keyless, zero model tokens, uses ~/.codex/auth.json)
//  2. User-configured optional search APIs (SearXNG / Tavily / Brave / Exa / Jina)
//  3. Context.dev keyless search fallback
//  4. You.com keyless search fallback
func (s *Service) Search(ctx context.Context, req SearchRequest) (SearchResponse, error) {
	req.Query = strings.TrimSpace(req.Query)
	if req.Query == "" {
		return SearchResponse{}, errors.New("query is required")
	}
	cfg := s.Config()
	count := req.Count
	if count <= 0 {
		count = cfg.DefaultCount
	}
	if count > MaxCount {
		count = MaxCount
	}

	start := time.Now()
	var errs []string

	// 1. Codex subscription search
	if cfg.CodexEnabled {
		if ok, _ := s.probeCodexAuth(); ok {
			res, err := s.searchCodex(ctx, req, count)
			if err == nil && len(res) > 0 {
				return SearchResponse{
					Query:     req.Query,
					Source:    "Codex 订阅搜索",
					ElapsedMs: time.Since(start).Milliseconds(),
					Results:   res,
				}, nil
			}
			if err != nil {
				errs = append(errs, "Codex: "+err.Error())
			}
		}
	}

	// Build scoped query string for backends without structured domain filters
	scopedQuery := applyDomainQuery(req.Query, req.AllowedDomains, req.BlockedDomains)

	// 2. User-configured APIs (SearXNG, Tavily, Brave, Exa, Jina)
	for _, apiCfg := range cfg.APIs {
		if apiCfg.Off {
			continue
		}
		if apiCfg.Vendor != "searxng" && apiCfg.Key == "" {
			continue
		}
		if apiCfg.Vendor == "searxng" && apiCfg.URL == "" {
			continue
		}
		res, err := s.searchCustomAPI(ctx, apiCfg, scopedQuery, count)
		if err == nil && len(res) > 0 {
			return SearchResponse{
				Query:     req.Query,
				Source:    vendorLabel(apiCfg.Vendor),
				ElapsedMs: time.Since(start).Milliseconds(),
				Results:   res,
			}, nil
		}
		if err != nil {
			errs = append(errs, vendorLabel(apiCfg.Vendor)+": "+err.Error())
		}
	}

	// 3. Context.dev keyless fallback
	if cfg.ContextDevEnabled {
		res, err := s.searchContextDev(ctx, scopedQuery, count)
		if err == nil && len(res) > 0 {
			return SearchResponse{
				Query:     req.Query,
				Source:    "Context.dev (免 Key)",
				ElapsedMs: time.Since(start).Milliseconds(),
				Results:   res,
			}, nil
		}
		if err != nil {
			errs = append(errs, "Context.dev: "+err.Error())
		}
	}

	// 4. You.com keyless fallback
	if cfg.YouFreeEnabled {
		res, err := s.searchYouFree(ctx, scopedQuery, count)
		if err == nil && len(res) > 0 {
			return SearchResponse{
				Query:     req.Query,
				Source:    "You.com (免 Key)",
				ElapsedMs: time.Since(start).Milliseconds(),
				Results:   res,
			}, nil
		}
		if err != nil {
			errs = append(errs, "You.com: "+err.Error())
		}
	}

	if len(errs) == 0 {
		return SearchResponse{}, errors.New("no web search backend is enabled")
	}
	return SearchResponse{}, fmt.Errorf("all web search backends failed: %s", strings.Join(errs, "; "))
}

func applyDomainQuery(query string, allowed, blocked []string) string {
	out := query
	for _, d := range allowed {
		d = strings.TrimSpace(d)
		if d != "" {
			out += " site:" + d
		}
	}
	for _, d := range blocked {
		d = strings.TrimSpace(d)
		if d != "" {
			out += " -site:" + d
		}
	}
	return out
}

func (s *Service) searchContextDev(ctx context.Context, query string, count int) ([]SearchResult, error) {
	payload, _ := json.Marshal(map[string]any{
		"query":      clipRunes(query, 480),
		"numResults": count,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.contextURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Clowder-AI/2.0")

	resp, err := s.doContext(ctx, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, clipRunes(strings.TrimSpace(string(body)), 160))
	}
	var out struct {
		Results []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			Description string `json:"description"`
			Snippet     string `json:"snippet"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	var results []SearchResult
	for _, item := range out.Results {
		if item.URL == "" {
			continue
		}
		snip := item.Description
		if snip == "" {
			snip = item.Snippet
		}
		results = append(results, SearchResult{
			Title:   cleanPlain(item.Title),
			URL:     item.URL,
			Snippet: clipRunes(cleanPlain(snip), maxSnippetRunes),
		})
		if len(results) >= count {
			break
		}
	}
	return results, nil
}

func (s *Service) searchYouFree(ctx context.Context, query string, count int) ([]SearchResult, error) {
	u, err := url.Parse(s.youFreeURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("query", query)
	q.Set("count", fmt.Sprint(count))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Clowder-AI/2.0")

	resp, err := s.doContext(ctx, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, clipRunes(strings.TrimSpace(string(body)), 160))
	}
	var out struct {
		Results struct {
			Web []struct {
				Title       string   `json:"title"`
				URL         string   `json:"url"`
				Description string   `json:"description"`
				Snippets    []string `json:"snippets"`
			} `json:"web"`
		} `json:"results"`
		Hits []struct {
			Title       string   `json:"title"`
			URL         string   `json:"url"`
			Description string   `json:"description"`
			Snippets    []string `json:"snippets"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	var results []SearchResult
	for _, h := range out.Results.Web {
		if h.URL == "" {
			continue
		}
		snip := h.Description
		if len(h.Snippets) > 0 {
			snip = strings.Join(h.Snippets, " ")
		}
		results = append(results, SearchResult{
			Title:   cleanPlain(h.Title),
			URL:     h.URL,
			Snippet: clipRunes(cleanPlain(snip), maxSnippetRunes),
		})
		if len(results) >= count {
			return results, nil
		}
	}
	for _, h := range out.Hits {
		if h.URL == "" {
			continue
		}
		snip := h.Description
		if len(h.Snippets) > 0 {
			snip = strings.Join(h.Snippets, " ")
		}
		results = append(results, SearchResult{
			Title:   cleanPlain(h.Title),
			URL:     h.URL,
			Snippet: clipRunes(cleanPlain(snip), maxSnippetRunes),
		})
		if len(results) >= count {
			break
		}
	}
	return results, nil
}

func (s *Service) searchCustomAPI(ctx context.Context, a SearchAPI, query string, count int) ([]SearchResult, error) {
	switch a.Vendor {
	case "searxng":
		base := strings.TrimRight(a.URL, "/")
		endpoint := base
		if !strings.HasSuffix(endpoint, "/search") {
			endpoint += "/search"
		}
		u, err := url.Parse(endpoint)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("q", query)
		q.Set("format", "json")
		u.RawQuery = q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if a.Key != "" {
			req.Header.Set("Authorization", "Bearer "+a.Key)
		}
		body, err := s.execJSON(ctx, req)
		if err != nil {
			return nil, err
		}
		var out struct {
			Results []struct {
				Title   string `json:"title"`
				URL     string `json:"url"`
				Content string `json:"content"`
			} `json:"results"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		var res []SearchResult
		for _, item := range out.Results {
			if item.URL == "" {
				continue
			}
			res = append(res, SearchResult{Title: cleanPlain(item.Title), URL: item.URL, Snippet: clipRunes(cleanPlain(item.Content), maxSnippetRunes)})
			if len(res) >= count {
				break
			}
		}
		return res, nil

	case "tavily":
		endpoint := strings.TrimRight(a.URL, "/")
		if endpoint == "" {
			endpoint = "https://api.tavily.com/search"
		} else if !strings.HasSuffix(endpoint, "/search") {
			endpoint += "/search"
		}
		payload, _ := json.Marshal(map[string]any{"query": query, "max_results": count})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+a.Key)
		body, err := s.execJSON(ctx, req)
		if err != nil {
			return nil, err
		}
		var out struct {
			Results []struct {
				Title   string `json:"title"`
				URL     string `json:"url"`
				Content string `json:"content"`
			} `json:"results"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		var res []SearchResult
		for _, item := range out.Results {
			if item.URL == "" {
				continue
			}
			res = append(res, SearchResult{Title: cleanPlain(item.Title), URL: item.URL, Snippet: clipRunes(cleanPlain(item.Content), maxSnippetRunes)})
			if len(res) >= count {
				break
			}
		}
		return res, nil

	case "brave":
		endpoint := strings.TrimRight(a.URL, "/")
		if endpoint == "" {
			endpoint = "https://api.search.brave.com/res/v1/web/search"
		}
		u, err := url.Parse(endpoint)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("q", query)
		q.Set("count", fmt.Sprint(count))
		u.RawQuery = q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Subscription-Token", a.Key)
		body, err := s.execJSON(ctx, req)
		if err != nil {
			return nil, err
		}
		var out struct {
			Web struct {
				Results []struct {
					Title       string `json:"title"`
					URL         string `json:"url"`
					Description string `json:"description"`
				} `json:"results"`
			} `json:"web"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		var res []SearchResult
		for _, item := range out.Web.Results {
			if item.URL == "" {
				continue
			}
			res = append(res, SearchResult{Title: cleanPlain(item.Title), URL: item.URL, Snippet: clipRunes(cleanPlain(item.Description), maxSnippetRunes)})
			if len(res) >= count {
				break
			}
		}
		return res, nil

	case "exa":
		endpoint := strings.TrimRight(a.URL, "/")
		if endpoint == "" {
			endpoint = "https://api.exa.ai/search"
		}
		payload, _ := json.Marshal(map[string]any{"query": query, "numResults": count, "contents": map[string]any{"text": map[string]any{"maxCharacters": 800}}})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-api-key", a.Key)
		body, err := s.execJSON(ctx, req)
		if err != nil {
			return nil, err
		}
		var out struct {
			Results []struct {
				Title string `json:"title"`
				URL   string `json:"url"`
				Text  string `json:"text"`
			} `json:"results"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		var res []SearchResult
		for _, item := range out.Results {
			if item.URL == "" {
				continue
			}
			res = append(res, SearchResult{Title: cleanPlain(item.Title), URL: item.URL, Snippet: clipRunes(cleanPlain(item.Text), maxSnippetRunes)})
			if len(res) >= count {
				break
			}
		}
		return res, nil

	case "jina":
		endpoint := strings.TrimRight(a.URL, "/")
		if endpoint == "" {
			endpoint = "https://s.jina.ai/"
		}
		payload, _ := json.Marshal(map[string]any{"q": query, "num": count})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Respond-With", "no-content")
		req.Header.Set("Authorization", "Bearer "+a.Key)
		body, err := s.execJSON(ctx, req)
		if err != nil {
			return nil, err
		}
		var out struct {
			Data []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		var res []SearchResult
		for _, item := range out.Data {
			if item.URL == "" {
				continue
			}
			res = append(res, SearchResult{Title: cleanPlain(item.Title), URL: item.URL, Snippet: clipRunes(cleanPlain(item.Description), maxSnippetRunes)})
			if len(res) >= count {
				break
			}
		}
		return res, nil

	default:
		return nil, fmt.Errorf("unsupported search vendor %q", a.Vendor)
	}
}

func (s *Service) execJSON(ctx context.Context, req *http.Request) ([]byte, error) {
	req.Header.Set("User-Agent", "Clowder-AI/2.0")
	resp, err := s.doContext(ctx, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, clipRunes(strings.TrimSpace(string(body)), 160))
	}
	return body, nil
}

func cleanPlain(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func clipRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}
