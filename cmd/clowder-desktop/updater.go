package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/handoff"
	"github.com/liu-zhengdong/clowder-ai/internal/localserver"
	"github.com/liu-zhengdong/clowder-ai/internal/server"
	"github.com/liu-zhengdong/clowder-ai/internal/updater"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	autoCheckInitialDelay = 15 * time.Second
	autoCheckInterval     = 6 * time.Hour
)

type desktopUpdater struct {
	app            *application.App
	mainWin        *application.WebviewWindow
	backendURL     string
	embedded       *localserver.Instance
	quitting       *atomic.Bool
	menuItem       *application.MenuItem
	repo           string
	apiBase        string
	currentVersion string

	mu             sync.Mutex
	busy           bool
	notifiedTag    string
	pendingRestart bool
	pendingTag     string
	pendingInstall *updater.DesktopInstall
}

func newDesktopUpdater(
	app *application.App,
	mainWin *application.WebviewWindow,
	backendURL string,
	embedded *localserver.Instance,
	quitting *atomic.Bool,
	menuItem *application.MenuItem,
	currentVersion string,
) *desktopUpdater {
	repo := strings.TrimSpace(os.Getenv("CLOWDER_UPDATE_REPO"))
	if repo == "" {
		repo = updater.DefaultRepo
	}
	apiBase := strings.TrimSpace(os.Getenv("CLOWDER_UPDATE_API_BASE"))
	if apiBase == "" {
		apiBase = updater.DefaultAPIBase
	}
	return &desktopUpdater{
		app:            app,
		mainWin:        mainWin,
		backendURL:     backendURL,
		embedded:       embedded,
		quitting:       quitting,
		menuItem:       menuItem,
		repo:           repo,
		apiBase:        apiBase,
		currentVersion: currentVersion,
	}
}

func (u *desktopUpdater) StartBackgroundLoop() {
	if strings.TrimSpace(os.Getenv("CLOWDER_DISABLE_AUTO_UPDATE")) == "1" {
		return
	}
	// Only run silent periodic checks on tagged release builds; local dev/commit builds
	// can still trigger manual checks from the tray menu at any time.
	if !updater.IsReleaseSemver(u.currentVersion) {
		return
	}
	go func() {
		timer := time.NewTimer(autoCheckInitialDelay)
		defer timer.Stop()
		<-timer.C
		if u.quitting.Load() {
			return
		}
		u.Check(false)

		ticker := time.NewTicker(autoCheckInterval)
		defer ticker.Stop()
		for range ticker.C {
			if u.quitting.Load() {
				return
			}
			u.Check(false)
		}
	}()
}

// OnMenuClick handles clicking the tray's "检查更新…" / "点击重启" menu item.
func (u *desktopUpdater) OnMenuClick() {
	u.mu.Lock()
	if u.pendingRestart && u.pendingInstall != nil {
		install := u.pendingInstall
		tag := u.pendingTag
		u.mu.Unlock()
		go u.tryRestartNow(install, tag)
		return
	}
	u.mu.Unlock()

	go u.Check(true)
}

func (u *desktopUpdater) Check(interactive bool) {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return
	}
	u.busy = true
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	if interactive && u.menuItem != nil {
		u.menuItem.SetLabel("正在检查更新…")
		u.menuItem.SetEnabled(false)
	}

	rel, asset, hasUpdate, err := updater.CheckDesktopRelease(updater.DesktopReleaseOptions{
		CurrentVersion: u.currentVersion,
		Repo:           u.repo,
		APIBase:        u.apiBase,
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
	})

	if interactive && u.menuItem != nil {
		u.menuItem.SetEnabled(true)
	}

	if err != nil {
		if u.menuItem != nil {
			u.menuItem.SetLabel("检查更新…")
		}
		if interactive {
			u.showErrorDialog("检查更新失败", err.Error())
		} else {
			log.Printf("auto-update check skipped: %v", err)
		}
		return
	}

	if !hasUpdate {
		if u.menuItem != nil {
			u.menuItem.SetLabel("检查更新…")
		}
		if interactive {
			u.showInfoDialog("已是最新版本", fmt.Sprintf("当前已是最新版本 %s（%s）。", rel.TagName, u.currentVersion))
		}
		return
	}

	if u.menuItem != nil {
		u.menuItem.SetLabel("发现新版本 " + rel.TagName + "…")
	}

	// Avoid repeatedly prompting in background for the same release tag.
	if !interactive {
		u.mu.Lock()
		alreadyNotified := u.notifiedTag == rel.TagName
		u.notifiedTag = rel.TagName
		u.mu.Unlock()
		if alreadyNotified {
			return
		}
	}

	install, canSelfUpdate := updater.DetectCurrentDesktopInstall()
	if canSelfUpdate && asset != nil {
		u.promptSelfUpdate(rel, install)
		return
	}

	if interactive {
		u.promptOpenReleasePage(rel)
	}
}

func (u *desktopUpdater) promptSelfUpdate(rel *updater.Release, install *updater.DesktopInstall) {
	dlg := u.app.Dialog.Question().
		SetTitle("发现新版本 " + rel.TagName).
		SetMessage(fmt.Sprintf(
			"当前版本：%s\n最新版本：%s\n\n是否立即下载、校验并更新 Clowder AI 桌面版？",
			u.currentVersion, rel.TagName,
		))
	if u.mainWin != nil && u.mainWin.IsVisible() {
		dlg.AttachToWindow(u.mainWin)
	}
	updateBtn := dlg.AddButton("立即更新").OnClick(func() {
		go u.performUpdate(rel, install)
	})
	dlg.AddButton("打开发布页").OnClick(func() {
		_ = u.app.Browser.OpenURL(rel.HTMLURL)
	})
	cancelBtn := dlg.AddButton("稍后")
	dlg.SetDefaultButton(updateBtn)
	dlg.SetCancelButton(cancelBtn)
	dlg.Show()
}

func (u *desktopUpdater) promptOpenReleasePage(rel *updater.Release) {
	dlg := u.app.Dialog.Question().
		SetTitle("发现新版本 " + rel.TagName).
		SetMessage(fmt.Sprintf(
			"当前版本：%s\n最新版本：%s\n\n当前为源码/非打包运行方式，请前往发布页下载安装包，或在仓库执行 `clowder update --from-source`。",
			u.currentVersion, rel.TagName,
		))
	openBtn := dlg.AddButton("打开发布页").OnClick(func() {
		_ = u.app.Browser.OpenURL(rel.HTMLURL)
	})
	cancelBtn := dlg.AddButton("关闭")
	dlg.SetDefaultButton(openBtn)
	dlg.SetCancelButton(cancelBtn)
	dlg.Show()
}

func (u *desktopUpdater) performUpdate(rel *updater.Release, install *updater.DesktopInstall) {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return
	}
	u.busy = true
	u.mu.Unlock()

	defer func() {
		u.mu.Lock()
		u.busy = false
		u.mu.Unlock()
	}()

	if u.menuItem != nil {
		u.menuItem.SetLabel("正在下载更新 " + rel.TagName + "…")
		u.menuItem.SetEnabled(false)
	}

	tag, err := updater.UpdateDesktopFromGitHubRelease(updater.DesktopReleaseOptions{
		Install:        install,
		CurrentVersion: u.currentVersion,
		TargetVersion:  rel.TagName,
		Repo:           u.repo,
		APIBase:        u.apiBase,
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		Force:          true,
	})
	if err != nil {
		if u.menuItem != nil {
			u.menuItem.SetLabel("发现新版本 " + rel.TagName + "…")
			u.menuItem.SetEnabled(true)
		}
		u.showErrorDialog("更新失败", err.Error())
		return
	}

	u.mu.Lock()
	u.pendingRestart = true
	u.pendingTag = tag
	u.pendingInstall = install
	u.mu.Unlock()

	if u.menuItem != nil {
		u.menuItem.SetLabel("已就绪 " + tag + " · 点击重启")
		u.menuItem.SetEnabled(true)
	}

	u.tryRestartNow(install, tag)
}

func (u *desktopUpdater) tryRestartNow(install *updater.DesktopInstall, tag string) {
	// 1. Embedded desktop on Unix: hand off the live socket to the new desktop app
	// immediately even while topics are working; this process hides and drains silently.
	if u.embedded != nil && handoff.Supported() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		_, err := u.embedded.Handover(ctx, server.HandoverRequest{Reason: "desktop update " + tag})
		cancel()
		if err == nil {
			return
		}
		log.Printf("warn: desktop hot handover failed (%v); falling back to idle-guarded relaunch", err)
	}

	// 2. Attached desktop (external server): hot-reload the external server if supported,
	// then relaunch this thin desktop shell without interrupting any running agents.
	if u.embedded == nil {
		if handoff.Supported() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_, _ = localserver.RequestHandover(ctx, u.backendURL, server.HandoverRequest{
				ExePath: install.CLIBinPath,
				Reason:  "desktop update " + tag,
			})
			cancel()
		}
		if err := updater.ScheduleDesktopRelaunch(install, 1*time.Second); err != nil {
			u.showInfoDialog(
				"更新完成，请手动重启",
				fmt.Sprintf("已成功更新至 %s，但自动重启失败（%v），请退出后重新打开 Clowder AI。", tag, err),
			)
			return
		}
		u.quitting.Store(true)
		u.app.Quit()
		return
	}

	// 3. Fallback (Windows or handover failure): guard against interrupting active topics.
	if working, err := updater.QueryWorkingTopics(u.backendURL); err == nil && len(working) > 0 {
		u.showInfoDialog(
			"更新已就绪（等待空闲重启）",
			fmt.Sprintf(
				"新版本 %s 已安装完成，但当前有 %d 个话题正在干活中（%s）。\n为避免中断 Agent，已暂缓重启；空闲后在托盘点击「已就绪 %s · 点击重启」即可生效。",
				tag, len(working), strings.Join(working, "、"), tag,
			),
		)
		return
	}

	if err := updater.ScheduleDesktopRelaunch(install, 1*time.Second); err != nil {
		u.showInfoDialog(
			"更新完成，请手动重启",
			fmt.Sprintf("已成功更新至 %s，但自动重启失败（%v），请退出后重新打开 Clowder AI。", tag, err),
		)
		return
	}
	u.quitting.Store(true)
	u.app.Quit()
}

func (u *desktopUpdater) showInfoDialog(title, msg string) {
	dlg := u.app.Dialog.Info().SetTitle(title).SetMessage(msg)
	if u.mainWin != nil && u.mainWin.IsVisible() {
		dlg.AttachToWindow(u.mainWin)
	}
	dlg.Show()
}

func (u *desktopUpdater) showErrorDialog(title, msg string) {
	dlg := u.app.Dialog.Error().SetTitle(title).SetMessage(msg)
	if u.mainWin != nil && u.mainWin.IsVisible() {
		dlg.AttachToWindow(u.mainWin)
	}
	dlg.Show()
}
