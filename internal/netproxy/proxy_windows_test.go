//go:build windows

package netproxy

import (
	"net/url"
	"testing"
)

func TestDetectSystemProxyWindowsDoesNotPanic(t *testing.T) {
	u, _ := url.Parse("https://api.github.com/repos/liu-zhengdong/clowder-ai/releases/latest")
	got, err := DetectSystemProxy(u)
	if err != nil {
		t.Fatalf("DetectSystemProxy returned unexpected error: %v", err)
	}
	t.Logf("Windows detected system proxy for github: %v", got)
}
