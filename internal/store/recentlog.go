package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	RecentLogMaxEntries = 500
	RecentLogTTL        = 15 * 24 * time.Hour
	RecentLogMaxRunes   = 2000
)

// RecentLogEntry stores a brief, redacted record of a recent polish or voice cleanup
// run for local troubleshooting and accidental-loss recovery.
type RecentLogEntry struct {
	Time   string `json:"time"`
	Mode   string `json:"mode"`            // "text" or "voice"
	Scene  string `json:"scene"`           // detected writing scene
	App    string `json:"app,omitempty"`   // process name only (no window title)
	Model  string `json:"model,omitempty"` // active model ID
	OCRMs  int64  `json:"ocrMs,omitempty"`
	LLMMs  int64  `json:"llmMs,omitempty"`
	Input  string `json:"input"`
	Output string `json:"output"`
	Error  string `json:"error,omitempty"`
}

var (
	sensitiveTitleKeywordRe = regexp.MustCompile(`(?i)\b(login|sign\s*in|signin|password|passwd|checkout|payment|billing|banking|wallet|seed\s*phrase|private\s*key|2fa|otp|auth|oauth)\b|登录|登入|密码|口令|支付|付款|收银台|网银|银行|钱包|助记词|私钥|身份验证|实名认证`)

	pemKeyRe         = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	jwtRe            = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`)
	bearerRe         = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._\-+/=]{12,}`)
	knownKeyRe       = regexp.MustCompile(`\b(?:sk-(?:proj-|ant-|live-|test-)?[A-Za-z0-9_-]{12,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|xox[baprs]-[A-Za-z0-9-]{12,}|AIza[0-9A-Za-z_-]{20,}|AKIA[0-9A-Z]{16}|LTAI[0-9A-Za-z]{12,})\b`)
	uuidKeyRe        = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`)
	credURLRe        = regexp.MustCompile(`https?://[^\s:/@]+:[^\s/@]+@[^\s]+`)
	sensitiveQueryRe = regexp.MustCompile(`(?i)([?&](?:token|access_token|refresh_token|key|api_key|apikey|secret|password|passwd|auth|session|sig|signature)=)[^&\s]+`)
	credKVEnRe       = regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|x-api-key|api[\s_-]?key|access[\s_-]?key|private[\s_-]?key|app[\s_-]?secret)(\s*[:=]\s*|\s+is\s+)([^\s,;，；。"'` + "`" + `]{4,})`)
	credKVZhRe       = regexp.MustCompile(`(密码|口令|私钥|助记词|密钥|授权码|激活码)(\s*(?:[:：=]|是|为)\s*|\s+)([A-Za-z0-9_\-\.\!\@\#\$\%\^\&\*]{4,})`)
	otpZhRe          = regexp.MustCompile(`(验证码|校验码|动态码|取件码|安全码)(\s*(?:[:：=]|是|为)?\s*)(\d{4,8})`)
	cnIDCardRe       = regexp.MustCompile(`(^|[^0-9A-Za-z])([1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx])($|[^0-9A-Za-z])`)
	cnPhoneRe        = regexp.MustCompile(`(^|[^0-9])(1[3-9]\d{9})($|[^0-9])`)
	bankCardRe       = regexp.MustCompile(`(^|[^0-9])((?:\d{4}[ -]?){3,4}\d{1,4})($|[^0-9])`)
	emailRe          = regexp.MustCompile(`\b[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}\b`)
	ipv4Re           = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\b`)
)

// IsSensitiveTitleForLog reports whether a window title indicates a login, payment,
// banking, or credential flow whose content should never be logged locally.
func IsSensitiveTitleForLog(windowTitle string) bool {
	return sensitiveTitleKeywordRe.MatchString(windowTitle)
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func passesLuhn(digits string) bool {
	n := len(digits)
	if n < 13 || n > 19 {
		return false
	}
	sum := 0
	alt := false
	for i := n - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return sum%10 == 0
}

// RedactSensitiveText masks API keys, tokens, passwords, OTP codes, ID cards,
// mobile phone numbers, bank cards, email addresses, credentialed URLs, and IPv4s
// before any text is written to local diagnostic or recent logs.
func RedactSensitiveText(s string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	out := pemKeyRe.ReplaceAllString(s, "[REDACTED_PRIVATE_KEY]")
	out = jwtRe.ReplaceAllString(out, "[REDACTED_JWT]")
	out = bearerRe.ReplaceAllString(out, "${1}[REDACTED_TOKEN]")
	out = knownKeyRe.ReplaceAllString(out, "[REDACTED_KEY]")
	out = uuidKeyRe.ReplaceAllString(out, "[REDACTED_UUID]")
	out = credURLRe.ReplaceAllString(out, "[REDACTED_URL]")
	out = sensitiveQueryRe.ReplaceAllString(out, "${1}[REDACTED]")
	out = credKVEnRe.ReplaceAllString(out, "${1}${2}[REDACTED]")
	out = credKVZhRe.ReplaceAllString(out, "${1}${2}[REDACTED]")
	out = otpZhRe.ReplaceAllString(out, "${1}${2}[REDACTED_OTP]")
	out = emailRe.ReplaceAllString(out, "[REDACTED_EMAIL]")
	out = cnIDCardRe.ReplaceAllString(out, "${1}[REDACTED_ID]${3}")
	out = bankCardRe.ReplaceAllStringFunc(out, func(m string) string {
		sub := bankCardRe.FindStringSubmatch(m)
		if len(sub) != 4 {
			return m
		}
		d := digitsOnly(sub[2])
		if len(d) >= 16 && len(d) <= 19 || passesLuhn(d) {
			return sub[1] + "[REDACTED_CARD]" + sub[3]
		}
		return m
	})
	out = cnPhoneRe.ReplaceAllString(out, "${1}[REDACTED_PHONE]${3}")
	out = ipv4Re.ReplaceAllString(out, "[REDACTED_IP]")
	return out
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// RecentLog manages a bounded, short-lived, redacted JSONL ring buffer on disk
// (max 500 entries, 15-day TTL, owner-only 0600 permissions).
type RecentLog struct {
	mu         sync.Mutex
	path       string
	maxEntries int
	ttl        time.Duration
	nowFunc    func() time.Time
}

func NewRecentLog(dataDir string) *RecentLog {
	return &RecentLog{
		path:       filepath.Join(dataDir, "logs", "recent.jsonl"),
		maxEntries: RecentLogMaxEntries,
		ttl:        RecentLogTTL,
		nowFunc:    time.Now,
	}
}

func (r *RecentLog) Path() string {
	return r.path
}

func (r *RecentLog) readValidLocked(now time.Time) []RecentLogEntry {
	raw, err := os.ReadFile(r.path)
	if err != nil {
		return nil
	}
	cutoff := now.Add(-r.ttl)
	var out []RecentLogEntry
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 16*1024), 512*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var item RecentLogEntry
		if json.Unmarshal(line, &item) != nil {
			continue
		}
		ts, err := time.Parse(time.RFC3339, item.Time)
		if err != nil || ts.Before(cutoff) {
			continue
		}
		out = append(out, item)
	}
	if len(out) > r.maxEntries {
		out = out[len(out)-r.maxEntries:]
	}
	return out
}

func (r *RecentLog) writeLocked(entries []RecentLogEntry) error {
	if len(entries) == 0 {
		err := os.Remove(r.path)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		return err
	}
	var buf bytes.Buffer
	for _, e := range entries {
		b, err := json.Marshal(e)
		if err != nil {
			continue
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return writeFileAtomic(r.path, buf.Bytes())
}

// Append redacts sensitive content, appends entry, enforces the 15-day TTL and
// 500-entry ring buffer cap, and writes atomically with 0600 permissions.
func (r *RecentLog) Append(entry RecentLogEntry) error {
	if r == nil || r.path == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.nowFunc()
	if strings.TrimSpace(entry.Time) == "" {
		entry.Time = now.Format(time.RFC3339)
	}
	entry.App = truncateRunes(RedactSensitiveText(strings.TrimSpace(entry.App)), 80)
	entry.Input = truncateRunes(RedactSensitiveText(entry.Input), RecentLogMaxRunes)
	entry.Output = truncateRunes(RedactSensitiveText(entry.Output), RecentLogMaxRunes)
	entry.Error = truncateRunes(RedactSensitiveText(entry.Error), 400)

	entries := r.readValidLocked(now)
	entries = append(entries, entry)
	if len(entries) > r.maxEntries {
		entries = entries[len(entries)-r.maxEntries:]
	}
	return r.writeLocked(entries)
}

// Prune drops entries older than TTL (and removes the file if none remain).
func (r *RecentLog) Prune() error {
	if r == nil || r.path == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, err := os.Stat(r.path); os.IsNotExist(err) {
		return nil
	}
	entries := r.readValidLocked(r.nowFunc())
	return r.writeLocked(entries)
}

// ReadAll returns the currently retained (unexpired) entries in chronological order.
func (r *RecentLog) ReadAll() []RecentLogEntry {
	if r == nil || r.path == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.readValidLocked(r.nowFunc())
}
