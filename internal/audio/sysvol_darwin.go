//go:build darwin

package audio

import (
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	coreAudioPath = "/System/Library/Frameworks/CoreAudio.framework/CoreAudio"

	kAudioObjectSystemObject             = 1
	kAudioHardwarePropertyDefaultOutput  = 0x644F7574 // 'dOut'
	kAudioObjectPropertyScopeGlobal      = 0x676C6F62 // 'glob'
	kAudioObjectPropertyScopeOutput      = 0x6F757470 // 'outp'
	kAudioObjectPropertyElementMain      = 0
	kAudioDevicePropertyVirtualMainVol   = 0x766D7663 // 'vmvc'
	kAudioDevicePropertyMute             = 0x6D757465 // 'mute'
)

type audioObjectPropertyAddress struct {
	Selector uint32
	Scope    uint32
	Element  uint32
}

var (
	macVolOnce sync.Once
	macVolErr  error

	audioObjectGetPropertyData func(
		objectID uint32,
		address *audioObjectPropertyAddress,
		qualifierDataSize uint32,
		qualifierData uintptr,
		ioDataSize *uint32,
		outData uintptr,
	) int32
)

func loadMacCoreAudioVol() error {
	macVolOnce.Do(func() {
		lib, err := purego.Dlopen(coreAudioPath, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			macVolErr = err
			return
		}
		sym, err := purego.Dlsym(lib, "AudioObjectGetPropertyData")
		if err != nil {
			macVolErr = err
			return
		}
		purego.RegisterFunc(&audioObjectGetPropertyData, sym)
	})
	return macVolErr
}

func systemOutputVolume() (float64, bool, bool) {
	if loadMacCoreAudioVol() != nil {
		return 1.0, false, false
	}

	var devID uint32
	size := uint32(unsafe.Sizeof(devID))
	addr := audioObjectPropertyAddress{
		Selector: kAudioHardwarePropertyDefaultOutput,
		Scope:    kAudioObjectPropertyScopeGlobal,
		Element:  kAudioObjectPropertyElementMain,
	}
	if audioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, 0, &size, uintptr(unsafe.Pointer(&devID))) != 0 || devID == 0 {
		return 1.0, false, false
	}

	var vol float32
	volSize := uint32(unsafe.Sizeof(vol))
	volAddr := audioObjectPropertyAddress{
		Selector: kAudioDevicePropertyVirtualMainVol,
		Scope:    kAudioObjectPropertyScopeOutput,
		Element:  kAudioObjectPropertyElementMain,
	}
	if audioObjectGetPropertyData(devID, &volAddr, 0, 0, &volSize, uintptr(unsafe.Pointer(&vol))) != 0 {
		return 1.0, false, false
	}

	var mute uint32
	muteSize := uint32(unsafe.Sizeof(mute))
	muteAddr := audioObjectPropertyAddress{
		Selector: kAudioDevicePropertyMute,
		Scope:    kAudioObjectPropertyScopeOutput,
		Element:  kAudioObjectPropertyElementMain,
	}
	_ = audioObjectGetPropertyData(devID, &muteAddr, 0, 0, &muteSize, uintptr(unsafe.Pointer(&mute)))

	return float64(vol), mute != 0, true
}

func SetDuckStateDir(string) {}
func DuckOtherApps()         {}
func UnduckOtherApps()       {}
func RecoverDuckedApps()     {}
