//go:build windows

package audio

import (
	"testing"
	"unsafe"
)

func TestWinAudioStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(waveHdr{}); got != 48 {
		t.Fatalf("sizeof(waveHdr) = %d, want 48", got)
	}
	if got := unsafe.Sizeof(waveInCapsW{}); got != 80 {
		t.Fatalf("sizeof(waveInCapsW) = %d, want 80", got)
	}
}
