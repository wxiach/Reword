package uiapp

import "github.com/egoist/mygo/ui"

// Palette holds platform-specific light/dark color tokens matching
// Win11 Fluent 2 (Mica) and macOS HIG visual specs.
type Palette struct {
	IsMac bool
	Dark  bool

	FontFamily string
	MonoFamily string

	ShellBg    ui.Color
	CardBg     ui.Color
	CardBorder    ui.Color
	Divider       ui.Color

	ControlBg        ui.Color
	ControlHover     ui.Color
	ControlBorder    ui.Color
	ControlBorderBot ui.Color

	MenuBg       ui.Color
	MenuBorder   ui.Color
	MenuShadow   ui.Color
	MenuHover    ui.Color
	MenuSelected ui.Color

	SubtleBg        ui.Color
	SubtleHover     ui.Color
	SegTrackBorder  ui.Color
	ActiveSegBg     ui.Color
	ActiveSegBorder ui.Color

	InkPrimary   ui.Color
	InkSecondary ui.Color
	InkMuted     ui.Color
	WinCloseInk  ui.Color

	Accent        ui.Color
	AccentTop     ui.Color // macOS switch gradient top
	AccentHover   ui.Color
	AccentInk     ui.Color
	AccentSoft    ui.Color
	AccentInkSoft ui.Color
	AccentRing    ui.Color

	StatusOk      ui.Color
	StatusOkBg    ui.Color
	StatusWarn    ui.Color
	StatusWarnBg  ui.Color
	StatusWarnDot ui.Color
	StatusErr     ui.Color

	SwitchOffTrack   ui.Color
	SwitchHoverTrack ui.Color
	SwitchOffBorder  ui.Color
	SwitchOffThumb   ui.Color

	HudSurfaceTop ui.Color
	HudBorder     ui.Color
	HudShadow     ui.Color
	HudShadowNear ui.Color
	HudErrorInk   ui.Color
	HudChipBg     ui.Color
	HudChipHover  ui.Color
	HudChipInk    ui.Color
	HudCloseInk   ui.Color
}

func BuildPalette(isMac, dark bool) Palette {
	if isMac {
		if dark {
			return Palette{
				IsMac:            true,
				Dark:             true,
				FontFamily:       "SF Pro Text, PingFang SC, Segoe UI Variable Text, Microsoft YaHei UI, Helvetica Neue",
				MonoFamily:       "SF Mono, Cascadia Mono, Consolas, monospace",
				ShellBg:          ui.Hex("#1E1E20"),
				CardBg:           ui.RGBA(255, 255, 255, 0.055),
				CardBorder:       ui.RGBA(255, 255, 255, 0.085),
				Divider:          ui.RGBA(255, 255, 255, 0.075),
				ControlBg:        ui.RGBA(255, 255, 255, 0.068),
				ControlHover:     ui.RGBA(255, 255, 255, 0.12),
				ControlBorder:    ui.RGBA(255, 255, 255, 0.09),
				ControlBorderBot: ui.RGBA(255, 255, 255, 0.09),
				MenuBg:           ui.Hex("#2B2B30"),
				MenuBorder:       ui.RGBA(255, 255, 255, 0.12),
				MenuShadow:       ui.RGBA(0, 0, 0, 0.48),
				MenuHover:        ui.Hex("#526584"),
				MenuSelected:     ui.RGBA(255, 255, 255, 0.08),
				SubtleBg:         ui.RGBA(255, 255, 255, 0.078),
				SubtleHover:      ui.RGBA(255, 255, 255, 0.13),
				SegTrackBorder:   ui.RGBA(255, 255, 255, 0.09),
				ActiveSegBg:      ui.RGBA(255, 255, 255, 0.16),
				ActiveSegBorder:  ui.RGBA(255, 255, 255, 0.18),
				InkPrimary:       ui.Hex("#f5f5f7"),
				InkSecondary:     ui.RGBA(245, 245, 247, 0.74),
				InkMuted:         ui.RGBA(245, 245, 247, 0.50),
				WinCloseInk:      ui.RGBA(245, 245, 247, 0.85),
				Accent:           ui.Hex("#6A7EA0"),
				AccentTop:        ui.Hex("#7B90B5"),
				AccentHover:      ui.Hex("#768BAE"),
				AccentInk:        ui.RGB(255, 255, 255),
				AccentSoft:       ui.RGBA(106, 126, 160, 0.22),
				AccentInkSoft:    ui.Hex("#AEC0DC"),
				AccentRing:       ui.RGBA(123, 144, 181, 0.42),
				StatusOk:         ui.Hex("#7ee787"),
				StatusOkBg:       ui.RGBA(74, 222, 128, 0.15),
				StatusWarn:       ui.Hex("#fbbf24"),
				StatusWarnBg:     ui.RGBA(245, 158, 11, 0.16),
				StatusWarnDot:    ui.Hex("#fbbf24"),
				StatusErr:        ui.Hex("#fca5a5"),
				SwitchOffTrack:   ui.RGBA(255, 255, 255, 0.14),
				SwitchHoverTrack: ui.RGBA(255, 255, 255, 0.18),
				SwitchOffBorder:  ui.RGBA(255, 255, 255, 0.16),
				SwitchOffThumb:   ui.RGB(255, 255, 255),
				HudSurfaceTop:    ui.Hex("#28282C"),
				HudBorder:        ui.RGBA(255, 255, 255, 0.12),
				HudShadow:        ui.RGBA(0, 0, 0, 0.34),
				HudShadowNear:    ui.RGBA(0, 0, 0, 0.20),
				HudErrorInk:      ui.Hex("#F2837E"),
				HudChipBg:        ui.RGBA(255, 255, 255, 0.11),
				HudChipHover:     ui.RGBA(255, 255, 255, 0.18),
				HudChipInk:       ui.RGBA(245, 245, 247, 0.90),
				HudCloseInk:      ui.RGBA(245, 245, 247, 0.50),
			}
		}
		return Palette{
			IsMac:            true,
			Dark:             false,
			FontFamily:       "SF Pro Text, PingFang SC, Segoe UI Variable Text, Microsoft YaHei UI, Helvetica Neue",
			MonoFamily:       "SF Mono, Cascadia Mono, Consolas, monospace",
			ShellBg:          ui.Hex("#F5F5F7"),
			CardBg:           ui.RGB(255, 255, 255),
			CardBorder:       ui.RGBA(0, 0, 0, 0.065),
			Divider:          ui.RGBA(0, 0, 0, 0.065),
			ControlBg:        ui.RGBA(15, 23, 42, 0.056),
			ControlHover:     ui.RGBA(15, 23, 42, 0.088),
			ControlBorder:    ui.RGBA(15, 23, 42, 0.075),
			ControlBorderBot: ui.RGBA(15, 23, 42, 0.075),
			MenuBg:           ui.RGB(255, 255, 255),
			MenuBorder:       ui.RGBA(0, 0, 0, 0.10),
			MenuShadow:       ui.RGBA(0, 0, 0, 0.14),
			MenuHover:        ui.Hex("#516280"),
			MenuSelected:     ui.RGBA(0, 0, 0, 0.05),
			SubtleBg:         ui.RGBA(0, 0, 0, 0.052),
			SubtleHover:      ui.RGBA(0, 0, 0, 0.085),
			SegTrackBorder:   ui.RGBA(0, 0, 0, 0.055),
			ActiveSegBg:      ui.RGB(255, 255, 255),
			ActiveSegBorder:  ui.RGBA(0, 0, 0, 0.075),
			InkPrimary:       ui.Hex("#1d1d1f"),
			InkSecondary:     ui.Hex("#51545f"),
			InkMuted:         ui.Hex("#767a86"),
			WinCloseInk:      ui.Hex("#1d1d1f"),
			Accent:           ui.Hex("#516280"),
			AccentTop:        ui.Hex("#617496"),
			AccentHover:      ui.Hex("#5B6E8F"),
			AccentInk:        ui.RGB(255, 255, 255),
			AccentSoft:       ui.RGBA(81, 98, 128, 0.12),
			AccentInkSoft:    ui.Hex("#495A77"),
			AccentRing:       ui.RGBA(81, 98, 128, 0.30),
			StatusOk:         ui.Hex("#1b8a3e"),
			StatusOkBg:       ui.RGBA(34, 197, 94, 0.14),
			StatusWarn:       ui.Hex("#b45309"),
			StatusWarnBg:     ui.RGBA(245, 158, 11, 0.16),
			StatusWarnDot:    ui.Hex("#f59e0b"),
			StatusErr:        ui.Hex("#b91c1c"),
			SwitchOffTrack:   ui.RGBA(15, 23, 42, 0.11),
			SwitchHoverTrack: ui.RGBA(15, 23, 42, 0.15),
			SwitchOffBorder:  ui.RGBA(15, 23, 42, 0.10),
			SwitchOffThumb:   ui.RGB(255, 255, 255),
			HudSurfaceTop:    ui.RGB(255, 255, 255),
			HudBorder:        ui.RGBA(0, 0, 0, 0.075),
			HudShadow:        ui.RGBA(0, 0, 0, 0.09),
			HudShadowNear:    ui.RGBA(0, 0, 0, 0.06),
			HudErrorInk:      ui.Hex("#C73A35"),
			HudChipBg:        ui.RGBA(0, 0, 0, 0.055),
			HudChipHover:     ui.RGBA(0, 0, 0, 0.10),
			HudChipInk:       ui.RGBA(29, 29, 31, 0.84),
			HudCloseInk:      ui.RGBA(29, 29, 31, 0.44),
		}
	}

	// Windows 11 Fluent Design 2 (WinUI 3)
	if dark {
		return Palette{
			IsMac:            false,
			Dark:             true,
			FontFamily:       "Segoe UI Variable Text, Segoe UI, Microsoft YaHei UI",
			MonoFamily:       "Cascadia Mono, Consolas, monospace",
			ShellBg:          ui.Hex("#202020"),
			CardBg:           ui.RGBA(255, 255, 255, 0.052),
			CardBorder:       ui.RGBA(255, 255, 255, 0.068),
			Divider:          ui.RGBA(255, 255, 255, 0.062),
			ControlBg:        ui.RGBA(255, 255, 255, 0.058),
			ControlHover:     ui.RGBA(255, 255, 255, 0.088),
			ControlBorder:    ui.RGBA(255, 255, 255, 0.095),
			ControlBorderBot: ui.RGBA(255, 255, 255, 0.072),
			MenuBg:           ui.Hex("#2c2c2c"),
			MenuBorder:       ui.RGBA(255, 255, 255, 0.095),
			MenuShadow:       ui.RGBA(0, 0, 0, 0.48),
			MenuHover:        ui.RGBA(255, 255, 255, 0.082),
			MenuSelected:     ui.RGBA(255, 255, 255, 0.048),
			SubtleBg:         ui.RGBA(255, 255, 255, 0.046),
			SubtleHover:      ui.RGBA(255, 255, 255, 0.082),
			SegTrackBorder:   ui.RGBA(255, 255, 255, 0.06),
			ActiveSegBg:      ui.RGBA(255, 255, 255, 0.098),
			ActiveSegBorder:  ui.RGBA(255, 255, 255, 0.10),
			InkPrimary:       ui.RGBA(255, 255, 255, 0.93),
			InkSecondary:     ui.RGBA(255, 255, 255, 0.72),
			InkMuted:         ui.RGBA(255, 255, 255, 0.48),
			WinCloseInk:      ui.RGBA(255, 255, 255, 0.86),
			Accent:           ui.Hex("#93A6C4"),
			AccentTop:        ui.Hex("#93A6C4"),
			AccentHover:      ui.Hex("#A4B5D0"),
			AccentInk:        ui.Hex("#141920"),
			AccentSoft:       ui.RGBA(147, 166, 196, 0.16),
			AccentInkSoft:    ui.Hex("#B0C1DC"),
			AccentRing:       ui.RGBA(147, 166, 196, 0.36),
			StatusOk:         ui.Hex("#6ccb5f"),
			StatusOkBg:       ui.RGBA(108, 203, 95, 0.14),
			StatusWarn:       ui.Hex("#fce100"),
			StatusWarnBg:     ui.RGBA(252, 225, 0, 0.14),
			StatusWarnDot:    ui.Hex("#fbbf24"),
			StatusErr:        ui.Hex("#ff99a4"),
			SwitchOffTrack:   ui.Transparent,
			SwitchHoverTrack: ui.RGBA(255, 255, 255, 0.045),
			SwitchOffBorder:  ui.RGBA(255, 255, 255, 0.48),
			SwitchOffThumb:   ui.RGBA(255, 255, 255, 0.78),
			HudSurfaceTop:    ui.RGBA(34, 36, 42, 0.94),
			HudBorder:        ui.RGBA(255, 255, 255, 0.11),
			HudShadow:        ui.RGBA(0, 0, 0, 0.44),
			HudShadowNear:    ui.RGBA(0, 0, 0, 0.22),
			HudErrorInk:      ui.Hex("#F2837E"),
			HudChipBg:        ui.RGBA(255, 255, 255, 0.09),
			HudChipHover:     ui.RGBA(255, 255, 255, 0.16),
			HudChipInk:       ui.RGBA(255, 255, 255, 0.84),
			HudCloseInk:      ui.RGBA(255, 255, 255, 0.44),
		}
	}

	return Palette{
		IsMac:            false,
		Dark:             false,
		FontFamily:       "Segoe UI Variable Text, Segoe UI, Microsoft YaHei UI",
		MonoFamily:       "Cascadia Mono, Consolas, monospace",
		ShellBg:          ui.Hex("#F3F3F3"),
		CardBg:           ui.RGBA(255, 255, 255, 0.72),
		CardBorder:       ui.RGBA(0, 0, 0, 0.068),
		Divider:          ui.RGBA(0, 0, 0, 0.06),
		ControlBg:        ui.RGBA(255, 255, 255, 0.88),
		ControlHover:     ui.RGB(255, 255, 255),
		ControlBorder:    ui.RGBA(0, 0, 0, 0.09),
		ControlBorderBot: ui.RGBA(0, 0, 0, 0.16),
		MenuBg:           ui.Hex("#fcfcfc"),
		MenuBorder:       ui.RGBA(0, 0, 0, 0.095),
		MenuShadow:       ui.RGBA(0, 0, 0, 0.12),
		MenuHover:        ui.RGBA(0, 0, 0, 0.068),
		MenuSelected:     ui.RGBA(0, 0, 0, 0.042),
		SubtleBg:         ui.RGBA(0, 0, 0, 0.045),
		SubtleHover:      ui.RGBA(0, 0, 0, 0.072),
		SegTrackBorder:   ui.RGBA(0, 0, 0, 0.045),
		ActiveSegBg:      ui.RGB(255, 255, 255),
		ActiveSegBorder:  ui.RGBA(0, 0, 0, 0.075),
		InkPrimary:       ui.Hex("#1a1a1a"),
		InkSecondary:     ui.Hex("#5c5c5c"),
		InkMuted:         ui.Hex("#767676"),
		WinCloseInk:      ui.RGBA(26, 26, 26, 0.84),
		Accent:           ui.Hex("#516280"),
		AccentTop:        ui.Hex("#516280"),
		AccentHover:      ui.Hex("#45546E"),
		AccentInk:        ui.RGB(255, 255, 255),
		AccentSoft:       ui.RGBA(81, 98, 128, 0.12),
		AccentInkSoft:    ui.Hex("#495A77"),
		AccentRing:       ui.RGBA(81, 98, 128, 0.30),
		StatusOk:         ui.Hex("#0f7b0f"),
		StatusOkBg:       ui.RGBA(15, 123, 15, 0.10),
		StatusWarn:       ui.Hex("#9d5d00"),
		StatusWarnBg:     ui.RGBA(245, 158, 11, 0.16),
		StatusWarnDot:    ui.Hex("#d97706"),
		StatusErr:        ui.Hex("#c42b1c"),
		SwitchOffTrack:   ui.Transparent,
		SwitchHoverTrack: ui.RGBA(0, 0, 0, 0.035),
		SwitchOffBorder:  ui.RGBA(0, 0, 0, 0.48),
		SwitchOffThumb:   ui.RGBA(0, 0, 0, 0.62),
		HudSurfaceTop:    ui.RGBA(253, 253, 254, 0.96),
		HudBorder:        ui.RGBA(0, 0, 0, 0.085),
		HudShadow:        ui.RGBA(15, 23, 42, 0.12),
		HudShadowNear:    ui.RGBA(15, 23, 42, 0.05),
		HudErrorInk:      ui.Hex("#C73A35"),
		HudChipBg:        ui.RGBA(0, 0, 0, 0.052),
		HudChipHover:     ui.RGBA(0, 0, 0, 0.095),
		HudChipInk:       ui.RGBA(26, 26, 26, 0.78),
		HudCloseInk:      ui.RGBA(26, 26, 26, 0.42),
	}
}

func ApplyBaseTheme(c *ui.Context, pal Palette) {
	var base *ui.Theme
	if pal.Dark {
		base = ui.DarkTheme()
	} else {
		base = ui.LightTheme()
	}
	t := *base.WithAccent(pal.Accent)
	t.Font = pal.FontFamily
	t.FontSize = 13.5
	t.Text = pal.InkPrimary
	t.TextMuted = pal.InkMuted
	t.Border = pal.Divider
	t.Background = pal.ShellBg
	t.Surface = pal.CardBg
	t.SurfaceHover = pal.SubtleHover
	t.Danger = pal.StatusErr
	t.InactiveAccent = pal.Accent
	c.SetTheme(&t)
}
