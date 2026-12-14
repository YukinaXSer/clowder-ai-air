package engine

import (
	"path/filepath"
	"testing"
)

func TestExtractPathsFromToolInput(t *testing.T) {
	cwd := "/Users/dev/repos/clowder-ai"

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "json file_path",
			raw:  `{"file_path":"/Users/dev/repos/clowder-ai-wt1/web/src/App.tsx"}`,
			want: "/Users/dev/repos/clowder-ai-wt1/web/src/App.tsx",
		},
		{
			name: "shell cd relative sibling",
			raw:  `{"command":"cd ../clowder-ai-browser && go test ./..."}`,
			want: filepath.Clean("/Users/dev/repos/clowder-ai-browser"),
		},
		{
			name: "shell git worktree add with -b",
			raw:  `{"command":"git worktree add -b feat/ui ../clowder-ai-ui v2"}`,
			want: filepath.Clean("/Users/dev/repos/clowder-ai-ui"),
		},
		{
			name: "shell git -C quoted path",
			raw:  `{"command":"git -C \"/Users/dev/repos/clowder-ai-quoted\" status"}`,
			want: "/Users/dev/repos/clowder-ai-quoted",
		},
		{
			name: "plain non-json command",
			raw:  `cd ../clowder-ai-plain && npm run build`,
			want: filepath.Clean("/Users/dev/repos/clowder-ai-plain"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractPathsFromToolInput("Bash", tc.raw, cwd)
			found := false
			for _, p := range got {
				if p == tc.want {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected %q in %v", tc.want, got)
			}
		})
	}
}
