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
	if k, ok := Parse("double:rctrl"); !ok || k != KeyRCtrl {
		t.Fatalf("expected double:rctrl -> KeyRCtrl, got %q %v", k, ok)
	}
	if k, ok := ParseHold("hold:rctrl"); !ok || k != KeyRCtrl {
		t.Fatalf("expected hold:rctrl -> KeyRCtrl, got %q %v", k, ok)
	}
	if k, ok := ParseHold("hold:f2"); !ok || k != KeyF2 {
		t.Fatalf("expected hold:f2 -> KeyF2, got %q %v", k, ok)
	}
	if _, ok := ParseHold("double:rctrl"); ok {
		t.Fatal("double:rctrl must not parse as hold")
	}
	if MakeHold(KeyRAlt) != "hold:ralt" {
		t.Fatal("MakeHold mismatch")
	}
	if NormalizeGeneric(KeyLCtrl) != KeyCtrl || NormalizeGeneric(KeyRCtrl) != KeyCtrl {
		t.Fatal("NormalizeGeneric ctrl mismatch")
	}
	if NormalizeGeneric(KeyLAlt) != KeyAlt || NormalizeGeneric(KeyRAlt) != KeyAlt {
		t.Fatal("NormalizeGeneric alt mismatch")
	}
	if NormalizeGeneric(KeyLShift) != KeyShift || NormalizeGeneric(KeyRShift) != KeyShift {
		t.Fatal("NormalizeGeneric shift mismatch")
	}
	if NormalizeGeneric(KeyLMeta) != KeyMeta || NormalizeGeneric(KeyRMeta) != KeyMeta {
		t.Fatal("NormalizeGeneric meta mismatch")
	}
	if NormalizeGeneric(KeyF2) != KeyF2 {
		t.Fatal("NormalizeGeneric F2 must remain F2")
	}
}

func TestSideSpecificDoubleTapAndGenericBackwardCompat(t *testing.T) {
	// Generic KeyCtrl matches both Left and Right Ctrl.
	gen := NewDetector(KeyCtrl, DefaultTiming)
	gen.OnKeyEvent(Event{Key: KeyLCtrl, Type: EventDown, NowMs: 100})
	gen.OnKeyEvent(Event{Key: KeyLCtrl, Type: EventUp, NowMs: 150})
	gen.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 220})
	if !gen.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 260}) {
		t.Fatal("generic KeyCtrl should match left/right ctrl")
	}

	// Side-specific KeyRCtrl ignores KeyLCtrl completely.
	rightOnly := NewDetector(KeyRCtrl, DefaultTiming)
	rightOnly.OnKeyEvent(Event{Key: KeyLCtrl, Type: EventDown, NowMs: 100})
	rightOnly.OnKeyEvent(Event{Key: KeyLCtrl, Type: EventUp, NowMs: 140})
	rightOnly.OnKeyEvent(Event{Key: KeyLCtrl, Type: EventDown, NowMs: 200})
	if rightOnly.OnKeyEvent(Event{Key: KeyLCtrl, Type: EventUp, NowMs: 240}) {
		t.Fatal("side-specific KeyRCtrl must not trigger on KeyLCtrl")
	}
	rightOnly.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 400})
	rightOnly.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 450})
	rightOnly.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 520})
	if !rightOnly.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 570}) {
		t.Fatal("side-specific KeyRCtrl should trigger on double Right Ctrl")
	}
}

func TestHoldDetectorCoexistenceAndEdgeCases(t *testing.T) {
	dt := NewDetector(KeyRCtrl, DefaultTiming)
	hd := NewHoldDetector(KeyRCtrl, DefaultHoldDelayMs)

	// 1. Double-tap Right Ctrl triggers polish ONLY, never hold.
	if act, _ := hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 100}); act != HoldActionArm {
		t.Fatalf("expected HoldActionArm, got %v", act)
	}
	dt.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 100})
	if act, _ := hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 160}); act != HoldActionDisarm {
		t.Fatalf("quick release must disarm hold, got %v", act)
	}
	dt.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 160})
	act, armID := hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 240})
	if act != HoldActionArm {
		t.Fatalf("expected second tap arm, got %v", act)
	}
	dt.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 240})
	if act, _ := hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 290}); act != HoldActionDisarm {
		t.Fatalf("second quick release must disarm hold, got %v", act)
	}
	if !dt.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 290}) {
		t.Fatal("double-tap should trigger polish")
	}
	// Stale arm timer firing later must be ignored.
	if hd.OnArmFired(armID) != HoldActionNone {
		t.Fatal("stale armID must not start hold")
	}

	// 2. Clean hold >= 290ms triggers hold start and release triggers hold end, never double-tap.
	act, armID = hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 1000})
	dt.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 1000})
	if act != HoldActionArm {
		t.Fatalf("expected arm, got %v", act)
	}
	// Key repeat while holding must not re-arm.
	if repAct, _ := hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 1150}); repAct != HoldActionNone {
		t.Fatalf("key repeat must be HoldActionNone, got %v", repAct)
	}
	if hd.OnArmFired(armID) != HoldActionStart {
		t.Fatal("arm timer should start hold")
	}
	if !hd.IsHolding() {
		t.Fatal("expected IsHolding=true")
	}
	if endAct, _ := hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 2000}); endAct != HoldActionEnd {
		t.Fatalf("release during hold must emit HoldActionEnd, got %v", endAct)
	}
	if dt.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 2000}) {
		t.Fatal("long hold must never trigger double-tap")
	}

	// 3. Right Ctrl + C combo disarms hold cleanly.
	_, armID = hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 3000})
	if disAct, _ := hd.OnKeyEvent(Event{Key: KeyOther, Type: EventDown, NowMs: 3050}); disAct != HoldActionDisarm {
		t.Fatalf("combo key during pending arm must disarm, got %v", disAct)
	}
	if hd.OnArmFired(armID) != HoldActionNone {
		t.Fatal("disarmed combo must not start hold")
	}
	hd.OnKeyEvent(Event{Key: KeyOther, Type: EventUp, NowMs: 3090})
	hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 3120})

	// 4. Esc during active hold cancels recording cleanly.
	_, armID = hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventDown, NowMs: 4000})
	if hd.OnArmFired(armID) != HoldActionStart {
		t.Fatal("expected start before esc cancel")
	}
	if cAct, _ := hd.OnKeyEvent(Event{Key: KeyEsc, Type: EventDown, NowMs: 4500}); cAct != HoldActionCancel {
		t.Fatalf("Esc during hold must cancel, got %v", cAct)
	}
	if upAct, _ := hd.OnKeyEvent(Event{Key: KeyRCtrl, Type: EventUp, NowMs: 4600}); upAct != HoldActionNone {
		t.Fatalf("release after Esc cancel must be HoldActionNone, got %v", upAct)
	}
}
