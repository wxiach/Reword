package shortcut

import (
	"strings"

	"reword/internal/doubletap"
)

func DefaultForPlatform(_ string) string {
	return "double:alt"
}

func DefaultVoiceForPlatform(_ string) string {
	return "hold:alt"
}

// Normalize collapses side-specific modifier keys (e.g. lctrl/rctrl/lalt/ralt)
// into generic keys for double-tap and hold shortcuts.
func Normalize(accelerator string) string {
	acc := strings.TrimSpace(accelerator)
	if acc == "" {
		return ""
	}
	if dk, ok := doubletap.Parse(acc); ok {
		return doubletap.Make(doubletap.NormalizeGeneric(dk))
	}
	if hk, ok := doubletap.ParseHold(acc); ok {
		return doubletap.MakeHold(doubletap.NormalizeGeneric(hk))
	}
	return acc
}

func formatKeyName(dk doubletap.Key, platform string) string {
	if platform == "darwin" {
		switch dk {
		case doubletap.KeyCtrl:
			return "⌃"
		case doubletap.KeyLCtrl:
			return "左 ⌃"
		case doubletap.KeyRCtrl:
			return "右 ⌃"
		case doubletap.KeyAlt:
			return "⌥"
		case doubletap.KeyLAlt:
			return "左 ⌥"
		case doubletap.KeyRAlt:
			return "右 ⌥"
		case doubletap.KeyShift:
			return "⇧"
		case doubletap.KeyLShift:
			return "左 ⇧"
		case doubletap.KeyRShift:
			return "右 ⇧"
		case doubletap.KeyMeta:
			return "⌘"
		case doubletap.KeyLMeta:
			return "左 ⌘"
		case doubletap.KeyRMeta:
			return "右 ⌘"
		}
	} else {
		switch dk {
		case doubletap.KeyCtrl:
			return "Ctrl"
		case doubletap.KeyLCtrl:
			return "左 Ctrl"
		case doubletap.KeyRCtrl:
			return "右 Ctrl"
		case doubletap.KeyAlt:
			return "Alt"
		case doubletap.KeyLAlt:
			return "左 Alt"
		case doubletap.KeyRAlt:
			return "右 Alt"
		case doubletap.KeyShift:
			return "Shift"
		case doubletap.KeyLShift:
			return "左 Shift"
		case doubletap.KeyRShift:
			return "右 Shift"
		case doubletap.KeyMeta:
			return "Win"
		case doubletap.KeyLMeta:
			return "左 Win"
		case doubletap.KeyRMeta:
			return "右 Win"
		}
	}
	return strings.ToUpper(string(dk))
}

func splitAcceleratorParts(acc string) []string {
	acc = strings.TrimSpace(acc)
	if acc == "" {
		return nil
	}
	var rawParts []string
	if strings.HasSuffix(acc, "++") {
		base := strings.TrimSuffix(acc, "++")
		if base != "" {
			rawParts = strings.Split(base, "+")
		}
		rawParts = append(rawParts, "+")
	} else if acc == "+" {
		rawParts = []string{"+"}
	} else {
		rawParts = strings.Split(acc, "+")
	}
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		p = strings.TrimSpace(p)
		if p != "" {
			parts = append(parts, p)
		}
	}
	return parts
}

func FormatDisplay(accelerator string, platform string) string {
	acc := strings.TrimSpace(accelerator)
	if acc == "" {
		return "未设置"
	}

	if dk, ok := doubletap.Parse(acc); ok {
		name := formatKeyName(dk, platform)
		if strings.HasPrefix(name, "左 ") || strings.HasPrefix(name, "右 ") {
			return "双击" + name
		}
		return "双击 " + name
	}

	if hk, ok := doubletap.ParseHold(acc); ok {
		name := formatKeyName(hk, platform)
		if strings.HasPrefix(name, "左 ") || strings.HasPrefix(name, "右 ") {
			return "长按" + name
		}
		return "长按 " + name
	}

	parts := splitAcceleratorParts(acc)

	if platform == "darwin" {
		macMap := map[string]string{
			"commandorcontrol": "⌘",
			"cmdorctrl":        "⌘",
			"command":          "⌘",
			"cmd":              "⌘",
			"control":          "⌃",
			"ctrl":             "⌃",
			"option":           "⌥",
			"alt":              "⌥",
			"shift":            "⇧",
			"super":            "⌘",
			"meta":             "⌘",
			"space":            "Space",
			"return":           "↵",
			"enter":            "↵",
			"escape":           "Esc",
			"esc":              "Esc",
		}
		var b strings.Builder
		for _, p := range parts {
			if m, ok := macMap[strings.ToLower(p)]; ok {
				b.WriteString(m)
			} else {
				b.WriteString(strings.ToUpper(p))
			}
		}
		return b.String()
	}

	winMap := map[string]string{
		"commandorcontrol": "Ctrl",
		"cmdorctrl":        "Ctrl",
		"command":          "Win",
		"cmd":              "Win",
		"super":            "Win",
		"meta":             "Win",
		"win":              "Win",
		"control":          "Ctrl",
		"ctrl":             "Ctrl",
		"option":           "Alt",
		"alt":              "Alt",
		"shift":            "Shift",
		"space":            "Space",
		"return":           "Enter",
		"enter":            "Enter",
		"escape":           "Esc",
		"esc":              "Esc",
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if m, ok := winMap[strings.ToLower(p)]; ok {
			out = append(out, m)
		} else if len([]rune(p)) == 1 {
			out = append(out, strings.ToUpper(p))
		} else if len(p) >= 2 && (p[0] == 'f' || p[0] == 'F') && p[1] >= '0' && p[1] <= '9' {
			out = append(out, strings.ToUpper(p))
		} else {
			out = append(out, p)
		}
	}
	return strings.Join(out, "+")
}

// ToMyGoAccelerator normalizes an accelerator string to MyGo's GlobalShortcut format.
func ToMyGoAccelerator(acc string) string {
	rawParts := splitAcceleratorParts(acc)
	parts := make([]string, 0, len(rawParts))
	for i, p := range rawParts {
		isLast := i == len(rawParts)-1
		if isLast && p == "+" {
			parts = append(parts, "Plus")
			continue
		}
		switch strings.ToLower(p) {
		case "control", "ctrl":
			parts = append(parts, "Ctrl")
		case "option", "alt":
			parts = append(parts, "Alt")
		case "shift":
			parts = append(parts, "Shift")
		case "command", "cmd":
			parts = append(parts, "Cmd")
		case "super", "win", "meta":
			parts = append(parts, "Super")
		case "commandorcontrol", "cmdorctrl":
			parts = append(parts, "CmdOrCtrl")
		default:
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "+")
}
