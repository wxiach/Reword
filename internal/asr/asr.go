package asr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/netproxy"
	"github.com/gorilla/websocket"

	"reword/internal/audio"
)

type ProviderID string

const (
	ProviderDeepSeek   ProviderID = "deepseek"
	ProviderVolcengine ProviderID = "volcengine"
)

const DefaultProviderID = ProviderDeepSeek

const (
	VolcResourceSeed2Duration   = "volc.seedasr.sauc.duration"
	VolcResourceBig1Duration    = "volc.bigasr.sauc.duration"
	VolcResourceSeed2Concurrent = "volc.seedasr.sauc.concurrent"
	VolcResourceBig1Concurrent  = "volc.bigasr.sauc.concurrent"
)

const DefaultVolcResourceID = VolcResourceSeed2Duration

type ResourceOption struct {
	ID    string
	Label string
}

var VolcResourceOptions = []ResourceOption{
	{ID: VolcResourceSeed2Duration, Label: "豆包大模型 2.0（按时长）"},
	{ID: VolcResourceBig1Duration, Label: "豆包大模型 1.0（按时长）"},
	{ID: VolcResourceSeed2Concurrent, Label: "豆包大模型 2.0（按并发）"},
	{ID: VolcResourceBig1Concurrent, Label: "豆包大模型 1.0（按并发）"},
}

type ProviderSpec struct {
	ID        ProviderID
	Label     string
	Streaming bool
}

var AllProviders = []ProviderSpec{
	{ID: ProviderDeepSeek, Label: "DeepSeek", Streaming: false},
	{ID: ProviderVolcengine, Label: "火山引擎", Streaming: true},
}

func IsValidProvider(id string) bool {
	return id == string(ProviderDeepSeek) || id == string(ProviderVolcengine)
}

func GetProvider(id ProviderID) ProviderSpec {
	for _, p := range AllProviders {
		if p.ID == id {
			return p
		}
	}
	return AllProviders[0]
}

func IsValidVolcResource(id string) bool {
	for _, opt := range VolcResourceOptions {
		if opt.ID == id {
			return true
		}
	}
	return false
}

func VolcResourceLabel(id string) string {
	for _, opt := range VolcResourceOptions {
		if opt.ID == id {
			return opt.Label
		}
	}
	return VolcResourceOptions[0].Label
}

var (
	ErrUserCancelled = errors.New("UserCancelled")
	ErrEmptySpeech   = errors.New("未识别到有效语音")
)

// Config specifies credentials and endpoints for an ASR transcription session.
type Config struct {
	ProviderID     ProviderID
	APIKey         string
	VolcResourceID string

	// Optional overrides for unit testing against local httptest servers.
	DeepSeekEndpoint   string
	VolcengineEndpoint string
	HTTPClient         *http.Client
	WSDialer           *websocket.Dialer
}

// Session represents a single voice recognition lifecycle (streaming or buffered).
type Session interface {
	SendPCM(pcm []byte) error
	Finish(ctx context.Context) (string, error)
	Abort()
}

// StartSession initializes a DeepSeek (buffered HTTP) or Volcengine (WebSocket streaming) ASR session.
func StartSession(ctx context.Context, cfg Config) (Session, error) {
	switch cfg.ProviderID {
	case ProviderVolcengine:
		return startVolcengineSession(ctx, cfg)
	default:
		return startDeepSeekSession(cfg)
	}
}

// TranscribePCM transcribes an already-recorded 16kHz 16-bit mono PCM buffer
// (used for retrying a failed voice turn without re-recording).
func TranscribePCM(ctx context.Context, cfg Config, pcm []byte) (string, error) {
	if len(pcm) == 0 {
		return "", ErrEmptySpeech
	}
	sess, err := StartSession(ctx, cfg)
	if err != nil {
		return "", err
	}
	defer sess.Abort()

	const chunkSize = audio.ChunkBytes
	for off := 0; off < len(pcm); off += chunkSize {
		end := min(off+chunkSize, len(pcm))
		if err := sess.SendPCM(pcm[off:end]); err != nil {
			return "", err
		}
	}
	return sess.Finish(ctx)
}

// TestConnection verifies credentials for the configured ASR provider using a tiny synthetic audio probe.
func TestConnection(ctx context.Context, cfg Config) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	// 400ms of near-silent 16kHz mono PCM (6400 samples = 12800 bytes).
	probePCM := make([]byte, audio.SampleRate*2*4/10)
	_, err := TranscribePCM(ctx, cfg, probePCM)
	if err == nil || errors.Is(err, ErrEmptySpeech) {
		return nil
	}
	return err
}

func defaultHTTPClient() *http.Client {
	return &http.Client{
		Transport: netproxy.Transport(),
	}
}

func defaultWSDialer() *websocket.Dialer {
	return &websocket.Dialer{
		Proxy:            netproxy.Transport().Proxy,
		HandshakeTimeout: 10 * time.Second,
	}
}

func newRequestUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}

func humanizeASRError(provider ProviderID, status int, raw string) error {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	label := GetProvider(provider).Label

	if status == http.StatusUnauthorized || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "invalid api key") || strings.Contains(lower, "auth") {
		return fmt.Errorf("HTTP 401：%s 语音 API Key 无效或未授权，请检查配置。", label)
	}
	if status == http.StatusPaymentRequired || strings.Contains(lower, "quota") || strings.Contains(lower, "balance") || strings.Contains(lower, "insufficient") {
		return fmt.Errorf("HTTP 402：%s 账户余额或语音额度不足。", label)
	}
	if status == http.StatusForbidden || strings.Contains(lower, "forbidden") || strings.Contains(lower, "resource") {
		return fmt.Errorf("HTTP 403：%s 无权访问该语音服务，请确认已在控制台开通对应模型版本。", label)
	}
	if status == http.StatusTooManyRequests || strings.Contains(lower, "rate limit") {
		return fmt.Errorf("HTTP 429：%s 语音请求过于频繁，请稍后重试。", label)
	}
	if status >= 500 {
		return fmt.Errorf("HTTP %d：%s 语音服务暂时异常，请稍后重试。", status, label)
	}
	if strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded") {
		return fmt.Errorf("%s 语音识别超时，请检查网络后重试。", label)
	}
	if strings.Contains(lower, "connection refused") || strings.Contains(lower, "no such host") || strings.Contains(lower, "eof") || strings.Contains(lower, "proxyconnect") || strings.Contains(lower, "dial tcp") {
		return fmt.Errorf("无法连接 %s 语音服务，请检查网络或代理设置。", label)
	}
	if trimmed != "" {
		r := []rune(trimmed)
		if len(r) > 120 {
			trimmed = string(r[:120])
		}
		return fmt.Errorf("%s 语音识别失败：%s", label, trimmed)
	}
	return fmt.Errorf("%s 语音识别失败，请检查语音配置。", label)
}
