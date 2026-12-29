package doubletap

import (
	"regexp"
	"strings"
)

type Key string

const (
	KeyCtrl  Key = "ctrl"
	KeyAlt   Key = "alt"
	KeyShift Key = "shift"
	KeyMeta  Key = "meta"
	KeyOther Key = "other"
)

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
	if ev.Key != d.target {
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

var doubleTapRe = regexp.MustCompile(`^double:(ctrl|alt|shift|meta)$`)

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
