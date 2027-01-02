package asr

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	volcMsgFullClientRequest uint8 = 1
	volcMsgAudioOnlyRequest  uint8 = 2
	volcMsgFullServerResp    uint8 = 9
	volcMsgErrorResp         uint8 = 15

	volcMaxFramePayload = 1 << 20
)

type volcDecodedFrame struct {
	Payload []byte
	Final   bool
	IsError bool
	ErrCode uint32
}

// encodeVolcFrame encodes a Volcengine V3 binary protocol frame (big-endian, gzip-compressed).
func encodeVolcFrame(msgType uint8, seq int32, payload []byte, isJSON bool) ([]byte, error) {
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if len(payload) > 0 {
		if _, err := gw.Write(payload); err != nil {
			_ = gw.Close()
			return nil, err
		}
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}
	compressed := gzBuf.Bytes()

	isServer := msgType == volcMsgFullServerResp
	var flags uint8
	if seq < 0 {
		flags |= 0x02
	}
	if isServer {
		flags |= 0x01
	}

	var serialAndComp uint8 = 0x01 // raw + gzip
	if isJSON {
		serialAndComp = 0x11 // JSON + gzip
	}

	out := make([]byte, 0, 8+len(compressed)+4)
	out = append(out, 0x11, (msgType<<4)|flags, serialAndComp, 0x00)
	if isServer {
		var seqBytes [4]byte
		binary.BigEndian.PutUint32(seqBytes[:], uint32(seq))
		out = append(out, seqBytes[:]...)
	}
	var lenBytes [4]byte
	binary.BigEndian.PutUint32(lenBytes[:], uint32(len(compressed)))
	out = append(out, lenBytes[:]...)
	out = append(out, compressed...)
	return out, nil
}

// decodeVolcFrame parses a Volcengine V3 server binary response or error frame.
func decodeVolcFrame(raw []byte) (volcDecodedFrame, error) {
	if len(raw) < 8 || (raw[0]>>4) != 1 {
		return volcDecodedFrame{}, errors.New("火山引擎返回了无效协议帧")
	}
	headerSize := int(raw[0]&0x0F) * 4
	if headerSize < 4 || len(raw) < headerSize+4 {
		return volcDecodedFrame{}, errors.New("火山引擎响应帧头长度无效")
	}
	msgType := raw[1] >> 4
	flags := raw[1] & 0x0F
	compression := raw[2] & 0x0F
	if compression != 0 && compression != 1 {
		return volcDecodedFrame{}, errors.New("火山引擎响应压缩格式不支持")
	}

	offset := headerSize
	if msgType == volcMsgErrorResp {
		var errCode uint32
		if len(raw) >= offset+4 {
			errCode = binary.BigEndian.Uint32(raw[offset : offset+4])
			offset += 4
		}
		var payload []byte
		if len(raw) >= offset+4 {
			msgLen := int(binary.BigEndian.Uint32(raw[offset : offset+4]))
			offset += 4
			if msgLen > 0 && msgLen <= volcMaxFramePayload && offset+msgLen <= len(raw) {
				payload = raw[offset : offset+msgLen]
				if compression == 1 {
					if dec, err := gunzipBytes(payload); err == nil {
						payload = dec
					}
				}
			}
		}
		return volcDecodedFrame{
			Payload: payload,
			Final:   true,
			IsError: true,
			ErrCode: errCode,
		}, nil
	}

	if msgType != volcMsgFullServerResp || flags > 3 {
		return volcDecodedFrame{}, fmt.Errorf("火山引擎响应类型无效（type=%d flags=%d）", msgType, flags)
	}
	if flags&0x01 != 0 {
		offset += 4 // skip 4-byte sequence number
	}
	if len(raw) < offset+4 {
		return volcDecodedFrame{}, errors.New("火山引擎响应帧缺少长度字段")
	}
	payloadLen := int(binary.BigEndian.Uint32(raw[offset : offset+4]))
	offset += 4
	if payloadLen < 0 || payloadLen > volcMaxFramePayload || len(raw) != offset+payloadLen {
		return volcDecodedFrame{}, errors.New("火山引擎响应帧长度校验失败")
	}
	payload := raw[offset:]
	if compression == 1 {
		dec, err := gunzipBytes(payload)
		if err != nil {
			return volcDecodedFrame{}, err
		}
		payload = dec
	}
	return volcDecodedFrame{
		Payload: payload,
		Final:   flags&0x02 != 0,
	}, nil
}

func gunzipBytes(in []byte) ([]byte, error) {
	gr, err := gzip.NewReader(bytes.NewReader(in))
	if err != nil {
		return nil, err
	}
	defer gr.Close()
	return io.ReadAll(io.LimitReader(gr, volcMaxFramePayload+1))
}
