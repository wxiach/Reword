package uiapp

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"reword/internal/icons"
)

type HudKind string

const (
	HudHidden    HudKind = "hidden"
	HudRecording HudKind = "recording"
	HudPolishing HudKind = "polishing"
	HudDone      HudKind = "done"
	HudInfo      HudKind = "info"
	HudError     HudKind = "error"
)

type HudAction string

const (
	HudActionNone          HudAction = ""
	HudActionRetry         HudAction = "retry"
	HudActionSettings      HudAction = "settings"
	HudActionVoiceSettings HudAction = "voice-settings"
	HudActionAccessibility HudAction = "accessibility"
)

// HudExitDuration is how long the HUD window stays visible while playing its
// dissolve/sink exit animation before calling Hide().
const HudExitDuration = 210 * time.Millisecond

type HudState struct {
	Kind             HudKind
	Message          string
	CopiedOnly       bool
	Action           HudAction
	AudioLevel       float32 // [0, 1] live microphone RMS level during HudRecording
	RemainingSeconds int     // >0 only during the final countdown window of HudRecording
}

type HudCallbacks struct {
	OnCancel            func()
	OnRetry             func()
	OnOpenSettings      func()
	OnOpenVoiceSettings func()
	OnOpenAccessibility func()
	OnDismiss           func()
	OnHoverChanged      func(hovered bool)
	OnCapsuleBounds     func(r ui.Rect)
}

type HudController struct {
	Platform        string // "windows" or "darwin"
	Dark            bool
	State           HudState
	Exiting         bool
	Callbacks       HudCallbacks
	lastHovered     bool
	lastBounds      ui.Rect
	hadVisibleFrame bool
}

// ResetHover clears cached hover state (e.g. when hiding the HUD programmatically while hovered).
func (h *HudController) ResetHover() {
	h.lastHovered = false
}

// hudPillTransition chooses the motion personality per state:
//   - Icon-only completion circle: light elastic spring so retracting feels fluid and crisp.
//   - Errors & informational states: calm, zero-bounce ease-out (no shake, no bounce).
func hudPillTransition(isCheckmarkOnly bool) ui.ElementTransition {
	anim := ui.Animation{
		Duration: 210 * time.Millisecond,
		Ease:     ui.CubicBezier(0.16, 1, 0.3, 1),
	}
	if isCheckmarkOnly {
		anim = ui.Animation{
			Spring: ui.SpringOptions{
				Duration: 340 * time.Millisecond,
				Bounce:   0.12,
			},
		}
	}
	return ui.ElementTransition{
		Animation:    &anim,
		Position:     true,
		Size:         true,
		Enter:        &ui.Motion{Y: 6, Scale: 0.94, Opacity: 0},
		Exit:         &ui.Motion{Y: 4.5, Scale: 0.88, Opacity: 0},
		ExitDuration: 190 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
}

func hudContentFadeTransition() ui.ElementTransition {
	anim := ui.Animation{
		Delay:     55 * time.Millisecond,
		Duration:  130 * time.Millisecond,
		Ease:      ui.EaseOut,
		NonMotion: true,
	}
	return ui.ElementTransition{
		Animation:    &anim,
		Enter:        &ui.Motion{Opacity: 0},
		Exit:         &ui.Motion{Opacity: 0},
		ExitDuration: 65 * time.Millisecond,
		ExitEase:     ui.EaseOut,
	}
}

func (h *HudController) View(c *ui.Context) {
	isMac := h.Platform == "darwin"
	pal := BuildPalette(isMac, h.Dark)
	ApplyBaseTheme(c, pal)
	c.Root().Background(ui.Transparent)

	// Keep wrapper mounted at fixed window size at all times so pill's Enter
	// and Exit ghosts always animate in-place without parent coordinate shifts.
	isError := h.State.Kind == HudError
	isHiddenOrExiting := h.State.Kind == HudHidden || h.Exiting
	hudPal := pal

	pillH := float32(40)
	pillR := float32(20)

	const errCloseSlotW = float32(30) // 6px bridge + 24px detached circular close orb

	wrapper := ui.Row(c.Key("hud-wrapper")).Fill().Center()
	if isHiddenOrExiting {
		if h.lastHovered {
			h.lastHovered = false
			if h.Callbacks.OnHoverChanged != nil {
				h.Callbacks.OnHoverChanged(false)
			}
		}
		if h.lastBounds != (ui.Rect{}) {
			h.lastBounds = ui.Rect{}
			if h.Callbacks.OnCapsuleBounds != nil {
				h.Callbacks.OnCapsuleBounds(ui.Rect{})
			}
		}
		if h.State.Kind == HudHidden {
			h.hadVisibleFrame = false
		}
		return
	}

	isCheckmarkOnly := h.State.Kind == HudDone && !h.State.CopiedOnly

	wrapper.Children(func() {
		// Symmetric left balance keeps pill dead-center while the detached
		// error close orb sits in the right slot on hover (zero layout shift).
		if isError {
			ui.Box(c.Key("hud-err-left-balance")).Size(errCloseSlotW, 1).Shrink(0)
		}

		pill := ui.Row(c.Key("hud-pill")).
			Height(pillH).
			MaxWidth(468).
			Radius(pillR).
			Center().
			Clip().
			Transition(hudPillTransition(isCheckmarkOnly))

		pillHovered := pill.Hovered()

		// Drive checkmark stroke-draw & pop channels on the persistent pill so
		// HudPolishing -> HudDone animates smoothly from 0 -> 1 after a 105ms
		// beat, while a HUD that starts directly in HudDone renders complete.
		var checkDraw, checkPop float32
		if isCheckmarkOnly {
			if !h.hadVisibleFrame {
				checkDraw = pill.Jump("hud-check-draw", 1)
				checkPop = pill.Jump("hud-check-pop", 1)
			} else {
				checkDraw = pill.AnimateTo("hud-check-draw", 1, ui.Animation{
					Delay:    105 * time.Millisecond,
					Duration: 220 * time.Millisecond,
					Ease:     ui.EaseOut,
				})
				checkPop = pill.AnimateTo("hud-check-pop", 1, ui.Animation{
					Delay: 105 * time.Millisecond,
					Spring: ui.SpringOptions{
						Duration: 260 * time.Millisecond,
						Bounce:   0.16,
					},
				})
			}
		} else {
			pill.Jump("hud-check-draw", 0)
			pill.Jump("hud-check-pop", 0)
		}
		h.hadVisibleFrame = true

		hasRightControl := h.State.Kind == HudRecording ||
			h.State.Kind == HudPolishing ||
			(isError && h.State.Action != HudActionNone)

		if isCheckmarkOnly {
			pill.Width(pillH)
		} else if h.State.Kind == HudRecording {
			// Symmetric left/right padding with equal-width waveform (24px) and close button (24px)
			// keeps "聆听中" optically dead-center inside the pill.
			pill.Padding(6, 10, 6, 10)
		} else {
			padLeft := float32(15)
			if isError || h.State.Kind == HudInfo {
				padLeft = 16
			}
			padRight := padLeft
			if hasRightControl {
				padRight = 8
			}
			pill.Padding(6, padRight, 6, padLeft)
		}

		applyHudSurface(pill, hudPal, isMac)

		pill.Children(func() {
			switch h.State.Kind {
			case HudRecording:
				ui.Row(c.Key("hud-body-recording")).
					Gap(10).
					AlignItems(ui.Center).
					Shrink(0).
					Transition(ui.ElementTransition{
						Exit:         &ui.Motion{Opacity: 0, Scale: 0.90},
						ExitDuration: 85 * time.Millisecond,
						ExitEase:     ui.EaseOut,
					}).
					Children(func() {
						label := "聆听中"
						if h.State.RemainingSeconds > 0 {
							label = fmt.Sprintf("剩余 %d 秒", h.State.RemainingSeconds)
						}
						drawVoiceWaveBars(c, hudPal.InkPrimary, h.State.AudioLevel)
						hudLabel(c, label, hudPal.InkPrimary, hudPal)
						hudCloseButton(c, hudPal, "取消录音", func() {
							if h.Callbacks.OnCancel != nil {
								h.Callbacks.OnCancel()
							}
						})
					})

			case HudPolishing:
				label := strings.TrimSpace(h.State.Message)
				cancelLabel := "取消"
				if label == "" {
					label = "润色中"
					cancelLabel = "取消润色"
				}
				ui.Row(c.Key("hud-body-polishing")).
					Gap(7).
					AlignItems(ui.Center).
					Shrink(0).
					Transition(ui.ElementTransition{
						Exit:         &ui.Motion{Opacity: 0, Scale: 0.88, Blur: 1.5},
						ExitDuration: 90 * time.Millisecond,
						ExitEase:     ui.EaseOut,
					}).
					Children(func() {
						drawOrganicWaveBars(c, hudPal.InkPrimary)
						hudLabel(c, label, hudPal.InkPrimary, hudPal)
						hudCloseButton(c, hudPal, cancelLabel, func() {
							if h.Callbacks.OnCancel != nil {
								h.Callbacks.OnCancel()
							}
						})
					})

			case HudDone:
				if isCheckmarkOnly {
					checkSize := float32(16)
					if isMac {
						checkSize = 18
					}
					ui.Row(c.Key("hud-body-done-check")).
						Fill().
						Center().
						Children(func() {
							drawAnimatedCheckmark(c, checkSize, hudPal.InkPrimary, checkDraw, checkPop)
						})
				} else {
					ui.Row(c.Key("hud-body-done-copied")).
						Gap(7).
						AlignItems(ui.Center).
						Shrink(0).
						Transition(hudContentFadeTransition()).
						Children(func() {
							ui.Icon(c, icons.CheckSm).Size(14, 14).TextColor(hudPal.InkPrimary).Shrink(0)
							hudLabel(c, h.State.Message, hudPal.InkPrimary, hudPal)
						})
				}

			case HudInfo:
				ui.Row(c.Key("hud-body-info")).
					AlignItems(ui.Center).
					Shrink(0).
					Transition(hudContentFadeTransition()).
					Children(func() {
						hudLabel(c, h.State.Message, hudPal.InkPrimary, hudPal)
					})

			case HudError:
				ui.Row(c.Key("hud-body-error")).
					Gap(8).
					AlignItems(ui.Center).
					Shrink(0).
					Transition(hudContentFadeTransition()).
					Children(func() {
						// Option C: iconless neutral capsule with unified restrained red text.
						hudLabel(c, h.State.Message, hudPal.HudErrorInk, hudPal)
						if h.State.Action != HudActionNone {
							switch h.State.Action {
							case HudActionRetry:
								hudActionPill(c, "重试", hudPal, func() {
									if h.Callbacks.OnRetry != nil {
										h.Callbacks.OnRetry()
									}
								})
							case HudActionSettings:
								hudActionPill(c, "去设置", hudPal, func() {
									if h.Callbacks.OnOpenSettings != nil {
										h.Callbacks.OnOpenSettings()
									}
								})
							case HudActionVoiceSettings:
								hudActionPill(c, "去设置", hudPal, func() {
									if h.Callbacks.OnOpenVoiceSettings != nil {
										h.Callbacks.OnOpenVoiceSettings()
									}
								})
							case HudActionAccessibility:
								hudActionPill(c, "去授权", hudPal, func() {
									if h.Callbacks.OnOpenAccessibility != nil {
										h.Callbacks.OnOpenAccessibility()
									}
								})
							}
						}
					})
			}
		})

		hovered := pillHovered
		if isError {
			closeSlot := ui.Row(c.Key("hud-err-close-slot")).
				Size(errCloseSlotW, pillH).
				Padding(0, 0, 0, 6).
				AlignItems(ui.Center).
				Shrink(0)
			if h.lastHovered && closeSlot.Hovered() {
				hovered = true
			}
			closeSlot.Children(func() {
				if hovered {
					hudDetachedCloseOrb(c, hudPal, isMac, "关闭提示", func() {
						if h.Callbacks.OnDismiss != nil {
							h.Callbacks.OnDismiss()
						}
					})
				}
			})
		}

		if hovered != h.lastHovered {
			h.lastHovered = hovered
			if h.Callbacks.OnHoverChanged != nil {
				h.Callbacks.OnHoverChanged(hovered)
			}
		}

		inputBounds := pill.Bounds()
		if isError && hovered && inputBounds.W > 0 && inputBounds.H > 0 {
			inputBounds.W += errCloseSlotW
		}
		if inputBounds.W > 0 && inputBounds.H > 0 && inputBounds != h.lastBounds {
			h.lastBounds = inputBounds
			if h.Callbacks.OnCapsuleBounds != nil {
				h.Callbacks.OnCapsuleBounds(inputBounds)
			}
		}
	})
}

func applyHudSurface(el ui.Element, hudPal Palette, isMac bool) {
	if isMac {
		farY := float32(6)
		farBlur := float32(16)
		if hudPal.Dark {
			farY = 7
			farBlur = 17
		}
		el.Background(hudPal.HudSurfaceTop).
			Border(0.75, hudPal.HudBorder).
			Shadow(0, farY, farBlur, 0, hudPal.HudShadow).
			Shadow(0, 1.5, 4, 0, hudPal.HudShadowNear)
		return
	}
	el.Background(hudPal.HudSurfaceTop).
		Border(0.75, hudPal.HudBorder).
		Shadow(0, 8, 22, 0, hudPal.HudShadow).
		Shadow(0, 2, 5, 0, hudPal.HudShadowNear)
}

func hudDetachedCloseOrb(c *ui.Context, pal Palette, isMac bool, ariaLabel string, onClick func()) {
	btn := ui.ButtonBase(c.Key("hud-err-close-orb")).
		Size(24, 24).
		Radius(12).
		Center().
		Shrink(0).
		Cursor(ui.CursorPointer).
		Label(ariaLabel).
		Transition(ui.ElementTransition{
			Duration: 150 * time.Millisecond,
			Ease:     ui.EaseOut,
			Enter:    &ui.Motion{X: -4, Opacity: 0, Scale: 0.82},
			Exit:     &ui.Motion{X: -4, Opacity: 0, Scale: 0.82},
		})
	applyHudSurface(btn, pal, isMac)
	ink := pal.HudCloseInk
	if btn.Hovered() {
		ink = pal.InkPrimary
	}
	btn.Children(func() {
		ui.Icon(c, icons.HudClose).Size(9.5, 9.5).TextColor(ink)
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

// cjkEllipsisText renders text with a vertically centered ellipsis on non-macOS
// hosts (where Windows Segoe UI / Microsoft YaHei UI place U+2026 near the
// baseline, including during cross-platform macOS previews on Windows), while
// real macOS uses PingFang SC's native centered ellipsis and preserving the
// exact Unicode text string for accessibility and tests.
func cjkEllipsisText(c *ui.Context, text string) ui.Element {
	if runtime.GOOS != "darwin" && strings.ContainsRune(text, '…') {
		parts := strings.Split(text, "…")
		spans := make([]ui.Span, 0, len(parts)*2-1)
		for i, part := range parts {
			if part != "" {
				spans = append(spans, ui.Span{Text: part})
			}
			if i < len(parts)-1 {
				spans = append(spans, ui.Span{
					Text:          "…",
					BaselineShift: 3.1,
					LetterSpacing: 0.3,
				})
			}
		}
		return ui.RichText(c, spans...)
	}
	return ui.Text(c, text)
}

func hudLabel(c *ui.Context, text string, color ui.Color, pal Palette) {
	weight := 500
	size := float32(14)
	if pal.IsMac {
		size = 13.5
	}
	cjkEllipsisText(c, text).
		FontSize(size).
		FontWeight(weight).
		TextColor(color).
		SingleLine().
		MaxWidth(310)
}

func hudActionPill(c *ui.Context, label string, pal Palette, onClick func()) {
	btn := ui.ButtonBase(c.Key("hud-act-" + label)).
		Height(24).
		Radius(12).
		Padding(0, 10).
		Center().
		Shrink(0).
		Background(pal.HudChipBg).
		Cursor(ui.CursorPointer).
		Label(label)
	ink := pal.HudChipInk
	if btn.Hovered() {
		btn.Background(pal.HudChipHover)
		ink = pal.InkPrimary
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(11.5).FontWeight(400).TextColor(ink).SingleLine()
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func hudCloseButton(c *ui.Context, pal Palette, ariaLabel string, onClick func()) {
	btn := ui.ButtonBase(c.Key("hud-close")).
		Size(24, 24).
		Radius(12).
		Center().
		Shrink(0).
		Background(ui.Transparent).
		Cursor(ui.CursorPointer).
		Label(ariaLabel)
	ink := pal.HudCloseInk
	if btn.Hovered() {
		btn.Background(pal.HudChipBg)
		ink = pal.InkPrimary
	}
	btn.Children(func() {
		ui.Icon(c, icons.HudClose).Size(10, 10).TextColor(ink)
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

// drawAnimatedCheckmark strokes the completion checkmark along its path from
// left to right using Path.Trim while applying a subtle spring scale pop.
func drawAnimatedCheckmark(c *ui.Context, size float32, ink ui.Color, drawProgress, popProgress float32) {
	ui.Box(c.Key("hud-check-draw-box")).Size(size, size).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		if drawProgress <= 0.001 {
			return
		}
		prog := drawProgress
		if prog > 1 {
			prog = 1
		}
		alpha := prog / 0.28
		if alpha > 1 {
			alpha = 1
		}
		scale := 0.84 + 0.16*popProgress
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		unit := size / 16.0

		var path ui.Path
		path.Cap(ui.RoundCap).Join(ui.RoundJoin)
		path.MoveTo(r.X+3.5*unit, r.Y+8.5*unit).
			LineTo(r.X+6.5*unit, r.Y+11.5*unit).
			LineTo(r.X+12.5*unit, r.Y+5.0*unit)

		strokeW := 1.85 * unit
		p.Transform(ui.Scaling(scale, scale), cx, cy, func() {
			p.StrokePath(path.Trim(0, prog), strokeW, ink.Alpha(alpha))
		})
	})
}

// drawVoiceWaveBars renders 5 vivid acoustic bars driven by the live dBFS microphone level.
// At silence they rest as subtle low dots; while speaking they bounce dynamically up to 19px.
func drawVoiceWaveBars(c *ui.Context, ink ui.Color, level float32) {
	ui.Box(c.Key("hud-voice-wave")).Size(24, 20).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		p.AnimationFrame()
		t := float64(p.Now().UnixMilli()%60000) / 1000.0
		lvl := float64(level)
		if lvl < 0 {
			lvl = 0
		}
		if lvl > 1 {
			lvl = 1
		}

		const (
			barW = float32(2.6)
			gap  = float32(2.4)
		)
		specs := [5]struct {
			env   float64
			freq1 float64
			p1    float64
			freq2 float64
			p2    float64
		}{
			{0.68, 10.5, 0.3, 16.7, 1.2},
			{0.92, 12.8, 1.9, 19.3, 0.5},
			{1.00, 11.4, 3.1, 17.9, 2.4},
			{0.90, 13.5, 0.8, 20.1, 1.7},
			{0.66, 9.8, 2.5, 15.6, 0.9},
		}

		totalW := 5*barW + 4*gap
		startX := r.X + (r.W-totalW)/2
		cy := r.Y + r.H/2

		for i, sp := range specs {
			// Dual-harmonic modulation gives each bar lively independent motion while speaking.
			mod := 0.55*(0.5+0.5*math.Sin(t*sp.freq1+sp.p1)) + 0.45*(0.5+0.5*math.Sin(t*sp.freq2+sp.p2))
			// Idle gentle breath (3.2..4.6px) vs full energetic voice bounce (up to ~19px).
			idleH := 3.2 + 1.4*mod*sp.env
			voiceBoost := math.Pow(lvl, 0.82) * sp.env * (0.42 + 0.58*mod) * 16.0
			h := float32(idleH + voiceBoost)
			if h > r.H {
				h = r.H
			}
			alpha := float32(0.48 + math.Min(lvl*0.52, 0.52))

			x := startX + float32(i)*(barW+gap)
			y := cy - h/2
			p.Fill(ui.Rect{X: x, Y: y, W: barW, H: h}, ink.Alpha(alpha), barW/2)
		}
	})
}

// drawOrganicWaveBars draws 4 naturally breathing vertical waveform bars using
// a symmetric envelope (taller inner bars) and dual incommensurate harmonics so
// the motion feels alive and acoustic rather than a mechanical left-to-right loop.
func drawOrganicWaveBars(c *ui.Context, ink ui.Color) {
	ui.Box(c.Key("hud-wave")).Size(18, 16).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		p.AnimationFrame()
		t := float64(p.Now().UnixMilli()%60000) / 1000.0

		const (
			barW = float32(2.3)
			gap  = float32(2.6)
		)
		// Symmetric acoustic envelope + golden-ratio secondary harmonics per bar.
		specs := [4]struct {
			minH, maxH float64
			w1, p1     float64
			w2, p2     float64
		}{
			{4.0, 9.2, 4.1, 0.0, 6.63, 1.1},
			{5.2, 14.5, 4.7, 1.35, 7.60, 2.7},
			{5.0, 13.8, 4.3, 2.55, 6.96, 0.4},
			{3.8, 8.8, 4.9, 0.85, 7.93, 2.0},
		}

		totalW := 4*barW + 3*gap
		startX := r.X + (r.W-totalW)/2
		cy := r.Y + r.H/2

		for i, sp := range specs {
			// Blend two smooth waves so peaks ebb & swell organically.
			raw := 0.62*(0.5+0.5*math.Sin(t*sp.w1+sp.p1)) + 0.38*(0.5+0.5*math.Sin(t*sp.w2+sp.p2))
			eased := raw * raw * (3 - 2*raw)
			h := float32(sp.minH + eased*(sp.maxH-sp.minH))
			alpha := float32(0.52 + eased*0.44)

			x := startX + float32(i)*(barW+gap)
			y := cy - h/2
			p.Fill(ui.Rect{X: x, Y: y, W: barW, H: h}, ink.Alpha(alpha), barW/2)
		}
	})
}

func drawSizedSpinner(c *ui.Context, key string, size float32, ink ui.Color) {
	ui.Box(c.Key(key)).Size(size, size).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		p.AnimationFrame()
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		radius := size * 0.378

		var circle ui.Path
		circle.Circle(cx, cy, radius)

		// Ultra-faint continuous base track ring
		p.StrokePath(&circle, 1.15, ink.Alpha(0.16))

		// Continuous GPU conic-gradient tapered arc (0.9s per revolution)
		angle := float32(p.Now().UnixMilli()%900) / 900.0 * 360.0
		p.StrokePathConicGradient(&circle, 1.2, ui.ConicGradient{
			Angle: angle,
			Stops: []ui.GradientStop{
				{Color: ink.Alpha(0.0), At: 0.0},
				{Color: ink.Alpha(0.0), At: 0.22},
				{Color: ink.Alpha(0.28), At: 0.58},
				{Color: ink.Alpha(0.90), At: 0.96},
				{Color: ink.Alpha(0.0), At: 1.0},
			},
		})
	})
}

// estimateTextWidthDIP estimates rendered width in DIPs at fontSize for mixed
// CJK / full-width and half-width ASCII text.
func estimateTextWidthDIP(s string, fontSize float64) int {
	var total float64
	for _, r := range s {
		switch {
		case r == '…' || r == '·' || r == '—':
			total += fontSize * 0.72
		case r >= 0x2E80 || (r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x2000 && r <= 0x206F):
			total += fontSize * 1.02
		case r == ' ' || r == 'i' || r == 'l' || r == 'I' || r == '.' || r == ',' || r == ':' || r == ';' || r == '!' || r == '-' || r == '/' || r == '(' || r == ')':
			total += fontSize * 0.36
		case r >= 'A' && r <= 'Z':
			total += fontSize * 0.68
		default:
			total += fontSize * 0.56
		}
	}
	return int(math.Ceil(total))
}

// EstimatedHudWidth estimates the capsule width for a given HUD state.
func EstimatedHudWidth(state HudState) int {
	if state.Kind == HudDone && !state.CopiedOnly {
		return 40
	}

	msg := state.Message
	if state.Kind == HudPolishing && strings.TrimSpace(msg) == "" {
		msg = "润色中"
	}
	if state.Kind == HudRecording {
		if state.RemainingSeconds > 0 {
			msg = fmt.Sprintf("剩余 %d 秒", state.RemainingSeconds)
		} else {
			msg = "聆听中"
		}
	}

	textW := estimateTextWidthDIP(msg, 13.0) + 4
	if textW > 310 {
		textW = 310
	}

	var w int
	switch state.Kind {
	case HudRecording:
		// left pad (10) + wave (24) + gap (10) + text + gap (10) + close (24) + right pad (10)
		w = 10 + 24 + 10 + textW + 10 + 24 + 10
	case HudPolishing:
		// left pad (15) + wave (18) + gap (7) + text + gap (7) + close (24) + right pad (8)
		w = 15 + 18 + 7 + textW + 7 + 24 + 8
	case HudError:
		// Iconless capsule; close button reveals on hover only.
		w = 15 + textW
		switch state.Action {
		case HudActionRetry:
			w += 8 + 44 + 6
		case HudActionSettings, HudActionVoiceSettings, HudActionAccessibility:
			w += 8 + 56 + 6
		default:
			w += 15
		}
	case HudInfo:
		// Iconless compact capsule.
		w = 15 + textW + 15
	default:
		// HudDone(CopiedOnly): left pad (14) + icon (14) + gap (7) + text + right pad (14)
		w = 14 + 14 + 7 + textW + 14
	}
	if w < 88 {
		w = 88
	}
	if w > 468 {
		w = 468
	}
	return w
}
