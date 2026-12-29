package providers

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestProvidersCatalog(t *testing.T) {
	if len(All) != 5 {
		t.Fatalf("expected 5 fixed providers, got %d", len(All))
	}
	if Get(ProviderOllama).RequiresKey {
		t.Fatalf("ollama should not require an API key")
	}
	if !Get(ProviderDeepSeek).RequiresKey {
		t.Fatalf("deepseek should require an API key")
	}
	if Get("unknown").ID != ProviderDeepSeek {
		t.Fatalf("unknown provider should fallback to deepseek")
	}
}

func TestFilterAndRankModelsRealOnlyAndOrdering(t *testing.T) {
	// Empty remote MUST return empty (never fabricate hardcoded models).
	if got := FilterAndRankModels(ProviderOpenAI, nil); len(got) != 0 {
		t.Fatalf("expected empty list for nil remote, got %v", got)
	}
	if got := FilterAndRankModels(ProviderOllama, []string{}); len(got) != 0 {
		t.Fatalf("expected empty list for empty remote, got %v", got)
	}

	remote := []string{
		"gpt-4o-2024-11-20",
		"gpt-4.1-nano",
		"text-embedding-3-large",
		"nomic-embed-text:latest",
		"mxbai-embed-large",
		"whisper-1",
		"tts-1-hd",
		"dall-e-3",
		"gpt-image-1",
		"black-forest-labs/flux-1.1-pro",
		"stabilityai/stable-diffusion-xl",
		"omni-moderation-latest",
		"gpt-4o",
		"gpt-4.1-mini",
		"gpt-4o", // duplicate
		"o4-mini",
		"gpt-4.1-2025-04-14",
	}
	got := FilterAndRankModels(ProviderOpenAI, remote)

	// PreferredModels that actually appeared in remote come FIRST in preferred order:
	// gpt-4.1-mini before gpt-4o, and gpt-4.1 (NOT in remote!) must NEVER appear!
	if len(got) < 2 || got[0] != "gpt-4.1-mini" || got[1] != "gpt-4o" {
		t.Fatalf("expected preferred real models first, got %v", got)
	}
	if slices.Contains(got, "gpt-4.1") {
		t.Fatalf("fabricated model not in remote leaked into result: %v", got)
	}

	// Non-chat models must be filtered out.
	for _, m := range got {
		for _, bad := range []string{"embed", "whisper", "tts", "dall-e", "gpt-image", "flux", "stable-diffusion", "moderation"} {
			if strings.Contains(m, bad) {
				t.Fatalf("non-chat model leaked: %s", m)
			}
		}
	}

	// Clean non-dated chat IDs come BEFORE dated snapshots.
	idxNano := slices.Index(got, "gpt-4.1-nano")
	idxO4 := slices.Index(got, "o4-mini")
	idxDated1 := slices.Index(got, "gpt-4.1-2025-04-14")
	idxDated2 := slices.Index(got, "gpt-4o-2024-11-20")
	if idxNano < 0 || idxO4 < 0 || idxDated1 < 0 || idxDated2 < 0 {
		t.Fatalf("missing expected real chat models in %v", got)
	}
	if idxNano >= idxDated1 || idxO4 >= idxDated1 || idxNano >= idxDated2 {
		t.Fatalf("clean non-dated models must rank before dated snapshots: %v", got)
	}

	// Cap at 80 models.
	many := make([]string, 0, 120)
	for i := 0; i < 120; i++ {
		many = append(many, fmt.Sprintf("model-%03d", i))
	}
	if capped := FilterAndRankModels(ProviderOpenRouter, many); len(capped) != 80 {
		t.Fatalf("expected cap of 80 models, got %d", len(capped))
	}
}

func TestPickDefaultModel(t *testing.T) {
	if got := PickDefaultModel(ProviderDeepSeek, nil, "deepseek-chat"); got != "" {
		t.Fatalf("empty available must yield empty, got %q", got)
	}
	// Keeps current if present in available.
	avail := []string{"deepseek-chat", "deepseek-reasoner"}
	if got := PickDefaultModel(ProviderDeepSeek, avail, "deepseek-reasoner"); got != "deepseek-reasoner" {
		t.Fatalf("should keep valid current model, got %q", got)
	}
	// Falls back to first PreferredModels match present in available when current is absent.
	if got := PickDefaultModel(ProviderOpenAI, []string{"o4-mini", "gpt-4o", "gpt-4.1-mini"}, "non-existent"); got != "gpt-4.1-mini" {
		t.Fatalf("expected preferred match gpt-4.1-mini, got %q", got)
	}
	// Falls back to available[0] when no PreferredModels match exists.
	if got := PickDefaultModel(ProviderOllama, []string{"mistral:7b", "phi4:latest"}, ""); got != "mistral:7b" {
		t.Fatalf("expected first available mistral:7b, got %q", got)
	}
}

func TestMaskAPIKey(t *testing.T) {
	if got := MaskAPIKey("sk-4f1234567890c96f"); got != "sk-4••••c96f" {
		t.Fatalf("unexpected mask: %q", got)
	}
	if got := MaskAPIKey("short"); got != "••••" {
		t.Fatalf("unexpected short mask: %q", got)
	}
	if got := MaskAPIKey(""); got != "" {
		t.Fatalf("expected empty mask, got %q", got)
	}
}

func TestHumanizeErrorClassification(t *testing.T) {
	if got := HumanizeError("invalid", "https://api.deepseek.com/v1", 401); !strings.Contains(got, "HTTP 401") {
		t.Fatalf("expected HTTP 401 in %q", got)
	}
	if got := HumanizeError("unauthorized region", "https://api.openai.com/v1", 403); !strings.Contains(got, "HTTP 403") || !strings.Contains(got, "无权访问") {
		t.Fatalf("expected HTTP 403 permission error in %q", got)
	}
	if got := HumanizeError("insufficient_quota", "https://api.openai.com/v1", 429); !strings.Contains(got, "额度不足") {
		t.Fatalf("expected quota hint for 429 insufficient_quota in %q", got)
	}
	if got := HumanizeError("rate limit exceeded", "https://api.openai.com/v1", 429); !strings.Contains(got, "过于频繁") {
		t.Fatalf("expected rate limit hint in %q", got)
	}
	if got := HumanizeError("dial tcp 127.0.0.1:11434: connectex: connection refused", "http://127.0.0.1:11434/v1", 0); !strings.Contains(got, "Ollama") {
		t.Fatalf("expected Ollama hint in %q", got)
	}
	if got := HumanizeError("Post https://api.openai.com/v1/chat/completions: dial tcp 1.2.3.4:443: i/o timeout", "https://api.openai.com/v1", 0); !strings.Contains(got, "请求超时") {
		t.Fatalf("expected timeout hint for dial tcp i/o timeout, got %q", got)
	}
	if got := HumanizeError("read tcp 10.0.0.1: wsarecv: connection reset by peer", "https://api.deepseek.com/v1", 0); !strings.Contains(got, "无法连接模型服务") {
		t.Fatalf("expected network/proxy hint for Winsock reset, got %q", got)
	}
}
