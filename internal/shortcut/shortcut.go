package shortcut

import (
	"strings"

	"hone/internal/doubletap"
)

func DefaultForPlatform(platform string) string {
	if platform == "darwin" {
		return "double:alt"
	}
	return "double:ctrl"
}

func RecommendedForPlatform(platform string) []string {
	if platform == "darwin" {
		return []string{"double:alt", "double:ctrl"}
	}
	return []string{"double:ctrl", "double:alt"}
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
		if platform == "darwin" {
			switch dk {
			case doubletap.KeyCtrl:
				return "双击 ⌃"
			case doubletap.KeyAlt:
				return "双击 ⌥"
			case doubletap.KeyShift:
				return "双击 ⇧"
			case doubletap.KeyMeta:
				return "双击 ⌘"
			}
		} else {
			switch dk {
			case doubletap.KeyCtrl:
				return "双击 Ctrl"
			case doubletap.KeyAlt:
				return "双击 Alt"
			case doubletap.KeyShift:
				return "双击 Shift"
			case doubletap.KeyMeta:
				return "双击 Win"
			}
		}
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
