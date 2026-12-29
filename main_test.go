package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"hone/internal/uiapp"
)

func TestSettingsWindowDimensions(t *testing.T) {
	w, h, mw, mh := settingsWindowDimensions("windows")
	if w != 460 || h != 500 || mw != 420 || mh != 380 {
		t.Fatalf("windows dims = (%d,%d) min (%d,%d), want (460,500) min (420,380)", w, h, mw, mh)
	}
	w, h, mw, mh = settingsWindowDimensions("darwin")
	if w != 440 || h != 454 || mw != 400 || mh != 360 {
		t.Fatalf("darwin dims = (%d,%d) min (%d,%d), want (440,454) min (400,360)", w, h, mw, mh)
	}
}

func TestClassifyErrorAction(t *testing.T) {
	settingsCases := []string{
		"请先配置 API Key",
		"HTTP 401：API Key 无效或已过期，请核对后重试。",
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
		{"请先配置 API Key", "请先配置 API Key"},
		{"请先获取并选择可用模型", "请先选择模型"},
		{"HTTP 401：API Key 无效或已过期，请核对后重试。", "API Key 无效"},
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

func TestMigrateLegacyDataDir(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "hone-mygo")
	target := filepath.Join(root, "reword")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(legacy, "settings.json"), []byte(`{"theme":"dark"}`), 0o600)
	_ = os.WriteFile(filepath.Join(legacy, "recents.json"), []byte(`[{"id":"1"}]`), 0o600)

	migrateLegacyDataDir(target, legacy)

	raw, err := os.ReadFile(filepath.Join(target, "settings.json"))
	if err != nil || string(raw) != `{"theme":"dark"}` {
		t.Fatalf("settings.json not migrated: %q err=%v", string(raw), err)
	}
	rawR, err := os.ReadFile(filepath.Join(target, "recents.json"))
	if err != nil || string(rawR) != `[{"id":"1"}]` {
		t.Fatalf("recents.json not migrated: %q err=%v", string(rawR), err)
	}

	// Calling again when target already exists must NOT overwrite newer data.
	_ = os.WriteFile(filepath.Join(target, "settings.json"), []byte(`{"theme":"light"}`), 0o600)
	migrateLegacyDataDir(target, legacy)
	raw2, _ := os.ReadFile(filepath.Join(target, "settings.json"))
	if string(raw2) != `{"theme":"light"}` {
		t.Fatalf("migration overwrote existing target settings: %q", string(raw2))
	}
}
