package doubletap

import "testing"

func TestDoubleTapCleanTrigger(t *testing.T) {
	d := NewDetector(KeyCtrl, DefaultTiming)
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 100}) {
		t.Fatal("first down must not trigger")
	}
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 160}) {
		t.Fatal("first up must not trigger")
	}
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 260}) {
		t.Fatal("second down must not trigger")
	}
	if !d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 320}) {
		t.Fatal("second clean tap must trigger")
	}
	// Cooldown prevents immediate 3rd tap trigger.
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 400})
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 440}) {
		t.Fatal("cooldown violated")
	}
	// After cooldown elapses, a fresh double-tap triggers again.
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 900})
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 950}) {
		t.Fatal("first tap after cooldown must not trigger")
	}
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 1020})
	if !d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 1080}) {
		t.Fatal("second tap after cooldown must trigger")
	}
}

func TestDoubleTapZeroMonotonicStart(t *testing.T) {
	d := NewDetector(KeyAlt, DefaultTiming)
	// First tap completes at monotonic NowMs == 0 (right after boot/start).
	d.OnKeyEvent(Event{Key: KeyAlt, Type: EventDown, NowMs: 0})
	if d.OnKeyEvent(Event{Key: KeyAlt, Type: EventUp, NowMs: 0}) {
		t.Fatal("first tap at t=0 must not trigger")
	}
	d.OnKeyEvent(Event{Key: KeyAlt, Type: EventDown, NowMs: 100})
	if !d.OnKeyEvent(Event{Key: KeyAlt, Type: EventUp, NowMs: 150}) {
		t.Fatal("second tap after t=0 tap must trigger")
	}
}

func TestDoubleTapTimingLimitsAndNegativeClockResilience(t *testing.T) {
	d := NewDetector(KeyCtrl, DefaultTiming)

	// Hold longer than MaxHoldMs (280ms) must not count as tap 1.
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 100})
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 450})
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 500})
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 550}) {
		t.Fatal("long hold followed by quick tap must not trigger")
	}

	// Gap longer than MaxGapMs (380ms) resets to tap 1.
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 1050})
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 1100}) {
		t.Fatal("tap after expired gap must not trigger")
	}

	// Backward timestamp (e.g. non-monotonic caller) must never false-trigger.
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 900})
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 950}) {
		t.Fatal("backward gap must not trigger")
	}
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 1000})
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 900}) {
		t.Fatal("negative hold duration must not trigger")
	}
}

func TestDoubleTapResetAndKeyRepeat(t *testing.T) {
	d := NewDetector(KeyShift, DefaultTiming)
	d.OnKeyEvent(Event{Key: KeyShift, Type: EventDown, NowMs: 100})
	// Repeated OS EventDown while holding must be ignored (does not reset downAt).
	d.OnKeyEvent(Event{Key: KeyShift, Type: EventDown, NowMs: 350})
	d.OnKeyEvent(Event{Key: KeyShift, Type: EventUp, NowMs: 420}) // hold = 320ms > 280ms
	d.OnKeyEvent(Event{Key: KeyShift, Type: EventDown, NowMs: 460})
	if d.OnKeyEvent(Event{Key: KeyShift, Type: EventUp, NowMs: 500}) {
		t.Fatal("key repeat must not disguise a long hold as a short tap")
	}

	// Reset clears pending tap 1.
	d.Reset()
	d.OnKeyEvent(Event{Key: KeyShift, Type: EventDown, NowMs: 550})
	if d.OnKeyEvent(Event{Key: KeyShift, Type: EventUp, NowMs: 590}) {
		t.Fatal("tap right after Reset must only count as tap 1")
	}
}

func TestDoubleTapIgnoresCtrlCAndInjected(t *testing.T) {
	d := NewDetector(KeyCtrl, DefaultTiming)
	// Ctrl+C must not count as tap 1.
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 100})
	d.OnKeyEvent(Event{Key: KeyOther, Type: EventDown, NowMs: 120})
	d.OnKeyEvent(Event{Key: KeyOther, Type: EventUp, NowMs: 140})
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 160})

	// Follow-up single Ctrl tap should only become tap 1, not trigger.
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 220})
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 260}) {
		t.Fatal("Ctrl+C followed by single Ctrl must not trigger")
	}

	// Synthetic SendInput keys must be completely ignored.
	d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventDown, NowMs: 300, Injected: true})
	if d.OnKeyEvent(Event{Key: KeyCtrl, Type: EventUp, NowMs: 330, Injected: true}) {
		t.Fatal("injected events must be ignored")
	}
}

func TestParseMake(t *testing.T) {
	if k, ok := Parse("double:ctrl"); !ok || k != KeyCtrl {
		t.Fatalf("unexpected parse: %q %v", k, ok)
	}
	if k, ok := Parse("  DOUBLE:META "); !ok || k != KeyMeta {
		t.Fatalf("unexpected case-insensitive parse: %q %v", k, ok)
	}
	if _, ok := Parse("Alt+Q"); ok {
		t.Fatal("Alt+Q is not double-tap")
	}
	if _, ok := Parse("double:space"); ok {
		t.Fatal("double:space is invalid")
	}
	if Make(KeyAlt) != "double:alt" {
		t.Fatal("Make mismatch")
	}
}
