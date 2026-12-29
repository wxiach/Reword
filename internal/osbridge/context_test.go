package osbridge

import (
	"strings"
	"testing"
)

func TestIsSensitiveContextTarget(t *testing.T) {
	sensitive := []*TargetWindow{
		nil,
		{ProcessName: "1Password.exe", WindowTitle: "1Password"},
		{ProcessName: "Bitwarden", BundleID: "com.bitwarden.desktop"},
		{ProcessName: "WindowsTerminal.exe", WindowTitle: "PowerShell"},
		{ProcessName: "iTerm2", BundleID: "com.googlecode.iterm2"},
		{ProcessName: "msedge.exe", WindowTitle: "GitHub - InPrivate - Microsoft Edge"},
		{ProcessName: "chrome.exe", WindowTitle: "登录 - 无痕模式"},
	}
	for _, tc := range sensitive {
		if !IsSensitiveContextTarget(tc) {
			t.Fatalf("expected sensitive target skipped: %+v", tc)
		}
	}

	allowed := []*TargetWindow{
		{ProcessName: "Weixin.exe", WindowTitle: "微信"},
		{ProcessName: "msedge.exe", WindowTitle: "金蝶云·星瀚 - 客商审批"},
		{ProcessName: "Feishu.exe", WindowTitle: "飞书"},
	}
	for _, tc := range allowed {
		if IsSensitiveContextTarget(tc) {
			t.Fatalf("expected normal target allowed: %+v", tc)
		}
	}
}

func TestComputeContextCrop(t *testing.T) {
	// Wide IM window crops left contact list (~29%) and bottom input area (~14%).
	imWide := ComputeContextCrop(1000, 700, true, 0)
	if imWide.X < 270 || imWide.X > 310 {
		t.Fatalf("expected wide IM left crop around 290, got %+v", imWide)
	}
	if imWide.Y+imWide.H > 610 {
		t.Fatalf("expected wide IM bottom crop above input area, got %+v", imWide)
	}

	// Narrow popout IM window keeps full width (no left contact list).
	imPopout := ComputeContextCrop(480, 620, true, 0)
	if imPopout.X > 20 {
		t.Fatalf("expected narrow popout IM window not to crop 32%% left, got %+v", imPopout)
	}

	// General browser window respects focusY and caps capture height.
	gen := ComputeContextCrop(1440, 900, false, 760)
	if gen.Y+gen.H > 750 {
		t.Fatalf("expected general window crop to stop above focusY=760, got %+v", gen)
	}
	if gen.W < 1200 {
		t.Fatalf("expected general window to preserve main width, got %+v", gen)
	}
}

func TestFormatOCRContextCleaningAttributionAndTruncation(t *testing.T) {
	lines := []OCRLine{
		{Text: "星 瀚 打 印 模 板 页 脚 啥 时 候 更 新 ？", Left: 0.08, Top: 0.15, Width: 0.55, Height: 0.05},
		{Text: "我 刚 调 好 了", Left: 0.58, Top: 0.30, Width: 0.32, Height: 0.05},
		{Text: "那 个 KS-20261229-0042 客 商 申 请 单 卡 在 财 务", Left: 0.08, Top: 0.48, Width: 0.65, Height: 0.05},
		{Text: "xinghan 那 边 刚 调 好", Left: 0.05, Top: 0.90, Width: 0.40, Height: 0.05}, // overlaps user draft
	}
	got := FormatOCRContext(lines, true, "xinghan那边刚调好", 700)
	if strings.Contains(got, "xinghan") {
		t.Fatalf("expected trailing draft duplicate removed, got:\n%s", got)
	}
	if !strings.Contains(got, "[对方] 星瀚打印模板页脚啥时候更新？") {
		t.Fatalf("expected CJK spacing cleaned and [对方] tagged, got:\n%s", got)
	}
	if !strings.Contains(got, "[我] 我刚调好了") {
		t.Fatalf("expected right-aligned bubble tagged [我], got:\n%s", got)
	}
	if !strings.Contains(got, "KS-20261229-0042") {
		t.Fatalf("expected ASCII/code token preserved, got:\n%s", got)
	}

	// Truncation keeps the newest (bottom) lines within maxRunes.
	short := FormatOCRContext(lines[:3], true, "", 35)
	if len([]rune(short)) > 35 {
		t.Fatalf("expected <=35 runes, got %d (%q)", len([]rune(short)), short)
	}
	if !strings.Contains(short, "KS-20261229-0042") {
		t.Fatalf("expected newest bottom line retained on truncation, got %q", short)
	}
}
