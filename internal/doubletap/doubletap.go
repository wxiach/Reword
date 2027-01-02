package doubletap

import (
	"regexp"
	"strings"
)

type Key string

const (
	KeyCtrl   Key = "ctrl"
	KeyLCtrl  Key = "lctrl"
	KeyRCtrl  Key = "rctrl"
	KeyAlt    Key = "alt"
	KeyLAlt   Key = "lalt"
	KeyRAlt   Key = "ralt"
	KeyShift  Key = "shift"
	KeyLShift Key = "lshift"
	KeyRShift Key = "rshift"
	KeyMeta   Key = "meta"
	KeyLMeta  Key = "lmeta"
	KeyRMeta  Key = "rmeta"
	KeyF1     Key = "f1"
	KeyF2     Key = "f2"
	KeyF3     Key = "f3"
	KeyF4     Key = "f4"
	KeyF5     Key = "f5"
	KeyF6     Key = "f6"
	KeyF7     Key = "f7"
	KeyF8     Key = "f8"
	KeyF9     Key = "f9"
	KeyF10    Key = "f10"
	KeyF11    Key = "f11"
	KeyF12    Key = "f12"
	KeyEsc    Key = "esc"
	KeyOther  Key = "other"
)

// NormalizeGeneric collapses side-specific modifier keys into their generic counterparts.
func NormalizeGeneric(k Key) Key {
	switch k {
	case KeyLCtrl, KeyRCtrl:
		return KeyCtrl
	case KeyLAlt, KeyRAlt:
		return KeyAlt
	case KeyLShift, KeyRShift:
		return KeyShift
	case KeyLMeta, KeyRMeta:
		return KeyMeta
	default:
		return k
	}
}

// Matches reports whether actual physical key satisfies target key.
// Generic modifier targets (ctrl/alt/shift/meta) match either side,
// while side-specific targets (lctrl/rctrl/etc.) match only that side.
func Matches(target, actual Key) bool {
	if target == "" || actual == "" {
		return false
	}
	if target == actual {
		return true
	}
	switch target {
	case KeyCtrl:
		return actual == KeyLCtrl || actual == KeyRCtrl
	case KeyAlt:
		return actual == KeyLAlt || actual == KeyRAlt
	case KeyShift:
		return actual == KeyLShift || actual == KeyRShift
	case KeyMeta:
		return actual == KeyLMeta || actual == KeyRMeta
	default:
		return false
	}
}

type EventType int

const (
	EventDown EventType = iota
	EventUp
)

type Event struct {
	Key      Key
	Type     EventType
	NowMs    int64
	Injected bool
}

type Timing struct {
	MaxHoldMs  int64
	MaxGapMs   int64
	CooldownMs int64
}

var DefaultTiming = Timing{
	MaxHoldMs:  280,
	MaxGapMs:   380,
	CooldownMs: 550,
}

// Detector detects clean double-taps of a single modifier key without
// false-triggering on Ctrl+C / Ctrl+V, long holds, or synthetic SendInput keys.
type Detector struct {
	target        Key
	timing        Timing
	targetDown    bool
	dirty         bool
	downAt        int64
	lastTapUpAt   int64
	hasLastTap    bool
	lastTriggerAt int64
	hasTriggered  bool
}

func NewDetector(target Key, timing Timing) *Detector {
	if timing.MaxHoldMs <= 0 {
		timing = DefaultTiming
	}
	return &Detector{
		target: target,
		timing: timing,
	}
}

func (d *Detector) Reset() {
	d.targetDown = false
	d.dirty = false
	d.downAt = 0
	d.lastTapUpAt = 0
	d.hasLastTap = false
}

func (d *Detector) OnKeyEvent(ev Event) bool {
	if ev.Injected {
		return false
	}
	if !Matches(d.target, ev.Key) {
		if ev.Type == EventDown {
			d.dirty = true
			d.hasLastTap = false
			d.lastTapUpAt = 0
		}
		return false
	}

	if ev.Type == EventDown {
		if d.targetDown {
			// Ignore OS key-repeat while holding.
			return false
		}
		d.targetDown = true
		d.dirty = false
		d.downAt = ev.NowMs
		return false
	}

	// EventUp
	if !d.targetDown {
		return false
	}
	d.targetDown = false
	holdMs := ev.NowMs - d.downAt

	if d.dirty || holdMs < 0 || holdMs > d.timing.MaxHoldMs {
		d.hasLastTap = false
		d.lastTapUpAt = 0
		return false
	}

	if d.hasLastTap {
		gapMs := ev.NowMs - d.lastTapUpAt
		cooldownElapsed := !d.hasTriggered || ev.NowMs-d.lastTriggerAt >= d.timing.CooldownMs
		if gapMs >= 0 && gapMs <= d.timing.MaxGapMs && cooldownElapsed {
			d.hasLastTap = false
			d.lastTapUpAt = 0
			d.lastTriggerAt = ev.NowMs
			d.hasTriggered = true
			return true
		}
	}

	d.hasLastTap = true
	d.lastTapUpAt = ev.NowMs
	return false
}

var (
	doubleTapRe = regexp.MustCompile(`^double:(lctrl|rctrl|ctrl|lalt|ralt|alt|lshift|rshift|shift|lmeta|rmeta|meta)$`)
	holdKeyRe   = regexp.MustCompile(`^hold:(lctrl|rctrl|ctrl|lalt|ralt|alt|lshift|rshift|shift|lmeta|rmeta|meta|f[1-9]|f1[0-2])$`)
)

func Parse(shortcut string) (Key, bool) {
	m := doubleTapRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(shortcut)))
	if len(m) != 2 {
		return "", false
	}
	return Key(m[1]), true
}

func Make(key Key) string {
	return "double:" + string(key)
}

func ParseHold(shortcut string) (Key, bool) {
	m := holdKeyRe.FindStringSubmatch(strings.ToLower(strings.TrimSpace(shortcut)))
	if len(m) != 2 {
		return "", false
	}
	return Key(m[1]), true
}

func MakeHold(key Key) string {
	return "hold:" + string(key)
}
