package osbridge

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const (
	DefaultContextMaxRunes = 1400
	DefaultContextTimeout  = 1500 // milliseconds
)

type ContextCropProfile int

const (
	CropProfileGeneral ContextCropProfile = iota
	CropProfileIM
	CropProfileOffice
	CropProfileBrowser
)

// OCRLine holds a single recognized text line with normalized bounding box
// coordinates (0..1 relative to the cropped capture image, top-left origin).
type OCRLine struct {
	Text   string
	Left   float64
	Top    float64
	Width  float64
	Height float64
}

// CropRect describes a sub-rectangle relative to a window's top-left corner.
type CropRect struct {
	X int
	Y int
	W int
	H int
}

var (
	sidebarChatRe = regexp.MustCompile(`(?i)\b(wechat|weixin|wecom|wxwork|feishu|lark|dingtalk|qq|slack|discord|teams|telegram|whatsapp|messages)\b|微信|企业微信|飞书|钉钉`)
	officeAppRe   = regexp.MustCompile(`(?i)\b(winword|excel|powerpnt|wps|et|wpp|word|powerpoint|keynote|pages|numbers)\b`)
	browserAppRe  = regexp.MustCompile(`(?i)\b(msedge|chrome|firefox|brave|arc|safari|opera|vivaldi|antigravity|code|cursor|windsurf|notion|obsidian)\b`)

	sensitiveProcessRe = regexp.MustCompile(`(?i)\b(1password|bitwarden|keepass|keepassxc|enpass|dashlane|lastpass|roboform|keychain|keychain access|windowsterminal|wt|cmd|powershell|pwsh|conhost|terminal|iterm2?|warp|alacritty|kitty|wezterm|hyper|putty|xshell|mobaxterm|finalshell|securecrt)\b`)
	sensitiveTitleRe   = regexp.MustCompile(`(?i)\b(inprivate|incognito|private browsing|1password|bitwarden|keepass|keychain)\b|无痕|隐私浏览|钥匙串|密码管理器`)
	bareClockRe        = regexp.MustCompile(`^\d{1,2}:\d{2}(:\d{2})?$`)
)

var uiChromeNoise = map[string]bool{
	"文件": true, "开始": true, "插入": true, "绘图": true, "设计": true, "布局": true,
	"引用": true, "邮件": true, "审阅": true, "视图": true, "帮助": true, "编辑": true,
	"格式": true, "工具": true, "窗口": true, "搜索": true, "发送": true, "关闭": true,
	"最小化": true, "最大化": true, "还原": true, "分享": true, "共享": true, "保存": true,
	"file": true, "edit": true, "view": true, "insert": true, "format": true,
	"tools": true, "help": true, "home": true, "layout": true, "review": true,
	"send": true, "search": true, "share": true,
}

// IsSensitiveContextTarget returns true for apps or windows whose screen pixels
// should never be captured for OCR context (password managers, terminals, incognito).
func IsSensitiveContextTarget(target *TargetWindow) bool {
	if target == nil {
		return true
	}
	proc := strings.TrimSpace(target.ProcessName)
	bundle := strings.TrimSpace(target.BundleID)
	title := strings.TrimSpace(target.WindowTitle)

	if sensitiveProcessRe.MatchString(proc) || sensitiveProcessRe.MatchString(bundle) {
		return true
	}
	if sensitiveTitleRe.MatchString(title) {
		return true
	}
	return false
}

// IsSidebarChatApp reports whether target is a desktop IM client with a
// typical left contact sidebar and bottom reply box.
func IsSidebarChatApp(target *TargetWindow) bool {
	if target == nil {
		return false
	}
	return sidebarChatRe.MatchString(target.ProcessName) ||
		sidebarChatRe.MatchString(target.BundleID) ||
		sidebarChatRe.MatchString(target.WindowTitle)
}

// DetectContextCropProfile classifies a target window so OCR cropping skips
// app-specific chrome (IM contact lists, Office ribbons, browser tab/side bars).
func DetectContextCropProfile(target *TargetWindow) ContextCropProfile {
	if target == nil {
		return CropProfileGeneral
	}
	combined := target.ProcessName + " " + target.BundleID + " " + target.WindowTitle
	if officeAppRe.MatchString(combined) {
		return CropProfileOffice
	}
	if IsSidebarChatApp(target) {
		return CropProfileIM
	}
	if browserAppRe.MatchString(combined) {
		return CropProfileBrowser
	}
	return CropProfileGeneral
}

// ComputeContextCrop computes the sub-rectangle of a target window to capture
// for OCR context. focusY is an optional Y offset relative to the window's top
// edge (<= 0 if unavailable).
func ComputeContextCrop(winW, winH int, isIM bool, focusY int) CropRect {
	profile := CropProfileGeneral
	if isIM {
		profile = CropProfileIM
	}
	return ComputeContextCropForProfile(winW, winH, profile, focusY)
}

// ComputeContextCropForProfile computes an app-aware crop rectangle for OCR.
func ComputeContextCropForProfile(winW, winH int, profile ContextCropProfile, focusY int) CropRect {
	if winW < 160 || winH < 140 {
		return CropRect{}
	}

	var left, top, right, bottom int
	switch profile {
	case CropProfileIM:
		top = minInt(80, maxInt(36, winH*10/100))
		// Skip the left contact list in multi-pane IM windows, but keep full
		// width for narrow popout single-chat windows.
		if winW >= 620 {
			left = winW * 29 / 100
		} else {
			left = winW * 2 / 100
		}
		right = winW - maxInt(12, winW*2/100)
		// Keep the bottom crop tight (~14%) so the newest message right above
		// the reply box is never clipped; FormatOCRContext strips any draft overlap.
		bottom = winH - maxInt(72, winH*14/100)
		if focusY > top+80 && focusY < bottom {
			bottom = focusY - 12
		}

	case CropProfileOffice:
		// Skip the tall top Ribbon toolbar (Word/Excel/PPT/WPS) and thin status bar.
		top = minInt(220, maxInt(110, winH*20/100))
		if top > winH/3 {
			top = winH / 3
		}
		left = winW * 3 / 100
		right = winW - winW*3/100
		bottom = winH - maxInt(32, winH*6/100)
		if focusY > top+80 && focusY < bottom {
			// For Office docs, keep surrounding context slightly below the caret too.
			below := focusY + minInt(160, winH*16/100)
			if below < bottom {
				bottom = below
			}
		}

	case CropProfileBrowser:
		// Skip browser tab + address bar or IDE top bar, and slim left nav rail on wide screens.
		top = minInt(125, maxInt(56, winH*11/100))
		if winW >= 1150 {
			left = winW * 12 / 100
		} else {
			left = winW * 3 / 100
		}
		right = winW - winW*3/100
		bottom = winH - maxInt(36, winH*8/100)
		if focusY > top+80 && focusY < winH-20 {
			bottom = focusY - 12
		}
		maxH := maxInt(420, winH*78/100)
		if bottom-top > maxH {
			top = bottom - maxH
		}

	default:
		top = minInt(110, maxInt(36, winH*10/100))
		left = winW * 3 / 100
		right = winW - winW*3/100
		bottom = winH - maxInt(36, winH*10/100)
		if focusY > top+80 && focusY < winH-20 {
			bottom = focusY - 12
		}
		maxH := maxInt(400, winH*75/100)
		if bottom-top > maxH {
			top = bottom - maxH
		}
	}

	w := right - left
	h := bottom - top
	if w < 100 || h < 60 {
		return CropRect{}
	}
	return CropRect{X: left, Y: top, W: w, H: h}
}

// cleanOCRSpacing removes spurious spaces that Windows WinRT OCR inserts
// between adjacent CJK characters and Chinese punctuation while preserving
// normal spacing between ASCII words.
func cleanOCRSpacing(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	runes := []rune(s)
	out := make([]rune, 0, len(runes))
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == ' ' || r == '\t' {
			if len(out) == 0 || out[len(out)-1] == ' ' {
				continue
			}
			j := i + 1
			for j < len(runes) && (runes[j] == ' ' || runes[j] == '\t') {
				j++
			}
			if j >= len(runes) {
				break
			}
			prev := out[len(out)-1]
			next := runes[j]
			if isCJKOrFullwidth(prev) && isCJKOrFullwidth(next) {
				i = j - 1
				continue
			}
			if (isCJKOrFullwidth(prev) && isTightCJKPunct(next)) || (isTightCJKPunct(prev) && isCJKOrFullwidth(next)) {
				i = j - 1
				continue
			}
			out = append(out, ' ')
			i = j - 1
			continue
		}
		out = append(out, r)
	}
	return strings.TrimSpace(string(out))
}

func isCJKOrFullwidth(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		(r >= 0x3000 && r <= 0x303F) ||
		(r >= 0xFF00 && r <= 0xFFEF)
}

func isTightCJKPunct(r rune) bool {
	switch r {
	case '，', '。', '？', '！', '：', '；', '、', '（', '）', '「', '」', '《', '》', '“', '”', '‘', '’', '—', '…':
		return true
	}
	return false
}

func isNoiseOCRLine(s string) bool {
	if len([]rune(s)) < 2 {
		return true
	}
	if bareClockRe.MatchString(s) {
		return true
	}
	if uiChromeNoise[strings.ToLower(s)] {
		return true
	}
	hasAlphaNumOrHan := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			hasAlphaNumOrHan = true
			break
		}
	}
	return !hasAlphaNumOrHan
}

func normalizeCompareKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// FormatOCRContext turns raw OCR lines into a compact, bottom-anchored context
// block suitable for read-only prompt injection.
func FormatOCRContext(lines []OCRLine, isIM bool, draft string, maxRunes int) string {
	if len(lines) == 0 {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = DefaultContextMaxRunes
	}

	sorted := make([]OCRLine, 0, len(lines))
	for _, ln := range lines {
		cleaned := cleanOCRSpacing(ln.Text)
		if isNoiseOCRLine(cleaned) {
			continue
		}
		ln.Text = cleaned
		sorted = append(sorted, ln)
	}
	if len(sorted) == 0 {
		return ""
	}

	sort.SliceStable(sorted, func(i, j int) bool {
		dy := sorted[i].Top - sorted[j].Top
		if dy < -0.012 {
			return true
		}
		if dy > 0.012 {
			return false
		}
		return sorted[i].Left < sorted[j].Left
	})

	// Drop trailing lines that duplicate the user's own input box draft.
	draftKey := normalizeCompareKey(draft)
	if len([]rune(draftKey)) >= 4 {
		for len(sorted) > 0 {
			lastKey := normalizeCompareKey(sorted[len(sorted)-1].Text)
			if lastKey != "" && (lastKey == draftKey || strings.Contains(draftKey, lastKey) || strings.Contains(lastKey, draftKey)) {
				sorted = sorted[:len(sorted)-1]
			} else {
				break
			}
		}
	}
	if len(sorted) == 0 {
		return ""
	}

	type formattedEntry struct {
		speaker string
		text    string
	}
	entries := make([]formattedEntry, 0, len(sorted))
	var prevLine string
	for _, ln := range sorted {
		if ln.Text == prevLine {
			continue
		}
		prevLine = ln.Text
		speaker := ""
		if isIM {
			rightEdge := ln.Left + ln.Width
			switch {
			case ln.Left >= 0.36 && rightEdge >= 0.72:
				speaker = "[我]"
			case ln.Left <= 0.30 && rightEdge <= 0.82:
				speaker = "[对方]"
			}
		}
		entries = append(entries, formattedEntry{speaker: speaker, text: ln.Text})
	}

	rendered := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.speaker != "" {
			rendered = append(rendered, e.speaker+" "+e.text)
		} else {
			rendered = append(rendered, e.text)
		}
	}

	kept := make([]string, 0, len(rendered))
	total := 0
	for i := len(rendered) - 1; i >= 0; i-- {
		lineRunes := []rune(rendered[i])
		need := len(lineRunes)
		if len(kept) > 0 {
			need++
		}
		if total+need > maxRunes {
			if len(kept) == 0 {
				kept = append(kept, string(lineRunes[len(lineRunes)-maxRunes:]))
			}
			break
		}
		kept = append(kept, rendered[i])
		total += need
	}

	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	return strings.Join(kept, "\n")
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
