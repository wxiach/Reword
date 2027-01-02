package uiapp

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"reword/internal/asr"
	"reword/internal/audio"
	"reword/internal/providers"
	"reword/internal/store"
)

func hasExactText(texts []string, want string) bool {
	for _, s := range texts {
		if s == want {
			return true
		}
	}
	return false
}

func TestSettingsViewWin11AndMacOS(t *testing.T) {
	initial := store.Settings{
		Shortcut:      "double:ctrl",
		Theme:         store.ThemeDark,
		LaunchAtLogin: false,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
			Model:      "deepseek-chat",
			Models:     []string{"deepseek-chat", "deepseek-reasoner"},
			HasAPIKey:  true,
			APIKeyHint: "sk-4••••c96f",
			ConfiguredProviders: map[providers.ProviderID]bool{
				providers.ProviderDeepSeek: true,
				providers.ProviderOpenAI:   true,
			},
		},
	}

	var switchedTo []providers.ProviderID
	ctrl := NewSettingsController("windows", initial)
	ctrl.Dark = true
	ctrl.APIKey.Notice = &KeyNotice{Text: "已保存"}
	ctrl.Callbacks.OnProviderChange = func(id providers.ProviderID) {
		switchedTo = append(switchedTo, id)
		ctrl.Settings.API.ProviderID = id
	}

	// 1. Main Settings page exposes summary entries and hides inline API key inputs.
	tt := ui.NewTester(ctrl.View, 460, 524)
	texts := tt.Texts()
	for _, want := range []string{"辞达", "润色快捷键", "双击 Ctrl", "语音输入快捷键", "润色模型", "DeepSeek · deepseek-chat", "语音转文字", "读取当前窗口文字", "外观", "开机启动", "关于"} {
		if !hasExactText(texts, want) {
			t.Fatalf("Win11 main settings missing %q in %v", want, texts)
		}
	}
	for _, unwanted := range []string{"API 密钥", "sk-4••••c96f"} {
		if hasExactText(texts, unwanted) {
			t.Fatalf("Win11 main settings should not expose %q, got %v", unwanted, texts)
		}
	}

	// 2. Click 润色模型 summary row -> navigates cleanly into PageModel sub-page.
	if err := tt.Click("润色模型"); err != nil {
		t.Fatalf("click 润色模型 summary row failed: %v", err)
	}
	if ctrl.Page != PageModel {
		t.Fatalf("expected PageModel after clicking 模型, got %v", ctrl.Page)
	}
	tt.Frame()
	modelTexts := tt.Texts()
	for _, want := range []string{"模型", "服务商", "DeepSeek", "OpenAI", "通义千问", "OpenRouter", "Ollama", "API 密钥", "已保存", "deepseek-chat"} {
		if !hasExactText(modelTexts, want) {
			t.Fatalf("Win11 Model sub-page missing %q in %v", want, modelTexts)
		}
	}

	// Verify PageModel vertical order: 服务商 pills -> API 密钥 -> 模型 selector.
	rProvider, ok1 := tt.Find("服务商")
	rKey, ok2 := tt.Find("API 密钥")
	rModel, ok3 := tt.Find("deepseek-chat")
	if !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing PageModel sections: provider=%v key=%v model=%v", ok1, ok2, ok3)
	}
	if !(rProvider.Y < rKey.Y && rKey.Y < rModel.Y) {
		t.Fatalf("expected vertical order 服务商(%.1f) < API 密钥(%.1f) < model(%.1f)", rProvider.Y, rKey.Y, rModel.Y)
	}

	// Verify full-width key input spans well beyond 250 DIPs and sits cleanly below API 密钥 label.
	if rKeyBox, ok := tt.Find("sk-4••••c96f"); ok && rKeyBox.W < 250 {
		t.Fatalf("expected full-width key input (>250 DIPs), got %.1f", rKeyBox.W)
	}
	if rInput, okI := tt.Find("sk-4••••c96f"); okI && rInput.Y <= rKey.Y {
		t.Fatalf("expected key input (Y=%.1f) below API 密钥 label (Y=%.1f)", rInput.Y, rKey.Y)
	}

	// 3. Clicking Ollama provider pill invokes OnProviderChange and hides API 密钥 block.
	if err := tt.Click("Ollama"); err != nil {
		t.Fatalf("click Ollama pill failed: %v", err)
	}
	if len(switchedTo) != 1 || switchedTo[0] != providers.ProviderOllama {
		t.Fatalf("expected OnProviderChange(ollama), got %v", switchedTo)
	}
	ctrl.Settings.API.Model = "qwen3:8b"
	ctrl.Settings.API.Models = []string{"qwen3:8b", "deepseek-r1:8b"}
	tt.Frame()
	if hasExactText(tt.Texts(), "API 密钥") {
		t.Fatalf("Ollama should hide API 密钥 block, got texts=%v", tt.Texts())
	}

	// Clicking 返回设置 returns cleanly to PageSettings showing Ollama summary.
	if err := tt.Click("返回设置"); err != nil {
		t.Fatalf("click 返回设置 from PageModel failed: %v", err)
	}
	if ctrl.Page != PageSettings {
		t.Fatalf("expected PageSettings after clicking 返回设置, got %v", ctrl.Page)
	}
	tt.Frame()
	if !hasExactText(tt.Texts(), "Ollama · qwen3:8b") {
		t.Fatalf("expected main page summary Ollama · qwen3:8b, got %v", tt.Texts())
	}

	// 4. macOS adds 辅助功能 row (granted + ungranted button) and unconfigured summary pill on main page.
	a11yOpened := false
	macCtrl := NewSettingsController("darwin", store.Settings{
		Shortcut: "double:alt",
		Theme:    store.ThemeLight,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
		},
	})
	macCtrl.AccessibilityGranted = true
	macCtrl.Callbacks.OnOpenAccessibility = func() { a11yOpened = true }
	ttMac := ui.NewTester(macCtrl.View, 440, 510)
	if hasExactText(ttMac.Texts(), "辞达") {
		t.Fatalf("macOS main settings should use a clean title-free top bar, got %v", ttMac.Texts())
	}
	if !hasExactText(ttMac.Texts(), "辅助功能") || !hasExactText(ttMac.Texts(), "已授权") {
		t.Fatalf("macOS granted settings missing 辅助功能/已授权: %v", ttMac.Texts())
	}
	if !hasExactText(ttMac.Texts(), "DeepSeek · 未配置密钥") {
		t.Fatalf("unconfigured macOS main page should show DeepSeek · 未配置密钥, got %v", ttMac.Texts())
	}
	macCtrl.AccessibilityGranted = false
	ttMac.Frame()
	if err := ttMac.Click("去授权"); err != nil {
		t.Fatalf("click 去授权 failed: %v", err)
	}
	if !a11yOpened {
		t.Fatal("expected clicking 去授权 to invoke OnOpenAccessibility")
	}

	// macOS Model sub-page back button clears traffic lights with breathing room (X >= 92) and shows 请先填写密钥.
	if err := ttMac.Click("润色模型"); err != nil {
		t.Fatalf("macOS click 润色模型 failed: %v", err)
	}
	if macCtrl.Page != PageModel {
		t.Fatalf("expected macOS PageModel, got %v", macCtrl.Page)
	}
	if rBack, ok := ttMac.Find("返回设置"); !ok || rBack.X < 92 {
		t.Fatalf("macOS Model back button must clear traffic lights (X>=92), ok=%v rect=%+v", ok, rBack)
	}
	if hasExactText(ttMac.Texts(), "设置") {
		t.Fatalf("macOS Model back button should be icon-only without 设置 text: %v", ttMac.Texts())
	}
	if !hasExactText(ttMac.Texts(), "请先填写密钥") {
		t.Fatalf("unconfigured macOS Model sub-page should show 请先填写密钥, got %v", ttMac.Texts())
	}
}

func TestKeyFirstModelDiscoveryStates(t *testing.T) {
	var refreshed []providers.ProviderID
	var pickedModel string

	ctrl := NewSettingsController("windows", store.Settings{
		Shortcut: "double:ctrl",
		Theme:    store.ThemeDark,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
			Model:      "",
			Models:     nil,
			HasAPIKey:  false,
		},
	})
	ctrl.Dark = true
	ctrl.Callbacks = SettingsCallbacks{
		OnRefreshModels: func(id providers.ProviderID) {
			refreshed = append(refreshed, id)
		},
		OnModelChange: func(m string) {
			pickedModel = m
			ctrl.Settings.API.Model = m
		},
	}
	ctrl.OpenModel(false)

	tt := ui.NewTester(ctrl.View, 420, 400)

	// State A: Cloud provider without key -> shows 请先填写密钥 and ZERO hardcoded fake models.
	if !hasExactText(tt.Texts(), "请先填写密钥") {
		t.Fatalf("State A expected 请先填写密钥, got %v", tt.Texts())
	}
	for _, fake := range []string{"deepseek-chat", "deepseek-reasoner", "gpt-4.1-mini", "qwen-plus"} {
		if hasExactText(tt.Texts(), fake) {
			t.Fatalf("State A must not display hardcoded model %q, got %v", fake, tt.Texts())
		}
	}

	// State B: Key entered & fetching models -> shows 获取中…
	ctrl.Settings.API.HasAPIKey = true
	ctrl.Settings.API.APIKeyHint = "sk-4••••c96f"
	ctrl.FetchingModels = true
	tt.Frame()
	if !hasExactText(tt.Texts(), "获取中…") {
		t.Fatalf("State B expected 获取中…, got %v", tt.Texts())
	}

	// State C (Cloud): Key saved, fetch returned empty -> shows clickable 获取模型列表.
	ctrl.FetchingModels = false
	tt.Frame()
	if !hasExactText(tt.Texts(), "获取模型列表") {
		t.Fatalf("State C (cloud) expected 获取模型列表, got %v", tt.Texts())
	}
	if err := tt.Click("获取模型列表"); err != nil {
		t.Fatalf("click 获取模型列表 failed: %v", err)
	}
	if len(refreshed) != 1 || refreshed[0] != providers.ProviderDeepSeek {
		t.Fatalf("expected OnRefreshModels(deepseek), got %v", refreshed)
	}

	// State D: Real models arrive -> dropdown unlocks, header refresh button works, and lists ONLY real fetched models.
	ctrl.Settings.API.Models = []string{"deepseek-chat", "deepseek-reasoner"}
	ctrl.Settings.API.Model = "deepseek-chat"
	tt.Frame()
	if err := tt.Click("刷新模型列表"); err != nil {
		t.Fatalf("click 刷新模型列表 header button failed: %v", err)
	}
	if len(refreshed) != 2 || refreshed[1] != providers.ProviderDeepSeek {
		t.Fatalf("expected header refresh to call OnRefreshModels(deepseek), got %v", refreshed)
	}
	if err := tt.Click("deepseek-chat"); err != nil {
		t.Fatalf("open unlocked model dropdown failed: %v", err)
	}
	if err := tt.Click("deepseek-reasoner"); err != nil {
		t.Fatalf("select deepseek-reasoner failed: %v", err)
	}
	if pickedModel != "deepseek-reasoner" {
		t.Fatalf("expected OnModelChange(deepseek-reasoner), got %q", pickedModel)
	}

	// Ollama empty -> hides API 密钥 and shows clickable 未检测到模型 · 重试.
	ctrl.Settings.API.ProviderID = providers.ProviderOllama
	ctrl.Settings.API.HasAPIKey = false
	ctrl.Settings.API.Model = ""
	ctrl.Settings.API.Models = nil
	tt.Frame()
	if hasExactText(tt.Texts(), "API 密钥") {
		t.Fatalf("Ollama must hide API 密钥 block, got %v", tt.Texts())
	}
	if !hasExactText(tt.Texts(), "未检测到模型 · 重试") {
		t.Fatalf("Ollama empty expected 未检测到模型 · 重试, got %v", tt.Texts())
	}
	if err := tt.Click("未检测到模型 · 重试"); err != nil {
		t.Fatalf("click 未检测到模型 · 重试 failed: %v", err)
	}
	if len(refreshed) != 3 || refreshed[2] != providers.ProviderOllama {
		t.Fatalf("expected OnRefreshModels(ollama), got %v", refreshed)
	}

	// Ollama populated -> shows real installed local models.
	ctrl.Settings.API.Models = []string{"qwen3:8b", "deepseek-r1:8b"}
	ctrl.Settings.API.Model = "qwen3:8b"
	tt.Frame()
	if !hasExactText(tt.Texts(), "qwen3:8b") {
		t.Fatalf("Ollama populated expected qwen3:8b, got %v", tt.Texts())
	}
}

func TestAPIKeyEyeToggleClearAndUndo(t *testing.T) {
	initial := store.Settings{
		Shortcut: "double:ctrl",
		Theme:    store.ThemeDark,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
			Model:      "deepseek-chat",
			Models:     []string{"deepseek-chat", "deepseek-reasoner"},
			HasAPIKey:  true,
			APIKeyHint: "sk-4••••c96f",
		},
	}

	var commits []struct {
		key  string
		skip bool
	}
	cleared := 0
	undone := 0
	revealed := 0

	ctrl := NewSettingsController("windows", initial)
	ctrl.Dark = true
	ctrl.Callbacks = SettingsCallbacks{
		OnRevealAPIKey: func(pid providers.ProviderID) string {
			revealed++
			return "sk-secret-value-c96f"
		},
		OnCommitAPIKey: func(pid providers.ProviderID, model, rawKey string, skipVerify bool) {
			commits = append(commits, struct {
				key  string
				skip bool
			}{rawKey, skipVerify})
		},
		OnClearAPIKey: func(pid providers.ProviderID) {
			cleared++
			ctrl.Settings.API.HasAPIKey = false
			ctrl.Settings.API.APIKeyHint = ""
			ctrl.Settings.API.Model = ""
			ctrl.Settings.API.Models = nil
			ctrl.ResetKeyEditor()
			ctrl.APIKey.Notice = &KeyNotice{Text: "已清除", CanUndoKey: true}
		},
		OnUndoClearAPIKey: func() {
			undone++
			ctrl.Settings.API.HasAPIKey = true
			ctrl.Settings.API.APIKeyHint = "sk-4••••c96f"
			ctrl.Settings.API.Model = "deepseek-chat"
			ctrl.Settings.API.Models = []string{"deepseek-chat", "deepseek-reasoner"}
			ctrl.APIKey.Notice = &KeyNotice{Text: "已恢复"}
		},
	}
	ctrl.OpenModel(false)

	tt := ui.NewTester(ctrl.View, 420, 400)

	// 1. Click eye on saved key -> reveals saved key cleanly without premature commit.
	if err := tt.Click("显示密钥"); err != nil {
		t.Fatalf("click 显示密钥 failed: %v", err)
	}
	if revealed != 1 || !ctrl.APIKey.Visible || ctrl.APIKey.Mode != KeyEditorRevealed || ctrl.APIKey.Draft != "sk-secret-value-c96f" {
		t.Fatalf("after reveal: revealed=%d visible=%v mode=%v draft=%q", revealed, ctrl.APIKey.Visible, ctrl.APIKey.Mode, ctrl.APIKey.Draft)
	}
	if len(commits) != 0 {
		t.Fatalf("revealing saved key must not commit, got %+v", commits)
	}

	// 2. Click eye again while focused -> hides saved key cleanly (FocusLeft must NOT race!).
	if err := tt.Click("隐藏密钥"); err != nil {
		t.Fatalf("click 隐藏密钥 failed: %v", err)
	}
	if ctrl.APIKey.Visible || ctrl.APIKey.Mode != KeyEditorIdle || ctrl.APIKey.Draft != "" {
		t.Fatalf("after hide: visible=%v mode=%v draft=%q", ctrl.APIKey.Visible, ctrl.APIKey.Mode, ctrl.APIKey.Draft)
	}
	if len(commits) != 0 {
		t.Fatalf("hiding saved key must not commit, got %+v", commits)
	}

	// 3. Focus input, then click inline clear × button -> must NOT vanish on PointerDown!
	ctrl.FocusAPIKey()
	tt.Frame()
	if err := tt.Click("清除密钥"); err != nil {
		t.Fatalf("click 清除密钥 while focused failed: %v", err)
	}
	if cleared != 1 {
		t.Fatalf("expected OnClearAPIKey count=1, got %d", cleared)
	}
	if !hasExactText(tt.Texts(), "已清除") || !hasExactText(tt.Texts(), "撤销") || !hasExactText(tt.Texts(), "请先填写密钥") {
		t.Fatalf("expected inline 已清除 · 撤销 notice and locked model block, got %v", tt.Texts())
	}

	// 4. Click inline 撤销 -> restores key & models.
	if err := tt.Click("撤销"); err != nil {
		t.Fatalf("click 撤销 failed: %v", err)
	}
	if undone != 1 || !hasExactText(tt.Texts(), "deepseek-chat") {
		t.Fatalf("expected OnUndoClearAPIKey count=1 and restored model, got undone=%d texts=%v", undone, tt.Texts())
	}

	// 5. Type a new draft key, toggle eye while focused -> must NOT submit on eye click!
	ctrl.FocusAPIKey()
	tt.Frame()
	tt.Type("sk-fresh-key-9999")
	if ctrl.APIKey.Mode != KeyEditorEditing || ctrl.APIKey.Draft != "sk-fresh-key-9999" {
		t.Fatalf("expected dirty draft, got mode=%v draft=%q", ctrl.APIKey.Mode, ctrl.APIKey.Draft)
	}
	if err := tt.Click("显示密钥"); err != nil {
		t.Fatalf("click 显示密钥 while typing failed: %v", err)
	}
	if !ctrl.APIKey.Visible || len(commits) != 0 {
		t.Fatalf("toggling eye while typing must keep draft visible without committing: visible=%v commits=%+v", ctrl.APIKey.Visible, commits)
	}
	// Clicking outside key-box now blurs and commits once.
	if err := tt.Click("DeepSeek"); err != nil {
		t.Fatalf("click outside key-box failed: %v", err)
	}
	if len(commits) != 1 || commits[0].key != "sk-fresh-key-9999" || commits[0].skip {
		t.Fatalf("expected single blur commit of sk-fresh-key-9999 (skip=false), got %+v", commits)
	}
}

func TestAPIKeyVerifyErrorAndForceSave(t *testing.T) {
	initial := store.Settings{
		Shortcut: "double:ctrl",
		Theme:    store.ThemeDark,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
		},
	}

	var gotKey string
	var gotSkip bool
	commitCount := 0

	ctrl := NewSettingsController("windows", initial)
	ctrl.Callbacks.OnCommitAPIKey = func(pid providers.ProviderID, model, rawKey string, skipVerify bool) {
		commitCount++
		gotKey = rawKey
		gotSkip = skipVerify
	}
	ctrl.OpenModel(false)

	ctrl.APIKey.Draft = "sk-force-save-test"
	ctrl.APIKey.Mode = KeyEditorEditing
	ctrl.APIKey.VerifyError = "HTTP 401：API Key 无效或已过期，请前往服务商控制台确认密钥权限、余额以及网络代理配置后重试。"
	tt := ui.NewTester(ctrl.View, 460, 524)

	// VerifyError sits directly underneath API 密钥 and ABOVE 模型.
	rKey, okK := tt.Find("API 密钥")
	rForce, okF := tt.Find("仍要保存")
	rModel, okM := tt.Find("请先填写密钥")
	if !okK || !okF || !okM || !(rKey.Y < rForce.Y && rForce.Y < rModel.Y) {
		t.Fatalf("expected API 密钥(%.1f) < VerifyError/仍要保存(%.1f) < 模型(%.1f)", rKey.Y, rForce.Y, rModel.Y)
	}

	ctrl.FocusAPIKey()
	tt.Frame()

	// Clicking 仍要保存 while input is focused must call skipVerify=true ONLY (no blur verify race).
	if err := tt.Click("仍要保存"); err != nil {
		t.Fatalf("click 仍要保存 failed: %v", err)
	}
	if commitCount != 1 || !gotSkip || gotKey != "sk-force-save-test" {
		t.Fatalf("force save: count=%d skip=%v key=%q, want count=1 skip=true key=sk-force-save-test", commitCount, gotSkip, gotKey)
	}
}

func TestShortcutRecorderEscapeBackspaceDoubleTapAndCombo(t *testing.T) {
	initial := store.Settings{
		Shortcut: "double:ctrl",
		Theme:    store.ThemeDark,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
		},
	}

	var changes []string
	var recStates []bool
	hidden := 0

	ctrl := NewSettingsController("windows", initial)
	ctrl.Callbacks = SettingsCallbacks{
		OnShortcutChange: func(acc string) {
			changes = append(changes, acc)
			ctrl.Settings.Shortcut = acc
		},
		OnRecordingChange: func(rec bool) {
			recStates = append(recStates, rec)
		},
		OnHideWindow: func() {
			hidden++
		},
	}

	tt := ui.NewTester(ctrl.View, 460, 524)

	// Click shortcut field directly -> enters recording mode (no dropdown menu).
	if err := tt.Click("双击 Ctrl"); err != nil {
		t.Fatalf("click shortcut trigger failed: %v", err)
	}
	if !hasExactText(tt.Texts(), "按键录入中…") {
		t.Fatalf("expected 按键录入中…, got %v", tt.Texts())
	}

	// Escape cancels recording WITHOUT hiding Settings window.
	tt.Key(0, ui.KeyEscape)
	if hasExactText(tt.Texts(), "按键录入中…") {
		t.Fatal("Escape should exit recording mode")
	}
	if hidden != 0 {
		t.Fatalf("Escape during recording must not hide window, hidden=%d", hidden)
	}

	// Backspace clears shortcut.
	ctrl.SetRecording(true)
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	if len(changes) != 1 || changes[0] != "" {
		t.Fatalf("Backspace should clear shortcut, got %v", changes)
	}

	// Double-tap Left Alt within 450ms commits side-agnostic double:alt.
	ctrl.SetRecording(true)
	tt.Frame()
	tt.CodeDown(ui.Alt, ui.CodeAltLeft)
	tt.CodeUp(0, ui.CodeAltLeft)
	tt.Advance(140 * time.Millisecond)
	tt.CodeDown(ui.Alt, ui.CodeAltLeft)
	tt.CodeUp(0, ui.CodeAltLeft)
	if len(changes) != 2 || changes[1] != "double:alt" {
		t.Fatalf("double-tap Left Alt expected double:alt, got %v", changes)
	}

	// Double-tap Left Ctrl then Right Ctrl within 450ms commits side-agnostic double:ctrl.
	ctrl.SetRecording(true)
	tt.Frame()
	tt.CodeDown(ui.Ctrl, ui.CodeControlLeft)
	tt.CodeUp(0, ui.CodeControlLeft)
	tt.Advance(140 * time.Millisecond)
	tt.CodeDown(ui.Ctrl, ui.CodeControlRight)
	tt.CodeUp(0, ui.CodeControlRight)
	if len(changes) != 3 || changes[2] != "double:ctrl" {
		t.Fatalf("double-tap Left+Right Ctrl expected double:ctrl, got %v", changes)
	}

	// Slow modifier taps (>450ms apart) must NOT trigger double-tap.
	ctrl.SetRecording(true)
	tt.Frame()
	tt.CodeDown(ui.Ctrl, ui.CodeControlLeft)
	tt.CodeUp(0, ui.CodeControlLeft)
	tt.Advance(600 * time.Millisecond)
	tt.CodeDown(ui.Ctrl, ui.CodeControlLeft)
	tt.CodeUp(0, ui.CodeControlLeft)
	if len(changes) != 3 {
		t.Fatalf("slow double-tap must not commit, got %v", changes)
	}
	// Combo Alt+Q while still recording commits Alt+Q.
	tt.Key(ui.Alt, ui.KeyQ)
	if len(changes) != 4 || changes[3] != "Alt+Q" {
		t.Fatalf("combo Alt+Q expected Alt+Q, got %v", changes)
	}
	if len(recStates) < 4 || recStates[len(recStates)-1] != false {
		t.Fatalf("unexpected OnRecordingChange transitions: %v", recStates)
	}
}

func TestDropdownSelectionScrollAndEscape(t *testing.T) {
	var remote []string
	for i := 1; i <= 15; i++ {
		remote = append(remote, "remote-model-"+string(rune('a'+i-1)))
	}

	initial := store.Settings{
		Shortcut: "double:ctrl",
		Theme:    store.ThemeDark,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
			Model:      "remote-model-a",
			Models:     remote,
			HasAPIKey:  true,
			APIKeyHint: "sk-4••••c96f",
		},
	}

	openCalled := 0
	var selectedModel string
	hidden := 0

	ctrl := NewSettingsController("windows", initial)
	ctrl.Callbacks = SettingsCallbacks{
		OnModelDropdownOpen: func(id providers.ProviderID) { openCalled++ },
		OnModelChange: func(m string) {
			selectedModel = m
			ctrl.Settings.API.Model = m
		},
		OnHideWindow: func() { hidden++ },
	}
	ctrl.OpenModel(false)

	tt := ui.NewTester(ctrl.View, 420, 400)

	// Open model dropdown -> Escape closes dropdown ONLY without leaving PageModel or hiding window.
	if err := tt.Click("remote-model-a"); err != nil {
		t.Fatalf("open model menu failed: %v", err)
	}
	if !ctrl.ModelMenuOpen || openCalled != 1 {
		t.Fatalf("expected model menu open and OnModelDropdownOpen=1, open=%v calls=%d", ctrl.ModelMenuOpen, openCalled)
	}
	tt.Key(0, ui.KeyEscape)
	if ctrl.ModelMenuOpen || ctrl.Page != PageModel || hidden != 0 {
		t.Fatalf("Escape should close dropdown without leaving PageModel or hiding window: open=%v page=%v hidden=%d", ctrl.ModelMenuOpen, ctrl.Page, hidden)
	}

	// Open again and select the 15th scrolled model via keyboard End + Enter.
	if err := tt.Click("remote-model-a"); err != nil {
		t.Fatalf("reopen model menu failed: %v", err)
	}
	tt.Key(0, ui.KeyEnd)
	tt.Key(0, ui.KeyEnter)
	if ctrl.ModelMenuOpen || selectedModel != "remote-model-o" {
		t.Fatalf("expected selecting last scrolled model remote-model-o, open=%v selected=%q", ctrl.ModelMenuOpen, selectedModel)
	}
}

func TestModelSubpageEscapeAndDirectOpen(t *testing.T) {
	initial := store.Settings{
		Shortcut: "double:ctrl",
		Theme:    store.ThemeDark,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
			Model:      "deepseek-chat",
			Models:     []string{"deepseek-chat", "deepseek-reasoner"},
			HasAPIKey:  true,
			APIKeyHint: "sk-4••••c96f",
		},
	}

	hidden := 0
	ctrl := NewSettingsController("windows", initial)
	ctrl.Callbacks.OnHideWindow = func() { hidden++ }
	tt := ui.NewTester(ctrl.View, 420, 400)

	// 1. Navigating from Settings -> Model sub-page: Escape while key focused cancels key edit first,
	//    next Escape returns to PageSettings without hiding window.
	if err := tt.Click("润色模型"); err != nil {
		t.Fatalf("click 润色模型 failed: %v", err)
	}
	if ctrl.Page != PageModel {
		t.Fatalf("expected PageModel, got %v", ctrl.Page)
	}
	ctrl.FocusAPIKey()
	tt.Frame()
	tt.Type("sk-draft-cancel")
	tt.Key(0, ui.KeyEscape)
	if ctrl.Page != PageModel || ctrl.APIKey.Draft != "" || hidden != 0 {
		t.Fatalf("first Escape while key focused should clear draft and stay on PageModel: page=%v draft=%q hidden=%d", ctrl.Page, ctrl.APIKey.Draft, hidden)
	}
	tt.Key(0, ui.KeyEscape)
	if ctrl.Page != PageSettings || hidden != 0 {
		t.Fatalf("second Escape from non-direct PageModel should return to PageSettings: page=%v hidden=%d", ctrl.Page, hidden)
	}

	// 2. Direct open (e.g. HUD "去设置" / first launch) -> Escape hides window instead of returning.
	ctrl.OpenModel(true)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if hidden != 1 {
		t.Fatalf("Escape from direct PageModel should hide window, hidden=%d", hidden)
	}

	// 3. FocusAPIKey from PageSettings automatically opens PageModel.
	ctrl.BackToSettings()
	tt.Frame()
	ctrl.FocusAPIKey()
	tt.Frame()
	if ctrl.Page != PageModel {
		t.Fatalf("FocusAPIKey should open PageModel, got %v", ctrl.Page)
	}
}

func TestHudViewStatesCallbacksAndEstimatedWidth(t *testing.T) {
	canceled, retried, openedSettings, openedA11y, dismissed := 0, 0, 0, 0, 0
	hud := &HudController{
		Platform: "windows",
		Dark:     false,
		State: HudState{
			Kind: HudDone,
		},
		Callbacks: HudCallbacks{
			OnCancel:            func() { canceled++ },
			OnRetry:             func() { retried++ },
			OnOpenSettings:      func() { openedSettings++ },
			OnOpenAccessibility: func() { openedA11y++ },
			OnDismiss:           func() { dismissed++ },
		},
	}

	tt := ui.NewTester(hud.View, 520, 76)
	// In-place polish done renders checkmark only (no "已润色" or "撤销" text).
	if len(tt.Texts()) != 0 {
		t.Fatalf("expected icon-only HudDone with no text, got %v", tt.Texts())
	}

	// CopiedOnly done still displays the clipboard fallback message.
	hud.State = HudState{Kind: HudDone, CopiedOnly: true, Message: "已切窗，结果已复制"}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !hasExactText(tt.Texts(), "已切窗，结果已复制") {
		t.Fatalf("expected CopiedOnly message in HUD, got %v", tt.Texts())
	}

	// Polishing state + cancel click
	hud.State = HudState{Kind: HudPolishing}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !hasExactText(tt.Texts(), "润色中") {
		t.Fatalf("expected 润色中 in HUD, got %v", tt.Texts())
	}
	if err := tt.Click("取消润色"); err != nil {
		t.Fatalf("click 取消润色 failed: %v", err)
	}
	if canceled != 1 {
		t.Fatalf("expected OnCancel=1, got %d", canceled)
	}

	// Polishing -> Done morphs smoothly (intermediate width > 36 before settling at 36).
	hud.State = HudState{Kind: HudDone}
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	midW := hud.lastBounds.W
	tt.Advance(600 * time.Millisecond)
	finalW := hud.lastBounds.W
	if !(midW > finalW && absFloat32(finalW-40) <= 1.5) {
		t.Fatalf("expected smooth retract HudPolishing -> HudDone: midW=%.1f finalW=%.1f", midW, finalW)
	}

	// Error state with Retry: close button is hidden at rest and reveals on hover.
	// Move pointer away first so pill starts unhovered.
	tt.Move(0, 0)
	hud.State = HudState{Kind: HudError, Message: "请求超时", Action: HudActionRetry}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if _, ok := tt.Find("关闭提示"); ok {
		t.Fatal("expected HudError close button hidden when pill is not hovered")
	}
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试 failed: %v", err)
	}
	// Clicking inside the pill leaves pointer hovering it, revealing 关闭提示.
	tt.Advance(220 * time.Millisecond)
	if err := tt.Click("关闭提示"); err != nil {
		t.Fatalf("click hover-revealed 关闭提示 failed: %v", err)
	}
	if retried != 1 || dismissed != 1 {
		t.Fatalf("expected retried=1 dismissed=1, got %d / %d", retried, dismissed)
	}

	// Error state with Settings action
	hud.State = HudState{Kind: HudError, Message: "API Key 无效", Action: HudActionSettings}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("去设置"); err != nil {
		t.Fatalf("click 去设置 failed: %v", err)
	}
	if openedSettings != 1 {
		t.Fatalf("expected openedSettings=1, got %d", openedSettings)
	}

	// Error state with Accessibility action
	hud.State = HudState{Kind: HudError, Message: "需开启辅助功能", Action: HudActionAccessibility}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("去授权"); err != nil {
		t.Fatalf("click 去授权 failed: %v", err)
	}
	if openedA11y != 1 {
		t.Fatalf("expected openedA11y=1, got %d", openedA11y)
	}

	// Exiting clears cached bounds and reports empty capsule bounds for click-through.
	var clearedBounds ui.Rect
	boundsCalls := 0
	hud.Callbacks.OnCapsuleBounds = func(r ui.Rect) {
		boundsCalls++
		clearedBounds = r
	}
	hud.Exiting = true
	tt.Frame()
	if boundsCalls == 0 || clearedBounds != (ui.Rect{}) {
		t.Fatalf("expected Exiting to emit empty capsule bounds, calls=%d rect=%+v", boundsCalls, clearedBounds)
	}
	hud.Exiting = false

	// ResetHover clears cached hover cleanly
	hud.lastHovered = true
	hud.ResetHover()
	if hud.lastHovered {
		t.Fatal("ResetHover did not clear lastHovered")
	}

	// EstimatedHudWidth: ASCII should be noticeably narrower than same-length CJK
	wASCII := EstimatedHudWidth(HudState{Kind: HudInfo, Message: "HTTP 401 error"})
	wCJK := EstimatedHudWidth(HudState{Kind: HudInfo, Message: "请检查网络配置或重试一下哦喔"})
	if wASCII >= wCJK {
		t.Fatalf("expected ASCII width (%d) < CJK width (%d) for same rune count", wASCII, wCJK)
	}
	// In-place HudDone uses a compact 40x40 circular badge.
	if wDone := EstimatedHudWidth(HudState{Kind: HudDone}); wDone != 40 {
		t.Fatalf("icon-only HudDone width = %d, want 40", wDone)
	}
	if wCopied := EstimatedHudWidth(HudState{Kind: HudDone, CopiedOnly: true, Message: "已切换窗口，结果已复制"}); wCopied <= 120 {
		t.Fatalf("CopiedOnly HudDone width = %d, want > 120", wCopied)
	}

	// macOS Dark HUD non-vibrancy fallback (polishing & done) renders cleanly
	macHud := &HudController{Platform: "darwin", Dark: true, State: HudState{Kind: HudPolishing}}
	ttMacHud := ui.NewTesterWith(macHud.View, 520, 76, ui.TesterOptions{Now: time.Unix(1700000000, 250_000_000)})
	ttMacHud.SetScale(1.5)
	if !hasExactText(ttMacHud.Texts(), "润色中") {
		t.Fatalf("macOS dark polishing HUD missing 润色中, got %v", ttMacHud.Texts())
	}
	macHud.State = HudState{Kind: HudDone}
	ttMacHud.Frame()
	if len(ttMacHud.Texts()) != 0 {
		t.Fatalf("macOS dark done HUD should be icon-only, got %v", ttMacHud.Texts())
	}
}

func TestMonochromeHudNeutralInvariant(t *testing.T) {
	// HUD chip and close inks must remain monochrome neutral across all platform/theme pairs.
	for name, pal := range map[string]Palette{
		"winLight": BuildPalette(false, false),
		"winDark":  BuildPalette(false, true),
		"macLight": BuildPalette(true, false),
		"macDark":  BuildPalette(true, true),
	} {
		for field, col := range map[string]ui.Color{
			"HudChipInk":  pal.HudChipInk,
			"HudCloseInk": pal.HudCloseInk,
		} {
			maxDiff := max(absInt(int(col.R)-int(col.G)), absInt(int(col.G)-int(col.B)))
			if maxDiff > 8 {
				t.Fatalf("%s.%s must remain pure monochrome neutral, got RGB(%d,%d,%d)", name, field, col.R, col.G, col.B)
			}
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestAboutPageNavigationAndEscape(t *testing.T) {
	initial := store.Settings{
		Shortcut: "double:ctrl",
		Theme:    store.ThemeDark,
		API: store.APIConfig{
			ProviderID: providers.ProviderDeepSeek,
			Model:      "deepseek-chat",
			Models:     []string{"deepseek-chat"},
			HasAPIKey:  true,
			APIKeyHint: "sk-4••••c96f",
		},
	}

	hidden := 0
	ctrl := NewSettingsController("windows", initial)
	ctrl.Dark = true
	if ctrl.Version != defaultAppVersion {
		t.Fatalf("default Version = %q, want %s", ctrl.Version, defaultAppVersion)
	}
	ctrl.Version = "1.2.3"
	ctrl.Callbacks = SettingsCallbacks{
		OnHideWindow: func() { hidden++ },
	}

	tt := ui.NewTester(ctrl.View, 460, 524)

	// Navigate from Card 4 "关于" row -> PageAbout
	if err := tt.Click("关于"); err != nil {
		t.Fatalf("click 关于 row failed: %v", err)
	}
	if ctrl.Page != PageAbout {
		t.Fatalf("expected PageAbout, got %v", ctrl.Page)
	}
	tt.Frame()

	texts := tt.Texts()
	for _, want := range []string{"关于", "辞达", "v1.2.3"} {
		if !hasExactText(texts, want) {
			t.Fatalf("About page missing %q in %v", want, texts)
		}
	}

	// Escape when navigated from Settings returns to PageSettings without hiding window
	tt.Key(0, ui.KeyEscape)
	if ctrl.Page != PageSettings || hidden != 0 {
		t.Fatalf("Escape from non-direct About: page=%v hidden=%d, want PageSettings / 0", ctrl.Page, hidden)
	}

	// Open directly from tray -> Escape hides window instead of switching back
	ctrl.ModelMenuOpen = true
	ctrl.SetRecording(true)
	ctrl.OpenAbout(true)
	if ctrl.ModelMenuOpen || ctrl.recording {
		t.Fatal("OpenAbout should close dropdowns and cancel recording")
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if hidden != 1 {
		t.Fatalf("Escape from direct About should hide window, hidden=%d", hidden)
	}

	// Clicking back button returns to Settings cleanly
	ctrl.OpenAbout(true)
	tt.Frame()
	if err := tt.Click("返回设置"); err != nil {
		t.Fatalf("click 返回设置 failed: %v", err)
	}
	if ctrl.Page != PageSettings {
		t.Fatalf("expected BackToSettings after clicking 返回设置, got %v", ctrl.Page)
	}

	// macOS About page renders cleanly with back button clear of traffic lights
	macCtrl := NewSettingsController("darwin", store.Settings{
		Shortcut: "double:alt",
		Theme:    store.ThemeLight,
		API:      store.APIConfig{ProviderID: providers.ProviderDeepSeek},
	})
	macCtrl.OpenAbout(false)
	ttMac := ui.NewTester(macCtrl.View, 440, 510)
	if rBack, ok := ttMac.Find("返回设置"); !ok || rBack.X < 92 {
		t.Fatalf("macOS About back button must clear traffic lights (X>=92), ok=%v rect=%+v", ok, rBack)
	}
	if err := ttMac.Click("返回设置"); err != nil {
		t.Fatalf("macOS click 返回设置 failed: %v", err)
	}
	if macCtrl.Page != PageSettings {
		t.Fatalf("expected macOS BackToSettings, got %v", macCtrl.Page)
	}
}

func TestPageTransitionsNeverPanicAcrossSteadySizes(t *testing.T) {
	for _, tc := range []struct {
		platform string
		w, h     int
	}{
		{"windows", 460, 524},
		{"darwin", 440, 510},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			ctrl := NewSettingsController(tc.platform, store.Settings{
				Shortcut:      "double:ctrl",
				Theme:         store.ThemeDark,
				LaunchAtLogin: true,
				API: store.APIConfig{
					ProviderID: providers.ProviderDeepSeek,
					Model:      "deepseek-chat",
					Models:     []string{"deepseek-chat", "deepseek-reasoner"},
					HasAPIKey:  true,
					APIKeyHint: "sk-4••••c96f",
				},
			})
			ctrl.Dark = true
			ctrl.AccessibilityGranted = true

			tt := ui.NewTester(ctrl.View, tc.w, tc.h)

			// Switch Settings -> About -> Settings -> Model -> Settings
			if err := tt.Click("关于"); err != nil {
				t.Fatalf("click 关于 failed: %v", err)
			}
			if ctrl.Page != PageAbout {
				t.Fatalf("expected PageAbout, got %v", ctrl.Page)
			}
			ctrl.BackToSettings()
			tt.Frame()

			if err := tt.Click("润色模型"); err != nil {
				t.Fatalf("click 润色模型 failed: %v", err)
			}
			if ctrl.Page != PageModel {
				t.Fatalf("expected PageModel, got %v", ctrl.Page)
			}

			// Switch DeepSeek -> Ollama -> DeepSeek on PageModel
			ctrl.Settings.API.ProviderID = providers.ProviderOllama
			tt.Frame()
			ctrl.Settings.API.ProviderID = providers.ProviderDeepSeek
			tt.Frame()

			// Toggle multi-line VerifyError on and off on PageModel
			ctrl.APIKey.VerifyError = "HTTP 401：API Key 无效或已过期，请前往服务商控制台确认密钥权限、余额以及网络代理配置后重试。"
			tt.Frame()
			ctrl.APIKey.VerifyError = ""
			tt.Frame()

			ctrl.BackToSettings()
			tt.Frame()
		})
	}
}

func TestSteadyWindowResponsiveBoundsScrollAndDropdowns(t *testing.T) {
	makeCtrl := func(platform string) *SettingsController {
		sc := "double:ctrl"
		if platform == "darwin" {
			sc = "double:alt"
		}
		ctrl := NewSettingsController(platform, store.Settings{
			Shortcut:      sc,
			Theme:         store.ThemeDark,
			LaunchAtLogin: true,
			API: store.APIConfig{
				ProviderID: providers.ProviderOpenAI,
				Model:      "gpt-5.4-mini",
				Models:     []string{"gpt-5.4-mini", "gpt-5.4", "gpt-4.1", "gpt-4.1-mini", "o4-mini"},
				HasAPIKey:  true,
				APIKeyHint: "sk-proj-••••9a4f",
			},
		})
		ctrl.Dark = true
		ctrl.AccessibilityGranted = true
		return ctrl
	}

	// Verify distinct platform-authentic geometry:
	// Win11 (balanced 48px row, 4px ControlCornerRadius, 16px pad)
	// vs macOS (Apple HIG Form(.grouped): 42px row, 12px radius, 16px pad).
	if settingsRowHeight(false) != 48 || settingsRowHeight(true) != 42 {
		t.Fatalf("platform row heights = win:%d mac:%d, want win:48 mac:42", settingsRowHeight(false), settingsRowHeight(true))
	}
	if cardRadius(false) != 4 || cardRadius(true) != 12 {
		t.Fatalf("platform card radii = win:%.1f mac:%.1f, want win:4 mac:12", cardRadius(false), cardRadius(true))
	}
	if rowPadX(false) != 16 || rowPadX(true) != 16 {
		t.Fatalf("platform rowPadX = win:%.1f mac:%.1f, want win:16 mac:16", rowPadX(false), rowPadX(true))
	}

	// 1. Win11 default 460x524: all 4 main cards fit with ZERO scrollbar needed.
	winCtrl := makeCtrl("windows")
	var pickedModel string
	winCtrl.Callbacks.OnModelChange = func(m string) {
		pickedModel = m
		winCtrl.Settings.API.Model = m
	}
	ttWin := ui.NewTester(winCtrl.View, 460, 524)
	if winCtrl.settingsScroll.MaxY != 0 {
		t.Fatalf("Win11 460x524 default should need zero scrollbar, got MaxY=%.1f", winCtrl.settingsScroll.MaxY)
	}
	assertVerticalOrder := func(label string, tt *ui.Tester, labels ...string) {
		var prevY float32 = -1
		var prevLabel string
		for _, lbl := range labels {
			r, ok := tt.Find(lbl)
			if !ok {
				t.Fatalf("%s missing row %q", label, lbl)
			}
			if prevY >= 0 && r.Y <= prevY {
				t.Fatalf("%s row order broken: %q (Y=%.1f) should be below %q (Y=%.1f)", label, lbl, r.Y, prevLabel, prevY)
			}
			prevY = r.Y
			prevLabel = lbl
		}
	}
	assertVerticalOrder("Win11 2+3+2+1", ttWin, "润色快捷键", "语音输入快捷键", "润色模型", "语音转文字", "读取当前窗口文字", "外观", "开机启动", "关于")

	// 2. Win11 min 420x380: scrollable, titleBar stays pinned at top, close button uncramped.
	ttWin.SetSize(420, 380)
	if winCtrl.settingsScroll.MaxY <= 0 {
		t.Fatalf("Win11 420x380 min size should enable scrolling, got MaxY=%.1f", winCtrl.settingsScroll.MaxY)
	}
	ttWin.Wheel(210, 200, 0, 120)
	ttWin.Advance(500 * time.Millisecond)
	if winCtrl.settingsScroll.Y <= 0 {
		t.Fatalf("Win11 420x380 wheel scroll should advance scroll Y, got Y=%.1f (MaxY=%.1f)", winCtrl.settingsScroll.Y, winCtrl.settingsScroll.MaxY)
	}
	if rTitle, ok := ttWin.Find("辞达"); !ok || rTitle.Y >= 42 {
		t.Fatalf("titleBar must stay pinned above scroll region, ok=%v rect=%+v", ok, rTitle)
	}
	if rClose, ok := ttWin.Find("关闭"); !ok || rClose.Y >= 42 || rClose.X+rClose.W > 420.5 {
		t.Fatalf("Win11 close button must stay pinned & uncramped at 420w, ok=%v rect=%+v", ok, rClose)
	}

	// 3. Navigate into PageModel: fits cleanly at default 460x436 (zero scroll, balanced 3+2 pills with no orphan),
	//    dropdown works at min 420x380, and at enlarged 580x640 key input expands cleanly while all 5 pills align on one row.
	winCtrl.OpenModel(false)
	ttWin.SetSize(460, 436)
	if winCtrl.modelScroll.MaxY != 0 {
		t.Fatalf("Win11 460x436 PageModel should need zero scrollbar, got MaxY=%.1f", winCtrl.modelScroll.MaxY)
	}
	rWinP1, _ := ttWin.Find("DeepSeek")
	rWinP3, _ := ttWin.Find("通义千问")
	rWinP4, _ := ttWin.Find("OpenRouter")
	rWinP5, _ := ttWin.Find("Ollama")
	if absFloat32(rWinP1.Y-rWinP3.Y) > 2 || absFloat32(rWinP4.Y-rWinP5.Y) > 2 || rWinP4.Y <= rWinP1.Y {
		t.Fatalf("Win11 460w pills should wrap cleanly 3+2 (zero 4+1 orphan): p1=%+v p3=%+v p4=%+v p5=%+v", rWinP1, rWinP3, rWinP4, rWinP5)
	}

	ttWin.SetSize(420, 380)
	if err := ttWin.Click("gpt-5.4-mini"); err != nil {
		t.Fatalf("open model dropdown inside PageModel failed: %v", err)
	}
	if !winCtrl.ModelMenuOpen {
		t.Fatal("expected model dropdown open inside PageModel")
	}
	if rOpt, ok := ttWin.Find("gpt-5.4"); !ok || rOpt.Y < 0 || rOpt.Y+rOpt.H > 380 {
		t.Fatalf("dropdown popup option out of 420x380 viewport: ok=%v rect=%+v", ok, rOpt)
	}
	if err := ttWin.Click("gpt-5.4"); err != nil {
		t.Fatalf("select gpt-5.4 from PageModel dropdown failed: %v", err)
	}
	if pickedModel != "gpt-5.4" {
		t.Fatalf("expected pickedModel=gpt-5.4, got %q", pickedModel)
	}

	ttWin.SetSize(600, 640)
	if winCtrl.modelScroll.MaxY != 0 {
		t.Fatalf("Win11 600x640 enlarged PageModel should have MaxY=0, got %.1f", winCtrl.modelScroll.MaxY)
	}
	if keyInfo, ok := ttWin.AccessByRole(ui.RoleTextField, "密钥"); !ok || keyInfo.Bounds.W < 420 {
		t.Fatalf("enlarged 600w key input should expand cleanly, ok=%v bounds=%+v", ok, keyInfo.Bounds)
	}
	rFirstPill, okP1 := ttWin.Find("DeepSeek")
	rLastPill, okP5 := ttWin.Find("Ollama")
	if !okP1 || !okP5 || absFloat32(rFirstPill.Y-rLastPill.Y) > 2 {
		t.Fatalf("enlarged 600w provider pills should align on one row: first=%+v last=%+v", rFirstPill, rLastPill)
	}

	// 4. macOS default 440x510 (zero scroll on main & PageModel, 3+2 pills) & min 400x360 (scrollable with pinned header).
	macCtrl := makeCtrl("darwin")
	ttMac := ui.NewTester(macCtrl.View, 440, 510)
	if macCtrl.settingsScroll.MaxY != 0 {
		t.Fatalf("macOS 440x510 default should need zero scrollbar, got MaxY=%.1f", macCtrl.settingsScroll.MaxY)
	}
	assertVerticalOrder("macOS 2+3+3+1", ttMac, "润色快捷键", "语音输入快捷键", "润色模型", "语音转文字", "读取当前窗口文字", "外观", "开机启动", "辅助功能", "关于")
	ttMac.SetSize(400, 360)
	if macCtrl.settingsScroll.MaxY <= 0 {
		t.Fatalf("macOS 400x360 min size should enable scrolling, got MaxY=%.1f", macCtrl.settingsScroll.MaxY)
	}
	ttMac.Wheel(200, 200, 0, 120)
	ttMac.Advance(500 * time.Millisecond)
	if macCtrl.settingsScroll.Y <= 0 {
		t.Fatalf("macOS 400x360 wheel scroll should advance scroll Y, got Y=%.1f", macCtrl.settingsScroll.Y)
	}
	if hasExactText(ttMac.Texts(), "辞达") {
		t.Fatalf("macOS main settings should omit top-bar title text, got %v", ttMac.Texts())
	}
	macCtrl.OpenModel(false)
	ttMac.SetSize(440, 400)
	if macCtrl.modelScroll.MaxY != 0 {
		t.Fatalf("macOS 440x400 PageModel should need zero scrollbar, got MaxY=%.1f", macCtrl.modelScroll.MaxY)
	}
	rMacP1, _ := ttMac.Find("DeepSeek")
	rMacP3, _ := ttMac.Find("通义千问")
	rMacP4, _ := ttMac.Find("OpenRouter")
	rMacP5, _ := ttMac.Find("Ollama")
	if absFloat32(rMacP1.Y-rMacP3.Y) > 2 || absFloat32(rMacP4.Y-rMacP5.Y) > 2 || rMacP4.Y <= rMacP1.Y {
		t.Fatalf("macOS 440w pills should wrap cleanly 3+2 (zero 4+1 orphan): p1=%+v p3=%+v p4=%+v p5=%+v", rMacP1, rMacP3, rMacP4, rMacP5)
	}

	// 5. PageAbout optical balance across min (420x380 / 400x360), default (460x436 / 440x400), and enlarged (580x640).
	for _, tc := range []struct {
		platform string
		w, h     int
	}{
		{"windows", 420, 380},
		{"windows", 460, 436},
		{"windows", 580, 640},
		{"darwin", 400, 360},
		{"darwin", 440, 400},
		{"darwin", 580, 640},
	} {
		ac := makeCtrl(tc.platform)
		ac.OpenAbout(false)
		tt := ui.NewTester(ac.View, tc.w, tc.h)
		rBrand, okB := tt.Find("辞达")
		rMotto, okM := tt.Find("辞达而已矣 · 《论语》")
		rTag, okT := tt.Find("言辞以准确达意为止，不必追求浮华")
		rVer, okV := tt.Find("v" + defaultAppVersion)
		rFoot, okF := tt.Find("© 2027 辞达")
		if !okB || !okM || !okT || !okV || !okF {
			t.Fatalf("%s %dx%d About missing elements: brand=%v motto=%v tag=%v ver=%v foot=%v", tc.platform, tc.w, tc.h, okB, okM, okT, okV, okF)
		}
		// Vertical order: 辞达 < 辞达而已矣 · 《论语》 < pale gloss < grounded footer (v1.0.0 + © 2026 辞达).
		if rBrand.Y < float32(tc.h)*0.24 || rBrand.Y > float32(tc.h)*0.55 {
			t.Fatalf("%s %dx%d About brand Y=%.1f outside balanced zone", tc.platform, tc.w, tc.h, rBrand.Y)
		}
		if !(rBrand.Y < rMotto.Y && rMotto.Y < rTag.Y && rTag.Y+rTag.H < rFoot.Y) {
			t.Fatalf("%s %dx%d About vertical order broken: brand=%.1f motto=%.1f tag=%.1f foot=%.1f", tc.platform, tc.w, tc.h, rBrand.Y, rMotto.Y, rTag.Y, rFoot.Y)
		}
		if rVer.Y < rTag.Y+rTag.H || float32(tc.h)-(rFoot.Y+rFoot.H) > 32 || rFoot.Y+rFoot.H > float32(tc.h) {
			t.Fatalf("%s %dx%d About footer (v1.0.0 + copyright) not grounded cleanly near bottom: ver=%+v foot=%+v", tc.platform, tc.w, tc.h, rVer, rFoot)
		}
	}
}

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestProviderIconsPillsWrapAndSummaryAcrossStates(t *testing.T) {
	allConfigured := map[providers.ProviderID]bool{
		providers.ProviderDeepSeek:   true,
		providers.ProviderOpenAI:     true,
		providers.ProviderQwen:       true,
		providers.ProviderOpenRouter: true,
		providers.ProviderOllama:     true,
	}

	for _, platform := range []string{"windows", "darwin"} {
		defW, defH := 460, 436
		if platform == "darwin" {
			defW, defH = 440, 400
		}

		for _, cfgCase := range []struct {
			name string
			has  bool
			cfg  map[providers.ProviderID]bool
		}{
			{"none-configured", false, nil},
			{"all-configured", true, allConfigured},
		} {
			ctrl := NewSettingsController(platform, store.Settings{
				Shortcut: "double:ctrl",
				Theme:    store.ThemeDark,
				API: store.APIConfig{
					ProviderID:          providers.ProviderDeepSeek,
					Model:               "deepseek-chat",
					Models:              []string{"deepseek-chat", "deepseek-reasoner"},
					HasAPIKey:           cfgCase.has,
					APIKeyHint:          "sk-4••••c96f",
					ConfiguredProviders: cfgCase.cfg,
				},
			})
			ctrl.Dark = true
			ctrl.OpenModel(false)

			// Default width: always clean 3+2 wrap with zero scrollbar.
			tt := ui.NewTester(ctrl.View, defW, defH)
			if ctrl.modelScroll.MaxY != 0 {
				t.Fatalf("%s/%s %dx%d should not scroll, got MaxY=%.1f", platform, cfgCase.name, defW, defH, ctrl.modelScroll.MaxY)
			}
			r1, _ := tt.Find("DeepSeek")
			r3, _ := tt.Find("通义千问")
			r4, _ := tt.Find("OpenRouter")
			r5, _ := tt.Find("Ollama")
			if absFloat32(r1.Y-r3.Y) > 2 || absFloat32(r4.Y-r5.Y) > 2 || r4.Y <= r1.Y {
				t.Fatalf("%s/%s %dw expected 3+2 pill wrap: p1=%+v p3=%+v p4=%+v p5=%+v", platform, cfgCase.name, defW, r1, r3, r4, r5)
			}

			// Enlarged 600w: all 5 provider pills align on a single row even when all 5 show configured dots.
			tt.SetSize(600, 460)
			r1w, _ := tt.Find("DeepSeek")
			r5w, _ := tt.Find("Ollama")
			if absFloat32(r1w.Y-r5w.Y) > 2 {
				t.Fatalf("%s/%s 600w expected all 5 pills on one row: first=%+v last=%+v", platform, cfgCase.name, r1w, r5w)
			}
		}

		// Main page model summary renders cleanly across all 5 providers (including long model IDs).
		for _, spec := range providers.All {
			ctrl := NewSettingsController(platform, store.Settings{
				Shortcut: "double:ctrl",
				Theme:    store.ThemeLight,
				API: store.APIConfig{
					ProviderID: spec.ID,
					Model:      "anthropic/claude-sonnet-4-20260514-preview",
					Models:     []string{"anthropic/claude-sonnet-4-20260514-preview"},
					HasAPIKey:  spec.RequiresKey,
				},
			})
			tt := ui.NewTester(ctrl.View, defW, defH)
			want := spec.Label + " · anthropic/claude-sonnet-4-20260514-preview"
			if !hasExactText(tt.Texts(), want) {
				t.Fatalf("%s/%s summary missing %q in %v", platform, spec.ID, want, tt.Texts())
			}
		}
	}
}

func TestScreenContextToggleAndMacPermissionPrompt(t *testing.T) {
	// Windows: toggle fires OnScreenContextChange and never shows macOS permission button.
	winCtrl := NewSettingsController("windows", store.Settings{
		Shortcut:      "double:ctrl",
		ScreenContext: true,
		API:           store.APIConfig{ProviderID: providers.ProviderDeepSeek, Model: "deepseek-chat"},
	})
	var toggledTo *bool
	winCtrl.Callbacks.OnScreenContextChange = func(v bool) {
		val := v
		toggledTo = &val
		winCtrl.Settings.ScreenContext = v
	}
	ttWin := ui.NewTester(winCtrl.View, 460, 524)
	if _, ok := ttWin.Find("录屏授权"); ok {
		t.Fatal("Windows should not show macOS screen recording permission button")
	}
	swWin, ok := ttWin.AccessByRole(ui.RoleSwitch, "读取当前窗口文字")
	if !ok {
		t.Fatal("missing 读取当前窗口文字 switch on Windows")
	}
	ttWin.ClickAt(swWin.Bounds.X+swWin.Bounds.W/2, swWin.Bounds.Y+swWin.Bounds.H/2)
	if toggledTo == nil || *toggledTo {
		t.Fatalf("expected Windows ScreenContext switch toggled to false, got %v", toggledTo)
	}

	// macOS: when enabled and not granted, shows 去授权 button that invokes OnOpenScreenCapture.
	macCtrl := NewSettingsController("darwin", store.Settings{
		Shortcut:      "double:alt",
		ScreenContext: true,
		API:           store.APIConfig{ProviderID: providers.ProviderDeepSeek, Model: "deepseek-chat"},
	})
	macCtrl.AccessibilityGranted = true
	macCtrl.ScreenCaptureGranted = false
	opened := 0
	macCtrl.Callbacks.OnOpenScreenCapture = func() { opened++ }
	ttMac := ui.NewTester(macCtrl.View, 400, 360)
	rGrant, okG := ttMac.Find("录屏授权")
	if !okG || rGrant.X+rGrant.W > 400 {
		t.Fatalf("expected macOS 录屏授权 button inside 400w viewport, ok=%v rect=%+v", okG, rGrant)
	}
	if err := ttMac.Click("录屏授权"); err != nil {
		t.Fatalf("expected macOS 录屏授权 button when ungranted: %v", err)
	}
	if opened != 1 {
		t.Fatalf("expected OnOpenScreenCapture called once, got %d", opened)
	}
}

func TestVoicePageResponsiveBoundsAndVolcKeyUndo(t *testing.T) {
	for _, tc := range []struct {
		platform          string
		defW, defH        int
		minW, minH        int
		volcKeyClearCount int
	}{
		{"windows", 460, 524, 420, 380, 0},
		{"darwin", 440, 510, 400, 360, 0},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			cleared := 0
			undone := 0
			ctrl := NewSettingsController(tc.platform, store.Settings{
				Shortcut: "double:alt",
				Voice: store.VoiceConfig{
					Shortcut:       "hold:alt",
					ProviderID:     asr.ProviderVolcengine,
					VolcResourceID: asr.DefaultVolcResourceID,
					SoundFeedback:  true,
					HasVolcAPIKey:  true,
					VolcAPIKeyHint: "volc••••1234",
				},
			})
			ctrl.Callbacks.OnClearVolcAPIKey = func() {
				cleared++
				ctrl.Settings.Voice.HasVolcAPIKey = false
				ctrl.Settings.Voice.VolcAPIKeyHint = ""
				ctrl.ResetVolcKeyEditor()
				ctrl.VolcKey.Notice = &KeyNotice{Text: "已清除", CanUndoKey: true}
			}
			ctrl.Callbacks.OnUndoClearVolcAPIKey = func() {
				undone++
				ctrl.Settings.Voice.HasVolcAPIKey = true
				ctrl.Settings.Voice.VolcAPIKeyHint = "volc••••1234"
				ctrl.VolcKey.Notice = &KeyNotice{Text: "已恢复"}
			}
			ctrl.OpenVoice(false)

			tt := ui.NewTester(ctrl.View, tc.defW, tc.defH)
			ctrl.FocusVolcAPIKey()
			tt.Frame()
			if err := tt.Click("清除火山密钥"); err != nil {
				t.Fatalf("click 清除火山密钥 failed: %v", err)
			}
			if cleared != 1 || !hasExactText(tt.Texts(), "撤销") {
				t.Fatalf("expected Volc clear + inline undo, cleared=%d texts=%v", cleared, tt.Texts())
			}
			if err := tt.Click("撤销"); err != nil {
				t.Fatalf("click Volc inline undo failed: %v", err)
			}
			if undone != 1 || !ctrl.Settings.Voice.HasVolcAPIKey {
				t.Fatalf("expected Volc undo restored key, undone=%d hasKey=%v", undone, ctrl.Settings.Voice.HasVolcAPIKey)
			}

			// Minimum window size enables scrolling and keeps back/header inside bounds.
			tt.SetSize(tc.minW, tc.minH)
			if ctrl.voiceScroll.MaxY <= 0 {
				t.Fatalf("%s %dx%d PageVoice should enable scroll at min size, got MaxY=%.1f", tc.platform, tc.minW, tc.minH, ctrl.voiceScroll.MaxY)
			}
			if rBack, ok := tt.Find("返回设置"); !ok || rBack.X+rBack.W > float32(tc.minW) {
				t.Fatalf("%s %dx%d PageVoice back button out of bounds: ok=%v rect=%+v", tc.platform, tc.minW, tc.minH, ok, rBack)
			}
		})
	}
}

func TestVoiceSettingsSubPageRecorderAndHudRecording(t *testing.T) {
	ctrl := NewSettingsController("windows", store.Settings{
		Shortcut: "double:alt",
		Voice: store.VoiceConfig{
			Shortcut:       "hold:alt",
			ProviderID:     asr.ProviderDeepSeek,
			VolcResourceID: asr.DefaultVolcResourceID,
			SoundFeedback:  true,
			HasDeepSeekKey: true,
		},
		API: store.APIConfig{ProviderID: providers.ProviderDeepSeek, Model: "deepseek-chat", HasAPIKey: true},
	})
	ctrl.InputDevices = []audio.Device{
		{ID: "", Name: "跟随系统默认", IsDefault: true},
		{ID: "0", Name: "USB 麦克风"},
	}

	var voiceShortcut string
	var voiceActiveTransitions []bool
	var switchedASR asr.ProviderID
	var soundVal *bool
	ctrl.Callbacks.OnVoiceShortcutChange = func(acc string) {
		voiceShortcut = acc
		ctrl.Settings.Voice.Shortcut = acc
	}
	ctrl.Callbacks.OnVoicePageActive = func(active bool) {
		voiceActiveTransitions = append(voiceActiveTransitions, active)
	}
	ctrl.Callbacks.OnVoiceProviderChange = func(id asr.ProviderID) {
		switchedASR = id
		ctrl.Settings.Voice.ProviderID = id
	}
	ctrl.Callbacks.OnVoiceSoundChange = func(v bool) {
		cp := v
		soundVal = &cp
		ctrl.Settings.Voice.SoundFeedback = v
	}

	tt := ui.NewTester(ctrl.View, 460, 524)
	// Click voice shortcut field directly -> captures Right Ctrl as side-agnostic hold:ctrl.
	if err := tt.Click("长按 Alt"); err != nil {
		t.Fatalf("click voice shortcut trigger failed: %v", err)
	}
	if !hasExactText(tt.Texts(), "按下修饰键或 F1–F12…") {
		t.Fatalf("expected voice recorder prompt, got %v", tt.Texts())
	}
	tt.CodeDown(ui.Ctrl, ui.CodeControlRight)
	if voiceShortcut != "hold:ctrl" {
		t.Fatalf("expected hold:ctrl from voice recorder, got %q", voiceShortcut)
	}

	// Recording Right Alt commits side-agnostic hold:alt.
	ctrl.SetVoiceRecording(true)
	tt.Frame()
	tt.CodeDown(ui.Alt, ui.CodeAltRight)
	if voiceShortcut != "hold:alt" {
		t.Fatalf("expected hold:alt from voice recorder, got %q", voiceShortcut)
	}

	// Open 语音转文字 sub-page -> notifies OnVoicePageActive(true).
	if err := tt.Click("语音转文字"); err != nil {
		t.Fatalf("click 语音转文字 failed: %v", err)
	}
	if ctrl.Page != PageVoice || len(voiceActiveTransitions) != 1 || !voiceActiveTransitions[0] {
		t.Fatalf("expected PageVoice + active=true, page=%v transitions=%v", ctrl.Page, voiceActiveTransitions)
	}
	if hasExactText(tt.Texts(), "开始和结束录音时播放轻柔提示音") {
		t.Fatalf("PageVoice should omit redundant 录音提示音 subtitle, got %v", tt.Texts())
	}
	if !hasExactText(tt.Texts(), "已复用润色模型中的 DeepSeek 密钥") {
		t.Fatalf("expected DeepSeek key reuse banner, got %v", tt.Texts())
	}

	// Switch ASR provider to Volcengine -> renders Volcengine API key & model version controls.
	if err := tt.Click("火山引擎"); err != nil {
		t.Fatalf("click 火山引擎 failed: %v", err)
	}
	if switchedASR != asr.ProviderVolcengine {
		t.Fatalf("expected switchedASR=volcengine, got %q", switchedASR)
	}
	if !hasExactText(tt.Texts(), "火山引擎 API 密钥") || !hasExactText(tt.Texts(), "豆包大模型 2.0（按时长）") {
		t.Fatalf("expected Volcengine config controls, got %v", tt.Texts())
	}

	// Toggle sound feedback switch.
	swSound, ok := tt.AccessByRole(ui.RoleSwitch, "录音提示音")
	if !ok {
		t.Fatal("missing 录音提示音 switch on PageVoice")
	}
	tt.ClickAt(swSound.Bounds.X+swSound.Bounds.W/2, swSound.Bounds.Y+swSound.Bounds.H/2)
	if soundVal == nil || *soundVal != false {
		t.Fatalf("expected soundVal=false, got %v", soundVal)
	}

	// Escape returns to main Settings and stops mic monitor (OnVoicePageActive(false)).
	tt.Key(0, ui.KeyEscape)
	if ctrl.Page != PageSettings || len(voiceActiveTransitions) != 2 || voiceActiveTransitions[1] {
		t.Fatalf("expected return to PageSettings + active=false, page=%v transitions=%v", ctrl.Page, voiceActiveTransitions)
	}

	// HUD Recording state renders waveform, centered label (no timer), and cancel button.
	var canceled int
	hud := &HudController{
		Platform: "windows",
		Dark:     true,
		State:    HudState{Kind: HudRecording, AudioLevel: 0.65},
		Callbacks: HudCallbacks{
			OnCancel: func() { canceled++ },
		},
	}
	hudTT := ui.NewTester(hud.View, 520, 84)
	hudTT.Advance(250 * time.Millisecond)
	if !hasExactText(hudTT.Texts(), "聆听中") {
		t.Fatalf("expected 聆听中 in HudRecording, got %v", hudTT.Texts())
	}
	if hasExactText(hudTT.Texts(), "0:00") || hasExactText(hudTT.Texts(), "0:05") {
		t.Fatalf("HudRecording must not display elapsed timer, got %v", hudTT.Texts())
	}
	if err := hudTT.Click("取消录音"); err != nil {
		t.Fatalf("click 取消录音 failed: %v", err)
	}
	if canceled != 1 {
		t.Fatalf("expected OnCancel=1, got %d", canceled)
	}
}
