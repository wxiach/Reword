//go:build windows

package osbridge

import (
	"context"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var (
	procCreateFontW     = gdi32.NewProc("CreateFontW")
	procSetTextColor    = gdi32.NewProc("SetTextColor")
	procSetBkMode       = gdi32.NewProc("SetBkMode")
	procTextOutW        = gdi32.NewProc("TextOutW")
	procFillRect        = user32.NewProc("FillRect")
	procCreateSolidBrsh = gdi32.NewProc("CreateSolidBrush")
)

func renderSyntheticChatBGRA(t *testing.T, width, height int, rows []struct {
	x, y int
	text string
}) []byte {
	t.Helper()
	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		t.Fatal("GetDC(0) failed")
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		t.Fatal("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(memDC)

	var bmi bitmapInfo
	bmi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bmi.BmiHeader))
	bmi.BmiHeader.BiWidth = int32(width)
	bmi.BmiHeader.BiHeight = -int32(height)
	bmi.BmiHeader.BiPlanes = 1
	bmi.BmiHeader.BiBitCount = 32
	bmi.BmiHeader.BiCompression = biRGB

	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bmi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hBmp == 0 || bits == nil {
		t.Fatal("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(hBmp)

	oldBmp, _, _ := procSelectObject.Call(memDC, hBmp)
	defer procSelectObject.Call(memDC, oldBmp)

	whiteBrush, _, _ := procCreateSolidBrsh.Call(0x00FFFFFF)
	defer procDeleteObject.Call(whiteBrush)
	full := winRect{Left: 0, Top: 0, Right: int32(width), Bottom: int32(height)}
	procFillRect.Call(memDC, uintptr(unsafe.Pointer(&full)), whiteBrush)

	face, _ := syscall.UTF16PtrFromString("Microsoft YaHei")
	hFont, _, _ := procCreateFontW.Call(
		uintptr(uint32(0xFFFFFFE2)), // -30px crisp font
		0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(face)),
	)
	if hFont != 0 {
		oldFont, _, _ := procSelectObject.Call(memDC, hFont)
		defer func() {
			procSelectObject.Call(memDC, oldFont)
			procDeleteObject.Call(hFont)
		}()
	}

	procSetBkMode.Call(memDC, 1) // TRANSPARENT
	procSetTextColor.Call(memDC, 0x00111111)

	for _, row := range rows {
		u16, _ := syscall.UTF16FromString(row.text)
		procTextOutW.Call(memDC, uintptr(row.x), uintptr(row.y), uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1))
	}

	out := make([]byte, width*height*4)
	copy(out, unsafe.Slice((*byte)(bits), len(out)))
	return out
}

func TestWinRTOCRRecognizesChineseChatLinesAndPositions(t *testing.T) {
	pixels := renderSyntheticChatBGRA(t, 900, 420, []struct {
		x, y int
		text string
	}{
		{40, 40, "星瀚打印模板页脚对齐问题什么时候能更新？"},
		{480, 150, "我这边刚调好"},
		{40, 260, "客商主数据申请单卡在财务那边了"},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	start := time.Now()
	lines, err := recognizeWinBGRA(ctx, pixels, 900, 420)
	elapsed := time.Since(start)
	if err != nil {
		t.Skipf("Windows WinRT OCR unavailable on this machine: %v", err)
	}
	if len(lines) < 3 {
		t.Fatalf("expected >=3 OCR lines, got %d: %+v", len(lines), lines)
	}
	formatted := FormatOCRContext(lines, true, "", DefaultContextMaxRunes)
	t.Logf("WinRT native COM OCR elapsed=%v\n%s", elapsed, formatted)

	if !strings.Contains(formatted, "[对方]") || !strings.Contains(formatted, "[我]") {
		t.Fatalf("expected speaker tags from bounding boxes, got:\n%s", formatted)
	}
	if !strings.Contains(formatted, "星瀚") || !strings.Contains(formatted, "财务") {
		t.Fatalf("expected Chinese keywords recognized, got:\n%s", formatted)
	}
}
