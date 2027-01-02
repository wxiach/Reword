//go:build darwin

package osbridge

import (
	"os"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	applicationServicesPath = "/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices"
	kCFStringEncodingUTF8   = 0x08000100
)

var (
	macAXOnce sync.Once
	macAXErr  error

	axCreateSystemWide      func() uintptr
	axCopyAttributeValue    func(element, attr uintptr, out *uintptr) int32
	cfStringCreateWithCStr  func(alloc uintptr, cstr *byte, encoding uint32) uintptr
	cfStringGetCString      func(str uintptr, buf *byte, bufSize int64, encoding uint32) bool
	cfGetTypeID             func(cf uintptr) uintptr
	cfStringGetTypeID       func() uintptr
	cfBooleanGetTypeID      func() uintptr
	cfBooleanGetValue       func(b uintptr) bool

	axAttrFocusedUIElement uintptr
	axAttrRole             uintptr
	axAttrEditable         uintptr
)

func makeCFString(s string) uintptr {
	b := append([]byte(s), 0)
	return cfStringCreateWithCStr(0, &b[0], kCFStringEncodingUTF8)
}

func cfStringToGo(cf uintptr) string {
	if cf == 0 || cfGetTypeID(cf) != cfStringGetTypeID() {
		return ""
	}
	var buf [256]byte
	if !cfStringGetCString(cf, &buf[0], int64(len(buf)), kCFStringEncodingUTF8) {
		return ""
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return string(buf[:n])
}

func loadMacAX() error {
	macAXOnce.Do(func() {
		if err := loadDarwinNative(); err != nil {
			macAXErr = err
			return
		}
		libAS, err := purego.Dlopen(applicationServicesPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			macAXErr = err
			return
		}
		libCF, err := purego.Dlopen(coreFoundationPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			macAXErr = err
			return
		}
		for _, b := range []struct {
			fn   any
			lib  uintptr
			name string
		}{
			{&axCreateSystemWide, libAS, "AXUIElementCreateSystemWide"},
			{&axCopyAttributeValue, libAS, "AXUIElementCopyAttributeValue"},
			{&cfStringCreateWithCStr, libCF, "CFStringCreateWithCString"},
			{&cfStringGetCString, libCF, "CFStringGetCString"},
			{&cfGetTypeID, libCF, "CFGetTypeID"},
			{&cfStringGetTypeID, libCF, "CFStringGetTypeID"},
			{&cfBooleanGetTypeID, libCF, "CFBooleanGetTypeID"},
			{&cfBooleanGetValue, libCF, "CFBooleanGetValue"},
		} {
			sym, err := purego.Dlsym(b.lib, b.name)
			if err != nil {
				macAXErr = err
				return
			}
			purego.RegisterFunc(b.fn, sym)
		}

		axAttrFocusedUIElement = makeCFString("AXFocusedUIElement")
		axAttrRole = makeCFString("AXRole")
		axAttrEditable = makeCFString("AXEditable")
	})
	return macAXErr
}

// IsEditableFocus queries macOS Accessibility for the focused element role to distinguish
// active text inputs from non-editable windows (Finder, PDFs, read-only web pages).
func (b *darwinBridge) IsEditableFocus(target *TargetWindow) bool {
	if target == nil || target.PID == 0 || target.PID == os.Getpid() {
		return false
	}
	if unsafeMacBundles[target.BundleID] {
		return false
	}
	if !b.IsAccessibilityGranted() || loadMacAX() != nil {
		return false
	}

	sysWide := axCreateSystemWide()
	if sysWide == 0 {
		return false
	}
	defer cfRelease(sysWide)

	var focused uintptr
	if axCopyAttributeValue(sysWide, axAttrFocusedUIElement, &focused) != 0 || focused == 0 {
		return false
	}
	defer cfRelease(focused)

	var roleCF uintptr
	if axCopyAttributeValue(focused, axAttrRole, &roleCF) == 0 && roleCF != 0 {
		role := cfStringToGo(roleCF)
		cfRelease(roleCF)
		switch role {
		case "AXTextField", "AXTextArea", "AXSearchField", "AXComboBox":
			return true
		case "AXWebArea", "AXGroup":
			var editCF uintptr
			if axCopyAttributeValue(focused, axAttrEditable, &editCF) == 0 && editCF != 0 {
				isEdit := cfGetTypeID(editCF) == cfBooleanGetTypeID() && cfBooleanGetValue(editCF)
				cfRelease(editCF)
				return isEdit
			}
			return false
		default:
			return false
		}
	}
	return false
}
