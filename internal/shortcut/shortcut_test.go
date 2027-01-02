package shortcut

import (
	"testing"
)

func TestDefaultsAndNormalize(t *testing.T) {
	if got := DefaultForPlatform("windows"); got != "double:alt" {
		t.Fatalf("DefaultForPlatform(windows) = %q, want double:alt", got)
	}
	if got := DefaultForPlatform("darwin"); got != "double:alt" {
		t.Fatalf("DefaultForPlatform(darwin) = %q, want double:alt", got)
	}
	if got := DefaultVoiceForPlatform("windows"); got != "hold:alt" {
		t.Fatalf("DefaultVoiceForPlatform(windows) = %q, want hold:alt", got)
	}
	if got := DefaultVoiceForPlatform("darwin"); got != "hold:alt" {
		t.Fatalf("DefaultVoiceForPlatform(darwin) = %q, want hold:alt", got)
	}

	normCases := []struct {
		in   string
		want string
	}{
		{"double:lctrl", "double:ctrl"},
		{"double:rctrl", "double:ctrl"},
		{"double:lalt", "double:alt"},
		{"double:ralt", "double:alt"},
		{"double:lshift", "double:shift"},
		{"double:rmeta", "double:meta"},
		{"hold:lctrl", "hold:ctrl"},
		{"hold:rctrl", "hold:ctrl"},
		{"hold:lalt", "hold:alt"},
		{"hold:ralt", "hold:alt"},
		{"hold:f2", "hold:f2"},
		{"Alt+Q", "Alt+Q"},
		{"  ", ""},
	}
	for _, tc := range normCases {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatDisplay(t *testing.T) {
	cases := []struct {
		acc      string
		platform string
		want     string
	}{
		{"double:ctrl", "windows", "双击 Ctrl"},
		{"double:rctrl", "windows", "双击右 Ctrl"},
		{"double:meta", "windows", "双击 Win"},
		{"double:alt", "darwin", "双击 ⌥"},
		{"double:ralt", "darwin", "双击右 ⌥"},
		{"double:rmeta", "darwin", "双击右 ⌘"},
		{"double:meta", "darwin", "双击 ⌘"},
		{"hold:rctrl", "windows", "长按右 Ctrl"},
		{"hold:ralt", "windows", "长按右 Alt"},
		{"hold:ralt", "darwin", "长按右 ⌥"},
		{"hold:rmeta", "darwin", "长按右 ⌘"},
		{"hold:f2", "windows", "长按 F2"},
		{"hold:f2", "darwin", "长按 F2"},
		{"Option+Q", "darwin", "⌥Q"},
		{"option+space", "darwin", "⌥空格"},
		{"Ctrl+Space", "windows", "Ctrl+空格"},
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
