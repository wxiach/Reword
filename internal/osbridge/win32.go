//go:build windows

package osbridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/egoist/mygo"

	"hone/internal/doubletap"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")

	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop           = user32.NewProc("BringWindowToTop")
	procIsWindow                   = user32.NewProc("IsWindow")
	procIsIconic                   = user32.NewProc("IsIconic")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procGetWindowThreadProcessId   = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextW             = user32.NewProc("GetWindowTextW")
	procGetClassNameW              = user32.NewProc("GetClassNameW")
	procGetCursorPos               = user32.NewProc("GetCursorPos")
	procGetAsyncKeyState           = user32.NewProc("GetAsyncKeyState")
	procGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	procSendInput                  = user32.NewProc("SendInput")
	procMapVirtualKeyW             = user32.NewProc("MapVirtualKeyW")
	procAttachThreadInput          = user32.NewProc("AttachThreadInput")
	procSetWindowsHookExW          = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx        = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx             = user32.NewProc("CallNextHookEx")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procPeekMessageW               = user32.NewProc("PeekMessageW")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW         = user32.NewProc("PostThreadMessageW")
	procMonitorFromWindow          = user32.NewProc("MonitorFromWindow")
	procMonitorFromPoint           = user32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW            = user32.NewProc("GetMonitorInfoW")
	procEnumDisplayMonitors        = user32.NewProc("EnumDisplayMonitors")
	procGetDpiForWindow            = user32.NewProc("GetDpiForWindow")
	procGetDpiForSystem            = user32.NewProc("GetDpiForSystem")
	procLoadImageW                 = user32.NewProc("LoadImageW")
	procSendMessageW               = user32.NewProc("SendMessageW")
	procGetSystemMetrics           = user32.NewProc("GetSystemMetrics")
	procGetSystemMetricsForDpi     = user32.NewProc("GetSystemMetricsForDpi")

	procGetDpiForMonitor = shcore.NewProc("GetDpiForMonitor")

	procGetCurrentThreadId         = kernel32.NewProc("GetCurrentThreadId")
	procGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")
	procOpenProcess                = kernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle                = kernel32.NewProc("CloseHandle")
)

const (
	whKeyboardLL          = 13
	wmKeyDown             = 0x0100
	wmKeyUp               = 0x0101
	wmSysKeyDown          = 0x0104
	wmSysKeyUp            = 0x0105
	wmQuit                = 0x0012
	wmSetIcon             = 0x0080
	wmUser                = 0x0400
	iconSmall             = 0
	iconBig               = 1
	imageIcon             = 1
	lrShared              = 0x8000
	smCxIcon              = 11
	smCyIcon              = 12
	smCxSmIcon            = 49
	smCySmIcon            = 50
	pmNoRemove            = 0x0000
	llkhfInjected         = 0x10
	llkhfLowerILInjected  = 0x02
	inputKeyboard         = 1
	keyeventfKeyUp        = 0x0002
	swRestore             = 9
	mapvkVkToVsc          = 0
	monitorDefaultNearest = 2
	mdtEffectiveDPI       = 0

	// Magic tag on synthetic SendInput keystrokes so llKeyboardProc ignores our own injections.
	rewordKeyExtraInfo uintptr = 0x52455744

	processQueryLimitedInformation = 0x1000

	vkShift    = 0x10
	vkControl  = 0x11
	vkMenu     = 0x12
	vkLWin     = 0x5B
	vkRWin     = 0x5C
	vkLShift   = 0xA0
	vkRShift   = 0xA1
	vkLControl = 0xA2
	vkRControl = 0xA3
	vkLMenu    = 0xA4
	vkRMenu    = 0xA5
	// Unassigned VK used to mask Alt/Win release so DefWindowProc does not activate
	// the target app's menu bar (SC_KEYMENU) or the Start menu.
	vkMenuMask = 0xE8

	vkKeyA = 0x41
	vkKeyC = 0x43
	vkKeyV = 0x56
	vkKeyZ = 0x5A
)

type winPoint struct {
	X, Y int32
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winMonitorInfo struct {
	CbSize    uint32
	RcMonitor winRect
	RcWork    winRect
	DwFlags   uint32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type kbdLLHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

// winInput matches the 40-byte Win32 INPUT structure on 64-bit Windows.
type winInput struct {
	Type uint32
	_    uint32 // alignment padding before union
	Ki   keybdInput
	_    [8]byte // union size = sizeof(MOUSEINPUT) = 32 bytes
}

type keybdInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	_           uint32 // alignment padding for uintptr
	DwExtraInfo uintptr
}

type displayMetrics struct {
	Handle uintptr
	Bounds winRect
	DPI    int
}

var unsafeSelectAllProcesses = map[string]bool{
	"explorer":                true,
	"searchhost":              true,
	"shellexperiencehost":     true,
	"startmenuexperiencehost": true,
	"applicationframehost":    true,
}

var unsafeSelectAllClasses = map[string]bool{
	"Progman":                true,
	"WorkerW":                true,
	"Shell_TrayWnd":          true,
	"Shell_SecondaryTrayWnd": true,
	"CabinetWClass":          true,
}

// Monotonic time origin for double-tap timing (immune to NTP / wall-clock jumps).
var hookBootTime = time.Now()

type hookStartResult struct {
	tid uint32
	hhk uintptr
}

// Package-level WH_KEYBOARD_LL callback (allocated once to never leak syscall callbacks).
var (
	hookLifecycleMu sync.Mutex
	hookThreadID    uint32
	hookDone        chan struct{}
	hookHandle      atomic.Uintptr
	hookMode        atomic.Int32 // 0=off, 1=ctrl, 2=alt, 3=shift, 4=meta
	hookTriggerCh   = make(chan uint64, 8)

	hookDetectorMu sync.Mutex
	hookDetector   *doubletap.Detector
	hookGen        uint64

	hookCallbackOnce sync.Once
	hookCallbackPtr  uintptr

	enumMonMu           sync.Mutex
	enumMonCallbackOnce sync.Once
	enumMonCallbackPtr  uintptr
	enumMonSink         []displayMetrics
)

func initHookCallback() {
	hookCallbackOnce.Do(func() {
		hookCallbackPtr = syscall.NewCallback(llKeyboardProc)
	})
}

func initEnumMonitorCallback() {
	enumMonCallbackOnce.Do(func() {
		enumMonCallbackPtr = syscall.NewCallback(func(hMon, _, _, _ uintptr) uintptr {
			var mi winMonitorInfo
			mi.CbSize = uint32(unsafe.Sizeof(mi))
			if r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi))); r != 0 {
				enumMonSink = append(enumMonSink, displayMetrics{
					Handle: hMon,
					Bounds: mi.RcMonitor,
					DPI:    getMonitorDPI(hMon),
				})
			}
			return 1
		})
	})
}

func getSystemDPI() int {
	if procGetDpiForSystem.Find() == nil {
		if d, _, _ := procGetDpiForSystem.Call(); d >= 96 {
			return int(d)
		}
	}
	return 96
}

func getMonitorDPI(hMon uintptr) int {
	if hMon != 0 && procGetDpiForMonitor.Find() == nil {
		var dx, dy uint32
		if hr, _, _ := procGetDpiForMonitor.Call(hMon, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx >= 96 {
			return int(dx)
		}
	}
	return getSystemDPI()
}

func getWindowDPI(hwnd uintptr) int {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(hwnd); d >= 96 {
			return int(d)
		}
	}
	return getSystemDPI()
}

func enumDisplayMetrics() []displayMetrics {
	initEnumMonitorCallback()
	enumMonMu.Lock()
	defer enumMonMu.Unlock()
	enumMonSink = enumMonSink[:0]
	procEnumDisplayMonitors.Call(0, 0, enumMonCallbackPtr, 0)
	out := make([]displayMetrics, len(enumMonSink))
	copy(out, enumMonSink)
	return out
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

func scaledRound(v, num, den int) int {
	return floorDiv(2*v*num+den, 2*den)
}

// physicalPointToDIP converts a Win32 physical screen pixel into MyGo's exact DIP space
// (matching github.com/egoist/mygo/internal/windows/dips.go so DisplayNearestPoint
// always resolves the exact monitor across 125%/150%/200% and mixed-DPI layouts).
func physicalPointToDIP(px, py int, displays []displayMetrics, fallbackDPI int) (int, int) {
	if fallbackDPI <= 0 {
		fallbackDPI = 96
	}
	if len(displays) == 0 {
		return floorDiv(px*96, fallbackDPI), floorDiv(py*96, fallbackDPI)
	}

	minDPI := fallbackDPI
	for i, d := range displays {
		dpi := d.DPI
		if dpi <= 0 {
			dpi = fallbackDPI
		}
		if i == 0 || dpi < minDPI {
			minDPI = dpi
		}
	}

	// Pick the display containing (px, py), or the nearest display by Euclidean distance.
	bestIdx := 0
	bestHit := false
	bestDist := int64(-1)
	for i, d := range displays {
		b := d.Bounds
		if px >= int(b.Left) && px < int(b.Right) && py >= int(b.Top) && py < int(b.Bottom) {
			bestIdx = i
			bestHit = true
			break
		}
		var dx, dy int64
		if px < int(b.Left) {
			dx = int64(int(b.Left) - px)
		} else if px >= int(b.Right) {
			dx = int64(px - int(b.Right) + 1)
		}
		if py < int(b.Top) {
			dy = int64(int(b.Top) - py)
		} else if py >= int(b.Bottom) {
			dy = int64(py - int(b.Bottom) + 1)
		}
		dist := dx*dx + dy*dy
		if !bestHit && (bestDist < 0 || dist < bestDist) {
			bestDist = dist
			bestIdx = i
		}
	}

	chosen := displays[bestIdx]
	dpi := chosen.DPI
	if dpi <= 0 {
		dpi = fallbackDPI
	}
	originPxX, originPxY := int(chosen.Bounds.Left), int(chosen.Bounds.Top)
	originDipX := scaledRound(originPxX, 96, minDPI)
	originDipY := scaledRound(originPxY, 96, minDPI)
	return originDipX + floorDiv((px-originPxX)*96, dpi),
		originDipY + floorDiv((py-originPxY)*96, dpi)
}

func vkToDoubleTapKey(vk uint32) doubletap.Key {
	switch vk {
	case vkControl, vkLControl, vkRControl:
		return doubletap.KeyCtrl
	case vkMenu, vkLMenu, vkRMenu:
		return doubletap.KeyAlt
	case vkShift, vkLShift, vkRShift:
		return doubletap.KeyShift
	case vkLWin, vkRWin:
		return doubletap.KeyMeta
	default:
		return doubletap.KeyOther
	}
}

func llKeyboardProc(nCode int, wParam uintptr, lParam uintptr) uintptr {
	mode := hookMode.Load()
	if nCode >= 0 && mode > 0 && lParam != 0 {
		msg := uint32(wParam)
		isDown := msg == wmKeyDown || msg == wmSysKeyDown
		isUp := msg == wmKeyUp || msg == wmSysKeyUp
		if isDown || isUp {
			kb := (*kbdLLHookStruct)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
			injected := (kb.Flags&(llkhfInjected|llkhfLowerILInjected)) != 0 || kb.DwExtraInfo == rewordKeyExtraInfo
			evType := doubletap.EventDown
			if isUp {
				evType = doubletap.EventUp
			}
			nowMs := time.Since(hookBootTime).Milliseconds()
			hookDetectorMu.Lock()
			det := hookDetector
			gen := hookGen
			triggered := false
			if det != nil {
				triggered = det.OnKeyEvent(doubletap.Event{
					Key:      vkToDoubleTapKey(kb.VkCode),
					Type:     evType,
					NowMs:    nowMs,
					Injected: injected,
				})
			}
			hookDetectorMu.Unlock()
			if triggered {
				select {
				case hookTriggerCh <- gen:
				default:
				}
			}
		}
	}
	ret, _, _ := procCallNextHookEx.Call(hookHandle.Load(), uintptr(nCode), wParam, lParam)
	return ret
}

type win32Bridge struct {
	mu          sync.Mutex
	onTrigger   func()
	activeGen   uint64
	emitterDone chan struct{}
	disposed    bool
	clip        clipboardRestorer
}

func New() Bridge {
	b := &win32Bridge{
		emitterDone: make(chan struct{}),
	}
	go b.emitterLoop()
	return b
}

func (b *win32Bridge) emitterLoop() {
	for {
		select {
		case <-b.emitterDone:
			return
		case gen := <-hookTriggerCh:
			b.mu.Lock()
			var cb func()
			if !b.disposed && gen == b.activeGen {
				cb = b.onTrigger
			}
			b.mu.Unlock()
			if cb != nil {
				go cb()
			}
		}
	}
}

// startHookThread installs the WH_KEYBOARD_LL hook on a dedicated locked OS thread.
// Caller must hold hookLifecycleMu.
func startHookThread() bool {
	if hookThreadID != 0 && hookDone != nil {
		return hookHandle.Load() != 0
	}
	initHookCallback()
	ready := make(chan hookStartResult, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		tid, _, _ := procGetCurrentThreadId.Call()
		// Create thread message queue before signaling ready so PostThreadMessageW(WM_QUIT)
		// can never fail with ERROR_INVALID_THREAD_ID.
		var msg winMsg
		procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, wmUser, wmUser, pmNoRemove)

		hMod, _, _ := procGetModuleHandleW.Call(0)
		hhk, _, _ := procSetWindowsHookExW.Call(whKeyboardLL, hookCallbackPtr, hMod, 0)
		if hhk != 0 {
			hookHandle.Store(hhk)
		}
		ready <- hookStartResult{tid: uint32(tid), hhk: hhk}
		if hhk == 0 {
			return
		}
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
		procUnhookWindowsHookEx.Call(hhk)
		hookHandle.CompareAndSwap(hhk, 0)
	}()

	select {
	case res := <-ready:
		if res.hhk == 0 {
			<-done
			return false
		}
		hookThreadID = res.tid
		hookDone = done
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

// stopHookThread stops the hook thread and removes WH_KEYBOARD_LL cleanly.
// Caller must hold hookLifecycleMu.
func stopHookThread() {
	hookMode.Store(0)
	tid := hookThreadID
	done := hookDone
	hookThreadID = 0
	hookDone = nil
	if tid == 0 {
		return
	}
	procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
	if done != nil {
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (b *win32Bridge) Warmup() {}

func (b *win32Bridge) Dispose() {
	b.mu.Lock()
	if b.disposed {
		b.mu.Unlock()
		return
	}
	b.disposed = true
	b.onTrigger = nil
	b.activeGen = 0
	close(b.emitterDone)
	b.mu.Unlock()

	hookLifecycleMu.Lock()
	hookDetectorMu.Lock()
	hookGen++
	hookDetector = nil
	hookDetectorMu.Unlock()
	stopHookThread()
	hookLifecycleMu.Unlock()

	b.clip.flushPending()
}

func (b *win32Bridge) IsAccessibilityGranted() bool { return true }
func (b *win32Bridge) OpenAccessibilitySettings()   {}

func (b *win32Bridge) OpenPath(path string) error {
	clean, err := sanitizeOpenPath(path)
	if err != nil {
		return err
	}
	cmd := exec.Command("explorer.exe", clean)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (b *win32Bridge) SetDoubleTapWatcher(key doubletap.Key, onTrigger func()) error {
	hookLifecycleMu.Lock()
	defer hookLifecycleMu.Unlock()

	b.mu.Lock()
	if b.disposed {
		b.mu.Unlock()
		return nil
	}
	b.mu.Unlock()

	var mode int32
	switch key {
	case doubletap.KeyCtrl:
		mode = 1
	case doubletap.KeyAlt:
		mode = 2
	case doubletap.KeyShift:
		mode = 3
	case doubletap.KeyMeta:
		mode = 4
	default:
		mode = 0
	}

	hookDetectorMu.Lock()
	hookGen++
	gen := hookGen
	if mode == 0 {
		hookDetector = nil
	} else {
		hookDetector = doubletap.NewDetector(key, doubletap.DefaultTiming)
	}
	hookDetectorMu.Unlock()

	b.mu.Lock()
	b.onTrigger = onTrigger
	b.activeGen = gen
	b.mu.Unlock()

	if mode == 0 {
		stopHookThread()
		return nil
	}
	if !startHookThread() {
		hookMode.Store(0)
		return syscall.EINVAL
	}
	hookMode.Store(mode)
	return nil
}

func getWindowText(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func getClassName(hwnd uintptr) string {
	var buf [128]uint16
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func getProcessName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	hProc, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(pid))
	if hProc == 0 {
		return ""
	}
	defer procCloseHandle.Call(hProc)

	var buf [512]uint16
	size := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageNameW.Call(hProc, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 || size == 0 {
		return ""
	}
	full := syscall.UTF16ToString(buf[:size])
	base := filepath.Base(full)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func anyModifierPressed() bool {
	keys := []uintptr{vkControl, vkLControl, vkRControl, vkShift, vkLShift, vkRShift, vkMenu, vkLMenu, vkRMenu, vkLWin, vkRWin}
	for _, k := range keys {
		state, _, _ := procGetAsyncKeyState.Call(k)
		if (uint16(state) & 0x8000) != 0 {
			return true
		}
	}
	return false
}

func waitModifiersUp(maxMs int) {
	for elapsed := 0; elapsed < maxMs && anyModifierPressed(); elapsed += 15 {
		time.Sleep(15 * time.Millisecond)
	}
}

func mapVKToScan(vk uint16) uint16 {
	if vk == vkMenuMask {
		return 0
	}
	sc, _, _ := procMapVirtualKeyW.Call(uintptr(vk), mapvkVkToVsc)
	return uint16(sc)
}

func makeKeyInput(vk uint16, keyUp bool) winInput {
	var flags uint32
	if keyUp {
		flags = keyeventfKeyUp
	}
	return winInput{
		Type: inputKeyboard,
		Ki: keybdInput{
			WVk:         vk,
			WScan:       mapVKToScan(vk),
			DwFlags:     flags,
			DwExtraInfo: rewordKeyExtraInfo,
		},
	}
}

func sendInputs(inputs []winInput) {
	if len(inputs) == 0 {
		return
	}
	procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(winInput{}),
	)
}

func isKeyDown(vk uint16) bool {
	state, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return (uint16(state) & 0x8000) != 0
}

func releaseModifiers() {
	altOrWinDown := isKeyDown(vkLMenu) || isKeyDown(vkRMenu) || isKeyDown(vkMenu) || isKeyDown(vkLWin) || isKeyDown(vkRWin)
	mods := []uint16{vkLMenu, vkRMenu, vkMenu, vkLShift, vkRShift, vkShift, vkLWin, vkRWin, vkLControl, vkRControl, vkControl}
	var list []winInput
	if altOrWinDown {
		// Mask Alt/Win release so DefWindowProc won't focus the target app's menu bar (SC_KEYMENU) or Start menu.
		list = append(list, makeKeyInput(vkMenuMask, false), makeKeyInput(vkMenuMask, true))
	}
	for _, vk := range mods {
		if isKeyDown(vk) {
			list = append(list, makeKeyInput(vk, true))
		}
	}
	if len(list) > 0 {
		sendInputs(list)
		time.Sleep(15 * time.Millisecond)
	}
}

func sendCtrlCombo(vk uint16) {
	inputs := []winInput{
		makeKeyInput(vkControl, false),
		makeKeyInput(vk, false),
		makeKeyInput(vk, true),
		makeKeyInput(vkControl, true),
	}
	sendInputs(inputs)
}

func focusWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	if r, _, _ := procIsWindow.Call(hwnd); r == 0 {
		return false
	}
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == hwnd {
		return true
	}

	curThread, _, _ := procGetCurrentThreadId.Call()
	var dummy uint32
	var fgThread uintptr
	if fg != 0 {
		fgThread, _, _ = procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&dummy)))
	}
	targetThread, _, _ := procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&dummy)))

	if fgThread != 0 && fgThread != curThread {
		procAttachThreadInput.Call(curThread, fgThread, 1)
	}
	if targetThread != 0 && targetThread != curThread {
		procAttachThreadInput.Call(curThread, targetThread, 1)
	}

	procBringWindowToTop.Call(hwnd)
	ok, _, _ := procSetForegroundWindow.Call(hwnd)

	if targetThread != 0 && targetThread != curThread {
		procAttachThreadInput.Call(curThread, targetThread, 0)
	}
	if fgThread != 0 && fgThread != curThread {
		procAttachThreadInput.Call(curThread, fgThread, 0)
	}
	if ok != 0 {
		return true
	}
	fg2, _, _ := procGetForegroundWindow.Call()
	return fg2 == hwnd
}

func waitClipboardChange(beforeSeq uint32, maxMs int) bool {
	if maxMs <= 0 {
		maxMs = 240
	}
	for elapsed := 0; elapsed < maxMs; elapsed += 10 {
		time.Sleep(10 * time.Millisecond)
		seq, _, _ := procGetClipboardSequenceNumber.Call()
		if uint32(seq) != beforeSeq {
			return true
		}
	}
	return false
}

func (b *win32Bridge) SmartCapture() CaptureResult {
	hwnd, _, _ := procGetForegroundWindow.Call()
	if hwnd == 0 {
		return CaptureResult{Reason: ReasonBridgeError}
	}

	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if int(pid) == os.Getpid() {
		// Never capture or polish Reword's own Settings / HUD windows (protects API keys & shortcut recorder).
		return CaptureResult{Reason: ReasonSelfWindow}
	}

	prevSnap, hadPending := b.clip.acquireSnapshot()
	initialSeq, _, _ := procGetClipboardSequenceNumber.Call()
	needRestore := hadPending
	defer func() {
		curSeq, _, _ := procGetClipboardSequenceNumber.Call()
		if needRestore || uint32(curSeq) != uint32(initialSeq) {
			RestoreClipboard(prevSnap)
		}
	}()

	procName := getProcessName(pid)
	title := getWindowText(hwnd)
	cls := getClassName(hwnd)

	hMon, _, _ := procMonitorFromWindow.Call(hwnd, monitorDefaultNearest)
	var px, py int
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r != 0 && (rc.Right-rc.Left) > 100 {
		px = int((rc.Left + rc.Right) / 2)
		py = int(rc.Bottom - 26)
	} else {
		var pt winPoint
		procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		px, py = int(pt.X), int(pt.Y)
		if hMon == 0 {
			packed := uintptr(uint32(pt.X)) | uintptr(uint32(pt.Y))<<32
			hMon, _, _ = procMonitorFromPoint.Call(packed, monitorDefaultNearest)
		}
	}
	anchorX, anchorY := physicalPointToDIP(px, py, enumDisplayMetrics(), getWindowDPI(hwnd))

	target := &TargetWindow{
		Platform:    "windows",
		HWND:        hwnd,
		PID:         int(pid),
		ProcessName: procName,
		WindowTitle: title,
		WindowClass: cls,
		DisplayID:   int64(hMon),
		AnchorX:     anchorX,
		AnchorY:     anchorY,
	}

	// 1. Try copying existing selection first (Ctrl+C).
	seqBefore, _, _ := procGetClipboardSequenceNumber.Call()
	waitModifiersUp(320)
	releaseModifiers()
	sendCtrlCombo(vkKeyC)
	if waitClipboardChange(uint32(seqBefore), 110) {
		text := mygo.Clipboard.ReadText()
		RestoreClipboard(prevSnap)
		needRestore = false
		if strings.TrimSpace(text) != "" {
			return CaptureResult{
				Captured: true,
				Mode:     CaptureSelection,
				Text:     text,
				Target:   target,
			}
		}
	}

	// 2. Guard against selecting all files/icons on Desktop / Explorer / Taskbar.
	if unsafeSelectAllProcesses[strings.ToLower(procName)] || unsafeSelectAllClasses[cls] {
		return CaptureResult{Target: target, Reason: ReasonUnsafeWindow}
	}

	// 3. Auto select-all in active input box (Ctrl+A then Ctrl+C).
	seqBefore, _, _ = procGetClipboardSequenceNumber.Call()
	waitModifiersUp(200)
	releaseModifiers()
	sendCtrlCombo(vkKeyA)
	time.Sleep(30 * time.Millisecond)
	sendCtrlCombo(vkKeyC)
	if waitClipboardChange(uint32(seqBefore), 240) {
		text := mygo.Clipboard.ReadText()
		RestoreClipboard(prevSnap)
		needRestore = false
		if strings.TrimSpace(text) != "" {
			return CaptureResult{
				Captured: true,
				Mode:     CaptureSelectAll,
				Text:     text,
				Target:   target,
			}
		}
	}

	return CaptureResult{Target: target, Reason: ReasonEmpty}
}

func (b *win32Bridge) IsTargetStillForeground(target *TargetWindow) bool {
	if target == nil || target.HWND == 0 {
		return false
	}
	fg, _, _ := procGetForegroundWindow.Call()
	return fg == target.HWND
}

func (b *win32Bridge) ReplaceInTarget(target *TargetWindow, text string, opts ReplaceOptions) bool {
	if target == nil || target.HWND == 0 {
		return false
	}
	var prevSnap ClipboardSnapshot
	var hadPending bool
	if opts.RestoreClipboard {
		prevSnap, hadPending = b.clip.acquireSnapshot()
	}

	if err := WriteTempClipboard(text); err != nil {
		if hadPending {
			RestoreClipboard(prevSnap)
		}
		return false
	}

	if opts.Refocus {
		if !focusWindow(target.HWND) {
			if opts.RestoreClipboard {
				RestoreClipboard(prevSnap)
			}
			return false
		}
		time.Sleep(60 * time.Millisecond)
	}

	waitModifiersUp(200)
	releaseModifiers()
	if opts.SelectAllFirst {
		sendCtrlCombo(vkKeyA)
		time.Sleep(35 * time.Millisecond)
	}
	sendCtrlCombo(vkKeyV)

	if opts.RestoreClipboard {
		b.clip.scheduleRestore(text, prevSnap, clipboardRestoreDelay)
	}
	return true
}

func systemMetricForWindow(metric uintptr, def int, dpi int) int {
	if procGetSystemMetricsForDpi.Find() == nil && dpi >= 96 {
		if n, _, _ := procGetSystemMetricsForDpi.Call(metric, uintptr(dpi)); n != 0 {
			return int(n)
		}
	}
	if n, _, _ := procGetSystemMetrics.Call(metric); n != 0 {
		return int(n)
	}
	return def
}

// ApplyWindowAppIcon binds the embedded multi-resolution RT_GROUP_ICON (resource ID 1)
// to hwnd for both ICON_SMALL (16/24px) and ICON_BIG (32/48px) at the window's DPI so
// Windows Taskbar and Alt+Tab render crisp Bear icons on frameless windows.
func ApplyWindowAppIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	hMod, _, _ := procGetModuleHandleW.Call(0)
	if hMod == 0 {
		return
	}
	dpi := getWindowDPI(hwnd)
	smW := systemMetricForWindow(smCxSmIcon, 16, dpi)
	smH := systemMetricForWindow(smCySmIcon, 16, dpi)
	bigW := systemMetricForWindow(smCxIcon, 32, dpi)
	bigH := systemMetricForWindow(smCyIcon, 32, dpi)

	if hSm, _, _ := procLoadImageW.Call(hMod, 1, imageIcon, uintptr(smW), uintptr(smH), lrShared); hSm != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, hSm)
	}
	if hBig, _, _ := procLoadImageW.Call(hMod, 1, imageIcon, uintptr(bigW), uintptr(bigH), lrShared); hBig != 0 {
		procSendMessageW.Call(hwnd, wmSetIcon, iconBig, hBig)
	}
}
