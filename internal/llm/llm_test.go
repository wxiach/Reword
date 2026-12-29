package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"hone/internal/providers"
	"hone/internal/store"
)

func TestPolishTextSSEStreamingAndEmptyModelGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test-12345678" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`{"choices":[{"delta":{"content":"<text>明天下午"}}]}`,
			`{"choices":[{"delta":{"content":"三点开会，"}}]}`,
			`{"choices":[{"delta":{"content":"别忘了。</text>"}}]}`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	st, err := store.New(t.TempDir(), "windows", store.NewMemorySecretStore())
	if err != nil {
		t.Fatal(err)
	}
	key := "sk-test-12345678"
	_, _ = st.UpdateAPIConfig(store.APIConfigPatch{APIKey: &key})

	svc := NewService(st, WithBaseURLOverride(srv.URL), WithHTTPClient(srv.Client()))

	// Without a selected model, PolishText must return a clear settings-actionable error.
	if _, err := svc.PolishText("明天下午3点开会哈别忘了", "WeChat"); err == nil || !strings.Contains(err.Error(), "选择可用模型") {
		t.Fatalf("expected missing model error, got %v", err)
	}

	// Once real models are fetched/selected, PolishText succeeds.
	_, _ = st.UpdateProviderModels(providers.ProviderDeepSeek, []string{"deepseek-chat"})
	res, err := svc.PolishText("明天下午3点开会哈别忘了", "WeChat")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Text != "明天下午三点开会，别忘了。" {
		t.Fatalf("unexpected polished output: %q", res.Text)
	}
}

func TestPolishTextConcurrentCancelSafety(t *testing.T) {
	req1Started := make(chan struct{})
	req2Started := make(chan struct{})
	release := make(chan struct{})
	var reqCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := reqCount.Add(1)
		if n == 1 {
			close(req1Started)
		} else if n == 2 {
			close(req2Started)
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	st, _ := store.New(t.TempDir(), "windows", store.NewMemorySecretStore())
	key := "sk-concurrent-12345678"
	model := "deepseek-chat"
	_, _ = st.UpdateAPIConfig(store.APIConfigPatch{APIKey: &key, Model: &model})
	svc := NewService(st, WithBaseURLOverride(srv.URL), WithHTTPClient(srv.Client()))

	req1Err := make(chan error, 1)
	go func() {
		_, err := svc.PolishText("first draft", "WeChat")
		req1Err <- err
	}()
	<-req1Started

	req2Err := make(chan error, 1)
	go func() {
		_, err := svc.PolishText("second draft", "WeChat")
		req2Err <- err
	}()
	<-req2Started

	select {
	case err := <-req1Err:
		if !errors.Is(err, ErrUserCancelled) {
			t.Fatalf("expected Req 1 to fail with ErrUserCancelled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Req 1 cancellation")
	}

	if !svc.IsBusy() {
		t.Fatal("Req 1 defer cleared Req 2's active cancel handle!")
	}

	svc.CancelActive()
	select {
	case err := <-req2Err:
		if !errors.Is(err, ErrUserCancelled) {
			t.Fatalf("expected Req 2 to fail with ErrUserCancelled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Req 2 cancellation")
	}

	if svc.IsBusy() {
		t.Fatal("expected IsBusy() == false after Req 2 cancelled")
	}
}

func TestPolishTextJSONResponseAndSSEErrorFrame(t *testing.T) {
	mode := "json"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"已润色完成。"}}]}`))
		case "sse-error":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"error\":{\"message\":\"rate limit exceeded\",\"code\":429}}\n\n")
		}
	}))
	defer srv.Close()

	st, _ := store.New(t.TempDir(), "windows", store.NewMemorySecretStore())
	key := "sk-json-12345678"
	model := "deepseek-chat"
	_, _ = st.UpdateAPIConfig(store.APIConfigPatch{APIKey: &key, Model: &model})
	svc := NewService(st, WithBaseURLOverride(srv.URL), WithHTTPClient(srv.Client()))

	res, err := svc.PolishText("草稿", "Slack")
	if err != nil || res.Text != "已润色完成。" {
		t.Fatalf("unexpected JSON response result=%+v err=%v", res, err)
	}

	mode = "sse-error"
	_, err = svc.PolishText("草稿", "Slack")
	if err == nil || !strings.Contains(err.Error(), "过于频繁") {
		t.Fatalf("expected humanized rate limit error from SSE error frame, got %v", err)
	}
}

func TestConnectionPreserves401And402AndReturnsOnlyRealModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "Bearer sk-empty-balance" {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"message":"insufficient balance"}}`))
			return
		}
		if auth != "Bearer sk-good-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Unauthorized"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"deepseek-v3"},{"id":"deepseek-chat"},{"id":"text-embedding-3"}]}`))
	}))
	defer srv.Close()

	st, _ := store.New(t.TempDir(), "windows", store.NewMemorySecretStore())
	svc := NewService(st, WithBaseURLOverride(srv.URL), WithHTTPClient(srv.Client()))

	bad := svc.TestConnection(TestParams{ProviderID: providers.ProviderDeepSeek, APIKey: "sk-bad"})
	if bad.OK || !strings.Contains(bad.Message, "HTTP 401") {
		t.Fatalf("expected HTTP 401 error, got %+v", bad)
	}

	broke := svc.TestConnection(TestParams{ProviderID: providers.ProviderDeepSeek, APIKey: "sk-empty-balance"})
	if broke.OK || !strings.Contains(broke.Message, "HTTP 402") {
		t.Fatalf("expected HTTP 402 error preserved, got %+v", broke)
	}

	good := svc.TestConnection(TestParams{ProviderID: providers.ProviderDeepSeek, APIKey: "sk-good-key"})
	if !good.OK {
		t.Fatalf("expected ok, got %+v", good)
	}
	// Must contain ONLY real models (deepseek-chat preferred first, deepseek-v3 second; NO fabricated deepseek-reasoner!).
	if !slices.Equal(good.Models, []string{"deepseek-chat", "deepseek-v3"}) {
		t.Fatalf("expected exact filtered real models [deepseek-chat deepseek-v3], got %v", good.Models)
	}
}

func TestConnectionOllamaEmptyModelsReturnsCleanEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[]}`))
	}))
	defer srv.Close()

	st, _ := store.New(t.TempDir(), "windows", store.NewMemorySecretStore())
	svc := NewService(st, WithBaseURLOverride(srv.URL), WithHTTPClient(srv.Client()))

	res := svc.TestConnection(TestParams{ProviderID: providers.ProviderOllama})
	if !res.OK || len(res.Models) != 0 || !strings.Contains(res.Message, "未检测到本地模型") {
		t.Fatalf("expected Ollama empty models result, got %+v", res)
	}
}

func TestConnectionContextCancelCaptivePortalAndInvalidURL(t *testing.T) {
	// 1. Captive portal returning 200 HTML on /models must NOT falsely pass;
	// when a model is specified it falls back to /chat/completions ping and fails.
	var hitPing atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><body>Captive Portal Login</body></html>"))
			return
		}
		hitPing.Store(true)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	defer srv.Close()

	st, _ := store.New(t.TempDir(), "windows", store.NewMemorySecretStore())
	svc := NewService(st, WithBaseURLOverride(srv.URL), WithHTTPClient(srv.Client()))
	res := svc.TestConnection(TestParams{ProviderID: providers.ProviderOpenAI, Model: "gpt-4o", APIKey: "sk-test"})
	if res.OK || !hitPing.Load() {
		t.Fatalf("HTML /models 200 with model must fall back to ping and fail, got ok=%v hitPing=%v msg=%q", res.OK, hitPing.Load(), res.Message)
	}

	// Without a model specified, HTML /models 200 fails cleanly with clear non-empty message
	// without re-reading the drained body or sending an empty-model ping.
	hitPing.Store(false)
	resNoModel := svc.TestConnection(TestParams{ProviderID: providers.ProviderOpenAI, APIKey: "sk-test"})
	if resNoModel.OK || hitPing.Load() || !strings.Contains(resNoModel.Message, "非预期内容") {
		t.Fatalf("HTML /models 200 without model must return clear unexpected-content error, got %+v hitPing=%v", resNoModel, hitPing.Load())
	}

	// HTTP 200 JSON error body or missing "data" field on /models must NOT falsely succeed.
	mode200 := "json-error"
	err200Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if mode200 == "json-error" {
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer err200Srv.Close()
	err200Svc := NewService(st, WithBaseURLOverride(err200Srv.URL), WithHTTPClient(err200Srv.Client()))

	jsonErrRes := err200Svc.TestConnection(TestParams{ProviderID: providers.ProviderDeepSeek, APIKey: "sk-bad"})
	if jsonErrRes.OK || !strings.Contains(jsonErrRes.Message, "API Key") {
		t.Fatalf("HTTP 200 JSON error must fail with API Key message, got %+v", jsonErrRes)
	}

	mode200 = "missing-data"
	missingDataRes := err200Svc.TestConnection(TestParams{ProviderID: providers.ProviderDeepSeek, APIKey: "sk-test"})
	if missingDataRes.OK || !strings.Contains(missingDataRes.Message, "非预期内容") {
		t.Fatalf("HTTP 200 '{}' missing data field must fail cleanly, got %+v", missingDataRes)
	}

	// 2. Context cancellation aborts immediately.
	slowRelease := make(chan struct{})
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-slowRelease:
		}
	}))
	defer slowSrv.Close()
	defer close(slowRelease)

	slowSvc := NewService(st, WithBaseURLOverride(slowSrv.URL), WithHTTPClient(slowSrv.Client()))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	cres := slowSvc.TestConnectionContext(ctx, TestParams{ProviderID: providers.ProviderOpenAI, APIKey: "sk-test"})
	if cres.OK || time.Since(start) > time.Second {
		t.Fatalf("expected fast cancellation, got ok=%v elapsed=%v", cres.OK, time.Since(start))
	}

	// 3. Malformed baseURL must not panic.
	badURLSvc := NewService(st, WithBaseURLOverride("http://[::1]:namedport"))
	bres := badURLSvc.TestConnection(TestParams{ProviderID: providers.ProviderOpenAI, APIKey: "sk-test"})
	if bres.OK {
		t.Fatalf("expected malformed URL failure, got %+v", bres)
	}
}

func TestReadErrorBodyUTF8Truncation(t *testing.T) {
	longChinese := strings.Repeat("模型服务异常", 60) // 360 runes, > 1000 bytes
	resp := &http.Response{
		Status: "500 Internal Server Error",
		Body:   io.NopCloser(strings.NewReader(longChinese)),
	}
	got := readErrorBody(resp)
	if !utf8.ValidString(got) {
		t.Fatalf("readErrorBody produced invalid UTF-8: %q", got)
	}
	if len([]rune(got)) != 200 {
		t.Fatalf("expected 200 runes, got %d", len([]rune(got)))
	}
}

func TestPolishTextDisablesThinkingAndFallsBackOn400(t *testing.T) {
	var seenThinking []bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		hasThinking := strings.Contains(string(raw), `"thinking"`)
		seenThinking = append(seenThinking, hasThinking)
		if hasThinking {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"unknown parameter: thinking"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"已润色完成。"}}]}`))
	}))
	defer srv.Close()

	st, _ := store.New(t.TempDir(), "darwin", store.NewMemorySecretStore())
	key := "sk-thinking-12345678"
	model := "deepseek-flash"
	_, _ = st.UpdateAPIConfig(store.APIConfigPatch{APIKey: &key, Model: &model})
	svc := NewService(st, WithBaseURLOverride(srv.URL), WithHTTPClient(srv.Client()))

	// First call sends thinking:disabled, gets HTTP 400, retries without thinking and succeeds.
	res, err := svc.PolishText("草稿", "WeChat")
	if err != nil || res.Text != "已润色完成。" {
		t.Fatalf("expected fallback success, res=%+v err=%v", res, err)
	}
	if !slices.Equal(seenThinking, []bool{true, false}) {
		t.Fatalf("expected [true, false] thinking attempts on first call, got %v", seenThinking)
	}

	// Second call for the same (provider, model) skips thinking immediately using cached compatibility.
	res, err = svc.PolishText("草稿二", "WeChat")
	if err != nil || res.Text != "已润色完成。" {
		t.Fatalf("expected cached success, res=%+v err=%v", res, err)
	}
	if !slices.Equal(seenThinking, []bool{true, false, false}) {
		t.Fatalf("expected cached skip on second call [true, false, false], got %v", seenThinking)
	}
}
