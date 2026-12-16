package netproxy

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestParseWindowsProxyString(t *testing.T) {
	githubURL, _ := url.Parse("https://api.github.com/repos/liu-zhengdong/clowder-ai/releases/latest")
	corpURL, _ := url.Parse("http://notes.corp.internal:3000/")
	intranetURL, _ := url.Parse("http://intranet:3000/")

	// Simple host:port (Clash / Mihomo / v2rayN style)
	p, err := ParseWindowsProxyString("127.0.0.1:7890", "", githubURL)
	if err != nil || p == nil || p.String() != "http://127.0.0.1:7890" {
		t.Fatalf("simple proxy: got %v, err=%v", p, err)
	}

	// Per-scheme map
	p, err = ParseWindowsProxyString("http=127.0.0.1:7890;https=127.0.0.1:7891;socks=127.0.0.1:10808", "", githubURL)
	if err != nil || p == nil || p.String() != "http://127.0.0.1:7891" {
		t.Fatalf("per-scheme https proxy: got %v, err=%v", p, err)
	}

	// SOCKS fallback
	p, err = ParseWindowsProxyString("socks=127.0.0.1:10808", "", githubURL)
	if err != nil || p == nil || p.String() != "socks5://127.0.0.1:10808" {
		t.Fatalf("socks proxy: got %v, err=%v", p, err)
	}

	// PAC / WinHTTP style
	p, err = ParseWindowsProxyString("PROXY 127.0.0.1:7897; DIRECT", "", githubURL)
	if err != nil || p == nil || p.String() != "http://127.0.0.1:7897" {
		t.Fatalf("PAC proxy: got %v, err=%v", p, err)
	}
	p, err = ParseWindowsProxyString("DIRECT", "", githubURL)
	if err != nil || p != nil {
		t.Fatalf("DIRECT should return nil proxy, got %v, err=%v", p, err)
	}

	// Bypass rules: *.corp.internal and <local>
	p, err = ParseWindowsProxyString("127.0.0.1:7890", "*.corp.internal;<local>", corpURL)
	if err != nil || p != nil {
		t.Fatalf("bypass wildcard should return nil, got %v, err=%v", p, err)
	}
	p, err = ParseWindowsProxyString("127.0.0.1:7890", "*.corp.internal;<local>", intranetURL)
	if err != nil || p != nil {
		t.Fatalf("bypass <local> should return nil, got %v, err=%v", p, err)
	}
	p, err = ParseWindowsProxyString("127.0.0.1:7890", "*.corp.internal;<local>", githubURL)
	if err != nil || p == nil || p.String() != "http://127.0.0.1:7890" {
		t.Fatalf("non-bypassed github should use proxy, got %v, err=%v", p, err)
	}
}

func TestParseMacScutilProxy(t *testing.T) {
	sample := `<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
    1 : 169.254/16
    2 : *.corp.internal
  }
  HTTPEnable : 1
  HTTPPort : 7890
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7891
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 1
  SOCKSPort : 7892
  SOCKSProxy : 127.0.0.1
}`
	gh, _ := url.Parse("https://api.github.com/releases")
	corp, _ := url.Parse("https://git.corp.internal/repo")

	if got := ParseMacScutilProxy(sample, gh); got == nil || got.String() != "http://127.0.0.1:7891" {
		t.Fatalf("expected https proxy 7891, got %v", got)
	}
	if got := ParseMacScutilProxy(sample, corp); got != nil {
		t.Fatalf("expected bypassed corp host to return nil, got %v", got)
	}
}

func TestProxyFuncPriorityAndLoopbackBypass(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("all_proxy", "")

	sysProxy, _ := url.Parse("http://127.0.0.1:7897")
	detector := func(_ *url.URL) (*url.URL, error) {
		return sysProxy, nil
	}

	// 1. Loopback always bypasses even when system proxy is detected.
	localReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:3030/api/v1/health", nil)
	if got, err := proxyFuncWithDetector(localReq, detector); err != nil || got != nil {
		t.Fatalf("loopback should bypass proxy, got %v (err=%v)", got, err)
	}

	// 2. Remote URL falls back to detected system proxy when env is unset.
	ghReq, _ := http.NewRequest(http.MethodGet, "https://api.github.com/repos/liu-zhengdong/clowder-ai/releases/latest", nil)
	if got, err := proxyFuncWithDetector(ghReq, detector); err != nil || got == nil || got.String() != "http://127.0.0.1:7897" {
		t.Fatalf("expected system proxy 7897, got %v (err=%v)", got, err)
	}

	// 3. Explicit HTTPS_PROXY env beats system proxy.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9999")
	if got, err := proxyFuncWithDetector(ghReq, detector); err != nil || got == nil || got.String() != "http://127.0.0.1:9999" {
		t.Fatalf("expected env proxy 9999 to take precedence, got %v (err=%v)", got, err)
	}
}

func TestApplyProxyEnv(t *testing.T) {
	sysProxy, _ := url.Parse("http://127.0.0.1:7897")
	detector := func(_ *url.URL) (*url.URL, error) {
		return sysProxy, nil
	}

	// Populates HTTPS_PROXY / HTTP_PROXY and loopback NO_PROXY when unset.
	out := applyProxyEnvWithDetector([]string{"PATH=/usr/bin"}, "https://github.com", detector)
	if got := getEnvExact(out, "HTTPS_PROXY"); got != "http://127.0.0.1:7897" {
		t.Fatalf("HTTPS_PROXY = %q, want http://127.0.0.1:7897", got)
	}
	if got := getEnvExact(out, "HTTP_PROXY"); got != "http://127.0.0.1:7897" {
		t.Fatalf("HTTP_PROXY = %q, want http://127.0.0.1:7897", got)
	}
	noProxy := getEnvExact(out, "NO_PROXY")
	for _, want := range []string{"localhost", "127.0.0.1", "::1"} {
		if !strings.Contains(noProxy, want) {
			t.Fatalf("NO_PROXY %q missing %q", noProxy, want)
		}
	}

	// Leaves existing explicit proxy env untouched.
	kept := applyProxyEnvWithDetector([]string{"HTTPS_PROXY=http://127.0.0.1:8888"}, "https://github.com", detector)
	if got := getEnvExact(kept, "HTTPS_PROXY"); got != "http://127.0.0.1:8888" {
		t.Fatalf("existing HTTPS_PROXY should be preserved, got %q", got)
	}
}
