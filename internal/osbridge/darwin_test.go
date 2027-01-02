//go:build darwin

package osbridge

import (
	"testing"

	"reword/internal/doubletap"
)

func TestDarwinKeyEventFromCGDoubleTap(t *testing.T) {
	cases := []struct {
		name    string
		target  doubletap.Key
		keyCode int64
		mask    uint64
	}{
		{"left-ctrl", doubletap.KeyCtrl, kVKControl, kCGEventFlagMaskControl},
		{"right-ctrl", doubletap.KeyCtrl, kVKRightControl, kCGEventFlagMaskControl},
		{"left-option", doubletap.KeyAlt, kVKOption, kCGEventFlagMaskAlternate},
		{"right-option", doubletap.KeyAlt, kVKRightOption, kCGEventFlagMaskAlternate},
		{"left-shift", doubletap.KeyShift, kVKShift, kCGEventFlagMaskShift},
		{"right-shift", doubletap.KeyShift, kVKRightShift, kCGEventFlagMaskShift},
		{"left-cmd", doubletap.KeyMeta, kVKCommand, kCGEventFlagMaskCommand},
		{"right-cmd", doubletap.KeyMeta, kVKRightCommand, kCGEventFlagMaskCommand},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			det := doubletap.NewDetector(tc.target, doubletap.DefaultTiming)

			steps := []struct {
				evType  uint32
				keyCode int64
				flags   uint64
				nowMs   int64
				want    bool
			}{
				{kCGEventFlagsChanged, tc.keyCode, tc.mask, 100, false},
				{kCGEventFlagsChanged, tc.keyCode, 0, 180, false},
				{kCGEventFlagsChanged, tc.keyCode, tc.mask, 280, false},
				{kCGEventFlagsChanged, tc.keyCode, 0, 350, true},
			}
			for i, s := range steps {
				ev, ok := darwinKeyEventFromCG(s.evType, s.keyCode, s.flags, s.nowMs, false)
				if !ok {
					t.Fatalf("step %d: expected ok", i)
				}
				if got := det.OnKeyEvent(ev); got != s.want {
					t.Fatalf("step %d: OnKeyEvent(%+v) = %v, want %v", i, ev, got, s.want)
				}
			}
		})
	}
}

func TestDarwinKeyEventFromCGRejectsCombosAndInjected(t *testing.T) {
	t.Run("ctrl-c-does-not-trigger", func(t *testing.T) {
		det := doubletap.NewDetector(doubletap.KeyCtrl, doubletap.DefaultTiming)
		seq := []struct {
			evType  uint32
			keyCode int64
			flags   uint64
			nowMs   int64
		}{
			{kCGEventFlagsChanged, kVKControl, kCGEventFlagMaskControl, 100},
			{kCGEventKeyDown, int64(kVKANSIC), kCGEventFlagMaskControl, 120},
			{kCGEventFlagsChanged, kVKControl, 0, 160},
			{kCGEventFlagsChanged, kVKControl, kCGEventFlagMaskControl, 220},
			{kCGEventFlagsChanged, kVKControl, 0, 270},
		}
		for i, s := range seq {
			ev, _ := darwinKeyEventFromCG(s.evType, s.keyCode, s.flags, s.nowMs, false)
			if det.OnKeyEvent(ev) {
				t.Fatalf("step %d: Ctrl+C followed by single tap must not trigger", i)
			}
		}
	})

	t.Run("other-modifier-held-does-not-trigger", func(t *testing.T) {
		det := doubletap.NewDetector(doubletap.KeyCtrl, doubletap.DefaultTiming)
		seq := []struct {
			keyCode int64
			flags   uint64
			nowMs   int64
		}{
			{kVKShift, kCGEventFlagMaskShift, 100},
			{kVKControl, kCGEventFlagMaskShift | kCGEventFlagMaskControl, 130},
			{kVKControl, kCGEventFlagMaskShift, 170},
			{kVKControl, kCGEventFlagMaskShift | kCGEventFlagMaskControl, 220},
			{kVKControl, kCGEventFlagMaskShift, 260},
		}
		for i, s := range seq {
			ev, _ := darwinKeyEventFromCG(kCGEventFlagsChanged, s.keyCode, s.flags, s.nowMs, false)
			if det.OnKeyEvent(ev) {
				t.Fatalf("step %d: Shift+double-Ctrl must not trigger", i)
			}
		}
	})

	t.Run("injected-events-ignored", func(t *testing.T) {
		det := doubletap.NewDetector(doubletap.KeyMeta, doubletap.DefaultTiming)
		seq := []struct {
			flags uint64
			nowMs int64
		}{
			{kCGEventFlagMaskCommand, 100},
			{0, 150},
			{kCGEventFlagMaskCommand, 200},
			{0, 250},
		}
		for i, s := range seq {
			ev, _ := darwinKeyEventFromCG(kCGEventFlagsChanged, kVKCommand, s.flags, s.nowMs, true)
			if det.OnKeyEvent(ev) {
				t.Fatalf("step %d: injected events must not trigger", i)
			}
		}
	})
}

func TestDarwinNativeReadHelpers(t *testing.T) {
	if err := loadDarwinNative(); err != nil {
		t.Fatalf("loadDarwinNative failed: %v", err)
	}
	if count := getPasteboardChangeCount(); count < 0 {
		t.Fatalf("unexpected negative pasteboard changeCount: %d", count)
	}
	front, err := getFrontmostApp()
	if err != nil {
		t.Fatalf("getFrontmostApp failed: %v", err)
	}
	if front.PID <= 0 {
		t.Fatalf("expected positive frontmost PID, got %+v", front)
	}
}
