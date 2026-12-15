package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/localserver"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var (
	version   = "dev"
	commit    = "none"
	buildDate = "unknown"
)

//go:embed assets/icon.png
var appIcon []byte

//go:embed assets/tray.png
var trayIcon []byte

type backendTarget struct {
	URL      string
	Attached bool
	Instance *localserver.Instance
}

func main() {
	fs := flag.NewFlagSet("clowder-desktop", flag.ContinueOnError)
	addr := fs.String("addr", localserver.DefaultListenAddr, "HTTP listen address")
	dataPath := fs.String("data", localserver.DefaultDBPath(), "SQLite database path")
	// Ignore OS-injected launcher args (e.g. macOS -psn_0_...) without failing startup.
	_ = fs.Parse(filterDesktopArgs(os.Args[1:]))

	backend, err := resolveOrStartBackend(*addr, *dataPath, version)
	if err != nil {
		log.Fatalf("clowder desktop startup failed: %v", err)
	}

	var quitting atomic.Bool
	var mainWin *application.WebviewWindow
	var bridge *desktopBridge

	showMainWindow := func() {
		if mainWin == nil {
			return
		}
		if mainWin.IsMinimised() {
			mainWin.UnMinimise()
		}
		mainWin.Show()
		mainWin.Focus()
	}

	safeNotifier := newSafeNotificationService()
	var bridgeErr error
	bridge, bridgeErr = startDesktopBridge(backend.URL, safeNotifier, showMainWindow)
	if bridgeErr != nil {
		log.Printf("warn: desktop notification bridge unavailable: %v", bridgeErr)
	} else {
		safeNotifier.SetClickHandler(bridge.EmitNotificationClick)
	}

	app := application.New(application.Options{
		Name:        "Clowder AI",
		Description: "本地多 Agent 协作工作台",
		Icon:        appIcon,
		Services: []application.Service{
			application.NewService(safeNotifier),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.clowder-ai.desktop",
			OnSecondInstanceLaunch: func(_ application.SecondInstanceData) {
				showMainWindow()
			},
		},
		ShouldQuit: func() bool {
			quitting.Store(true)
			return true
		},
		OnShutdown: func() {
			quitting.Store(true)
			if bridge != nil {
				_ = bridge.Close()
			}
			if backend.Instance != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = backend.Instance.Close(ctx)
			}
		},
	})

	// Standard app menu ensures Cmd+C/V/X/A/Z/Q work properly inside macOS WKWebView.
	app.Menu.Set(application.DefaultApplicationMenu())

	windowURL := backend.URL
	if bridge != nil {
		windowURL = bridge.WindowURL(backend.URL)
	}

	mainWin = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "Clowder AI",
		URL:              windowURL,
		Width:            1360,
		Height:           860,
		MinWidth:         960,
		MinHeight:        620,
		BackgroundColour: application.NewRGB(251, 251, 249),
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarDefault,
		},
		KeyBindings: map[string]func(window application.Window){
			"CmdOrCtrl+R": func(w application.Window) {
				if ww, ok := w.(*application.WebviewWindow); ok {
					ww.Reload()
				}
			},
		},
	})

	// Closing the window hides it to the system tray so background Agents and MCP stay alive.
	mainWin.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !quitting.Load() {
			mainWin.Hide()
			e.Cancel()
		}
	})

	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(_ *application.ApplicationEvent) {
		showMainWindow()
	})

	// System tray
	tray := app.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip("Clowder AI")

	trayMenu := app.NewMenu()
	trayMenu.Add("打开 Clowder AI").OnClick(func(_ *application.Context) {
		showMainWindow()
	})
	trayMenu.Add("在浏览器中打开").OnClick(func(_ *application.Context) {
		_ = app.Browser.OpenURL(backend.URL)
	})
	trayMenu.AddSeparator()

	autostartEnabled, autostartErr := app.Autostart.IsEnabled()
	if autostartErr == nil {
		autostartItem := trayMenu.AddCheckbox("开机自启", autostartEnabled)
		autostartItem.OnClick(func(_ *application.Context) {
			if autostartItem.Checked() {
				if err := app.Autostart.Enable(); err != nil {
					log.Printf("warn: enable autostart: %v", err)
					autostartItem.SetChecked(false)
				}
			} else {
				if err := app.Autostart.Disable(); err != nil {
					log.Printf("warn: disable autostart: %v", err)
					autostartItem.SetChecked(true)
				}
			}
		})
	}

	modeLabel := fmt.Sprintf("版本 %s · 内置服务 (%s)", version, backend.URL)
	if backend.Attached {
		modeLabel = fmt.Sprintf("版本 %s · 后台服务 (%s)", version, backend.URL)
	}
	infoItem := trayMenu.Add(modeLabel)
	infoItem.SetEnabled(false)

	var deskUpdater *desktopUpdater
	updateItem := trayMenu.Add("检查更新…")
	updateItem.OnClick(func(_ *application.Context) {
		if deskUpdater != nil {
			deskUpdater.OnMenuClick()
		}
	})
	deskUpdater = newDesktopUpdater(app, mainWin, backend.URL, &quitting, updateItem, version)
	deskUpdater.StartBackgroundLoop()

	trayMenu.AddSeparator()
	trayMenu.Add("退出 Clowder AI").OnClick(func(_ *application.Context) {
		quitting.Store(true)
		app.Quit()
	})
	tray.SetMenu(trayMenu)

	if err := app.Run(); err != nil {
		log.Fatalf("clowder desktop exited with error: %v", err)
	}
}

func resolveOrStartBackend(addr, dataPath, ver string) (*backendTarget, error) {
	// 1. Reuse an already-running Clowder server recorded in server.json if healthy.
	if st, err := localserver.ReadState(dataPath); err == nil && strings.TrimSpace(st.Addr) != "" {
		if _, ok := localserver.QueryHealth(st.Addr); ok {
			return &backendTarget{
				URL:      localserver.NormalizeLoopbackURL(st.Addr),
				Attached: true,
			}, nil
		}
	}
	// 2. Reuse an already-running Clowder server listening on the requested address.
	if _, ok := localserver.QueryHealth(addr); ok {
		return &backendTarget{
			URL:      localserver.NormalizeLoopbackURL(addr),
			Attached: true,
		}, nil
	}

	cliBin := resolveCLIBinary()
	opts := localserver.Options{
		Addr:           addr,
		DataPath:       dataPath,
		Version:        ver,
		CLIBinPath:     cliBin,
		SeedCwdProject: false,
	}
	inst, err := localserver.Start(context.Background(), opts)
	if err != nil && addr != "127.0.0.1:0" {
		// Port may be occupied by an unrelated local app; fall back to an ephemeral loopback port.
		log.Printf("warn: listen %s failed (%v); falling back to ephemeral port", addr, err)
		opts.Addr = "127.0.0.1:0"
		inst, err = localserver.Start(context.Background(), opts)
	}
	if err != nil {
		return nil, fmt.Errorf("start embedded server: %w", err)
	}
	return &backendTarget{
		URL:      inst.URL(),
		Attached: false,
		Instance: inst,
	}, nil
}

// resolveCLIBinary locates the companion `clowder` CLI executable used by Agents
// for `clowder ping/peer/work/db` and MCP stdio bridges.
func resolveCLIBinary() string {
	binName := "clowder"
	if runtime.GOOS == "windows" {
		binName = "clowder.exe"
	}

	if exe, err := localserver.ResolveExecutablePath(); err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		candidates := []string{
			// Bundled next to the desktop binary (Windows / Linux)
			filepath.Join(exeDir, binName),
			filepath.Join(exeDir, "bin", binName),
			// Bundled inside macOS .app/Contents/Resources/bin/clowder
			filepath.Join(exeDir, "..", "Resources", "bin", binName),
		}
		for _, c := range candidates {
			if isExecutableFile(c) {
				if abs, err := filepath.Abs(c); err == nil {
					return abs
				}
				return c
			}
		}
	}

	if p, err := exec.LookPath(binName); err == nil && p != "" {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		localBin := filepath.Join(home, ".local", "bin", binName)
		if isExecutableFile(localBin) {
			return localBin
		}
	}
	exe, _ := localserver.ResolveExecutablePath()
	return exe
}

func isExecutableFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

func filterDesktopArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, a := range args {
		if strings.HasPrefix(a, "-psn_") {
			continue
		}
		out = append(out, a)
	}
	return out
}
