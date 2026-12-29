package shortcut

import (
	"slices"
	"testing"
)

func TestDefaultAndRecommendedForPlatform(t *testing.T) {
	if got := DefaultForPlatform("windows"); got != "double:ctrl" {
		t.Fatalf("DefaultForPlatform(windows) = %q, want double:ctrl", got)
	}
	if got := DefaultForPlatform("darwin"); got != "double:alt" {
		t.Fatalf("DefaultForPlatform(darwin) = %q, want double:alt", got)
	}

	winRec := RecommendedForPlatform("windows")
	wantWin := []string{"double:ctrl", "double:alt"}
	if !slices.Equal(winRec, wantWin) {
		t.Fatalf("RecommendedForPlatform(windows) = %v, want %v", winRec, wantWin)
	}

	macRec := RecommendedForPlatform("darwin")
	wantMac := []string{"double:alt", "double:ctrl"}
	if !slices.Equal(macRec, wantMac) {
		t.Fatalf("RecommendedForPlatform(darwin) = %v, want %v", macRec, wantMac)
	}
}

func TestFormatDisplay(t *testing.T) {
	cases := []struct {
		acc      string
		platform string
		want     string
	}{
		{"double:ctrl", "windows", "双击 Ctrl"},
		{"double:meta", "windows", "双击 Win"},
		{"double:alt", "darwin", "双击 ⌥"},
		{"double:meta", "darwin", "双击 ⌘"},
		{"Option+Q", "darwin", "⌥Q"},
		{"option+space", "darwin", "⌥Space"},
		{"cmd+shift+p", "darwin", "⌘⇧P"},
		{"Alt+Q", "windows", "Alt+Q"},
		{"alt+q", "windows", "Alt+Q"},
		{"ctrl+shift+f4", "windows", "Ctrl+Shift+F4"},
		{"Ctrl++", "windows", "Ctrl++"},
		{"Command++", "darwin", "⌘+"},
		{"", "windows", "未设置"},
	}
	for _, tc := range cases {
		if got := FormatDisplay(tc.acc, tc.platform); got != tc.want {
			t.Errorf("FormatDisplay(%q, %q) = %q, want %q", tc.acc, tc.platform, got, tc.want)
		}
	}
}

func TestToMyGoAccelerator(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Option+Q", "Alt+Q"},
		{"Command+Shift+P", "Cmd+Shift+P"},
		{"control+option+space", "Ctrl+Alt+space"},
		{"Win+F4", "Super+F4"},
		{"Ctrl++", "Ctrl+Plus"},
		{"CommandOrControl+K", "CmdOrCtrl+K"},
	}
	for _, tc := range cases {
		if got := ToMyGoAccelerator(tc.in); got != tc.want {
			t.Errorf("ToMyGoAccelerator(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
