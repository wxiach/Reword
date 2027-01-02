package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"reword/internal/osbridge"
	"reword/internal/store"
	"reword/internal/uiapp"
)

func TestFormatTargetAppContext(t *testing.T) {
	if got := formatTargetAppContext(&osbridge.TargetWindow{ProcessName: "msedge", WindowTitle: "Gmail - 写邮件"}); got != "msedge - Gmail - 写邮件" {
		t.Fatalf("unexpected combined target label: %q", got)
	}
	if got := formatTargetAppContext(&osbridge.TargetWindow{ProcessName: "Weixin", WindowTitle: "Weixin"}); got != "Weixin" {
		t.Fatalf("duplicate title should collapse: %q", got)
	}
	// Sensitive windows must omit WindowTitle.
	if got := formatTargetAppContext(&osbridge.TargetWindow{ProcessName: "msedge", WindowTitle: "密码 - InPrivate"}); got != "msedge" {
		t.Fatalf("sensitive window title must be redacted, got %q", got)
	}
}

func TestLogPolishDebugOptInAndZeroSecretLeak(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir, "windows", store.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	secretKey := "sk-super-secret-do-not-leak-9999"
	_, _ = st.UpdateAPIConfig(store.APIConfigPatch{APIKey: &secretKey})

	app := &rewordApp{st: st}
	logPath := filepath.Join(dir, "debug-polish.log")

	// Default (REWORD_DEBUG_LOG unset): must NOT write anything to disk.
	t.Setenv("REWORD_DEBUG_LOG", "")
	normalTarget := &osbridge.TargetWindow{ProcessName: "Weixin", WindowTitle: "群"}
	app.logPolishDebug("text", normalTarget, "Weixin - 群", "ctx", "in", "out", "deepseek-flash", 120, 450, nil)
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("debug log must not be created when REWORD_DEBUG_LOG is unset, err=%v", err)
	}

	// Enabled (REWORD_DEBUG_LOG=1): sensitive targets (password managers, terminals, payment/login) must still be skipped.
	t.Setenv("REWORD_DEBUG_LOG", "1")
	sensitiveTarget := &osbridge.TargetWindow{ProcessName: "msedge", WindowTitle: "银行登录 - Microsoft Edge"}
	app.logPolishDebug("text", sensitiveTarget, "msedge", "ctx", "secret-in", "secret-out", "deepseek-flash", 10, 20, nil)
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("debug log must skip sensitive targets even when REWORD_DEBUG_LOG=1, err=%v", err)
	}

	// Enabled on normal target: writes entry with scene/timings and NEVER leaks API key.
	docTarget := &osbridge.TargetWindow{ProcessName: "WINWORD", WindowTitle: "复盘.docx"}
	app.logPolishDebug("voice", docTarget, "WINWORD - 复盘.docx", "上文", "原文", "结果", "deepseek-flash", 180, 620, nil)
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("expected debug log written when enabled: %v", err)
	}
	text := string(raw)
	for _, want := range []string{"[voice]", "scene=doc", "model=deepseek-flash", "ocr_ms=180", "llm_ms=620", "WINWORD - 复盘.docx", "原文", "结果"} {
		if !strings.Contains(text, want) {
			t.Fatalf("debug log missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, secretKey) {
		t.Fatalf("debug log leaked API key!")
	}
}

func TestRecordRecentPolishSkipsSensitiveTargetsAndOmitsWindowTitle(t *testing.T) {
	dir := t.TempDir()
	rl := store.NewRecentLog(dir)
	app := &rewordApp{recentLog: rl}

	// Sensitive targets (password manager, terminal, incognito, payment/login title) must NOT be logged at all.
	for _, tgt := range []*osbridge.TargetWindow{
		{ProcessName: "1Password", WindowTitle: "1Password"},
		{ProcessName: "WindowsTerminal", WindowTitle: "PowerShell"},
		{ProcessName: "msedge", WindowTitle: "银行登录 - Microsoft Edge"},
		{ProcessName: "chrome", WindowTitle: "Checkout - Payment"},
	} {
		app.recordRecentPolish("voice", tgt, formatTargetAppContext(tgt), "我的密码是 Secret999", "我的密码是 Secret999", "deepseek-flash", 0, 500, nil)
	}
	if _, err := os.Stat(rl.Path()); !os.IsNotExist(err) {
		t.Fatalf("sensitive targets must never create recent.jsonl, err=%v", err)
	}

	// Normal target logs ProcessName + scene + redacted text, and NEVER stores WindowTitle (contact/doc name).
	normal := &osbridge.TargetWindow{ProcessName: "Weixin", WindowTitle: "张经理（私聊）"}
	app.recordRecentPolish("voice", normal, formatTargetAppContext(normal), "联系我 13800138000", "联系我 13800138000", "deepseek-flash", 100, 400, nil)

	raw, err := os.ReadFile(rl.Path())
	if err != nil {
		t.Fatalf("expected recent.jsonl for normal target: %v", err)
	}
	text := string(raw)
	if strings.Contains(text, "张经理") {
		t.Fatalf("recent.jsonl must not store raw WindowTitle: %s", text)
	}
	if strings.Contains(text, "13800138000") || !strings.Contains(text, "[REDACTED_PHONE]") {
		t.Fatalf("recent.jsonl must redact phone number: %s", text)
	}
	if !strings.Contains(text, `"app":"Weixin"`) || !strings.Contains(text, `"scene":"chat"`) {
		t.Fatalf("recent.jsonl missing app/scene metadata: %s", text)
	}
}

func TestClassifyErrorAction(t *testing.T) {
	settingsCases := []string{
		"请先配置 API 密钥",
		"HTTP 401：API 密钥无效或已过期，请核对后重试。",
		"HTTP 402：账户余额或额度不足，请检查服务商后台。",
		"HTTP 403：账号无权访问该模型，请检查服务商权限。",
		"HTTP 404：该模型暂不可用，请切换其他模型。",
		"该模型暂不可用，请切换其他模型。",
		"请求失败，请检查模型设置。",
		"请先获取并选择可用模型",
	}
	for _, msg := range settingsCases {
		if got := classifyErrorAction(msg); got != uiapp.HudActionSettings {
			t.Errorf("classifyErrorAction(%q) = %q, want settings", msg, got)
		}
	}

	retryCases := []string{
		"HTTP 429：请求过于频繁，请稍等几秒再试。",
		"HTTP 502：模型服务端暂时异常，请稍后重试。",
		"请求超时，请检查网络后重试。",
		"无法连接模型服务，请检查网络或代理设置。",
	}
	for _, msg := range retryCases {
		if got := classifyErrorAction(msg); got != uiapp.HudActionRetry {
			t.Errorf("classifyErrorAction(%q) = %q, want retry", msg, got)
		}
	}
}

func TestShortenHudError(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"请先开启 macOS 辅助功能权限", "需开启辅助功能"},
		{"请先在语音转文字中配置火山引擎密钥", "请先配置火山密钥"},
		{"请先在润色模型中配置 DeepSeek 密钥", "请先配置 DeepSeek 密钥"},
		{"无法打开麦克风（错误码 2），请检查音频设备", "无法打开麦克风"},
		{"请先配置 API 密钥", "请先配置密钥"},
		{"请先获取并选择可用模型", "请先选择模型"},
		{"HTTP 401：API 密钥无效或已过期，请核对后重试。", "密钥无效"},
		{"HTTP 401：火山引擎 语音密钥无效或未授权，请检查配置。", "密钥无效"},
		{"HTTP 402：账户余额或额度不足，请检查服务商后台。", "账户余额不足"},
		{"HTTP 403：账号无权访问该模型，请检查服务商权限。", "无权访问该模型"},
		{"HTTP 404：该模型暂不可用，请切换其他模型。", "当前模型不可用"},
		{"HTTP 429：请求过于频繁，请稍等几秒再试。", "请求过于频繁"},
		{"HTTP 502：模型服务端暂时异常，请稍后重试。", "模型服务异常"},
		{"无法连接本机 Ollama 服务，请确认 Ollama 已启动。", "未连接到 Ollama"},
		{"请求超时，请检查网络后重试。", "请求超时"},
		{"无法连接模型服务，请检查网络或代理设置。", "网络连接失败"},
		{"模型返回了空内容，请稍后重试。", "未返回有效内容"},
		{"请求失败：upstream bad gateway。", "upstream bad ga…"},
		{"", "请求失败"},
	}
	for _, tc := range cases {
		if got := shortenHudError(tc.in); got != tc.want {
			t.Errorf("shortenHudError(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatSecretError(t *testing.T) {
	if got := formatSecretError(nil); got != "" {
		t.Fatalf("expected empty for nil, got %q", got)
	}
	if got := formatSecretError(errors.New("permission denied")); !strings.Contains(got, "permission denied") {
		t.Fatalf("unexpected secret error msg: %q", got)
	}
}

func TestSelectHudDisplay(t *testing.T) {
	displays := []mygo.Display{
		{
			ID:       101,
			Primary:  true,
			Bounds:   mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1080},
			WorkArea: mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1040},
		},
		{
			ID:       202,
			Bounds:   mygo.Rectangle{X: 3840, Y: 0, Width: 1920, Height: 1080},
			WorkArea: mygo.Rectangle{X: 3840, Y: 0, Width: 1920, Height: 1040},
		},
	}

	// 1. Exact DisplayID wins regardless of cursor position.
	got := selectHudDisplay(&hudAnchor{DisplayID: 202, Point: mygo.Point{X: 100, Y: 100}, HasPoint: true}, displays, mygo.Point{X: 10, Y: 10})
	if got.ID != 202 {
		t.Fatalf("expected DisplayID 202, got %d", got.ID)
	}

	// 2. DIP anchor fallback selects Monitor 1 for (1600, 900) even when cursor is on Monitor 2.
	got = selectHudDisplay(&hudAnchor{Point: mygo.Point{X: 1600, Y: 900}, HasPoint: true}, displays, mygo.Point{X: 4500, Y: 500})
	if got.ID != 101 {
		t.Fatalf("expected DisplayID 101 via DIP anchor, got %d", got.ID)
	}

	// 3. Nil anchor falls back to cursor display.
	got = selectHudDisplay(nil, displays, mygo.Point{X: 4500, Y: 500})
	if got.ID != 202 {
		t.Fatalf("expected DisplayID 202 via cursor fallback, got %d", got.ID)
	}
}
