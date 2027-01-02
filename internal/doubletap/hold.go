package doubletap

const DefaultHoldDelayMs int64 = 210

type HoldAction int

const (
	HoldActionNone HoldAction = iota
	HoldActionArm
	HoldActionDisarm
	HoldActionStart
	HoldActionEnd
	HoldActionCancel
)

// HoldDetector detects a clean push-to-talk hold on a single key without
// false-triggering on quick taps (including double-taps on the same key)
// or modifier combinations (e.g. Right Ctrl + C).
type HoldDetector struct {
	target     Key
	holdDelay  int64
	targetDown bool
	pending    bool
	holding    bool
	dirty      bool
	armID      uint64
}

func NewHoldDetector(target Key, holdDelayMs int64) *HoldDetector {
	if holdDelayMs <= 0 {
		holdDelayMs = DefaultHoldDelayMs
	}
	return &HoldDetector{
		target:    target,
		holdDelay: holdDelayMs,
	}
}

func (h *HoldDetector) HoldDelayMs() int64 {
	return h.holdDelay
}

func (h *HoldDetector) IsHolding() bool {
	return h.holding
}

func (h *HoldDetector) Reset() {
	h.targetDown = false
	h.pending = false
	h.holding = false
	h.dirty = false
	h.armID++
}

// OnKeyEvent processes a low-level key event and returns the resulting action
// along with the current arm token (relevant when action == HoldActionArm).
func (h *HoldDetector) OnKeyEvent(ev Event) (HoldAction, uint64) {
	if ev.Injected {
		return HoldActionNone, 0
	}

	if !Matches(h.target, ev.Key) {
		if ev.Type == EventDown {
			if h.holding && ev.Key == KeyEsc {
				h.holding = false
				h.pending = false
				h.dirty = true
				h.armID++
				return HoldActionCancel, 0
			}
			if h.pending {
				h.pending = false
				h.dirty = true
				h.armID++
				return HoldActionDisarm, 0
			}
			if h.targetDown {
				h.dirty = true
			}
		}
		return HoldActionNone, 0
	}

	if ev.Type == EventDown {
		if h.targetDown {
			// Ignore OS key-repeat while holding.
			return HoldActionNone, 0
		}
		h.targetDown = true
		h.dirty = false
		h.pending = true
		h.holding = false
		h.armID++
		return HoldActionArm, h.armID
	}

	// EventUp on target key
	if !h.targetDown {
		return HoldActionNone, 0
	}
	h.targetDown = false
	if h.holding {
		h.holding = false
		h.pending = false
		h.armID++
		return HoldActionEnd, 0
	}
	if h.pending {
		h.pending = false
		h.armID++
		return HoldActionDisarm, 0
	}
	return HoldActionNone, 0
}

// OnArmFired should be called after holdDelayMs elapses for the given armID.
// If the key is still cleanly held, transitions into holding state and returns HoldActionStart.
func (h *HoldDetector) OnArmFired(armID uint64) HoldAction {
	if !h.targetDown || !h.pending || h.dirty || h.armID != armID {
		return HoldActionNone
	}
	h.pending = false
	h.holding = true
	return HoldActionStart
}
