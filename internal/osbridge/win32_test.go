//go:build windows

package osbridge

import (
	"testing"
	"time"
	"unsafe"

	"reword/internal/doubletap"
)

func TestWinStructSizes(t *testing.T) {
	// On 64-bit Windows (amd64/arm64), sizeof(INPUT) must be exactly 40 bytes.
	if got := unsafe.Sizeof(winInput{}); got != 40 {
		t.Fatalf("expected sizeof(winInput) == 40, got %d", got)
	}
	// sizeof(MONITORINFO) must be exactly 40 bytes.
	if got := unsafe.Sizeof(winMonitorInfo{}); got != 40 {
		t.Fatalf("expected sizeof(winMonitorInfo) == 40, got %d", got)
	}
}

func TestPhysicalPointToDIPMixedDPI(t *testing.T) {
	// Primary 4K @ 200% (192 DPI): [0..3840, 0..2160] -> DIP [0..1920, 0..1080]
	// Secondary 1080p @ 100% (96 DPI) to the right: [3840..5760, 0..1080] -> DIP [3840..5760, 0..1080]
	mixed := []displayMetrics{
		{Handle: 1, Bounds: winRect{0, 0, 3840, 2160}, DPI: 192},
		{Handle: 2, Bounds: winRect{3840, 0, 5760, 1080}, DPI: 96},
	}

	// Right side of primary 4K monitor (px=3200, py=1800) must stay inside Monitor 1 DIPs [0..1920, 0..1080],
	// NOT spill over toward Monitor 2 at DIP X=3840!
	dx, dy := physicalPointToDIP(3200, 1800, mixed, 96)
	if dx != 1600 || dy != 900 {
		t.Fatalf("mixed primary 200%% point got (%d,%d), want (1600,900)", dx, dy)
	}

	// Center of secondary 100% monitor (px=4800, py=500) -> DIP (4800, 500).
	dx2, dy2 := physicalPointToDIP(4800, 500, mixed, 96)
	if dx2 != 4800 || dy2 != 500 {
		t.Fatalf("mixed secondary 100%% point got (%d,%d), want (4800,500)", dx2, dy2)
	}

	// Single 150% monitor (144 DPI): 2560x1440 -> px (1920, 1080) -> DIP (1280, 720).
	single150 := []displayMetrics{
		{Handle: 10, Bounds: winRect{0, 0, 2560, 1440}, DPI: 144},
	}
	sx, sy := physicalPointToDIP(1920, 1080, single150, 144)
	if sx != 1280 || sy != 720 {
		t.Fatalf("single 150%% point got (%d,%d), want (1280,720)", sx, sy)
	}

	// Negative-X left monitor @ 100% + Primary @ 150%.
	negLeft := []displayMetrics{
		{Handle: 20, Bounds: winRect{-1920, 0, 0, 1080}, DPI: 96},
		{Handle: 21, Bounds: winRect{0, 0, 2560, 1440}, DPI: 144},
	}
	nx, ny := physicalPointToDIP(-960, 500, negLeft, 96)
	if nx != -960 || ny != 500 {
		t.Fatalf("negative-X monitor point got (%d,%d), want (-960,500)", nx, ny)
	}
}

func TestDoubleTapWatcherRepeatedSwitchNoDeadlock(t *testing.T) {
	b := New()
	defer b.Dispose()

	start := time.Now()
	seq := []doubletap.Key{
		doubletap.KeyCtrl,
		"",
		doubletap.KeyAlt,
		doubletap.KeyCtrl,
		"",
		doubletap.KeyShift,
		"",
	}
	for i, k := range seq {
		if err := b.SetDoubleTapWatcher(k, func() {}); err != nil {
			t.Fatalf("step %d (%q) failed: %v", i, k, err)
		}
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("SetDoubleTapWatcher switching took too long (possible deadlock): %v", elapsed)
	}

	if err := b.SetHoldKeyWatcher(doubletap.KeyRCtrl, HoldCallbacks{}); err != nil {
		t.Fatalf("SetHoldKeyWatcher(KeyRCtrl) failed: %v", err)
	}
	if err := b.SetDoubleTapWatcher(doubletap.KeyRCtrl, func() {}); err != nil {
		t.Fatalf("SetDoubleTapWatcher(KeyRCtrl) alongside hold failed: %v", err)
	}
	if err := b.SetHoldKeyWatcher("", HoldCallbacks{}); err != nil {
		t.Fatalf("clearing hold watcher failed: %v", err)
	}
	if err := b.SetDoubleTapWatcher("", nil); err != nil {
		t.Fatalf("clearing double-tap watcher failed: %v", err)
	}
}

func TestWinVKMappingSideSpecificAndFunctionKeys(t *testing.T) {
	if got := vkToDoubleTapKey(vkLControl); got != doubletap.KeyLCtrl {
		t.Fatalf("vkLControl -> %q, want lctrl", got)
	}
	if got := vkToDoubleTapKey(vkRControl); got != doubletap.KeyRCtrl {
		t.Fatalf("vkRControl -> %q, want rctrl", got)
	}
	if got := vkToDoubleTapKey(vkRMenu); got != doubletap.KeyRAlt {
		t.Fatalf("vkRMenu -> %q, want ralt", got)
	}
	if got := vkToDoubleTapKey(vkEscape); got != doubletap.KeyEsc {
		t.Fatalf("vkEscape -> %q, want esc", got)
	}
	if got := vkToDoubleTapKey(vkF1 + 1); got != doubletap.KeyF2 {
		t.Fatalf("vkF2 -> %q, want f2", got)
	}
}
