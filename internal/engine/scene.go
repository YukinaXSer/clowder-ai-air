package engine

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

type FileDiff struct {
	Project string `json:"project"`
	Path    string `json:"path"`
	Status  string `json:"status"` // modified | added | deleted | untracked
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Snippet string `json:"snippet"`
}

type SceneSnapshot struct {
	TopicID   string                `json:"topicId"`
	Diffs     []FileDiff            `json:"diffs"`
	Checklist []store.ChecklistItem `json:"checklist"`
}

const (
	maxFilesPerProject = 15
	maxSnippetLines    = 24
)

// InspectProjectsDiffs reads live read-only git status & bounded diff snippets across attached projects.
func InspectProjectsDiffs(ctx context.Context, projects []store.Project) []FileDiff {
	diffs := []FileDiff{}
	for _, p := range projects {
		if strings.TrimSpace(p.Path) == "" {
			continue
		}
		pDiffs := inspectSingleRepo(ctx, p)
		diffs = append(diffs, pDiffs...)
	}
	return diffs
}

func inspectSingleRepo(ctx context.Context, p store.Project) []FileDiff {
	rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	// Check if directory is inside a git repo.
	if err := exec.CommandContext(rctx, "git", "-C", p.Path, "rev-parse", "--is-inside-work-tree").Run(); err != nil {
		return nil
	}

	statusOut, err := exec.CommandContext(rctx, "git", "-C", p.Path, "status", "--porcelain").Output()
	if err != nil {
		return nil
	}

	// Collect numstat from HEAD (covers staged + unstaged tracked changes).
	stats := map[string][2]int{}
	if numOut, err := exec.CommandContext(rctx, "git", "-C", p.Path, "diff", "HEAD", "--numstat").Output(); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(numOut)), "\n") {
			parts := strings.Split(line, "\t")
			if len(parts) < 3 {
				continue
			}
			a, _ := strconv.Atoi(parts[0])
			r, _ := strconv.Atoi(parts[1])
			stats[parts[2]] = [2]int{a, r}
		}
	}

	var out []FileDiff
	for _, rawLine := range strings.Split(strings.TrimRight(string(statusOut), "\n"), "\n") {
		if len(rawLine) < 4 {
			continue
		}
		code := strings.TrimSpace(rawLine[:2])
		relPath := strings.TrimSpace(rawLine[3:])
		if idx := strings.Index(relPath, " -> "); idx >= 0 {
			relPath = relPath[idx+4:]
		}
		relPath = strings.Trim(relPath, `"`)
		if relPath == "" {
			continue
		}

		st := "modified"
		switch {
		case code == "??":
			st = "untracked"
		case strings.Contains(code, "A"):
			st = "added"
		case strings.Contains(code, "D"):
			st = "deleted"
		}

		num := stats[relPath]
		snippet := ""
		if st == "untracked" {
			snippet = "+ (新文件，尚未 git add)"
		} else {
			if diffOut, err := exec.CommandContext(rctx, "git", "-C", p.Path, "diff", "HEAD", "--unified=1", "--", relPath).Output(); err == nil {
				snippet = extractDiffSnippet(diffOut)
			}
		}

		out = append(out, FileDiff{
			Project: p.Name,
			Path:    filepath.ToSlash(relPath),
			Status:  st,
			Added:   num[0],
			Removed: num[1],
			Snippet: snippet,
		})
		if len(out) >= maxFilesPerProject {
			break
		}
	}
	return out
}

func extractDiffSnippet(raw []byte) string {
	lines := bytes.Split(raw, []byte("\n"))
	kept := make([]string, 0, maxSnippetLines)
	inHunk := false
	for _, l := range lines {
		s := string(l)
		if strings.HasPrefix(s, "@@") {
			inHunk = true
			continue
		}
		if !inHunk {
			continue
		}
		if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") || strings.HasPrefix(s, " ") {
			kept = append(kept, s)
			if len(kept) >= maxSnippetLines {
				kept = append(kept, "... (更多改动已省略)")
				break
			}
		}
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}
