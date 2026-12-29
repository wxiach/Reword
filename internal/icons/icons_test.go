package icons

import (
	"bytes"
	"image/color"
	"image/png"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"

	"hone/internal/providers"
)

func TestAllSVGsSupportedByMyGo(t *testing.T) {
	all := map[string]*ui.SVG{
		"RewordLogo":         RewordLogo,
		"RewordTrayTemplate": RewordTrayTemplate,
		"ProviderDeepSeek":   ProviderDeepSeek,
		"ProviderOpenAI":     ProviderOpenAI,
		"ProviderQwen":       ProviderQwen,
		"ProviderOpenRouter": ProviderOpenRouter,
		"ProviderOllama":     ProviderOllama,
		"Monitor":            Monitor,
		"Sun":                Sun,
		"Moon":               Moon,
		"ChevronDown":        ChevronDown,
		"ChevronsUpDn":       ChevronsUpDn,
		"ChevronRight":       ChevronRight,
		"ChevronLeft":        ChevronLeft,
		"WinClose":           WinClose,
		"Close":              Close,
		"HudClose":           HudClose,
		"Eye":                Eye,
		"EyeOff":             EyeOff,
		"Check":              Check,
		"CheckSm":            CheckSm,
		"CheckCirc":          CheckCirc,
		"Undo":               Undo,
		"Refresh":            Refresh,
		"HudDone":            HudDone,
		"HudUndo":            HudUndo,
		"HudInfo":            HudInfo,
		"HudError":           HudError,
	}
	for name, s := range all {
		if s == nil {
			t.Fatalf("icon %s is nil", name)
		}
		if unsup := s.Unsupported(); len(unsup) > 0 {
			t.Fatalf("icon %s has unsupported SVG features: %v", name, unsup)
		}
	}
}

func TestProviderIconsCatalog(t *testing.T) {
	seen := make(map[*ui.SVG]providers.ProviderID, len(providers.All))
	for _, spec := range providers.All {
		svg := Provider(spec.ID)
		if svg == nil {
			t.Fatalf("Provider(%q) returned nil", spec.ID)
		}
		if unsup := svg.Unsupported(); len(unsup) > 0 {
			t.Fatalf("Provider(%q) has unsupported SVG features: %v", spec.ID, unsup)
		}
		if prev, dup := seen[svg]; dup {
			t.Fatalf("Provider(%q) shares SVG instance with %q", spec.ID, prev)
		}
		seen[svg] = spec.ID
	}

	if Provider("unknown") != ProviderDeepSeek {
		t.Fatal("Provider(unknown) should fall back to ProviderDeepSeek")
	}

	for _, id := range []providers.ProviderID{providers.ProviderDeepSeek, providers.ProviderQwen, providers.ProviderOpenRouter} {
		light, okL := ProviderAccent(id, false)
		dark, okD := ProviderAccent(id, true)
		if !okL || !okD {
			t.Fatalf("ProviderAccent(%q) expected brand color for light & dark, got okL=%v okD=%v", id, okL, okD)
		}
		if light == dark {
			t.Fatalf("ProviderAccent(%q) should adapt between light and dark themes, both=%+v", id, light)
		}
	}
	for _, id := range []providers.ProviderID{providers.ProviderOpenAI, providers.ProviderOllama} {
		if _, ok := ProviderAccent(id, false); ok {
			t.Fatalf("ProviderAccent(%q, false) expected monochrome fallback (ok=false)", id)
		}
		if _, ok := ProviderAccent(id, true); ok {
			t.Fatalf("ProviderAccent(%q, true) expected monochrome fallback (ok=false)", id)
		}
	}
}

func TestEmbeddedTrayWindowsPNG(t *testing.T) {
	raw := TrayIconWindowsPNG()
	if len(raw) == 0 {
		t.Fatal("TrayIconWindowsPNG is empty")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode TrayIconWindowsPNG failed: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("TrayIconWindowsPNG bounds = %dx%d, want 64x64", b.Dx(), b.Dy())
	}

	// Verify rounded-square alpha mask: outer corners transparent, center opaque, smooth AA edges present.
	corner := color.NRGBAModel.Convert(img.At(b.Min.X, b.Min.Y)).(color.NRGBA)
	if corner.A != 0 {
		t.Fatalf("expected transparent rounded corner at (0,0), got alpha=%d", corner.A)
	}
	center := color.NRGBAModel.Convert(img.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)).(color.NRGBA)
	if center.A != 255 {
		t.Fatalf("expected opaque center pixel, got alpha=%d", center.A)
	}
	var transparent, opaque, partial int
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA).A
			switch a {
			case 0:
				transparent++
			case 255:
				opaque++
			default:
				partial++
			}
		}
	}
	if transparent == 0 || opaque == 0 || partial == 0 {
		t.Fatalf("expected valid anti-aliased transparency (transparent=%d opaque=%d partial=%d)", transparent, opaque, partial)
	}
}

func TestEmbeddedTrayDarwinTemplatePNG(t *testing.T) {
	raw := TrayIconDarwinTemplatePNG()
	if len(raw) == 0 {
		t.Fatal("TrayIconDarwinTemplatePNG is empty")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode TrayIconDarwinTemplatePNG failed: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 36 || b.Dy() != 36 {
		t.Fatalf("TrayIconDarwinTemplatePNG bounds = %dx%d, want 36x36", b.Dx(), b.Dy())
	}

	var transparent, nonTransparent, antiAliased int
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A == 0 {
				transparent++
				continue
			}
			nonTransparent++
			if c.A < 255 {
				antiAliased++
			}
			if c.R != 0 || c.G != 0 || c.B != 0 {
				t.Fatalf("macOS template pixel (%d,%d) must be pure black RGB(0,0,0), got RGBA(%d,%d,%d,%d)", x, y, c.R, c.G, c.B, c.A)
			}
		}
	}
	if transparent == 0 || nonTransparent == 0 || antiAliased == 0 {
		t.Fatalf("expected non-empty anti-aliased silhouette (transparent=%d nonTransparent=%d aa=%d)", transparent, nonTransparent, antiAliased)
	}
}

func TestTrayIconPNGMatchesOS(t *testing.T) {
	got := TrayIconPNG()
	want := TrayIconWindowsPNG()
	if runtime.GOOS == "darwin" {
		want = TrayIconDarwinTemplatePNG()
	}
	if !bytes.Equal(got, want) {
		t.Fatal("TrayIconPNG does not match expected platform PNG")
	}
}

func TestEmbeddedAboutIconPNG(t *testing.T) {
	raw := AboutIconPNG()
	if len(raw) == 0 {
		t.Fatal("AboutIconPNG is empty")
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode AboutIconPNG failed: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != 160 || b.Dy() != 160 {
		t.Fatalf("AboutIconPNG bounds = %dx%d, want 160x160", b.Dx(), b.Dy())
	}
	corner := color.NRGBAModel.Convert(img.At(b.Min.X, b.Min.Y)).(color.NRGBA)
	if corner.A != 255 {
		t.Fatalf("expected full-bleed opaque corner, got alpha=%d", corner.A)
	}
	if AboutIconBitmap() == nil {
		t.Fatal("AboutIconBitmap returned nil")
	}
}
