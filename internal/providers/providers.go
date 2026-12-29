package providers

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type ProviderID string

const (
	ProviderDeepSeek   ProviderID = "deepseek"
	ProviderOpenAI     ProviderID = "openai"
	ProviderQwen       ProviderID = "qwen"
	ProviderOpenRouter ProviderID = "openrouter"
	ProviderOllama     ProviderID = "ollama"
)

type Spec struct {
	ID              ProviderID
	Label           string
	BaseURL         string
	PreferredModels []string
	RequiresKey     bool
}

// All lists the 5 fixed OpenAI-compatible providers. Official Base URLs are
// hardcoded here and never exposed or editable in the UI. PreferredModels is
// used solely for ordering/default selection among models actually returned
// by the provider's /v1/models endpoint — never as fake available models.
var All = []Spec{
	{
		ID:              ProviderDeepSeek,
		Label:           "DeepSeek",
		BaseURL:         "https://api.deepseek.com/v1",
		PreferredModels: []string{"deepseek-chat", "deepseek-reasoner"},
		RequiresKey:     true,
	},
	{
		ID:              ProviderOpenAI,
		Label:           "OpenAI",
		BaseURL:         "https://api.openai.com/v1",
		PreferredModels: []string{"gpt-4.1-mini", "gpt-4.1", "gpt-4o-mini", "gpt-4o", "gpt-5-mini", "gpt-5"},
		RequiresKey:     true,
	},
	{
		ID:              ProviderQwen,
		Label:           "通义千问",
		BaseURL:         "https://dashscope.aliyuncs.com/compatible-mode/v1",
		PreferredModels: []string{"qwen-plus", "qwen-turbo", "qwen-max", "qwen-long"},
		RequiresKey:     true,
	},
	{
		ID:      ProviderOpenRouter,
		Label:   "OpenRouter",
		BaseURL: "https://openrouter.ai/api/v1",
		PreferredModels: []string{
			"google/gemini-2.5-flash",
			"openai/gpt-4.1-mini",
			"anthropic/claude-sonnet-4",
			"deepseek/deepseek-chat",
		},
		RequiresKey: true,
	},
	{
		ID:              ProviderOllama,
		Label:           "Ollama",
		BaseURL:         "http://127.0.0.1:11434/v1",
		PreferredModels: []string{"qwen3:8b", "qwen2.5:7b", "qwen2.5:14b", "deepseek-r1:8b", "llama3.1:8b", "gemma3:4b"},
		RequiresKey:     false,
	},
}

const (
	DefaultProviderID  = ProviderDeepSeek
	maxDisplayedModels = 80
)

var (
	nonChatModelRe  = regexp.MustCompile(`(?i)(^|[/:_.-])(embedding|embed|text-embedding|whisper|tts|dall-e|gpt-image|moderation|omni-moderation|babbage|davinci|sora|realtime|transcribe|audio|image-gen|rerank|flux|stable-diffusion)($|[^a-z])`)
	datedSnapshotRe = regexp.MustCompile(`(^|[_:/-])(20\d{2}[-_]?\d{2}[-_]?\d{2}|(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01]))($|[^0-9])`)
	localEndpRe     = regexp.MustCompile(`(?i)^https?://(127\.0\.0\.1|localhost|\[::1\])(:\d+)?(/|$)`)
	authErrRe       = regexp.MustCompile(`(?i)invalid[_ ]api[_ ]key|unauthorized|authentication`)
	quotaErrRe      = regexp.MustCompile(`(?i)insufficient[_ ]quota|balance|credit`)
	notFoundErrRe   = regexp.MustCompile(`(?i)model.*not found`)
	rateLimitErrRe  = regexp.MustCompile(`(?i)rate limit|too many requests`)
	netErrRe        = regexp.MustCompile(`(?i)connection refused|no such host|dial tcp|eof|network is unreachable|connectex|connection reset|wsarecv|wsasend|proxyconnect|tls:|x509:`)
	timeoutErrRe    = regexp.MustCompile(`(?i)deadline exceeded|timeout|timed out`)
)

func IsValid(id string) bool {
	for _, p := range All {
		if string(p.ID) == id {
			return true
		}
	}
	return false
}

func Get(id ProviderID) Spec {
	for _, p := range All {
		if p.ID == id {
			return p
		}
	}
	return All[0]
}

// FilterAndRankModels filters non-chat models out of a provider's real /v1/models
// response, deduplicates them, places PreferredModels matches first, then clean
// non-dated chat IDs, then dated snapshots, capped at 80 models.
// It NEVER invents or injects models that were not present in remote.
func FilterAndRankModels(id ProviderID, remote []string) []string {
	if len(remote) == 0 {
		return nil
	}
	spec := Get(id)
	seen := make(map[string]struct{}, len(remote))
	valid := make([]string, 0, len(remote))
	validSet := make(map[string]struct{}, len(remote))

	for _, raw := range remote {
		m := strings.TrimSpace(raw)
		if m == "" || nonChatModelRe.MatchString(m) {
			continue
		}
		if _, dup := seen[m]; dup {
			continue
		}
		seen[m] = struct{}{}
		valid = append(valid, m)
		validSet[m] = struct{}{}
	}
	if len(valid) == 0 {
		return nil
	}

	out := make([]string, 0, min(len(valid), maxDisplayedModels))
	emitted := make(map[string]struct{}, len(valid))

	// 1. PreferredModels that actually exist in remote, in preferred order.
	for _, pref := range spec.PreferredModels {
		if _, ok := validSet[pref]; ok {
			if _, done := emitted[pref]; !done {
				emitted[pref] = struct{}{}
				out = append(out, pref)
			}
		}
	}

	// 2. Partition remaining real models into clean non-dated chat IDs vs dated snapshots.
	var clean []string
	var dated []string
	for _, m := range valid {
		if _, done := emitted[m]; done {
			continue
		}
		if datedSnapshotRe.MatchString(m) {
			dated = append(dated, m)
		} else {
			clean = append(clean, m)
		}
	}

	// Sort remaining buckets deterministically (case-insensitive) for scannable dropdowns.
	cmpFold := func(a, b string) int {
		la, lb := strings.ToLower(a), strings.ToLower(b)
		if la < lb {
			return -1
		}
		if la > lb {
			return 1
		}
		return strings.Compare(a, b)
	}
	slices.SortFunc(clean, cmpFold)
	slices.SortFunc(dated, cmpFold)

	out = append(out, clean...)
	out = append(out, dated...)
	if len(out) > maxDisplayedModels {
		out = out[:maxDisplayedModels]
	}
	return out
}

// PickDefaultModel selects the best model from real available models:
// keeps current if it exists in available, else first PreferredModels match
// present in available, else available[0], else "".
func PickDefaultModel(id ProviderID, available []string, current string) string {
	if len(available) == 0 {
		return ""
	}
	trimmed := make([]string, 0, len(available))
	availSet := make(map[string]struct{}, len(available))
	for _, raw := range available {
		m := strings.TrimSpace(raw)
		if m == "" {
			continue
		}
		if _, dup := availSet[m]; dup {
			continue
		}
		availSet[m] = struct{}{}
		trimmed = append(trimmed, m)
	}
	if len(trimmed) == 0 {
		return ""
	}

	cur := strings.TrimSpace(current)
	if cur != "" {
		if _, ok := availSet[cur]; ok {
			return cur
		}
	}
	spec := Get(id)
	for _, pref := range spec.PreferredModels {
		if _, ok := availSet[pref]; ok {
			return pref
		}
	}
	return trimmed[0]
}

func IsLocalEndpoint(baseURL string) bool {
	return localEndpRe.MatchString(strings.TrimSpace(baseURL))
}

func MaskAPIKey(key string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return ""
	}
	r := []rune(trimmed)
	if len(r) <= 8 {
		return "••••"
	}
	return string(r[:4]) + "••••" + string(r[len(r)-4:])
}

func HumanizeError(rawErr string, baseURL string, status int) string {
	raw := strings.TrimSpace(rawErr)
	prefix := ""
	if status > 0 {
		prefix = fmt.Sprintf("HTTP %d：", status)
	}

	if status == 401 || (status != 403 && authErrRe.MatchString(raw)) {
		return prefix + "API Key 无效或已过期，请核对后重试。"
	}
	if status == 403 {
		return "HTTP 403：账号无权访问该模型，请检查服务商权限。"
	}
	if status == 402 || quotaErrRe.MatchString(raw) {
		return prefix + "账户余额或额度不足，请检查服务商后台。"
	}
	if status == 404 || notFoundErrRe.MatchString(raw) {
		return prefix + "该模型暂不可用，请切换其他模型。"
	}
	if status == 429 || rateLimitErrRe.MatchString(raw) {
		return prefix + "请求过于频繁，请稍等几秒再试。"
	}
	if status >= 500 {
		return fmt.Sprintf("HTTP %d：模型服务端暂时异常，请稍后重试。", status)
	}
	if IsLocalEndpoint(baseURL) && netErrRe.MatchString(raw) && !timeoutErrRe.MatchString(raw) {
		return "无法连接本机 Ollama 服务，请确认 Ollama 已启动。"
	}
	if timeoutErrRe.MatchString(raw) {
		return "请求超时，请检查网络后重试。"
	}
	if netErrRe.MatchString(raw) {
		if IsLocalEndpoint(baseURL) {
			return "无法连接本机 Ollama 服务，请确认 Ollama 已启动。"
		}
		return "无法连接模型服务，请检查网络或代理设置。"
	}
	if raw != "" {
		r := []rune(raw)
		if len(r) > 120 {
			raw = string(r[:120])
		}
		return "请求失败：" + raw
	}
	return "请求失败，请检查模型设置。"
}
