package procutil

import "testing"

func TestPathHelpersCrossPlatform(t *testing.T) {
	if !samePathForOS(`C:\Users\CPCli\repo`, `c:/users/cpcli/repo/`, "windows") {
		t.Fatal("expected Windows paths with different drive/letter case and slashes to match")
	}
	if samePathForOS(`/Users/Alice/repo`, `/Users/alice/repo`, "darwin") {
		t.Fatal("expected darwin paths to remain case-sensitive")
	}

	if !hasPathPrefixForOS(`c:\users\cpcli\repo\sub\file.go`, `C:\Users\CPCli\repo`, "windows") {
		t.Fatal("expected Windows subpath with lowercase drive to match root prefix")
	}
	if hasPathPrefixForOS(`C:\Users\CPCli\repo2`, `C:\Users\CPCli\repo`, "windows") {
		t.Fatal("expected sibling directory not to match root prefix")
	}
	if !hasPathPrefixForOS(`C:\foo`, `C:\`, "windows") {
		t.Fatal("expected Windows drive root prefix to match child")
	}
	if !hasPathPrefixForOS(`/tmp/repo/a`, `/tmp/repo`, "linux") {
		t.Fatal("expected linux subpath to match root prefix")
	}
	if hasPathPrefixForOS(`/tmp/repo2`, `/tmp/repo`, "linux") {
		t.Fatal("expected linux sibling directory not to match root prefix")
	}
}
