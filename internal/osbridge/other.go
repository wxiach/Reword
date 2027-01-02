//go:build !windows && !darwin

package osbridge

import (
	"context"

	"reword/internal/doubletap"
)

type noopBridge struct{}

func New() Bridge                                                   { return &noopBridge{} }
func (*noopBridge) Warmup()                                         {}
func (*noopBridge) Dispose()                                        {}
func (*noopBridge) IsAccessibilityGranted() bool                    { return true }
func (*noopBridge) OpenAccessibilitySettings()                      {}
func (*noopBridge) IsScreenCaptureGranted() bool                    { return true }
func (*noopBridge) OpenScreenCaptureSettings()                      {}
func (*noopBridge) SetDoubleTapWatcher(doubletap.Key, func()) error { return nil }
func (*noopBridge) SetHoldKeyWatcher(doubletap.Key, HoldCallbacks) error {
	return nil
}
func (*noopBridge) CaptureActiveTarget() *TargetWindow       { return nil }
func (*noopBridge) IsEditableFocus(*TargetWindow) bool       { return false }
func (*noopBridge) SmartCapture() CaptureResult              { return CaptureResult{Reason: ReasonBridgeError} }
func (*noopBridge) CaptureWindowContext(context.Context, *TargetWindow, string) string {
	return ""
}
func (*noopBridge) IsTargetStillForeground(*TargetWindow) bool { return false }
func (*noopBridge) ReplaceInTarget(*TargetWindow, string, ReplaceOptions) bool {
	return false
}

// ApplyWindowAppIcon is a no-op on unsupported platforms.
func ApplyWindowAppIcon(uintptr) {}

// ConsumeLegacyLoginEntry is a no-op on unsupported platforms.
func ConsumeLegacyLoginEntry(string) (bool, bool) { return false, false }
