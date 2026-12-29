package uiapp

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"hone/internal/doubletap"
	"hone/internal/icons"
	"hone/internal/providers"
	"hone/internal/shortcut"
	"hone/internal/store"
)

const customShortcutSentinel = "__custom_record__"

type SettingsPage int

const (
	PageSettings SettingsPage = iota
	PageModel
	PageAbout
	PageRecents
)

type ShortcutStatus struct {
	Accelerator string
	Registered  bool
	Error       string
}

type KeyNotice struct {
	Text       string
	IsError    bool
	CanUndoKey bool
}

type SettingsCallbacks struct {
	OnShortcutChange    func(acc string)
	OnProviderChange    func(id providers.ProviderID)
	OnModelChange       func(model string)
	OnModelDropdownOpen func(id providers.ProviderID)
	OnRefreshModels     func(id providers.ProviderID)
	OnCommitAPIKey      func(providerID providers.ProviderID, model string, rawKey string, skipVerify bool)
	OnClearAPIKey       func(providerID providers.ProviderID)
	OnUndoClearAPIKey   func()
	OnRevealAPIKey      func(providerID providers.ProviderID) string
	OnThemeChange       func(theme store.ThemePreference)
	OnRestoreClipChange   func(v bool)
	OnScreenContextChange func(v bool)
	OnLaunchAtLogin       func(v bool)
	OnOpenAccessibility   func()
	OnOpenScreenCapture   func()
	OnCopyRecent        func(key string, text string)
	OnClearRecents      func()
	OnHideWindow        func()
	OnRecordingChange   func(recording bool)
}

type SettingsController struct {
	Platform             string // "windows" or "darwin"
	Dark                 bool
	AccessibilityGranted bool
	ScreenCaptureGranted bool
	Page                 SettingsPage
	Version              string
	Settings             store.Settings
	Recents              []store.RecentRecord
	CopiedRecentKey      string
	ShortcutStatus       ShortcutStatus
	RemoteModels         map[providers.ProviderID][]string
	FetchingModels       bool
	Callbacks            SettingsCallbacks

	aboutDirect         bool
	modelDirect         bool
	recentsDirect       bool
	confirmClearRecents bool

	// Shortcut inline recorder state
	recording      bool
	lastModTapKey  doubletap.Key
	lastModTapTime time.Time
	recorderHandle ui.Handle

	// API key inline editor state
	KeyDraft         string
	KeyDirty         bool
	KeyVisible       bool
	RevealedSavedKey string
	HasRevealed      bool
	VerifyingKey     bool
	JustSavedKey     bool
	VerifyError      string
	Notice           *KeyNotice
	keyInputHandle   ui.Handle
	keyBoxHandle     ui.Handle
	keySession       int
	pendingFocusKey  bool

	// Dropdown open states (exposed for automated visual verification / previews)
	ShortcutMenuOpen bool
	ProviderMenuOpen bool
	ModelMenuOpen    bool

	settingsScroll ui.ScrollState
	modelScroll    ui.ScrollState
	recentsScroll  ui.ScrollState
}

func NewSettingsController(platform string, initial store.Settings) *SettingsController {
	return &SettingsController{
		Platform:             platform,
		ScreenCaptureGranted: platform != "darwin",
		Version:              "1.0.0",
		Settings:             initial,
		RemoteModels: make(map[providers.ProviderID][]string),
		ShortcutStatus: ShortcutStatus{
			Accelerator: initial.Shortcut,
			Registered:  true,
		},
	}
}

// OpenModel switches the window to the dedicated Model & API Key sub-page, clearing open menus and recording.
// When direct is true (e.g. opened from HUD error or first-launch onboarding), pressing Escape hides the window.
func (s *SettingsController) OpenModel(direct bool) {
	s.Page = PageModel
	s.modelDirect = direct
	s.aboutDirect = false
	s.recentsDirect = false
	s.confirmClearRecents = false
	s.ShortcutMenuOpen = false
	s.ProviderMenuOpen = false
	s.ModelMenuOpen = false
	s.SetRecording(false)
}

// OpenAbout switches the window to the native About page, clearing open menus and recording.
// When direct is true (e.g. opened from system tray), pressing Escape hides the window.
func (s *SettingsController) OpenAbout(direct bool) {
	s.Page = PageAbout
	s.aboutDirect = direct
	s.modelDirect = false
	s.recentsDirect = false
	s.confirmClearRecents = false
	s.ShortcutMenuOpen = false
	s.ProviderMenuOpen = false
	s.ModelMenuOpen = false
	s.SetRecording(false)
}

// OpenRecents switches the window to the Recents history sub-page.
// When direct is true (e.g. opened from system tray), pressing Escape hides the window.
func (s *SettingsController) OpenRecents(direct bool) {
	s.Page = PageRecents
	s.recentsDirect = direct
	s.aboutDirect = false
	s.modelDirect = false
	s.confirmClearRecents = false
	s.ShortcutMenuOpen = false
	s.ProviderMenuOpen = false
	s.ModelMenuOpen = false
	s.SetRecording(false)
}

// BackToSettings switches back to the main Settings page, clearing open menus and recording.
func (s *SettingsController) BackToSettings() {
	s.Page = PageSettings
	s.aboutDirect = false
	s.modelDirect = false
	s.recentsDirect = false
	s.confirmClearRecents = false
	s.ShortcutMenuOpen = false
	s.ProviderMenuOpen = false
	s.ModelMenuOpen = false
	s.SetRecording(false)
	if !s.VerifyingKey && !s.KeyDirty && s.HasRevealed {
		s.ResetKeyEditor()
	}
}

func (s *SettingsController) ResetKeyEditor() {
	s.KeyDraft = ""
	s.KeyDirty = false
	s.KeyVisible = false
	s.RevealedSavedKey = ""
	s.HasRevealed = false
	s.pendingFocusKey = false
	s.keySession++
}

func (s *SettingsController) FocusAPIKey() {
	if s.Page != PageModel {
		s.OpenModel(s.modelDirect)
	}
	s.pendingFocusKey = true
	s.keyInputHandle.Focus()
}

func (s *SettingsController) providerConfigured(id providers.ProviderID) bool {
	spec := providers.Get(id)
	if spec.RequiresKey {
		if id == s.Settings.API.ProviderID {
			return s.Settings.API.HasAPIKey
		}
		return s.Settings.API.ConfiguredProviders[id]
	}
	if len(s.RemoteModels[id]) > 0 {
		return true
	}
	if id == s.Settings.API.ProviderID && len(s.Settings.API.Models) > 0 {
		return true
	}
	return s.Settings.API.ConfiguredProviders[id]
}

// SetRecording enters or exits shortcut recording mode and notifies OnRecordingChange on transitions.
func (s *SettingsController) SetRecording(v bool) {
	if s.recording == v {
		return
	}
	s.recording = v
	s.lastModTapKey = ""
	s.lastModTapTime = time.Time{}
	if v {
		s.ShortcutMenuOpen = false
		s.ProviderMenuOpen = false
		s.ModelMenuOpen = false
		s.recorderHandle.Focus()
	}
	if s.Callbacks.OnRecordingChange != nil {
		s.Callbacks.OnRecordingChange(v)
	}
}

func estimateWrappedLines(text string, fontSize float64, availWidth int, maxLines int) int {
	if strings.TrimSpace(text) == "" || availWidth <= 0 {
		return 0
	}
	w := estimateTextWidthDIP(text, fontSize)
	lines := int(math.Ceil(float64(w) / float64(availWidth)))
	if lines < 1 {
		lines = 1
	}
	if maxLines > 0 && lines > maxLines {
		lines = maxLines
	}
	return lines
}

func headerHeight(isMac bool) int {
	if isMac {
		return 40 // centered with macOS TrafficLightPosition Y=14
	}
	return 42 // WinUI 3 spacious titlebar
}

func settingsRowHeight(isMac bool) int {
	if isMac {
		return 42 // macOS HIG / System Settings Form(.grouped) single-line row
	}
	return 54 // WinUI 3 SettingsCard single-line row
}

func rowPadX(isMac bool) float32 {
	if isMac {
		return 16
	}
	return 16 // WinUI 3 SettingsCard default horizontal padding (16px)
}

func cardRadius(isMac bool) float32 {
	if isMac {
		return 12 // macOS HIG Form(.grouped) container radius
	}
	return 4 // WinUI 3 ControlCornerRadius (SettingsCard standard 4px)
}

func (s *SettingsController) DesiredHeight() int {
	isMac := s.Platform == "darwin"
	hdrH := headerHeight(isMac)
	switch s.Page {
	case PageAbout:
		if isMac {
			return 380
		}
		return 380
	case PageRecents:
		if isMac {
			return 454
		}
		return 500
	case PageModel:
		padV := 30          // 10 top + 20 bottom
		providerSecH := 104 // header (18) + gap (10) + 2 rows of 34px pills with 7px gap
		sectionGap := 16
		blockH := 90 // 14 top + 18 label + 8 gap + 34 ctrl + 16 bottom
		if isMac {
			padV = 28         // 10 top + 18 bottom
			providerSecH = 93 // header (18) + gap (8) + 2 rows of 30px pills with 8px gap
			sectionGap = 16
			blockH = 82 // 13 top + 17 label + 7 gap + 30 ctrl + 15 bottom
		}
		spec := providers.Get(s.Settings.API.ProviderID)

		cardH := blockH + 2 // 模型 block + border
		if spec.RequiresKey {
			if isMac {
				cardH = 2*blockH + 1 + 2 // API 密钥 block + divider + 模型 block + border
			} else {
				cardH = 2*(blockH+2) + 4 // WinUI 3: two separate SettingsCards with 4px SettingsCardSpacing
			}
			if s.VerifyError != "" {
				lines := estimateWrappedLines(s.VerifyError, 11.5, 316, 3)
				cardH += 8 + lines*16
			}
		}
		return hdrH + padV + providerSecH + sectionGap + cardH
	}

	rowH := settingsRowHeight(isMac)

	shortcutExtraH := 0
	if !s.ShortcutStatus.Registered && s.ShortcutStatus.Error != "" {
		lines := estimateWrappedLines(s.ShortcutStatus.Error, 11.0, 380, 2)
		shortcutExtraH = 10 + lines*15
	}

	if !isMac {
		// WinUI 3 Settings: 3 grouped 4px-radius SettingsCards with full-width hairline
		// dividers and 14px section breaks (5 + 2 + 1):
		// Card 1 (Polish): 快捷键 / 模型 / 屏幕上下文(2-line) / 保留原剪贴板(2-line) / 最近记录
		// Card 2 (General): 外观 / 开机启动
		// Card 3 (About): 关于
		padV := 24 // 8 top + 16 bottom
		card1H := 3*rowH + 2*(rowH+4) + 4 + 2 + shortcutExtraH
		card2H := 2*rowH + 1 + 2
		card3H := rowH + 2
		return hdrH + padV + card1H + 14 + card2H + 14 + card3H
	}

	gap := 14
	padV := 26 // 8 top + 18 bottom
	// macOS Form(.grouped) — 3 semantic cards (5 + 3 + 1):
	// Card 1 (Polish): 快捷键 / 模型 / 屏幕上下文(2-line) / 保留原剪贴板(2-line) / 最近记录
	card1H := 3*rowH + 2*(rowH+10) + 4 + 2 + shortcutExtraH
	// Card 2 (General): 外观 / 开机启动 / 辅助功能
	card2H := 3*rowH + 2 + 2
	// Card 3 (About): 关于
	card3H := rowH + 2

	return hdrH + padV + card1H + gap + card2H + gap + card3H
}

func (s *SettingsController) View(c *ui.Context) {
	isMac := s.Platform == "darwin"
	pal := BuildPalette(isMac, s.Dark)
	ApplyBaseTheme(c, pal)

	// Escape handling:
	// - About: return to Settings (or hide if opened directly from Tray).
	// - Model: cancel focused key input -> (let open dropdown handle Escape) -> return to Settings (or hide if opened directly).
	// - Settings: cancel recorder -> (let open dropdown handle Escape) -> hide window.
	if c.Shortcut(0, ui.KeyEscape) {
		switch s.Page {
		case PageAbout:
			if s.aboutDirect {
				if s.Callbacks.OnHideWindow != nil {
					s.Callbacks.OnHideWindow()
				}
			} else {
				s.BackToSettings()
			}
		case PageRecents:
			if s.confirmClearRecents {
				s.confirmClearRecents = false
			} else if s.recentsDirect {
				if s.Callbacks.OnHideWindow != nil {
					s.Callbacks.OnHideWindow()
				}
			} else {
				s.BackToSettings()
			}
		case PageModel:
			if s.keyInputHandle.Focused(c) || s.keyBoxHandle.FocusWithin(c) {
				s.ResetKeyEditor()
				s.VerifyError = ""
			} else if !s.ModelMenuOpen {
				if s.modelDirect {
					if s.Callbacks.OnHideWindow != nil {
						s.Callbacks.OnHideWindow()
					}
				} else {
					s.BackToSettings()
				}
			}
		default:
			if s.recording {
				s.SetRecording(false)
			} else if !s.ShortcutMenuOpen && !s.ProviderMenuOpen && !s.ModelMenuOpen {
				if s.Callbacks.OnHideWindow != nil {
					s.Callbacks.OnHideWindow()
				}
			}
		}
	}

	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	} else {
		c.Root().Background(pal.ShellBg)
	}

	ui.Column(c).Fill().Clip().Children(func() {
		switch s.Page {
		case PageAbout:
			s.aboutPage(c, pal)
			return
		case PageRecents:
			s.recentsPage(c, pal)
			return
		case PageModel:
			s.modelPage(c, pal)
			return
		}

		s.titleBar(c, pal)

		padTop := float32(8)
		padX := float32(20)
		padBottom := float32(16)
		cardGap := float32(14)
		if isMac {
			padTop = 8
			padX = 18
			padBottom = 18
			cardGap = 14
		}

		ui.Scroll(c.Key("settings-scroll")).
			TrackScroll(&s.settingsScroll).
			Grow(1).MinHeight(0).FillWidth().
			ScrollbarInsets(padTop, 1.5, padBottom, 0).
			ScrollbarStyle(settingsScrollbarStyle(pal)).
			Children(func() {
				ui.Column(c).FillWidth().Padding(padTop, padX, padBottom, padX).Gap(cardGap).Children(func() {
					s.cardPolish(c, pal)
					s.cardGeneral(c, pal)
					s.cardAbout(c, pal)
				})
			})
	})
}

func settingsScrollbarStyle(pal Palette) ui.ScrollbarStyle {
	s := ui.ScrollbarStyle{
		TrackWidth: 9,
		ThumbWidth: 4.5,
		MinLength:  28,
	}
	if pal.Dark {
		s.Thumb = ui.RGBA(255, 255, 255, 0.24)
		s.Hover = ui.RGBA(255, 255, 255, 0.42)
		s.Active = ui.RGBA(255, 255, 255, 0.54)
	} else {
		s.Thumb = ui.RGBA(15, 23, 42, 0.20)
		s.Hover = ui.RGBA(15, 23, 42, 0.36)
		s.Active = ui.RGBA(15, 23, 42, 0.48)
	}
	return s
}

func (s *SettingsController) winCloseButton(c *ui.Context, pal Palette) {
	// Clip hover fill to Win11's 8px top-right corner radius so red hover never pokes out.
	closeBtn := ui.ButtonBase(c.Key("win-close")).
		Size(46, float32(headerHeight(false))).Radius(0, 8, 0, 0).Center().Shrink(0).
		Background(ui.Transparent).
		Cursor(ui.CursorPointer).
		Label("关闭")
	ink := pal.WinCloseInk
	if closeBtn.Pressed() {
		closeBtn.Background(ui.Hex("#b22719"))
		ink = ui.RGB(255, 255, 255)
	} else if closeBtn.Hovered() {
		closeBtn.Background(ui.Hex("#c42b1c"))
		ink = ui.RGB(255, 255, 255)
	}
	closeBtn.Children(func() {
		ui.Icon(c, icons.WinClose).Size(10, 10).TextColor(ink)
	})
	if closeBtn.Clicked() && s.Callbacks.OnHideWindow != nil {
		s.Callbacks.OnHideWindow()
	}
}

func (s *SettingsController) titleBar(c *ui.Context, pal Palette) {
	if pal.IsMac {
		// macOS: clean title-free drag strip aligned with native traffic lights.
		ui.Box(c).Height(float32(headerHeight(true))).Shrink(0).FillWidth().DragWindow()
		return
	}
	ui.Row(c).Height(float32(headerHeight(false))).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Row(c).Grow(1).FillHeight().AlignItems(ui.Center).Gap(8).Padding(0, 8, 0, 20).DragWindow().Children(func() {
			ui.Image(c, icons.RewordLogo).Size(18, 18).Shrink(0)
			ui.Text(c, "辞达").FontSize(13.5).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
		})
		s.winCloseButton(c, pal)
	})
}

func (s *SettingsController) macBackButton(c *ui.Context, pal Palette, backKey string) {
	backBtn := ui.ButtonBase(c.Key(backKey)).
		Absolute().Left(92).Top(6).
		Size(28, 28).Radius(14).Center().
		Cursor(ui.CursorPointer).Label("返回设置")
	ink := pal.InkSecondary
	if backBtn.Hovered() {
		backBtn.Background(pal.SubtleHover)
		ink = pal.InkPrimary
	}
	backBtn.Children(func() {
		ui.Icon(c, icons.ChevronLeft).Size(14, 14).TextColor(ink)
	})
	if backBtn.Clicked() {
		s.BackToSettings()
	}
}

func (s *SettingsController) subPageHeader(c *ui.Context, pal Palette, title string, backKey string) {
	if pal.IsMac {
		ui.Box(c).Height(float32(headerHeight(true))).Shrink(0).FillWidth().Children(func() {
			ui.Box(c).Fill().DragWindow()
			s.macBackButton(c, pal, backKey)
		})
		return
	}
	ui.Row(c).Height(float32(headerHeight(false))).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(0, 4, 0, 12).Shrink(0).Children(func() {
			backBtn := ui.ButtonBase(c.Key(backKey)).
				Size(32, 32).Radius(4).Center().
				Cursor(ui.CursorPointer).Label("返回设置")
			ink := pal.InkSecondary
			if backBtn.Hovered() {
				backBtn.Background(pal.SubtleHover)
				ink = pal.InkPrimary
			}
			backBtn.Children(func() {
				ui.Icon(c, icons.ChevronLeft).Size(14, 14).TextColor(ink)
			})
			if backBtn.Clicked() {
				s.BackToSettings()
			}
			ui.Text(c, title).FontSize(13.5).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
		})
		ui.Box(c).Grow(1).FillHeight().DragWindow()
		s.winCloseButton(c, pal)
	})
}

func (s *SettingsController) aboutPage(c *ui.Context, pal Palette) {
	s.subPageHeader(c, pal, "关于", "about-back")

	// Body: Layout B — Pure Centered Colophon (zero cards, zero dividers, zero ornaments)
	ui.Column(c).Grow(1).MinHeight(0).FillWidth().Padding(0, 24, 18, 24).AlignItems(ui.Center).Children(func() {
		// 40:60 vertical flex spacers keep the centered colophon optically grounded across
		// min (420x380 / 400x360), default (460x436 / 440x400), and enlarged (580x640) steady windows.
		ui.Box(c).Grow(40).MinHeight(8)

		var mottoInk, glossInk, divCol ui.Color
		if pal.IsMac {
			if pal.Dark {
				mottoInk = ui.RGBA(245, 245, 247, 0.72)
				glossInk = ui.RGBA(245, 245, 247, 0.48)
				divCol = ui.RGBA(255, 255, 255, 0.12)
			} else {
				mottoInk = ui.RGBA(29, 29, 31, 0.70)
				glossInk = ui.RGBA(29, 29, 31, 0.50)
				divCol = ui.RGBA(0, 0, 0, 0.10)
			}
		} else {
			if pal.Dark {
				mottoInk = ui.RGBA(255, 255, 255, 0.72)
				glossInk = ui.RGBA(255, 255, 255, 0.46)
				divCol = ui.RGBA(255, 255, 255, 0.11)
			} else {
				mottoInk = ui.RGBA(26, 26, 26, 0.70)
				glossInk = ui.RGBA(26, 26, 26, 0.50)
				divCol = ui.RGBA(0, 0, 0, 0.10)
			}
		}

		ui.Column(c).AlignItems(ui.Center).Shrink(0).Children(func() {
			// Upper brand lockup
			iconRad := float32(18)
			iconBorderW := float32(0.7)
			if pal.IsMac {
				iconRad = 20
				iconBorderW = 0.65
			}
			iconFrame := ui.Box(c).Size(84, 84).Radius(iconRad).Clip().Shrink(0)
			if pal.Dark {
				borderAlpha := float32(0.16)
				if pal.IsMac {
					borderAlpha = 0.20
				}
				iconFrame.Border(iconBorderW, ui.RGBA(255, 255, 255, borderAlpha)).
					Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.24)).
					Shadow(0, 8, 22, 0, ui.RGBA(0, 0, 0, 0.30))
			} else {
				iconFrame.Border(iconBorderW, ui.RGBA(0, 0, 0, 0.08)).
					Shadow(0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.06)).
					Shadow(0, 6, 16, 0, ui.RGBA(0, 0, 0, 0.09))
			}
			iconFrame.Children(func() {
				if bmp := icons.AboutIconBitmap(); bmp != nil {
					ui.Image(c, bmp).Fill().Radius(iconRad)
				} else {
					ui.Image(c, icons.RewordLogo).Fill()
				}
			})

			ui.Text(c, "辞达").FontSize(24).FontWeight(600).LetterSpacing(1.4).TextColor(pal.InkPrimary).SingleLine().Margin(14, 0, 0, 0)

			// Subtle 28px hairline separator isolating the brand lockup from the quiet colophon
			ui.Box(c).Size(28, 1).Radius(0.5).Background(divCol).Margin(22, 0, 22, 0).Shrink(0)

			// Quiet subordinate colophon
			ui.Text(c, "辞达而已矣 · 《论语》").FontSize(14).FontWeight(400).LetterSpacing(0.8).TextColor(mottoInk).SingleLine()
			ui.Text(c, "言辞以准确达意为止，不必追求浮华").FontSize(12.5).FontWeight(400).TextColor(glossInk).SingleLine().Margin(8, 0, 0, 0)
		})

		ui.Box(c).Grow(60).MinHeight(10)

		// Grounded footer: quiet neutral hairline version tag + copyright
		ver := strings.TrimSpace(s.Version)
		if ver == "" {
			ver = "1.0.0"
		}
		var pillBg, pillBorder ui.Color
		pillBorderW := float32(0.7)
		if pal.IsMac {
			pillBorderW = 0.65
		}
		if pal.Dark {
			pillBg = ui.RGBA(255, 255, 255, 0.025)
			pillBorder = ui.RGBA(255, 255, 255, 0.11)
		} else {
			pillBg = ui.RGBA(0, 0, 0, 0.022)
			pillBorder = ui.RGBA(0, 0, 0, 0.11)
		}
		ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Row(c).Height(22).Padding(0, 9).Radius(999).Center().Shrink(0).
				Background(pillBg).Border(pillBorderW, pillBorder).
				Children(func() {
					ui.Text(c, "v"+ver).Font(pal.MonoFamily).FontSize(11.5).FontWeight(400).TextColor(pal.InkMuted).SingleLine()
				})
			ui.Text(c, "© 2026 辞达").FontSize(11.5).FontWeight(400).TextColor(pal.InkMuted).SingleLine()
		})
	})
}

func cardBox(c *ui.Context, pal Palette) ui.Element {
	if pal.IsMac {
		// macOS Form(.grouped): flat grounded surface over solid window background, no drop shadow.
		return ui.Column(c).
			Radius(cardRadius(true)).
			Background(pal.CardBg).
			Border(0.75, pal.CardBorder)
	}
	return ui.Column(c).
		Radius(cardRadius(false)).
		Background(pal.CardBg).
		Border(0.8, pal.CardBorder)
}

func rowDivider(c *ui.Context, pal Palette) {
	if pal.IsMac {
		ui.Box(c).Height(1).Margin(0, rowPadX(true)).Background(pal.Divider)
	} else {
		ui.Box(c).Height(1).Background(pal.Divider)
	}
}

func settingsRow(c *ui.Context, pal Palette) ui.Element {
	return ui.Row(c).
		MinHeight(float32(settingsRowHeight(pal.IsMac))).
		Padding(0, rowPadX(pal.IsMac)).
		Gap(12).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween)
}

func rowLabel(c *ui.Context, text string, pal Palette) {
	size := float32(14)
	if pal.IsMac {
		size = 13
	}
	ui.Text(c, text).FontSize(size).FontWeight(400).TextColor(pal.InkPrimary).SingleLine().Shrink(0)
}

func rowLabelWithSub(c *ui.Context, title string, sub string, pal Palette) {
	titleSize := float32(14)
	subSize := float32(11.5)
	if pal.IsMac {
		titleSize = 13
		subSize = 11
	}
	ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
		ui.Text(c, title).FontSize(titleSize).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
		ui.Text(c, sub).FontSize(subSize).FontWeight(400).TextColor(pal.InkMuted).SingleLine()
	})
}

func formatRecentTime(tsMillis int64) string {
	if tsMillis <= 0 {
		return ""
	}
	t := time.UnixMilli(tsMillis).Local()
	now := time.Now().Local()
	diff := now.Sub(t)
	if diff >= 0 && diff < time.Minute {
		return "刚刚"
	}
	if diff >= time.Minute && diff < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(diff/time.Minute))
	}
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	yesterday := now.AddDate(0, 0, -1)
	if t.Year() == yesterday.Year() && t.YearDay() == yesterday.YearDay() {
		return "昨天 " + t.Format("15:04")
	}
	return t.Format("01-02 15:04")
}

func formatRecentAppName(raw string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		return ""
	}
	lower := strings.ToLower(strings.TrimSuffix(name, ".exe"))
	switch lower {
	case "wechat", "weixin":
		return "微信"
	case "wxwork", "wecom":
		return "企业微信"
	case "feishu", "lark":
		return "飞书"
	case "dingtalk":
		return "钉钉"
	case "qq":
		return "QQ"
	case "msedge", "edge", "microsoft edge":
		return "Edge"
	case "chrome", "google chrome":
		return "Chrome"
	case "firefox":
		return "Firefox"
	case "safari":
		return "Safari"
	case "outlook", "olk":
		return "Outlook"
	case "foxmail":
		return "Foxmail"
	case "wps", "et", "wpp":
		return "WPS"
	case "winword":
		return "Word"
	case "excel":
		return "Excel"
	case "notepad":
		return "记事本"
	case "code":
		return "VS Code"
	case "slack":
		return "Slack"
	case "teams", "ms-teams":
		return "Teams"
	case "telegram":
		return "Telegram"
	case "discord":
		return "Discord"
	case "notes":
		return "备忘录"
	case "mail":
		return "邮件"
	case "messages":
		return "信息"
	default:
		return strings.TrimSuffix(name, ".exe")
	}
}

func (s *SettingsController) recentsHeader(c *ui.Context, pal Palette) {
	hasRecents := len(s.Recents) > 0
	renderClearBtn := func() {
		if !hasRecents {
			return
		}
		label := "清空"
		ink := pal.InkSecondary
		bg := ui.Transparent
		hoverBg := pal.SubtleHover
		if s.confirmClearRecents {
			label = "确认清空"
			ink = pal.StatusErr
			bg = pal.StatusErr.Alpha(0.12)
			hoverBg = pal.StatusErr.Alpha(0.20)
		}
		btnH := float32(26)
		rad := float32(13)
		if !pal.IsMac {
			btnH = 26
			rad = 4
		}
		clearBtn := ui.ButtonBase(c.Key("recents-clear")).
			Height(btnH).Radius(rad).Padding(0, 10).Center().Shrink(0).
			Background(bg).Cursor(ui.CursorPointer).Label(label)
		if clearBtn.Hovered() {
			clearBtn.Background(hoverBg)
			if !s.confirmClearRecents {
				ink = pal.InkPrimary
			}
		}
		clearBtn.Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(ink).SingleLine()
		})
		if clearBtn.Clicked() {
			if !s.confirmClearRecents {
				s.confirmClearRecents = true
			} else {
				s.confirmClearRecents = false
				if s.Callbacks.OnClearRecents != nil {
					s.Callbacks.OnClearRecents()
				}
			}
		}
	}

	if pal.IsMac {
		ui.Box(c).Height(float32(headerHeight(true))).Shrink(0).FillWidth().Children(func() {
			ui.Box(c).Fill().DragWindow()
			s.macBackButton(c, pal, "recents-back")
			if hasRecents {
				ui.Row(c).Absolute().Right(14).Top(7).AlignItems(ui.Center).Children(renderClearBtn)
			}
		})
		return
	}

	ui.Row(c).Height(float32(headerHeight(false))).Shrink(0).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(0, 4, 0, 12).Shrink(0).Children(func() {
			backBtn := ui.ButtonBase(c.Key("recents-back")).
				Size(32, 32).Radius(4).Center().
				Cursor(ui.CursorPointer).Label("返回设置")
			ink := pal.InkSecondary
			if backBtn.Hovered() {
				backBtn.Background(pal.SubtleHover)
				ink = pal.InkPrimary
			}
			backBtn.Children(func() {
				ui.Icon(c, icons.ChevronLeft).Size(14, 14).TextColor(ink)
			})
			if backBtn.Clicked() {
				s.BackToSettings()
			}
			ui.Text(c, "最近记录").FontSize(13.5).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
		})
		ui.Box(c).Grow(1).FillHeight().DragWindow()
		ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
			if hasRecents {
				ui.Box(c).Padding(0, 4, 0, 0).Children(renderClearBtn)
			}
			s.winCloseButton(c, pal)
		})
	})
}

func (s *SettingsController) recentsPage(c *ui.Context, pal Palette) {
	s.recentsHeader(c, pal)

	if len(s.Recents) == 0 {
		ui.Column(c).Grow(1).MinHeight(0).FillWidth().Padding(0, 28, 24, 28).Center().Gap(6).Children(func() {
			ui.Text(c, "暂无润色记录").FontSize(14).FontWeight(500).TextColor(pal.InkSecondary).SingleLine()
			ui.Text(c, "触发润色后，原草稿和结果会保存在这里").FontSize(12).FontWeight(400).TextColor(pal.InkMuted).SingleLine()
		})
		return
	}

	padTop := float32(8)
	padX := float32(20)
	padBottom := float32(16)
	cardGap := float32(8)
	if pal.IsMac {
		padX = 18
		cardGap = 10
	}

	ui.Scroll(c.Key("recents-scroll")).
		TrackScroll(&s.recentsScroll).
		Grow(1).MinHeight(0).FillWidth().
		ScrollbarInsets(padTop, 1.5, padBottom, 0).
		ScrollbarStyle(settingsScrollbarStyle(pal)).
		Children(func() {
			ui.Column(c).FillWidth().Padding(padTop, padX, padBottom, padX).Gap(cardGap).Children(func() {
				for idx, rec := range s.Recents {
					r := rec
					recID := r.ID
					if recID == "" {
						recID = fmt.Sprintf("idx-%d", idx)
					}
					s.recentCard(c, pal, recID, r)
				}
			})
		})
}

func (s *SettingsController) recentCard(c *ui.Context, pal Palette, recID string, rec store.RecentRecord) {
	padX := float32(14)
	polishedSize := float32(13.5)
	origSize := float32(12)
	btnRad := float32(4)
	if pal.IsMac {
		polishedSize = 13
		origSize = 11.5
		btnRad = 5
	}

	// Whisper-light top strip tint stays visibly brighter than the outer window shell
	// (#f3f3f3 / #202020) so it never visually merges with the window background.
	var topBandBg ui.Color
	if pal.Dark {
		topBandBg = ui.RGBA(255, 255, 255, 0.025)
	} else {
		topBandBg = ui.RGBA(0, 0, 0, 0.015)
	}
	metaInk := pal.InkMuted.Alpha(0.75)

	metaParts := make([]string, 0, 2)
	if app := formatRecentAppName(rec.TargetApp); app != "" {
		metaParts = append(metaParts, app)
	}
	if ts := formatRecentTime(rec.Timestamp); ts != "" {
		metaParts = append(metaParts, ts)
	}
	metaText := strings.Join(metaParts, " · ")

	card := cardBox(c.Key("rc-card-"+recID), pal).FillWidth().Clip()
	cardHovered := card.Hovered()

	renderGhostCopyBtn := func(keySuffix string, label string, copyText string, primary bool) {
		copyKey := recID + ":" + keySuffix
		copied := s.CopiedRecentKey == copyKey
		text := label
		ink := pal.InkMuted.Alpha(0.68)
		if primary {
			ink = pal.InkMuted.Alpha(0.90)
		}
		if cardHovered {
			ink = pal.InkMuted
			if primary {
				ink = pal.InkSecondary
			}
		}
		bg := ui.Transparent
		if copied {
			text = "已复制"
			ink = pal.StatusOk
			bg = pal.StatusOkBg
		}
		btn := ui.ButtonBase(c.Key("rc-"+copyKey)).
			Height(22).Radius(btnRad).Padding(0, 7).Center().Shrink(0).
			Background(bg).Cursor(ui.CursorPointer).Label(label)
		if btn.Hovered() && !copied {
			btn.Background(pal.SubtleHover)
			ink = pal.InkPrimary
		}
		btn.Children(func() {
			ui.Text(c, text).FontSize(11).FontWeight(500).TextColor(ink).SingleLine()
		})
		if btn.Clicked() {
			s.confirmClearRecents = false
			s.CopiedRecentKey = copyKey
			if s.Callbacks.OnCopyRecent != nil {
				s.Callbacks.OnCopyRecent(copyKey, copyText)
			}
		}
	}

	orig := strings.TrimSpace(rec.OriginalText)
	card.Children(func() {
		// Upper whisper-tinted strip: original draft on left + friendly source/time on right.
		if orig != "" || metaText != "" {
			ui.Row(c).FillWidth().Padding(8, padX, 8, padX).Gap(10).AlignItems(ui.Start).Justify(ui.SpaceBetween).
				Background(topBandBg).Children(func() {
				if orig != "" {
					ui.Text(c, orig).FontSize(origSize).FontWeight(400).LineHeight(1.4).TextColor(pal.InkMuted).Grow(1).MinWidth(0)
				} else {
					ui.Box(c).Grow(1)
				}
				if metaText != "" {
					ui.Text(c, metaText).FontSize(11).FontWeight(400).TextColor(metaInk).SingleLine().Shrink(0)
				}
			})
			ui.Box(c).Height(1).FillWidth().Background(pal.Divider)
		}

		// Lower pure card surface: polished hero text on left + quiet copy actions on right.
		ui.Row(c).FillWidth().Padding(10, padX, 10, padX).Gap(10).AlignItems(ui.End).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, rec.PolishedText).FontSize(polishedSize).FontWeight(400).LineHeight(1.48).TextColor(pal.InkPrimary).Grow(1).MinWidth(0)
			ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
				renderGhostCopyBtn("original", "复制原文", rec.OriginalText, false)
				renderGhostCopyBtn("polished", "复制结果", rec.PolishedText, true)
			})
		})
	})
}

// applyWin11ControlBorder applies an authentic crisp single-pixel WinUI 3 elevation
// border at rest, and a unified 2px bottom accent/error bar on focus or error with
// zero double-line InsetShadow muddiness.
func applyWin11ControlBorder(el ui.Element, pal Palette, focused bool, hasErr bool) {
	if hasErr {
		el.BorderWidth(0.8, 0.8, 1.5, 0.8).BorderColor(pal.ControlBorder).BorderLinearGradient(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: pal.ControlBorder, At: 0.0},
				{Color: pal.ControlBorder, At: 0.945},
				{Color: pal.StatusErr, At: 0.95},
				{Color: pal.StatusErr, At: 1.0},
			},
		})
		return
	}
	if focused {
		el.BorderWidth(0.8, 0.8, 1.5, 0.8).BorderColor(pal.ControlBorder).BorderLinearGradient(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: pal.ControlBorder, At: 0.0},
				{Color: pal.ControlBorder, At: 0.945},
				{Color: pal.Accent, At: 0.95},
				{Color: pal.Accent, At: 1.0},
			},
		})
		return
	}
	// Rest state: strictly single crisp 1px edge (subtle WinUI 3 elevation gradient).
	el.Border(0.8, pal.ControlBorder).BorderLinearGradient(ui.LinearGradient{
		Angle: 180,
		Stops: []ui.GradientStop{
			{Color: pal.ControlBorder, At: 0.0},
			{Color: pal.ControlBorder, At: 0.90},
			{Color: pal.ControlBorderBot, At: 1.0},
		},
	})
}

// ==================== Card 1: 快捷键 ====================

func (s *SettingsController) cardPolish(c *ui.Context, pal Palette) {
	cardBox(c, pal).Children(func() {
		s.shortcutRowContent(c, pal)
		rowDivider(c, pal)
		s.modelNavRow(c, pal, false)
		rowDivider(c, pal)
		s.screenContextRow(c, pal)
		rowDivider(c, pal)
		s.clipboardRow(c, pal)
		rowDivider(c, pal)
		s.recentsNavRow(c, pal, false)
	})
}

func (s *SettingsController) shortcutRowContent(c *ui.Context, pal Palette) {
	settingsRow(c, pal).Children(func() {
		rowLabel(c, "快捷键", pal)

		if s.recording {
			s.shortcutRecorder(c, pal)
		} else {
			presets := shortcut.RecommendedForPlatform(s.Platform)
			opts := make([]selectOption, 0, len(presets)+2)
			hasCurrent := false
			for _, acc := range presets {
				if acc == s.Settings.Shortcut {
					hasCurrent = true
				}
			}
			if s.Settings.Shortcut != "" && !hasCurrent {
				opts = append(opts, selectOption{
					Value: s.Settings.Shortcut,
					Label: shortcut.FormatDisplay(s.Settings.Shortcut, s.Platform),
				})
			}
			for _, acc := range presets {
				opts = append(opts, selectOption{
					Value: acc,
					Label: shortcut.FormatDisplay(acc, s.Platform),
				})
			}
			opts = append(opts, selectOption{
				Value:         customShortcutSentinel,
				Label:         "自定义按键…",
				DividerBefore: true,
			})

			display := shortcut.FormatDisplay(s.Settings.Shortcut, s.Platform)
			warnDot := !s.ShortcutStatus.Registered
			chosen := s.Settings.Shortcut
			if s.nativeSelect(c, "shortcut-select", &chosen, &s.ShortcutMenuOpen, display, opts, pal, warnDot, false, nil) {
				if chosen == customShortcutSentinel {
					s.SetRecording(true)
				} else if chosen != s.Settings.Shortcut && s.Callbacks.OnShortcutChange != nil {
					s.Callbacks.OnShortcutChange(chosen)
				}
			}
		}
	})

	if !s.ShortcutStatus.Registered && s.ShortcutStatus.Error != "" {
		padX := rowPadX(pal.IsMac)
		ui.Row(c).Padding(0, padX, 12, padX).Children(func() {
			ui.Text(c, s.ShortcutStatus.Error).FontSize(11.5).TextColor(pal.StatusWarn).Grow(1).MinWidth(0).MaxLines(2)
		})
	}
}

func (s *SettingsController) shortcutRecorder(c *ui.Context, pal Palette) {
	w := float32(200)
	h := float32(32)
	rad := float32(4)
	if pal.IsMac {
		w = 180
		h = 28
		rad = 8
	}
	rec := ui.Row(c.Key("shortcut-recorder")).
		Bind(&s.recorderHandle).
		Width(w).Height(h).Radius(rad).
		Center().
		Background(pal.AccentSoft).
		Border(0.85, pal.Accent).
		Shadow(0, 0, 0, 1.5, pal.AccentRing).
		Focusable().AutoFocus().
		HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind != ui.InputKeyDown {
				return false
			}
			if ev.Key == ui.KeyEscape {
				s.SetRecording(false)
				return true
			}
			if ev.Key == ui.KeyBackspace && ev.Mods == 0 {
				s.SetRecording(false)
				if s.Callbacks.OnShortcutChange != nil {
					s.Callbacks.OnShortcutChange("")
				}
				return true
			}

			// Detect double-tap modifier recording using event clock for deterministic timing.
			if modKey := codeToDoubleTapKey(ev.Code); modKey != "" {
				if ev.Repeat {
					return true
				}
				now := ev.Time
				if now.IsZero() {
					now = time.Now()
				}
				if s.lastModTapKey == modKey && !s.lastModTapTime.IsZero() && now.Sub(s.lastModTapTime) <= 450*time.Millisecond {
					s.SetRecording(false)
					if s.Callbacks.OnShortcutChange != nil {
						s.Callbacks.OnShortcutChange(doubletap.Make(modKey))
					}
					return true
				}
				s.lastModTapKey = modKey
				s.lastModTapTime = now
				return true
			}

			s.lastModTapKey = ""
			s.lastModTapTime = time.Time{}
			if acc := inputEventToAccelerator(ev, s.Platform); acc != "" {
				s.SetRecording(false)
				if s.Callbacks.OnShortcutChange != nil {
					s.Callbacks.OnShortcutChange(acc)
				}
				return true
			}
			return true
		})

	rec.Children(func() {
		cjkEllipsisText(c, "按键录入中…", pal).FontSize(13).FontWeight(400).TextColor(pal.AccentInkSoft).SingleLine()
	})
	if rec.FocusLeft() {
		s.SetRecording(false)
	}
}

func codeToDoubleTapKey(code ui.KeyCode) doubletap.Key {
	switch code {
	case ui.CodeControlLeft, ui.CodeControlRight:
		return doubletap.KeyCtrl
	case ui.CodeAltLeft, ui.CodeAltRight:
		return doubletap.KeyAlt
	case ui.CodeShiftLeft, ui.CodeShiftRight:
		return doubletap.KeyShift
	case ui.CodeSuperLeft, ui.CodeSuperRight:
		return doubletap.KeyMeta
	default:
		return ""
	}
}

func inputEventToAccelerator(ev ui.InputEvent, platform string) string {
	mainKey := uiKeyToName(ev.Key)
	if mainKey == "" {
		return ""
	}
	isFn := len(mainKey) >= 2 && mainKey[0] == 'F' && mainKey[1] >= '1' && mainKey[1] <= '9'
	if ev.Mods == 0 && !isFn {
		return ""
	}
	var parts []string
	if platform == "darwin" {
		if ev.Mods&ui.Ctrl != 0 {
			parts = append(parts, "Control")
		}
		if ev.Mods&ui.Alt != 0 {
			parts = append(parts, "Option")
		}
		if ev.Mods&ui.Shift != 0 {
			parts = append(parts, "Shift")
		}
		if ev.Mods&ui.Super != 0 {
			parts = append(parts, "Command")
		}
	} else {
		if ev.Mods&ui.Ctrl != 0 {
			parts = append(parts, "Ctrl")
		}
		if ev.Mods&ui.Alt != 0 {
			parts = append(parts, "Alt")
		}
		if ev.Mods&ui.Shift != 0 {
			parts = append(parts, "Shift")
		}
		if ev.Mods&ui.Super != 0 {
			parts = append(parts, "Super")
		}
	}
	parts = append(parts, mainKey)
	return strings.Join(parts, "+")
}

func uiKeyToName(k ui.Key) string {
	switch {
	case k >= ui.KeyA && k <= ui.KeyZ:
		return string(rune('A' + (k - ui.KeyA)))
	case k >= ui.Key0 && k <= ui.Key9:
		return string(rune('0' + (k - ui.Key0)))
	case k >= ui.KeyF1 && k <= ui.KeyF12:
		return fmt.Sprintf("F%d", 1+(k-ui.KeyF1))
	}
	switch k {
	case ui.KeySpace:
		return "Space"
	case ui.KeyMinus:
		return "-"
	case ui.KeyEqual:
		return "="
	case ui.KeyBracketLeft:
		return "["
	case ui.KeyBracketRight:
		return "]"
	case ui.KeySemicolon:
		return ";"
	case ui.KeyQuote:
		return "'"
	case ui.KeyComma:
		return ","
	case ui.KeyPeriod:
		return "."
	case ui.KeySlash:
		return "/"
	case ui.KeyBackquote:
		return "`"
	default:
		return ""
	}
}

// ==================== Card 2 (Main Page): 模型摘要入口 ====================

func (s *SettingsController) modelNavRow(c *ui.Context, pal Palette, standalone bool) {
	spec := providers.Get(s.Settings.API.ProviderID)

	models := s.availableModels(spec)
	dotColor := pal.StatusOk
	showSpinner := false
	summaryText := ""
	summaryColor := pal.InkSecondary

	switch {
	case spec.RequiresKey && !s.Settings.API.HasAPIKey:
		dotColor = pal.StatusWarnDot
		summaryText = spec.Label + " · 未配置密钥"
		summaryColor = pal.StatusWarn
	case s.FetchingModels && len(models) == 0:
		showSpinner = true
		summaryText = spec.Label + " · 获取中…"
		summaryColor = pal.InkMuted
	case len(models) == 0:
		dotColor = pal.StatusWarnDot
		if !spec.RequiresKey {
			summaryText = spec.Label + " · 未检测到模型"
		} else {
			summaryText = spec.Label + " · 未获取模型"
		}
		summaryColor = pal.InkMuted
	default:
		modelName := strings.TrimSpace(s.Settings.API.Model)
		if modelName == "" {
			modelName = models[0]
		}
		summaryText = spec.Label + " · " + modelName
	}

	summaryFontSize := float32(13.5)
	if pal.IsMac {
		summaryFontSize = 12.5
	}

	navRow := ui.ButtonBase(c.Key("nav-model")).
		FillWidth().MinHeight(float32(settingsRowHeight(pal.IsMac))).Padding(0, rowPadX(pal.IsMac)).Gap(12).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).
		Cursor(ui.CursorPointer).Label("模型")
	if standalone {
		navRow.Radius(cardRadius(pal.IsMac))
	}
	chevInk := pal.InkMuted
	if navRow.Hovered() {
		navRow.Background(pal.SubtleHover)
		chevInk = pal.InkSecondary
	}
	navRow.Children(func() {
		rowLabel(c, "模型", pal)
		summaryIconSize := float32(14.5)
		if pal.IsMac {
			summaryIconSize = 13.5
		}
		iconInk := providerIconColor(spec.ID, pal, false, true)
		if showSpinner || (spec.RequiresKey && !s.Settings.API.HasAPIKey) || len(models) == 0 {
			iconInk = iconInk.Alpha(0.78)
		}
		ui.Row(c).Gap(7).AlignItems(ui.Center).Justify(ui.End).Grow(1).MinWidth(0).Children(func() {
			if showSpinner {
				drawSizedSpinner(c, "summary-model-spinner", 11.5, pal.InkMuted)
			} else {
				ui.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0)
			}
			ui.Row(c).Gap(5.5).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
				ui.Icon(c, icons.Provider(spec.ID)).Size(summaryIconSize, summaryIconSize).TextColor(iconInk).Shrink(0)
				cjkEllipsisText(c, summaryText, pal).FontSize(summaryFontSize).FontWeight(400).TextColor(summaryColor).SingleLine().Shrink(1).MinWidth(0)
			})
			ui.Icon(c, icons.ChevronRight).Size(13, 13).TextColor(chevInk).Shrink(0)
		})
	})
	if navRow.Clicked() {
		s.OpenModel(false)
	}
}

func (s *SettingsController) screenContextRow(c *ui.Context, pal Palette) {
	extraH := 4
	padV := float32(8)
	if pal.IsMac {
		extraH = 10
		padV = 7
	}
	ui.Row(c).
		MinHeight(float32(settingsRowHeight(pal.IsMac)+extraH)).
		Padding(padV, rowPadX(pal.IsMac)).
		Gap(12).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Children(func() {
			rowLabelWithSub(c, "屏幕上下文", "读取当前窗口上文辅助润色，仅本地识别", pal)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if pal.IsMac && s.Settings.ScreenContext && !s.ScreenCaptureGranted {
					btn := ui.ButtonBase(c.Key("mac-screen-cap")).
						Height(24).Radius(12).Padding(0, 9).Center().
						Background(pal.StatusWarnBg).Cursor(ui.CursorPointer).Label("录屏授权")
					btn.Children(func() {
						ui.Text(c, "去授权").FontSize(11.5).FontWeight(500).TextColor(pal.StatusWarn).SingleLine()
					})
					if btn.Clicked() && s.Callbacks.OnOpenScreenCapture != nil {
						s.Callbacks.OnOpenScreenCapture()
					}
				}
				val := s.Settings.ScreenContext
				if platformSwitch(c, "sw-screen-context", &val, "屏幕上下文", pal) {
					if s.Callbacks.OnScreenContextChange != nil {
						s.Callbacks.OnScreenContextChange(val)
					}
				}
			})
		})
}

func (s *SettingsController) clipboardRow(c *ui.Context, pal Palette) {
	extraH := 4
	padV := float32(8)
	if pal.IsMac {
		extraH = 10
		padV = 7
	}
	ui.Row(c).
		MinHeight(float32(settingsRowHeight(pal.IsMac)+extraH)).
		Padding(padV, rowPadX(pal.IsMac)).
		Gap(12).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Children(func() {
			rowLabelWithSub(c, "保留原剪贴板", "润色完成后还原你之前复制的内容", pal)
			val := s.Settings.RestoreClipboardAfterPaste
			if platformSwitch(c, "sw-clipboard", &val, "保留原剪贴板", pal) {
				if s.Callbacks.OnRestoreClipChange != nil {
					s.Callbacks.OnRestoreClipChange(val)
				}
			}
		})
}

func (s *SettingsController) recentsNavRow(c *ui.Context, pal Palette, standalone bool) {
	countSize := float32(12.5)
	if pal.IsMac {
		countSize = 12
	}
	recentsRow := ui.ButtonBase(c.Key("nav-recents")).
		FillWidth().MinHeight(float32(settingsRowHeight(pal.IsMac))).Padding(0, rowPadX(pal.IsMac)).Gap(12).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).
		Cursor(ui.CursorPointer).Label("最近记录")
	if standalone {
		recentsRow.Radius(cardRadius(pal.IsMac))
	} else {
		bottomRad := cardRadius(pal.IsMac)
		recentsRow.Radius(0, 0, bottomRad, bottomRad)
	}
	chevInk := pal.InkMuted
	if recentsRow.Hovered() {
		recentsRow.Background(pal.SubtleHover)
		chevInk = pal.InkSecondary
	}
	recentsRow.Children(func() {
		rowLabel(c, "最近记录", pal)
		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			countText := "暂无"
			if n := len(s.Recents); n > 0 {
				countText = fmt.Sprintf("%d 条", n)
			}
			ui.Text(c, countText).FontSize(countSize).FontWeight(400).TextColor(pal.InkMuted).SingleLine()
			ui.Icon(c, icons.ChevronRight).Size(13, 13).TextColor(chevInk).Shrink(0)
		})
	})
	if recentsRow.Clicked() {
		s.OpenRecents(false)
	}
}

// ==================== Sub-page: 模型（服务商 / API 密钥 / 模型） ====================

func (s *SettingsController) modelPage(c *ui.Context, pal Palette) {
	s.subPageHeader(c, pal, "模型", "model-back")

	spec := providers.Get(s.Settings.API.ProviderID)
	padTop := float32(10)
	padX := float32(20)
	padBottom := float32(20)
	sectionGap := float32(16)
	if pal.IsMac {
		padTop = 10
		padX = 18
		padBottom = 18
		sectionGap = 16
	}

	ui.Scroll(c.Key("model-scroll")).
		TrackScroll(&s.modelScroll).
		Grow(1).MinHeight(0).FillWidth().
		ScrollbarInsets(padTop, 1.5, padBottom, 0).
		ScrollbarStyle(settingsScrollbarStyle(pal)).
		Children(func() {
			ui.Column(c).FillWidth().Padding(padTop, padX, padBottom, padX).Gap(sectionGap).Children(func() {
				s.providerPillsSection(c, pal, spec)

				if pal.IsMac {
					cardBox(c, pal).Children(func() {
						if spec.RequiresKey {
							s.apiKeyBlock(c, pal)
							rowDivider(c, pal)
						}
						s.modelBlock(c, pal, spec)
					})
				} else {
					// WinUI 3: independent SettingsCards stacked with 4px SettingsCardSpacing.
					ui.Column(c).FillWidth().Gap(4).Children(func() {
						if spec.RequiresKey {
							cardBox(c, pal).Children(func() {
								s.apiKeyBlock(c, pal)
							})
						}
						cardBox(c, pal).Children(func() {
							s.modelBlock(c, pal, spec)
						})
					})
				}
			})
		})
}

func providerIconColor(id providers.ProviderID, pal Palette, active bool, hovered bool) ui.Color {
	if active {
		return pal.AccentInk
	}
	if accent, ok := icons.ProviderAccent(id, pal.Dark); ok {
		return accent
	}
	if hovered {
		return pal.InkPrimary
	}
	return pal.InkPrimary.Alpha(0.86)
}

func (s *SettingsController) providerPillsSection(c *ui.Context, pal Palette, activeSpec providers.Spec) {
	headerGap := float32(10)
	pillH := float32(34)
	pillPadL := float32(11)
	pillPadR := float32(13.5)
	pillPadRConfigured := float32(8)
	pillGap := float32(7)
	pillRad := float32(4)
	pillFont := float32(13)
	iconSize := float32(14.5)
	innerGap := float32(5)
	dotSize := float32(5)
	borderW := float32(0.8)
	if pal.IsMac {
		headerGap = 8
		pillH = 30
		pillPadL = 11
		pillPadR = 12.5
		pillPadRConfigured = 9.5
		pillGap = 8
		pillRad = 9
		pillFont = 12.5
		iconSize = 14
		innerGap = 5.5
		dotSize = 5
		borderW = 0.6
	}

	ui.Column(c).FillWidth().Gap(headerGap).Children(func() {
		// Section header: 服务商 + quiet contextual status note on the right
		ui.Row(c).FillWidth().Padding(0, 2).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Text(c, "服务商").FontSize(12.5).FontWeight(500).TextColor(pal.InkSecondary).SingleLine().Shrink(0)
			subtitle := "需配置 API 密钥"
			switch {
			case !activeSpec.RequiresKey:
				subtitle = "本地运行 · 无需密钥"
			case s.Settings.API.HasAPIKey:
				subtitle = "密钥仅保存在本地"
			}
			ui.Text(c, subtitle).FontSize(11.5).FontWeight(400).TextColor(pal.InkMuted).SingleLine().Shrink(1).MinWidth(0)
		})

		// Interactive 5-provider pill strip (wraps cleanly to 3+2 at default widths, 5-in-1 when enlarged)
		ui.Row(c).FillWidth().Wrap().GapX(pillGap).GapY(pillGap).Children(func() {
			for _, p := range providers.All {
				active := p.ID == s.Settings.API.ProviderID
				configured := s.providerConfigured(p.ID)
				padR := pillPadR
				if configured {
					padR = pillPadRConfigured
				}

				pill := ui.ButtonBase(c.Key("provider-pill-"+string(p.ID))).
					Height(pillH).Radius(pillRad).Padding(0, padR, 0, pillPadL).Gap(innerGap).
					AlignItems(ui.Center).Shrink(0).
					Cursor(ui.CursorPointer).Label(p.Label)
				hovered := pill.Hovered()

				var textInk, dotColor ui.Color
				if active {
					bg := pal.Accent
					if hovered {
						bg = pal.AccentHover
					}
					pill.Background(bg)
					if pal.IsMac && pal.Dark {
						pill.Border(borderW, pal.AccentTop)
					} else {
						pill.Border(borderW, bg)
					}
					textInk = pal.AccentInk
					if !pal.IsMac && pal.Dark {
						// Win11 Dark accent is pale slate (#8BA3BE) with dark ink -> deep green dot
						dotColor = ui.Hex("#0f7b0f")
					} else {
						// Dark slate accents (#2F3C4D / #5A7696) with white ink -> luminous mint dot
						dotColor = ui.Hex("#7ee787")
					}
				} else {
					bg := pal.CardBg
					if hovered {
						bg = pal.ControlHover
					}
					pill.Background(bg)
					if pal.IsMac {
						pill.Border(borderW, pal.CardBorder)
					} else {
						pill.Border(borderW, pal.ControlBorder)
					}
					textInk = pal.InkPrimary
					dotColor = pal.StatusOk
				}

				iconInk := providerIconColor(p.ID, pal, active, hovered)
				weight := 400
				if active {
					weight = 500
				}
				pill.Children(func() {
					ui.Icon(c, icons.Provider(p.ID)).Size(iconSize, iconSize).TextColor(iconInk).Shrink(0)
					ui.Text(c, p.Label).FontSize(pillFont).FontWeight(weight).TextColor(textInk).SingleLine()
					if configured {
						ui.Box(c).Size(dotSize, dotSize).Radius(dotSize / 2).Background(dotColor).Shrink(0)
					}
				})
				if pill.Clicked() && !active && s.Callbacks.OnProviderChange != nil {
					s.Callbacks.OnProviderChange(p.ID)
				}
			}
		})
	})
}

func (s *SettingsController) availableModels(spec providers.Spec) []string {
	if spec.RequiresKey && !s.Settings.API.HasAPIKey {
		return nil
	}
	pid := s.Settings.API.ProviderID
	src := s.RemoteModels[pid]
	if len(src) == 0 {
		src = s.Settings.API.Models
	}
	if len(src) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(src)+1)
	out := make([]string, 0, len(src)+1)
	for _, raw := range src {
		m := strings.TrimSpace(raw)
		if m == "" {
			continue
		}
		if _, exists := seen[m]; exists {
			continue
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil
	}
	if cur := strings.TrimSpace(s.Settings.API.Model); cur != "" {
		if _, exists := seen[cur]; !exists {
			out = append([]string{cur}, out...)
		}
	}
	return out
}

func (s *SettingsController) modelBlock(c *ui.Context, pal Palette, spec providers.Spec) {
	ctrlH := float32(34)
	ctrlRad := float32(4)
	padTop, padX, padBot, gap := float32(14), float32(16), float32(16), float32(8)
	labelSize := float32(13)
	ctrlFont := float32(13)
	if pal.IsMac {
		ctrlH = 30
		ctrlRad = 8
		padTop, padX, padBot, gap = 13, 16, 15, 7
		labelSize = 12.5
		ctrlFont = 12.5
	}

	models := s.availableModels(spec)

	ui.Column(c).FillWidth().Padding(padTop, padX, padBot, padX).Gap(gap).Children(func() {
		// Label row: 模型 + optional quiet refresh action when models are loaded
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Text(c, "模型").FontSize(labelSize).FontWeight(500).TextColor(pal.InkSecondary).SingleLine().Shrink(0)
			if len(models) > 0 {
				if s.FetchingModels {
					ui.Box(c).Size(20, 20).Center().Shrink(0).Children(func() {
						drawSizedSpinner(c, "model-header-spinner", 11.5, pal.InkMuted)
					})
				} else {
					refRad := float32(4)
					if pal.IsMac {
						refRad = 5
					}
					refBtn := ui.ButtonBase(c.Key("model-header-refresh")).
						Size(22, 20).Radius(refRad).Center().Shrink(0).
						Cursor(ui.CursorPointer).Label("刷新模型列表").Tooltip("刷新模型列表")
					ink := pal.InkMuted
					if refBtn.Hovered() {
						refBtn.Background(pal.SubtleHover)
						ink = pal.InkPrimary
					}
					refBtn.Children(func() {
						ui.Icon(c, icons.Refresh).Size(12, 12).TextColor(ink)
					})
					if refBtn.Clicked() && s.Callbacks.OnRefreshModels != nil {
						s.Callbacks.OnRefreshModels(s.Settings.API.ProviderID)
					}
				}
			}
		})

		// State A: Cloud provider without API key -> non-interactive muted trigger.
		if spec.RequiresKey && !s.Settings.API.HasAPIKey {
			s.ModelMenuOpen = false
			row := ui.Row(c.Key("model-disabled")).
				FillWidth().Height(ctrlH).Radius(ctrlRad).
				Padding(0, 11, 0, 12).Gap(8).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).
				Background(pal.SubtleBg).Shrink(0)
			if pal.IsMac {
				row.Border(0.6, pal.CardBorder)
			} else {
				row.Border(0.8, pal.CardBorder)
			}
			row.Children(func() {
				ui.Text(c, "请先填写密钥").FontSize(ctrlFont).FontWeight(400).TextColor(pal.InkMuted).SingleLine()
			})
			return
		}

		// State B: Fetching models from provider /v1/models (no cached models yet).
		if s.FetchingModels && len(models) == 0 {
			s.ModelMenuOpen = false
			row := ui.Row(c.Key("model-fetching")).
				FillWidth().Height(ctrlH).Radius(ctrlRad).
				Padding(0, 11, 0, 12).Gap(7).
				AlignItems(ui.Center).
				Background(pal.SubtleBg).Shrink(0)
			if pal.IsMac {
				row.Border(0.6, pal.CardBorder)
			} else {
				row.Border(0.8, pal.CardBorder)
			}
			row.Children(func() {
				drawSizedSpinner(c, "model-spinner", 12, pal.InkMuted)
				cjkEllipsisText(c, "获取中…", pal).FontSize(ctrlFont).FontWeight(400).TextColor(pal.InkMuted).SingleLine()
			})
			return
		}

		// State C: Key saved / Ollama, but no models fetched yet -> clickable refresh trigger.
		if len(models) == 0 {
			s.ModelMenuOpen = false
			ariaLabel := "获取模型列表"
			if !spec.RequiresKey {
				ariaLabel = "未检测到模型 · 重试"
			}
			btn := ui.ButtonBase(c.Key("model-refresh")).
				FillWidth().Height(ctrlH).Radius(ctrlRad).
				Padding(0, 11, 0, 12).Gap(6).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).
				Cursor(ui.CursorPointer).Shrink(0).Label(ariaLabel)
			hovered := btn.Hovered()
			bg := pal.ControlBg
			if hovered {
				bg = pal.ControlHover
			}
			btn.Background(bg)
			if pal.IsMac {
				btn.Border(0.6, pal.ControlBorder)
			} else {
				applyWin11ControlBorder(btn, pal, false, false)
			}

			iconInk := pal.InkMuted
			textInk := pal.InkSecondary
			if hovered {
				iconInk = pal.InkPrimary
				textInk = pal.InkPrimary
			}

			btn.Children(func() {
				if !spec.RequiresKey {
					ui.RichText(c,
						ui.Span{Text: "未检测到模型 · ", Color: pal.InkMuted},
						ui.Span{Text: "重试", Color: pal.AccentInkSoft, Underline: hovered},
					).FontSize(ctrlFont).FontWeight(400).SingleLine()
				} else {
					ui.Text(c, "获取模型列表").FontSize(ctrlFont).FontWeight(400).TextColor(textInk).SingleLine()
				}
				ui.Icon(c, icons.Refresh).Size(12, 12).TextColor(iconInk).Shrink(0)
			})
			if btn.Clicked() && s.Callbacks.OnRefreshModels != nil {
				s.Callbacks.OnRefreshModels(s.Settings.API.ProviderID)
			}
			return
		}

		// State D: Real models available -> full-width read-only scrollable dropdown.
		opts := make([]selectOption, len(models))
		for i, m := range models {
			opts[i] = selectOption{Value: m, Label: m}
		}
		display := strings.TrimSpace(s.Settings.API.Model)
		if display == "" {
			display = models[0]
		}
		chosen := display
		if s.nativeSelect(c, "model-select", &chosen, &s.ModelMenuOpen, display, opts, pal, false, true, func() {
			if s.Callbacks.OnModelDropdownOpen != nil {
				s.Callbacks.OnModelDropdownOpen(s.Settings.API.ProviderID)
			}
		}) {
			if chosen != s.Settings.API.Model && s.Callbacks.OnModelChange != nil {
				s.Callbacks.OnModelChange(chosen)
			}
		}
	})
}

func (s *SettingsController) apiKeyBlock(c *ui.Context, pal Palette) {
	padTop, padX, padBot, gap := float32(14), float32(16), float32(16), float32(8)
	labelSize := float32(13)
	if pal.IsMac {
		padTop, padX, padBot, gap = 13, 16, 15, 7
		labelSize = 12.5
	}

	ui.Column(c).FillWidth().Padding(padTop, padX, padBot, padX).Gap(gap).Children(func() {
		// Line 1: API 密钥 label + inline feedback right beside it (zero height jump)
		ui.Row(c).Gap(8).AlignItems(ui.Center).FillWidth().MinWidth(0).Children(func() {
			ui.Text(c, "API 密钥").FontSize(labelSize).FontWeight(500).TextColor(pal.InkSecondary).SingleLine().Shrink(0)
			if s.VerifyError == "" && s.Notice != nil {
				tone := pal.InkMuted
				if s.Notice.IsError {
					tone = pal.StatusErr
				}
				ui.Row(c).Gap(5).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, s.Notice.Text).FontSize(11.5).FontWeight(400).TextColor(tone).SingleLine()
					if s.Notice.CanUndoKey {
						ui.Text(c, "·").FontSize(11.5).TextColor(pal.InkMuted).SingleLine().Shrink(0)
						undo := ui.ButtonBase(c.Key("undo-clear-key")).KeepFocus().Cursor(ui.CursorPointer).Shrink(0).Label("撤销")
						undo.Children(func() {
							ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icons.Undo).Size(10.5, 10.5).TextColor(pal.AccentInkSoft)
								t := ui.Text(c, "撤销").FontSize(11.5).TextColor(pal.AccentInkSoft).SingleLine()
								if undo.Hovered() {
									t.Underline()
								}
							})
						})
						if undo.Clicked() && s.Callbacks.OnUndoClearAPIKey != nil {
							s.Callbacks.OnUndoClearAPIKey()
						}
					}
				})
			}
		})

		// Line 2: Full-width key input box (34px Win11 / 30px rounded-rect macOS, matching model selector)
		focused := s.keyInputHandle.Focused(c) || s.keyBoxHandle.FocusWithin(c)
		hasErr := s.VerifyError != ""
		placeholder := "sk-..."
		if s.Settings.API.HasAPIKey && s.Settings.API.APIKeyHint != "" {
			placeholder = s.Settings.API.APIKeyHint
		}

		var box ui.Element
		if pal.IsMac {
			bg := pal.ControlBg
			if focused {
				if pal.Dark {
					bg = ui.RGBA(255, 255, 255, 0.11)
				} else {
					bg = pal.ActiveSegBg
				}
			}
			box = ui.Row(c.Key("key-box")).
				Bind(&s.keyBoxHandle).
				FillWidth().Height(30).Radius(8).
				Padding(0, 7, 0, 11).Gap(4).AlignItems(ui.Center).Shrink(0).
				Background(bg)
			if hasErr {
				box.Border(1.2, pal.StatusErr)
			} else if focused {
				box.Border(0.6, pal.Accent).Shadow(0, 0, 0, 2, pal.AccentRing)
			} else {
				box.Border(0.6, pal.ControlBorder)
			}
		} else {
			bg := pal.ControlBg
			if focused {
				bg = pal.ControlHover
			}
			box = ui.Row(c.Key("key-box")).
				Bind(&s.keyBoxHandle).
				FillWidth().Height(34).Radius(4).
				Padding(0, 7, 0, 12).Gap(4).AlignItems(ui.Center).Shrink(0).
				Background(bg)
			applyWin11ControlBorder(box, pal, focused, hasErr)
		}

		box.Children(func() {
			inp := ui.TextInputBase(c.Key(fmt.Sprintf("key-inp-%s-%d", s.Settings.API.ProviderID, s.keySession)), &s.KeyDraft).
				Bind(&s.keyInputHandle).
				Grow(1).MinWidth(0).
				Font(pal.MonoFamily).FontSize(12.5).FontWeight(400).
				TextColor(pal.InkPrimary).
				Placeholder(placeholder).
				PlaceholderColor(pal.InkMuted).
				Disabled(s.VerifyingKey).
				Label("密钥")
			if s.pendingFocusKey {
				inp.Focus()
				s.pendingFocusKey = false
			}
			if !s.KeyVisible {
				inp.Password()
			}
			if inp.Changed() {
				s.KeyDirty = true
				s.VerifyError = ""
			}
			if inp.Submitted() {
				if (s.KeyDirty || s.HasRevealed) && !s.VerifyingKey {
					s.submitKey(false)
				}
			}

			// Right inline icon controls: KeepFocus prevents PointerDown from stealing focus
			// away from the input before Clicked() fires on MouseUp.
			inlineBtnRad := float32(4)
			if pal.IsMac {
				inlineBtnRad = 11
			}
			ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).KeepFocus().Children(func() {
				if focused && s.Settings.API.HasAPIKey && !s.KeyDirty && !s.VerifyingKey {
					clr := ui.ButtonBase(c.Key("clear-key")).
						KeepFocus().
						Size(22, 22).Radius(inlineBtnRad).Center().
						Cursor(ui.CursorPointer).Label("清除密钥").Tooltip("清除密钥")
					ink := pal.InkMuted
					if clr.Hovered() {
						ink = pal.InkPrimary
					}
					clr.Children(func() {
						ui.Icon(c, icons.Close).Size(10, 10).TextColor(ink)
					})
					if clr.Clicked() && s.Callbacks.OnClearAPIKey != nil {
						s.Callbacks.OnClearAPIKey(s.Settings.API.ProviderID)
					}
				}

				switch {
				case s.VerifyingKey:
					ui.Box(c).Size(22, 22).Center().Children(func() {
						drawSizedSpinner(c, "key-spinner", 13.5, pal.InkMuted)
					})
				case s.JustSavedKey:
					ui.Box(c).Size(22, 22).Center().Children(func() {
						ui.Icon(c, icons.Check).Size(13, 13).TextColor(pal.InkSecondary)
					})
				default:
					eyeLabel := "显示密钥"
					eyeSVG := icons.Eye
					if s.KeyVisible {
						eyeLabel = "隐藏密钥"
						eyeSVG = icons.EyeOff
					}
					eye := ui.ButtonBase(c.Key("toggle-eye")).
						KeepFocus().
						Size(22, 22).Radius(inlineBtnRad).Center().
						Cursor(ui.CursorPointer).Label(eyeLabel).Tooltip(eyeLabel)
					ink := pal.InkMuted
					if eye.Hovered() {
						ink = pal.InkPrimary
					}
					eye.Children(func() {
						ui.Icon(c, eyeSVG).Size(13.5, 13.5).TextColor(ink)
					})
					if eye.Clicked() {
						s.toggleEye()
					}
				}
			})
		})

		// Commit or hide revealed key only when focus genuinely leaves the entire key-box.
		if box.FocusLeft() && !s.VerifyingKey {
			if s.KeyDirty && s.VerifyError == "" {
				s.submitKey(false)
			} else if !s.KeyDirty && s.HasRevealed {
				s.ResetKeyEditor()
			}
		}

		// Optional Line 3: VerifyError + 仍要保存 tucked directly beneath the key input.
		if s.VerifyError != "" {
			ui.Row(c).Padding(2, 0, 0, 0).Gap(8).AlignItems(ui.Start).FillWidth().Children(func() {
				ui.Text(c, s.VerifyError).FontSize(11.5).TextColor(pal.StatusErr).Grow(1).MinWidth(0).MaxLines(3)
				forceBtn := ui.ButtonBase(c.Key("force-save")).KeepFocus().Cursor(ui.CursorPointer).Shrink(0).Label("仍要保存")
				forceBtn.Children(func() {
					ui.Text(c, "仍要保存").FontSize(11.5).TextColor(pal.StatusErr).Underline().SingleLine()
				})
				if forceBtn.Clicked() && s.Callbacks.OnCommitAPIKey != nil {
					s.Callbacks.OnCommitAPIKey(s.Settings.API.ProviderID, s.Settings.API.Model, strings.TrimSpace(s.KeyDraft), true)
				}
			})
		}
	})
}

func (s *SettingsController) submitKey(skipVerify bool) {
	trimmed := strings.TrimSpace(s.KeyDraft)
	if trimmed == "" {
		if s.Settings.API.HasAPIKey && s.HasRevealed && s.Callbacks.OnClearAPIKey != nil {
			s.Callbacks.OnClearAPIKey(s.Settings.API.ProviderID)
		} else {
			s.ResetKeyEditor()
		}
		return
	}
	if s.HasRevealed && trimmed == s.RevealedSavedKey {
		s.ResetKeyEditor()
		s.VerifyError = ""
		return
	}
	if s.Callbacks.OnCommitAPIKey != nil {
		s.Callbacks.OnCommitAPIKey(s.Settings.API.ProviderID, s.Settings.API.Model, trimmed, skipVerify)
	}
}

func (s *SettingsController) toggleEye() {
	if s.KeyDirty {
		s.KeyVisible = !s.KeyVisible
		return
	}
	if s.Settings.API.HasAPIKey {
		if s.KeyVisible && s.HasRevealed {
			s.ResetKeyEditor()
		} else if s.Callbacks.OnRevealAPIKey != nil {
			if plain := s.Callbacks.OnRevealAPIKey(s.Settings.API.ProviderID); plain != "" {
				s.RevealedSavedKey = plain
				s.HasRevealed = true
				s.KeyDraft = plain
				s.KeyVisible = true
				s.keySession++
				s.pendingFocusKey = true
			}
		}
		return
	}
	s.KeyVisible = !s.KeyVisible
}

// ==================== Card 2: 通用（外观 / 开机启动 / macOS 辅助功能） ====================

func (s *SettingsController) cardGeneral(c *ui.Context, pal Palette) {
	cardBox(c, pal).Children(func() {
		// Row 1: 外观 (3 icons only: Monitor / Sun / Moon)
		settingsRow(c, pal).Children(func() {
			rowLabel(c, "外观", pal)
			s.themeSegmented(c, pal)
		})

		rowDivider(c, pal)

		// Row 2: 开机启动
		settingsRow(c, pal).Children(func() {
			rowLabel(c, "开机启动", pal)
			val := s.Settings.LaunchAtLogin
			if platformSwitch(c, "sw-login", &val, "开机启动", pal) {
				if s.Callbacks.OnLaunchAtLogin != nil {
					s.Callbacks.OnLaunchAtLogin(val)
				}
			}
		})

		if pal.IsMac {
			// Row 3: macOS only — 辅助功能
			rowDivider(c, pal)
			settingsRow(c, pal).Children(func() {
				rowLabel(c, "辅助功能", pal)
				if s.AccessibilityGranted {
					ui.Row(c).Height(25).Radius(12.5).Padding(0, 10).Gap(5).AlignItems(ui.Center).
						Background(pal.StatusOkBg).Children(func() {
						ui.Icon(c, icons.CheckCirc).Size(12.5, 12.5).TextColor(pal.StatusOk)
						ui.Text(c, "已授权").FontSize(12).FontWeight(500).TextColor(pal.StatusOk).SingleLine()
					})
				} else {
					btn := ui.ButtonBase(c.Key("mac-a11y")).
						Height(25).Radius(12.5).Padding(0, 10).Center().
						Background(pal.StatusWarnBg).Cursor(ui.CursorPointer).Label("去授权")
					btn.Children(func() {
						ui.Text(c, "去授权").FontSize(12).FontWeight(500).TextColor(pal.StatusWarn).SingleLine()
					})
					if btn.Clicked() && s.Callbacks.OnOpenAccessibility != nil {
						s.Callbacks.OnOpenAccessibility()
					}
				}
			})
		}
	})
}

// ==================== Card 3: 关于 ====================

func (s *SettingsController) cardAbout(c *ui.Context, pal Palette) {
	cardRad := cardRadius(pal.IsMac)
	cardBox(c, pal).Children(func() {
		aboutRow := ui.ButtonBase(c.Key("nav-about")).
			FillWidth().MinHeight(float32(settingsRowHeight(pal.IsMac))).Padding(0, rowPadX(pal.IsMac)).Gap(12).
			Radius(cardRad).
			AlignItems(ui.Center).Justify(ui.SpaceBetween).
			Cursor(ui.CursorPointer).Label("关于")
		chevInk := pal.InkMuted
		if aboutRow.Hovered() {
			aboutRow.Background(pal.SubtleHover)
			chevInk = pal.InkSecondary
		}
		aboutRow.Children(func() {
			rowLabel(c, "关于", pal)
			ui.Icon(c, icons.ChevronRight).Size(13, 13).TextColor(chevInk).Shrink(0)
		})
		if aboutRow.Clicked() {
			s.OpenAbout(false)
		}
	})
}

func (s *SettingsController) themeSegmented(c *ui.Context, pal Palette) {
	items := []struct {
		id    store.ThemePreference
		label string
		icon  *ui.SVG
	}{
		{store.ThemeSystem, "跟随系统", icons.Monitor},
		{store.ThemeLight, "浅色", icons.Sun},
		{store.ThemeDark, "深色", icons.Moon},
	}

	outerRad := float32(6)
	outerPad := float32(2)
	btnW := float32(36)
	btnH := float32(28)
	btnRad := float32(4)
	trackBorderW := float32(0.75)
	if pal.IsMac {
		outerRad = 999
		outerPad = 2.5
		btnW = 34
		btnH = 24
		btnRad = 999
		trackBorderW = 0.6
	}

	ui.Row(c).Gap(2).Padding(outerPad).Radius(outerRad).
		Background(pal.SubtleBg).Border(trackBorderW, pal.SegTrackBorder).
		Shrink(0).Children(func() {
		for _, it := range items {
			active := s.Settings.Theme == it.id
			btn := ui.ButtonBase(c.Key("theme-" + string(it.id))).
				Size(btnW, btnH).Radius(btnRad).Center().
				Cursor(ui.CursorPointer).Label(it.label).Tooltip(it.label)
			ink := pal.InkMuted
			if active {
				btn.Background(pal.ActiveSegBg)
				ink = pal.InkPrimary
				if pal.IsMac {
					btn.Border(0.6, pal.ActiveSegBorder)
					if pal.Dark {
						btn.Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.24))
					} else {
						btn.Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.08))
					}
				} else {
					btn.Border(0.75, pal.ActiveSegBorder).
						Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.10))
				}
			} else if btn.Hovered() {
				ink = pal.InkPrimary
				if !pal.IsMac {
					btn.Background(pal.SubtleHover)
				}
			}
			btn.Children(func() {
				ui.Icon(c, it.icon).Size(14.5, 14.5).TextColor(ink)
			})
			if btn.Clicked() && !active && s.Callbacks.OnThemeChange != nil {
				s.Callbacks.OnThemeChange(it.id)
			}
		}
	})
}

// ==================== Native-feel Select & Platform Switch ====================

type selectOption struct {
	Value         string
	Label         string
	DividerBefore bool
}

func (s *SettingsController) nativeSelect(
	c *ui.Context,
	key string,
	selected *string,
	open *bool,
	displayLabel string,
	options []selectOption,
	pal Palette,
	warnDot bool,
	fullWidth bool,
	onOpen func(),
) bool {
	before := *selected
	wasOpen := *open
	sel := ui.SelectBaseOpen(c.Key(key), selected, open)

	if *open && !wasOpen && onOpen != nil {
		onOpen()
	}

	if pal.IsMac {
		if fullWidth {
			bg := pal.ControlBg
			if sel.Trigger.Hovered() || *open {
				bg = pal.ControlHover
			}
			sel.Trigger.
				FillWidth().Height(30).Radius(8).
				Padding(0, 10, 0, 11).Gap(8).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).
				Background(bg).Border(0.6, pal.ControlBorder).
				Cursor(ui.CursorPointer).Shrink(0).
				Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
						if warnDot {
							ui.Box(c).Size(6, 6).Radius(3).Background(pal.StatusWarnDot).Shrink(0)
						}
						ui.Text(c, displayLabel).FontSize(13).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
					})
					ui.Icon(c, icons.ChevronsUpDn).Size(12.5, 12.5).TextColor(pal.InkMuted).Shrink(0)
				})
		} else {
			bg := ui.Transparent
			if sel.Trigger.Hovered() || *open {
				bg = pal.ControlHover
			}
			sel.Trigger.
				Height(28).MaxWidth(240).Radius(8).
				Padding(0, 6, 0, 10).Gap(5).
				AlignItems(ui.Center).Justify(ui.End).
				Background(bg).Cursor(ui.CursorPointer).Shrink(0).
				Children(func() {
					if warnDot {
						ui.Box(c).Size(6, 6).Radius(3).Background(pal.StatusWarnDot).Shrink(0)
					}
					ui.Text(c, displayLabel).FontSize(13).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
					ui.Icon(c, icons.ChevronsUpDn).Size(13, 13).TextColor(pal.InkMuted).Shrink(0)
				})
		}
	} else {
		bg := pal.ControlBg
		if sel.Trigger.Hovered() || *open {
			bg = pal.ControlHover
		}
		if fullWidth {
			sel.Trigger.FillWidth().Height(34)
		} else {
			sel.Trigger.Width(200).Height(32)
		}
		sel.Trigger.
			Radius(4).
			Padding(0, 11, 0, 12).Gap(8).
			AlignItems(ui.Center).Justify(ui.SpaceBetween).
			Background(bg).
			Cursor(ui.CursorPointer).Shrink(0)
		applyWin11ControlBorder(sel.Trigger, pal, false, false)
		targetChev := float32(0)
		if *open {
			targetChev = 180
		}
		chevDeg := sel.Trigger.Animate("chev", targetChev, 140*time.Millisecond)
		sel.Trigger.Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				if warnDot {
					ui.Box(c).Size(6, 6).Radius(3).Background(pal.StatusWarnDot).Shrink(0)
				}
				ui.Text(c, displayLabel).FontSize(13.5).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
			})
			chev := ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(pal.InkMuted).Shrink(0)
			if chevDeg > 0.5 {
				chev.Rotate(chevDeg)
			}
		})
	}

	sel.Popup(func(panel ui.Element) {
		menuW := float32(200)
		maxMenuW := float32(280)
		if pal.IsMac && !fullWidth {
			menuW = 156
			maxMenuW = 240
		}
		if fullWidth {
			if pal.IsMac {
				menuW = 280
				maxMenuW = 368
			} else {
				menuW = 300
				maxMenuW = 388
			}
		}
		rad := float32(8) // WinUI 3 OverlayCornerRadius (8px)
		pad := float32(4)
		borderW := float32(0.75)
		if pal.IsMac {
			rad = 10
			pad = 4
			borderW = 0.75
		}
		if fullWidth {
			panel.AttachTo(sel.Trigger, ui.AnchorBottomStart, ui.AnchorTopStart)
		} else {
			// Align popup right edge flush with trigger right edge so wider labels expand cleanly leftward.
			panel.AttachTo(sel.Trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd)
		}
		panel.
			AttachEdgeMargin(8).
			Margin(4, 0, 0, 0).
			MinWidth(menuW).MaxWidth(maxMenuW).MaxHeight(220).
			Padding(pad).Radius(rad).
			Background(pal.MenuBg).
			Border(borderW, pal.MenuBorder).
			Shadow(0, 10, 26, 0, pal.MenuShadow)

		ui.Scroll(c).Shrink(1).Children(func() {
			for _, opt := range options {
				if opt.DividerBefore {
					ui.Box(c).Height(1).Margin(4, 6).Background(pal.Divider)
				}
				isSelected := opt.Value == *selected
				if pal.IsMac {
					item := sel.Item(opt.Value).
						Height(24).Radius(6).Padding(0, 10, 0, 7).Gap(5).
						AlignItems(ui.Center).Cursor(ui.CursorPointer)
					textInk := pal.InkPrimary
					// Use Highlighted() exclusively (never OR Hovered()) so opening a menu
					// never shows a ghost hover highlight on an unrelated item.
					if item.Highlighted() {
						item.Background(pal.MenuHover)
						textInk = ui.RGB(255, 255, 255)
					}
					item.Children(func() {
						ui.Box(c).Size(13, 13).Center().Shrink(0).Children(func() {
							if isSelected {
								ui.Icon(c, icons.CheckSm).Size(11, 11).TextColor(textInk)
							}
						})
						cjkEllipsisText(c, opt.Label, pal).FontSize(13).FontWeight(400).TextColor(textInk).SingleLine()
					})
				} else {
					item := sel.Item(opt.Value).
						Height(32).Radius(4).Padding(0, 10, 0, 12).
						AlignItems(ui.Center).Cursor(ui.CursorPointer)
					if item.Highlighted() {
						item.Background(pal.MenuHover)
					} else if isSelected {
						item.Background(pal.MenuSelected)
					}
					item.Children(func() {
						if isSelected {
							ui.Box(c).Absolute().Left(2).Top(8).Bottom(8).Width(3).Radius(1.5).Background(pal.Accent)
						}
						cjkEllipsisText(c, opt.Label, pal).FontSize(13).FontWeight(400).TextColor(pal.InkPrimary).SingleLine()
					})
				}
			}
		})
	})

	return *selected != before || sel.Trigger.Changed()
}

// platformSwitch renders an authentic WinUI 3 hollow-track ToggleSwitch on Windows
// and an authentic macOS capsule switch on macOS, with smooth GPU thumb animation.
func platformSwitch(c *ui.Context, key string, on *bool, label string, pal Palette) bool {
	sw := ui.SwitchBase(c.Key(key), on).Label(label).Cursor(ui.CursorPointer).Shrink(0)
	target := float32(0)
	if *on {
		target = 1
	}
	pos := sw.Animate("thumb", target, 145*time.Millisecond)
	hovered := sw.Hovered()

	if pal.IsMac {
		sw.Size(38, 22).Radius(11)
		if *on {
			sw.Gradient(pal.AccentTop, pal.Accent, 180).
				InsetShadow(0, 0.6, 0.5, 0, ui.RGBA(255, 255, 255, 0.24))
		} else {
			bg := pal.SwitchOffTrack
			if hovered {
				bg = pal.SwitchHoverTrack
			}
			sw.Background(bg).
				Border(0.6, pal.SwitchOffBorder).
				InsetShadow(0, 0.5, 1.2, 0, ui.RGBA(0, 0, 0, 0.12))
		}
		sw.Draw(func(p *ui.Painter, r ui.Rect) {
			tx := r.X + 2 + pos*16
			ty := r.Y + 2
			thumb := ui.Rect{X: tx, Y: ty, W: 18, H: 18}
			p.Shadow(thumb, 9, 0, 1.5, 3.5, 0, ui.RGBA(0, 0, 0, 0.22))
			p.Fill(thumb, pal.SwitchOffThumb, 9)
		})
	} else {
		sw.Size(40, 20).Radius(10)
		if *on {
			bg := pal.Accent
			if hovered {
				bg = pal.AccentHover
			}
			sw.Background(bg).Border(1, bg)
		} else {
			bg := pal.SwitchOffTrack
			if hovered {
				bg = pal.SwitchHoverTrack
			}
			sw.Background(bg).Border(1, pal.SwitchOffBorder)
		}
		sw.Draw(func(p *ui.Painter, r ui.Rect) {
			d := float32(12)
			if hovered {
				d = 14
			}
			cx := r.X + 10 + pos*20
			cy := r.Y + r.H/2
			thumb := ui.Rect{X: cx - d/2, Y: cy - d/2, W: d, H: d}
			thumbColor := pal.SwitchOffThumb
			if *on {
				thumbColor = pal.AccentInk
			}
			p.Fill(thumb, thumbColor, d/2)
		})
	}

	return sw.Changed()
}
