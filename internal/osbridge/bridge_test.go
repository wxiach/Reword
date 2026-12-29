package osbridge

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestSanitizeOpenPath(t *testing.T) {
	if _, err := sanitizeOpenPath(""); err == nil {
		t.Fatal("expected error for empty path")
	}
	if _, err := sanitizeOpenPath("   "); err == nil {
		t.Fatal("expected error for whitespace path")
	}
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := sanitizeOpenPath(missing); err == nil {
		t.Fatalf("expected error for missing path %q", missing)
	}

	dir := t.TempDir()
	got, err := sanitizeOpenPath("  " + dir + string(filepath.Separator) + ".  ")
	if err != nil {
		t.Fatalf("sanitizeOpenPath valid dir failed: %v", err)
	}
	want, _ := filepath.Abs(filepath.Clean(dir))
	if got != want {
		t.Fatalf("sanitizeOpenPath = %q, want %q", got, want)
	}

	b := New()
	defer b.Dispose()
	if err := b.OpenPath(""); err == nil {
		t.Fatal("Bridge.OpenPath(\"\") should return error")
	}
	if err := b.OpenPath(missing); !os.IsNotExist(err) {
		t.Fatalf("Bridge.OpenPath(missing) = %v, want IsNotExist", err)
	}
}

func TestNormalizeLF(t *testing.T) {
	if got := normalizeLF("a\r\nb\r\nc"); got != "a\nb\nc" {
		t.Fatalf("got %q", got)
	}
}

func TestClipboardRestorerReusesOriginalSnapshotOnRapidReplace(t *testing.T) {
	var mu sync.Mutex
	clipText := "user-original"
	var restored []string

	r := &clipboardRestorer{
		snapshotFn: func() ClipboardSnapshot {
			mu.Lock()
			defer mu.Unlock()
			return ClipboardSnapshot{fallback: clipText, hasFallback: true}
		},
		readTextFn: func() string {
			mu.Lock()
			defer mu.Unlock()
			return clipText
		},
		restoreFn: func(s ClipboardSnapshot) {
			mu.Lock()
			defer mu.Unlock()
			clipText = s.fallback
			restored = append(restored, s.fallback)
		},
	}

	// Replace #1 captures "user-original" and writes temp "polished-1".
	snap1, had1 := r.acquireSnapshot()
	if had1 || snap1.fallback != "user-original" {
		t.Fatalf("snap1 = %+v had=%v", snap1, had1)
	}
	mu.Lock()
	clipText = "polished-1"
	mu.Unlock()
	r.scheduleRestore("polished-1", snap1, 200*time.Millisecond)

	// 20ms later (before 200ms timer fires), Undo runs Replace #2.
	// acquireSnapshot MUST intercept the pending restore and return "user-original" (NOT "polished-1")!
	time.Sleep(20 * time.Millisecond)
	snap2, had2 := r.acquireSnapshot()
	if !had2 || snap2.fallback != "user-original" {
		t.Fatalf("rapid second replace lost original snapshot: snap2=%+v had=%v", snap2, had2)
	}
	mu.Lock()
	clipText = "original-restored-in-input"
	mu.Unlock()
	r.scheduleRestore("original-restored-in-input", snap2, 50*time.Millisecond)

	time.Sleep(120 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if clipText != "user-original" {
		t.Fatalf("expected clipboard restored to user-original, got %q", clipText)
	}
	if len(restored) != 1 {
		t.Fatalf("expected exactly 1 restore, got %v", restored)
	}
}

func TestClipboardRestorerRespectsUserCopyAndCRLFAndFlush(t *testing.T) {
	var mu sync.Mutex
	clipText := "initial"

	r := &clipboardRestorer{
		snapshotFn: func() ClipboardSnapshot {
			mu.Lock()
			defer mu.Unlock()
			return ClipboardSnapshot{fallback: clipText, hasFallback: true}
		},
		readTextFn: func() string {
			mu.Lock()
			defer mu.Unlock()
			return clipText
		},
		restoreFn: func(s ClipboardSnapshot) {
			mu.Lock()
			defer mu.Unlock()
			clipText = s.fallback
		},
	}

	// 1. User copies something new before timer fires -> must NOT clobber user's new clipboard.
	snap, _ := r.acquireSnapshot()
	mu.Lock()
	clipText = "temp-polish"
	mu.Unlock()
	r.scheduleRestore("temp-polish", snap, 40*time.Millisecond)
	mu.Lock()
	clipText = "user-copied-new"
	mu.Unlock()
	time.Sleep(90 * time.Millisecond)
	mu.Lock()
	if clipText != "user-copied-new" {
		mu.Unlock()
		t.Fatalf("clobbered user's new clipboard: got %q", clipText)
	}
	mu.Unlock()

	// 2. CRLF normalization + flushPending on Dispose restores immediately.
	snap2, _ := r.acquireSnapshot()
	mu.Lock()
	clipText = "line1\nline2" // ReadText converts CRLF to LF
	mu.Unlock()
	r.scheduleRestore("line1\r\nline2", snap2, 5*time.Second)
	r.flushPending()
	mu.Lock()
	defer mu.Unlock()
	if clipText != "user-copied-new" {
		t.Fatalf("flushPending failed with CRLF expected text: got %q", clipText)
	}
}
