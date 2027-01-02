package asr

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestVolcFrameEncodeDecodeRoundTrip(t *testing.T) {
	payload := []byte(`{"result":{"text":"你好世界"}}`)
	frame, err := encodeVolcFrame(volcMsgFullServerResp, -5, payload, true)
	if err != nil {
		t.Fatalf("encodeVolcFrame failed: %v", err)
	}
	dec, err := decodeVolcFrame(frame)
	if err != nil {
		t.Fatalf("decodeVolcFrame failed: %v", err)
	}
	if !dec.Final || dec.IsError {
		t.Fatalf("unexpected decoded flags: %+v", dec)
	}
	if string(dec.Payload) != string(payload) {
		t.Fatalf("payload = %q, want %q", string(dec.Payload), string(payload))
	}

	// Error frame (type 15)
	errBody := []byte(`{"message":"auth failed"}`)
	var errFrame bytes.Buffer
	errFrame.Write([]byte{0x11, volcMsgErrorResp << 4, 0x10, 0x00})
	_ = binary.Write(&errFrame, binary.BigEndian, uint32(45000001))
	_ = binary.Write(&errFrame, binary.BigEndian, uint32(len(errBody)))
	errFrame.Write(errBody)
	decErr, err := decodeVolcFrame(errFrame.Bytes())
	if err != nil || !decErr.IsError || decErr.ErrCode != 45000001 || string(decErr.Payload) != string(errBody) {
		t.Fatalf("unexpected error frame decode: %+v err=%v", decErr, err)
	}
}

func TestDeepSeekASRUploadAndErrors(t *testing.T) {
	var gotAuth string
	var gotFileHeader []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth == "Bearer bad-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer f.Close()
		raw, _ := io.ReadAll(f)
		if len(raw) >= 12 {
			gotFileHeader = raw[:12]
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"request_id":"req-1","text":"今天天气不错","duration_ms":1200}`))
	}))
	defer srv.Close()

	// 1. Successful transcription
	sess, err := StartSession(context.Background(), Config{
		ProviderID:       ProviderDeepSeek,
		APIKey:           "sk-test-key",
		DeepSeekEndpoint: srv.URL,
		HTTPClient:       srv.Client(),
	})
	if err != nil {
		t.Fatalf("StartSession failed: %v", err)
	}
	if err := sess.SendPCM(make([]byte, 3200)); err != nil {
		t.Fatalf("SendPCM failed: %v", err)
	}
	text, err := sess.Finish(context.Background())
	if err != nil {
		t.Fatalf("Finish failed: %v", err)
	}
	if text != "今天天气不错" {
		t.Fatalf("text = %q, want 今天天气不错", text)
	}
	if gotAuth != "Bearer sk-test-key" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if string(gotFileHeader[0:4]) != "RIFF" || string(gotFileHeader[8:12]) != "WAVE" {
		t.Fatalf("uploaded file is not WAV: %q", string(gotFileHeader))
	}

	// 2. Invalid key -> 401 humanized error
	_, err = TranscribePCM(context.Background(), Config{
		ProviderID:       ProviderDeepSeek,
		APIKey:           "bad-key",
		DeepSeekEndpoint: srv.URL,
		HTTPClient:       srv.Client(),
	}, make([]byte, 3200))
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 error, got %v", err)
	}
}

func TestVolcengineStreamingASREndToEnd(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	var gotKey, gotResID, gotSeq string
	var audioFrames int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-Api-Key")
		gotResID = r.Header.Get("X-Api-Resource-Id")
		gotSeq = r.Header.Get("X-Api-Sequence")

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		// 1. Read start frame
		_, startBytes, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if len(startBytes) < 8 || (startBytes[1]>>4) != volcMsgFullClientRequest {
			t.Errorf("expected start frame type=1, got %x", startBytes)
			return
		}
		// Verify gzipped JSON payload inside start frame
		pLen := binary.BigEndian.Uint32(startBytes[4:8])
		gr, err := gzip.NewReader(bytes.NewReader(startBytes[8 : 8+pLen]))
		if err != nil {
			t.Errorf("invalid gzip in start frame: %v", err)
			return
		}
		startJSON, _ := io.ReadAll(gr)
		_ = gr.Close()
		var parsed map[string]any
		if json.Unmarshal(startJSON, &parsed) != nil {
			t.Errorf("invalid JSON in start frame: %s", string(startJSON))
			return
		}

		// Ack ready
		ack, _ := encodeVolcFrame(volcMsgFullServerResp, 1, []byte(`{"code":0}`), true)
		_ = conn.WriteMessage(websocket.BinaryMessage, ack)

		// 2. Read audio frames until negative-sequence finish frame (flags & 2 != 0)
		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				return
			}
			flags := msg[1] & 0x0F
			if flags&0x02 != 0 {
				// Final server response with confirmed utterances
				finalResp, _ := encodeVolcFrame(volcMsgFullServerResp, -2, []byte(`{
					"result": {
						"text": "帮我看看这个配置，谢谢。",
						"utterances": [
							{"text": "帮我看看这个配置，", "definite": true, "end_time": 1200},
							{"text": "谢谢。", "definite": true, "end_time": 2100}
						]
					}
				}`), true)
				_ = conn.WriteMessage(websocket.BinaryMessage, finalResp)
				return
			}
			audioFrames++
			// Send an interim non-definite utterance
			interim, _ := encodeVolcFrame(volcMsgFullServerResp, 2, []byte(`{
				"result": {
					"utterances": [{"text": "帮我看看", "definite": false}]
				}
			}`), true)
			_ = conn.WriteMessage(websocket.BinaryMessage, interim)
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	sess, err := StartSession(context.Background(), Config{
		ProviderID:         ProviderVolcengine,
		APIKey:             "volc-secret-key",
		VolcResourceID:     VolcResourceSeed2Duration,
		VolcengineEndpoint: wsURL,
		WSDialer:           websocket.DefaultDialer,
	})
	if err != nil {
		t.Fatalf("StartSession failed: %v", err)
	}
	if err := sess.SendPCM(make([]byte, 3200)); err != nil {
		t.Fatalf("SendPCM 1 failed: %v", err)
	}
	if err := sess.SendPCM(make([]byte, 3200)); err != nil {
		t.Fatalf("SendPCM 2 failed: %v", err)
	}
	text, err := sess.Finish(context.Background())
	if err != nil {
		t.Fatalf("Finish failed: %v", err)
	}
	if text != "帮我看看这个配置，谢谢。" {
		t.Fatalf("text = %q, want 帮我看看这个配置，谢谢。", text)
	}
	if gotKey != "volc-secret-key" || gotResID != VolcResourceSeed2Duration || gotSeq != "-1" || audioFrames != 2 {
		t.Fatalf("unexpected server observations: key=%q res=%q seq=%q frames=%d", gotKey, gotResID, gotSeq, audioFrames)
	}
}

func TestDeepSeekASREmptySpeech(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"   "}`))
	}))
	defer srv.Close()

	_, err := TranscribePCM(context.Background(), Config{
		ProviderID:       ProviderDeepSeek,
		APIKey:           "sk-ok",
		DeepSeekEndpoint: srv.URL,
		HTTPClient:       srv.Client(),
	}, make([]byte, 3200))
	if !errors.Is(err, ErrEmptySpeech) {
		t.Fatalf("expected ErrEmptySpeech, got %v", err)
	}
}
