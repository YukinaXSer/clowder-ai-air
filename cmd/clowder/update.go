package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/handoff"
	"github.com/liu-zhengdong/clowder-ai/internal/localserver"
	"github.com/liu-zhengdong/clowder-ai/internal/server"
	"github.com/liu-zhengdong/clowder-ai/internal/updater"
)

type githubRelease = updater.Release
type githubAsset = updater.Asset

type updateOptions struct {
	Check       bool
	Version     string
	FromSource  bool
	SourceDir   string
	Repo        string
	APIBase     string
	DataPath    string
	Force       bool
	NoRestart   bool
	NoDesktop   bool
	DesktopPath string
	TargetBin   string // optional override for tests
	GOOS        string // optional override for tests
	GOARCH      string // optional override for tests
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
	noDesktop := fs.Bool("no-desktop", false, "Skip updating installed desktop app")
	desktopPath := fs.String("desktop-path", "", "Optional desktop app install path (auto-detected if empty)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	opts := updateOptions{
		Check:       *checkOnly,
		Version:     strings.TrimSpace(*targetVer),
		FromSource:  *fromSource || strings.TrimSpace(*sourceDir) != "",
		SourceDir:   strings.TrimSpace(*sourceDir),
		Repo:        strings.TrimSpace(*repo),
		APIBase:     strings.TrimSpace(os.Getenv("CLOWDER_UPDATE_API_BASE")),
		DataPath:    *dataPath,
		Force:       *force,
		NoRestart:   *noRestart,
		NoDesktop:   *noDesktop,
		DesktopPath: strings.TrimSpace(*desktopPath),
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
	}
	if opts.Repo == "" {
		opts.Repo = releaseRepo
	}
	if opts.APIBase == "" {
		opts.APIBase = updater.DefaultAPIBase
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

	var desktopInst *updater.DesktopInstall
	desktopWasRunning := false
	if !opts.NoDesktop {
		if inst, ok := updater.DetectDesktopInstall(opts.DesktopPath); ok {
			desktopInst = inst
			desktopWasRunning = updater.IsDesktopRunning()
		}
	}

	var newVer string
	var desktopUpdated bool
	var err error
	if opts.FromSource {
		newVer, targetBin, desktopUpdated, err = updateFromSource(opts, targetBin, desktopInst, out)
	} else {
		newVer, desktopUpdated, err = updateFromGitHubRelease(opts, targetBin, desktopInst, out)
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
	return maybeRestartAfterUpdate(targetBin, opts.DataPath, newVer, opts.Force, desktopInst, desktopUpdated && desktopWasRunning, out)
}

func updateFromGitHubRelease(opts updateOptions, targetBin string, desktopInst *updater.DesktopInstall, out io.Writer) (string, bool, error) {
	rel, err := updater.FetchRelease(opts.APIBase, opts.Repo, opts.Version, version)
	if err != nil {
		return "", false, err
	}
	tag := strings.TrimSpace(rel.TagName)
	if tag == "" {
		return "", false, errors.New("release tag_name is empty")
	}

	if !opts.Force && updater.NormalizeVersionTag(version) == updater.NormalizeVersionTag(tag) {
		fmt.Fprintf(out, "当前已是最新版本 %s\n", tag)
		return "", false, nil
	}
	if opts.Check {
		fmt.Fprintf(out, "发现新版本：%s（当前：%s）\n发布页：%s\n执行 `clowder update` 即可升级。\n", tag, version, rel.HTMLURL)
		return "", false, nil
	}

	assetName := releaseAssetName(tag, opts.GOOS, opts.GOARCH)
	archiveAsset := rel.FindAsset(assetName)
	checksumAsset := rel.FindAsset("checksums.txt")
	if archiveAsset == nil {
		return "", false, fmt.Errorf("未在 %s 中找到匹配当前平台的安装包 %s", tag, assetName)
	}
	if checksumAsset == nil {
		return "", false, fmt.Errorf("未在 %s 中找到校验文件 checksums.txt（拒绝无校验安装）", tag)
	}

	tmpDir, err := os.MkdirTemp("", "clowder-update-*")
	if err != nil {
		return "", false, err
	}
	defer os.RemoveAll(tmpDir)

	fmt.Fprintf(out, "正在下载 %s (%s/%s)...\n", tag, opts.GOOS, opts.GOARCH)
	archivePath := filepath.Join(tmpDir, assetName)
	checksumsPath := filepath.Join(tmpDir, "checksums.txt")
	if err := updater.DownloadToFile(checksumAsset.BrowserDownloadURL, checksumsPath, version); err != nil {
		return "", false, fmt.Errorf("下载 checksums.txt 失败: %w", err)
	}
	if err := updater.DownloadToFile(archiveAsset.BrowserDownloadURL, archivePath, version); err != nil {
		return "", false, fmt.Errorf("下载 %s 失败: %w", assetName, err)
	}

	csBytes, err := os.ReadFile(checksumsPath)
	if err != nil {
		return "", false, err
	}
	checksums := updater.ParseChecksums(string(csBytes))
	expectedSum, ok := checksums[assetName]
	if !ok {
		return "", false, fmt.Errorf("checksums.txt 中缺少 %s 的 SHA-256 校验值", assetName)
	}
	if err := updater.VerifyFileSHA256(archivePath, expectedSum); err != nil {
		return "", false, err
	}

	newBinPath := filepath.Join(tmpDir, binaryFilename(opts.GOOS))
	if err := extractBinaryFromArchive(archivePath, newBinPath, binaryFilename(opts.GOOS)); err != nil {
		return "", false, fmt.Errorf("解压安装包失败: %w", err)
	}

	if err := smokeTestBinary(newBinPath); err != nil {
		return "", false, fmt.Errorf("新二进制自检失败: %w", err)
	}

	if err := updater.ReplaceFileAtomic(targetBin, newBinPath); err != nil {
		return "", false, fmt.Errorf("替换可执行文件 %s 失败（若需权限请检查目录写权限）: %w", targetBin, err)
	}
	fmt.Fprintf(out, "已成功更新二进制至 %s（%s）\n", tag, targetBin)

	desktopUpdated := false
	if desktopInst != nil {
		desktopAsset := updater.DesktopAssetName(tag, opts.GOOS, opts.GOARCH)
		if rel.FindAsset(desktopAsset) == nil {
			fmt.Fprintf(out, "提示：Release %s 未包含桌面安装包 %s，本次仅更新了 CLI。\n", tag, desktopAsset)
		} else {
			if _, derr := updater.UpdateDesktopFromGitHubRelease(updater.DesktopReleaseOptions{
				Install:        desktopInst,
				CurrentVersion: version,
				TargetVersion:  tag,
				Repo:           opts.Repo,
				APIBase:        opts.APIBase,
				GOOS:           opts.GOOS,
				GOARCH:         opts.GOARCH,
				Force:          true,
				Out:            out,
			}); derr != nil {
				return "", false, fmt.Errorf("更新桌面版失败: %w", derr)
			}
			desktopUpdated = true
		}
	}
	return tag, desktopUpdated, nil
}

func updateFromSource(opts updateOptions, targetBin string, desktopInst *updater.DesktopInstall, out io.Writer) (string, string, bool, error) {
	repoRoot, err := findSourceRepoRoot(opts.SourceDir)
	if err != nil {
		return "", targetBin, false, err
	}
	if opts.Check {
		gitVer := detectGitVersion(repoRoot)
		fmt.Fprintf(out, "源码仓库：%s\n源码版本：%s（当前二进制：%s）\n", repoRoot, gitVer, version)
		return "", targetBin, false, nil
	}

	// If invoked via `go run` (temporary build dir), install to <repo>/bin/clowder(.exe) instead.
	if strings.Contains(targetBin, string(filepath.Separator)+"go-build") {
		targetBin = filepath.Join(repoRoot, "bin", binaryFilename(opts.GOOS))
		if err := os.MkdirAll(filepath.Dir(targetBin), 0o755); err != nil {
			return "", targetBin, false, err
		}
	}

	fmt.Fprintf(out, "正在从源码构建（%s）...\n", repoRoot)
	webDir := filepath.Join(repoRoot, "web")
	if err := runBuildStep(webDir, out, "pnpm", "install", "--frozen-lockfile"); err != nil {
		if err2 := runBuildStep(webDir, out, "pnpm", "install"); err2 != nil {
			return "", targetBin, false, fmt.Errorf("前端依赖安装失败: %w", err2)
		}
	}
	if err := runBuildStep(webDir, out, "pnpm", "build"); err != nil {
		return "", targetBin, false, fmt.Errorf("前端构建失败: %w", err)
	}

	webDistDst := filepath.Join(repoRoot, "internal", "server", "webdist")
	if err := syncEmbeddedWebDist(filepath.Join(webDir, "dist"), webDistDst); err != nil {
		return "", targetBin, false, fmt.Errorf("同步内嵌前端产物失败: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "clowder-src-build-*")
	if err != nil {
		return "", targetBin, false, err
	}
	defer os.RemoveAll(tmpDir)

	newVer := detectGitVersion(repoRoot)
	gitCommit := detectGitCommit(repoRoot)
	nowUTC := time.Now().UTC().Format("2006-01-02T15:04:05Z")
	ldflags := fmt.Sprintf("-s -w -X main.version=%s -X main.commit=%s -X main.buildDate=%s", newVer, gitCommit, nowUTC)

	newBinPath := filepath.Join(tmpDir, binaryFilename(opts.GOOS))
	if err := runBuildStep(repoRoot, out, "go", "build", "-ldflags", ldflags, "-o", newBinPath, "./cmd/clowder"); err != nil {
		return "", targetBin, false, fmt.Errorf("Go 二进制编译失败（运行中服务未受影响）: %w", err)
	}
	if err := smokeTestBinary(newBinPath); err != nil {
		return "", targetBin, false, fmt.Errorf("新二进制自检失败: %w", err)
	}
	if err := updater.ReplaceFileAtomic(targetBin, newBinPath); err != nil {
		return "", targetBin, false, fmt.Errorf("替换可执行文件 %s 失败: %w", targetBin, err)
	}
	fmt.Fprintf(out, "已从源码更新二进制至 %s（%s）\n", newVer, targetBin)

	desktopUpdated := false
	if desktopInst != nil {
		if err := updater.BuildAndInstallDesktopFromSource(updater.DesktopSourceOptions{
			Install:    desktopInst,
			RepoRoot:   repoRoot,
			CLIBinPath: targetBin,
			Version:    newVer,
			Commit:     gitCommit,
			BuildDate:  nowUTC,
			Out:        out,
		}); err != nil {
			return "", targetBin, false, fmt.Errorf("同步更新桌面版失败（CLI 已更新）: %w", err)
		}
		desktopUpdated = true
	}
	return newVer, targetBin, desktopUpdated, nil
}

func maybeRestartAfterUpdate(newBinPath, dataPath, newVer string, force bool, desktopInst *updater.DesktopInstall, restartDesktop bool, out io.Writer) error {
	absData, err := filepath.Abs(dataPath)
	if err != nil {
		return err
	}
	st, stateErr := readServerState(absData)
	svc, svcInstalled := detectInstalledOSService()
	svcMatches := svcInstalled && sameCleanPath(svc.DataPath, absData)

	running := stateErr == nil && isProcessAlive(st.PID)
	addr := defaultListenAddr
	if stateErr == nil && st.Addr != "" {
		addr = st.Addr
	} else if svcMatches && svc.Addr != "" {
		addr = svc.Addr
	}

	// Prefer zero-downtime hot handover on Unix so updating while topics are working
	// (including a cat updating clowder-ai itself!) never interrupts active sessions.
	if running && handoff.Supported() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		res, hoErr := localserver.RequestHandover(ctx, addr, server.HandoverRequest{
			ExePath: newBinPath,
			Reason:  "clowder update",
		})
		cancel()
		if hoErr == nil {
			printHandoverSummary(out, res)
			// If the server is external (not embedded inside desktop) and desktop was updated while running,
			// relaunching the thin desktop shell interrupts zero agents.
			if !res.DesktopEmbedded && restartDesktop && desktopInst != nil {
				fmt.Fprintf(out, "正在重启桌面版（%s）...\n", desktopInst.Path)
				updater.StopRunningDesktop()
				if err := updater.LaunchDesktopApp(desktopInst); err != nil {
					fmt.Fprintf(out, "警告：桌面版已更新但自动拉起失败（请手动重新打开）: %v\n", err)
				}
			}
			return nil
		}
		if !errors.Is(hoErr, localserver.ErrHandoverNotSupported) {
			fmt.Fprintf(out, "提示：热交接未完成（%v），回退到空闲检查重启…\n", hoErr)
		}
	}

	if running || svcMatches || restartDesktop {
		if err := checkWorkingGuard(addr, force); err != nil {
			fmt.Fprintf(out, "已更新至 %s，但暂未重启服务/桌面版：%v\n", newVer, err)
			fmt.Fprintln(out, "等空闲后执行 `clowder restart`（并重新打开桌面版）即可切到新版本。")
			return nil
		}
	}

	if !running && !svcMatches {
		fmt.Fprintf(out, "后台服务当前未运行，随时可执行 `clowder start` 启动 %s。\n", newVer)
	} else {
		cmd := exec.Command(newBinPath, "restart", "--data", absData, "--force")
		cmd.Stdout = out
		cmd.Stderr = out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("二进制已更新，但重启服务失败: %w", err)
		}
	}

	if restartDesktop && desktopInst != nil {
		fmt.Fprintf(out, "正在重启桌面版（%s）...\n", desktopInst.Path)
		updater.StopRunningDesktop()
		if err := updater.LaunchDesktopApp(desktopInst); err != nil {
			fmt.Fprintf(out, "警告：桌面版已更新但自动拉起失败（请手动重新打开）: %v\n", err)
		}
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

func smokeTestBinary(binPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binPath, "version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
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
