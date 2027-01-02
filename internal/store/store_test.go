package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"reword/internal/asr"
	"reword/internal/providers"
)

type failingSecretStore struct {
	inner   *MemorySecretStore
	failGet error
	failSet error
	failDel error
}

func (f *failingSecretStore) Get(key string) (string, error) {
	if f.failGet != nil {
		return "", f.failGet
	}
	return f.inner.Get(key)
}

func (f *failingSecretStore) Set(key, value string) error {
	if f.failSet != nil {
		return f.failSet
	}
	return f.inner.Set(key, value)
}

func (f *failingSecretStore) Delete(key string) error {
	if f.failDel != nil {
		return f.failDel
	}
	return f.inner.Delete(key)
}

func TestBrandNewStoreHasEmptyModelAndNoFakeModels(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	if got := st.DataDir(); got != dir {
		t.Fatalf("DataDir() = %q, want %q", got, dir)
	}
	// If the directory was removed externally, DataDir() recreates it cleanly.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if got := st.DataDir(); got != dir {
		t.Fatalf("DataDir() after remove = %q, want %q", got, dir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("expected DataDir() to recreate directory, err=%v", err)
	}

	cfg := st.GetSettings()
	if cfg.API.ProviderID != providers.ProviderDeepSeek {
		t.Fatalf("expected default provider deepseek, got %s", cfg.API.ProviderID)
	}
	if cfg.API.HasAPIKey || cfg.API.Model != "" || len(cfg.API.Models) != 0 {
		t.Fatalf("unconfigured provider must have empty model and models, got %+v", cfg.API)
	}
}

func TestStorePersistenceAndUndoClearKeyRestoresModels(t *testing.T) {
	dir := t.TempDir()
	sec := NewMemorySecretStore()
	st, err := New(dir, "windows", sec)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1700000000, 0)
	st.nowFunc = func() time.Time { return now }

	key := "sk-1234567890abcdef"
	cfg, err := st.UpdateAPIConfig(APIConfigPatch{APIKey: &key})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.API.HasAPIKey || cfg.API.APIKeyHint != "sk-1••••cdef" {
		t.Fatalf("unexpected api cfg: %+v", cfg.API)
	}

	// Cache real fetched models and pick deepseek-reasoner.
	cfg, err = st.UpdateProviderModels(providers.ProviderDeepSeek, []string{"deepseek-chat", "deepseek-reasoner"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.Model != "deepseek-chat" || len(cfg.API.Models) != 2 {
		t.Fatalf("unexpected fetched models state: %+v", cfg.API)
	}
	reasoner := "deepseek-reasoner"
	cfg, err = st.UpdateAPIConfig(APIConfigPatch{Model: &reasoner})
	if err != nil || cfg.API.Model != reasoner {
		t.Fatalf("failed to pick reasoner: %+v err=%v", cfg.API, err)
	}

	// Clear key -> must clear cached models & selected model too.
	empty := ""
	cfg, err = st.UpdateAPIConfig(APIConfigPatch{APIKey: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.HasAPIKey || cfg.API.Model != "" || len(cfg.API.Models) != 0 {
		t.Fatalf("clearing key must clear model & cached models: %+v", cfg.API)
	}

	// Undo within 5.2s restores key, cached models, AND selected model!
	now = now.Add(2 * time.Second)
	cfg, restored, err := st.UndoClearAPIKey()
	if err != nil || !restored || !cfg.API.HasAPIKey || cfg.API.Model != reasoner || len(cfg.API.Models) != 2 {
		t.Fatalf("expected undo to restore key+model+models, got restored=%v cfg=%+v err=%v", restored, cfg.API, err)
	}

	// Undo after expiry (>5.2s) returns restored=false.
	_, err = st.UpdateAPIConfig(APIConfigPatch{APIKey: &empty})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Second)
	_, restored, err = st.UndoClearAPIKey()
	if err != nil || restored {
		t.Fatalf("expected expired undo to fail, got restored=%v err=%v", restored, err)
	}
	_, _ = st.UpdateAPIConfig(APIConfigPatch{APIKey: &key})

	// Switch provider keeps DeepSeek key isolated and unconfigured OpenAI has empty model.
	openai := providers.ProviderOpenAI
	cfg, err = st.UpdateAPIConfig(APIConfigPatch{ProviderID: &openai})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.ProviderID != providers.ProviderOpenAI || cfg.API.HasAPIKey || cfg.API.Model != "" || len(cfg.API.Models) != 0 {
		t.Fatalf("expected unconfigured openai with empty model, got %+v", cfg.API)
	}
	if st.GetAPIKey(providers.ProviderDeepSeek) != key {
		t.Fatal("deepseek key should remain preserved")
	}
}

func TestPerProviderRealModelsAndModelMemoryAcrossSwitchesAndRestart(t *testing.T) {
	dir := t.TempDir()
	sec := NewMemorySecretStore()
	st, err := New(dir, "windows", sec)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Configure DeepSeek with real fetched models and pick deepseek-reasoner.
	dsKey := "sk-ds-1234567890"
	_, _ = st.UpdateAPIConfig(APIConfigPatch{APIKey: &dsKey})
	_, _ = st.UpdateProviderModels(providers.ProviderDeepSeek, []string{"deepseek-chat", "deepseek-reasoner"})
	dsModel := "deepseek-reasoner"
	cfg, err := st.UpdateAPIConfig(APIConfigPatch{Model: &dsModel})
	if err != nil || cfg.API.Model != dsModel {
		t.Fatalf("failed to set deepseek model: %+v err=%v", cfg.API, err)
	}

	// 2. Switch to OpenAI (no key yet -> empty model & empty models).
	openai := providers.ProviderOpenAI
	cfg, err = st.UpdateAPIConfig(APIConfigPatch{ProviderID: &openai})
	if err != nil || cfg.API.ProviderID != openai || cfg.API.Model != "" || len(cfg.API.Models) != 0 {
		t.Fatalf("expected empty model on unconfigured openai, got %+v err=%v", cfg.API, err)
	}

	// 3. Configure OpenAI key + real models -> auto-picks preferred gpt-4.1-mini, then user picks gpt-4o.
	oaiKey := "sk-oai-1234567890"
	_, _ = st.UpdateAPIConfig(APIConfigPatch{APIKey: &oaiKey})
	cfg, err = st.UpdateProviderModels(openai, []string{"gpt-4o", "gpt-4.1-mini", "text-embedding-3-small"})
	if err != nil || cfg.API.Model != "gpt-4.1-mini" || !slices.Equal(cfg.API.Models, []string{"gpt-4.1-mini", "gpt-4o"}) {
		t.Fatalf("unexpected openai real models: %+v err=%v", cfg.API, err)
	}
	oaiModel := "gpt-4o"
	cfg, err = st.UpdateAPIConfig(APIConfigPatch{Model: &oaiModel})
	if err != nil || cfg.API.Model != oaiModel {
		t.Fatalf("failed to set openai model: %+v err=%v", cfg.API, err)
	}

	// 4. Switch back to DeepSeek -> restores deepseek-reasoner + DeepSeek cached models!
	ds := providers.ProviderDeepSeek
	cfg, err = st.UpdateAPIConfig(APIConfigPatch{ProviderID: &ds})
	if err != nil || cfg.API.Model != dsModel || len(cfg.API.Models) != 2 {
		t.Fatalf("expected restored deepseek-reasoner + 2 models, got %+v err=%v", cfg.API, err)
	}

	// 5. Switch back to OpenAI -> restores gpt-4o + OpenAI cached models!
	cfg, err = st.UpdateAPIConfig(APIConfigPatch{ProviderID: &openai})
	if err != nil || cfg.API.Model != oaiModel || !slices.Equal(cfg.API.Models, []string{"gpt-4.1-mini", "gpt-4o"}) {
		t.Fatalf("expected restored gpt-4o + models, got %+v err=%v", cfg.API, err)
	}

	// 6. Reload Store from disk -> both remembered models & cached model lists survive offline restart!
	st2, err := New(dir, "windows", sec)
	if err != nil {
		t.Fatal(err)
	}
	if got := st2.GetSettings().API; got.ProviderID != openai || got.Model != oaiModel || len(got.Models) != 2 {
		t.Fatalf("reloaded active provider/model/models mismatch: %+v", got)
	}
	if got := st2.GetModelForProvider(ds); got != dsModel {
		t.Fatalf("GetModelForProvider(deepseek) = %q, want %q", got, dsModel)
	}
	cfg, err = st2.UpdateAPIConfig(APIConfigPatch{ProviderID: &ds})
	if err != nil || cfg.API.Model != dsModel || len(cfg.API.Models) != 2 {
		t.Fatalf("reloaded switch to deepseek lost model/models: %+v err=%v", cfg.API, err)
	}
}

func TestClearedShortcutPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	if st.GetSettings().Shortcut != "double:alt" {
		t.Fatalf("expected default double:alt, got %q", st.GetSettings().Shortcut)
	}
	empty := ""
	if _, err := st.UpdateSettings(SettingsPatch{Shortcut: &empty}); err != nil {
		t.Fatal(err)
	}
	st2, err := New(dir, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	if got := st2.GetSettings().Shortcut; got != "" {
		t.Fatalf("cleared shortcut should persist as empty, got %q", got)
	}
}

func TestCorruptJSONAndUTF8BOMAndLegacyMigrationRecovery(t *testing.T) {
	// 1. UTF-8 BOM + legacy settings.json with OpenAI + stale model but NO key -> clears fake model to "".
	dir1 := t.TempDir()
	bomSettings := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"providerId":"openai","model":"gpt-4.1-mini","theme":"dark"}`)...)
	if err := os.WriteFile(filepath.Join(dir1, "settings.json"), bomSettings, 0o600); err != nil {
		t.Fatal(err)
	}
	st1, err := New(dir1, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	cfg1 := st1.GetSettings()
	if cfg1.API.ProviderID != providers.ProviderOpenAI || cfg1.API.Model != "" || cfg1.Theme != ThemeDark {
		t.Fatalf("unconfigured cloud provider with BOM must clear stale model, got %+v", cfg1)
	}

	// 2. Corrupt settings.json -> cleanly recovers defaults and backs up corrupt file.
	dir2 := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir2, "settings.json"), []byte("{not valid json"), 0o600)
	st2, err := New(dir2, "darwin", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	cfg2 := st2.GetSettings()
	if cfg2.Shortcut != "double:alt" || cfg2.API.ProviderID != providers.ProviderDeepSeek || cfg2.API.Model != "" {
		t.Fatalf("corrupt recovery did not restore clean defaults: %+v", cfg2)
	}
	if _, err := os.Stat(filepath.Join(dir2, "settings.json.corrupt")); err != nil {
		t.Fatalf("expected settings.json.corrupt backup: %v", err)
	}
	th := ThemeLight
	if _, err := st2.UpdateSettings(SettingsPatch{Theme: &th}); err != nil {
		t.Fatalf("save after corrupt recovery failed: %v", err)
	}

	// 3. Invalid providerId falls back cleanly without leaking model.
	dir3 := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir3, "settings.json"), []byte(`{"providerId":"unknown","model":"weird-model"}`), 0o600)
	st3, err := New(dir3, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	if got := st3.GetSettings().API; got.ProviderID != providers.ProviderDeepSeek || got.Model != "" {
		t.Fatalf("invalid provider leaked model: %+v", got)
	}
}

func TestSecretStoreErrorsPreserveConsistencyAndIsolatedSave(t *testing.T) {
	sec := &failingSecretStore{inner: NewMemorySecretStore()}
	st, err := New(t.TempDir(), "windows", sec)
	if err != nil {
		t.Fatal(err)
	}

	// Failing Set must not leave phantom key in memory.
	sec.failSet = errors.ErrUnsupported
	badKey := "sk-unsaved-12345678"
	cfg, err := st.UpdateAPIConfig(APIConfigPatch{APIKey: &badKey})
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
	if cfg.API.HasAPIKey || st.GetAPIKey(providers.ProviderDeepSeek) != "" {
		t.Fatalf("failed Set mutated in-memory apiKeys: %+v", cfg.API)
	}

	// Succeeding Set works, then failing Delete must keep key in memory.
	sec.failSet = nil
	goodKey := "sk-persisted-12345678"
	if _, err := st.UpdateAPIConfig(APIConfigPatch{APIKey: &goodKey}); err != nil {
		t.Fatal(err)
	}
	sec.failDel = errors.New("keychain locked")
	empty := ""
	cfg, err = st.UpdateAPIConfig(APIConfigPatch{APIKey: &empty})
	if err == nil {
		t.Fatal("expected delete error")
	}
	if !cfg.API.HasAPIKey || st.GetAPIKey(providers.ProviderDeepSeek) != goodKey {
		t.Fatalf("failed Delete cleared in-memory key: %+v", cfg.API)
	}

	// Clear succeeds, then failing Undo preserves backup until secret store recovers.
	sec.failDel = nil
	if _, err := st.SaveAPIKeyForProvider(providers.ProviderDeepSeek, ""); err != nil {
		t.Fatal(err)
	}
	sec.failSet = errors.New("transient error")
	if _, restored, err := st.UndoClearAPIKey(); err == nil || restored {
		t.Fatalf("expected undo error, got restored=%v err=%v", restored, err)
	}
	sec.failSet = nil
	cfg, restored, err := st.UndoClearAPIKey()
	if err != nil || !restored || !cfg.API.HasAPIKey {
		t.Fatalf("backup should survive failed undo and restore on retry: restored=%v err=%v cfg=%+v", restored, err, cfg.API)
	}

	// SaveAPIKeyForProvider must NOT switch active provider when another provider is active.
	openai := providers.ProviderOpenAI
	oaiKey := "sk-oai-9999999999"
	if _, err := st.UpdateAPIConfig(APIConfigPatch{ProviderID: &openai, APIKey: &oaiKey}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateProviderModels(openai, []string{"gpt-4o"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = st.SaveAPIKeyForProvider(providers.ProviderDeepSeek, "sk-deepseek-updated-9999")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.ProviderID != openai || cfg.API.Model != "gpt-4o" {
		t.Fatalf("SaveAPIKeyForProvider switched active provider/model: %+v", cfg.API)
	}
	if st.GetAPIKey(providers.ProviderDeepSeek) != "sk-deepseek-updated-9999" {
		t.Fatalf("SaveAPIKeyForProvider did not persist target provider key")
	}
}

func TestConfiguredProvidersSnapshot(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}

	cfg := st.GetSettings()
	if len(cfg.API.ConfiguredProviders) != 0 {
		t.Fatalf("brand new store should have empty ConfiguredProviders, got %+v", cfg.API.ConfiguredProviders)
	}

	cfg, err = st.SaveAPIKeyForProvider(providers.ProviderDeepSeek, "sk-ds-1234567890")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = st.SaveAPIKeyForProvider(providers.ProviderOpenAI, "sk-oai-1234567890")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = st.UpdateProviderModels(providers.ProviderOllama, []string{"qwen3:8b"})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.API.ConfiguredProviders[providers.ProviderDeepSeek] ||
		!cfg.API.ConfiguredProviders[providers.ProviderOpenAI] ||
		!cfg.API.ConfiguredProviders[providers.ProviderOllama] ||
		cfg.API.ConfiguredProviders[providers.ProviderQwen] {
		t.Fatalf("unexpected ConfiguredProviders = %+v", cfg.API.ConfiguredProviders)
	}

	// Clearing DeepSeek key removes it from ConfiguredProviders; Undo restores it.
	cfg, err = st.SaveAPIKeyForProvider(providers.ProviderDeepSeek, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.ConfiguredProviders[providers.ProviderDeepSeek] {
		t.Fatalf("cleared deepseek should not be marked configured: %+v", cfg.API.ConfiguredProviders)
	}
	cfg, restored, err := st.UndoClearAPIKey()
	if err != nil || !restored || !cfg.API.ConfiguredProviders[providers.ProviderDeepSeek] {
		t.Fatalf("undo should restore deepseek configured state: restored=%v err=%v cfg=%+v", restored, err, cfg.API.ConfiguredProviders)
	}
}

func TestFileSecretStorePersistenceAndRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secrets.json")

	fs := NewFileSecretStore(path)
	if _, err := fs.Get("api-key:deepseek"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound on empty store, got %v", err)
	}

	if err := fs.Set("api-key:deepseek", "sk-local-1234567890"); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("expected secrets.json on disk: %v", err)
	}
	if runtime.GOOS != "windows" {
		// Windows NTFS does not expose POSIX group/other permission bits (os.Stat reports 0666).
		if mode := info.Mode().Perm(); mode&0o077 != 0 {
			t.Fatalf("expected owner-only permissions on secrets.json, got %o", mode)
		}
	}

	// Reload from disk and verify persistence.
	fs2 := NewFileSecretStore(path)
	got, err := fs2.Get("api-key:deepseek")
	if err != nil || got != "sk-local-1234567890" {
		t.Fatalf("reloaded key = %q err=%v, want sk-local-1234567890", got, err)
	}

	if err := fs2.Delete("api-key:deepseek"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	fs3 := NewFileSecretStore(path)
	if _, err := fs3.Get("api-key:deepseek"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("expected ErrSecretNotFound after delete & reload, got %v", err)
	}

	// Corrupt secrets.json backs up and recovers cleanly as empty.
	if err := os.WriteFile(path, []byte("{bad-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs4 := NewFileSecretStore(path)
	if _, err := fs4.Get("api-key:deepseek"); !errors.Is(err, ErrSecretNotFound) {
		t.Fatalf("expected empty recovery on corrupt file, got %v", err)
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Fatalf("expected corrupt backup file: %v", err)
	}
}

func TestScreenContextSettingDefaultAndPersistence(t *testing.T) {
	dir := t.TempDir()
	st, err := New(dir, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	if !st.GetSettings().ScreenContext {
		t.Fatal("expected ScreenContext to default to true")
	}
	off := false
	updated, err := st.UpdateSettings(SettingsPatch{ScreenContext: &off})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ScreenContext {
		t.Fatal("expected ScreenContext=false after update")
	}
	reloaded, err := New(dir, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.GetSettings().ScreenContext {
		t.Fatal("expected ScreenContext=false persisted across reload")
	}
}

func TestVoiceConfigPersistenceAndSecrets(t *testing.T) {
	dir := t.TempDir()
	sec := NewMemorySecretStore()
	st, err := New(dir, "windows", sec)
	if err != nil {
		t.Fatal(err)
	}
	cfg := st.GetSettings()
	if cfg.Voice.Shortcut != "hold:alt" || cfg.Voice.ProviderID != asr.ProviderDeepSeek || !cfg.Voice.SoundFeedback || cfg.Voice.VolcResourceID != asr.DefaultVolcResourceID {
		t.Fatalf("unexpected default voice config: %+v", cfg.Voice)
	}

	nextSc := "hold:ralt"
	nextProv := asr.ProviderVolcengine
	nextRes := asr.VolcResourceBig1Duration
	nextDev := "1"
	soundOff := false
	updated, err := st.UpdateVoiceConfig(VoiceConfigPatch{
		Shortcut:       &nextSc,
		ProviderID:     &nextProv,
		VolcResourceID: &nextRes,
		InputDeviceID:  &nextDev,
		SoundFeedback:  &soundOff,
	})
	if err != nil {
		t.Fatalf("UpdateVoiceConfig failed: %v", err)
	}
	if updated.Voice.Shortcut != "hold:alt" || updated.Voice.ProviderID != nextProv || updated.Voice.VolcResourceID != nextRes || updated.Voice.InputDeviceID != nextDev || updated.Voice.SoundFeedback {
		t.Fatalf("unexpected updated voice config: %+v", updated.Voice)
	}

	updated, err = st.SaveVolcAPIKey("volc-secret-12345678")
	if err != nil || !updated.Voice.HasVolcAPIKey || st.GetVolcAPIKey() != "volc-secret-12345678" {
		t.Fatalf("SaveVolcAPIKey failed: %+v err=%v", updated.Voice, err)
	}

	// Clear + Undo restores Volcengine key within TTL, and expires cleanly afterwards.
	now := time.Unix(1700000000, 0)
	st.nowFunc = func() time.Time { return now }
	if updated, err = st.SaveVolcAPIKey(""); err != nil || updated.Voice.HasVolcAPIKey {
		t.Fatalf("clearing Volc API key failed: %+v err=%v", updated.Voice, err)
	}
	now = now.Add(2 * time.Second)
	updated, restored, err := st.UndoClearVolcAPIKey()
	if err != nil || !restored || !updated.Voice.HasVolcAPIKey || st.GetVolcAPIKey() != "volc-secret-12345678" {
		t.Fatalf("UndoClearVolcAPIKey failed: restored=%v cfg=%+v err=%v", restored, updated.Voice, err)
	}
	if _, err = st.SaveVolcAPIKey(""); err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Second)
	if _, restored, err = st.UndoClearVolcAPIKey(); err != nil || restored {
		t.Fatalf("expected expired Volc undo to fail, got restored=%v err=%v", restored, err)
	}
	if updated, err = st.SaveVolcAPIKey("volc-secret-12345678"); err != nil {
		t.Fatal(err)
	}

	reloaded, err := New(dir, "windows", sec)
	if err != nil {
		t.Fatal(err)
	}
	rcfg := reloaded.GetSettings()
	if rcfg.Voice.Shortcut != "hold:alt" || rcfg.Voice.ProviderID != nextProv || rcfg.Voice.VolcResourceID != nextRes || rcfg.Voice.InputDeviceID != nextDev || rcfg.Voice.SoundFeedback || !rcfg.Voice.HasVolcAPIKey {
		t.Fatalf("voice config did not persist across reload: %+v", rcfg.Voice)
	}

	// Legacy side-specific shortcuts on disk normalize to generic keys on load.
	legacyDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(legacyDir, "settings.json"), []byte(`{"shortcut":"double:rctrl","voiceShortcut":"hold:lalt"}`), 0o600)
	legacyStore, err := New(legacyDir, "windows", NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	lcfg := legacyStore.GetSettings()
	if lcfg.Shortcut != "double:ctrl" || lcfg.Voice.Shortcut != "hold:alt" {
		t.Fatalf("expected legacy side-specific shortcuts normalized, got polish=%q voice=%q", lcfg.Shortcut, lcfg.Voice.Shortcut)
	}
}

