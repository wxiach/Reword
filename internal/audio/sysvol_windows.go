//go:build windows

package audio

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	ole32                = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = ole32.NewProc("CoTaskMemFree")
)

const (
	coInitMultithreaded      = 0x0
	clsctxAll                = 0x17
	eRender                  = 0
	eConsole                 = 0
	deviceStateActive        = 0x00000001
	audioSessionStateExpired = 2
	duckStateFilename        = "ducked-sessions.json"
)

type comGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidMMDeviceEnumerator = comGUID{0xBCDE0395, 0xE52F, 0x467C, [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator  = comGUID{0xA95664D2, 0x9614, 0x4F35, [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioEndpointVolume = comGUID{0x5CDF2C82, 0x841E, 0x4546, [8]byte{0x97, 0x22, 0x0C, 0xF7, 0x40, 0x78, 0x22, 0x9A}}
	iidIAudioSessionMgr2    = comGUID{0x77AA99A0, 0x1BD6, 0x484F, [8]byte{0x8B, 0xC7, 0x2C, 0x65, 0x4C, 0x9A, 0x9B, 0x6F}}
	iidIAudioSessionCtrl2   = comGUID{0xBFB7FF88, 0x7239, 0x4FC9, [8]byte{0x8F, 0xA2, 0x07, 0xC9, 0x50, 0xBE, 0x9C, 0x6D}}
	iidISimpleAudioVolume   = comGUID{0x87CE5498, 0x68D6, 0x44E5, [8]byte{0x92, 0x15, 0x6D, 0xA4, 0x7E, 0xF8, 0x83, 0xD8}}
)

type duckedSessionRecord struct {
	InstanceID string `json:"instanceId,omitempty"`
	PID        uint32 `json:"pid,omitempty"`
}

type duckedSessionHandle struct {
	volPtr uintptr
	record duckedSessionRecord
}

type sysVolOp int

const (
	sysVolOpQuery sysVolOp = iota
	sysVolOpDuck
	sysVolOpUnduck
	sysVolOpRecover
)

type sysVolResult struct {
	level       float64
	muted       bool
	ok          bool
	duckedCount int
}

type sysVolJob struct {
	op    sysVolOp
	reply chan sysVolResult
}

var (
	sysVolOnce   sync.Once
	sysVolJobs   chan sysVolJob
	duckDirMu    sync.RWMutex
	duckStateDir string
)

// SetDuckStateDir configures the directory used to persist crash-recovery records
// for temporarily muted audio sessions so an unexpected kill/crash never leaves
// other apps muted after restart.
func SetDuckStateDir(dir string) {
	duckDirMu.Lock()
	duckStateDir = dir
	duckDirMu.Unlock()
}

func duckStatePath() string {
	duckDirMu.RLock()
	dir := duckStateDir
	duckDirMu.RUnlock()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, duckStateFilename)
}

func saveDuckState(records []duckedSessionRecord) {
	path := duckStatePath()
	if path == "" || len(records) == 0 {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	raw, err := json.Marshal(records)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, raw, 0o600)
}

func clearDuckState() {
	if path := duckStatePath(); path != "" {
		_ = os.Remove(path)
	}
}

func loadDuckState() []duckedSessionRecord {
	path := duckStatePath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var records []duckedSessionRecord
	if json.Unmarshal(raw, &records) != nil {
		_ = os.Remove(path)
		return nil
	}
	return records
}

func nativePtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func comVtbl(obj uintptr, index uintptr) uintptr {
	vtbl := *(*uintptr)(nativePtr(obj))
	return *(*uintptr)(unsafe.Add(nativePtr(vtbl), index*unsafe.Sizeof(uintptr(0))))
}

func comRelease(obj uintptr) {
	if obj != 0 {
		_, _, _ = syscall.SyscallN(comVtbl(obj, 2), obj)
	}
}

func comQueryInterface(obj uintptr, iid *comGUID) uintptr {
	if obj == 0 {
		return 0
	}
	var out uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(obj, 0), obj, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return 0
	}
	return out
}

func coTaskMemUTF16ToString(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	defer procCoTaskMemFree.Call(ptr)
	// Read null-terminated UTF-16 string safely up to 2048 code units.
	const maxLen = 2048
	slice := unsafe.Slice((*uint16)(nativePtr(ptr)), maxLen)
	n := 0
	for n < maxLen && slice[n] != 0 {
		n++
	}
	return syscall.UTF16ToString(slice[:n])
}

func ensureSysVolWorker() chan sysVolJob {
	sysVolOnce.Do(func() {
		sysVolJobs = make(chan sysVolJob, 16)
		go runSysVolWorker(sysVolJobs)
	})
	return sysVolJobs
}

func runSysVolWorker(jobs <-chan sysVolJob) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coInitMultithreaded)
	if int32(hr) < 0 && uint32(hr) != 0x80010106 {
		for job := range jobs {
			job.reply <- sysVolResult{}
		}
		return
	}

	var enumPtr uintptr
	ensureEnum := func() uintptr {
		if enumPtr != 0 {
			return enumPtr
		}
		hr, _, _ := procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
			0,
			clsctxAll,
			uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
			uintptr(unsafe.Pointer(&enumPtr)),
		)
		if int32(hr) < 0 {
			enumPtr = 0
		}
		return enumPtr
	}

	selfPID := uint32(os.Getpid())
	var duckedHandles []duckedSessionHandle

	for job := range jobs {
		switch job.op {
		case sysVolOpQuery:
			en := ensureEnum()
			if en == 0 {
				job.reply <- sysVolResult{}
				continue
			}
			job.reply <- queryWinMasterVolume(en)

		case sysVolOpDuck:
			if len(duckedHandles) > 0 {
				job.reply <- sysVolResult{ok: true, duckedCount: len(duckedHandles)}
				continue
			}
			en := ensureEnum()
			if en == 0 {
				job.reply <- sysVolResult{}
				continue
			}
			duckedHandles = duckOtherSessionsOnWin(en, selfPID)
			if len(duckedHandles) > 0 {
				recs := make([]duckedSessionRecord, len(duckedHandles))
				for i, h := range duckedHandles {
					recs[i] = h.record
				}
				saveDuckState(recs)
			}
			job.reply <- sysVolResult{ok: true, duckedCount: len(duckedHandles)}

		case sysVolOpUnduck:
			restored := unduckSessionsOnWin(duckedHandles)
			duckedHandles = nil
			clearDuckState()
			job.reply <- sysVolResult{ok: true, duckedCount: restored}

		case sysVolOpRecover:
			recs := loadDuckState()
			if len(recs) == 0 {
				job.reply <- sysVolResult{ok: true}
				continue
			}
			restored := 0
			if en := ensureEnum(); en != 0 {
				restored = recoverDuckedSessionsOnWin(en, recs)
			}
			clearDuckState()
			job.reply <- sysVolResult{ok: true, duckedCount: restored}
		}
	}
}

func queryWinMasterVolume(enumPtr uintptr) sysVolResult {
	var devPtr uintptr
	hr, _, _ := syscall.SyscallN(
		comVtbl(enumPtr, 4),
		enumPtr,
		uintptr(eRender),
		uintptr(eConsole),
		uintptr(unsafe.Pointer(&devPtr)),
	)
	if int32(hr) < 0 || devPtr == 0 {
		return sysVolResult{}
	}
	defer comRelease(devPtr)

	var epVolPtr uintptr
	hr, _, _ = syscall.SyscallN(
		comVtbl(devPtr, 3),
		devPtr,
		uintptr(unsafe.Pointer(&iidIAudioEndpointVolume)),
		uintptr(clsctxAll),
		0,
		uintptr(unsafe.Pointer(&epVolPtr)),
	)
	if int32(hr) < 0 || epVolPtr == 0 {
		return sysVolResult{}
	}
	defer comRelease(epVolPtr)

	var level float32
	hr, _, _ = syscall.SyscallN(
		comVtbl(epVolPtr, 9),
		epVolPtr,
		uintptr(unsafe.Pointer(&level)),
	)
	if int32(hr) < 0 {
		return sysVolResult{}
	}

	var mute int32
	_, _, _ = syscall.SyscallN(
		comVtbl(epVolPtr, 15),
		epVolPtr,
		uintptr(unsafe.Pointer(&mute)),
	)

	return sysVolResult{
		level: float64(level),
		muted: mute != 0,
		ok:    true,
	}
}

func forEachActiveRenderEndpoint(enumPtr uintptr, fn func(devPtr uintptr)) {
	var colPtr uintptr
	hr, _, _ := syscall.SyscallN(
		comVtbl(enumPtr, 3),
		enumPtr,
		uintptr(eRender),
		uintptr(deviceStateActive),
		uintptr(unsafe.Pointer(&colPtr)),
	)
	if int32(hr) < 0 || colPtr == 0 {
		return
	}
	defer comRelease(colPtr)

	var devCount uint32
	hr, _, _ = syscall.SyscallN(comVtbl(colPtr, 3), colPtr, uintptr(unsafe.Pointer(&devCount)))
	if int32(hr) < 0 || devCount == 0 {
		return
	}

	for i := uint32(0); i < devCount; i++ {
		var devPtr uintptr
		hr, _, _ = syscall.SyscallN(comVtbl(colPtr, 4), colPtr, uintptr(i), uintptr(unsafe.Pointer(&devPtr)))
		if int32(hr) < 0 || devPtr == 0 {
			continue
		}
		fn(devPtr)
		comRelease(devPtr)
	}
}

func readSessionMeta(ctrlPtr uintptr) duckedSessionRecord {
	var rec duckedSessionRecord
	ctrl2Ptr := comQueryInterface(ctrlPtr, &iidIAudioSessionCtrl2)
	if ctrl2Ptr == 0 {
		return rec
	}
	defer comRelease(ctrl2Ptr)

	// IAudioSessionControl2::GetSessionInstanceIdentifier is vtable index 13.
	var idPtr uintptr
	if hrID, _, _ := syscall.SyscallN(comVtbl(ctrl2Ptr, 13), ctrl2Ptr, uintptr(unsafe.Pointer(&idPtr))); int32(hrID) >= 0 && idPtr != 0 {
		rec.InstanceID = coTaskMemUTF16ToString(idPtr)
	}
	// IAudioSessionControl2::GetProcessId is vtable index 14.
	var pid uint32
	if hrP, _, _ := syscall.SyscallN(comVtbl(ctrl2Ptr, 14), ctrl2Ptr, uintptr(unsafe.Pointer(&pid))); int32(hrP) >= 0 {
		rec.PID = pid
	}
	return rec
}

func duckOtherSessionsOnWin(enumPtr uintptr, selfPID uint32) []duckedSessionHandle {
	var ducked []duckedSessionHandle
	forEachActiveRenderEndpoint(enumPtr, func(devPtr uintptr) {
		ducked = append(ducked, duckDeviceSessions(devPtr, selfPID)...)
	})
	return ducked
}

func duckDeviceSessions(devPtr uintptr, selfPID uint32) []duckedSessionHandle {
	var mgrPtr uintptr
	hr, _, _ := syscall.SyscallN(
		comVtbl(devPtr, 3),
		devPtr,
		uintptr(unsafe.Pointer(&iidIAudioSessionMgr2)),
		uintptr(clsctxAll),
		0,
		uintptr(unsafe.Pointer(&mgrPtr)),
	)
	if int32(hr) < 0 || mgrPtr == 0 {
		return nil
	}
	defer comRelease(mgrPtr)

	var sesEnumPtr uintptr
	hr, _, _ = syscall.SyscallN(comVtbl(mgrPtr, 5), mgrPtr, uintptr(unsafe.Pointer(&sesEnumPtr)))
	if int32(hr) < 0 || sesEnumPtr == 0 {
		return nil
	}
	defer comRelease(sesEnumPtr)

	var count int32
	hr, _, _ = syscall.SyscallN(comVtbl(sesEnumPtr, 3), sesEnumPtr, uintptr(unsafe.Pointer(&count)))
	if int32(hr) < 0 || count <= 0 {
		return nil
	}

	var ducked []duckedSessionHandle
	for i := int32(0); i < count; i++ {
		var ctrlPtr uintptr
		hr, _, _ = syscall.SyscallN(comVtbl(sesEnumPtr, 4), sesEnumPtr, uintptr(i), uintptr(unsafe.Pointer(&ctrlPtr)))
		if int32(hr) < 0 || ctrlPtr == 0 {
			continue
		}

		var state uint32
		if hrS, _, _ := syscall.SyscallN(comVtbl(ctrlPtr, 3), ctrlPtr, uintptr(unsafe.Pointer(&state))); int32(hrS) >= 0 && state == audioSessionStateExpired {
			comRelease(ctrlPtr)
			continue
		}

		meta := readSessionMeta(ctrlPtr)
		if meta.PID == selfPID && selfPID != 0 {
			comRelease(ctrlPtr)
			continue
		}

		volPtr := comQueryInterface(ctrlPtr, &iidISimpleAudioVolume)
		comRelease(ctrlPtr)
		if volPtr == 0 {
			continue
		}

		var alreadyMuted int32
		if hrM, _, _ := syscall.SyscallN(comVtbl(volPtr, 6), volPtr, uintptr(unsafe.Pointer(&alreadyMuted))); int32(hrM) < 0 || alreadyMuted != 0 {
			comRelease(volPtr)
			continue
		}
		if hrSet, _, _ := syscall.SyscallN(comVtbl(volPtr, 5), volPtr, 1, 0); int32(hrSet) < 0 {
			comRelease(volPtr)
			continue
		}
		ducked = append(ducked, duckedSessionHandle{volPtr: volPtr, record: meta})
	}
	return ducked
}

func recoverDuckedSessionsOnWin(enumPtr uintptr, records []duckedSessionRecord) int {
	wantIDs := make(map[string]bool, len(records))
	wantPIDs := make(map[uint32]bool, len(records))
	for _, r := range records {
		if r.InstanceID != "" {
			wantIDs[r.InstanceID] = true
		} else if r.PID != 0 {
			wantPIDs[r.PID] = true
		}
	}
	if len(wantIDs) == 0 && len(wantPIDs) == 0 {
		return 0
	}

	restored := 0
	forEachActiveRenderEndpoint(enumPtr, func(devPtr uintptr) {
		var mgrPtr uintptr
		hr, _, _ := syscall.SyscallN(
			comVtbl(devPtr, 3),
			devPtr,
			uintptr(unsafe.Pointer(&iidIAudioSessionMgr2)),
			uintptr(clsctxAll),
			0,
			uintptr(unsafe.Pointer(&mgrPtr)),
		)
		if int32(hr) < 0 || mgrPtr == 0 {
			return
		}
		defer comRelease(mgrPtr)

		var sesEnumPtr uintptr
		hr, _, _ = syscall.SyscallN(comVtbl(mgrPtr, 5), mgrPtr, uintptr(unsafe.Pointer(&sesEnumPtr)))
		if int32(hr) < 0 || sesEnumPtr == 0 {
			return
		}
		defer comRelease(sesEnumPtr)

		var count int32
		hr, _, _ = syscall.SyscallN(comVtbl(sesEnumPtr, 3), sesEnumPtr, uintptr(unsafe.Pointer(&count)))
		if int32(hr) < 0 || count <= 0 {
			return
		}
		for i := int32(0); i < count; i++ {
			var ctrlPtr uintptr
			hr, _, _ = syscall.SyscallN(comVtbl(sesEnumPtr, 4), sesEnumPtr, uintptr(i), uintptr(unsafe.Pointer(&ctrlPtr)))
			if int32(hr) < 0 || ctrlPtr == 0 {
				continue
			}
			meta := readSessionMeta(ctrlPtr)
			matched := (meta.InstanceID != "" && wantIDs[meta.InstanceID]) || (meta.PID != 0 && wantPIDs[meta.PID])
			if !matched {
				comRelease(ctrlPtr)
				continue
			}
			volPtr := comQueryInterface(ctrlPtr, &iidISimpleAudioVolume)
			comRelease(ctrlPtr)
			if volPtr == 0 {
				continue
			}
			if hrSet, _, _ := syscall.SyscallN(comVtbl(volPtr, 5), volPtr, 0, 0); int32(hrSet) >= 0 {
				restored++
			}
			comRelease(volPtr)
		}
	})
	return restored
}

func unduckSessionsOnWin(handles []duckedSessionHandle) int {
	restored := 0
	for _, h := range handles {
		if h.volPtr == 0 {
			continue
		}
		_, _, _ = syscall.SyscallN(comVtbl(h.volPtr, 5), h.volPtr, 0, 0)
		comRelease(h.volPtr)
		restored++
	}
	return restored
}

func systemOutputVolume() (float64, bool, bool) {
	reply := make(chan sysVolResult, 1)
	select {
	case ensureSysVolWorker() <- sysVolJob{op: sysVolOpQuery, reply: reply}:
	default:
		return 1.0, false, false
	}
	select {
	case res := <-reply:
		return res.level, res.muted, res.ok
	case <-time.After(35 * time.Millisecond):
		return 1.0, false, false
	}
}

// DuckOtherApps mutes all other non-muted Windows audio sessions so loud speaker
// playback does not drown out microphone speech during voice recording.
func DuckOtherApps() {
	reply := make(chan sysVolResult, 1)
	select {
	case ensureSysVolWorker() <- sysVolJob{op: sysVolOpDuck, reply: reply}:
	default:
		return
	}
	select {
	case <-reply:
	case <-time.After(150 * time.Millisecond):
	}
}

// UnduckOtherApps immediately unmutes the exact Windows audio sessions muted by DuckOtherApps.
func UnduckOtherApps() {
	reply := make(chan sysVolResult, 1)
	select {
	case ensureSysVolWorker() <- sysVolJob{op: sysVolOpUnduck, reply: reply}:
	default:
		return
	}
	select {
	case <-reply:
	case <-time.After(250 * time.Millisecond):
	}
}

// RecoverDuckedApps unmutes any audio sessions left muted by a previous process
// crash or forced termination during voice recording.
func RecoverDuckedApps() {
	reply := make(chan sysVolResult, 1)
	select {
	case ensureSysVolWorker() <- sysVolJob{op: sysVolOpRecover, reply: reply}:
	default:
		return
	}
	select {
	case <-reply:
	case <-time.After(300 * time.Millisecond):
	}
}
