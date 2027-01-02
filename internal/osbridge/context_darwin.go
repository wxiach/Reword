//go:build darwin

package osbridge

import (
	"context"
	"math"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	visionFrameworkPath = "/System/Library/Frameworks/Vision.framework/Vision"

	kCGWindowListOptionOnScreenOnly         uint32 = 1 << 0
	kCGWindowListOptionIncludingWindow      uint32 = 1 << 3
	kCGWindowListExcludeDesktopElements     uint32 = 1 << 4
	kCGWindowImageBoundsIgnoreFraming       uint32 = 1 << 0
	kCGWindowImageNominalResolution         uint32 = 1 << 4
	vnRequestTextRecognitionLevelAccurate   int64  = 0
	vnRequestTextRecognitionLevelFast       int64  = 1
)

type cgPoint struct {
	X float64
	Y float64
}

type cgSize struct {
	Width  float64
	Height float64
}

type cgRect struct {
	Origin cgPoint
	Size   cgSize
}

var (
	darwinContextOnce sync.Once
	darwinContextErr  error

	cgPreflightScreenCaptureAccess func() bool
	cgRequestScreenCaptureAccess   func() bool
	cgWindowListCopyWindowInfo     func(option uint32, relativeToWindow uint32) uintptr
	cgWindowListCreateImage        func(screenBounds cgRect, listOption uint32, windowID uint32, imageOption uint32) uintptr

	selCount                    objc.SEL
	selObjectAtIndex            objc.SEL
	selObjectForKey             objc.SEL
	selIntValue                 objc.SEL
	selDoubleValue              objc.SEL
	selAlloc                    objc.SEL
	selInit                     objc.SEL
	selRelease                  objc.SEL
	selInitWithCGImageOptions   objc.SEL
	selPerformRequestsError     objc.SEL
	selSetRecognitionLevel      objc.SEL
	selSetUsesLangCorrection    objc.SEL
	selSetRecognitionLanguages  objc.SEL
	selArrayWithObjectsCount    objc.SEL
	selStringWithUTF8String     objc.SEL
	selResults                  objc.SEL
	selTopCandidates            objc.SEL
	selFirstObject              objc.SEL
	selString                   objc.SEL
	selBoundingBox              objc.SEL
	selDictionary               objc.SEL
)

func loadDarwinContextNative() error {
	darwinContextOnce.Do(func() {
		if err := loadDarwinNative(); err != nil {
			darwinContextErr = err
			return
		}
		cg, err := purego.Dlopen(coreGraphicsPath, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			darwinContextErr = err
			return
		}
		if _, err := purego.Dlopen(visionFrameworkPath, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			darwinContextErr = err
			return
		}

		purego.RegisterLibFunc(&cgPreflightScreenCaptureAccess, cg, "CGPreflightScreenCaptureAccess")
		purego.RegisterLibFunc(&cgRequestScreenCaptureAccess, cg, "CGRequestScreenCaptureAccess")
		purego.RegisterLibFunc(&cgWindowListCopyWindowInfo, cg, "CGWindowListCopyWindowInfo")
		purego.RegisterLibFunc(&cgWindowListCreateImage, cg, "CGWindowListCreateImage")

		selCount = objc.RegisterName("count")
		selObjectAtIndex = objc.RegisterName("objectAtIndex:")
		selObjectForKey = objc.RegisterName("objectForKey:")
		selIntValue = objc.RegisterName("intValue")
		selDoubleValue = objc.RegisterName("doubleValue")
		selAlloc = objc.RegisterName("alloc")
		selInit = objc.RegisterName("init")
		selRelease = objc.RegisterName("release")
		selInitWithCGImageOptions = objc.RegisterName("initWithCGImage:options:")
		selPerformRequestsError = objc.RegisterName("performRequests:error:")
		selSetRecognitionLevel = objc.RegisterName("setRecognitionLevel:")
		selSetUsesLangCorrection = objc.RegisterName("setUsesLanguageCorrection:")
		selSetRecognitionLanguages = objc.RegisterName("setRecognitionLanguages:")
		selArrayWithObjectsCount = objc.RegisterName("arrayWithObjects:count:")
		selStringWithUTF8String = objc.RegisterName("stringWithUTF8String:")
		selResults = objc.RegisterName("results")
		selTopCandidates = objc.RegisterName("topCandidates:")
		selFirstObject = objc.RegisterName("firstObject")
		selString = objc.RegisterName("string")
		selBoundingBox = objc.RegisterName("boundingBox")
		selDictionary = objc.RegisterName("dictionary")
	})
	return darwinContextErr
}

func makeNSString(s string) objc.ID {
	b := append([]byte(s), 0)
	return objc.Send[objc.ID](objc.ID(objc.GetClass("NSString")), selStringWithUTF8String, &b[0])
}

func dictObject(dict objc.ID, key string) objc.ID {
	if dict == 0 {
		return 0
	}
	return objc.Send[objc.ID](dict, selObjectForKey, makeNSString(key))
}

func (b *darwinBridge) IsScreenCaptureGranted() bool {
	if loadDarwinContextNative() != nil || cgPreflightScreenCaptureAccess == nil {
		return false
	}
	return cgPreflightScreenCaptureAccess()
}

func (b *darwinBridge) OpenScreenCaptureSettings() {
	if loadDarwinContextNative() == nil && cgRequestScreenCaptureAccess != nil {
		_ = cgRequestScreenCaptureAccess()
	}
	_ = exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture").Start()
}

type darwinWindowMeta struct {
	windowID uint32
	title    string
	bounds   cgRect
}

func findFrontmostWindowForPID(pid int) (darwinWindowMeta, bool) {
	if pid <= 0 || loadDarwinContextNative() != nil {
		return darwinWindowMeta{}, false
	}
	listRef := cgWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly|kCGWindowListExcludeDesktopElements, 0)
	if listRef == 0 {
		return darwinWindowMeta{}, false
	}
	defer cfRelease(listRef)

	var found darwinWindowMeta
	var ok bool
	withAutoreleasePool(func() {
		arr := objc.ID(listRef)
		n := objc.Send[uint64](arr, selCount)
		for i := uint64(0); i < n; i++ {
			dict := objc.Send[objc.ID](arr, selObjectAtIndex, i)
			if dict == 0 {
				continue
			}
			ownerPIDObj := dictObject(dict, "kCGWindowOwnerPID")
			if ownerPIDObj == 0 || int(objc.Send[int32](ownerPIDObj, selIntValue)) != pid {
				continue
			}
			layerObj := dictObject(dict, "kCGWindowLayer")
			if layerObj != 0 && objc.Send[int32](layerObj, selIntValue) != 0 {
				continue
			}
			boundsDict := dictObject(dict, "kCGWindowBounds")
			if boundsDict == 0 {
				continue
			}
			wObj := dictObject(boundsDict, "Width")
			hObj := dictObject(boundsDict, "Height")
			if wObj == 0 || hObj == 0 {
				continue
			}
			w := objc.Send[float64](wObj, selDoubleValue)
			h := objc.Send[float64](hObj, selDoubleValue)
			if w < 160 || h < 140 {
				continue
			}
			var x, y float64
			if xObj := dictObject(boundsDict, "X"); xObj != 0 {
				x = objc.Send[float64](xObj, selDoubleValue)
			}
			if yObj := dictObject(boundsDict, "Y"); yObj != 0 {
				y = objc.Send[float64](yObj, selDoubleValue)
			}
			numObj := dictObject(dict, "kCGWindowNumber")
			if numObj == 0 {
				continue
			}
			winNum := uint32(objc.Send[int32](numObj, selIntValue))
			title := ""
			if nameObj := dictObject(dict, "kCGWindowName"); nameObj != 0 {
				title = nsStringToGo(nameObj)
			}
			found = darwinWindowMeta{
				windowID: winNum,
				title:    title,
				bounds:   cgRect{Origin: cgPoint{X: x, Y: y}, Size: cgSize{Width: w, Height: h}},
			}
			ok = true
			return
		}
	})
	return found, ok
}

func recognizeCGImageWithVision(cgImage uintptr) []OCRLine {
	if cgImage == 0 || loadDarwinContextNative() != nil {
		return nil
	}
	var out []OCRLine
	withAutoreleasePool(func() {
		reqClass := objc.ID(objc.GetClass("VNRecognizeTextRequest"))
		handlerClass := objc.ID(objc.GetClass("VNImageRequestHandler"))
		if reqClass == 0 || handlerClass == 0 {
			return
		}

		req := objc.Send[objc.ID](objc.Send[objc.ID](reqClass, selAlloc), selInit)
		if req == 0 {
			return
		}
		defer func() { objc.Send[uintptr](req, selRelease) }()

		objc.Send[uintptr](req, selSetRecognitionLevel, vnRequestTextRecognitionLevelAccurate)
		objc.Send[uintptr](req, selSetUsesLangCorrection, true)

		langs := [2]objc.ID{makeNSString("zh-Hans"), makeNSString("en-US")}
		langArr := objc.Send[objc.ID](objc.ID(objc.GetClass("NSArray")), selArrayWithObjectsCount, unsafe.Pointer(&langs[0]), uint64(len(langs)))
		if langArr != 0 {
			objc.Send[uintptr](req, selSetRecognitionLanguages, langArr)
		}

		emptyOpts := objc.Send[objc.ID](objc.ID(objc.GetClass("NSDictionary")), selDictionary)
		handler := objc.Send[objc.ID](objc.Send[objc.ID](handlerClass, selAlloc), selInitWithCGImageOptions, cgImage, emptyOpts)
		if handler == 0 {
			return
		}
		defer func() { objc.Send[uintptr](handler, selRelease) }()

		reqs := [1]objc.ID{req}
		reqArr := objc.Send[objc.ID](objc.ID(objc.GetClass("NSArray")), selArrayWithObjectsCount, unsafe.Pointer(&reqs[0]), uint64(1))
		var errObj objc.ID
		ok := objc.Send[bool](handler, selPerformRequestsError, reqArr, unsafe.Pointer(&errObj))
		if !ok {
			return
		}

		results := objc.Send[objc.ID](req, selResults)
		if results == 0 {
			return
		}
		n := objc.Send[uint64](results, selCount)
		out = make([]OCRLine, 0, n)
		for i := uint64(0); i < n; i++ {
			obs := objc.Send[objc.ID](results, selObjectAtIndex, i)
			if obs == 0 {
				continue
			}
			cands := objc.Send[objc.ID](obs, selTopCandidates, uint64(1))
			if cands == 0 {
				continue
			}
			first := objc.Send[objc.ID](cands, selFirstObject)
			if first == 0 {
				continue
			}
			txt := strings.TrimSpace(nsStringToGo(objc.Send[objc.ID](first, selString)))
			if txt == "" {
				continue
			}
			box := objc.Send[cgRect](obs, selBoundingBox)
			// Vision boundingBox uses bottom-left normalized coordinates (0..1).
			top := 1.0 - (box.Origin.Y + box.Size.Height)
			if top < 0 {
				top = 0
			}
			out = append(out, OCRLine{
				Text:   txt,
				Left:   box.Origin.X,
				Top:    top,
				Width:  box.Size.Width,
				Height: box.Size.Height,
			})
		}
	})
	return out
}

func (b *darwinBridge) CaptureWindowContext(ctx context.Context, target *TargetWindow, draft string) string {
	if target == nil || target.PID <= 0 || IsSensitiveContextTarget(target) {
		return ""
	}
	if !b.IsScreenCaptureGranted() {
		return ""
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), time.Duration(DefaultContextTimeout)*time.Millisecond)
		defer cancel()
	}

	done := make(chan string, 1)
	go func() {
		meta, ok := findFrontmostWindowForPID(target.PID)
		if !ok {
			done <- ""
			return
		}
		if meta.title != "" {
			check := *target
			check.WindowTitle = meta.title
			if IsSensitiveContextTarget(&check) {
				done <- ""
				return
			}
		}

		profile := DetectContextCropProfile(target)
		winW := int(math.Round(meta.bounds.Size.Width))
		winH := int(math.Round(meta.bounds.Size.Height))
		crop := ComputeContextCropForProfile(winW, winH, profile, 0)
		if crop.W <= 0 || crop.H <= 0 {
			done <- ""
			return
		}

		captureRect := cgRect{
			Origin: cgPoint{
				X: meta.bounds.Origin.X + float64(crop.X),
				Y: meta.bounds.Origin.Y + float64(crop.Y),
			},
			Size: cgSize{
				Width:  float64(crop.W),
				Height: float64(crop.H),
			},
		}
		cgImg := cgWindowListCreateImage(
			captureRect,
			kCGWindowListOptionIncludingWindow,
			meta.windowID,
			kCGWindowImageBoundsIgnoreFraming|kCGWindowImageNominalResolution,
		)
		if cgImg == 0 {
			done <- ""
			return
		}
		defer cfRelease(cgImg)

		lines := recognizeCGImageWithVision(cgImg)
		done <- FormatOCRContext(lines, profile == CropProfileIM, draft, DefaultContextMaxRunes)
	}()

	select {
	case res := <-done:
		return res
	case <-ctx.Done():
		return ""
	}
}
