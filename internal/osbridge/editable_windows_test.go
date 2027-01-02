//go:build windows

package osbridge

import (
	"testing"
	"time"
	"unsafe"
)

func TestWinVariantStructSize(t *testing.T) {
	if got := unsafe.Sizeof(winVariant{}); got != 24 {
		t.Fatalf("sizeof(winVariant) = %d, want 24", got)
	}
}

func TestLiveUIACOMQuery(t *testing.T) {
	info := queryFocusedUIAWithTimeout(500 * time.Millisecond)
	t.Logf("live UIA focus probe: ok=%v ctrlType=%d hasVal=%v readOnly=%v hasTextEdit=%v",
		info.ok, info.controlType, info.hasValuePattern, info.valueIsReadOnly, info.hasTextEditPat)
	if !info.ok {
		t.Skip("no active desktop UIA focus available in this environment")
	}
}

func TestClassifyUIAFocus(t *testing.T) {
	cases := []struct {
		name string
		info uiaFocusInfo
		proc string
		want bool
	}{
		{
			name: "editable-edit-box",
			info: uiaFocusInfo{ok: true, controlType: uiaCtrlEdit, hasValuePattern: true, valueIsReadOnly: false},
			proc: "msedge",
			want: true,
		},
		{
			name: "readonly-edit-box",
			info: uiaFocusInfo{ok: true, controlType: uiaCtrlEdit, hasValuePattern: true, valueIsReadOnly: true},
			proc: "notepad",
			want: false,
		},
		{
			name: "readonly-webpage-document",
			info: uiaFocusInfo{ok: true, controlType: uiaCtrlDocument, hasValuePattern: true, valueIsReadOnly: true},
			proc: "msedge",
			want: false,
		},
		{
			name: "editable-document-word",
			info: uiaFocusInfo{ok: true, controlType: uiaCtrlDocument, hasTextEditPat: true},
			proc: "WINWORD",
			want: true,
		},
		{
			name: "editable-contenteditable-document",
			info: uiaFocusInfo{ok: true, controlType: uiaCtrlDocument, hasValuePattern: true, valueIsReadOnly: false},
			proc: "Code",
			want: true,
		},
		{
			name: "desktop-list-item",
			info: uiaFocusInfo{ok: true, controlType: 50007},
			proc: "explorer",
			want: false,
		},
		{
			name: "button-focus",
			info: uiaFocusInfo{ok: true, controlType: 50000},
			proc: "msedge",
			want: false,
		},
		{
			name: "pane-in-browser-non-editable",
			info: uiaFocusInfo{ok: true, controlType: uiaCtrlPane},
			proc: "msedge",
			want: false,
		},
		{
			name: "pane-in-terminal-editable",
			info: uiaFocusInfo{ok: true, controlType: uiaCtrlPane},
			proc: "WindowsTerminal",
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyUIAFocus(tc.info, tc.proc); got != tc.want {
				t.Fatalf("classifyUIAFocus(%+v, %q) = %v, want %v", tc.info, tc.proc, got, tc.want)
			}
		})
	}
}
