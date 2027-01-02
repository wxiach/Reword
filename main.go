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

	"reword/internal/asr"
	"reword/internal/audio"
	"reword/internal/doubletap"
	"reword/internal/icons"
	"reword/internal/llm"
	"reword/internal/osbridge"
	"reword/internal/presets"
	"reword/internal/providers"
	"reword/internal/shortcut"
	"reword/internal/store"
	"reword/internal/uiapp"
)

const (
	autoSelectAllMaxChars = 2500
	autoSelectAllMaxLines = 40

	settingsWinDefaultWidth  = 460
	settingsWinDefaultHeight = 524
	settingsWinMinWidth      = 420
	settingsWinMinHeight     = 380

	settingsMacDefaultWidth  = 440
	settingsMacDefaultHeight = 510
	settingsMacMinWidth      = 400
	settingsMacMinHeight     = 360

	winHudWinWidth  = 520
	winHudWinHeight = 84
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
	appVersion     = "0.1.0"
	settingsErrRe  = regexp.MustCompile(`(?i)密钥|API Key|HTTP 401|HTTP 402|HTTP 403|HTTP 404|配置|余额|额度|无权访问|模型暂不可用|切换其他模型|模型设置|可用模型|选择可用模型`)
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
	case strings.Contains(trimmed, "请先") && strings.Contains(trimmed, "火山引擎"):
		return "请先配置火山密钥"
	case strings.Contains(trimmed, "请先") && strings.Contains(trimmed, "DeepSeek"):
		return "请先配置 DeepSeek 密钥"
	case strings.Contains(trimmed, "麦克风"):
		return "无法打开麦克风"
	case strings.Contains(trimmed, "辅助功能"):
		return "需开启辅助功能"
	case (strings.Contains(trimmed, "请先配置") || strings.Contains(trimmed, "请先填写")) && (strings.Contains(trimmed, "密钥") || strings.Contains(trimmed, "API Key")):
		return "请先配置密钥"
	case strings.Contains(trimmed, "选择可用模型"):
		return "请先选择模型"
	case strings.Contains(trimmed, "401") || strings.Contains(trimmed, "无效或已过期") || strings.Contains(trimmed, "无效或未授权"):
		return "密钥无效"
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

func logStoreErr(op string, err error) {
	if err != nil {
		log.Printf("reword store %s failed: %v", op, err)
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

type appFlowKind uint8

const (
	flowIdle appFlowKind = iota
	flowTextPolish
	flowVoice
)

type asyncKeyFlow struct {
	mu          sync.Mutex
	commitGen   uint64
	cancelFn    context.CancelFunc
	noticeGen   uint64
	noticeTimer *time.Timer
	savedGen    uint64
	savedTimer  *time.Timer
}

func (f *asyncKeyFlow) begin() (uint64, context.Context) {
	ctx, cancel := context.WithCancel(context.Background())
	f.mu.Lock()
	prev := f.cancelFn
	f.cancelFn = cancel
	f.commitGen++
	gen := f.commitGen
	f.mu.Unlock()
	if prev != nil {
		prev()
	}
	return gen, ctx
}

func (f *asyncKeyFlow) cancel() {
	f.mu.Lock()
	prev := f.cancelFn
	f.cancelFn = nil
	f.commitGen++
	f.mu.Unlock()
	if prev != nil {
		prev()
	}
}

func (f *asyncKeyFlow) isCurrent(gen uint64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.commitGen == gen
}

func (f *asyncKeyFlow) clearNotice(editor *uiapp.KeyEditor) {
	f.mu.Lock()
	if f.noticeTimer != nil {
		f.noticeTimer.Stop()
		f.noticeTimer = nil
	}
	f.noticeGen++
	f.mu.Unlock()
	if editor != nil {
		editor.Notice = nil
	}
}

func (f *asyncKeyFlow) showNotice(win *mygo.Window, editor *uiapp.KeyEditor, text string, isErr bool, canUndo bool, dur time.Duration) {
	f.mu.Lock()
	if f.noticeTimer != nil {
		f.noticeTimer.Stop()
	}
	f.noticeGen++
	gen := f.noticeGen
	f.noticeTimer = time.AfterFunc(dur, func() {
		if win != nil {
			win.Update(func() {
				f.mu.Lock()
				current := f.noticeGen == gen
				f.mu.Unlock()
				if current && editor != nil {
					editor.Notice = nil
				}
			})
		}
	})
	f.mu.Unlock()
	if editor != nil {
		editor.Notice = &uiapp.KeyNotice{
			Text:       text,
			IsError:    isErr,
			CanUndoKey: canUndo,
		}
	}
}

func (f *asyncKeyFlow) clearSavedFlash(editor *uiapp.KeyEditor) {
	f.mu.Lock()
	if f.savedTimer != nil {
		f.savedTimer.Stop()
		f.savedTimer = nil
	}
	f.savedGen++
	f.mu.Unlock()
	if editor != nil {
		editor.JustSaved = false
	}
}

func (f *asyncKeyFlow) flashSaved(win *mygo.Window, editor *uiapp.KeyEditor) {
	f.mu.Lock()
	if f.savedTimer != nil {
		f.savedTimer.Stop()
	}
	f.savedGen++
	gen := f.savedGen
	f.savedTimer = time.AfterFunc(1800*time.Millisecond, func() {
		if win != nil {
			win.Update(func() {
				f.mu.Lock()
				current := f.savedGen == gen
				f.mu.Unlock()
				if current && editor != nil {
					editor.JustSaved = false
				}
			})
		}
	})
	f.mu.Unlock()
	if editor != nil {
		editor.JustSaved = true
	}
}

func (f *asyncKeyFlow) stopTimers() {
	f.mu.Lock()
	if f.noticeTimer != nil {
		f.noticeTimer.Stop()
		f.noticeTimer = nil
	}
	f.noticeGen++
	if f.savedTimer != nil {
		f.savedTimer.Stop()
		f.savedTimer = nil
	}
	f.savedGen++
	f.mu.Unlock()
}

type rewordApp struct {
	platform   string // "windows" or "darwin" (can be overridden in preview mode)
	preview    previewConfig
	previewDir string

	st        *store.Store
	recentLog *store.RecentLog
	llmSvc    *llm.Service
	bridge    osbridge.Bridge

	tray         *mygo.Tray
	settingsWin  *mygo.Window
	settingsCtrl *uiapp.SettingsController

	hudWin  *mygo.Window
	hudCtrl *uiapp.HudController

	quitting atomic.Bool

	apiKeyFlow  asyncKeyFlow
	volcKeyFlow asyncKeyFlow

	mu               sync.Mutex
	flowKind         appFlowKind
	activeFlowID     uint64
	lastFailed       *lastFailedCapture
	lastFailedVoice  *lastFailedVoice
	activeVoice      *activeVoiceSession
	voicePreRoll     *voicePreRoll
	micMonitor       audio.Session
	micMonitorActive bool
	fetchedProviders map[providers.ProviderID]bool
	fetchGen         map[providers.ProviderID]uint64
	activeShortcut   string
	activeVoiceKey   string
	hudHovered       bool
	hudPendingHide   bool
	hudAutoHideTimer *time.Timer
	hudExitTimer     *time.Timer
	hudAutoHideGen   uint64
	lastHudAnchor    *hudAnchor
}

type previewConfig struct {
	enabled       bool
	mode          string // "settings" | "hud"
	page          string // "settings" | "model" | "voice" | "about"
	platform      string // "windows" | "darwin"
	theme         string // "light" | "dark"
	width         int    // optional settings window content width override in preview
	height        int    // optional settings window content height override in preview
	dropdown      string // "" | "model"
	provider      string // "" | "deepseek" | "openai" | "qwen" | "openrouter" | "ollama"
	notice        string // "" | "saved" | "cleared" | custom text
	verifyError   string
	accessibility string // "" | "granted" | "missing"
	recording     bool
	noKey         bool
	fetching      bool
	emptyModels   bool
	hudKind       string // "polishing" | "done" | "error" | "info"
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
	flag.StringVar(&pv.dropdown, "preview-dropdown", "", "open dropdown in preview: model")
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

	mygo.App.SetName("辞达")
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

	app := &rewordApp{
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
		app.apiKeyFlow.cancel()
		app.volcKeyFlow.cancel()
		app.stopMicMonitor()
		app.abortActiveVoice()
		audio.UnduckOtherApps()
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

func (a *rewordApp) initCore() error {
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
		} else {
			cfgDir, err := os.UserConfigDir()
			if err != nil {
				cfgDir = "."
			}
			dataDir = filepath.Join(cfgDir, "reword")
		}
		secrets = store.NewFileSecretStore(filepath.Join(dataDir, "secrets.json"))
	}

	st, err := store.New(dataDir, a.platform, secrets)
	if err != nil {
		return err
	}
	a.st = st
	if !a.preview.enabled {
		a.recentLog = store.NewRecentLog(st.DataDir())
	}

	if a.preview.enabled {
		pid := providers.DefaultProviderID
		if a.preview.provider != "" && providers.IsValid(a.preview.provider) {
			pid = providers.ProviderID(a.preview.provider)
			_, err = a.st.UpdateAPIConfig(store.APIConfigPatch{ProviderID: &pid})
			logStoreErr("preview provider", err)
		}
		spec := providers.Get(pid)
		if spec.RequiresKey && !a.preview.noKey && a.preview.verifyError == "" {
			sampleKey := "sk-4f8899aabbccddeec96f"
			_, err = a.st.UpdateAPIConfig(store.APIConfigPatch{APIKey: &sampleKey})
			logStoreErr("preview key", err)
		}
		if !a.preview.noKey && !a.preview.fetching && !a.preview.emptyModels && a.preview.verifyError == "" {
			_, err = a.st.UpdateProviderModels(pid, previewSampleModels(pid))
			logStoreErr("preview models", err)
		}
		if a.preview.theme == "light" {
			th := store.ThemeLight
			_, err = a.st.UpdateSettings(store.SettingsPatch{Theme: &th})
			logStoreErr("preview theme", err)
		} else if a.preview.theme == "dark" {
			th := store.ThemeDark
			_, err = a.st.UpdateSettings(store.SettingsPatch{Theme: &th})
			logStoreErr("preview theme", err)
		}
	}

	var opts []llm.Option
	if override := os.Getenv("REWORD_TEST_BASE_URL"); override != "" {
		opts = append(opts, llm.WithBaseURLOverride(override))
	}
	a.llmSvc = llm.NewService(a.st, opts...)
	if !a.preview.enabled {
		a.bridge = osbridge.New()
	}
	return nil
}

func (a *rewordApp) onReady() {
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
	a.applyShortcuts(cfg.Shortcut, cfg.Voice.Shortcut)
	audio.SetDuckStateDir(a.st.DataDir())
	go func() {
		audio.RecoverDuckedApps()
		audio.WarmupTones()
	}()
	if a.recentLog != nil {
		go func() {
			if err := a.recentLog.Prune(); err != nil {
				log.Printf("reword recent log prune failed: %v", err)
			}
		}()
	}
	if a.bridge != nil {
		go a.bridge.Warmup()
	}

	// Open Settings once on first launch when API key is not configured yet.
	if !cfg.OnboardingDismissed && !cfg.API.HasAPIKey {
		a.showSettingsWindow(true)
	}
}

func (a *rewordApp) runPreview() {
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
		a.settingsCtrl.APIKey.JustSaved = true
		a.settingsCtrl.APIKey.Notice = &uiapp.KeyNotice{Text: "已保存"}
	case "cleared":
		a.settingsCtrl.APIKey.Notice = &uiapp.KeyNotice{Text: "已清除", CanUndoKey: true}
	default:
		if a.preview.notice != "" {
			a.settingsCtrl.APIKey.Notice = &uiapp.KeyNotice{Text: a.preview.notice}
		}
	}

	if a.preview.verifyError != "" {
		a.settingsCtrl.APIKey.Mode = uiapp.KeyEditorEditing
		a.settingsCtrl.APIKey.VerifyError = a.preview.verifyError
		a.settingsCtrl.APIKey.Draft = "sk-invalid-key-preview"
	}

	if a.preview.fetching {
		a.settingsCtrl.FetchingModels = true
	}

	switch a.preview.page {
	case "about":
		a.settingsCtrl.OpenAbout(false)
	case "model":
		a.settingsCtrl.OpenModel(false)
	case "voice":
		a.settingsCtrl.OpenVoice(false)
	}

	if a.preview.recording {
		a.settingsCtrl.SetRecording(true)
	}

	if a.preview.dropdown == "model" {
		a.settingsCtrl.OpenModel(false)
		a.settingsCtrl.ModelMenuOpen = true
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

func (a *rewordApp) stopAllTimers() {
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
	a.mu.Unlock()
	a.apiKeyFlow.stopTimers()
	a.volcKeyFlow.stopTimers()
}

// ==================== Theme Sync ====================

func (a *rewordApp) applyThemeSource(pref store.ThemePreference) {
	switch pref {
	case store.ThemeLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case store.ThemeDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (a *rewordApp) isDarkResolved() bool {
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

func (a *rewordApp) syncResolvedTheme() {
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

func (a *rewordApp) initTray() {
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
	tray.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: "设置",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.showSettingsWindow(false) },
		},
		mygo.Separator(),
		{
			Label: "退出辞达",
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	}))
}

// ==================== Settings Window ====================

func (a *rewordApp) createSettingsWindow() {
	cfg := a.st.GetSettings()
	ctrl := uiapp.NewSettingsController(a.platform, cfg)
	ctrl.Version = appVersion
	ctrl.Dark = a.isDarkResolved()
	if !a.preview.enabled {
		ctrl.InputDevices = audio.ListInputDevices()
	}
	if a.bridge != nil {
		ctrl.AccessibilityGranted = a.bridge.IsAccessibilityGranted()
		ctrl.ScreenCaptureGranted = a.bridge.IsScreenCaptureGranted()
	} else {
		ctrl.AccessibilityGranted = true
	}

	ctrl.Callbacks = uiapp.SettingsCallbacks{
		OnShortcutChange: func(acc string) {
			updated, err := a.st.UpdateSettings(store.SettingsPatch{Shortcut: &acc})
			logStoreErr("update shortcut", err)
			ctrl.Settings = updated
			if !a.preview.enabled {
				a.applyShortcuts(updated.Shortcut, updated.Voice.Shortcut)
			}
			a.settingsWin.Invalidate()
		},
		OnVoiceShortcutChange: func(acc string) {
			updated, err := a.st.UpdateVoiceConfig(store.VoiceConfigPatch{Shortcut: &acc})
			logStoreErr("update voice shortcut", err)
			ctrl.Settings = updated
			if !a.preview.enabled {
				a.applyShortcuts(updated.Shortcut, updated.Voice.Shortcut)
			}
			a.settingsWin.Invalidate()
		},
		OnRecordingChange: func(recording bool) {
			if a.preview.enabled {
				return
			}
			if recording {
				a.suspendShortcuts()
			} else {
				cur := a.st.GetSettings()
				a.applyShortcuts(cur.Shortcut, cur.Voice.Shortcut)
			}
		},
		OnVoiceProviderChange: func(id asr.ProviderID) {
			a.volcKeyFlow.cancel()
			a.volcKeyFlow.clearNotice(&ctrl.VolcKey)
			a.volcKeyFlow.clearSavedFlash(&ctrl.VolcKey)
			updated, err := a.st.UpdateVoiceConfig(store.VoiceConfigPatch{ProviderID: &id})
			logStoreErr("update voice provider", err)
			ctrl.Settings = updated
			ctrl.VolcKey.VerifyError = ""
			ctrl.DeepSeekASRStatus = ""
			ctrl.DeepSeekASRError = false
			ctrl.ResetVolcKeyEditor()
			a.settingsWin.Invalidate()
		},
		OnVolcResourceChange: func(resID string) {
			updated, err := a.st.UpdateVoiceConfig(store.VoiceConfigPatch{VolcResourceID: &resID})
			logStoreErr("update volc resource", err)
			ctrl.Settings = updated
			a.settingsWin.Invalidate()
		},
		OnCommitVolcAPIKey: func(rawKey string, skipVerify bool) {
			a.commitVolcKeyAsync(rawKey, skipVerify)
		},
		OnClearVolcAPIKey: func() {
			a.volcKeyFlow.cancel()
			a.volcKeyFlow.clearSavedFlash(&ctrl.VolcKey)
			updated, err := a.st.SaveVolcAPIKey("")
			if err != nil {
				ctrl.VolcKey.FailVerify(formatSecretError(err))
				a.settingsWin.Invalidate()
				return
			}
			ctrl.Settings = updated
			ctrl.ResetVolcKeyEditor()
			ctrl.VolcKey.VerifyError = ""
			a.volcKeyFlow.showNotice(a.settingsWin, &ctrl.VolcKey, "已清除", false, true, 5200*time.Millisecond)
			a.settingsWin.Invalidate()
		},
		OnUndoClearVolcAPIKey: func() {
			a.volcKeyFlow.cancel()
			updated, restored, err := a.st.UndoClearVolcAPIKey()
			if err != nil {
				a.volcKeyFlow.showNotice(a.settingsWin, &ctrl.VolcKey, formatSecretError(err), true, false, 3600*time.Millisecond)
				a.settingsWin.Invalidate()
				return
			}
			if restored {
				ctrl.Settings = updated
				ctrl.VolcKey.VerifyError = ""
				a.volcKeyFlow.showNotice(a.settingsWin, &ctrl.VolcKey, "已恢复", false, false, 2400*time.Millisecond)
				a.settingsWin.Invalidate()
			}
		},
		OnRevealVolcAPIKey: func() string {
			return a.st.GetVolcAPIKey()
		},
		OnTestDeepSeekASR: func() {
			a.testDeepSeekASRAsync()
		},
		OnVoiceDeviceChange: func(devID string) {
			updated, err := a.st.UpdateVoiceConfig(store.VoiceConfigPatch{InputDeviceID: &devID})
			logStoreErr("update voice device", err)
			ctrl.Settings = updated
			if !a.preview.enabled && ctrl.Page == uiapp.PageVoice {
				a.restartMicMonitor()
			}
			a.settingsWin.Invalidate()
		},
		OnRefreshVoiceDevices: func() {
			if a.preview.enabled {
				return
			}
			ctrl.InputDevices = audio.ListInputDevices()
			a.settingsWin.Invalidate()
		},
		OnVoiceSoundChange: func(v bool) {
			updated, err := a.st.UpdateVoiceConfig(store.VoiceConfigPatch{SoundFeedback: &v})
			logStoreErr("update voice sound", err)
			ctrl.Settings = updated
			a.settingsWin.Invalidate()
		},
		OnVoicePageActive: func(active bool) {
			if a.preview.enabled {
				return
			}
			if active {
				ctrl.InputDevices = audio.ListInputDevices()
				a.startMicMonitor()
			} else {
				a.stopMicMonitor()
			}
		},
		OnProviderChange: func(next providers.ProviderID) {
			a.apiKeyFlow.cancel()
			a.apiKeyFlow.clearNotice(&ctrl.APIKey)
			a.apiKeyFlow.clearSavedFlash(&ctrl.APIKey)
			spec := providers.Get(next)
			updated, err := a.st.UpdateAPIConfig(store.APIConfigPatch{
				ProviderID: &next,
			})
			logStoreErr("update provider", err)
			ctrl.Settings = updated
			ctrl.APIKey.VerifyError = ""
			ctrl.FetchingModels = false
			ctrl.ResetKeyEditor()
			if !spec.RequiresKey || updated.API.HasAPIKey {
				showSpin := len(updated.API.Models) == 0
				if showSpin {
					ctrl.FetchingModels = true
				}
				go a.refreshModelsSilently(next, true, showSpin)
			}
			a.settingsWin.Invalidate()
		},
		OnModelChange: func(model string) {
			pid := ctrl.Settings.API.ProviderID
			updated, err := a.st.UpdateAPIConfig(store.APIConfigPatch{
				ProviderID: &pid,
				Model:      &model,
			})
			logStoreErr("update model", err)
			ctrl.Settings = updated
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
			a.apiKeyFlow.cancel()
			a.apiKeyFlow.clearSavedFlash(&ctrl.APIKey)
			a.invalidateModelFetch(pid)
			updated, err := a.st.SaveAPIKeyForProvider(pid, "")
			if err != nil {
				ctrl.APIKey.FailVerify(formatSecretError(err))
				a.settingsWin.Invalidate()
				return
			}
			ctrl.Settings = updated
			ctrl.ResetKeyEditor()
			ctrl.FetchingModels = false
			ctrl.APIKey.VerifyError = ""
			delete(ctrl.RemoteModels, pid)
			a.apiKeyFlow.showNotice(a.settingsWin, &ctrl.APIKey, "已清除", false, true, 5200*time.Millisecond)
			a.settingsWin.Invalidate()
		},
		OnUndoClearAPIKey: func() {
			a.apiKeyFlow.cancel()
			updated, restored, err := a.st.UndoClearAPIKey()
			if err != nil {
				a.apiKeyFlow.showNotice(a.settingsWin, &ctrl.APIKey, formatSecretError(err), true, false, 3600*time.Millisecond)
				a.settingsWin.Invalidate()
				return
			}
			if restored {
				ctrl.Settings = updated
				ctrl.APIKey.VerifyError = ""
				pid := updated.API.ProviderID
				if len(updated.API.Models) > 0 {
					ctrl.RemoteModels[pid] = updated.API.Models
				}
				a.apiKeyFlow.showNotice(a.settingsWin, &ctrl.APIKey, "已恢复", false, false, 2400*time.Millisecond)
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
			updated, err := a.st.UpdateSettings(store.SettingsPatch{Theme: &theme})
			logStoreErr("update theme", err)
			ctrl.Settings = updated
			a.applyThemeSource(theme)
			a.syncResolvedTheme()
		},
		OnScreenContextChange: func(v bool) {
			updated, err := a.st.UpdateSettings(store.SettingsPatch{ScreenContext: &v})
			logStoreErr("update screen context", err)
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
		OnHideWindow: func() {
			if a.settingsCtrl != nil {
				a.settingsCtrl.SetRecording(false)
				a.settingsCtrl.SetVoiceRecording(false)
			}
			a.stopMicMonitor()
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
		a.settingsCtrl.SetVoiceRecording(false)
		a.stopMicMonitor()
		a.settingsWin.Hide()
		if !a.st.GetSettings().OnboardingDismissed {
			t := true
			_, err := a.st.UpdateSettings(store.SettingsPatch{OnboardingDismissed: &t})
			logStoreErr("dismiss onboarding", err)
		}
	})
}

// refreshSystemStatusInSettings re-checks macOS Accessibility permission (auto-restarting
// any double-tap watcher that was waiting on permission) and OS LaunchAtLogin state.
func (a *rewordApp) refreshSystemStatusInSettings() {
	if a.settingsCtrl == nil {
		return
	}
	changed := false
	if a.bridge != nil {
		granted := a.bridge.IsAccessibilityGranted()
		if granted != a.settingsCtrl.AccessibilityGranted {
			a.settingsCtrl.AccessibilityGranted = granted
			changed = true
			if granted && (!a.settingsCtrl.ShortcutStatus.Registered || !a.settingsCtrl.VoiceShortcutStatus.Registered) {
				cur := a.st.GetSettings()
				a.applyShortcuts(cur.Shortcut, cur.Voice.Shortcut)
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

func (a *rewordApp) showSettingsWindow(focusKey bool) {
	if a.settingsWin == nil || a.settingsCtrl == nil {
		return
	}
	mygo.RunOnMain(func() {
		if !a.preview.enabled {
			a.refreshSystemStatusInSettings()
		}
		a.settingsCtrl.Settings = a.st.GetSettings()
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

func (a *rewordApp) syncLaunchAtLoginFromOS() bool {
	if a.preview.enabled {
		return false
	}
	if found, wasEnabled := osbridge.ConsumeLegacyLoginEntry("Reword"); found && wasEnabled && !mygo.App.OpenAtLogin() {
		if err := mygo.App.SetOpenAtLogin(true); err != nil {
			log.Printf("migrate open at login failed: %v", err)
		}
	}
	actual := mygo.App.OpenAtLogin()
	cfg := a.st.GetSettings()
	if actual == cfg.LaunchAtLogin {
		return false
	}
	updated, err := a.st.UpdateSettings(store.SettingsPatch{LaunchAtLogin: &actual})
	logStoreErr("sync launch at login", err)
	if a.settingsCtrl != nil {
		a.settingsCtrl.Settings = updated
	}
	return true
}

func (a *rewordApp) setLaunchAtLogin(enabled bool) {
	effective := enabled
	if !a.preview.enabled {
		if err := mygo.App.SetOpenAtLogin(enabled); err != nil {
			log.Printf("set open at login (%v) failed: %v", enabled, err)
			effective = mygo.App.OpenAtLogin()
		}
	}
	updated, err := a.st.UpdateSettings(store.SettingsPatch{LaunchAtLogin: &effective})
	logStoreErr("set launch at login", err)
	if a.settingsCtrl != nil {
		a.settingsCtrl.Settings = updated
	}
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
}

func (a *rewordApp) invalidateModelFetch(pid providers.ProviderID) {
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

func (a *rewordApp) refreshModelsSilently(pid providers.ProviderID, force bool, showSpinner bool) {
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
		_, err := a.st.UpdateProviderModels(pid, res.Models)
		logStoreErr("update provider models", err)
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
			}
			if a.settingsCtrl.Settings.API.ProviderID == pid {
				a.settingsCtrl.FetchingModels = false
			}
		})
	}
}

func (a *rewordApp) commitAPIKeyAsync(pid providers.ProviderID, model, rawKey string, skipVerify bool) {
	gen, ctx := a.apiKeyFlow.begin()
	a.apiKeyFlow.clearNotice(&a.settingsCtrl.APIKey)
	a.apiKeyFlow.clearSavedFlash(&a.settingsCtrl.APIKey)
	a.settingsCtrl.APIKey.BeginVerify()
	a.settingsWin.Invalidate()

	go func() {
		var fetchedModels []string
		if !skipVerify {
			res := a.llmSvc.TestConnectionContext(ctx, llm.TestParams{
				ProviderID: pid,
				Model:      model,
				APIKey:     rawKey,
			})
			if !a.apiKeyFlow.isCurrent(gen) {
				return
			}
			if !res.OK {
				if a.settingsWin != nil {
					a.settingsWin.Update(func() {
						if !a.apiKeyFlow.isCurrent(gen) {
							return
						}
						a.settingsCtrl.APIKey.FailVerify(res.Message)
					})
				}
				return
			}
			fetchedModels = res.Models
		}

		if !a.apiKeyFlow.isCurrent(gen) {
			return
		}

		_, err := a.st.SaveAPIKeyForProvider(pid, rawKey)
		if err == nil && len(fetchedModels) > 0 {
			_, mErr := a.st.UpdateProviderModels(pid, fetchedModels)
			logStoreErr("cache verified models", mErr)
			a.mu.Lock()
			a.fetchedProviders[pid] = true
			a.fetchGen[pid]++
			a.mu.Unlock()
		}
		updated := a.st.GetSettings()

		if a.settingsWin != nil {
			a.settingsWin.Update(func() {
				if !a.apiKeyFlow.isCurrent(gen) {
					return
				}
				if err != nil {
					a.settingsCtrl.APIKey.FailVerify(formatSecretError(err))
					return
				}
				if len(fetchedModels) > 0 {
					a.settingsCtrl.RemoteModels[pid] = fetchedModels
				}
				a.settingsCtrl.FetchingModels = false
				a.settingsCtrl.Settings = updated
				a.settingsCtrl.ResetKeyEditor()
				a.settingsCtrl.APIKey.VerifyError = ""
				a.apiKeyFlow.flashSaved(a.settingsWin, &a.settingsCtrl.APIKey)
				a.apiKeyFlow.showNotice(a.settingsWin, &a.settingsCtrl.APIKey, "已保存", false, false, 2400*time.Millisecond)
				if skipVerify && len(updated.API.Models) == 0 {
					a.settingsCtrl.FetchingModels = true
					go a.refreshModelsSilently(pid, true, true)
				}
			})
		}
	}()
}

// ==================== Floating HUD Window ====================

func (a *rewordApp) createHudWindow() {
	hudCtrl := &uiapp.HudController{
		Platform: a.platform,
		Dark:     a.isDarkResolved(),
		State:    uiapp.HudState{Kind: uiapp.HudHidden},
		Callbacks: uiapp.HudCallbacks{
			OnCancel:            func() { a.handleCancelActive() },
			OnRetry:             func() { go a.handleRetryLast() },
			OnOpenSettings:      func() { a.hideHudImmediate(); a.showSettingsWindow(true) },
			OnOpenVoiceSettings: func() { a.hideHudImmediate(); a.showVoiceSettingsWindow() },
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

func (a *rewordApp) positionHudBottomCenter(anchor *hudAnchor) {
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
	pillH := 40
	if isMacHost {
		w = macHudWinWidth
		h = macHudWinHeight
	}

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

func (a *rewordApp) showHud(state uiapp.HudState, anchor *hudAnchor, autoHide time.Duration) {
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
		a.positionHudBottomCenter(useAnchor)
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

func (a *rewordApp) hideHud() {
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

func (a *rewordApp) hideHudImmediate() {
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

func (a *rewordApp) suspendShortcuts() {
	mygo.GlobalShortcut.UnregisterAll()
	if a.bridge != nil {
		_ = a.bridge.SetDoubleTapWatcher("", nil)
		_ = a.bridge.SetHoldKeyWatcher("", osbridge.HoldCallbacks{})
	}
}

func (a *rewordApp) applyShortcuts(polishAcc, voiceAcc string) {
	a.suspendShortcuts()

	status := uiapp.ShortcutStatus{Accelerator: polishAcc, Registered: true}
	trimmed := strings.TrimSpace(polishAcc)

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

	voiceStatus := uiapp.ShortcutStatus{Accelerator: voiceAcc, Registered: true}
	vTrimmed := strings.TrimSpace(voiceAcc)
	if vTrimmed != "" {
		if hk, ok := doubletap.ParseHold(vTrimmed); ok {
			if a.bridge != nil {
				err := a.bridge.SetHoldKeyWatcher(hk, osbridge.HoldCallbacks{
					OnArm:    func() { go a.onVoiceHoldArm() },
					OnDisarm: func() { go a.onVoiceHoldDisarm() },
					OnStart:  func() { go a.onVoiceHoldStart() },
					OnEnd:    func() { go a.onVoiceHoldEnd() },
					OnCancel: func() { go a.onVoiceHoldCancel() },
				})
				if err != nil {
					voiceStatus.Registered = false
					voiceStatus.Error = err.Error()
				}
			}
		} else {
			voiceStatus.Registered = false
			voiceStatus.Error = "语音输入快捷键仅支持长按单个修饰键或 F1–F12"
		}
	}

	a.mu.Lock()
	a.activeShortcut = trimmed
	a.activeVoiceKey = vTrimmed
	a.mu.Unlock()

	if a.settingsCtrl != nil {
		a.settingsCtrl.ShortcutStatus = status
		a.settingsCtrl.VoiceShortcutStatus = voiceStatus
		if a.settingsWin != nil {
			a.settingsWin.Invalidate()
		}
	}
}

// ==================== Core In-Place Polish Workflow ====================

func (a *rewordApp) handleCancelActive() {
	if a.cancelActiveVoice() {
		return
	}

	a.mu.Lock()
	wasRunning := a.flowKind != flowIdle || a.llmSvc.IsBusy()
	a.activeFlowID++
	a.flowKind = flowIdle
	a.mu.Unlock()

	a.llmSvc.CancelActive()
	if wasRunning {
		a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "已取消"}, nil, 1100*time.Millisecond)
	}
}

func (a *rewordApp) isFlowCurrent(flowID uint64) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activeFlowID == flowID
}

func (a *rewordApp) triggerInPlacePolish() {
	if a.bridge == nil {
		return
	}

	a.mu.Lock()
	if a.flowKind != flowIdle && a.llmSvc.IsBusy() {
		a.mu.Unlock()
		a.handleCancelActive()
		return
	}
	if a.flowKind != flowIdle {
		a.mu.Unlock()
		return
	}
	a.flowKind = flowTextPolish
	a.activeFlowID++
	myFlowID := a.activeFlowID
	a.mu.Unlock()

	defer a.releaseFlow(myFlowID)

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

func formatTargetAppContext(target *osbridge.TargetWindow) string {
	if target == nil {
		return ""
	}
	proc := strings.TrimSpace(target.ProcessName)
	title := ""
	if !osbridge.IsSensitiveContextTarget(target) {
		title = strings.TrimSpace(target.WindowTitle)
	}
	var label string
	switch {
	case proc != "" && title != "" && !strings.EqualFold(proc, title):
		label = proc + " - " + title
	case title != "":
		label = title
	default:
		label = proc
	}
	if r := []rune(label); len(r) > 80 {
		label = string(r[:80]) + "…"
	}
	return label
}

func isSensitiveLogTarget(target *osbridge.TargetWindow) bool {
	if target == nil {
		return false
	}
	return osbridge.IsSensitiveContextTarget(target) || store.IsSensitiveTitleForLog(target.WindowTitle)
}

func (a *rewordApp) recordRecentPolish(mode string, target *osbridge.TargetWindow, targetApp, input, output, model string, ocrMs, llmMs int64, err error) {
	if a.recentLog == nil || isSensitiveLogTarget(target) {
		return
	}
	proc := ""
	if target != nil {
		proc = strings.TrimSpace(target.ProcessName)
	}
	errStr := ""
	if err != nil {
		errStr = err.Error()
	}
	if err := a.recentLog.Append(store.RecentLogEntry{
		Mode:   mode,
		Scene:  string(presets.DetectTargetAppScene(targetApp)),
		App:    proc,
		Model:  model,
		OCRMs:  ocrMs,
		LLMMs:  llmMs,
		Input:  input,
		Output: output,
		Error:  errStr,
	}); err != nil {
		log.Printf("reword recent log append failed: %v", err)
	}
}

func (a *rewordApp) logPolishDebug(mode string, target *osbridge.TargetWindow, targetApp, screenCtx, input, output, model string, ocrMs, llmMs int64, err error) {
	if os.Getenv("REWORD_DEBUG_LOG") != "1" || a.st == nil || isSensitiveLogTarget(target) {
		return
	}
	logPath := filepath.Join(a.st.DataDir(), "debug-polish.log")
	f, openErr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if openErr != nil {
		return
	}
	defer f.Close()
	errStr := ""
	if err != nil {
		errStr = store.RedactSensitiveText(err.Error())
	}
	_, _ = fmt.Fprintf(f,
		"=== %s [%s] scene=%s model=%s ocr_ms=%d llm_ms=%d ctx_runes=%d ===\napp: %s\ncontext:\n%s\ninput:\n%s\noutput:\n%s\nerr: %s\n\n",
		time.Now().Format(time.RFC3339),
		mode,
		presets.DetectTargetAppScene(targetApp),
		model,
		ocrMs,
		llmMs,
		len([]rune(screenCtx)),
		store.RedactSensitiveText(targetApp),
		store.RedactSensitiveText(screenCtx),
		store.RedactSensitiveText(input),
		store.RedactSensitiveText(output),
		errStr,
	)
}

func (a *rewordApp) runPolishForCaptured(flowID uint64, capData lastFailedCapture) {
	anchor := anchorFromTarget(capData.target)
	cfg := a.st.GetSettings()

	a.showHud(uiapp.HudState{Kind: uiapp.HudPolishing}, anchor, 0)

	targetApp := formatTargetAppContext(capData.target)
	screenCtx := ""
	var ocrMs int64
	if cfg.ScreenContext && a.bridge != nil {
		ocrStart := time.Now()
		ocrCtx, ocrCancel := context.WithTimeout(context.Background(), time.Duration(osbridge.DefaultContextTimeout)*time.Millisecond)
		screenCtx = a.bridge.CaptureWindowContext(ocrCtx, capData.target, capData.trimmed)
		ocrCancel()
		ocrMs = time.Since(ocrStart).Milliseconds()
		if !a.isFlowCurrent(flowID) {
			return
		}
	}
	res, err := a.llmSvc.PolishTextWithContext(capData.trimmed, targetApp, screenCtx)
	a.recordRecentPolish("text", capData.target, targetApp, capData.trimmed, res.Text, res.Model, ocrMs, res.DurationMs, err)
	a.logPolishDebug("text", capData.target, targetApp, screenCtx, capData.trimmed, res.Text, res.Model, ocrMs, res.DurationMs, err)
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
			a.lastFailedVoice = nil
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
		RestoreClipboard: true,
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

func (a *rewordApp) handleRetryLast() {
	a.mu.Lock()
	if a.flowKind != flowIdle || a.activeVoice != nil {
		a.mu.Unlock()
		return
	}
	if a.lastFailedVoice != nil {
		if time.Now().After(a.lastFailedVoice.expiresAt) {
			a.lastFailedVoice = nil
			a.mu.Unlock()
			a.showHud(uiapp.HudState{Kind: uiapp.HudInfo, Message: "语音缓存已过期，请重新说一遍"}, nil, 2000*time.Millisecond)
			return
		}
		vsnap := *a.lastFailedVoice
		a.flowKind = flowVoice
		a.activeFlowID++
		myFlowID := a.activeFlowID
		a.mu.Unlock()
		defer a.releaseFlow(myFlowID)
		a.retryFailedVoice(myFlowID, vsnap)
		return
	}
	if a.lastFailed == nil {
		a.mu.Unlock()
		return
	}
	snap := *a.lastFailed
	a.flowKind = flowTextPolish
	a.activeFlowID++
	myFlowID := a.activeFlowID
	a.mu.Unlock()

	defer a.releaseFlow(myFlowID)
	a.runPolishForCaptured(myFlowID, snap)
}
