//go:build darwin

package osbridge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"

	"hone/internal/doubletap"
)

const (
	coreGraphicsPath   = "/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics"
	coreFoundationPath = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
	appKitPath         = "/System/Library/Frameworks/AppKit.framework/AppKit"
	libObjCPath        = "/usr/lib/libobjc.A.dylib"

	// CGEventTapLocation / Placement / Options
	kCGHIDEventTap              uint32 = 0
	kCGSessionEventTap          uint32 = 1
	kCGHeadInsertEventTap       uint32 = 0
	kCGEventTapOptionDefault    uint32 = 0
	kCGEventTapOptionListenOnly uint32 = 1

	// CGEventType
	kCGEventKeyDown                uint32 = 10
	kCGEventFlagsChanged           uint32 = 12
	kCGEventTapDisabledByTimeout   uint32 = 0xFFFFFFFE
	kCGEventTapDisabledByUserInput uint32 = 0xFFFFFFFF

	// CGEventField
	kCGKeyboardEventKeycode uint32 = 9
	kCGEventSourceUserData  uint32 = 42

	// CGEventSourceStateID
	kCGEventSourceStatePrivate         int32 = -1
	kCGEventSourceStateCombinedSession int32 = 0

	// CGEventFlags modifier masks
	kCGEventFlagMaskShift     uint64 = 1 << 17
	kCGEventFlagMaskControl   uint64 = 1 << 18
	kCGEventFlagMaskAlternate uint64 = 1 << 19
	kCGEventFlagMaskCommand   uint64 = 1 << 20
	darwinAllModMask          uint64 = kCGEventFlagMaskShift | kCGEventFlagMaskControl | kCGEventFlagMaskAlternate | kCGEventFlagMaskCommand

	// macOS ANSI virtual keycodes for Cmd combos and modifier keys
	kVKANSIA        uint16 = 0x00
	kVKANSIZ        uint16 = 0x06
	kVKANSIC        uint16 = 0x08
	kVKANSIV        uint16 = 0x09
	kVKRightCommand int64  = 0x36 // 54
	kVKCommand      int64  = 0x37 // 55
	kVKShift        int64  = 0x38 // 56
	kVKOption       int64  = 0x3A // 58
	kVKControl      int64  = 0x3B // 59
	kVKRightShift   int64  = 0x3C // 60
	kVKRightOption  int64  = 0x3D // 61
	kVKRightControl int64  = 0x3E // 62

	// Magic tag on synthetic CGEventPost keystrokes so cgEventTapCallback ignores our own injections.
	rewordEventUserData int64 = 0x52455744

	// NSApplicationActivationOptions: ActivateAllWindows | ActivateIgnoringOtherApps
	nsAppActivateOptions uint64 = 3
)

var unsafeMacBundles = map[string]bool{
	"com.apple.finder": true,
	"com.apple.dock":   true,
}

var (
	darwinNativeOnce sync.Once
	darwinNativeErr  error

	cgEventTapCreate            func(tap, place, options uint32, eventsOfInterest uint64, callback, userInfo uintptr) uintptr
	cgEventTapEnable            func(tap uintptr, enable bool)
	cgEventGetFlags             func(event uintptr) uint64
	cgEventGetIntegerValueField func(event uintptr, field uint32) int64
	cgEventSetIntegerValueField func(event uintptr, field uint32, value int64)
	cgEventSetFlags             func(event uintptr, flags uint64)
	cgEventSourceCreate         func(stateID int32) uintptr
	cgEventSourceFlagsState     func(stateID int32) uint64
	cgEventCreateKeyboardEvent  func(source uintptr, virtualKey uint16, keyDown bool) uintptr
	cgEventPost                 func(tap uint32, event uintptr)

	cfMachPortCreateRunLoopSource func(allocator, port uintptr, order int) uintptr
	cfMachPortInvalidate          func(port uintptr)
	cfRunLoopGetCurrent           func() uintptr
	cfRunLoopAddSource            func(rl, source, mode uintptr)
	cfRunLoopRemoveSource         func(rl, source, mode uintptr)
	cfRunLoopRun                  func()
	cfRunLoopStop                 func(rl uintptr)
	cfRunLoopWakeUp               func(rl uintptr)
	cfRetain                      func(cf uintptr) uintptr
	cfRelease                     func(cf uintptr)
	kCFRunLoopCommonModes         uintptr

	objcAutoreleasePoolPush func() uintptr
	objcAutoreleasePoolPop  func(pool uintptr)

	selGeneralPasteboard    objc.SEL
	selChangeCount          objc.SEL
	selSharedWorkspace      objc.SEL
	selFrontmostApplication objc.SEL
	selLocalizedName        objc.SEL
	selBundleIdentifier     objc.SEL
	selProcessIdentifier    objc.SEL
	selUTF8String           objc.SEL
	selRunningAppWithPID    objc.SEL
	selActivateWithOptions  objc.SEL
)

func loadDarwinNative() error {
	darwinNativeOnce.Do(func() {
		libCG, err := purego.Dlopen(coreGraphicsPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinNativeErr = fmt.Errorf("load CoreGraphics: %w", err)
			return
		}
		libCF, err := purego.Dlopen(coreFoundationPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinNativeErr = fmt.Errorf("load CoreFoundation: %w", err)
			return
		}
		if _, err := purego.Dlopen(appKitPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL); err != nil {
			darwinNativeErr = fmt.Errorf("load AppKit: %w", err)
			return
		}
		libObjC, err := purego.Dlopen(libObjCPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			darwinNativeErr = fmt.Errorf("load libobjc: %w", err)
			return
		}

		for _, binding := range []struct {
			fn   any
			lib  uintptr
			name string
		}{
			{&cgEventTapCreate, libCG, "CGEventTapCreate"},
			{&cgEventTapEnable, libCG, "CGEventTapEnable"},
			{&cgEventGetFlags, libCG, "CGEventGetFlags"},
			{&cgEventGetIntegerValueField, libCG, "CGEventGetIntegerValueField"},
			{&cgEventSetIntegerValueField, libCG, "CGEventSetIntegerValueField"},
			{&cgEventSetFlags, libCG, "CGEventSetFlags"},
			{&cgEventSourceCreate, libCG, "CGEventSourceCreate"},
			{&cgEventSourceFlagsState, libCG, "CGEventSourceFlagsState"},
			{&cgEventCreateKeyboardEvent, libCG, "CGEventCreateKeyboardEvent"},
			{&cgEventPost, libCG, "CGEventPost"},
			{&cfMachPortCreateRunLoopSource, libCF, "CFMachPortCreateRunLoopSource"},
			{&cfMachPortInvalidate, libCF, "CFMachPortInvalidate"},
			{&cfRunLoopGetCurrent, libCF, "CFRunLoopGetCurrent"},
			{&cfRunLoopAddSource, libCF, "CFRunLoopAddSource"},
			{&cfRunLoopRemoveSource, libCF, "CFRunLoopRemoveSource"},
			{&cfRunLoopRun, libCF, "CFRunLoopRun"},
			{&cfRunLoopStop, libCF, "CFRunLoopStop"},
			{&cfRunLoopWakeUp, libCF, "CFRunLoopWakeUp"},
			{&cfRetain, libCF, "CFRetain"},
			{&cfRelease, libCF, "CFRelease"},
			{&objcAutoreleasePoolPush, libObjC, "objc_autoreleasePoolPush"},
			{&objcAutoreleasePoolPop, libObjC, "objc_autoreleasePoolPop"},
		} {
			sym, err := purego.Dlsym(binding.lib, binding.name)
			if err != nil {
				darwinNativeErr = fmt.Errorf("resolve %s: %w", binding.name, err)
				return
			}
			purego.RegisterFunc(binding.fn, sym)
		}

		modeSym, err := purego.Dlsym(libCF, "kCFRunLoopCommonModes")
		if err != nil {
			darwinNativeErr = fmt.Errorf("resolve kCFRunLoopCommonModes: %w", err)
			return
		}
		kCFRunLoopCommonModes = **(**uintptr)(unsafe.Pointer(&modeSym))

		selGeneralPasteboard = objc.RegisterName("generalPasteboard")
		selChangeCount = objc.RegisterName("changeCount")
		selSharedWorkspace = objc.RegisterName("sharedWorkspace")
		selFrontmostApplication = objc.RegisterName("frontmostApplication")
		selLocalizedName = objc.RegisterName("localizedName")
		selBundleIdentifier = objc.RegisterName("bundleIdentifier")
		selProcessIdentifier = objc.RegisterName("processIdentifier")
		selUTF8String = objc.RegisterName("UTF8String")
		selRunningAppWithPID = objc.RegisterName("runningApplicationWithProcessIdentifier:")
		selActivateWithOptions = objc.RegisterName("activateWithOptions:")
	})
	return darwinNativeErr
}

func withAutoreleasePool(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objcAutoreleasePoolPush()
	defer objcAutoreleasePoolPop(pool)
	fn()
}

func nsStringToGo(nsStr objc.ID) string {
	if nsStr == 0 {
		return ""
	}
	ptr := objc.Send[unsafe.Pointer](nsStr, selUTF8String)
	if ptr == nil {
		return ""
	}
	var length int
	for *(*byte)(unsafe.Add(ptr, length)) != 0 {
		length++
	}
	return string(unsafe.Slice((*byte)(ptr), length))
}

func getPasteboardChangeCount() int {
	if err := loadDarwinNative(); err != nil {
		return 0
	}
	var count int
	withAutoreleasePool(func() {
		pb := objc.Send[objc.ID](objc.ID(objc.GetClass("NSPasteboard")), selGeneralPasteboard)
		if pb != 0 {
			count = int(objc.Send[int64](pb, selChangeCount))
		}
	})
	return count
}

func waitPasteboardChanged(before int, maxMs int) bool {
	if maxMs <= 0 {
		maxMs = 240
	}
	for elapsed := 0; elapsed < maxMs; elapsed += 10 {
		time.Sleep(10 * time.Millisecond)
		if getPasteboardChangeCount() != before {
			return true
		}
	}
	return false
}

type macFrontApp struct {
	ProcessName string
	BundleID    string
	PID         int
}

func getFrontmostApp() (macFrontApp, error) {
	if err := loadDarwinNative(); err != nil {
		return macFrontApp{}, err
	}
	var parsed macFrontApp
	var found bool
	withAutoreleasePool(func() {
		ws := objc.Send[objc.ID](objc.ID(objc.GetClass("NSWorkspace")), selSharedWorkspace)
		if ws == 0 {
			return
		}
		app := objc.Send[objc.ID](ws, selFrontmostApplication)
		if app == 0 {
			return
		}
		parsed = macFrontApp{
			ProcessName: nsStringToGo(objc.Send[objc.ID](app, selLocalizedName)),
			BundleID:    nsStringToGo(objc.Send[objc.ID](app, selBundleIdentifier)),
			PID:         int(objc.Send[int32](app, selProcessIdentifier)),
		}
		found = true
	})
	if !found {
		return macFrontApp{}, errors.New("no frontmost application")
	}
	return parsed, nil
}

func activateAppByPID(pid int) {
	if pid <= 0 || loadDarwinNative() != nil {
		return
	}
	withAutoreleasePool(func() {
		app := objc.Send[objc.ID](objc.ID(objc.GetClass("NSRunningApplication")), selRunningAppWithPID, int32(pid))
		if app != 0 {
			objc.Send[bool](app, selActivateWithOptions, nsAppActivateOptions)
		}
	})
}

func anyDarwinModifierPressed() bool {
	if loadDarwinNative() != nil {
		return false
	}
	return (cgEventSourceFlagsState(kCGEventSourceStateCombinedSession) & darwinAllModMask) != 0
}

func waitDarwinModifiersUp(maxMs int) {
	for elapsed := 0; elapsed < maxMs && anyDarwinModifierPressed(); elapsed += 15 {
		time.Sleep(15 * time.Millisecond)
	}
}

func sendCmdCombo(virtualKey uint16) bool {
	if loadDarwinNative() != nil {
		return false
	}
	// Use a private event source so lingering physical modifiers never bleed into Cmd+C/A/V/Z.
	src := cgEventSourceCreate(kCGEventSourceStatePrivate)
	if src != 0 {
		defer cfRelease(src)
	}
	down := cgEventCreateKeyboardEvent(src, virtualKey, true)
	up := cgEventCreateKeyboardEvent(src, virtualKey, false)
	if down == 0 || up == 0 {
		if down != 0 {
			cfRelease(down)
		}
		if up != 0 {
			cfRelease(up)
		}
		return false
	}
	defer cfRelease(down)
	defer cfRelease(up)

	cgEventSetFlags(down, kCGEventFlagMaskCommand)
	cgEventSetFlags(up, kCGEventFlagMaskCommand)
	cgEventSetIntegerValueField(down, kCGEventSourceUserData, rewordEventUserData)
	cgEventSetIntegerValueField(up, kCGEventSourceUserData, rewordEventUserData)

	cgEventPost(kCGHIDEventTap, down)
	time.Sleep(10 * time.Millisecond)
	cgEventPost(kCGHIDEventTap, up)
	return true
}

func darwinKeyCodeToDoubleTapKey(keyCode int64) doubletap.Key {
	switch keyCode {
	case kVKControl, kVKRightControl:
		return doubletap.KeyCtrl
	case kVKOption, kVKRightOption:
		return doubletap.KeyAlt
	case kVKShift, kVKRightShift:
		return doubletap.KeyShift
	case kVKCommand, kVKRightCommand:
		return doubletap.KeyMeta
	default:
		return doubletap.KeyOther
	}
}

func darwinModMaskForKey(k doubletap.Key) uint64 {
	switch k {
	case doubletap.KeyCtrl:
		return kCGEventFlagMaskControl
	case doubletap.KeyAlt:
		return kCGEventFlagMaskAlternate
	case doubletap.KeyShift:
		return kCGEventFlagMaskShift
	case doubletap.KeyMeta:
		return kCGEventFlagMaskCommand
	default:
		return 0
	}
}

// darwinKeyEventFromCG translates a macOS CGEventTap callback event into a doubletap.Event.
func darwinKeyEventFromCG(evType uint32, keyCode int64, flags uint64, nowMs int64, injected bool) (doubletap.Event, bool) {
	switch evType {
	case kCGEventKeyDown:
		return doubletap.Event{
			Key:      doubletap.KeyOther,
			Type:     doubletap.EventDown,
			NowMs:    nowMs,
			Injected: injected,
		}, true
	case kCGEventFlagsChanged:
		k := darwinKeyCodeToDoubleTapKey(keyCode)
		mask := darwinModMaskForKey(k)
		if mask == 0 {
			return doubletap.Event{
				Key:      doubletap.KeyOther,
				Type:     doubletap.EventDown,
				NowMs:    nowMs,
				Injected: injected,
			}, true
		}
		modFlags := flags & darwinAllModMask
		otherModsHeld := (modFlags &^ mask) != 0
		if otherModsHeld {
			// Holding another modifier (e.g. Shift+Ctrl) must dirty any tap sequence.
			return doubletap.Event{
				Key:      doubletap.KeyOther,
				Type:     doubletap.EventDown,
				NowMs:    nowMs,
				Injected: injected,
			}, true
		}
		evKind := doubletap.EventUp
		if (modFlags & mask) != 0 {
			evKind = doubletap.EventDown
		}
		return doubletap.Event{
			Key:      k,
			Type:     evKind,
			NowMs:    nowMs,
			Injected: injected,
		}, true
	default:
		return doubletap.Event{}, false
	}
}

// Monotonic time origin for double-tap timing (immune to wall-clock jumps).
var tapBootTime = time.Now()

type tapStartResult struct {
	runLoop uintptr
	port    uintptr
}

// Package-level CGEventTap state (callback allocated once to never leak purego callbacks).
var (
	tapLifecycleMu sync.Mutex
	tapRunLoop     uintptr
	tapDone        chan struct{}
	tapPort        atomic.Uintptr
	tapMode        atomic.Int32 // 0=off, 1=ctrl, 2=alt, 3=shift, 4=meta
	tapTriggerCh   = make(chan uint64, 8)

	tapDetectorMu sync.Mutex
	tapDetector   *doubletap.Detector
	tapGen        uint64

	tapCallbackOnce sync.Once
	tapCallbackPtr  uintptr
)

func initTapCallback() {
	tapCallbackOnce.Do(func() {
		tapCallbackPtr = purego.NewCallback(cgEventTapCallback)
	})
}

func cgEventTapCallback(_ uintptr, evTypeRaw uintptr, event uintptr, _ uintptr) uintptr {
	evType := uint32(evTypeRaw)
	if evType == kCGEventTapDisabledByTimeout || evType == kCGEventTapDisabledByUserInput {
		if p := tapPort.Load(); p != 0 {
			cgEventTapEnable(p, true)
		}
		return event
	}
	if tapMode.Load() == 0 || event == 0 {
		return event
	}

	injected := cgEventGetIntegerValueField(event, kCGEventSourceUserData) == rewordEventUserData
	keyCode := cgEventGetIntegerValueField(event, kCGKeyboardEventKeycode)
	flags := cgEventGetFlags(event)
	nowMs := time.Since(tapBootTime).Milliseconds()

	dtEv, ok := darwinKeyEventFromCG(evType, keyCode, flags, nowMs, injected)
	if !ok {
		return event
	}

	tapDetectorMu.Lock()
	det := tapDetector
	gen := tapGen
	triggered := false
	if det != nil {
		triggered = det.OnKeyEvent(dtEv)
	}
	tapDetectorMu.Unlock()

	if triggered {
		select {
		case tapTriggerCh <- gen:
		default:
		}
	}
	return event
}

// startTapThread installs the CGEventTap on a dedicated locked OS thread running a CFRunLoop.
// Caller must hold tapLifecycleMu.
func startTapThread() error {
	if tapRunLoop != 0 && tapDone != nil && tapPort.Load() != 0 {
		return nil
	}
	if err := loadDarwinNative(); err != nil {
		return err
	}
	initTapCallback()

	ready := make(chan tapStartResult, 1)
	done := make(chan struct{})
	eventMask := (uint64(1) << kCGEventKeyDown) | (uint64(1) << kCGEventFlagsChanged)

	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		port := cgEventTapCreate(kCGSessionEventTap, kCGHeadInsertEventTap, kCGEventTapOptionListenOnly, eventMask, tapCallbackPtr, 0)
		if port == 0 {
			port = cgEventTapCreate(kCGSessionEventTap, kCGHeadInsertEventTap, kCGEventTapOptionDefault, eventMask, tapCallbackPtr, 0)
		}
		if port == 0 {
			ready <- tapStartResult{}
			return
		}

		src := cfMachPortCreateRunLoopSource(0, port, 0)
		if src == 0 {
			cfMachPortInvalidate(port)
			cfRelease(port)
			ready <- tapStartResult{}
			return
		}

		rl := cfRunLoopGetCurrent()
		cfRetain(rl)
		cfRunLoopAddSource(rl, src, kCFRunLoopCommonModes)
		cgEventTapEnable(port, true)
		tapPort.Store(port)
		ready <- tapStartResult{runLoop: rl, port: port}

		cfRunLoopRun()

		cgEventTapEnable(port, false)
		tapPort.CompareAndSwap(port, 0)
		cfRunLoopRemoveSource(rl, src, kCFRunLoopCommonModes)
		cfMachPortInvalidate(port)
		cfRelease(src)
		cfRelease(port)
		cfRelease(rl)
	}()

	select {
	case res := <-ready:
		if res.port == 0 || res.runLoop == 0 {
			<-done
			return fmt.Errorf("无法创建 macOS 键盘监听，请检查辅助功能权限并重启辞达")
		}
		tapRunLoop = res.runLoop
		tapDone = done
		return nil
	case <-time.After(2 * time.Second):
		return fmt.Errorf("启动 macOS 键盘监听超时")
	}
}

// stopTapThread stops the CFRunLoop thread and releases the CGEventTap cleanly.
// Caller must hold tapLifecycleMu.
func stopTapThread() {
	tapMode.Store(0)
	rl := tapRunLoop
	done := tapDone
	tapRunLoop = 0
	tapDone = nil
	if p := tapPort.Load(); p != 0 {
		cgEventTapEnable(p, false)
	}
	if rl == 0 {
		return
	}
	cfRunLoopStop(rl)
	cfRunLoopWakeUp(rl)
	if done != nil {
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
	}
}

type darwinBridge struct {
	mu          sync.Mutex
	onTrigger   func()
	activeGen   uint64
	emitterDone chan struct{}
	disposed    bool
	clip        clipboardRestorer
}

func New() Bridge {
	b := &darwinBridge{
		emitterDone: make(chan struct{}),
	}
	go b.emitterLoop()
	return b
}

func (b *darwinBridge) emitterLoop() {
	for {
		select {
		case <-b.emitterDone:
			return
		case gen := <-tapTriggerCh:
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

func (b *darwinBridge) Warmup() {
	_ = loadDarwinNative()
}

func (b *darwinBridge) Dispose() {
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

	tapLifecycleMu.Lock()
	tapDetectorMu.Lock()
	tapGen++
	tapDetector = nil
	tapDetectorMu.Unlock()
	stopTapThread()
	tapLifecycleMu.Unlock()

	b.clip.flushPending()
}

func (b *darwinBridge) IsAccessibilityGranted() bool {
	st, err := permissionflow.Check(permissionflow.Accessibility)
	return err == nil && st == permissionflow.Granted
}

func (b *darwinBridge) OpenAccessibilitySettings() {
	go func() {
		_, _ = permissionflow.Request(context.Background(), permissionflow.Accessibility)
		_ = permissionflow.OpenSettings(permissionflow.Accessibility)
	}()
}

func (b *darwinBridge) OpenPath(path string) error {
	clean, err := sanitizeOpenPath(path)
	if err != nil {
		return err
	}
	cmd := exec.Command("open", clean)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (b *darwinBridge) SetDoubleTapWatcher(key doubletap.Key, onTrigger func()) error {
	tapLifecycleMu.Lock()
	defer tapLifecycleMu.Unlock()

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

	if mode > 0 && !b.IsAccessibilityGranted() {
		tapDetectorMu.Lock()
		tapGen++
		tapDetector = nil
		tapDetectorMu.Unlock()
		b.mu.Lock()
		b.onTrigger = nil
		b.activeGen = 0
		b.mu.Unlock()
		stopTapThread()
		return fmt.Errorf("双击修饰键需先在系统设置中授权辅助功能权限")
	}

	tapDetectorMu.Lock()
	tapGen++
	gen := tapGen
	if mode == 0 {
		tapDetector = nil
	} else {
		tapDetector = doubletap.NewDetector(key, doubletap.DefaultTiming)
	}
	tapDetectorMu.Unlock()

	b.mu.Lock()
	b.onTrigger = onTrigger
	b.activeGen = gen
	b.mu.Unlock()

	if mode == 0 {
		stopTapThread()
		return nil
	}
	if err := startTapThread(); err != nil {
		tapMode.Store(0)
		return err
	}
	tapMode.Store(mode)
	return nil
}

func (b *darwinBridge) SmartCapture() CaptureResult {
	if !b.IsAccessibilityGranted() {
		return CaptureResult{Reason: ReasonAccessibilityMissing}
	}

	front, err := getFrontmostApp()
	if err != nil {
		return CaptureResult{Reason: ReasonBridgeError}
	}
	if front.PID == os.Getpid() {
		// Never capture or polish Reword's own Settings / HUD windows.
		return CaptureResult{Reason: ReasonSelfWindow}
	}

	prevSnap, hadPending := b.clip.acquireSnapshot()
	initialChangeCount := getPasteboardChangeCount()
	needRestore := hadPending
	defer func() {
		if needRestore || getPasteboardChangeCount() != initialChangeCount {
			RestoreClipboard(prevSnap)
		}
	}()

	cursor := mygo.Screen.CursorScreenPoint()
	disp := mygo.Screen.DisplayNearestPoint(cursor)
	target := &TargetWindow{
		Platform:    "darwin",
		PID:         front.PID,
		BundleID:    front.BundleID,
		ProcessName: front.ProcessName,
		DisplayID:   disp.ID,
		AnchorX:     disp.WorkArea.X + disp.WorkArea.Width/2,
		AnchorY:     disp.WorkArea.Y + disp.WorkArea.Height - 32,
	}

	waitDarwinModifiersUp(150)
	time.Sleep(10 * time.Millisecond)

	beforeCopy := getPasteboardChangeCount()
	if sendCmdCombo(kVKANSIC) && waitPasteboardChanged(beforeCopy, 110) {
		text := mygo.Clipboard.ReadText()
		RestoreClipboard(prevSnap)
		needRestore = false
		if strings.TrimSpace(text) != "" {
			return CaptureResult{Captured: true, Mode: CaptureSelection, Text: text, Target: target}
		}
	}

	if unsafeMacBundles[target.BundleID] {
		return CaptureResult{Target: target, Reason: ReasonUnsafeWindow}
	}

	beforeAll := getPasteboardChangeCount()
	if sendCmdCombo(kVKANSIA) {
		time.Sleep(30 * time.Millisecond)
		if sendCmdCombo(kVKANSIC) && waitPasteboardChanged(beforeAll, 240) {
			text := mygo.Clipboard.ReadText()
			RestoreClipboard(prevSnap)
			needRestore = false
			if strings.TrimSpace(text) != "" {
				return CaptureResult{Captured: true, Mode: CaptureSelectAll, Text: text, Target: target}
			}
		}
	}

	return CaptureResult{Target: target, Reason: ReasonEmpty}
}

func (b *darwinBridge) IsTargetStillForeground(target *TargetWindow) bool {
	if target == nil || target.PID == 0 {
		return false
	}
	front, err := getFrontmostApp()
	return err == nil && front.PID == target.PID
}

func (b *darwinBridge) ReplaceInTarget(target *TargetWindow, text string, opts ReplaceOptions) bool {
	if target == nil || target.PID == 0 {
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
		activateAppByPID(target.PID)
		time.Sleep(80 * time.Millisecond)
	}

	ok := true
	if opts.SelectAllFirst {
		ok = sendCmdCombo(kVKANSIA)
		if ok {
			time.Sleep(40 * time.Millisecond)
		}
	}
	if ok {
		ok = sendCmdCombo(kVKANSIV)
	}
	if !ok {
		if opts.RestoreClipboard {
			RestoreClipboard(prevSnap)
		}
		return false
	}

	if opts.RestoreClipboard {
		b.clip.scheduleRestore(text, prevSnap, clipboardRestoreDelay)
	}
	return true
}

// ApplyWindowAppIcon is a no-op on macOS, where the app bundle's .icns supplies the icon.
func ApplyWindowAppIcon(uintptr) {}
