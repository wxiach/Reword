package osbridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"hone/internal/doubletap"
)

type CaptureMode string

const (
	CaptureSelection CaptureMode = "selection"
	CaptureSelectAll CaptureMode = "select-all"
)

type CaptureReason string

const (
	ReasonEmpty                CaptureReason = "empty"
	ReasonUnsafeWindow         CaptureReason = "unsafe-window"
	ReasonSelfWindow           CaptureReason = "self-window"
	ReasonAccessibilityMissing CaptureReason = "accessibility-missing"
	ReasonBridgeError          CaptureReason = "bridge-error"
)

const clipboardRestoreDelay = 380 * time.Millisecond

type TargetWindow struct {
	Platform    string
	HWND        uintptr
	PID         int
	BundleID    string
	ProcessName string
	WindowTitle string
	WindowClass string
	DisplayID   int64
	AnchorX     int
	AnchorY     int
}

type CaptureResult struct {
	Captured bool
	Mode     CaptureMode
	Text     string
	Target   *TargetWindow
	Reason   CaptureReason
}

type ReplaceOptions struct {
	SelectAllFirst   bool
	RestoreClipboard bool
	Refocus          bool
}

type Bridge interface {
	Warmup()
	Dispose()
	IsAccessibilityGranted() bool
	OpenAccessibilitySettings()
	IsScreenCaptureGranted() bool
	OpenScreenCaptureSettings()
	OpenPath(path string) error
	SetDoubleTapWatcher(key doubletap.Key, onTrigger func()) error
	SmartCapture() CaptureResult
	CaptureWindowContext(ctx context.Context, target *TargetWindow, draft string) string
	IsTargetStillForeground(target *TargetWindow) bool
	ReplaceInTarget(target *TargetWindow, text string, opts ReplaceOptions) bool
}

type ClipboardSnapshot struct {
	data        transfer.Data
	hasData     bool
	wasEmpty    bool
	fallback    string
	hasFallback bool
}

func normalizeLF(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// sanitizeOpenPath validates and normalizes a filesystem path before passing it
// to explorer.exe / open so empty, missing, or flag-like relative paths are rejected.
func sanitizeOpenPath(path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", errors.New("empty path")
	}
	abs, err := filepath.Abs(filepath.Clean(trimmed))
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(abs); err != nil {
		return "", err
	}
	return abs, nil
}

func SnapshotClipboard() ClipboardSnapshot {
	if d, err := mygo.Clipboard.Read(); err == nil {
		if len(d.Items()) == 0 {
			return ClipboardSnapshot{hasData: true, wasEmpty: true}
		}
		snap := ClipboardSnapshot{data: d, hasData: true}
		if b, err := d.Read(transfer.Text); err == nil {
			snap.fallback = string(b)
			snap.hasFallback = true
		}
		return snap
	}
	if txt := mygo.Clipboard.ReadText(); txt != "" {
		return ClipboardSnapshot{fallback: txt, hasFallback: true}
	}
	return ClipboardSnapshot{}
}

func RestoreClipboard(snap ClipboardSnapshot) {
	if snap.hasData {
		if snap.wasEmpty || len(snap.data.Items()) == 0 {
			mygo.Clipboard.Clear()
			return
		}
		if err := mygo.Clipboard.Write(snap.data); err == nil {
			_ = mygo.Clipboard.Flush()
			return
		}
	}
	if snap.hasFallback {
		if err := mygo.Clipboard.Write(transfer.TextData(snap.fallback)); err == nil {
			_ = mygo.Clipboard.Flush()
		} else {
			mygo.Clipboard.WriteText(snap.fallback)
		}
	}
}

// WriteTempClipboard writes polished text concealed from clipboard history / Universal Clipboard
// before simulating Ctrl+V / Cmd+V, flushing it so target apps read directly from OS memory.
func WriteTempClipboard(text string) error {
	if err := mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: true}); err != nil {
		if err2 := mygo.Clipboard.Write(transfer.TextData(text)); err2 != nil {
			return err2
		}
	}
	_ = mygo.Clipboard.Flush()
	return nil
}

// clipboardRestorer coordinates delayed clipboard restoration across consecutive
// captures/replaces/undos so rapid actions never capture Reword's own temporary paste
// text as the user's "original" clipboard.
type clipboardRestorer struct {
	mu           sync.Mutex
	gen          uint64
	timer        *time.Timer
	pending      bool
	origSnap     ClipboardSnapshot
	expectedText string

	snapshotFn func() ClipboardSnapshot
	readTextFn func() string
	restoreFn  func(ClipboardSnapshot)
}

func (r *clipboardRestorer) snapshot() ClipboardSnapshot {
	if r.snapshotFn != nil {
		return r.snapshotFn()
	}
	return SnapshotClipboard()
}

func (r *clipboardRestorer) readText() string {
	if r.readTextFn != nil {
		return r.readTextFn()
	}
	return mygo.Clipboard.ReadText()
}

func (r *clipboardRestorer) restore(snap ClipboardSnapshot) {
	if r.restoreFn != nil {
		r.restoreFn(snap)
		return
	}
	RestoreClipboard(snap)
}

// acquireSnapshot cancels any pending delayed restore. If the clipboard still holds
// Reword's temporary pasted text from an earlier replace, it returns the user's true
// original clipboard snapshot (with hadPending=true) instead of snapshotting Reword's temp text.
func (r *clipboardRestorer) acquireSnapshot() (ClipboardSnapshot, bool) {
	r.mu.Lock()
	if r.pending {
		if r.timer != nil {
			r.timer.Stop()
			r.timer = nil
		}
		r.gen++
		orig := r.origSnap
		exp := r.expectedText
		r.pending = false
		r.origSnap = ClipboardSnapshot{}
		r.expectedText = ""
		r.mu.Unlock()

		if normalizeLF(r.readText()) == normalizeLF(exp) {
			return orig, true
		}
		return r.snapshot(), false
	}
	r.mu.Unlock()
	return r.snapshot(), false
}

func (r *clipboardRestorer) scheduleRestore(expectedText string, snap ClipboardSnapshot, delay time.Duration) {
	if delay <= 0 {
		delay = clipboardRestoreDelay
	}
	r.mu.Lock()
	if r.timer != nil {
		r.timer.Stop()
	}
	r.gen++
	myGen := r.gen
	r.pending = true
	r.origSnap = snap
	r.expectedText = expectedText
	r.timer = time.AfterFunc(delay, func() {
		r.fireRestore(myGen)
	})
	r.mu.Unlock()
}

func (r *clipboardRestorer) fireRestore(myGen uint64) {
	r.mu.Lock()
	if !r.pending || r.gen != myGen {
		r.mu.Unlock()
		return
	}
	snap := r.origSnap
	exp := r.expectedText
	r.pending = false
	r.timer = nil
	r.origSnap = ClipboardSnapshot{}
	r.expectedText = ""
	r.mu.Unlock()

	if normalizeLF(r.readText()) == normalizeLF(exp) {
		r.restore(snap)
	}
}

func (r *clipboardRestorer) flushPending() {
	r.mu.Lock()
	if !r.pending {
		r.mu.Unlock()
		return
	}
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.gen++
	snap := r.origSnap
	exp := r.expectedText
	r.pending = false
	r.origSnap = ClipboardSnapshot{}
	r.expectedText = ""
	r.mu.Unlock()

	if normalizeLF(r.readText()) == normalizeLF(exp) {
		r.restore(snap)
	}
}
