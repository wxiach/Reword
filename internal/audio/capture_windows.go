//go:build windows

package audio

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	winmm    = syscall.NewLazyDLL("winmm.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procWaveInGetNumDevs      = winmm.NewProc("waveInGetNumDevs")
	procWaveInGetDevCapsW     = winmm.NewProc("waveInGetDevCapsW")
	procWaveInOpen            = winmm.NewProc("waveInOpen")
	procWaveInPrepareHeader   = winmm.NewProc("waveInPrepareHeader")
	procWaveInAddBuffer       = winmm.NewProc("waveInAddBuffer")
	procWaveInStart           = winmm.NewProc("waveInStart")
	procWaveInStop            = winmm.NewProc("waveInStop")
	procWaveInReset           = winmm.NewProc("waveInReset")
	procWaveInUnprepareHeader = winmm.NewProc("waveInUnprepareHeader")
	procWaveInClose           = winmm.NewProc("waveInClose")

	procGetProcessHeap      = kernel32.NewProc("GetProcessHeap")
	procHeapAlloc           = kernel32.NewProc("HeapAlloc")
	procHeapFree            = kernel32.NewProc("HeapFree")
	procCreateEventW        = kernel32.NewProc("CreateEventW")
	procSetEvent            = kernel32.NewProc("SetEvent")
	procWaitForSingleObject = kernel32.NewProc("WaitForSingleObject")
	procCloseHandle         = kernel32.NewProc("CloseHandle")
)

const (
	waveMapper        = ^uintptr(0) // (UINT)-1 -> Windows default microphone
	waveFormatPCM     = 1
	callbackEvent     = 0x00050000
	whdrDone          = 0x00000001
	whdrPrepared      = 0x00000002
	heapZeroMemory    = 0x00000008
	waitObject0       = 0x00000000
	waitTimeout       = 0x00000102
	numCaptureBuffers = 8
)

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	CbSize         uint16
}

type waveHdr struct {
	Data          uintptr
	BufferLength  uint32
	BytesRecorded uint32
	User          uintptr
	Flags         uint32
	Loops         uint32
	Next          uintptr
	Reserved      uintptr
}

type waveInCapsW struct {
	Mid           uint16
	Pid           uint16
	DriverVersion uint32
	Pname         [32]uint16
	Formats       uint32
	Channels      uint16
	Reserved1     uint16
}

// ListInputDevices returns available Windows audio input devices, starting with
// the system default entry (ID "").
func ListInputDevices() []Device {
	devices := []Device{{
		ID:        "",
		Name:      "跟随系统默认",
		IsDefault: true,
	}}
	n, _, _ := procWaveInGetNumDevs.Call()
	count := int(n)
	for i := 0; i < count; i++ {
		var caps waveInCapsW
		r, _, _ := procWaveInGetDevCapsW.Call(uintptr(i), uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r != 0 {
			continue
		}
		name := strings.TrimSpace(syscall.UTF16ToString(caps.Pname[:]))
		if name == "" {
			name = fmt.Sprintf("麦克风 %d", i+1)
		}
		devices = append(devices, Device{
			ID:   strconv.Itoa(i),
			Name: name,
		})
	}
	return devices
}

func resolveDeviceID(id string) uintptr {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return waveMapper
	}
	idx, err := strconv.Atoi(trimmed)
	if err != nil || idx < 0 {
		return waveMapper
	}
	n, _, _ := procWaveInGetNumDevs.Call()
	if idx >= int(n) {
		return waveMapper
	}
	return uintptr(idx)
}

type winAllocBuf struct {
	hdrPtr uintptr
	pcmPtr uintptr
}

type winCaptureSession struct {
	mu      sync.Mutex
	stopped bool
	hWaveIn uintptr
	hEvent  uintptr
	heap    uintptr
	bufs    []winAllocBuf
	done    chan struct{}
}

// StartCapture opens the selected Windows microphone in 16kHz 16-bit mono PCM
// using native winmm.dll with heap-allocated DMA buffers and event signaling.
func StartCapture(deviceID string, onChunk ChunkHandler) (Session, error) {
	dev := resolveDeviceID(deviceID)
	hEvent, _, err := procCreateEventW.Call(0, 0, 0, 0)
	if hEvent == 0 {
		return nil, fmt.Errorf("create audio event: %w", err)
	}

	wfx := waveFormatEx{
		FormatTag:      waveFormatPCM,
		Channels:       Channels,
		SamplesPerSec:  SampleRate,
		AvgBytesPerSec: SampleRate * Channels * (BitsPerSample / 8),
		BlockAlign:     Channels * (BitsPerSample / 8),
		BitsPerSample:  BitsPerSample,
		CbSize:         0,
	}

	var hWaveIn uintptr
	r, _, _ := procWaveInOpen.Call(
		uintptr(unsafe.Pointer(&hWaveIn)),
		dev,
		uintptr(unsafe.Pointer(&wfx)),
		hEvent,
		0,
		callbackEvent,
	)
	if r != 0 {
		procCloseHandle.Call(hEvent)
		return nil, fmt.Errorf("无法打开麦克风（错误码 %d），请检查音频设备", r)
	}

	heap, _, _ := procGetProcessHeap.Call()
	bufs := make([]winAllocBuf, 0, numCaptureBuffers)
	cleanupOnErr := func() {
		procWaveInReset.Call(hWaveIn)
		for _, b := range bufs {
			if b.hdrPtr != 0 {
				procWaveInUnprepareHeader.Call(hWaveIn, b.hdrPtr, unsafe.Sizeof(waveHdr{}))
				procHeapFree.Call(heap, 0, b.hdrPtr)
			}
			if b.pcmPtr != 0 {
				procHeapFree.Call(heap, 0, b.pcmPtr)
			}
		}
		procWaveInClose.Call(hWaveIn)
		procCloseHandle.Call(hEvent)
	}

	for i := 0; i < numCaptureBuffers; i++ {
		hdrPtr, _, _ := procHeapAlloc.Call(heap, heapZeroMemory, unsafe.Sizeof(waveHdr{}))
		pcmPtr, _, _ := procHeapAlloc.Call(heap, heapZeroMemory, ChunkBytes)
		if hdrPtr == 0 || pcmPtr == 0 {
			if hdrPtr != 0 {
				procHeapFree.Call(heap, 0, hdrPtr)
			}
			if pcmPtr != 0 {
				procHeapFree.Call(heap, 0, pcmPtr)
			}
			cleanupOnErr()
			return nil, fmt.Errorf("分配音频缓冲区失败")
		}
		hdr := (*waveHdr)(*(*unsafe.Pointer)(unsafe.Pointer(&hdrPtr)))
		hdr.Data = pcmPtr
		hdr.BufferLength = ChunkBytes
		bufs = append(bufs, winAllocBuf{hdrPtr: hdrPtr, pcmPtr: pcmPtr})

		if pr, _, _ := procWaveInPrepareHeader.Call(hWaveIn, hdrPtr, unsafe.Sizeof(waveHdr{})); pr != 0 {
			cleanupOnErr()
			return nil, fmt.Errorf("准备麦克风缓冲区失败（%d）", pr)
		}
		if ar, _, _ := procWaveInAddBuffer.Call(hWaveIn, hdrPtr, unsafe.Sizeof(waveHdr{})); ar != 0 {
			cleanupOnErr()
			return nil, fmt.Errorf("投递麦克风缓冲区失败（%d）", ar)
		}
	}

	if sr, _, _ := procWaveInStart.Call(hWaveIn); sr != 0 {
		cleanupOnErr()
		return nil, fmt.Errorf("启动麦克风录音失败（%d）", sr)
	}

	sess := &winCaptureSession{
		hWaveIn: hWaveIn,
		hEvent:  hEvent,
		heap:    heap,
		bufs:    bufs,
		done:    make(chan struct{}),
	}

	go sess.readLoop(onChunk)
	return sess, nil
}

func (s *winCaptureSession) isStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

func (s *winCaptureSession) readLoop(onChunk ChunkHandler) {
	defer close(s.done)

	drainReady := func(requeue bool) {
		for _, b := range s.bufs {
			hdr := (*waveHdr)(*(*unsafe.Pointer)(unsafe.Pointer(&b.hdrPtr)))
			if (hdr.Flags & whdrDone) == 0 {
				continue
			}
			n := int(hdr.BytesRecorded)
			if n > 0 && n <= ChunkBytes && onChunk != nil {
				src := unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&b.pcmPtr))), n)
				cp := make([]byte, n)
				copy(cp, src)
				onChunk(cp, ComputeRMS(cp))
			}
			if requeue && !s.isStopped() {
				hdr.BytesRecorded = 0
				hdr.Flags &^= whdrDone
				procWaveInAddBuffer.Call(s.hWaveIn, b.hdrPtr, unsafe.Sizeof(waveHdr{}))
			}
		}
	}

	for !s.isStopped() {
		w, _, _ := procWaitForSingleObject.Call(s.hEvent, 120)
		if w != waitObject0 && w != waitTimeout {
			break
		}
		if s.isStopped() {
			break
		}
		drainReady(true)
	}

	// Flush any final partial buffer recorded right before Stop/Reset.
	procWaveInStop.Call(s.hWaveIn)
	procWaveInReset.Call(s.hWaveIn)
	drainReady(false)

	for _, b := range s.bufs {
		procWaveInUnprepareHeader.Call(s.hWaveIn, b.hdrPtr, unsafe.Sizeof(waveHdr{}))
		procHeapFree.Call(s.heap, 0, b.hdrPtr)
		procHeapFree.Call(s.heap, 0, b.pcmPtr)
	}
	procWaveInClose.Call(s.hWaveIn)
	procCloseHandle.Call(s.hEvent)
}

func (s *winCaptureSession) Stop() error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	hEvent := s.hEvent
	s.mu.Unlock()

	if hEvent != 0 {
		procSetEvent.Call(hEvent)
	}
	<-s.done
	return nil
}
