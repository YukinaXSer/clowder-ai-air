package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// DeepSeekRunner invokes DeepSeek's official DSH CLI (`@deepseek-ai/dsh`) over ACP
// (`dsh --profile acp`), automatically discovering either `dsh` on PATH or an
// installed `@deepseek-ai/dsh` entry in the local npm npx cache.
type DeepSeekRunner struct {
	Binary string   // optional override (e.g. in tests)
	Args   []string // optional override (defaults to ["--profile", "acp"])
}

func (r *DeepSeekRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	acp := &ACPRunner{
		ResolveLaunch: func() (string, []string, error) {
			if strings.TrimSpace(r.Binary) != "" {
				args := r.Args
				if len(args) == 0 {
					args = []string{"--profile", "acp"}
				}
				return r.Binary, args, nil
			}
			bin, args, ok := resolveDSHLaunch()
			if !ok {
				return "", nil, fmt.Errorf("CLI \"dsh\" (@deepseek-ai/dsh) not found in PATH or npm cache")
			}
			return bin, args, nil
		},
	}
	return acp.Run(ctx, req)
}

func resolveDSHBinaryPath() (string, bool) {
	bin, args, ok := resolveDSHLaunch()
	if !ok {
		return "", false
	}
	// If resolved via npx cache (`node <entry>`), expose the entry script path as Path.
	if len(args) > 0 && strings.HasSuffix(args[0], ".js") {
		return args[0], true
	}
	return bin, true
}

func resolveDSHLaunch() (string, []string, bool) {
	if p, err := exec.LookPath("dsh"); err == nil {
		return p, []string{"--profile", "acp"}, true
	}
	entry := findCachedDSHEntry(defaultNpmCaches())
	if entry == "" {
		return "", nil, false
	}
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		return "", nil, false
	}
	return nodeBin, []string{entry, "--profile", "acp"}, true
}

func defaultNpmCaches() []string {
	var caches []string
	if envCache := strings.TrimSpace(os.Getenv("npm_config_cache")); envCache != "" {
		caches = append(caches, envCache)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		caches = append(caches, filepath.Join(home, ".npm"))
	}
	return caches
}

func findCachedDSHEntry(caches []string) string {
	type candidate struct {
		path  string
		mtime int64
	}
	var found []candidate
	for _, cache := range caches {
		root := filepath.Join(cache, "_npx")
		dirs, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, dir := range dirs {
			if !dir.IsDir() {
				continue
			}
			pkgDir := filepath.Join(root, dir.Name(), "node_modules", "@deepseek-ai", "dsh")
			raw, err := os.ReadFile(filepath.Join(pkgDir, "package.json"))
			if err != nil {
				continue
			}
			var pkg struct {
				Name string          `json:"name"`
				Bin  json.RawMessage `json:"bin"`
			}
			if json.Unmarshal(raw, &pkg) != nil || pkg.Name != "@deepseek-ai/dsh" {
				continue
			}
			var relBin string
			if json.Unmarshal(pkg.Bin, &relBin) != nil {
				var binMap map[string]string
				if json.Unmarshal(pkg.Bin, &binMap) == nil {
					relBin = binMap["dsh"]
				}
			}
			if strings.TrimSpace(relBin) == "" {
				continue
			}
			entry := filepath.Clean(filepath.Join(pkgDir, relBin))
			if !strings.HasPrefix(entry, filepath.Clean(pkgDir)+string(filepath.Separator)) {
				continue
			}
			info, err := os.Stat(entry)
			if err != nil || info.IsDir() {
				continue
			}
			found = append(found, candidate{path: entry, mtime: info.ModTime().UnixNano()})
		}
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool { return found[i].mtime > found[j].mtime })
	return found[0].path
}

func probeDSHModels(ctx context.Context, binPath string) (probedModelsResult, bool) {
	bin, args, ok := resolveDSHLaunch()
	if !ok {
		// Allow tests passing a fake dsh binary path directly.
		if binPath == "" {
			return probedModelsResult{}, false
		}
		bin = binPath
		args = []string{"--profile", "acp"}
	}
	return probeACPModels(ctx, bin, args)
}
