package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"hone/internal/doubletap"
	"hone/internal/icons"
	"hone/internal/llm"
	"hone/internal/osbridge"
	"hone/internal/providers"
	"hone/internal/shortcut"
	"hone/internal/store"
	"hone/internal/uiapp"
)

const (
	autoSelectAllMaxChars = 2500
	autoSelectAllMaxLines = 40

	settingsWinDefaultWidth  = 460
	settingsWinDefaultHeight = 548
	settingsWinMinWidth      = 420
	settingsWinMinHeight     = 380

	settingsMacDefaultWidth  = 440
	settingsMacDefaultHeight = 508
	settingsMacMinWidth      = 400
	settingsMacMinHeight     = 360

	winHudWinWidth  = 520
	winHudWinHeight = 76
	macHudWinWidth  = 520
	macHudWinHeight = 88
	hudBottomOffset = 24
)

func settingsWindowDimensions(platform string) (defW, defH, minW, minH int) {
	if platform == "darwin" {
		return settingsMacDefaultWidth, settingsMacDefaultHeight, settingsMacMinWidth, settingsMacMinHeight
	}
	return settingsWinDefaultWidth, settingsWinDefaultHeight, settingsWinMinWidth, settingsWinMinHeight
}

var (
	appVersion     = "1.0.0"
	settingsErrRe  = regexp.MustCompile(`(?i)API Key|HTTP 401|HTTP 402|HTTP 403|HTTP 404|配置|余额|额度|无权访问|模型暂不可用|切换其他模型|模型设置|可用模型|选择可用模型`)
	httpPrefixRe   = regexp.MustCompile(`(?i)^HTTP\s+\d+\s*[：:]\s*`)
	reqFailPrefRe  = regexp.MustCompile(`^请求失败[：:]\s*`)
)

func classifyErrorAction(msg string) uiapp.HudAction {
	if settingsErrRe.MatchString(msg) {
		return uiapp.HudActionSettings
	}
	return uiapp.HudActionRetry
}

// shortenHudError converts detailed provider/LLM diagnostics into concise 4-10
// char HUD labels so floating error pills stay compact and scannable while the
// Settings page retains full error explanations.
func shortenHudError(msg string) string {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return "请求失败"
	}
	switch {
	case strings.Contains(trimmed, "辅助功能"):
		return "需开启辅助功能"
	case strings.Contains(trimmed, "请先配置 API Key") || strings.Contains(trimmed, "请先填写 API Key"):
		return "请先配置 API Key"
	case strings.Contains(trimmed, "选择可用模型"):
		return "请先选择模型"
	case strings.Contains(trimmed, "401") || strings.Contains(trimmed, "无效或已过期"):
		return "API Key 无效"
	case strings.Contains(trimmed, "402") || strings.Contains(trimmed, "余额") || strings.Contains(trimmed, "额度不足"):
		return "账户余额不足"
	case strings.Contains(trimmed, "403") || strings.Contains(trimmed, "无权访问"):
		return "无权访问该模型"
	case strings.Contains(trimmed, "404") || strings.Contains(trimmed, "暂不可用"):
		return "当前模型不可用"
	case strings.Contains(trimmed, "429") || strings.Contains(trimmed, "过于频繁"):
		return "请求过于频繁"
	case strings.Contains(trimmed, "服务端暂时异常"):
		return "模型服务异常"
	case strings.Contains(trimmed, "Ollama"):
		return "未连接到 Ollama"
	case strings.Contains(trimmed, "超时"):
		return "请求超时"
	case strings.Contains(trimmed, "无法连接模型服务") || strings.Contains(trimmed, "网络或代理"):
		return "网络连接失败"
	case strings.Contains(trimmed, "空内容"):
		return "未返回有效内容"
	}

	cleaned := httpPrefixRe.ReplaceAllString(trimmed, "")
	cleaned = reqFailPrefRe.ReplaceAllString(cleaned, "")
	cleaned = strings.TrimRight(strings.TrimSpace(cleaned), "。.")
	if cleaned == "" {
		return "请求失败"
	}
	r := []rune(cleaned)
	if len(r) > 16 {
		return string(r[:15]) + "…"
	}
	return cleaned
}

func formatSecretError(err error) string {
	if err == nil {
		return ""
	}
	return "保存失败：" + err.Error()
}

func migrateLegacyDataDir(newDir, legacyDir string) {
	if newDir == "" || legacyDir == "" || newDir == legacyDir {
		return
	}
	if _, err := os.Stat(newDir); err == nil {
		return
	}
	info, err := os.Stat(legacyDir)
	if err != nil || !info.IsDir() {
		return
	}
	if err := os.MkdirAll(newDir, 0o700); err != nil {
		return
	}
	for _, name := range []string{"settings.json", "recents.json", "secrets.json"} {
		src := filepath.Join(legacyDir, name)
		data, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(newDir, name), data, 0o600)
	}
}

type lastFailedCapture struct {
	target  *osbridge.TargetWindow
	mode    osbridge.CaptureMode
	rawText string
	trimmed string
}

type hudAnchor struct {
	Point     mygo.Point
	HasPoint  bool
	DisplayID int64
}

func anchorFromTarget(t *osbridge.TargetWindow) *hudAnchor {
	if t == nil {
		return nil
	}
	return &hudAnchor{
		Point:     mygo.Point{X: t.AnchorX, Y: t.AnchorY},
		HasPoint:  t.AnchorX != 0 || t.AnchorY != 0,
		DisplayID: t.DisplayID,
	}
}

// selectHudDisplay picks the target monitor for the HUD:
// 1. Exact DisplayID match (HMONITOR on Windows, CGDirectDisplayID on macOS)
// 2. Nearest display to DIP anchor point (or cursor point)
// 3. Primary display fallback
func selectHudDisplay(anchor *hudAnchor, displays []mygo.Display, cursor mygo.Point) mygo.Display {
	if len(displays) == 0 {
		return mygo.Display{}
	}
	if anchor != nil && anchor.DisplayID != 0 {
		for _, d := range displays {
			if d.ID == anchor.DisplayID {
				return d
			}
		}
	}
	pt := cursor
	if anchor != nil && anchor.HasPoint {
		pt = anchor.Point
	}
	best := displays[0]
	bestDist := math.Inf(1)
	for _, d := range displays {
		b := d.Bounds
		dx := math.Max(math.Max(float64(b.X-pt.X), 0), float64(pt.X-(b.X+b.Width)))
		dy := math.Max(math.Max(float64(b.Y-pt.Y), 0), float64(pt.Y-(b.Y+b.Height)))
		if dist := dx*dx + dy*dy; dist < bestDist {
			best, bestDist = d, dist
		}
	}
	return best
}

type honeApp struct {
	platform   string // "windows" or "darwin" (can be overridden in preview mode)
	preview    previewConfig
	previewDir string

	st     *store.Store
	llmSvc *llm.Service
	bridge osbridge.Bridge

	tray         *mygo.Tray
	settingsWin  *mygo.Window
	settingsCtrl *uiapp.SettingsController

	hudWin  *mygo.Window
	hudCtrl *uiapp.HudController

	quitting atomic.Bool

	mu               sync.Mutex
	runningFlow      bool
	activeFlowID     uint64
	lastFailed       *lastFailedCapture
	fetchedProviders map[providers.ProviderID]bool
	fetchGen         map[providers.ProviderID]uint64
	keyCommitGen     uint64
	verifyCancel     context.CancelFunc
	activeShortcut   string
	hudHovered       bool
	hudPendingHide   bool
	hudAutoHideTimer *time.Timer
	hudExitTimer     *time.Timer
	hudAutoHideGen   uint64
	noticeTimer      *time.Timer
	noticeGen        uint64
	savedFlashTimer  *time.Timer
	savedFlashGen    uint64
	copiedFlashTimer *time.Timer
	copiedFlashGen   uint64
	lastHudAnchor    *hudAnchor
}

type previewConfig struct {
	enabled       bool
	mode          string // "settings" | "hud"
	page          string // "settings" | "model" | "about"
	platform      string // "windows" | "darwin"
	theme         string // "light" | "dark"
	width         int    // optional settings window content width override in preview
	height        int    // optional settings window content height override in preview
	dropdown      string // "" | "model" | "shortcut" | "provider"
	provider      string // "" | "deepseek" | "openai" | "qwen" | "openrouter" | "ollama"
	notice        string // "" | "saved" | "cleared" | custom text
	verifyError   string
	accessibility string // "" | "granted" | "missing"
	recording     bool
	noKey         bool
	fetching      bool
	emptyModels   bool
	hudKind       string // "polishing" | "done" | "error" | "undone" | "info"
	hudMessage    string
	hudAction     string
	capturePath   string
	stayOpen      bool
}

func main() {
	var pv previewConfig
	flag.BoolVar(&pv.enabled, "preview", false, "run in visual preview / capture mode")
	flag.StringVar(&pv.mode, "preview-mode", "settings", "preview target: settings or hud")
	flag.StringVar(&pv.page, "preview-page", "settings", "settings page in preview: settings, model, or about")
	flag.StringVar(&pv.platform, "preview-platform", "", "override platform visual style: windows or darwin")
	flag.StringVar(&pv.theme, "preview-theme", "", "override theme: light or dark")
	flag.IntVar(&pv.width, "preview-width", 0, "override settings window width in preview (0 = platform default)")
	flag.IntVar(&pv.height, "preview-height", 0, "override settings window height in preview (0 = platform default)")
	flag.StringVar(&pv.dropdown, "preview-dropdown", "", "open dropdown in preview: model, shortcut, or provider")
	flag.StringVar(&pv.provider, "preview-provider", "", "override provider in preview: deepseek, openai, qwen, openrouter, ollama")
	flag.StringVar(&pv.notice, "preview-notice", "", "show inline key notice in preview: saved, cleared, or custom text")
	flag.StringVar(&pv.verifyError, "preview-verify-error", "", "show verifyError + force-save in preview")
	flag.StringVar(&pv.accessibility, "preview-accessibility", "", "override macOS accessibility pill: granted or missing")
	flag.BoolVar(&pv.recording, "preview-recording", false, "show shortcut recorder active state in preview")
	flag.BoolVar(&pv.noKey, "preview-no-key", false, "unconfigured preview: no API key and empty model list")
	flag.BoolVar(&pv.fetching, "preview-fetching", false, "show fetching-models spinner state in preview")
	flag.BoolVar(&pv.emptyModels, "preview-empty-models", false, "keep real model list empty (e.g. Ollama empty or retry state)")
	flag.StringVar(&pv.hudKind, "preview-hud-kind", "done", "hud state in preview: polishing, done, error, undone, info")
	flag.StringVar(&pv.hudMessage, "preview-hud-msg", "已润色", "hud message in preview")
	flag.StringVar(&pv.hudAction, "preview-hud-action", "", "hud error action: retry, settings, accessibility")
	flag.StringVar(&pv.capturePath, "preview-out", "", "save CapturePage PNG to path and exit")
	flag.BoolVar(&pv.stayOpen, "preview-stay", false, "keep preview window open")
	flag.Parse()

	mygo.App.SetName("Reword")
	mygo.App.SetVersion(appVersion)

	if runtime.GOOS == "darwin" {
		// Explicit macOS application menu ensures native Edit roles (Cmd+V/C/X/A/Z)
		// work reliably inside Settings text inputs without extraneous View/DevTools menus.
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu},
			{Role: mygo.RoleFileMenu},
			{Role: mygo.RoleEditMenu},
		}))
	}

	if !pv.enabled {
		if !mygo.App.RequestSingleInstanceLock() {
			return
		}
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}

	effectivePlatform := runtime.GOOS
	if pv.enabled && (pv.platform == "windows" || pv.platform == "darwin") {
		effectivePlatform = pv.platform
	}

	app := &honeApp{
		platform:         effectivePlatform,
		preview:          pv,
		fetchedProviders: make(map[providers.ProviderID]bool),
		fetchGen:         make(map[providers.ProviderID]uint64),
	}

	if err := app.initCore(); err != nil {
		log.Fatalf("reword init failed: %v", err)
	}

	// Apply saved theme source before Run so initial windows render in the right appearance immediately.
	app.applyThemeSource(app.st.GetSettings().Theme)
	if pv.enabled {
		switch pv.theme {
		case "light":
			mygo.Theme.SetSource(mygo.ThemeLight)
		case "dark":
			mygo.Theme.SetSource(mygo.ThemeDark)
		}
	}

	mygo.App.OnWindowAllClosed(func() {
		// Resident tray app: closing Settings must NOT exit Reword.
		if pv.enabled && !pv.stayOpen {
			mygo.App.Quit()
		}
	})

	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		app.showSettingsWindow(false)
	})

	mygo.App.OnActivate(func(_ bool) {
		if !pv.enabled {
			app.showSettingsWindow(false)
		}
	})

	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		app.quitting.Store(true)
		app.cancelKeyCommit()
		app.stopAllTimers()
		app.llmSvc.CancelActive()
		mygo.GlobalShortcut.UnregisterAll()
		if app.bridge != nil {
			app.bridge.Dispose()
		}
	})

	mygo.App.OnQuitCanceled(func() {
		app.quitting.Store(false)
	})

	mygo.App.OnWillQuit(func(_ *mygo.QuitEvent) {
		if app.tray != nil {
			app.tray.Destroy()
		}
		if app.previewDir != "" {
			_ = os.RemoveAll(app.previewDir)
			app.previewDir = ""
		}
	})

	mygo.App.WhenReady(app.onReady)

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (a *honeApp) initCore() error {
	var dataDir string
	var secrets store.SecretStore

	if a.preview.enabled {
		dir, err := os.MkdirTemp("", "reword-preview-*")
		if err != nil {
			return err
		}
		dataDir = dir
		a.previewDir = dir
		secrets = store.NewMemorySecretStore()
	} else {
		if custom := os.Getenv("REWORD_DATA_DIR"); custom != "" {
			dataDir = custom
		} else if legacyCustom := os.Getenv("HONE_DATA_DIR"); legacyCustom != "" {
			dataDir = legacyCustom
		} else {
			cfgDir, err := os.UserConfigDir()
			if err != nil {
				cfgDir = "."
			}
			dataDir = filepath.Join(cfgDir, "reword")
			migrateLegacyDataDir(dataDir, filepath.Join(cfgDir, "hone-mygo"))
		}
		secrets = store.NewFileSecretStore(filepath.Join(dataDir, "secrets.json"))
	}

	st, err := store.New(dataDir, a.platform, secrets)
	if err != nil {
		return err
	}
	a.st = st

	if a.preview.enabled {
		pid := providers.DefaultProviderID
		if a.preview.provider != "" && providers.IsValid(a.preview.provider) {
			pid = providers.ProviderID(a.preview.provider)
			_, _ = a.st.UpdateAPIConfig(store.APIConfigPatch{ProviderID: &pid})
		}
		spec := providers.Get(pid)
		if spec.RequiresKey && !a.preview.noKey && a.preview.verifyError == "" {
			sampleKey := "sk-4f8899aabbccddeec96f"
			_, _ = a.st.UpdateAPIConfig(store.APIConfigPatch{APIKey: &sampleKey})
		}
		if !a.preview.noKey && !a.preview.fetching && !a.preview.emptyModels && a.preview.verifyError == "" {
			_, _ = a.st.UpdateProviderModels(pid, previewSampleModels(pid))
		}
		if a.preview.theme == "light" {
			th := store.ThemeLight
			_, _ = a.st.UpdateSettings(store.SettingsPatch{Theme: &th})
		} else if a.preview.theme == "dark" {
			th := store.ThemeDark
			_, _ = a.st.UpdateSettings(store.SettingsPatch{Theme: &th})
		}
	}

	var opts []llm.Option
	if override := os.Getenv("REWORD_TEST_BASE_URL"); override != "" {
		opts = append(opts, llm.WithBaseURLOverride(override))
	} else if legacyOverride := os.Getenv("HONE_TEST_BASE_URL"); legacyOverride != "" {
		opts = append(opts, llm.WithBaseURLOverride(legacyOverride))
	}
	a.llmSvc = llm.NewService(a.st, opts...)
	if !a.preview.enabled {
		a.bridge = osbridge.New()
	}
	return nil
}

func (a *honeApp) onReady() {
	mygo.Theme.OnUpdated(func() {
		a.syncResolvedTheme()
	})

	if a.preview.enabled {
		a.runPreview()
		return
	}

	// Reconcile saved LaunchAtLogin flag with actual OS login item state so UI never lies
	// if the user toggled Reword in Windows Task Manager or macOS System Settings.
	a.syncLaunchAtLoginFromOS()

	a.initTray()
	a.createSettingsWindow()
	a.createHudWindow()
	a.syncResolvedTheme()

	cfg := a.st.GetSettings()
	a.applyShortcut(cfg.Shortcut)

	// Open Settings once on first launch when API key is not configured yet.
	if !cfg.OnboardingDismissed && !cfg.API.HasAPIKey {
		a.showSettingsWindow(true)
	}
}

func (a *honeApp) runPreview() {
	if a.preview.mode == "hud" {
		a.createHudWindow()
		a.syncResolvedTheme()
		state := uiapp.HudState{
			Kind:    uiapp.HudKind(a.preview.hudKind),
			Message: a.preview.hudMessage,
			Action:  uiapp.HudAction(a.preview.hudAction),
		}
		a.showHud(state, nil, 0)
		if a.preview.capturePath != "" {
			go func() {
				time.Sleep(420 * time.Millisecond)
				pngBytes, err := a.hudWin.CapturePage()
				if err == nil && len(pngBytes) > 0 {
					_ = os.WriteFile(a.preview.capturePath, pngBytes, 0o644)
				}
				if !a.preview.stayOpen {
					mygo.App.Quit()
				}
			}()
		}
		return
	}

	a.createSettingsWindow()
	a.syncResolvedTheme()

	switch a.preview.accessibility {
	case "missing":
		a.settingsCtrl.AccessibilityGranted = false
	case "granted":
		a.settingsCtrl.AccessibilityGranted = true
	}

	switch a.preview.notice {
	case "saved":
		a.settingsCtrl.JustSavedKey = true
		a.settingsCtrl.Notice = &uiapp.KeyNotice{Text: "已保存"}
	case "cleared":
		a.settingsCtrl.Notice = &uiapp.KeyNotice{Text: "已清除", CanUndoKey: true}
	default:
		if a.preview.notice != "" {
			a.settingsCtrl.Notice = &uiapp.KeyNotice{Text: a.preview.notice}
		}
	}

	if a.preview.verifyError != "" {
		a.settingsCtrl.VerifyError = a.preview.verifyError
		a.settingsCtrl.KeyDraft = "sk-invalid-key-preview"
		a.settingsCtrl.KeyDirty = true
	}

	if a.preview.fetching {
		a.settingsCtrl.FetchingModels = true
	}

	switch a.preview.page {
	case "about":
		a.settingsCtrl.OpenAbout(false)
	case "model":
		a.settingsCtrl.OpenModel(false)
	}

	if a.preview.recording {
		a.settingsCtrl.SetRecording(true)
	}

	switch a.preview.dropdown {
	case "model":
		a.settingsCtrl.OpenModel(false)
		a.settingsCtrl.ModelMenuOpen = true
	case "shortcut":
		a.settingsCtrl.ShortcutMenuOpen = true
	case "provider":
		a.settingsCtrl.OpenModel(false)
		a.settingsCtrl.ProviderMenuOpen = true
	}

	a.settingsWin.Show()
	a.settingsWin.Invalidate()

	if a.preview.capturePath != "" {
		go func() {
			time.Sleep(450 * time.Millisecond)
			pngBytes, err := a.settingsWin.CapturePage()
			if err == nil && len(pngBytes) > 0 {
				_ = os.WriteFile(a.preview.capturePath, pngBytes, 0o644)
			}
			if !a.preview.stayOpen {
				mygo.App.Quit()
			}
		}()
	}
}

func (a *honeApp) stopAllTimers() {
	a.mu.Lock()
	if a.hudAutoHideTimer != nil {
		a.hudAutoHideTimer.Stop()
		a.hudAutoHideTimer = nil
	}
	if a.hudExitTimer != nil {
		a.hudExitTimer.Stop()
		a.hudExitTimer = nil
	}
	a.hudAutoHideGen++
	if a.noticeTimer != nil {
		a.noticeTimer.Stop()
		a.noticeTimer = nil
	}
	a.noticeGen++
	if a.savedFlashTimer != nil {
		a.savedFlashTimer.Stop()
		a.savedFlashTimer = nil
	}
	a.savedFlashGen++
	if a.copiedFlashTimer != nil {
		a.copiedFlashTimer.Stop()
		a.copiedFlashTimer = nil
	}
	a.copiedFlashGen++
	a.mu.Unlock()
}

// ==================== Theme Sync ====================

func (a *honeApp) applyThemeSource(pref store.ThemePreference) {
	switch pref {
	case store.ThemeLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case store.ThemeDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (a *honeApp) isDarkResolved() bool {
	if a.preview.enabled {
		if a.preview.theme == "dark" {
			return true
		}
		if a.preview.theme == "light" {
			return false
		}
	}
	return mygo.Theme.IsDark()
}

func (a *honeApp) syncResolvedTheme() {
	dark := a.isDarkResolved()
	if a.settingsCtrl != nil {
		a.settingsCtrl.Dark = dark
	}
	if a.settingsWin != nil {
		if dark {
			a.settingsWin.SetWindowButtonsTheme(mygo.ThemeDark)
		} else {
			a.settingsWin.SetWindowButtonsTheme(mygo.ThemeLight)
		}
		a.settingsWin.Invalidate()
	}
	if a.hudCtrl != nil {
		a.hudCtrl.Dark = dark
	}
	if a.hudWin != nil {
		a.hudWin.Invalidate()
	}
}

// ==================== Tray ====================

func (a *honeApp) initTray() {
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "reword-main-tray",
		Icon:           icons.TrayIconPNG(),
		IconIsTemplate: runtime.GOOS == "darwin",
		ToolTip:        "辞达",
	})
	if err != nil {
		log.Printf("tray init failed: %v", err)
		return
	}
	a.tray = tray
	if runtime.GOOS == "windows" {
		// On Windows, MyGo automatically pops up t.menu on right-click (wmRButtonUp),
		// so only register OnClick for opening Settings on primary left-click.
		tray.OnClick(func() { a.showSettingsWindow(false) })
	}
	a.refreshTrayMenu()
}

func (a *honeApp) refreshTrayMenu() {
	if a.tray == nil {
		return
	}
	cfg := a.st.GetSettings()

	spec := providers.Get(cfg.API.ProviderID)
	modelLabel := strings.TrimSpace(cfg.API.Model)
	if spec.RequiresKey && !cfg.API.HasAPIKey {
		modelLabel = "未配密钥"
	} else if modelLabel == "" {
		modelLabel = "未选择模型"
	}
	scText := shortcut.FormatDisplay(cfg.Shortcut, a.platform)

	menu := mygo.NewMenu([]*mygo.MenuItem{
		{Label: "快捷键：" + scText, Disabled: true},
		{Label: "模型：" + modelLabel, Disabled: true},
		mygo.Separator(),
		{
			Label: "最近记录",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.showRecentsWindow() },
		},
		{
			Label: "设置",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.showSettingsWindow(false) },
		},
		mygo.Separator(),
		{
			Label: "关于辞达",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.showAboutWindow() },
		},
		{
			Label: "退出辞达",
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	})
	a.tray.SetMenu(menu)
}

// ==================== Settings Window ====================

func (a *honeApp) createSettingsWindow() {
	cfg := a.st.GetSettings()
	ctrl := uiapp.NewSettingsController(a.platform, cfg)
	ctrl.Version = appVersion
	ctrl.Dark = a.isDarkResolved()
	ctrl.Recents = a.st.GetRecents()
	if a.bridge != nil {
		ctrl.AccessibilityGranted = a.bridge.IsAccessibilityGranted()
		ctrl.ScreenCaptureGranted = a.bridge.IsScreenCaptureGranted()
	} else {
		ctrl.AccessibilityGranted = true
	}

	ctrl.Callbacks = uiapp.SettingsCallbacks{
		OnShortcutChange: func(acc string) {
			updated, _ := a.st.UpdateSettings(store.SettingsPatch{Shortcut: &acc})
			ctrl.Settings = updated
			if !a.preview.enabled {
				a.applyShortcut(acc)
			}
			a.refreshTrayMenu()
			a.settingsWin.Invalidate()
		},
		OnRecordingChange: func(recording bool) {
			if a.preview.enabled {
				return
			}
			if recording {
				a.suspendShortcuts()
			} else {
				a.applyShortcut(a.st.GetSettings().Shortcut)
			}
		},
		OnProviderChange: func(next providers.ProviderID) {
			a.cancelKeyCommit()
			a.clearKeyNotice()
			a.clearSavedFlash()
			spec := providers.Get(next)
			// Omit Model so store.UpdateAPIConfig restores per-provider ModelByProvider
			// & ModelsByProvider memory cleanly (empty for unconfigured providers).
			updated, _ := a.st.UpdateAPIConfig(store.APIConfigPatch{
				ProviderID: &next,
			})
			ctrl.Settings = updated
			ctrl.VerifyingKey = false
			ctrl.VerifyError = ""
			ctrl.FetchingModels = false
			ctrl.ResetKeyEditor()
			if !spec.RequiresKey || updated.API.HasAPIKey {
				showSpin := len(updated.API.Models) == 0
				if showSpin {
					ctrl.FetchingModels = true
				}
				go a.refreshModelsSilently(next, true, showSpin)
			}
			a.refreshTrayMenu()
			a.settingsWin.Invalidate()
		},
		OnModelChange: func(model string) {
			pid := ctrl.Settings.API.ProviderID
			updated, _ := a.st.UpdateAPIConfig(store.APIConfigPatch{
				ProviderID: &pid,
				Model:      &model,
			})
			ctrl.Settings = updated
			a.refreshTrayMenu()
			a.settingsWin.Invalidate()
		},
		OnModelDropdownOpen: func(pid providers.ProviderID) {
			spec := providers.Get(pid)
			if !spec.RequiresKey || ctrl.Settings.API.HasAPIKey {
				go a.refreshModelsSilently(pid, false, len(a.st.GetModelsForProvider(pid)) == 0)
			}
		},
		OnRefreshModels: func(pid providers.ProviderID) {
			spec := providers.Get(pid)
			if !spec.RequiresKey || ctrl.Settings.API.HasAPIKey {
				ctrl.FetchingModels = true
				a.settingsWin.Invalidate()
				go a.refreshModelsSilently(pid, true, true)
			}
		},
		OnCommitAPIKey: func(pid providers.ProviderID, model, rawKey string, skipVerify bool) {
			a.commitAPIKeyAsync(pid, model, rawKey, skipVerify)
		},
		OnClearAPIKey: func(pid providers.ProviderID) {
			a.cancelKeyCommit()
			a.clearSavedFlash()
			a.invalidateModelFetch(pid)
			updated, err := a.st.SaveAPIKeyForProvider(pid, "")
			if err != nil {
				ctrl.VerifyingKey = false
				ctrl.VerifyError = formatSecretError(err)
				a.settingsWin.Invalidate()
				return
			}
			ctrl.Settings = updated
			ctrl.ResetKeyEditor()
			ctrl.VerifyingKey = false
			ctrl.FetchingModels = false
			ctrl.VerifyError = ""
			delete(ctrl.RemoteModels, pid)
			a.showKeyNotice("已清除", false, true, 5200*time.Millisecond)
			a.refreshTrayMenu()
			a.settingsWin.Invalidate()
		},
		OnUndoClearAPIKey: func() {
			a.cancelKeyCommit()
			updated, restored, err := a.st.UndoClearAPIKey()
			if err != nil {
				a.showKeyNotice(formatSecretError(err), true, false, 3600*time.Millisecond)
				a.settingsWin.Invalidate()
				return
			}
			if restored {
				ctrl.Settings = updated
				ctrl.VerifyError = ""
				pid := updated.API.ProviderID
				if len(updated.API.Models) > 0 {
					ctrl.RemoteModels[pid] = updated.API.Models
				}
				a.showKeyNotice("已恢复", false, false, 2400*time.Millisecond)
				a.refreshTrayMenu()
				a.settingsWin.Invalidate()
				if !providers.Get(pid).RequiresKey || updated.API.HasAPIKey {
					go a.refreshModelsSilently(pid, true, len(updated.API.Models) == 0)
				}
			}
		},
		OnRevealAPIKey: func(pid providers.ProviderID) string {
			return a.st.GetAPIKey(pid)
		},
		OnThemeChange: func(theme store.ThemePreference) {
			updated, _ := a.st.UpdateSettings(store.SettingsPatch{Theme: &theme})
			ctrl.Settings = updated
			a.applyThemeSource(theme)
			a.syncResolvedTheme()
		},
		OnRestoreClipChange: func(v bool) {
			updated, _ := a.st.UpdateSettings(store.SettingsPatch{RestoreClipboardAfterPaste: &v})
			ctrl.Settings = updated
			a.settingsWin.Invalidate()
		},
		OnScreenContextChange: func(v bool) {
			updated, _ := a.st.UpdateSettings(store.SettingsPatch{ScreenContext: &v})
			ctrl.Settings = updated
			if a.bridge != nil {
				ctrl.ScreenCaptureGranted = a.bridge.IsScreenCaptureGranted()
			}
			a.settingsWin.Invalidate()
		},
		OnLaunchAtLogin: func(v bool) {
			a.setLaunchAtLogin(v)
		},
		OnOpenAccessibility: func() {
			if a.bridge != nil {
				a.bridge.OpenAccessibilitySettings()
			}
		},
		OnOpenScreenCapture: func() {
			if a.bridge != nil {
				a.bridge.OpenScreenCaptureSettings()
			}
		},
		OnCopyRecent: func(key string, text string) {
			mygo.Clipboard.WriteText(text)
			a.mu.Lock()
			if a.copiedFlashTimer != nil {
				a.copiedFlashTimer.Stop()
			}
			a.copiedFlashGen++
			gen := a.copiedFlashGen
			a.copiedFlashTimer = time.AfterFunc(1400*time.Millisecond, func() {
				if a.quitting.Load() {
					return
				}
				mygo.RunOnMain(func() {
					a.mu.Lock()
					ok := a.copiedFlashGen == gen
					a.mu.Unlock()
					if ok && a.settingsCtrl != nil && a.settingsCtrl.CopiedRecentKey == key {
						a.settingsCtrl.CopiedRecentKey = ""
						if a.settingsWin != nil {
							a.settingsWin.Invalidate()
						}
					}
				})
			})
			a.mu.Unlock()
			if a.settingsWin != nil {
				a.settingsWin.Invalidate()
			}
		},
		OnClearRecents: func() {
			_ = a.st.ClearRecents()
			ctrl.Recents = nil
			ctrl.CopiedRecentKey = ""
			if a.settingsWin != nil {
				a.settingsWin.Invalidate()
			}
		},
		OnHideWindow: func() {
			if a.settingsCtrl != nil {
				a.settingsCtrl.SetRecording(false)
			}
			if a.settingsWin != nil {
				a.settingsWin.Hide()
			}
		},
	}

	a.settingsCtrl = ctrl

	defW, defH, minW, minH := settingsWindowDimensions(a.platform)
	initW, initH := defW, defH
	if a.preview.enabled {
		if a.preview.width > 0 {
			initW = a.preview.width
		}
		if a.preview.height > 0 {
			initH = a.preview.height
		}
	}

	opts := mygo.WindowOptions{
		Title:             "辞达",
		Width:             initW,
		Height:            initH,
		MinWidth:          minW,
		MinHeight:         minH,
		UseContentSize:    true,
		Hidden:            true,
		DisableResize:     false,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Content:           ui.View(ctrl.View),
	}

	if a.platform == "darwin" && runtime.GOOS == "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHiddenInset
		opts.TrafficLightPosition = &mygo.Point{X: 16, Y: 14}
	} else if a.platform == "darwin" {
		// Cross-platform macOS visual preview running on Windows
		opts.Frameless = true
		opts.CornerRadius = 14
	} else {
		// Frameless + CornerRadius + VibrancyMica uses bottom-up glass margins on Win11
		// so DWM renders authentic Mica + rounded corners + drop shadow without ghost caption buttons.
		opts.Frameless = true
		opts.CornerRadius = 8
		if runtime.GOOS == "windows" {
			opts.Vibrancy = mygo.VibrancyMica
		}
	}

	a.settingsWin = mygo.NewWindow(opts)
	osbridge.ApplyWindowAppIcon(a.settingsWin.NativeHandle())
	a.settingsWin.OnFocus(func() {
		if a.preview.enabled {
			return
		}
		a.refreshSystemStatusInSettings()
	})
	a.settingsWin.OnClose(func(e *mygo.CloseEvent) {
		if a.quitting.Load() || a.preview.enabled {
			return
		}
		e.PreventDefault()
		a.settingsCtrl.SetRecording(false)
		a.settingsWin.Hide()
		if !a.st.GetSettings().OnboardingDismissed {
			t := true
			_, _ = a.st.UpdateSettings(store.SettingsPatch{OnboardingDismissed: &t})
		}
	})
}

// refreshSystemStatusInSettings re-checks macOS Accessibility permission (auto-restarting
// any double-tap watcher that was waiting on permission) and OS LaunchAtLogin state.
func (a *honeApp) refreshSystemStatusInSettings() {
	if a.settingsCtrl == nil {
		return
	}
	changed := false
	if a.bridge != nil {
		granted := a.bridge.IsAccessibilityGranted()
		if granted != a.settingsCtrl.AccessibilityGranted {
			a.settingsCtrl.AccessibilityGranted = granted
			changed = true
			if granted && !a.settingsCtrl.ShortcutStatus.Registered {
				a.applyShortcut(a.st.GetSettings().Shortcut)
			}
		}
		screenGranted := a.bridge.IsScreenCaptureGranted()
		if screenGranted != a.settingsCtrl.ScreenCaptureGranted {
			a.settingsCtrl.ScreenCaptureGranted = screenGranted
			changed = true
		}
	}
	if a.syncLaunchAtLoginFromOS() {
		changed = true
	}
	if changed && a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
}

func (a *honeApp) showSettingsWindow(focusKey bool) {
	if a.settingsWin == nil || a.settingsCtrl == nil {
		return
	}
	mygo.RunOnMain(func() {
		if !a.preview.enabled {
			a.refreshSystemStatusInSettings()
		}
		a.settingsCtrl.Settings = a.st.GetSettings()
		a.settingsCtrl.Recents = a.st.GetRecents()
		if focusKey {
			a.settingsCtrl.OpenModel(true)
			a.settingsCtrl.FocusAPIKey()
		} else {
			a.settingsCtrl.BackToSettings()
		}
		a.settingsWin.Show()
		a.settingsWin.Focus()
		a.settingsWin.Invalidate()

		cfg := a.settingsCtrl.Settings
		spec := providers.Get(cfg.API.ProviderID)
		if !spec.RequiresKey || cfg.API.HasAPIKey {
			showSpin := len(cfg.API.Models) == 0
			if showSpin {
				a.settingsCtrl.FetchingModels = true
				a.settingsWin.Invalidate()
			}
			go a.refreshModelsSilently(cfg.API.ProviderID, false, showSpin)
		}
	})
}

func (a *honeApp) showAboutWindow() {
	if a.settingsWin == nil || a.settingsCtrl == nil {
		return
	}
	mygo.RunOnMain(func() {
		if !a.preview.enabled {
			a.refreshSystemStatusInSettings()
		}
		a.settingsCtrl.Settings = a.st.GetSettings()
		a.settingsCtrl.Recents = a.st.GetRecents()
		a.settingsCtrl.OpenAbout(true)
		a.settingsWin.Show()
		a.settingsWin.Focus()
		a.settingsWin.Invalidate()
	})
}

func (a *honeApp) showRecentsWindow() {
	if a.settingsWin == nil || a.settingsCtrl == nil {
		return
	}
	mygo.RunOnMain(func() {
		a.settingsCtrl.Settings = a.st.GetSettings()
		a.settingsCtrl.Recents = a.st.GetRecents()
		a.settingsCtrl.OpenRecents(true)
		a.settingsWin.Show()
		a.settingsWin.Focus()
		a.settingsWin.Invalidate()
	})
}

func (a *honeApp) syncRecentsInSettings() {
	if a.settingsCtrl == nil {
		return
	}
	recents := a.st.GetRecents()
	mygo.RunOnMain(func() {
		if a.settingsCtrl != nil {
			a.settingsCtrl.Recents = recents
			if a.settingsWin != nil {
				a.settingsWin.Invalidate()
			}
		}
	})
}

func (a *honeApp) syncLaunchAtLoginFromOS() bool {
	if a.preview.enabled {
		return false
	}
	actual := mygo.App.OpenAtLogin()
	cfg := a.st.GetSettings()
	if actual == cfg.LaunchAtLogin {
		return false
	}
	updated, _ := a.st.UpdateSettings(store.SettingsPatch{LaunchAtLogin: &actual})
	if a.settingsCtrl != nil {
		a.settingsCtrl.Settings = updated
	}
	a.refreshTrayMenu()
	return true
}

func (a *honeApp) setLaunchAtLogin(enabled bool) {
	effective := enabled
	if !a.preview.enabled {
		if err := mygo.App.SetOpenAtLogin(enabled); err != nil {
			log.Printf("set open at login (%v) failed: %v", enabled, err)
			effective = mygo.App.OpenAtLogin()
		}
	}
	updated, _ := a.st.UpdateSettings(store.SettingsPatch{LaunchAtLogin: &effective})
	if a.settingsCtrl != nil {
		a.settingsCtrl.Settings = updated
	}
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
	a.refreshTrayMenu()
}

func (a *honeApp) clearKeyNotice() {
	a.mu.Lock()
	if a.noticeTimer != nil {
		a.noticeTimer.Stop()
		a.noticeTimer = nil
	}
	a.noticeGen++
	a.mu.Unlock()
	if a.settingsCtrl != nil {
		a.settingsCtrl.Notice = nil
	}
}

func (a *honeApp) showKeyNotice(text string, isErr bool, canUndo bool, dur time.Duration) {
	a.mu.Lock()
	if a.noticeTimer != nil {
		a.noticeTimer.Stop()
	}
	a.noticeGen++
	gen := a.noticeGen
	a.noticeTimer = time.AfterFunc(dur, func() {
		if a.settingsWin != nil {
			a.settingsWin.Update(func() {
				a.mu.Lock()
				current := a.noticeGen == gen
				a.mu.Unlock()
				if current {
					a.settingsCtrl.Notice = nil
				}
			})
		}
	})
	a.mu.Unlock()

	if a.settingsCtrl != nil {
		a.settingsCtrl.Notice = &uiapp.KeyNotice{
			Text:       text,
			IsError:    isErr,
			CanUndoKey: canUndo,
		}
	}
}

func (a *honeApp) clearSavedFlash() {
	a.mu.Lock()
	if a.savedFlashTimer != nil {
		a.savedFlashTimer.Stop()
		a.savedFlashTimer = nil
	}
	a.savedFlashGen++
	if a.copiedFlashTimer != nil {
		a.copiedFlashTimer.Stop()
		a.copiedFlashTimer = nil
	}
	a.copiedFlashGen++
	a.mu.Unlock()
	if a.settingsCtrl != nil {
		a.settingsCtrl.JustSavedKey = false
	}
}

func (a *honeApp) flashKeySaved() {
	a.mu.Lock()
	if a.savedFlashTimer != nil {
		a.savedFlashTimer.Stop()
	}
	a.savedFlashGen++
	gen := a.savedFlashGen
	a.savedFlashTimer = time.AfterFunc(1800*time.Millisecond, func() {
		if a.settingsWin != nil {
			a.settingsWin.Update(func() {
				a.mu.Lock()
				current := a.savedFlashGen == gen
				a.mu.Unlock()
				if current {
					a.settingsCtrl.JustSavedKey = false
				}
			})
		}
	})
	a.mu.Unlock()
	if a.settingsCtrl != nil {
		a.settingsCtrl.JustSavedKey = true
	}
}

func (a *honeApp) invalidateModelFetch(pid providers.ProviderID) {
	a.mu.Lock()
	delete(a.fetchedProviders, pid)
	a.fetchGen[pid]++
	a.mu.Unlock()
}

func previewSampleModels(pid providers.ProviderID) []string {
	switch pid {
	case providers.ProviderOpenAI:
		return []string{"gpt-4.1-mini", "gpt-4.1", "gpt-4o-mini", "gpt-4o"}
	case providers.ProviderQwen:
		return []string{"qwen-plus", "qwen-turbo", "qwen-max"}
	case providers.ProviderOpenRouter:
		return []string{"google/gemini-2.5-flash", "openai/gpt-4.1-mini", "anthropic/claude-sonnet-4"}
	case providers.ProviderOllama:
		return []string{"qwen3:8b", "deepseek-r1:8b", "llama3.1:8b"}
	default:
		return []string{"deepseek-chat", "deepseek-reasoner"}
	}
}

func (a *honeApp) refreshModelsSilently(pid providers.ProviderID, force bool, showSpinner bool) {
	a.mu.Lock()
	if !force && a.fetchedProviders[pid] {
		a.mu.Unlock()
		if showSpinner && a.settingsWin != nil {
			a.settingsWin.Update(func() {
				if a.settingsCtrl.Settings.API.ProviderID == pid {
					a.settingsCtrl.FetchingModels = false
				}
			})
		}
		return
	}
	a.fetchedProviders[pid] = true
	a.fetchGen[pid]++
	gen := a.fetchGen[pid]
	a.mu.Unlock()

	if showSpinner && a.settingsWin != nil {
		a.settingsWin.Update(func() {
			a.mu.Lock()
			stillCurrent := a.fetchGen[pid] == gen
			a.mu.Unlock()
			if stillCurrent && a.settingsCtrl.Settings.API.ProviderID == pid {
				a.settingsCtrl.FetchingModels = true
			}
		})
	}

	res := a.llmSvc.TestConnection(llm.TestParams{ProviderID: pid})

	a.mu.Lock()
	stale := a.fetchGen[pid] != gen
	if !stale && !(res.OK && len(res.Models) > 0) {
		delete(a.fetchedProviders, pid)
	}
	a.mu.Unlock()

	if stale {
		return
	}

	shouldSyncModels := res.OK && (len(res.Models) > 0 || !providers.Get(pid).RequiresKey)
	if shouldSyncModels {
		_, _ = a.st.UpdateProviderModels(pid, res.Models)
	}

	if a.settingsWin != nil {
		a.settingsWin.Update(func() {
			a.mu.Lock()
			stillCurrent := a.fetchGen[pid] == gen
			a.mu.Unlock()
			if !stillCurrent {
				return
			}
			if shouldSyncModels {
				a.settingsCtrl.RemoteModels[pid] = res.Models
				a.settingsCtrl.Settings = a.st.GetSettings()
				a.refreshTrayMenu()
			}
			if a.settingsCtrl.Settings.API.ProviderID == pid {
				a.settingsCtrl.FetchingModels = false
			}
		})
	}
}

func (a *honeApp) beginKeyCommit() (uint64, context.Context) {
	ctx, cancel := context.WithCancel(context.Background())
	a.mu.Lock()
	prev := a.verifyCancel
	a.verifyCancel = cancel
	a.keyCommitGen++
	gen := a.keyCommitGen
	a.mu.Unlock()
	if prev != nil {
		prev()
	}
	return gen, ctx
}

func (a *honeApp) cancelKeyCommit() {
	a.mu.Lock()
	prev := a.verifyCancel
	a.verifyCancel = nil
	a.keyCommitGen++
	a.mu.Unlock()
	if prev != nil {
		prev()
	}
}

func (a *honeApp) isKeyCommitCurrent(gen uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.keyCommitGen == gen
}

func (a *honeApp) commitAPIKeyAsync(pid providers.ProviderID, model, rawKey string, skipVerify bool) {
	gen, ctx := a.beginKeyCommit()
	a.clearKeyNotice()
	a.clearSavedFlash()
	a.settingsCtrl.VerifyingKey = true
	a.settingsCtrl.VerifyError = ""
	a.settingsWin.Invalidate()

	go func() {
		var fetchedModels []string
		if !skipVerify {
			res := a.llmSvc.TestConnectionContext(ctx, llm.TestParams{
				ProviderID: pid,
				Model:      model,
				APIKey:     rawKey,
			})
			if !a.isKeyCommitCurrent(gen) {
				return
			}
			if !res.OK {
				if a.settingsWin != nil {
					a.settingsWin.Update(func() {
						if !a.isKeyCommitCurrent(gen) {
							return
						}
						a.settingsCtrl.VerifyingKey = false
						a.settingsCtrl.VerifyError = res.Message
					})
				}
				return
			}
			fetchedModels = res.Models
		}

		if !a.isKeyCommitCurrent(gen) {
			return
		}

		_, err := a.st.SaveAPIKeyForProvider(pid, rawKey)
		if err == nil && len(fetchedModels) > 0 {
			_, _ = a.st.UpdateProviderModels(pid, fetchedModels)
			a.mu.Lock()
			a.fetchedProviders[pid] = true
			a.fetchGen[pid]++
			a.mu.Unlock()
		}
		updated := a.st.GetSettings()

		if a.settingsWin != nil {
			a.settingsWin.Update(func() {
				if !a.isKeyCommitCurrent(gen) {
					a.refreshTrayMenu()
					return
				}
				a.settingsCtrl.VerifyingKey = false
				if err != nil {
					a.settingsCtrl.VerifyError = formatSecretError(err)
					return
				}
				if len(fetchedModels) > 0 {
					a.settingsCtrl.RemoteModels[pid] = fetchedModels
				}
				a.settingsCtrl.FetchingModels = false
				a.settingsCtrl.Settings = updated
				a.settingsCtrl.ResetKeyEditor()
				a.settingsCtrl.VerifyError = ""
				a.flashKeySaved()
				a.showKeyNotice("已保存", false, false, 2400*time.Millisecond)
				a.refreshTrayMenu()
				if skipVerify && len(updated.API.Models) == 0 {
					a.settingsCtrl.FetchingModels = true
					go a.refreshModelsSilently(pid, true, true)
				}
			})
		}
	}()
}

// ==================== Floating HUD Window ====================

func (a *honeApp) createHudWindow() {
	hudCtrl := &uiapp.HudController{
		Platform: a.platform,
		Dark:     a.isDarkResolved(),
		State:    uiapp.HudState{Kind: uiapp.HudHidden},
		Callbacks: uiapp.HudCallbacks{
			OnCancel:            func() { a.handleCancelActive() },
			OnRetry:             func() { go a.handleRetryLast() },
			OnOpenSettings:      func() { a.hideHudImmediate(); a.showSettingsWindow(true) },
			OnOpenAccessibility: func() { a.hideHudImmediate(); if a.bridge != nil { a.bridge.OpenAccessibilitySettings() } },
			OnDismiss:           func() { a.hideHud() },
			OnHoverChanged: func(hovered bool) {
				a.mu.Lock()
				a.hudHovered = hovered
				shouldHide := !hovered && a.hudPendingHide
				if shouldHide {
					a.hudPendingHide = false
				}
				a.mu.Unlock()
				if shouldHide {
					a.hideHud()
				}
			},
			OnCapsuleBounds: func(r ui.Rect) {
				if a.hudWin != nil && !a.preview.enabled {
					if r.W <= 0 || r.H <= 0 {
						a.hudWin.SetInputRegion([]mygo.Rectangle{})
						return
					}
					a.hudWin.SetInputRegion([]mygo.Rectangle{{
						X:      max(0, int(r.X)-2),
						Y:      max(0, int(r.Y)-2),
						Width:  int(r.W) + 4,
						Height: int(r.H) + 4,
					}})
				}
			},
		},
	}
	a.hudCtrl = hudCtrl

	opts := mygo.WindowOptions{
		Title:             "辞达浮窗",
		Width:             winHudWinWidth,
		Height:            winHudWinHeight,
		UseContentSize:    true,
		Hidden:            true,
		Panel:             true,
		Frameless:         true,
		Transparent:       true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		DisableShadow:     true,
		Content:           ui.View(hudCtrl.View),
	}
	if a.platform == "darwin" && runtime.GOOS == "darwin" {
		opts.Width = macHudWinWidth
		opts.Height = macHudWinHeight
	}

	a.hudWin = mygo.NewWindow(opts)
	a.hudWin.OnClose(func(e *mygo.CloseEvent) {
		if a.quitting.Load() || a.preview.enabled {
			return
		}
		e.PreventDefault()
		a.hudWin.Hide()
	})
}

func (a *honeApp) positionHudBottomCenter(anchor *hudAnchor, state uiapp.HudState) {
	if a.hudWin == nil {
		return
	}
	disp := selectHudDisplay(anchor, mygo.Screen.Displays(), mygo.Screen.CursorScreenPoint())
	wa := disp.WorkArea
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = disp.Bounds
	}
	if wa.Width <= 0 || wa.Height <= 0 {
		wa = mygo.Screen.PrimaryDisplay().WorkArea
	}

	isMacHost := a.platform == "darwin" && runtime.GOOS == "darwin"
	w, h := winHudWinWidth, winHudWinHeight
	pillH := 36
	if isMacHost {
		pillH = 40
		w = macHudWinWidth
		h = macHudWinHeight
	}
	_ = state

	x := wa.X + (wa.Width-w)/2
	// Keep the HUD pill sitting ~24px cleanly above the Windows Taskbar / macOS Dock,
	// accounting for the symmetric transparent shadow bleed around the centered pill.
	y := wa.Y + wa.Height - pillH - hudBottomOffset - (h-pillH)/2
	if wa.Width > 0 {
		x = max(wa.X, min(x, wa.X+max(0, wa.Width-w)))
	}
	if wa.Height > 0 {
		y = max(wa.Y, min(y, wa.Y+max(0, wa.Height-h)))
	}
	a.hudWin.SetBounds(mygo.Rectangle{X: x, Y: y, Width: w, Height: h})
}

func (a *honeApp) showHud(state uiapp.HudState, anchor *hudAnchor, autoHide time.Duration) {
	if a.hudWin == nil {
		return
	}
	a.mu.Lock()
	if a.hudAutoHideTimer != nil {
		a.hudAutoHideTimer.Stop()
		a.hudAutoHideTimer = nil
	}
	if a.hudExitTimer != nil {
		a.hudExitTimer.Stop()
		a.hudExitTimer = nil
	}
	a.hudPendingHide = false
	a.hudAutoHideGen++
	gen := a.hudAutoHideGen
	if anchor != nil {
		cp := *anchor
		a.lastHudAnchor = &cp
	}
	var useAnchor *hudAnchor
	if a.lastHudAnchor != nil {
		cp := *a.lastHudAnchor
		useAnchor = &cp
	}
	a.mu.Unlock()

	mygo.RunOnMain(func() {
		a.hudCtrl.Exiting = false
		a.hudCtrl.State = state
		a.positionHudBottomCenter(useAnchor, state)
		a.hudWin.ShowInactive()
		a.hudWin.Invalidate()
	})

	if autoHide > 0 {
		a.mu.Lock()
		a.hudAutoHideTimer = time.AfterFunc(autoHide, func() {
			a.mu.Lock()
			if a.hudAutoHideGen != gen {
				a.mu.Unlock()
				return
			}
			if a.hudHovered {
				a.hudPendingHide = true
				a.mu.Unlock()
				return
			}
			a.mu.Unlock()
			a.hideHud()
		})
		a.mu.Unlock()
	}
}

func (a *honeApp) hideHud() {
	if a.hudWin == nil {
		return
	}
	a.mu.Lock()
	if a.hudAutoHideTimer != nil {
		a.hudAutoHideTimer.Stop()
		a.hudAutoHideTimer = nil
	}
	if a.hudExitTimer != nil {
		a.hudExitTimer.Stop()
		a.hudExitTimer = nil
	}
	a.hudHovered = false
	a.hudPendingHide = false
	a.hudAutoHideGen++
	gen := a.hudAutoHideGen
	a.mu.Unlock()

	mygo.RunOnMain(func() {
		if a.hudCtrl.State.Kind == uiapp.HudHidden {
			a.hudCtrl.Exiting = false
			a.hudCtrl.ResetHover()
			a.hudWin.Hide()
			return
		}
		a.hudCtrl.Exiting = true
		a.hudCtrl.ResetHover()
		a.hudWin.Invalidate()
	})

	a.mu.Lock()
	if a.hudAutoHideGen == gen {
		a.hudExitTimer = time.AfterFunc(uiapp.HudExitDuration, func() {
			a.mu.Lock()
			if a.hudAutoHideGen != gen {
				a.mu.Unlock()
				return
			}
			a.hudExitTimer = nil
			a.mu.Unlock()

			mygo.RunOnMain(func() {
				a.mu.Lock()
				stillCurrent := a.hudAutoHideGen == gen
				a.mu.Unlock()
				if !stillCurrent {
					return
				}
				a.hudCtrl.Exiting = false
				a.hudCtrl.State = uiapp.HudState{Kind: uiapp.HudHidden}
				a.hudCtrl.ResetHover()
				a.hudWin.Hide()
			})
		})
	}
	a.mu.Unlock()
}

func (a *honeApp) hideHudImmediate() {
	if a.hudWin == nil {
		return
	}
	a.mu.Lock()
	if a.hudAutoHideTimer != nil {
		a.hudAutoHideTimer.Stop()
		a.hudAutoHideTimer = nil
	}
	if a.hudExitTimer != nil {
		a.hudExitTimer.Stop()
		a.hudExitTimer = nil
	}
	a.hudHovered = false
	a.hudPendingHide = false
	a.hudAutoHideGen++
	a.mu.Unlock()

	mygo.RunOnMain(func() {
		a.hudCtrl.Exiting = false
		a.hudCtrl.State = uiapp.HudState{Kind: uiapp.HudHidden}
		a.hudCtrl.ResetHover()
		a.hudWin.Hide()
	})
}

// ==================== Global Shortcut Manager ====================

func (a *honeApp) suspendShortcuts() {
	mygo.GlobalShortcut.UnregisterAll()
	if a.bridge != nil {
		_ = a.bridge.SetDoubleTapWatcher("", nil)
	}
}

func (a *honeApp) applyShortcut(acc string) {
	a.suspendShortcuts()

	status := uiapp.ShortcutStatus{Accelerator: acc, Registered: true}
	trimmed := strings.TrimSpace(acc)

	if trimmed != "" {
		if dk, ok := doubletap.Parse(trimmed); ok {
			if a.bridge != nil {
				if err := a.bridge.SetDoubleTapWatcher(dk, func() { go a.triggerInPlacePolish() }); err != nil {
					status.Registered = false
					status.Error = err.Error()
				}
			}
		} else {
			norm := shortcut.ToMyGoAccelerator(trimmed)
			if err := mygo.GlobalShortcut.Register(norm, func() { go a.triggerInPlacePolish() }); err != nil {
				status.Registered = false
				status.Error = fmt.Sprintf("快捷键 %s 可能已被其他软件占用", shortcut.FormatDisplay(trimmed, a.platform))
			}
		}
	}

	a.mu.Lock()
	a.activeShortcut = trimmed
	a.mu.Unlock()

	if a.settingsCtrl != nil {
		a.settingsCtrl.ShortcutStatus = status
		if a.settingsWin != nil {
			a.settingsWin.Invalidate()
		}
	}
}

// ==================== Core In-Place Polish Workflow ====================

func (a *honeApp) handleCancelActive() {
	a.mu.Lock()
	wasRunning := a.runningFlow || a.llmSvc.IsBusy()
	a.activeFlowID++
	a.runningFlow = false
	a.mu.Unlock()

	a.llmSvc.CancelActive()
	if wasRunning {
		a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "已取消"}, nil, 1100*time.Millisecond)
	}
}

func (a *honeApp) isFlowCurrent(flowID uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activeFlowID == flowID
}

func (a *honeApp) triggerInPlacePolish() {
	if a.bridge == nil {
		return
	}

	a.mu.Lock()
	if a.runningFlow && a.llmSvc.IsBusy() {
		a.mu.Unlock()
		a.handleCancelActive()
		return
	}
	if a.runningFlow {
		a.mu.Unlock()
		return
	}
	a.runningFlow = true
	a.activeFlowID++
	myFlowID := a.activeFlowID
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		if a.activeFlowID == myFlowID {
			a.runningFlow = false
		}
		a.mu.Unlock()
	}()

	capRes := a.bridge.SmartCapture()
	if !a.isFlowCurrent(myFlowID) {
		return
	}
	anchor := anchorFromTarget(capRes.Target)

	if !capRes.Captured || capRes.Target == nil {
		switch capRes.Reason {
		case osbridge.ReasonSelfWindow:
			// Silently ignore triggers while Reword's own Settings / HUD window is focused.
			return
		case osbridge.ReasonAccessibilityMissing:
			a.showHud(uiapp.HudState{
				Kind:    uiapp.HudError,
				Message: "需开启辅助功能",
				Action:  uiapp.HudActionAccessibility,
			}, anchor, 5000*time.Millisecond)
		case osbridge.ReasonUnsafeWindow:
			a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "请在文本输入框中使用"}, anchor, 1800*time.Millisecond)
		default:
			a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "输入框暂无文字"}, anchor, 1600*time.Millisecond)
		}
		return
	}

	trimmed := strings.TrimSpace(capRes.Text)
	if len([]rune(trimmed)) <= 1 {
		a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "字数太少，无需润色"}, anchor, 1500*time.Millisecond)
		return
	}

	if capRes.Mode == osbridge.CaptureSelectAll &&
		(len([]rune(trimmed)) > autoSelectAllMaxChars || strings.Count(trimmed, "\n")+1 > autoSelectAllMaxLines) {
		a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "内容过长，请先选中段落"}, anchor, 2800*time.Millisecond)
		return
	}

	a.runPolishForCaptured(myFlowID, lastFailedCapture{
		target:  capRes.Target,
		mode:    capRes.Mode,
		rawText: capRes.Text,
		trimmed: trimmed,
	})
}

func (a *honeApp) runPolishForCaptured(flowID uint64, capData lastFailedCapture) {
	anchor := anchorFromTarget(capData.target)
	cfg := a.st.GetSettings()

	a.showHud(uiapp.HudState{Kind: uiapp.HudPolishing}, anchor, 0)

	targetApp := capData.target.ProcessName
	if targetApp == "" {
		targetApp = capData.target.WindowTitle
	}
	screenCtx := ""
	if cfg.ScreenContext && a.bridge != nil {
		ocrCtx, ocrCancel := context.WithTimeout(context.Background(), time.Duration(osbridge.DefaultContextTimeout)*time.Millisecond)
		screenCtx = a.bridge.CaptureWindowContext(ocrCtx, capData.target, capData.trimmed)
		ocrCancel()
		if !a.isFlowCurrent(flowID) {
			return
		}
	}
	res, err := a.llmSvc.PolishTextWithContext(capData.trimmed, targetApp, screenCtx)
	if !a.isFlowCurrent(flowID) {
		return
	}
	if err != nil {
		if errors.Is(err, llm.ErrUserCancelled) {
			return
		}
		msg := err.Error()
		action := classifyErrorAction(msg)
		a.mu.Lock()
		if action == uiapp.HudActionRetry {
			cp := capData
			a.lastFailed = &cp
		} else {
			a.lastFailed = nil
		}
		a.mu.Unlock()
		a.showHud(uiapp.HudState{
			Kind:    uiapp.HudError,
			Message: shortenHudError(msg),
			Action:  action,
		}, anchor, 5200*time.Millisecond)
		return
	}

	a.mu.Lock()
	a.lastFailed = nil
	a.mu.Unlock()

	polished := strings.TrimSpace(res.Text)
	if polished == "" || polished == capData.trimmed {
		a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "已经很通顺了"}, anchor, 2200*time.Millisecond)
		return
	}

	a.st.AddRecent(capData.trimmed, polished, capData.target.ProcessName)
	a.syncRecentsInSettings()

	if !a.bridge.IsTargetStillForeground(capData.target) {
		mygo.Clipboard.WriteText(polished)
		a.showHud(uiapp.HudState{
			Kind:       uiapp.HudDone,
			CopiedOnly: true,
			Message:    "已切窗，结果已复制",
		}, anchor, 2600*time.Millisecond)
		return
	}

	replaced := a.bridge.ReplaceInTarget(capData.target, polished, osbridge.ReplaceOptions{
		SelectAllFirst:   capData.mode == osbridge.CaptureSelectAll,
		RestoreClipboard: cfg.RestoreClipboardAfterPaste,
		Refocus:          false,
	})
	if replaced {
		a.showHud(uiapp.HudState{
			Kind: uiapp.HudDone,
		}, anchor, 1400*time.Millisecond)
	} else {
		mygo.Clipboard.WriteText(polished)
		a.showHud(uiapp.HudState{
			Kind:       uiapp.HudDone,
			CopiedOnly: true,
			Message:    "未能写入，结果已复制",
		}, anchor, 2600*time.Millisecond)
	}
}

func (a *honeApp) handleRetryLast() {
	a.mu.Lock()
	if a.runningFlow || a.lastFailed == nil {
		a.mu.Unlock()
		return
	}
	snap := *a.lastFailed
	a.runningFlow = true
	a.activeFlowID++
	myFlowID := a.activeFlowID
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		if a.activeFlowID == myFlowID {
			a.runningFlow = false
		}
		a.mu.Unlock()
	}()
	a.runPolishForCaptured(myFlowID, snap)
}
