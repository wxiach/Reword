package asr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"time"

	"reword/internal/audio"
)

const (
	deepSeekDefaultEndpoint = "https://api.deepseek.com/v1/tools/asr"
	// DeepSeek ASR supports up to 120s / 8 MiB per request; 16kHz 16-bit mono is 32000 B/s (~3.84 MB for 120s).
	deepSeekMaxPCMBytes = audio.SampleRate * 2 * 120
)

type deepSeekSession struct {
	mu       sync.Mutex
	cfg      Config
	pcm      bytes.Buffer
	aborted  bool
	canceled context.CancelFunc
}

func startDeepSeekSession(cfg Config) (Session, error) {
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" {
		return nil, errors.New("请先在润色模型中配置 DeepSeek API Key")
	}
	cfg.APIKey = key
	if strings.TrimSpace(cfg.DeepSeekEndpoint) == "" {
		cfg.DeepSeekEndpoint = deepSeekDefaultEndpoint
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = defaultHTTPClient()
	}
	return &deepSeekSession{cfg: cfg}, nil
}

func (s *deepSeekSession) SendPCM(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aborted {
		return ErrUserCancelled
	}
	remain := deepSeekMaxPCMBytes - s.pcm.Len()
	if remain <= 0 {
		return nil
	}
	if len(pcm) > remain {
		pcm = pcm[:remain]
	}
	_, _ = s.pcm.Write(pcm)
	return nil
}

func (s *deepSeekSession) Abort() {
	s.mu.Lock()
	s.aborted = true
	cancel := s.canceled
	s.canceled = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *deepSeekSession) Finish(parentCtx context.Context) (string, error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}

	s.mu.Lock()
	if s.aborted {
		s.mu.Unlock()
		return "", ErrUserCancelled
	}
	pcmBytes := append([]byte(nil), s.pcm.Bytes()...)
	ctx, cancel := context.WithTimeout(parentCtx, 30*time.Second)
	s.canceled = cancel
	s.mu.Unlock()

	defer func() {
		cancel()
		s.mu.Lock()
		s.canceled = nil
		s.mu.Unlock()
	}()

	if len(pcmBytes) == 0 {
		return "", ErrEmptySpeech
	}

	wav := audio.EncodeWAV(pcmBytes, audio.SampleRate)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "speech.wav")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(wav); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.DeepSeekEndpoint, &body)
	if err != nil {
		return "", humanizeASRError(ProviderDeepSeek, 0, err.Error())
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.APIKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		s.mu.Lock()
		aborted := s.aborted
		s.mu.Unlock()
		if aborted || errors.Is(parentCtx.Err(), context.Canceled) {
			return "", ErrUserCancelled
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", humanizeASRError(ProviderDeepSeek, 0, "timeout")
		}
		return "", humanizeASRError(ProviderDeepSeek, 0, err.Error())
	}
	defer resp.Body.Close()

	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if readErr != nil {
		s.mu.Lock()
		aborted := s.aborted
		s.mu.Unlock()
		if aborted {
			return "", ErrUserCancelled
		}
		return "", humanizeASRError(ProviderDeepSeek, resp.StatusCode, readErr.Error())
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", humanizeASRError(ProviderDeepSeek, resp.StatusCode, extractASRErrorDetail(raw, resp.Status))
	}

	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", humanizeASRError(ProviderDeepSeek, 0, "返回数据解析失败")
	}

	text := strings.TrimSpace(parsed.Text)
	if text == "" {
		return "", ErrEmptySpeech
	}
	return text, nil
}

func extractASRErrorDetail(raw []byte, fallback string) string {
	var parsed struct {
		Error   any    `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &parsed) == nil {
		if str, ok := parsed.Error.(string); ok && strings.TrimSpace(str) != "" {
			return strings.TrimSpace(str)
		}
		if obj, ok := parsed.Error.(map[string]any); ok {
			if m, ok := obj["message"].(string); ok && strings.TrimSpace(m) != "" {
				return strings.TrimSpace(m)
			}
		}
		if strings.TrimSpace(parsed.Message) != "" {
			return strings.TrimSpace(parsed.Message)
		}
	}
	s := strings.TrimSpace(string(raw))
	if s != "" {
		return s
	}
	return fallback
}
