//go:build windows

package osbridge

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	ole32    = syscall.NewLazyDLL("ole32.dll")
	oleaut32 = syscall.NewLazyDLL("oleaut32.dll")

	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procVariantClear     = oleaut32.NewProc("VariantClear")
)

const (
	coInitMultithreaded = 0x0
	clsctxInprocServer  = 0x1

	vtBool = 11
	vtI4   = 3

	// UI Automation property IDs
	uiaPropControlType             uint32 = 30003
	uiaPropIsValuePatternAvailable uint32 = 30043
	uiaPropValueIsReadOnly         uint32 = 30046
	uiaPropIsTextEditPatternAvail  uint32 = 30133

	// UI Automation ControlType IDs
	uiaCtrlComboBox uint32 = 50003
	uiaCtrlEdit     uint32 = 50004
	uiaCtrlCustom   uint32 = 50025
	uiaCtrlDocument uint32 = 50030
	uiaCtrlWindow   uint32 = 50032
	uiaCtrlPane     uint32 = 50033
)

var (
	clsidCUIAutomation = winGUID{0xFF48DBA4, 0x60EF, 0x4201, [8]byte{0xAA, 0x87, 0x54, 0x10, 0x3E, 0xEF, 0x59, 0x4E}}
	iidIUIAutomation   = winGUID{0x30CBE57D, 0xD9D0, 0x452A, [8]byte{0xAB, 0x13, 0x7A, 0xC5, 0xAC, 0x48, 0x25, 0xEE}}
)

// winVariant matches the 24-byte VARIANT structure on 64-bit Windows.
type winVariant struct {
	VT        uint16
	Reserved1 uint16
	Reserved2 uint16
	Reserved3 uint16
	Val       uint64
	Val2      uint64
}

type uiaFocusInfo struct {
	ok               bool
	controlType      uint32
	hasValuePattern  bool
	valueIsReadOnly  bool
	hasTextEditPat   bool
}

type uiaQueryJob struct {
	reply chan uiaFocusInfo
}

var (
	uiaWorkerOnce sync.Once
	uiaJobs       chan uiaQueryJob
)

func ensureUIAWorker() chan uiaQueryJob {
	uiaWorkerOnce.Do(func() {
		uiaJobs = make(chan uiaQueryJob, 4)
		go runUIAWorker(uiaJobs)
	})
	return uiaJobs
}

func runUIAWorker(jobs <-chan uiaQueryJob) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coInitMultithreaded)
	if int32(hr) < 0 && uint32(hr) != 0x80010106 {
		for job := range jobs {
			job.reply <- uiaFocusInfo{}
		}
		return
	}

	var uia uintptr
	ensureUIA := func() uintptr {
		if uia != 0 {
			return uia
		}
		hr, _, _ := procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidCUIAutomation)),
			0,
			clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIUIAutomation)),
			uintptr(unsafe.Pointer(&uia)),
		)
		if int32(hr) < 0 {
			uia = 0
		}
		return uia
	}

	for job := range jobs {
		inst := ensureUIA()
		if inst == 0 {
			job.reply <- uiaFocusInfo{}
			continue
		}
		job.reply <- queryUIAFocusedElement(inst)
	}
}

func queryUIAFocusedElement(uia uintptr) uiaFocusInfo {
	var elem uintptr
	// IUIAutomation::GetFocusedElement is vtable index 8.
	hr, _, _ := syscall.SyscallN(comVtbl(uia, 8), uia, uintptr(unsafe.Pointer(&elem)))
	if int32(hr) < 0 || elem == 0 {
		return uiaFocusInfo{}
	}
	defer comRelease(elem)

	ctrlType, ok := uiaGetUint32Prop(elem, uiaPropControlType)
	if !ok {
		return uiaFocusInfo{}
	}
	hasVal, _ := uiaGetBoolProp(elem, uiaPropIsValuePatternAvailable)
	readOnly, _ := uiaGetBoolProp(elem, uiaPropValueIsReadOnly)
	hasTextEdit, _ := uiaGetBoolProp(elem, uiaPropIsTextEditPatternAvail)

	return uiaFocusInfo{
		ok:              true,
		controlType:     ctrlType,
		hasValuePattern: hasVal,
		valueIsReadOnly: readOnly,
		hasTextEditPat:  hasTextEdit,
	}
}

func uiaGetUint32Prop(elem uintptr, propID uint32) (uint32, bool) {
	var v winVariant
	// IUIAutomationElement::GetCurrentPropertyValue is vtable index 10.
	hr, _, _ := syscall.SyscallN(comVtbl(elem, 10), elem, uintptr(propID), uintptr(unsafe.Pointer(&v)))
	if int32(hr) < 0 {
		return 0, false
	}
	defer procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.VT == vtI4 {
		return uint32(v.Val), true
	}
	return 0, false
}

func uiaGetBoolProp(elem uintptr, propID uint32) (bool, bool) {
	var v winVariant
	hr, _, _ := syscall.SyscallN(comVtbl(elem, 10), elem, uintptr(propID), uintptr(unsafe.Pointer(&v)))
	if int32(hr) < 0 {
		return false, false
	}
	defer procVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.VT == vtBool {
		// COM VARIANT_BOOL: VARIANT_TRUE == -1 (0xFFFF), VARIANT_FALSE == 0.
		return int16(v.Val) != 0, true
	}
	return false, false
}

func queryFocusedUIAWithTimeout(timeout time.Duration) uiaFocusInfo {
	reply := make(chan uiaFocusInfo, 1)
	select {
	case ensureUIAWorker() <- uiaQueryJob{reply: reply}:
	default:
		return uiaFocusInfo{}
	}
	select {
	case info := <-reply:
		return info
	case <-time.After(timeout):
		return uiaFocusInfo{}
	}
}

var alwaysNonEditableClasses = map[string]bool{
	"Progman":                true,
	"WorkerW":                true,
	"Shell_TrayWnd":          true,
	"Shell_SecondaryTrayWnd": true,
}

var knownCustomDrawnEditableProcesses = map[string]bool{
	"windowsterminal": true,
	"wt":              true,
	"powershell":      true,
	"pwsh":            true,
	"cmd":             true,
	"alacritty":       true,
	"wezterm-gui":     true,
	"mintty":          true,
}

func isEditableFocusClass(cls string) bool {
	lower := strings.ToLower(strings.TrimSpace(cls))
	if lower == "" {
		return false
	}
	return lower == "edit" ||
		strings.Contains(lower, "richedit") ||
		strings.Contains(lower, "scintilla") ||
		lower == "consolewindowclass" ||
		lower == "cascadia_hosting_window_class"
}

// classifyUIAFocus decides whether a UIA focused element accepts text input.
func classifyUIAFocus(info uiaFocusInfo, procName string) bool {
	if !info.ok {
		return false
	}
	switch info.controlType {
	case uiaCtrlEdit:
		return !(info.hasValuePattern && info.valueIsReadOnly)
	case uiaCtrlComboBox:
		return info.hasValuePattern && !info.valueIsReadOnly
	case uiaCtrlDocument:
		if info.hasTextEditPat {
			return true
		}
		if info.hasValuePattern {
			return !info.valueIsReadOnly
		}
		// Document without ValuePattern or TextEditPattern (e.g. read-only browser page / PDF) is non-editable.
		return false
	case uiaCtrlPane, uiaCtrlWindow, uiaCtrlCustom:
		if info.hasTextEditPat || (info.hasValuePattern && !info.valueIsReadOnly) {
			return true
		}
		return knownCustomDrawnEditableProcesses[strings.ToLower(strings.TrimSpace(procName))]
	default:
		// Buttons, ListItems, Images, Links, Tabs, Menus, Static Text, Trees, etc. are never text inputs.
		return false
	}
}

// IsEditableFocus reports whether target currently has keyboard focus inside an
// editable text input box so voice input can decide between in-place paste and clipboard-only delivery.
func (b *win32Bridge) IsEditableFocus(target *TargetWindow) bool {
	if target == nil || target.HWND == 0 {
		return false
	}
	if target.PID == os.Getpid() {
		return false
	}
	if alwaysNonEditableClasses[target.WindowClass] {
		return false
	}

	// Fast path 1: Win32 GUI thread caret or native Edit/RichEdit/Console focus class.
	var pid uint32
	tid, _, _ := procGetWindowThreadProcessId.Call(target.HWND, uintptr(unsafe.Pointer(&pid)))
	if tid != 0 {
		var gti guiThreadInfo
		gti.CbSize = uint32(unsafe.Sizeof(gti))
		if r, _, _ := procGetGUIThreadInfo.Call(tid, uintptr(unsafe.Pointer(&gti))); r != 0 {
			if gti.HwndCaret != 0 && (gti.RcCaret.Right > gti.RcCaret.Left || gti.RcCaret.Bottom > gti.RcCaret.Top) {
				return true
			}
			if gti.HwndFocus != 0 && isEditableFocusClass(getClassName(gti.HwndFocus)) {
				return true
			}
		}
	}

	// Path 2: Native COM UI Automation focused element check (handles Chromium/Edge/Electron/WeChat/WPS/WinUI).
	info := queryFocusedUIAWithTimeout(120 * time.Millisecond)
	if info.ok {
		return classifyUIAFocus(info, target.ProcessName)
	}

	// Fallback if UIA failed/timed out: reject Shell/Explorer, keep known terminal/chat apps usable.
	if unsafeSelectAllProcesses[strings.ToLower(target.ProcessName)] || unsafeSelectAllClasses[target.WindowClass] {
		return false
	}
	return knownCustomDrawnEditableProcesses[strings.ToLower(target.ProcessName)]
}
