package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/netproxy"

	"reword/internal/presets"
	"reword/internal/providers"
	"reword/internal/store"
)

var ErrUserCancelled = errors.New("UserCancelled")

type PolishResult struct {
	Text       string
	Model      string
	DurationMs int64
}

type ConnectionTestResult struct {
	OK        bool
	LatencyMs int64
	Message   string
	Models    []string
}

type activeReq struct {
	id       uint64
	cancel   context.CancelFunc
	canceled atomic.Bool
}

type Service struct {
	store           *store.Store
	httpClient      *http.Client
	baseURLOverride string

	mu           sync.Mutex
	nextReqID    uint64
	active       *activeReq
	omitThinking map[string]bool
}

type Option func(*Service)

func WithBaseURLOverride(u string) Option {
	return func(s *Service) {
		s.baseURLOverride = strings.TrimRight(strings.TrimSpace(u), "/")
	}
}

func WithHTTPClient(c *http.Client) Option {
	return func(s *Service) {
		if c != nil {
			s.httpClient = c
		}
	}
}

func NewService(st *store.Store, opts ...Option) *Service {
	svc := &Service{
		store: st,
		httpClient: &http.Client{
			Transport: netproxy.Transport(),
		},
		omitThinking: make(map[string]bool),
	}
	for _, o := range opts {
		o(svc)
	}
	return svc
}

func (s *Service) resolveBaseURL(id providers.ProviderID) string {
	if s.baseURLOverride != "" {
		return s.baseURLOverride
	}
	return strings.TrimRight(providers.Get(id).BaseURL, "/")
}

func (s *Service) IsBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active != nil
}

func (s *Service) CancelActive() {
	s.mu.Lock()
	prev := s.active
	s.active = nil
	s.mu.Unlock()
	if prev != nil {
		prev.canceled.Store(true)
		prev.cancel()
	}
}

func extractJSONError(raw []byte) (msg string, code int) {
	var parsed struct {
		Error   any    `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return "", 0
	}
	if str, ok := parsed.Error.(string); ok && str != "" {
		return str, 0
	}
	if obj, ok := parsed.Error.(map[string]any); ok {
		if c, ok := obj["code"].(float64); ok {
			code = int(c)
		}
		if m, ok := obj["message"].(string); ok && m != "" {
			return m, code
		}
	}
	if parsed.Message != "" {
		return parsed.Message, 0
	}
	return "", 0
}

func readErrorBody(resp *http.Response) string {
	if resp == nil || resp.Body == nil {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return resp.Status
	}
	if msg, _ := extractJSONError(raw); msg != "" {
		return msg
	}
	text := strings.TrimSpace(string(raw))
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200])
	}
	if text == "" {
		return resp.Status
	}
	return text
}

func extractDelta(data string) (content string, errMsg string, errCode int) {
	trimmed := strings.TrimSpace(data)
	if trimmed == "" || trimmed == "[DONE]" {
		return "", "", 0
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal([]byte(trimmed), &chunk) == nil && len(chunk.Choices) > 0 {
		if chunk.Choices[0].Delta.Content != "" {
			return chunk.Choices[0].Delta.Content, "", 0
		}
		return chunk.Choices[0].Message.Content, "", 0
	}
	msg, code := extractJSONError([]byte(trimmed))
	return "", msg, code
}

type thinkingMode int

const (
	thinkingNone thinkingMode = iota
	thinkingDisabled
	thinkingLow
)

func (s *Service) resolveThinkingMode(providerID providers.ProviderID, model string) thinkingMode {
	if providerID == providers.ProviderOpenAI {
		return thinkingNone
	}
	key := string(providerID) + "|" + model
	s.mu.Lock()
	unsupported := s.omitThinking[key]
	s.mu.Unlock()
	if unsupported {
		return thinkingNone
	}
	if providerID == providers.ProviderDeepSeek {
		return thinkingLow
	}
	return thinkingDisabled
}

func (s *Service) markThinkingUnsupported(providerID providers.ProviderID, model string) {
	key := string(providerID) + "|" + model
	s.mu.Lock()
	if s.omitThinking == nil {
		s.omitThinking = make(map[string]bool)
	}
	s.omitThinking[key] = true
	s.mu.Unlock()
}

func isThinkingRejection(statusCode int, detail string) bool {
	if statusCode != http.StatusBadRequest && statusCode != http.StatusUnprocessableEntity {
		return false
	}
	lower := strings.ToLower(detail)
	return strings.Contains(lower, "thinking") ||
		strings.Contains(lower, "reasoning_effort") ||
		strings.Contains(lower, "reasoning") ||
		strings.Contains(lower, "unknown parameter") ||
		strings.Contains(lower, "unrecognized") ||
		strings.Contains(lower, "extra_forbidden") ||
		strings.Contains(lower, "additional properties")
}

func (s *Service) PolishText(text string, targetApp string) (PolishResult, error) {
	return s.PolishTextWithContext(text, targetApp, "")
}

func (s *Service) PolishTextWithContext(text string, targetApp string, screenContext string) (PolishResult, error) {
	messages := presets.BuildPolishMessagesWithContext(text, targetApp, screenContext)
	return s.polishWithMessages(text, messages, presets.NaturalPolishTemperature)
}

func (s *Service) PolishVoiceWithContext(transcript string, targetApp string, screenContext string) (PolishResult, error) {
	messages := presets.BuildVoicePolishMessagesWithContext(transcript, targetApp, screenContext)
	return s.polishWithMessages(transcript, messages, presets.VoicePolishTemperature)
}

func (s *Service) polishWithMessages(text string, messages []presets.ChatMessage, temperature float64) (PolishResult, error) {
	cfg := s.store.GetSettings()
	spec := providers.Get(cfg.API.ProviderID)
	baseURL := s.resolveBaseURL(spec.ID)
	model := strings.TrimSpace(cfg.API.Model)
	apiKey := s.store.GetAPIKey(spec.ID)
	started := time.Now()

	if spec.RequiresKey && !providers.IsLocalEndpoint(baseURL) && apiKey == "" {
		return PolishResult{}, errors.New("请先配置 API Key")
	}
	if model == "" {
		return PolishResult{}, errors.New("请先获取并选择可用模型")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	reqState := &activeReq{cancel: cancel}

	s.mu.Lock()
	prev := s.active
	s.nextReqID++
	reqState.id = s.nextReqID
	s.active = reqState
	s.mu.Unlock()

	if prev != nil {
		prev.canceled.Store(true)
		prev.cancel()
	}

	defer func() {
		cancel()
		s.mu.Lock()
		if s.active == reqState {
			s.active = nil
		}
		s.mu.Unlock()
	}()

	endpoint := baseURL + "/chat/completions"
	if strings.HasSuffix(baseURL, "/chat/completions") {
		endpoint = baseURL
	}

	sendPolishRequest := func(mode thinkingMode) (*http.Response, error) {
		payload := map[string]any{
			"model":    model,
			"messages": messages,
			"stream":   true,
		}
		switch mode {
		case thinkingLow:
			payload["thinking"] = map[string]string{"type": "enabled"}
			payload["reasoning_effort"] = "low"
		case thinkingDisabled:
			payload["temperature"] = temperature
			payload["thinking"] = map[string]string{"type": "disabled"}
		default:
			payload["temperature"] = temperature
		}
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, errors.New(providers.HumanizeError(err.Error(), baseURL, 0))
		}
		req.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}
		resp, err := s.httpClient.Do(req)
		if err != nil {
			if reqState.canceled.Load() {
				return nil, ErrUserCancelled
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, errors.New(providers.HumanizeError("timeout", baseURL, 0))
			}
			return nil, errors.New(providers.HumanizeError(err.Error(), baseURL, 0))
		}
		return resp, nil
	}

	mode := s.resolveThinkingMode(spec.ID, model)
	resp, err := sendPolishRequest(mode)
	if err != nil {
		return PolishResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := readErrorBody(resp)
		statusCode := resp.StatusCode
		resp.Body.Close()
		if mode != thinkingNone && isThinkingRejection(statusCode, detail) {
			s.markThinkingUnsupported(spec.ID, model)
			resp, err = sendPolishRequest(thinkingNone)
			if err != nil {
				return PolishResult{}, err
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				retryDetail := readErrorBody(resp)
				retryStatus := resp.StatusCode
				resp.Body.Close()
				return PolishResult{}, errors.New(providers.HumanizeError(retryDetail, baseURL, retryStatus))
			}
		} else {
			return PolishResult{}, errors.New(providers.HumanizeError(detail, baseURL, statusCode))
		}
	}
	defer resp.Body.Close()

	var fullRaw strings.Builder
	var streamErrMsg string
	var streamErrCode int
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "application/json") {
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if readErr != nil {
			if reqState.canceled.Load() {
				return PolishResult{}, ErrUserCancelled
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return PolishResult{}, errors.New(providers.HumanizeError("timeout", baseURL, 0))
			}
			return PolishResult{}, errors.New(providers.HumanizeError(readErr.Error(), baseURL, 0))
		}
		d, emsg, ecode := extractDelta(string(raw))
		if d != "" {
			fullRaw.WriteString(d)
		} else if emsg != "" {
			streamErrMsg, streamErrCode = emsg, ecode
		}
	} else {
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		var dataLines []string
		var rawFallback strings.Builder
		sawSSEData := false
		flush := func() {
			if len(dataLines) == 0 {
				return
			}
			joined := strings.Join(dataLines, "\n")
			dataLines = dataLines[:0]
			d, emsg, ecode := extractDelta(joined)
			if d != "" {
				fullRaw.WriteString(d)
			} else if emsg != "" && streamErrMsg == "" {
				streamErrMsg, streamErrCode = emsg, ecode
			}
		}
		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			if line == "" {
				flush()
				continue
			}
			if strings.HasPrefix(line, ":") {
				continue
			}
			if strings.HasPrefix(line, "data:") {
				sawSSEData = true
				val := strings.TrimPrefix(line, "data:")
				if strings.HasPrefix(val, " ") {
					val = val[1:]
				}
				dataLines = append(dataLines, val)
			} else if !sawSSEData && rawFallback.Len() < 256*1024 {
				rawFallback.WriteString(line)
				rawFallback.WriteByte('\n')
			}
		}
		flush()
		if scanErr := scanner.Err(); scanErr != nil {
			if reqState.canceled.Load() {
				return PolishResult{}, ErrUserCancelled
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return PolishResult{}, errors.New(providers.HumanizeError("timeout", baseURL, 0))
			}
			return PolishResult{}, errors.New(providers.HumanizeError(scanErr.Error(), baseURL, 0))
		}
		if !sawSSEData && fullRaw.Len() == 0 && rawFallback.Len() > 0 {
			d, emsg, ecode := extractDelta(rawFallback.String())
			if d != "" {
				fullRaw.WriteString(d)
			} else if emsg != "" && streamErrMsg == "" {
				streamErrMsg, streamErrCode = emsg, ecode
			}
		}
	}

	if reqState.canceled.Load() {
		return PolishResult{}, ErrUserCancelled
	}

	cleaned := presets.SanitizePolishedOutput(fullRaw.String(), text)
	if cleaned == "" {
		if streamErrMsg != "" {
			return PolishResult{}, errors.New(providers.HumanizeError(streamErrMsg, baseURL, streamErrCode))
		}
		return PolishResult{}, errors.New("模型返回了空内容，请稍后重试。")
	}

	return PolishResult{
		Text:       cleaned,
		Model:      model,
		DurationMs: time.Since(started).Milliseconds(),
	}, nil
}

type TestParams struct {
	ProviderID providers.ProviderID
	Model      string
	APIKey     string // optional override; empty uses stored key
}

func (s *Service) TestConnection(params TestParams) ConnectionTestResult {
	return s.TestConnectionContext(context.Background(), params)
}

func (s *Service) TestConnectionContext(parentCtx context.Context, params TestParams) ConnectionTestResult {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	started := time.Now()
	cfg := s.store.GetSettings()
	providerID := params.ProviderID
	if !providers.IsValid(string(providerID)) {
		providerID = cfg.API.ProviderID
	}
	spec := providers.Get(providerID)
	baseURL := s.resolveBaseURL(providerID)

	model := strings.TrimSpace(params.Model)
	if model == "" {
		model = s.store.GetModelForProvider(providerID)
	}

	apiKey := strings.TrimSpace(params.APIKey)
	if apiKey == "" {
		apiKey = s.store.GetAPIKey(providerID)
	}
	if spec.RequiresKey && apiKey == "" {
		return ConnectionTestResult{OK: false, Message: "请先填写 API Key。"}
	}

	ctx, cancel := context.WithTimeout(parentCtx, 12*time.Second)
	defer cancel()

	// OpenRouter's /models is public and unauthenticated; verify /auth/key first.
	if providerID == providers.ProviderOpenRouter && s.baseURLOverride == "" {
		authReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/auth/key", nil)
		if err != nil {
			return ConnectionTestResult{
				OK:        false,
				LatencyMs: time.Since(started).Milliseconds(),
				Message:   providers.HumanizeError(err.Error(), baseURL, 0),
			}
		}
		authReq.Header.Set("Authorization", "Bearer "+apiKey)
		authResp, err := s.httpClient.Do(authReq)
		if err != nil {
			return ConnectionTestResult{
				OK:        false,
				LatencyMs: time.Since(started).Milliseconds(),
				Message:   providers.HumanizeError(err.Error(), baseURL, 0),
			}
		}
		if authResp.StatusCode < 200 || authResp.StatusCode >= 300 {
			detail := readErrorBody(authResp)
			authResp.Body.Close()
			return ConnectionTestResult{
				OK:        false,
				LatencyMs: time.Since(started).Milliseconds(),
				Message:   providers.HumanizeError(detail, baseURL, authResp.StatusCode),
			}
		}
		authResp.Body.Close()
	}

	modelsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", nil)
	if err != nil {
		return ConnectionTestResult{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Message:   providers.HumanizeError(err.Error(), baseURL, 0),
		}
	}
	if apiKey != "" {
		modelsReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	modelsResp, err := s.httpClient.Do(modelsReq)
	if err != nil {
		return ConnectionTestResult{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Message:   providers.HumanizeError(err.Error(), baseURL, 0),
		}
	}
	defer modelsResp.Body.Close()

	unexpected200 := false
	if modelsResp.StatusCode >= 200 && modelsResp.StatusCode < 300 {
		raw, _ := io.ReadAll(io.LimitReader(modelsResp.Body, 4<<20))
		if errMsg, errCode := extractJSONError(raw); errMsg != "" {
			return ConnectionTestResult{
				OK:        false,
				LatencyMs: time.Since(started).Milliseconds(),
				Message:   providers.HumanizeError(errMsg, baseURL, errCode),
			}
		}
		var payload struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &payload) == nil && payload.Data != nil {
			rawModels := make([]string, 0, len(payload.Data))
			for _, item := range payload.Data {
				if item.ID != "" {
					rawModels = append(rawModels, item.ID)
				}
			}
			models := providers.FilterAndRankModels(providerID, rawModels)
			msg := "已连接"
			if providerID == providers.ProviderOllama && len(models) == 0 {
				msg = "未检测到本地模型"
			}
			return ConnectionTestResult{
				OK:        true,
				LatencyMs: time.Since(started).Milliseconds(),
				Message:   msg,
				Models:    models,
			}
		}
		unexpected200 = true
	}

	// Preserve raw 401/402/403/429 status codes immediately without masking via fallback ping.
	switch modelsResp.StatusCode {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests:
		detail := readErrorBody(modelsResp)
		return ConnectionTestResult{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Message:   providers.HumanizeError(detail, baseURL, modelsResp.StatusCode),
		}
	}

	// Fallback minimal completion ping ONLY when a real model was explicitly provided.
	if model == "" {
		if unexpected200 {
			return ConnectionTestResult{
				OK:        false,
				LatencyMs: time.Since(started).Milliseconds(),
				Message:   "服务返回了非预期内容，请检查网络或代理设置。",
			}
		}
		detail := readErrorBody(modelsResp)
		return ConnectionTestResult{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Message:   providers.HumanizeError(detail, baseURL, modelsResp.StatusCode),
		}
	}

	endpoint := baseURL + "/chat/completions"
	if strings.HasSuffix(baseURL, "/chat/completions") {
		endpoint = baseURL
	}
	pingBody, _ := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []presets.ChatMessage{{Role: "user", Content: "hi"}},
		"max_tokens": 4,
	})
	pingReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(pingBody))
	if err != nil {
		return ConnectionTestResult{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Message:   providers.HumanizeError(err.Error(), baseURL, 0),
		}
	}
	pingReq.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		pingReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	pingResp, err := s.httpClient.Do(pingReq)
	if err != nil {
		return ConnectionTestResult{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Message:   providers.HumanizeError(err.Error(), baseURL, 0),
		}
	}
	defer pingResp.Body.Close()

	if pingResp.StatusCode < 200 || pingResp.StatusCode >= 300 {
		detail := readErrorBody(pingResp)
		return ConnectionTestResult{
			OK:        false,
			LatencyMs: time.Since(started).Milliseconds(),
			Message:   providers.HumanizeError(detail, baseURL, pingResp.StatusCode),
		}
	}

	// Fallback ping confirmed connectivity, but /models did not return a model list;
	// never fabricate fake model names.
	return ConnectionTestResult{
		OK:        true,
		LatencyMs: time.Since(started).Milliseconds(),
		Message:   "已连接",
		Models:    nil,
	}
}
