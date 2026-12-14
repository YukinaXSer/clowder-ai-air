package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type githubRelease struct {
	TagName string        `json:"tag_name"`
	Name    string        `json:"name"`
	HTMLURL string        `json:"html_url"`
	Assets  []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type updateOptions struct {
	Check      bool
	Version    string
	FromSource bool
	SourceDir  string
	Repo       string
	APIBase    string
	DataPath   string
	Force      bool
	NoRestart  bool
	TargetBin  string // optional override for tests
	GOOS       string // optional override for tests
	GOARCH     string // optional override for tests
}

func runUpdateCLI(args []string, defaultDB string, out io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(out)
	checkOnly := fs.Bool("check", false, "Only check whether a newer release is available")
	targetVer := fs.String("version", "", "Install a specific release tag (e.g. v2.0.1)")
	fromSource := fs.Bool("from-source", false, "Build and update from local source repository")
	sourceDir := fs.String("source-dir", "", "Path to local clowder-ai source repository (implies --from-source)")
	repo := fs.String("repo", releaseRepo, "GitHub release repository (owner/name)")
	dataPath := fs.String("data", defaultDB, "SQLite database path")
	force := fs.Bool("force", false, "Force reinstall even if already up to date, and force restart working topics")
	noRestart := fs.Bool("no-restart", false, "Replace binary without restarting running server")
	if err := fs.Parse(args); err != nil {
		return err
	}

	opts := updateOptions{
		Check:      *checkOnly,
		Version:    strings.TrimSpace(*targetVer),
		FromSource: *fromSource || strings.TrimSpace(*sourceDir) != "",
		SourceDir:  strings.TrimSpace(*sourceDir),
		Repo:       strings.TrimSpace(*repo),
		APIBase:    strings.TrimSpace(os.Getenv("CLOWDER_UPDATE_API_BASE")),
		DataPath:   *dataPath,
		Force:      *force,
		NoRestart:  *noRestart,
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
	}
	if opts.Repo == "" {
		opts.Repo = releaseRepo
	}
	if opts.APIBase == "" {
		opts.APIBase = "https://api.github.com"
	}
	return executeUpdate(opts, out)
}

func executeUpdate(opts updateOptions, out io.Writer) error {
	targetBin := opts.TargetBin
	if targetBin == "" {
		exe, err := resolveExecutablePath()
		if err != nil {
			return fmt.Errorf("resolve executable path: %w", err)
		}
		targetBin = exe
	}

	var newVer string
	var err error
	if opts.FromSource {
		newVer, targetBin, err = updateFromSource(opts, targetBin, out)
	} else {
		newVer, err = updateFromGitHubRelease(opts, targetBin, out)
	}
	if err != nil {
		return err
	}
	if newVer == "" {
		// --check or already up to date
		return nil
	}

	if opts.NoRestart {
		fmt.Fprintf(out, "已更新到 %s（已跳过自动重启；可稍后执行 clowder restart 生效）\n", newVer)
		return nil
	}
	return maybeRestartAfterUpdate(targetBin, opts.DataPath, newVer, opts.Force, out)
}

func updateFromGitHubRelease(opts updateOptions, targetBin string, out io.Writer) (string, error) {
	rel, err := fetchGitHubRelease(opts.APIBase, opts.Repo, opts.Version)
	if err != nil {
		return "", err
	}
	tag := strings.TrimSpace(rel.TagName)
	if tag == "" {
		return "", errors.New("release tag_name is empty")
	}

	if !opts.Force && normalizeVersionTag(version) == normalizeVersionTag(tag) {
		fmt.Fprintf(out, "当前已是最新版本 %s\n", tag)
		return "", nil
	}
	if opts.Check {
		fmt.Fprintf(out, "发现新版本：%s（当前：%s）\n发布页：%s\n执行 `clowder update` 即可升级。\n", tag, version, rel.HTMLURL)
		return "", nil
	}

	assetName := releaseAssetName(tag, opts.GOOS, opts.GOARCH)
	var archiveAsset, checksumAsset *githubAsset
	for i := range rel.Assets {
		a := &rel.Assets[i]
		switch a.Name {
		case assetName:
			archiveAsset = a
		case "checksums.txt":
			checksumAsset = a
		}
	}
	if archiveAsset == nil {
		return "", fmt.Errorf("未在 %s 中找到匹配当前平台的安装包 %s", tag, assetName)
	}
	if checksumAsset == nil {
		return "", fmt.Errorf("未在 %s 中找到校验文件 checksums.txt（拒绝无校验安装）", tag)
	}

	tmpDir, err := os.MkdirTemp("", "clowder-update-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	fmt.Fprintf(out, "正在下载 %s (%s/%s)...\n", tag, opts.GOOS, opts.GOARCH)
	archivePath := filepath.Join(tmpDir, assetName)
	checksumsPath := filepath.Join(tmpDir, "checksums.txt")
	if err := downloadURLToFile(checksumAsset.BrowserDownloadURL, checksumsPath); err != nil {
		return "", fmt.Errorf("下载 checksums.txt 失败: %w", err)
	}
	if err := downloadURLToFile(archiveAsset.BrowserDownloadURL, archivePath); err != nil {
		return "", fmt.Errorf("下载 %s 失败: %w", assetName, err)
	}

	csBytes, err := os.ReadFile(checksumsPath)
	if err != nil {
		return "", err
	}
	checksums := parseChecksums(string(csBytes))
	expectedSum, ok := checksums[assetName]
	if !ok {
		return "", fmt.Errorf("checksums.txt 中缺少 %s 的 SHA-256 校验值", assetName)
	}
	if err := verifyFileSHA256(archivePath, expectedSum); err != nil {
		return "", err
	}

	newBinPath := filepath.Join(tmpDir, binaryFilename(opts.GOOS))
	if err := extractBinaryFromArchive(archivePath, newBinPath, binaryFilename(opts.GOOS)); err != nil {
		return "", fmt.Errorf("解压安装包失败: %w", err)
	}

	if err := smokeTestBinary(newBinPath); err != nil {
		return "", fmt.Errorf("新二进制自检失败: %w", err)
	}

	if err := replaceExecutableAtomic(targetBin, newBinPath); err != nil {
		return "", fmt.Errorf("替换可执行文件 %s 失败（若需权限请检查目录写权限）: %w", targetBin, err)
	}
	fmt.Fprintf(out, "已成功更新二进制至 %s（%s）\n", tag, targetBin)
	return tag, nil
}

func updateFromSource(opts updateOptions, targetBin string, out io.Writer) (string, string, error) {
	repoRoot, err := findSourceRepoRoot(opts.SourceDir)
	if err != nil {
		return "", targetBin, err
	}
	if opts.Check {
		gitVer := detectGitVersion(repoRoot)
		fmt.Fprintf(out, "源码仓库：%s\n源码版本：%s（当前二进制：%s）\n", repoRoot, gitVer, version)
		return "", targetBin, nil
	}

	// If invoked via `go run` (temporary build dir), install to <repo>/bin/clowder(.exe) instead.
	if strings.Contains(targetBin, string(filepath.Separator)+"go-build") {
		targetBin = filepath.Join(repoRoot, "bin", binaryFilename(opts.GOOS))
		if err := os.MkdirAll(filepath.Dir(targetBin), 0o755); err != nil {
			return "", targetBin, err
		}
	}

	fmt.Fprintf(out, "正在从源码构建（%s）...\n", repoRoot)
	webDir := filepath.Join(repoRoot, "web")
	if err := runBuildStep(webDir, out, "pnpm", "install", "--frozen-lockfile"); err != nil {
		if err2 := runBuildStep(webDir, out, "pnpm", "install"); err2 != nil {
			return "", targetBin, fmt.Errorf("前端依赖安装失败: %w", err2)
		}
	}
	if err := runBuildStep(webDir, out, "pnpm", "build"); err != nil {
		return "", targetBin, fmt.Errorf("前端构建失败: %w", err)
	}

	webDistDst := filepath.Join(repoRoot, "internal", "server", "webdist")
	if err := syncEmbeddedWebDist(filepath.Join(webDir, "dist"), webDistDst); err != nil {
		return "", targetBin, fmt.Errorf("同步内嵌前端产物失败: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "clowder-src-build-*")
	if err != nil {
		return "", targetBin, err
	}
	defer os.RemoveAll(tmpDir)

	newVer := detectGitVersion(repoRoot)
	gitCommit := detectGitCommit(repoRoot)
	nowUTC := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	ldflags := fmt.Sprintf("-s -w -X main.version=%s -X main.commit=%s -X main.buildDate=%s", newVer, gitCommit, nowUTC)

	newBinPath := filepath.Join(tmpDir, binaryFilename(opts.GOOS))
	if err := runBuildStep(repoRoot, out, "go", "build", "-ldflags", ldflags, "-o", newBinPath, "./cmd/clowder"); err != nil {
		return "", targetBin, fmt.Errorf("Go 二进制编译失败（运行中服务未受影响）: %w", err)
	}
	if err := smokeTestBinary(newBinPath); err != nil {
		return "", targetBin, fmt.Errorf("新二进制自检失败: %w", err)
	}
	if err := replaceExecutableAtomic(targetBin, newBinPath); err != nil {
		return "", targetBin, fmt.Errorf("替换可执行文件 %s 失败: %w", targetBin, err)
	}
	fmt.Fprintf(out, "已从源码更新二进制至 %s（%s）\n", newVer, targetBin)
	return newVer, targetBin, nil
}

func maybeRestartAfterUpdate(newBinPath, dataPath, newVer string, force bool, out io.Writer) error {
	absData, err := filepath.Abs(dataPath)
	if err != nil {
		return err
	}
	st, stateErr := readServerState(absData)
	svc, svcInstalled := detectInstalledOSService()
	svcMatches := svcInstalled && sameCleanPath(svc.DataPath, absData)

	running := stateErr == nil && isProcessAlive(st.PID)
	if !running && !svcMatches {
		fmt.Fprintf(out, "服务当前未运行，随时可执行 `clowder start` 启动 %s。\n", newVer)
		return nil
	}

	addr := defaultListenAddr
	if stateErr == nil && st.Addr != "" {
		addr = st.Addr
	} else if svcMatches && svc.Addr != "" {
		addr = svc.Addr
	}

	if err := checkWorkingGuard(addr, force); err != nil {
		fmt.Fprintf(out, "二进制已更新至 %s，但暂未重启服务：%v\n", newVer, err)
		fmt.Fprintln(out, "等空闲后执行 `clowder restart` 即可切到新版本。")
		return nil
	}

	cmd := exec.Command(newBinPath, "restart", "--data", absData, "--force")
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("二进制已更新，但重启服务失败: %w", err)
	}
	return nil
}

func fetchGitHubRelease(apiBase, repo, tag string) (*githubRelease, error) {
	base := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", base, repo)
	if tag != "" {
		endpoint = fmt.Sprintf("%s/repos/%s/releases/tags/%s", base, repo, tag)
	}
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "clowder-ai/"+version)
	if tok := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	} else if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("查询 GitHub Release 失败: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("未找到发布版本（%s）。如尚未发布 Release，可用 `clowder update --from-source` 从本地源码更新", endpoint)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub API 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var rel githubRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return nil, fmt.Errorf("解析 GitHub Release 失败: %w", err)
	}
	return &rel, nil
}

func downloadURLToFile(urlStr, destPath string) error {
	req, err := http.NewRequest(http.MethodGet, urlStr, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "clowder-ai/"+version)
	if tok := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	} else if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, io.LimitReader(resp.Body, 256<<20)); err != nil {
		return err
	}
	return f.Sync()
}

func parseChecksums(content string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		name = filepath.Base(name)
		out[name] = sum
	}
	return out
}

func verifyFileSHA256(filePath, expectedHex string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(actual, strings.TrimSpace(expectedHex)) {
		return fmt.Errorf("SHA-256 校验失败：期望 %s，实际 %s", expectedHex, actual)
	}
	return nil
}

func binaryFilename(goos string) string {
	if goos == "windows" {
		return "clowder.exe"
	}
	return "clowder"
}

func releaseAssetName(tag, goos, goarch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("clowder_%s_%s_%s%s", tag, goos, goarch, ext)
}

func extractBinaryFromArchive(archivePath, destPath, wantName string) error {
	if strings.HasSuffix(strings.ToLower(archivePath), ".zip") {
		return extractBinaryFromZip(archivePath, destPath, wantName)
	}
	return extractBinaryFromTarGz(archivePath, destPath, wantName)
}

func extractBinaryFromZip(archivePath, destPath, wantName string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(f.Name)
		if !strings.EqualFold(base, wantName) && !strings.EqualFold(base, "clowder.exe") && base != "clowder" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, 256<<20))
		closeOutErr := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeOutErr
	}
	return fmt.Errorf("压缩包中未找到 %s 可执行文件", wantName)
}

func extractBinaryFromTarGz(archivePath, destPath, wantName string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if base != wantName && base != "clowder" {
			continue
		}
		out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(tr, 256<<20))
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	return fmt.Errorf("压缩包中未找到 %s 可执行文件", wantName)
}

// replaceExecutableAtomic writes the replacement binary to a fresh file (new inode)
// in the same directory as targetPath and renames it atomically. Using a fresh inode
// avoids macOS Apple Silicon code-signature invalidation when replacing a running binary;
// on Windows, a running .exe cannot be overwritten directly but can be renamed aside first.
func replaceExecutableAtomic(targetPath, newBinPath string) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	src, err := os.Open(newBinPath)
	if err != nil {
		return err
	}
	defer src.Close()

	tmp, err := os.CreateTemp(dir, ".clowder-update-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		oldPath := targetPath + ".old"
		_ = os.Remove(oldPath)
		hadOld := false
		if _, statErr := os.Stat(targetPath); statErr == nil {
			if err := os.Rename(targetPath, oldPath); err != nil {
				return err
			}
			hadOld = true
		}
		if err := os.Rename(tmpPath, targetPath); err != nil {
			if hadOld {
				_ = os.Rename(oldPath, targetPath)
			}
			return err
		}
		cleanup = false
		if hadOld {
			// Best-effort cleanup; if the old .exe is still running it will be removed on next update.
			_ = os.Remove(oldPath)
		}
		return nil
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func smokeTestBinary(binPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binPath, "version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func normalizeVersionTag(v string) string {
	return strings.TrimPrefix(strings.TrimSpace(v), "v")
}

func findSourceRepoRoot(explicit string) (string, error) {
	start := strings.TrimSpace(explicit)
	if start == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		start = wd
	}
	cur, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if fileExists(filepath.Join(cur, "cmd", "clowder", "main.go")) &&
			fileExists(filepath.Join(cur, "web", "package.json")) {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("未找到 clowder-ai 源码仓库（起点：%s），请用 --source-dir 指定仓库路径", start)
		}
		cur = parent
	}
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func runBuildStep(dir string, out io.Writer, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

func detectGitVersion(repoRoot string) string {
	out, err := exec.Command("git", "-C", repoRoot, "describe", "--tags", "--always", "--dirty").Output()
	if err == nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return s
		}
	}
	return "dev"
}

func detectGitCommit(repoRoot string) string {
	out, err := exec.Command("git", "-C", repoRoot, "rev-parse", "--short", "HEAD").Output()
	if err == nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return s
		}
	}
	return "none"
}

func syncEmbeddedWebDist(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	existing, err := os.ReadDir(dstDir)
	if err != nil {
		return err
	}
	for _, entry := range existing {
		if entry.Name() == ".gitkeep" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dstDir, entry.Name())); err != nil {
			return err
		}
	}
	return copyDirRecursive(srcDir, dstDir)
}

func copyDirRecursive(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}
