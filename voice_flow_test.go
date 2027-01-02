package main

import (
	"testing"
	"time"
)

func TestVoiceRecordingCountdown(t *testing.T) {
	cases := []struct {
		name        string
		elapsed     time.Duration
		wantRem     int
		wantExpired bool
	}{
		{"before start", -1 * time.Second, 0, false},
		{"just started", 0, 0, false},
		{"mid recording", 30 * time.Second, 0, false},
		{"just before countdown", 49*time.Second + 999*time.Millisecond, 0, false},
		{"countdown starts at 50s", 50 * time.Second, 10, false},
		{"still 10s left", 50*time.Second + 999*time.Millisecond, 10, false},
		{"9s left", 51 * time.Second, 9, false},
		{"5s left", 55*time.Second + 200*time.Millisecond, 5, false},
		{"1s left exact", 59 * time.Second, 1, false},
		{"1s left final ms", 59*time.Second + 999*time.Millisecond, 1, false},
		{"expired exact 60s", 60 * time.Second, 0, true},
		{"expired past 60s", 65 * time.Second, 0, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotRem, gotExp := voiceRecordingCountdown(tc.elapsed)
			if gotRem != tc.wantRem || gotExp != tc.wantExpired {
				t.Fatalf("voiceRecordingCountdown(%v) = (%d, %v), want (%d, %v)",
					tc.elapsed, gotRem, gotExp, tc.wantRem, tc.wantExpired)
			}
		})
	}
}
