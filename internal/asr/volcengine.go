package asr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"reword/internal/audio"
)

const (
	volcDefaultWSEndpoint = "wss://openspeech.bytedance.com/api/v3/sauc/bigmodel_async"
	volcMaxSessionSeconds = 90
	volcMaxPCMBytes       = audio.SampleRate * 2 * volcMaxSessionSeconds
)

type volcengineSession struct {
	writeMu  sync.Mutex
	conn     *websocket.Conn
	seq      int32
	sentPCM  int
	closed   bool
	aborted  bool
	doneCh   chan struct{}

	resMu          sync.Mutex
	confirmedOrder []string
	confirmedByKey map[string]string
	lastFullText   string
	readErr        error
}

func startVolcengineSession(ctx context.Context, cfg Config) (Session, error) {
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" {
		return nil, errors.New("请先在语音转文字中配置火山引擎 API Key")
	}
	resID := strings.TrimSpace(cfg.VolcResourceID)
	if !IsValidVolcResource(resID) {
		resID = DefaultVolcResourceID
	}
	endpoint := strings.TrimSpace(cfg.VolcengineEndpoint)
	if endpoint == "" {
		endpoint = volcDefaultWSEndpoint
	}
	dialer := cfg.WSDialer
	if dialer == nil {
		dialer = defaultWSDialer()
	}

	reqID := newRequestUUID()
	headers := http.Header{}
	headers.Set("X-Api-Key", key)
	headers.Set("X-Api-Resource-Id", resID)
	headers.Set("X-Api-Connect-Id", reqID)
	headers.Set("X-Api-Request-Id", reqID)
	headers.Set("X-Api-Sequence", "-1")

	if ctx == nil {
		ctx = context.Background()
	}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	conn, resp, err := dialer.DialContext(dialCtx, endpoint, headers)
	if err != nil {
		status := 0
		detail := err.Error()
		if resp != nil {
			status = resp.StatusCode
			if resp.Body != nil {
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
				resp.Body.Close()
				if d := extractASRErrorDetail(raw, resp.Status); d != "" {
					detail = d
				}
			}
		}
		return nil, humanizeASRError(ProviderVolcengine, status, detail)
	}

	initPayload, err := json.Marshal(map[string]any{
		"user": map[string]any{
			"uid": "reword",
		},
		"audio": map[string]any{
			"format":  "pcm",
			"codec":   "raw",
			"rate":    audio.SampleRate,
			"bits":    audio.BitsPerSample,
			"channel": audio.Channels,
		},
		"request": map[string]any{
			"model_name":       "bigmodel",
			"enable_itn":       true,
			"enable_punc":      true,
			"show_utterances":  true,
			"result_type":      "full",
			"enable_nonstream": true,
		},
	})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}

	startFrame, err := encodeVolcFrame(volcMsgFullClientRequest, 1, initPayload, true)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
	if err := conn.WriteMessage(websocket.BinaryMessage, startFrame); err != nil {
		_ = conn.Close()
		return nil, humanizeASRError(ProviderVolcengine, 0, err.Error())
	}

	s := &volcengineSession{
		conn:           conn,
		seq:            1,
		doneCh:         make(chan struct{}),
		confirmedByKey: make(map[string]string),
	}
	go s.readLoop()
	return s, nil
}

func (s *volcengineSession) readLoop() {
	defer close(s.doneCh)
	for {
		msgType, data, err := s.conn.ReadMessage()
		if err != nil {
			s.writeMu.Lock()
			aborted := s.aborted
			s.writeMu.Unlock()
			if !aborted {
				s.setReadErr(humanizeASRError(ProviderVolcengine, 0, err.Error()))
			}
			return
		}
		if msgType != websocket.BinaryMessage {
			continue
		}
		frame, err := decodeVolcFrame(data)
		if err != nil {
			s.setReadErr(err)
			return
		}
		if frame.IsError {
			detail := extractASRErrorDetail(frame.Payload, fmt.Sprintf("错误码 %d", frame.ErrCode))
			s.setReadErr(humanizeASRError(ProviderVolcengine, 0, detail))
			return
		}
		if err := s.consumePayload(frame.Payload, frame.Final); err != nil {
			s.setReadErr(err)
			return
		}
		if frame.Final {
			return
		}
	}
}

func (s *volcengineSession) setReadErr(err error) {
	s.resMu.Lock()
	if s.readErr == nil {
		s.readErr = err
	}
	s.resMu.Unlock()
}

func (s *volcengineSession) consumePayload(payload []byte, isFinal bool) error {
	var parsed map[string]any
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return errors.New("火山引擎返回 JSON 解析失败")
	}
	if codeVal, ok := parsed["code"].(float64); ok {
		code := int(codeVal)
		if code != 0 && code != 1000 && code != 20000000 {
			msg, _ := parsed["message"].(string)
			if msg == "" {
				msg = fmt.Sprintf("服务拒绝（code=%d）", code)
			}
			return humanizeASRError(ProviderVolcengine, 0, msg)
		}
	}

	var result map[string]any
	switch rv := parsed["result"].(type) {
	case map[string]any:
		result = rv
	case []any:
		if len(rv) > 0 {
			result, _ = rv[0].(map[string]any)
		}
	}
	if result == nil {
		return nil
	}

	s.resMu.Lock()
	defer s.resMu.Unlock()

	if fullText, ok := result["text"].(string); ok && strings.TrimSpace(fullText) != "" {
		s.lastFullText = strings.TrimSpace(fullText)
	}

	if utterances, ok := result["utterances"].([]any); ok {
		for _, rawU := range utterances {
			u, ok := rawU.(map[string]any)
			if !ok {
				continue
			}
			txt, _ := u["text"].(string)
			definite, _ := u["definite"].(bool)
			if !isFinal && !definite {
				continue
			}
			endTime, hasEnd := parseAnyInt(u["end_time"])
			if !hasEnd {
				continue
			}
			key := fmt.Sprintf("end-%d", endTime)
			if _, exists := s.confirmedByKey[key]; !exists {
				s.confirmedOrder = append(s.confirmedOrder, key)
			}
			s.confirmedByKey[key] = txt
		}
	}
	return nil
}

func parseAnyInt(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

func (s *volcengineSession) SendPCM(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	s.resMu.Lock()
	if err := s.readErr; err != nil {
		s.resMu.Unlock()
		return err
	}
	s.resMu.Unlock()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.aborted {
		return ErrUserCancelled
	}
	if s.closed {
		return nil
	}
	remain := volcMaxPCMBytes - s.sentPCM
	if remain <= 0 {
		return nil
	}
	if len(pcm) > remain {
		pcm = pcm[:remain]
	}
	s.seq++
	frame, err := encodeVolcFrame(volcMsgAudioOnlyRequest, s.seq, pcm, false)
	if err != nil {
		return err
	}
	_ = s.conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
	if err := s.conn.WriteMessage(websocket.BinaryMessage, frame); err != nil {
		return humanizeASRError(ProviderVolcengine, 0, err.Error())
	}
	s.sentPCM += len(pcm)
	return nil
}

func (s *volcengineSession) Finish(parentCtx context.Context) (string, error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()

	s.writeMu.Lock()
	if s.aborted {
		s.writeMu.Unlock()
		return "", ErrUserCancelled
	}
	if !s.closed {
		s.closed = true
		s.seq++
		finalFrame, err := encodeVolcFrame(volcMsgAudioOnlyRequest, -s.seq, nil, false)
		if err == nil {
			_ = s.conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
			_ = s.conn.WriteMessage(websocket.BinaryMessage, finalFrame)
		}
	}
	s.writeMu.Unlock()

	select {
	case <-s.doneCh:
	case <-ctx.Done():
		s.Abort()
		if errors.Is(parentCtx.Err(), context.Canceled) {
			return "", ErrUserCancelled
		}
		return "", humanizeASRError(ProviderVolcengine, 0, "timeout")
	}

	_ = s.conn.Close()

	s.resMu.Lock()
	defer s.resMu.Unlock()

	if s.readErr != nil {
		return "", s.readErr
	}

	var assembled string
	if len(s.confirmedOrder) > 0 {
		var b strings.Builder
		for _, k := range s.confirmedOrder {
			b.WriteString(s.confirmedByKey[k])
		}
		assembled = strings.TrimSpace(b.String())
	}
	if assembled == "" {
		assembled = strings.TrimSpace(s.lastFullText)
	}
	if assembled == "" {
		return "", ErrEmptySpeech
	}
	return assembled, nil
}

func (s *volcengineSession) Abort() {
	s.writeMu.Lock()
	already := s.aborted
	s.aborted = true
	s.closed = true
	s.writeMu.Unlock()
	if !already && s.conn != nil {
		_ = s.conn.Close()
	}
}
