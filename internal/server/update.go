package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/handoff"
	"github.com/liu-zhengdong/clowder-ai/internal/updater"
)

type serverUpdateManager struct {
	mu     sync.Mutex
	busy   bool
	status updater.UpdateStatus

	exePathFn       func() (string, error)
	detectDesktopFn func() (*updater.DesktopInstall, bool)
	applyCLIFn      func(opts updater.CLIReleaseOptions) (string, bool, error)
}

func newServerUpdateManager(currentVersion string) *serverUpdateManager {
	return &serverUpdateManager{
		status: updater.UpdateStatus{
			Managed:             true,
			RuntimeKind:         "server",
			SupportsHotHandover: handoff.Supported(),
			CurrentVersion:      strings.TrimSpace(currentVersion),
			State:               updater.UpdateStateIdle,
		},
		exePathFn:       os.Executable,
		detectDesktopFn: func() (*updater.DesktopInstall, bool) { return updater.DetectDesktopInstall("") },
		applyCLIFn:      updater.UpdateCLIFromGitHubRelease,
	}
}

func (m *serverUpdateManager) setVersion(v string) {
	m.mu.Lock()
	m.status.CurrentVersion = strings.TrimSpace(v)
	m.mu.Unlock()
}

func (m *serverUpdateManager) snapshot() updater.UpdateStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return copyUpdateStatus(m.status)
}

func copyUpdateStatus(src updater.UpdateStatus) updater.UpdateStatus {
	out := src
	if len(src.Releases) > 0 {
		rels := make([]updater.UpdateReleaseNote, len(src.Releases))
		copy(rels, src.Releases)
		out.Releases = rels
	}
	if len(src.WorkingTopics) > 0 {
		wt := make([]string, len(src.WorkingTopics))
		copy(wt, src.WorkingTopics)
		out.WorkingTopics = wt
	}
	return out
}

func (s *Server) ensureUpdateMgr() *serverUpdateManager {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	if s.updateMgr == nil {
		s.updateMgr = newServerUpdateManager(s.version)
	} else if s.version != "" {
		s.updateMgr.setVersion(s.version)
	}
	return s.updateMgr
}

func (s *Server) publishUpdateState(st updater.UpdateStatus) {
	if s.engine == nil {
		return
	}
	s.engine.Broker().Publish(engine.GlobalTopicKey, engine.SSEEvent{
		Type: "update_state",
		Data: st,
	})
}

const autoCheckKey = "update_auto_check"

func (s *Server) autoCheckEnabled(ctx context.Context) (bool, error) {
	raw, err := s.store.GetSetting(ctx, autoCheckKey)
	if err != nil {
		return false, err
	}
	if raw == "" {
		return true, nil
	}
	return strconv.ParseBool(raw)
}

func (s *Server) handleGetAutoCheck(w http.ResponseWriter, r *http.Request) {
	enabled, err := s.autoCheckEnabled(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": enabled})
}

func (s *Server) handleSetAutoCheck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Enabled == nil {
		writeErr(w, http.StatusBadRequest, errors.New("enabled must be a boolean"))
		return
	}
	if err := s.store.SetSetting(r.Context(), autoCheckKey, strconv.FormatBool(*body.Enabled)); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	data := map[string]bool{"enabled": *body.Enabled}
	s.engine.Broker().Publish(engine.GlobalTopicKey, engine.SSEEvent{Type: "update_auto_check", Data: data})
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleGetUpdateStatus(w http.ResponseWriter, r *http.Request) {
	mgr := s.ensureUpdateMgr()
	writeJSON(w, http.StatusOK, mgr.snapshot())
}

func (s *Server) handleCheckUpdate(w http.ResponseWriter, r *http.Request) {
	mgr := s.ensureUpdateMgr()
	// Recheck at the network boundary in case a tab missed the settings event.
	if r.URL.Query().Get("automatic") == "1" {
		enabled, err := s.autoCheckEnabled(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if !enabled {
			writeJSON(w, http.StatusOK, mgr.snapshot())
			return
		}
	}

	mgr.mu.Lock()
	if mgr.busy {
		snap := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		writeJSON(w, http.StatusOK, snap)
		return
	}
	mgr.busy = true
	curVer := strings.TrimSpace(s.version)
	if curVer == "" {
		curVer = mgr.status.CurrentVersion
	}
	mgr.status.CurrentVersion = curVer
	mgr.status.State = updater.UpdateStateChecking
	mgr.status.Error = ""
	snapChecking := copyUpdateStatus(mgr.status)
	mgr.mu.Unlock()

	s.publishUpdateState(snapChecking)

	defer func() {
		mgr.mu.Lock()
		mgr.busy = false
		mgr.mu.Unlock()
	}()

	repo, apiBase := updater.ResolveRepoAndAPIBase("", "")
	rel, err := updater.FetchRelease(apiBase, repo, "", curVer)
	nowStr := time.Now().UTC().Format(time.RFC3339)

	if err != nil {
		mgr.mu.Lock()
		mgr.status.CheckedAt = nowStr
		if mgr.status.Available {
			mgr.status.State = updater.UpdateStateAvailable
		} else {
			mgr.status.State = updater.UpdateStateError
		}
		mgr.status.Error = err.Error()
		snap := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		s.publishUpdateState(snap)
		writeJSON(w, http.StatusOK, snap)
		return
	}

	hasUpdate := updater.IsNewerVersion(curVer, rel.TagName)
	if !hasUpdate {
		mgr.mu.Lock()
		mgr.status.CheckedAt = nowStr
		mgr.status.State = updater.UpdateStateUpToDate
		mgr.status.Available = false
		mgr.status.LatestVersion = rel.TagName
		mgr.status.ReleaseName = strings.TrimSpace(rel.Name)
		mgr.status.ReleaseBody = strings.TrimSpace(rel.Body)
		mgr.status.ReleaseURL = strings.TrimSpace(rel.HTMLURL)
		mgr.status.PublishedAt = strings.TrimSpace(rel.PublishedAt)
		mgr.status.Releases = updater.ReleaseNotesFromHistory([]updater.Release{*rel})
		mgr.status.CanSelfUpdate = false
		mgr.status.UnsupportedReason = ""
		mgr.status.Error = ""
		snap := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		s.publishUpdateState(snap)
		writeJSON(w, http.StatusOK, snap)
		return
	}

	history, histErr := updater.FetchReleases(apiBase, repo, curVer, 15)
	var collected []updater.Release
	if histErr == nil {
		collected = updater.CollectIntermediateReleases(curVer, rel.TagName, rel, history)
	} else {
		collected = []updater.Release{*rel}
	}

	assetName := updater.ReleaseAssetName(rel.TagName, goruntime.GOOS, goruntime.GOARCH)
	hasAsset := rel.FindAsset(assetName) != nil && rel.FindAsset("checksums.txt") != nil
	exePath, exeErr := mgr.exePathFn()
	isGoRun := exeErr != nil || exePath == "" || strings.Contains(exePath, string(filepath.Separator)+"go-build")
	forceSelfUpdate := strings.TrimSpace(os.Getenv("CLOWDER_FORCE_SELF_UPDATE")) == "1"

	canSelfUpdate := false
	unsupportedReason := ""
	switch {
	case !forceSelfUpdate && !updater.IsReleaseSemver(curVer):
		unsupportedReason = "当前为源码或非发布版本，请在仓库执行 `clowder update --from-source` 或前往发布页下载。"
	case isGoRun:
		unsupportedReason = "当前通过 `go run` 临时构建运行，无法原地替换二进制，请执行 `clowder update --from-source`。"
	case !hasAsset:
		unsupportedReason = fmt.Sprintf("Release %s 未包含当前平台的安装包（%s）或 checksums.txt。", rel.TagName, assetName)
	default:
		canSelfUpdate = true
	}

	mgr.mu.Lock()
	mgr.status.CheckedAt = nowStr
	mgr.status.State = updater.UpdateStateAvailable
	mgr.status.Available = true
	mgr.status.LatestVersion = rel.TagName
	mgr.status.ReleaseName = strings.TrimSpace(rel.Name)
	mgr.status.ReleaseBody = strings.TrimSpace(rel.Body)
	mgr.status.ReleaseURL = strings.TrimSpace(rel.HTMLURL)
	mgr.status.PublishedAt = strings.TrimSpace(rel.PublishedAt)
	mgr.status.Releases = updater.ReleaseNotesFromHistory(collected)
	mgr.status.CanSelfUpdate = canSelfUpdate
	mgr.status.UnsupportedReason = unsupportedReason
	mgr.status.Error = ""
	snap := copyUpdateStatus(mgr.status)
	mgr.mu.Unlock()

	s.publishUpdateState(snap)
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	mgr := s.ensureUpdateMgr()

	mgr.mu.Lock()
	if mgr.busy {
		snap := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		writeJSON(w, http.StatusAccepted, snap)
		return
	}
	if !mgr.status.Available || mgr.status.LatestVersion == "" {
		snap := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "当前没有待安装的新版本", "status": snap})
		return
	}
	if !mgr.status.CanSelfUpdate {
		reason := mgr.status.UnsupportedReason
		if reason == "" {
			reason = "当前运行方式不支持自动更新"
		}
		snap := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": reason, "status": snap})
		return
	}
	exePath, exeErr := mgr.exePathFn()
	if exeErr != nil || exePath == "" {
		snap := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "无法定位当前可执行文件路径", "status": snap})
		return
	}
	curVer := mgr.status.CurrentVersion
	targetTag := mgr.status.LatestVersion
	mgr.busy = true
	mgr.status.State = updater.UpdateStateDownloading
	mgr.status.Error = ""
	snap := copyUpdateStatus(mgr.status)
	mgr.mu.Unlock()

	s.publishUpdateState(snap)

	go s.runServerSelfUpdate(mgr, exePath, curVer, targetTag)
	writeJSON(w, http.StatusAccepted, snap)
}

func (s *Server) runServerSelfUpdate(mgr *serverUpdateManager, exePath, curVer, targetTag string) {
	defer func() {
		mgr.mu.Lock()
		mgr.busy = false
		mgr.mu.Unlock()
	}()

	var desktopInst *updater.DesktopInstall
	if mgr.detectDesktopFn != nil {
		if inst, ok := mgr.detectDesktopFn(); ok {
			desktopInst = inst
		}
	}

	repo, apiBase := updater.ResolveRepoAndAPIBase("", "")
	tag, desktopUpdated, err := mgr.applyCLIFn(updater.CLIReleaseOptions{
		TargetBin:      exePath,
		CurrentVersion: curVer,
		TargetVersion:  targetTag,
		Repo:           repo,
		APIBase:        apiBase,
		GOOS:           goruntime.GOOS,
		GOARCH:         goruntime.GOARCH,
		Force:          true,
		DesktopInstall: desktopInst,
	})
	if err != nil {
		mgr.mu.Lock()
		mgr.status.State = updater.UpdateStateError
		mgr.status.Error = err.Error()
		snap := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		s.publishUpdateState(snap)
		return
	}
	if tag == "" {
		tag = targetTag
	}

	mgr.mu.Lock()
	mgr.status.State = updater.UpdateStateRestarting
	mgr.status.LatestVersion = tag
	mgr.status.Error = ""
	snapRestart := copyUpdateStatus(mgr.status)
	mgr.mu.Unlock()
	s.publishUpdateState(snapRestart)

	if desktopUpdated && desktopInst != nil && updater.IsDesktopRunning() {
		_ = updater.RestartDesktopApp(desktopInst)
	}

	s.handoverMu.RLock()
	hoFn := s.handoverFn
	s.handoverMu.RUnlock()
	if hoFn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		_, hoErr := hoFn(ctx, HandoverRequest{
			ExePath: exePath,
			Reason:  "web ui update " + tag,
		})
		cancel()
		if hoErr == nil {
			return
		}
		mgr.mu.Lock()
		mgr.status.State = updater.UpdateStateWaitingIdle
		mgr.status.Error = fmt.Sprintf("新版本 %s 已安装完成，但热交接未完成（%v），请重启服务生效。", tag, hoErr)
		snapFail := copyUpdateStatus(mgr.status)
		mgr.mu.Unlock()
		s.publishUpdateState(snapFail)
		return
	}

	// No hot handover handler registered (e.g. non-Unix or test server): mark waiting_idle.
	mgr.mu.Lock()
	mgr.status.State = updater.UpdateStateWaitingIdle
	mgr.status.Error = ""
	snapWait := copyUpdateStatus(mgr.status)
	mgr.mu.Unlock()
	s.publishUpdateState(snapWait)
}

var errNoUpdateAvailable = errors.New("no update available")
