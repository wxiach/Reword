package icons

import (
	_ "embed"
	"runtime"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed tray_windows.png
var trayWindowsPNG []byte

//go:embed tray_darwin_template.png
var trayDarwinTemplatePNG []byte

//go:embed about_bear.png
var aboutBearPNG []byte

var (
	aboutBitmapOnce sync.Once
	aboutBitmap     *ui.Bitmap
)

func strokeSVG(viewBox string, strokeWidth string, body string) *ui.SVG {
	return ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="` + viewBox + `" fill="none" stroke="currentColor" stroke-width="` + strokeWidth + `" stroke-linecap="round" stroke-linejoin="round">` + body + `</svg>`,
	))
}

var (
	// RewordLogo is the A4 Honey-Ochre Bear 16–18px vector badge
	// for the Settings titlebar and in-app branding.
	RewordLogo = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none">` +
			`<defs><clipPath id="bd_clip"><rect x="0.75" y="0.75" width="22.5" height="22.5" rx="5.5"/></clipPath></defs>` +
			`<g clip-path="url(#bd_clip)">` +
			`<rect x="0.75" y="0.75" width="22.5" height="22.5" rx="5.5" fill="#647593"/>` +
			`<circle cx="5.2" cy="6.1" r="2.55" fill="#D49234"/>` +
			`<circle cx="15.8" cy="6.0" r="2.55" fill="#D49234"/>` +
			`<path d="M -0.5 14.5 C 1.8 9.2 4.8 4.9 10.6 5.0 C 16.2 5.1 19.6 8.5 20.1 13.4 C 20.3 15.6 19.8 17.0 19.2 18.0 L 20.2 24.0 L -0.5 24.0 Z" fill="#D49234"/>` +
			`<circle cx="9.1" cy="9.4" r="0.72" fill="#2D2321"/>` +
			`<circle cx="15.6" cy="9.3" r="0.72" fill="#2D2321"/>` +
			`<ellipse cx="12.7" cy="11.9" rx="3.1" ry="2.0" fill="#2D2321"/>` +
			`<rect x="11.5" y="15.1" width="2.4" height="0.9" rx="0.45" fill="#2D2321"/>` +
			`</g>` +
			`<rect x="0.75" y="0.75" width="22.5" height="22.5" rx="5.5" stroke="#FFFFFF" stroke-opacity="0.16" stroke-width="0.9"/>` +
			`</svg>`,
	))

	RewordTrayTemplate = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none">` +
			`<circle cx="5.3" cy="6.35" r="3.45" fill="currentColor"/>` +
			`<circle cx="18.7" cy="6.35" r="3.45" fill="currentColor"/>` +
			`<ellipse cx="12.0" cy="13.3" rx="9.8" ry="7.8" fill="currentColor"/>` +
			`</svg>`,
	))

	// Theme icons (exact 3 icons: Monitor / Sun / Moon)
	Monitor = strokeSVG("0 0 24 24", "1.55", `<rect x="2.5" y="3.5" width="19" height="13.5" rx="2"/><path d="M8.5 20.5h7M12 17v3.5"/>`)
	Sun     = strokeSVG("0 0 24 24", "1.55", `<circle cx="12" cy="12" r="3.8"/><path d="M12 2.5v2M12 19.5v2M5.28 5.28l1.42 1.42M17.3 17.3l1.42 1.42M2.5 12h2M19.5 12h2M6.7 17.3l-1.42 1.42M18.72 5.28l-1.42 1.42"/>`)
	Moon    = strokeSVG("0 0 24 24", "1.55", `<path d="M12 3.2a6 6 0 0 0 8.8 8.8 8.8 8.8 0 1 1-8.8-8.8Z"/>`)

	// Select & navigation chevrons
	ChevronDown  = strokeSVG("0 0 16 16", "1.35", `<path d="M4.2 6.2L8 10l3.8-3.8"/>`)
	ChevronsUpDn = strokeSVG("0 0 16 16", "1.35", `<path d="M5.2 6.2L8 3.5l2.8 2.7M5.2 9.8L8 12.5l2.8-2.7"/>`)
	ChevronRight = strokeSVG("0 0 16 16", "1.45", `<path d="M6.2 4.2L10 8l-3.8 3.8"/>`)
	ChevronLeft  = strokeSVG("0 0 16 16", "1.45", `<path d="M9.8 4.2L6 8l3.8 3.8"/>`)

	// Window & input chrome
	WinClose = strokeSVG("0 0 10 10", "1.02", `<path d="M1 1L9 9M9 1L1 9"/>`)
	Close    = strokeSVG("0 0 12 12", "1.15", `<path d="M2.8 2.8L9.2 9.2M9.2 2.8L2.8 9.2"/>`)
	HudClose = strokeSVG("0 0 12 12", "1.08", `<path d="M2.75 2.75L9.25 9.25M9.25 2.75L2.75 9.25"/>`)

	// API key row actions
	Eye       = strokeSVG("0 0 24 24", "1.55", `<path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0"/><circle cx="12" cy="12" r="3"/>`)
	EyeOff    = strokeSVG("0 0 24 24", "1.55", `<path d="M10.733 5.076a10.744 10.744 0 0 1 11.205 6.575 1 1 0 0 1 0 .696 10.747 10.747 0 0 1-1.444 2.49"/><path d="M14.084 14.158a3 3 0 0 1-4.242-4.242"/><path d="M17.479 17.499a10.75 10.75 0 0 1-15.417-5.151 1 1 0 0 1 0-.696 10.75 10.75 0 0 1 4.446-5.143"/><path d="m2 2 20 20"/>`)
	Check     = strokeSVG("0 0 16 16", "1.55", `<path d="M3.2 8.4L6.4 11.5L12.8 4.8"/>`)
	CheckSm   = strokeSVG("0 0 16 16", "1.8", `<path d="M3.5 8.5L6.5 11.5L12.5 5"/>`)
	CheckCirc = strokeSVG("0 0 16 16", "1.45", `<circle cx="8" cy="8" r="6"/><path d="M5.5 8.2L7.2 9.9L10.7 6.3"/>`)
	Undo      = strokeSVG("0 0 16 16", "1.5", `<path d="M4.6 6.2H9.6C11.4 6.2 12.8 7.5 12.8 9.2C12.8 10.9 11.4 12.2 9.6 12.2H6.4M4.6 6.2L6.9 4M4.6 6.2L6.9 8.4"/>`)
	Refresh   = strokeSVG("0 0 16 16", "1.4", `<path d="M13.2 8a5.2 5.2 0 1 1-1.35-3.5M13.2 2.8v2.7h-2.7"/>`)

	// HUD whisper-light icons (strictly monochrome bare ultra-thin strokes, zero disk backdrop, zero color)
	HudDone = strokeSVG("0 0 16 16", "1.22", `<path d="M3.1 8.3L6.3 11.4L12.9 4.7"/>`)
	HudUndo = strokeSVG("0 0 16 16", "1.2", `<path d="M4.6 6.2H9.6C11.4 6.2 12.8 7.5 12.8 9.2C12.8 10.9 11.4 12.2 9.6 12.2H6.4M4.6 6.2L6.9 4M4.6 6.2L6.9 8.4"/>`)
	HudInfo = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none"><circle cx="8" cy="5.0" r="0.78" fill="currentColor"/><path d="M8 7.3V11.3" stroke="currentColor" stroke-width="1.2" stroke-linecap="round"/></svg>`,
	))
	HudError = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none"><circle cx="8" cy="8" r="5.9" stroke="currentColor" stroke-width="1.15" stroke-opacity="0.88"/><path d="M8 4.8V8.5" stroke="currentColor" stroke-width="1.2" stroke-linecap="round"/><circle cx="8" cy="11.0" r="0.72" fill="currentColor"/></svg>`,
	))
)

// DrawRewordMark renders the crisp vector Reword brand mark fitted cleanly inside r.
func DrawRewordMark(p *ui.Painter, r ui.Rect) {
	p.Image(RewordLogo, r, ui.Contain)
}

// TrayIconWindowsPNG returns the embedded 64x64 rounded-square RGBA PNG
// generated from the Option D Speech-Contour Bear master for Windows tray/taskbar.
func TrayIconWindowsPNG() []byte {
	return trayWindowsPNG
}

// TrayIconDarwinTemplatePNG returns the embedded 36x36 (@2x of 18pt) pure-black
// monochrome template PNG for macOS NSStatusBar (IconIsTemplate = true).
func TrayIconDarwinTemplatePNG() []byte {
	return trayDarwinTemplatePNG
}

// TrayIconPNG returns the platform-appropriate tray / menu bar PNG bytes.
func TrayIconPNG() []byte {
	if runtime.GOOS == "darwin" {
		return trayDarwinTemplatePNG
	}
	return trayWindowsPNG
}

// AboutIconPNG returns the embedded 160x160 lossless full-bleed Option D Bear PNG
// for high-DPI rendering in the About page hero.
func AboutIconPNG() []byte {
	return aboutBearPNG
}

// AboutIconBitmap returns the cached decoded *ui.Bitmap for AboutIconPNG.
func AboutIconBitmap() *ui.Bitmap {
	aboutBitmapOnce.Do(func() {
		if bmp, err := ui.DecodeBitmap(aboutBearPNG); err == nil {
			aboutBitmap = bmp
		}
	})
	return aboutBitmap
}
