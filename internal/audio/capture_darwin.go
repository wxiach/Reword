//go:build darwin

package audio

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	audioToolboxPath   = "/System/Library/Frameworks/AudioToolbox.framework/AudioToolbox"
	kAudioFormatPCM    = 0x6C70636D // 'lpcm'
	kLinearPCMFlagSign = 1 << 2     // kLinearPCMFormatFlagIsSignedInteger
	kLinearPCMFlagPack = 1 << 3     // kLinearPCMFormatFlagIsPacked
	macCaptureBufCount = 8
)

type audioStreamBasicDescription struct {
	SampleRate       float64
	FormatID         uint32
	FormatFlags      uint32
	BytesPerPacket   uint32
	FramesPerPacket  uint32
	BytesPerFrame    uint32
	ChannelsPerFrame uint32
	BitsPerChannel   uint32
	Reserved         uint32
}

type audioQueueBuffer struct {
	AudioDataBytesCapacity uint32
	_                      uint32
	AudioData              uintptr
	AudioDataByteSize      uint32
	_                      uint32
	UserData               uintptr
	PacketDescCapacity     uint32
	_                      uint32
	PacketDescs            uintptr
	PacketDescCount        uint32
	_                      uint32
}

var (
	macAudioOnce sync.Once
	macAudioErr  error

	aqNewInput       func(format *audioStreamBasicDescription, cb, userData, runLoop, runLoopMode uintptr, flags uint32, outAQ *uintptr) int32
	aqAllocateBuffer func(aq uintptr, byteSize uint32, outBuf *uintptr) int32
	aqEnqueueBuffer  func(aq uintptr, buf uintptr, numPacketDescs uint32, packetDescs uintptr) int32
	aqStart          func(aq uintptr, startTime uintptr) int32
	aqStop           func(aq uintptr, immediate uint8) int32
	aqDispose        func(aq uintptr, immediate uint8) int32

	macCallbackOnce sync.Once
	macCallbackPtr  uintptr
	macSessionsMu   sync.Mutex
	macSessions     = make(map[uintptr]*macCaptureSession)
	macNextSessID   uintptr = 1
)

func loadMacAudio() error {
	macAudioOnce.Do(func() {
		libAT, err := purego.Dlopen(audioToolboxPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			macAudioErr = fmt.Errorf("load AudioToolbox: %w", err)
			return
		}

		for _, b := range []struct {
			fn   any
			lib  uintptr
			name string
		}{
			{&aqNewInput, libAT, "AudioQueueNewInput"},
			{&aqAllocateBuffer, libAT, "AudioQueueAllocateBuffer"},
			{&aqEnqueueBuffer, libAT, "AudioQueueEnqueueBuffer"},
			{&aqStart, libAT, "AudioQueueStart"},
			{&aqStop, libAT, "AudioQueueStop"},
			{&aqDispose, libAT, "AudioQueueDispose"},
		} {
			sym, err := purego.Dlsym(b.lib, b.name)
			if err != nil {
				macAudioErr = fmt.Errorf("resolve %s: %w", b.name, err)
				return
			}
			purego.RegisterFunc(b.fn, sym)
		}
	})
	return macAudioErr
}

func initMacAudioCallback() {
	macCallbackOnce.Do(func() {
		macCallbackPtr = purego.NewCallback(macAudioQueueInputCallback)
	})
}

func macAudioQueueInputCallback(userData, inAQ, inBuffer, _, _ uintptr, _ uintptr) uintptr {
	macSessionsMu.Lock()
	sess := macSessions[userData]
	macSessionsMu.Unlock()
	if sess == nil || inBuffer == 0 {
		return 0
	}

	buf := (*audioQueueBuffer)(*(*unsafe.Pointer)(unsafe.Pointer(&inBuffer)))
	n := int(buf.AudioDataByteSize)
	if n > 0 && buf.AudioData != 0 {
		src := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&buf.AudioData))), n)
		cp := make([]byte, n)
		copy(cp, src)
		if sess.onChunk != nil {
			sess.onChunk(cp, ComputeRMS(cp))
		}
	}

	sess.mu.Lock()
	stopped := sess.stopped
	sess.mu.Unlock()
	if !stopped {
		aqEnqueueBuffer(inAQ, inBuffer, 0, 0)
	}
	return 0
}

type macCaptureSession struct {
	mu      sync.Mutex
	stopped bool
	id      uintptr
	aq      uintptr
	onChunk ChunkHandler
}

// ListInputDevices returns the system default microphone option on macOS.
func ListInputDevices() []Device {
	return []Device{{
		ID:        "",
		Name:      "跟随系统默认",
		IsDefault: true,
	}}
}

// StartCapture opens the default macOS microphone at 16kHz 16-bit mono PCM via AudioQueue.
func StartCapture(_ string, onChunk ChunkHandler) (Session, error) {
	if err := loadMacAudio(); err != nil {
		return nil, err
	}
	initMacAudioCallback()

	asbd := audioStreamBasicDescription{
		SampleRate:       float64(SampleRate),
		FormatID:         kAudioFormatPCM,
		FormatFlags:      kLinearPCMFlagSign | kLinearPCMFlagPack,
		BytesPerPacket:   Channels * (BitsPerSample / 8),
		FramesPerPacket:  1,
		BytesPerFrame:    Channels * (BitsPerSample / 8),
		ChannelsPerFrame: Channels,
		BitsPerChannel:   BitsPerSample,
	}

	sess := &macCaptureSession{onChunk: onChunk}
	macSessionsMu.Lock()
	sessID := macNextSessID
	macNextSessID++
	sess.id = sessID
	macSessions[sessID] = sess
	macSessionsMu.Unlock()

	var aq uintptr
	if st := aqNewInput(&asbd, macCallbackPtr, sessID, 0, 0, 0, &aq); st != 0 || aq == 0 {
		macSessionsMu.Lock()
		delete(macSessions, sessID)
		macSessionsMu.Unlock()
		return nil, fmt.Errorf("无法打开麦克风（AudioQueue %d），请检查麦克风权限", st)
	}
	sess.aq = aq

	for i := 0; i < macCaptureBufCount; i++ {
		var bufPtr uintptr
		if st := aqAllocateBuffer(aq, ChunkBytes, &bufPtr); st != 0 || bufPtr == 0 {
			_ = sess.Stop()
			return nil, fmt.Errorf("分配麦克风缓冲区失败（%d）", st)
		}
		if st := aqEnqueueBuffer(aq, bufPtr, 0, 0); st != 0 {
			_ = sess.Stop()
			return nil, fmt.Errorf("投递麦克风缓冲区失败（%d）", st)
		}
	}

	if st := aqStart(aq, 0); st != 0 {
		_ = sess.Stop()
		return nil, fmt.Errorf("启动麦克风录音失败（%d）", st)
	}
	return sess, nil
}

func (s *macCaptureSession) Stop() error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	aq := s.aq
	s.aq = 0
	s.mu.Unlock()

	if aq != 0 {
		aqStop(aq, 1)
		aqDispose(aq, 1)
	}
	macSessionsMu.Lock()
	delete(macSessions, s.id)
	macSessionsMu.Unlock()
	return nil
}
