package uiapp

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestHudRecordingCountdownLabel(t *testing.T) {
	var canceled int
	hud := &HudController{
		Platform: "windows",
		Dark:     true,
		State:    HudState{Kind: HudRecording, AudioLevel: 0.5, RemainingSeconds: 0},
		Callbacks: HudCallbacks{
			OnCancel: func() { canceled++ },
		},
	}

	tt := ui.NewTester(hud.View, 520, 84)
	tt.Advance(250 * time.Millisecond)
	if !hasExactText(tt.Texts(), "聆听中") {
		t.Fatalf("expected 聆听中 before countdown window, got %v", tt.Texts())
	}

	hud.State.RemainingSeconds = 10
	tt.Frame()
	if !hasExactText(tt.Texts(), "剩余 10 秒") || hasExactText(tt.Texts(), "聆听中") {
		t.Fatalf("expected 剩余 10 秒 during countdown, got %v", tt.Texts())
	}

	hud.State.RemainingSeconds = 1
	tt.Frame()
	if !hasExactText(tt.Texts(), "剩余 1 秒") {
		t.Fatalf("expected 剩余 1 秒 at final second, got %v", tt.Texts())
	}

	if err := tt.Click("取消录音"); err != nil {
		t.Fatalf("cancel button should remain clickable during countdown: %v", err)
	}
	if canceled != 1 {
		t.Fatalf("expected OnCancel=1, got %d", canceled)
	}

	wNormal := EstimatedHudWidth(HudState{Kind: HudRecording})
	wCount := EstimatedHudWidth(HudState{Kind: HudRecording, RemainingSeconds: 10})
	if wCount <= wNormal {
		t.Fatalf("expected countdown HUD width (%d) > normal 聆听中 width (%d)", wCount, wNormal)
	}
}
