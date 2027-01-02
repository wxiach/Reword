package osbridge

import (
	"sync"
	"testing"
	"time"
)

type fakeTimerQueue struct {
	mu      sync.Mutex
	pending []struct {
		fn       func()
		canceled bool
	}
}

func (q *fakeTimerQueue) after(_ time.Duration, fn func()) func() {
	q.mu.Lock()
	idx := len(q.pending)
	q.pending = append(q.pending, struct {
		fn       func()
		canceled bool
	}{fn: fn})
	q.mu.Unlock()
	return func() {
		q.mu.Lock()
		q.pending[idx].canceled = true
		q.mu.Unlock()
	}
}

func (q *fakeTimerQueue) fireAll() {
	q.mu.Lock()
	items := q.pending
	q.pending = nil
	q.mu.Unlock()
	for _, it := range items {
		if !it.canceled {
			it.fn()
		}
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
	var timers fakeTimerQueue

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
		afterFn: timers.after,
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

	// Before Replace #1 timer fires, Replace #2 runs.
	// acquireSnapshot must intercept the pending restore and return "user-original".
	snap2, had2 := r.acquireSnapshot()
	if !had2 || snap2.fallback != "user-original" {
		t.Fatalf("rapid second replace lost original snapshot: snap2=%+v had=%v", snap2, had2)
	}
	mu.Lock()
	clipText = "original-restored-in-input"
	mu.Unlock()
	r.scheduleRestore("original-restored-in-input", snap2, 50*time.Millisecond)

	timers.fireAll()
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
	var timers fakeTimerQueue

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
		afterFn: timers.after,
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
	timers.fireAll()
	mu.Lock()
	if clipText != "user-copied-new" {
		mu.Unlock()
		t.Fatalf("clobbered user's new clipboard: got %q", clipText)
	}
	mu.Unlock()

	// 2. CRLF normalization + flushPending on Dispose restores immediately.
	snap2, _ := r.acquireSnapshot()
	mu.Lock()
	clipText = "line1\nline2"
	mu.Unlock()
	r.scheduleRestore("line1\r\nline2", snap2, 5*time.Second)
	r.flushPending()
	mu.Lock()
	defer mu.Unlock()
	if clipText != "user-copied-new" {
		t.Fatalf("flushPending failed with CRLF expected text: got %q", clipText)
	}
}
