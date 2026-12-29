package store

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"hone/internal/providers"
	"hone/internal/shortcut"
)

type ThemePreference string

const (
	ThemeSystem ThemePreference = "system"
	ThemeLight  ThemePreference = "light"
	ThemeDark   ThemePreference = "dark"
)

type APIConfig struct {
	ProviderID          providers.ProviderID          `json:"providerId"`
	Model               string                        `json:"model"`
	Models              []string                      `json:"models,omitempty"`
	HasAPIKey           bool                          `json:"hasApiKey"`
	APIKeyHint          string                        `json:"apiKeyHint"`
	ConfiguredProviders map[providers.ProviderID]bool `json:"configuredProviders,omitempty"`
}

type Settings struct {
	Shortcut                   string          `json:"shortcut"`
	Theme                      ThemePreference `json:"theme"`
	RestoreClipboardAfterPaste bool            `json:"restoreClipboardAfterPaste"`
	ScreenContext              bool            `json:"screenContext"`
	LaunchAtLogin              bool            `json:"launchAtLogin"`
	OnboardingDismissed        bool            `json:"onboardingDismissed"`
	API                        APIConfig       `json:"api"`
}

type RecentRecord struct {
	ID           string `json:"id"`
	Timestamp    int64  `json:"timestamp"`
	OriginalText string `json:"originalText"`
	PolishedText string `json:"polishedText"`
	TargetApp    string `json:"targetApp,omitempty"`
}

type SecretStore interface {
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

var ErrSecretNotFound = errors.New("secret not found")

type MemorySecretStore struct {
	mu   sync.Mutex
	data map[string]string
}

func NewMemorySecretStore() *MemorySecretStore {
	return &MemorySecretStore{data: make(map[string]string)}
}

func (m *MemorySecretStore) Get(key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[key]
	if !ok {
		return "", ErrSecretNotFound
	}
	return v, nil
}

func (m *MemorySecretStore) Set(key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = value
	return nil
}

func (m *MemorySecretStore) Delete(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}

// FileSecretStore persists API keys as an owner-only JSON file (0600) inside
// the app's local config directory so Reword never triggers OS keychain prompts.
type FileSecretStore struct {
	mu   sync.Mutex
	path string
	data map[string]string
}

func NewFileSecretStore(path string) *FileSecretStore {
	fs := &FileSecretStore{
		path: path,
		data: make(map[string]string),
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fs
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var parsed map[string]string
	if err := json.Unmarshal(raw, &parsed); err == nil {
		if parsed != nil {
			fs.data = parsed
		}
	} else if len(bytes.TrimSpace(raw)) > 0 {
		log.Printf("reword store: corrupt secrets.json recovered with empty map: %v", err)
		backupCorruptFile(path)
	}
	return fs
}

func (f *FileSecretStore) Get(key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.data[key]
	if !ok {
		return "", ErrSecretNotFound
	}
	return v, nil
}

func (f *FileSecretStore) Set(key, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	prev, hadPrev := f.data[key]
	f.data[key] = value
	if err := f.saveLocked(); err != nil {
		if hadPrev {
			f.data[key] = prev
		} else {
			delete(f.data, key)
		}
		return err
	}
	return nil
}

func (f *FileSecretStore) Delete(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	prev, hadPrev := f.data[key]
	if !hadPrev {
		return nil
	}
	delete(f.data, key)
	if err := f.saveLocked(); err != nil {
		f.data[key] = prev
		return err
	}
	return nil
}

func (f *FileSecretStore) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f.data, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(f.path, b)
}

type persistedSettings struct {
	Shortcut                   *string              `json:"shortcut,omitempty"`
	Theme                      ThemePreference      `json:"theme"`
	RestoreClipboardAfterPaste *bool                `json:"restoreClipboardAfterPaste,omitempty"`
	ScreenContext              *bool                `json:"screenContext,omitempty"`
	LaunchAtLogin              bool                 `json:"launchAtLogin"`
	OnboardingDismissed        bool                 `json:"onboardingDismissed"`
	ProviderID                 providers.ProviderID `json:"providerId"`
	Model                      string               `json:"model"`
	ModelByProvider            map[string]string    `json:"modelByProvider,omitempty"`
	ModelsByProvider           map[string][]string  `json:"modelsByProvider,omitempty"`
}

type clearedKeyBackup struct {
	providerID providers.ProviderID
	key        string
	model      string
	models     []string
	expiresAt  time.Time
}

const (
	maxRecents      = 20
	undoKeyDuration = 5200 * time.Millisecond
)

type Store struct {
	mu             sync.Mutex
	dataDir        string
	platform       string
	secrets        SecretStore
	settings       persistedSettings
	recents        []RecentRecord
	apiKeys        map[providers.ProviderID]string
	lastClearedKey *clearedKeyBackup
	nowFunc        func() time.Time
}

func New(dataDir, platform string, secrets SecretStore) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	if secrets == nil {
		secrets = NewMemorySecretStore()
	}

	s := &Store{
		dataDir:  dataDir,
		platform: platform,
		secrets:  secrets,
		apiKeys:  make(map[providers.ProviderID]string),
		nowFunc:  time.Now,
	}
	s.load()
	return s, nil
}

func (s *Store) settingsPath() string { return filepath.Join(s.dataDir, "settings.json") }
func (s *Store) recentsPath() string  { return filepath.Join(s.dataDir, "recents.json") }

// DataDir returns the active configuration directory path, ensuring it exists.
func (s *Store) DataDir() string {
	s.mu.Lock()
	dir := s.dataDir
	s.mu.Unlock()
	if dir != "" {
		_ = os.MkdirAll(dir, 0o700)
	}
	return dir
}

func secretKeyName(id providers.ProviderID) string {
	return "api-key:" + string(id)
}

func backupCorruptFile(path string) {
	backup := path + ".corrupt"
	_ = os.Remove(backup)
	_ = os.Rename(path, backup)
}

func (s *Store) load() {
	trueVal := true
	screenCtxDef := true
	defShortcut := shortcut.DefaultForPlatform(s.platform)
	s.settings = persistedSettings{
		Shortcut:                   &defShortcut,
		Theme:                      ThemeSystem,
		RestoreClipboardAfterPaste: &trueVal,
		ScreenContext:              &screenCtxDef,
		ProviderID:                 providers.DefaultProviderID,
		Model:                      "",
		ModelByProvider:            make(map[string]string),
		ModelsByProvider:           make(map[string][]string),
	}

	// Read secrets first so we can avoid keeping stale hardcoded model names
	// for cloud providers that have no configured API key.
	for _, spec := range providers.All {
		val, err := s.secrets.Get(secretKeyName(spec.ID))
		if err == nil {
			if trimmed := strings.TrimSpace(val); trimmed != "" {
				s.apiKeys[spec.ID] = trimmed
			}
		} else if !errors.Is(err, ErrSecretNotFound) {
			log.Printf("reword store: failed to read secret for %s: %v", spec.ID, err)
		}
	}

	if raw, err := os.ReadFile(s.settingsPath()); err == nil {
		raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		var parsed persistedSettings
		if err := json.Unmarshal(raw, &parsed); err == nil {
			if parsed.Shortcut != nil {
				sc := strings.TrimSpace(*parsed.Shortcut)
				s.settings.Shortcut = &sc
			}
			switch parsed.Theme {
			case ThemeSystem, ThemeLight, ThemeDark:
				s.settings.Theme = parsed.Theme
			}
			if parsed.RestoreClipboardAfterPaste != nil {
				v := *parsed.RestoreClipboardAfterPaste
				s.settings.RestoreClipboardAfterPaste = &v
			}
			if parsed.ScreenContext != nil {
				v := *parsed.ScreenContext
				s.settings.ScreenContext = &v
			}
			s.settings.LaunchAtLogin = parsed.LaunchAtLogin
			s.settings.OnboardingDismissed = parsed.OnboardingDismissed

			if parsed.ModelsByProvider != nil {
				cleanModels := make(map[string][]string, len(parsed.ModelsByProvider))
				for k, list := range parsed.ModelsByProvider {
					if !providers.IsValid(k) {
						continue
					}
					pid := providers.ProviderID(k)
					if providers.Get(pid).RequiresKey && s.apiKeys[pid] == "" {
						continue
					}
					if filtered := providers.FilterAndRankModels(pid, list); len(filtered) > 0 {
						cleanModels[k] = filtered
					}
				}
				s.settings.ModelsByProvider = cleanModels
			}

			if parsed.ModelByProvider != nil {
				cleanMap := make(map[string]string, len(parsed.ModelByProvider))
				for k, v := range parsed.ModelByProvider {
					if !providers.IsValid(k) || strings.TrimSpace(v) == "" {
						continue
					}
					pid := providers.ProviderID(k)
					if providers.Get(pid).RequiresKey && s.apiKeys[pid] == "" {
						continue
					}
					cleanMap[k] = strings.TrimSpace(v)
				}
				s.settings.ModelByProvider = cleanMap
			}

			rawPID := strings.TrimSpace(string(parsed.ProviderID))
			if rawPID == "" || providers.IsValid(rawPID) {
				if rawPID != "" {
					s.settings.ProviderID = providers.ProviderID(rawPID)
				}
				spec := providers.Get(s.settings.ProviderID)
				cached := s.settings.ModelsByProvider[string(spec.ID)]
				if spec.RequiresKey && s.apiKeys[spec.ID] == "" {
					// Cloud provider without key has no usable model yet.
					s.settings.Model = ""
				} else if len(cached) > 0 {
					cand := strings.TrimSpace(parsed.Model)
					if cand == "" {
						cand = s.settings.ModelByProvider[string(spec.ID)]
					}
					s.settings.Model = providers.PickDefaultModel(spec.ID, cached, cand)
				} else if m := strings.TrimSpace(parsed.Model); m != "" {
					s.settings.Model = m
				} else if prev := strings.TrimSpace(s.settings.ModelByProvider[string(spec.ID)]); prev != "" {
					s.settings.Model = prev
				} else {
					s.settings.Model = ""
				}
			}
		} else if len(bytes.TrimSpace(raw)) > 0 {
			log.Printf("reword store: corrupt settings.json recovered with defaults: %v", err)
			backupCorruptFile(s.settingsPath())
		}
	}

	if s.settings.ModelByProvider == nil {
		s.settings.ModelByProvider = make(map[string]string)
	}
	if s.settings.ModelsByProvider == nil {
		s.settings.ModelsByProvider = make(map[string][]string)
	}
	if strings.TrimSpace(s.settings.Model) != "" {
		if _, ok := s.settings.ModelByProvider[string(s.settings.ProviderID)]; !ok {
			s.settings.ModelByProvider[string(s.settings.ProviderID)] = strings.TrimSpace(s.settings.Model)
		}
	}

	if raw, err := os.ReadFile(s.recentsPath()); err == nil {
		raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		var list []RecentRecord
		if err := json.Unmarshal(raw, &list); err == nil {
			if len(list) > maxRecents {
				list = list[:maxRecents]
			}
			s.recents = list
		} else if len(bytes.TrimSpace(raw)) > 0 {
			log.Printf("reword store: corrupt recents.json recovered with empty history: %v", err)
			backupCorruptFile(s.recentsPath())
		}
	}
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()

	if err := f.Chmod(0o600); err != nil {
		_ = err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		if werr := os.WriteFile(path, data, 0o600); werr != nil {
			return werr
		}
		return nil
	}
	cleanup = false
	return nil
}

func (s *Store) saveSettingsLocked() error {
	raw, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.settingsPath(), raw)
}

func (s *Store) saveRecentsLocked() error {
	raw, err := json.MarshalIndent(s.recents, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.recentsPath(), raw)
}

func (s *Store) snapshotLocked() Settings {
	spec := providers.Get(s.settings.ProviderID)
	key := s.apiKeys[spec.ID]
	model := strings.TrimSpace(s.settings.Model)
	models := slices.Clone(s.settings.ModelsByProvider[string(spec.ID)])
	configured := make(map[providers.ProviderID]bool, len(providers.All))
	for _, p := range providers.All {
		if p.RequiresKey {
			if strings.TrimSpace(s.apiKeys[p.ID]) != "" {
				configured[p.ID] = true
			}
		} else if len(s.settings.ModelsByProvider[string(p.ID)]) > 0 {
			configured[p.ID] = true
		}
	}
	restore := true
	if s.settings.RestoreClipboardAfterPaste != nil {
		restore = *s.settings.RestoreClipboardAfterPaste
	}
	screenCtx := true
	if s.settings.ScreenContext != nil {
		screenCtx = *s.settings.ScreenContext
	}
	sc := ""
	if s.settings.Shortcut != nil {
		sc = *s.settings.Shortcut
	}
	return Settings{
		Shortcut:                   sc,
		Theme:                      s.settings.Theme,
		RestoreClipboardAfterPaste: restore,
		ScreenContext:              screenCtx,
		LaunchAtLogin:              s.settings.LaunchAtLogin,
		OnboardingDismissed:        s.settings.OnboardingDismissed,
		API: APIConfig{
			ProviderID:          spec.ID,
			Model:               model,
			Models:              models,
			HasAPIKey:           key != "",
			APIKeyHint:          providers.MaskAPIKey(key),
			ConfiguredProviders: configured,
		},
	}
}

func (s *Store) GetSettings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// GetModelForProvider returns the remembered real model for providerID, or "" if none.
func (s *Store) GetModelForProvider(providerID providers.ProviderID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !providers.IsValid(string(providerID)) {
		providerID = s.settings.ProviderID
	}
	if providerID == s.settings.ProviderID {
		return strings.TrimSpace(s.settings.Model)
	}
	return strings.TrimSpace(s.settings.ModelByProvider[string(providerID)])
}

// GetModelsForProvider returns the cached real models fetched for providerID.
func (s *Store) GetModelsForProvider(providerID providers.ProviderID) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !providers.IsValid(string(providerID)) {
		providerID = s.settings.ProviderID
	}
	return slices.Clone(s.settings.ModelsByProvider[string(providerID)])
}

type SettingsPatch struct {
	Shortcut                   *string
	Theme                      *ThemePreference
	RestoreClipboardAfterPaste *bool
	ScreenContext              *bool
	LaunchAtLogin              *bool
	OnboardingDismissed        *bool
}

func (s *Store) UpdateSettings(patch SettingsPatch) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if patch.Shortcut != nil {
		sc := strings.TrimSpace(*patch.Shortcut)
		s.settings.Shortcut = &sc
	}
	if patch.Theme != nil {
		switch *patch.Theme {
		case ThemeSystem, ThemeLight, ThemeDark:
			s.settings.Theme = *patch.Theme
		}
	}
	if patch.RestoreClipboardAfterPaste != nil {
		v := *patch.RestoreClipboardAfterPaste
		s.settings.RestoreClipboardAfterPaste = &v
	}
	if patch.ScreenContext != nil {
		v := *patch.ScreenContext
		s.settings.ScreenContext = &v
	}
	if patch.LaunchAtLogin != nil {
		s.settings.LaunchAtLogin = *patch.LaunchAtLogin
	}
	if patch.OnboardingDismissed != nil {
		s.settings.OnboardingDismissed = *patch.OnboardingDismissed
	}
	if err := s.saveSettingsLocked(); err != nil {
		return s.snapshotLocked(), err
	}
	return s.snapshotLocked(), nil
}

type APIConfigPatch struct {
	ProviderID *providers.ProviderID
	Model      *string
	APIKey     *string // non-nil updates or clears key; empty string clears key
}

func (s *Store) applyAPIKeyLocked(targetProvider providers.ProviderID, rawKey string) error {
	trimmed := strings.TrimSpace(rawKey)
	if trimmed == "" {
		if err := s.secrets.Delete(secretKeyName(targetProvider)); err != nil && !errors.Is(err, ErrSecretNotFound) {
			return err
		}
		prevModel := s.settings.ModelByProvider[string(targetProvider)]
		if targetProvider == s.settings.ProviderID && strings.TrimSpace(s.settings.Model) != "" {
			prevModel = strings.TrimSpace(s.settings.Model)
		}
		prevModels := slices.Clone(s.settings.ModelsByProvider[string(targetProvider)])
		if prev := s.apiKeys[targetProvider]; prev != "" {
			s.lastClearedKey = &clearedKeyBackup{
				providerID: targetProvider,
				key:        prev,
				model:      prevModel,
				models:     prevModels,
				expiresAt:  s.nowFunc().Add(undoKeyDuration),
			}
		}
		delete(s.apiKeys, targetProvider)
		delete(s.settings.ModelsByProvider, string(targetProvider))
		delete(s.settings.ModelByProvider, string(targetProvider))
		if targetProvider == s.settings.ProviderID {
			s.settings.Model = ""
		}
		return nil
	}
	if err := s.secrets.Set(secretKeyName(targetProvider), trimmed); err != nil {
		return err
	}
	s.apiKeys[targetProvider] = trimmed
	s.lastClearedKey = nil
	return nil
}

func (s *Store) UpdateAPIConfig(patch APIConfigPatch) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	targetProvider := s.settings.ProviderID
	if patch.ProviderID != nil && providers.IsValid(string(*patch.ProviderID)) {
		if *patch.ProviderID != s.settings.ProviderID {
			if s.settings.ModelByProvider == nil {
				s.settings.ModelByProvider = make(map[string]string)
			}
			if strings.TrimSpace(s.settings.Model) != "" {
				s.settings.ModelByProvider[string(s.settings.ProviderID)] = strings.TrimSpace(s.settings.Model)
			}
			targetProvider = *patch.ProviderID
			s.settings.ProviderID = targetProvider

			cached := s.settings.ModelsByProvider[string(targetProvider)]
			prev := strings.TrimSpace(s.settings.ModelByProvider[string(targetProvider)])
			spec := providers.Get(targetProvider)
			if spec.RequiresKey && s.apiKeys[targetProvider] == "" {
				s.settings.Model = ""
			} else if len(cached) > 0 {
				s.settings.Model = providers.PickDefaultModel(targetProvider, cached, prev)
			} else if prev != "" {
				s.settings.Model = prev
			} else {
				s.settings.Model = ""
			}
		}
	}

	if patch.Model != nil {
		m := strings.TrimSpace(*patch.Model)
		s.settings.Model = m
		if s.settings.ModelByProvider == nil {
			s.settings.ModelByProvider = make(map[string]string)
		}
		if m == "" {
			delete(s.settings.ModelByProvider, string(targetProvider))
		} else {
			s.settings.ModelByProvider[string(targetProvider)] = m
		}
	}

	if patch.APIKey != nil {
		if err := s.applyAPIKeyLocked(targetProvider, *patch.APIKey); err != nil {
			return s.snapshotLocked(), err
		}
	}

	if err := s.saveSettingsLocked(); err != nil {
		return s.snapshotLocked(), err
	}
	return s.snapshotLocked(), nil
}

// UpdateProviderModels caches the real filtered models fetched from /v1/models for id
// and reconciles that provider's selected model via providers.PickDefaultModel.
func (s *Store) UpdateProviderModels(id providers.ProviderID, models []string) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !providers.IsValid(string(id)) {
		return s.snapshotLocked(), nil
	}
	if s.settings.ModelsByProvider == nil {
		s.settings.ModelsByProvider = make(map[string][]string)
	}
	if s.settings.ModelByProvider == nil {
		s.settings.ModelByProvider = make(map[string]string)
	}

	filtered := providers.FilterAndRankModels(id, models)
	if len(filtered) == 0 {
		delete(s.settings.ModelsByProvider, string(id))
		delete(s.settings.ModelByProvider, string(id))
		if id == s.settings.ProviderID {
			s.settings.Model = ""
		}
	} else {
		s.settings.ModelsByProvider[string(id)] = filtered
		prevModel := s.settings.ModelByProvider[string(id)]
		if id == s.settings.ProviderID && strings.TrimSpace(s.settings.Model) != "" {
			prevModel = strings.TrimSpace(s.settings.Model)
		}
		chosen := providers.PickDefaultModel(id, filtered, prevModel)
		s.settings.ModelByProvider[string(id)] = chosen
		if id == s.settings.ProviderID {
			s.settings.Model = chosen
		}
	}

	if err := s.saveSettingsLocked(); err != nil {
		return s.snapshotLocked(), err
	}
	return s.snapshotLocked(), nil
}

// SaveAPIKeyForProvider saves or clears the API key strictly for providerID
// without changing the currently active ProviderID or another provider's Model.
func (s *Store) SaveAPIKeyForProvider(providerID providers.ProviderID, rawKey string) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !providers.IsValid(string(providerID)) {
		providerID = s.settings.ProviderID
	}
	if err := s.applyAPIKeyLocked(providerID, rawKey); err != nil {
		return s.snapshotLocked(), err
	}
	if err := s.saveSettingsLocked(); err != nil {
		return s.snapshotLocked(), err
	}
	return s.snapshotLocked(), nil
}

func (s *Store) UndoClearAPIKey() (Settings, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastClearedKey == nil || s.nowFunc().After(s.lastClearedKey.expiresAt) {
		s.lastClearedKey = nil
		return s.snapshotLocked(), false, nil
	}
	backup := s.lastClearedKey
	if err := s.secrets.Set(secretKeyName(backup.providerID), backup.key); err != nil {
		return s.snapshotLocked(), false, err
	}
	s.lastClearedKey = nil
	s.apiKeys[backup.providerID] = backup.key
	if s.settings.ModelsByProvider == nil {
		s.settings.ModelsByProvider = make(map[string][]string)
	}
	if s.settings.ModelByProvider == nil {
		s.settings.ModelByProvider = make(map[string]string)
	}
	if len(backup.models) > 0 {
		s.settings.ModelsByProvider[string(backup.providerID)] = slices.Clone(backup.models)
	}
	if strings.TrimSpace(backup.model) != "" {
		s.settings.ModelByProvider[string(backup.providerID)] = strings.TrimSpace(backup.model)
		if backup.providerID == s.settings.ProviderID {
			s.settings.Model = strings.TrimSpace(backup.model)
		}
	}
	if err := s.saveSettingsLocked(); err != nil {
		return s.snapshotLocked(), true, err
	}
	return s.snapshotLocked(), true, nil
}

func (s *Store) GetAPIKey(providerID providers.ProviderID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.apiKeys[providerID]
}

func (s *Store) AddRecent(originalText, polishedText, targetApp string) RecentRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	var idBytes [6]byte
	_, _ = rand.Read(idBytes[:])
	rec := RecentRecord{
		ID:           hex.EncodeToString(idBytes[:]),
		Timestamp:    s.nowFunc().UnixMilli(),
		OriginalText: originalText,
		PolishedText: polishedText,
		TargetApp:    targetApp,
	}
	s.recents = append([]RecentRecord{rec}, s.recents...)
	if len(s.recents) > maxRecents {
		s.recents = s.recents[:maxRecents]
	}
	_ = s.saveRecentsLocked()
	return rec
}

func (s *Store) GetRecents() []RecentRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RecentRecord, len(s.recents))
	copy(out, s.recents)
	return out
}

func (s *Store) ClearRecents() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recents = nil
	return s.saveRecentsLocked()
}
