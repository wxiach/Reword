//go:build windows

package osbridge

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	gdi32   = syscall.NewLazyDLL("gdi32.dll")
	combase = syscall.NewLazyDLL("combase.dll")

	procGetDC               = user32.NewProc("GetDC")
	procReleaseDC           = user32.NewProc("ReleaseDC")
	procGetGUIThreadInfo    = user32.NewProc("GetGUIThreadInfo")
	procClientToScreen      = user32.NewProc("ClientToScreen")
	procCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC            = gdi32.NewProc("DeleteDC")
	procCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	procSelectObject        = gdi32.NewProc("SelectObject")
	procDeleteObject        = gdi32.NewProc("DeleteObject")
	procBitBlt              = gdi32.NewProc("BitBlt")
	procStretchBlt          = gdi32.NewProc("StretchBlt")
	procSetStretchBltMode   = gdi32.NewProc("SetStretchBltMode")
	procSetBrushOrgEx       = gdi32.NewProc("SetBrushOrgEx")

	procRoInitialize              = combase.NewProc("RoInitialize")
	procRoGetActivationFactory    = combase.NewProc("RoGetActivationFactory")
	procWindowsCreateString       = combase.NewProc("WindowsCreateString")
	procWindowsDeleteString       = combase.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuffer = combase.NewProc("WindowsGetStringRawBuffer")
)

const (
	roInitMultithreaded = 1

	dibRGBColors      = 0
	biRGB             = 0
	srccopy           = 0x00CC0020
	captureBlt        = 0x40000000
	stretchHalftone   = 4
	bitmapPixelBGRA8  = 87
	bitmapAlphaIgnore = 2
	asyncStarted      = 0
	asyncCompleted    = 1
)

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	iidIBufferFactory = winGUID{0x71AF914D, 0xC10F, 0x484B, [8]byte{0xBC, 0x50, 0x14, 0xBC, 0x62, 0x3B, 0x3A, 0x27}}
	iidIBufferByteAcc = winGUID{0x905A0FEF, 0xBC53, 0x11DF, [8]byte{0x8C, 0x49, 0x00, 0x1E, 0x4F, 0xC6, 0x86, 0xDA}}
	iidSoftBmpStatics   = winGUID{0xDF0385DB, 0x672F, 0x4A9D, [8]byte{0x80, 0x6E, 0xC2, 0x44, 0x2F, 0x34, 0x3E, 0x86}}
	iidOcrStatics       = winGUID{0x5BFFA85A, 0x3384, 0x3540, [8]byte{0x99, 0x40, 0x69, 0x91, 0x20, 0xD4, 0x28, 0xA8}}
	iidILanguageFactory = winGUID{0x9B0252AC, 0x0C27, 0x44F8, [8]byte{0xB7, 0x92, 0x97, 0x93, 0xFB, 0x66, 0xC6, 0x3E}}
	iidIAsyncInfo       = winGUID{0x00000036, 0x0000, 0x0000, [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIClosable      = winGUID{0x30D5A829, 0x7FA4, 0x4026, [8]byte{0x83, 0xBB, 0xD7, 0x5B, 0xAE, 0x4E, 0xA9, 0x9E}}
)

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

type guiThreadInfo struct {
	CbSize        uint32
	Flags         uint32
	HwndActive    uintptr
	HwndFocus     uintptr
	HwndCapture   uintptr
	HwndMenuOwner uintptr
	HwndMoveSize  uintptr
	HwndCaret     uintptr
	RcCaret       winRect
}

type winrtRect struct {
	X      float32
	Y      float32
	Width  float32
	Height float32
}

type ocrJob struct {
	pixels []byte
	width  int
	height int
	ctx    context.Context
	reply  chan ocrJobResult
}

type ocrJobResult struct {
	lines []OCRLine
	lang  string
	err   error
}

var (
	winOCRWorkerOnce sync.Once
	winOCRJobs       chan ocrJob
)

func ensureWinOCRWorker() chan ocrJob {
	winOCRWorkerOnce.Do(func() {
		winOCRJobs = make(chan ocrJob, 2)
		go runWinOCRWorker(winOCRJobs)
	})
	return winOCRJobs
}

func runWinOCRWorker(jobs <-chan ocrJob) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// S_OK (0), S_FALSE (1), or RPC_E_CHANGED_MODE (0x80010106) are all usable.
	hr, _, _ := procRoInitialize.Call(roInitMultithreaded)
	if int32(hr) < 0 && uint32(hr) != 0x80010106 {
		for job := range jobs {
			job.reply <- ocrJobResult{err: errors.New("RoInitialize failed")}
		}
		return
	}

	var engine uintptr
	var engineLang string
	var bufFactory uintptr
	var bmpStatics uintptr

	initEngines := func() error {
		if bufFactory == 0 {
			f, err := roGetActivationFactory("Windows.Storage.Streams.Buffer", &iidIBufferFactory)
			if err != nil {
				return err
			}
			bufFactory = f
		}
		if bmpStatics == 0 {
			f, err := roGetActivationFactory("Windows.Graphics.Imaging.SoftwareBitmap", &iidSoftBmpStatics)
			if err != nil {
				return err
			}
			bmpStatics = f
		}
		if engine == 0 {
			statics, err := roGetActivationFactory("Windows.Media.Ocr.OcrEngine", &iidOcrStatics)
			if err != nil {
				return err
			}
			defer comRelease(statics)
			eng := createPreferredChineseOCREngine(statics)
			if eng == 0 {
				// Fallback when no Simplified Chinese OCR pack is installed on the machine.
				// IOcrEngineStatics::TryCreateFromUserProfileLanguages is vtable slot 10.
				hr, _, _ := syscall.SyscallN(comVtbl(statics, 10), statics, uintptr(unsafe.Pointer(&eng)))
				if int32(hr) < 0 || eng == 0 {
					return errors.New("OcrEngine unavailable")
				}
			}
			engine = eng
			engineLang = ocrEngineLanguageTag(engine)
		}
		return nil
	}

	for job := range jobs {
		if job.ctx.Err() != nil {
			job.reply <- ocrJobResult{err: job.ctx.Err()}
			continue
		}
		if err := initEngines(); err != nil {
			job.reply <- ocrJobResult{err: err}
			continue
		}
		// Warmup job sends nil pixels to initialize WinRT COM factories eagerly at app launch.
		if len(job.pixels) == 0 {
			job.reply <- ocrJobResult{lang: engineLang}
			continue
		}
		lines, err := recognizeBGRAWithEngine(job.ctx, bufFactory, bmpStatics, engine, job.pixels, job.width, job.height)
		job.reply <- ocrJobResult{lines: lines, lang: engineLang, err: err}
	}
}

func createPreferredChineseOCREngine(ocrStatics uintptr) uintptr {
	langFactory, err := roGetActivationFactory("Windows.Globalization.Language", &iidILanguageFactory)
	if err != nil || langFactory == 0 {
		return 0
	}
	defer comRelease(langFactory)

	for _, tag := range []string{"zh-Hans-CN", "zh-Hans", "zh-CN"} {
		tagHS, err := createHString(tag)
		if err != nil || tagHS == 0 {
			continue
		}
		var langObj uintptr
		// ILanguageFactory::CreateLanguage is vtable slot 6.
		hr, _, _ := syscall.SyscallN(comVtbl(langFactory, 6), langFactory, tagHS, uintptr(unsafe.Pointer(&langObj)))
		deleteHString(tagHS)
		if int32(hr) < 0 || langObj == 0 {
			continue
		}
		var eng uintptr
		// IOcrEngineStatics::TryCreateFromLanguage is vtable slot 9.
		hr, _, _ = syscall.SyscallN(comVtbl(ocrStatics, 9), ocrStatics, langObj, uintptr(unsafe.Pointer(&eng)))
		comRelease(langObj)
		if int32(hr) >= 0 && eng != 0 {
			return eng
		}
	}
	return 0
}

func ocrEngineLanguageTag(engine uintptr) string {
	if engine == 0 {
		return ""
	}
	// IOcrEngine::get_RecognizerLanguage is vtable slot 7 -> ILanguage*.
	var langPtr uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(engine, 7), engine, uintptr(unsafe.Pointer(&langPtr)))
	if int32(hr) < 0 || langPtr == 0 {
		return ""
	}
	defer comRelease(langPtr)
	// ILanguage::get_LanguageTag is vtable slot 6 -> HSTRING.
	var tagHS uintptr
	hr, _, _ = syscall.SyscallN(comVtbl(langPtr, 6), langPtr, uintptr(unsafe.Pointer(&tagHS)))
	if int32(hr) < 0 || tagHS == 0 {
		return ""
	}
	defer deleteHString(tagHS)
	return hstringToGo(tagHS)
}

// nativePtr converts a WinRT/COM heap address returned as uintptr into unsafe.Pointer.
func nativePtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func comVtbl(obj uintptr, slot int) uintptr {
	vtbl := *(*uintptr)(nativePtr(obj))
	return *(*uintptr)(unsafe.Add(nativePtr(vtbl), uintptr(slot)*unsafe.Sizeof(uintptr(0))))
}

func comRelease(obj uintptr) {
	if obj != 0 {
		syscall.SyscallN(comVtbl(obj, 2), obj)
	}
}

func comQueryInterface(obj uintptr, iid *winGUID) (uintptr, error) {
	var out uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(obj, 0), obj, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == 0 {
		return 0, errors.New("QueryInterface failed")
	}
	return out, nil
}

func comCloseAndRelease(obj uintptr) {
	if obj == 0 {
		return
	}
	if closable, err := comQueryInterface(obj, &iidIClosable); err == nil {
		syscall.SyscallN(comVtbl(closable, 6), closable)
		comRelease(closable)
	}
	comRelease(obj)
}

func createHString(s string) (uintptr, error) {
	u16 := utf16.Encode([]rune(s))
	if len(u16) == 0 {
		return 0, nil
	}
	var hs uintptr
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)), uintptr(unsafe.Pointer(&hs)))
	if int32(hr) < 0 {
		return 0, errors.New("WindowsCreateString failed")
	}
	return hs, nil
}

func deleteHString(hs uintptr) {
	if hs != 0 {
		procWindowsDeleteString.Call(hs)
	}
}

func hstringToGo(hs uintptr) string {
	if hs == 0 {
		return ""
	}
	var n uint32
	ptr, _, _ := procWindowsGetStringRawBuffer.Call(hs, uintptr(unsafe.Pointer(&n)))
	if ptr == 0 || n == 0 {
		return ""
	}
	slice := unsafe.Slice((*uint16)(nativePtr(ptr)), n)
	return string(utf16.Decode(slice))
}

func roGetActivationFactory(className string, iid *winGUID) (uintptr, error) {
	hs, err := createHString(className)
	if err != nil {
		return 0, err
	}
	defer deleteHString(hs)

	var factory uintptr
	hr, _, _ := procRoGetActivationFactory.Call(hs, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == 0 {
		return 0, errors.New("RoGetActivationFactory failed: " + className)
	}
	return factory, nil
}

func recognizeBGRAWithEngine(ctx context.Context, bufFactory, bmpStatics, engine uintptr, pixels []byte, width, height int) ([]OCRLine, error) {
	expectedLen := width * height * 4
	if width <= 0 || height <= 0 || len(pixels) < expectedLen {
		return nil, errors.New("invalid BGRA buffer")
	}

	// 1. Allocate WinRT IBuffer and copy raw BGRA pixels via IBufferByteAccess.
	var buf uintptr
	hr, _, _ := syscall.SyscallN(comVtbl(bufFactory, 6), bufFactory, uintptr(expectedLen), uintptr(unsafe.Pointer(&buf)))
	if int32(hr) < 0 || buf == 0 {
		return nil, errors.New("IBufferFactory::Create failed")
	}
	defer comRelease(buf)

	// IBuffer::put_Length is slot 8.
	hr, _, _ = syscall.SyscallN(comVtbl(buf, 8), buf, uintptr(expectedLen))
	if int32(hr) < 0 {
		return nil, errors.New("IBuffer::put_Length failed")
	}

	byteAcc, err := comQueryInterface(buf, &iidIBufferByteAcc)
	if err != nil {
		return nil, err
	}
	var dstPtr uintptr
	// IBufferByteAccess::Buffer is slot 3 (inherits IUnknown).
	hr, _, _ = syscall.SyscallN(comVtbl(byteAcc, 3), byteAcc, uintptr(unsafe.Pointer(&dstPtr)))
	comRelease(byteAcc)
	if int32(hr) < 0 || dstPtr == 0 {
		return nil, errors.New("IBufferByteAccess::Buffer failed")
	}
	dst := unsafe.Slice((*byte)(nativePtr(dstPtr)), expectedLen)
	copy(dst, pixels[:expectedLen])

	// 2. Wrap into SoftwareBitmap via ISoftwareBitmapStatics::CreateCopyWithAlphaFromBuffer (slot 10).
	var softBmp uintptr
	hr, _, _ = syscall.SyscallN(
		comVtbl(bmpStatics, 10),
		bmpStatics,
		buf,
		bitmapPixelBGRA8,
		uintptr(int32(width)),
		uintptr(int32(height)),
		bitmapAlphaIgnore,
		uintptr(unsafe.Pointer(&softBmp)),
	)
	if int32(hr) < 0 || softBmp == 0 {
		return nil, errors.New("SoftwareBitmap::CreateCopyWithAlphaFromBuffer failed")
	}
	defer comCloseAndRelease(softBmp)

	// 3. Run IOcrEngine::RecognizeAsync (slot 6).
	var asyncOp uintptr
	hr, _, _ = syscall.SyscallN(comVtbl(engine, 6), engine, softBmp, uintptr(unsafe.Pointer(&asyncOp)))
	if int32(hr) < 0 || asyncOp == 0 {
		return nil, errors.New("OcrEngine::RecognizeAsync failed")
	}
	defer comRelease(asyncOp)

	asyncInfo, err := comQueryInterface(asyncOp, &iidIAsyncInfo)
	if err != nil {
		return nil, err
	}
	defer func() {
		syscall.SyscallN(comVtbl(asyncInfo, 10), asyncInfo) // Close
		comRelease(asyncInfo)
	}()

	for {
		var status uint32
		hr, _, _ = syscall.SyscallN(comVtbl(asyncInfo, 7), asyncInfo, uintptr(unsafe.Pointer(&status)))
		if int32(hr) < 0 {
			return nil, errors.New("IAsyncInfo::get_Status failed")
		}
		if status != asyncStarted {
			if status != asyncCompleted {
				return nil, errors.New("OcrEngine async failed or canceled")
			}
			break
		}
		if ctx.Err() != nil {
			syscall.SyscallN(comVtbl(asyncInfo, 9), asyncInfo) // Cancel
			return nil, ctx.Err()
		}
		time.Sleep(4 * time.Millisecond)
	}

	// 4. IAsyncOperation<OcrResult>::GetResults is slot 8.
	var ocrRes uintptr
	hr, _, _ = syscall.SyscallN(comVtbl(asyncOp, 8), asyncOp, uintptr(unsafe.Pointer(&ocrRes)))
	if int32(hr) < 0 || ocrRes == 0 {
		return nil, errors.New("OcrResult GetResults failed")
	}
	defer comRelease(ocrRes)

	// 5. IOcrResult::get_Lines is slot 6 -> IVectorView<OcrLine>.
	var linesVec uintptr
	hr, _, _ = syscall.SyscallN(comVtbl(ocrRes, 6), ocrRes, uintptr(unsafe.Pointer(&linesVec)))
	if int32(hr) < 0 || linesVec == 0 {
		return nil, errors.New("OcrResult::get_Lines failed")
	}
	defer comRelease(linesVec)

	var lineCount uint32
	hr, _, _ = syscall.SyscallN(comVtbl(linesVec, 7), linesVec, uintptr(unsafe.Pointer(&lineCount)))
	if int32(hr) < 0 || lineCount == 0 {
		return nil, nil
	}

	wF := float64(width)
	hF := float64(height)
	out := make([]OCRLine, 0, lineCount)

	for i := uint32(0); i < lineCount; i++ {
		var linePtr uintptr
		hr, _, _ = syscall.SyscallN(comVtbl(linesVec, 6), linesVec, uintptr(i), uintptr(unsafe.Pointer(&linePtr)))
		if int32(hr) < 0 || linePtr == 0 {
			continue
		}
		var textHS uintptr
		hr, _, _ = syscall.SyscallN(comVtbl(linePtr, 7), linePtr, uintptr(unsafe.Pointer(&textHS)))
		lineText := ""
		if int32(hr) >= 0 && textHS != 0 {
			lineText = hstringToGo(textHS)
			deleteHString(textHS)
		}

		// Compute the union bounding box from IOcrLine::get_Words (slot 6).
		var minX, minY, maxX, maxY float64
		hasBox := false
		var wordsVec uintptr
		if hrW, _, _ := syscall.SyscallN(comVtbl(linePtr, 6), linePtr, uintptr(unsafe.Pointer(&wordsVec))); int32(hrW) >= 0 && wordsVec != 0 {
			var wordCount uint32
			if hrC, _, _ := syscall.SyscallN(comVtbl(wordsVec, 7), wordsVec, uintptr(unsafe.Pointer(&wordCount))); int32(hrC) >= 0 {
				for j := uint32(0); j < wordCount; j++ {
					var wordPtr uintptr
					if hrG, _, _ := syscall.SyscallN(comVtbl(wordsVec, 6), wordsVec, uintptr(j), uintptr(unsafe.Pointer(&wordPtr))); int32(hrG) >= 0 && wordPtr != 0 {
						var r winrtRect
						if hrR, _, _ := syscall.SyscallN(comVtbl(wordPtr, 6), wordPtr, uintptr(unsafe.Pointer(&r))); int32(hrR) >= 0 {
							x0, y0 := float64(r.X), float64(r.Y)
							x1, y1 := x0+float64(r.Width), y0+float64(r.Height)
							if !hasBox {
								minX, minY, maxX, maxY = x0, y0, x1, y1
								hasBox = true
							} else {
								if x0 < minX {
									minX = x0
								}
								if y0 < minY {
									minY = y0
								}
								if x1 > maxX {
									maxX = x1
								}
								if y1 > maxY {
									maxY = y1
								}
							}
						}
						comRelease(wordPtr)
					}
				}
			}
			comRelease(wordsVec)
		}
		comRelease(linePtr)

		if lineText == "" {
			continue
		}
		item := OCRLine{Text: lineText}
		if hasBox {
			item.Left = minX / wF
			item.Top = minY / hF
			item.Width = (maxX - minX) / wF
			item.Height = (maxY - minY) / hF
		}
		out = append(out, item)
	}
	return out, nil
}

func recognizeWinBGRA(ctx context.Context, pixels []byte, width, height int) ([]OCRLine, error) {
	res := runWinOCRJob(ctx, pixels, width, height)
	return res.lines, res.err
}

func winOCRRecognizerLanguage(ctx context.Context) (string, error) {
	res := runWinOCRJob(ctx, nil, 0, 0)
	return res.lang, res.err
}

func runWinOCRJob(ctx context.Context, pixels []byte, width, height int) ocrJobResult {
	if ctx == nil {
		ctx = context.Background()
	}
	jobs := ensureWinOCRWorker()
	reply := make(chan ocrJobResult, 1)
	job := ocrJob{pixels: pixels, width: width, height: height, ctx: ctx, reply: reply}

	select {
	case jobs <- job:
	case <-ctx.Done():
		return ocrJobResult{err: ctx.Err()}
	}
	select {
	case res := <-reply:
		return res
	case <-ctx.Done():
		return ocrJobResult{err: ctx.Err()}
	}
}

func detectFocusOffsetY(hwnd uintptr, winTop int32) int {
	var dummy uint32
	tid, _, _ := procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&dummy)))
	if tid == 0 {
		return 0
	}
	var gti guiThreadInfo
	gti.CbSize = uint32(unsafe.Sizeof(gti))
	r, _, _ := procGetGUIThreadInfo.Call(tid, uintptr(unsafe.Pointer(&gti)))
	if r == 0 || gti.HwndCaret == 0 {
		return 0
	}
	pt := winPoint{X: gti.RcCaret.Left, Y: gti.RcCaret.Top}
	if ok, _, _ := procClientToScreen.Call(gti.HwndCaret, uintptr(unsafe.Pointer(&pt))); ok == 0 {
		return 0
	}
	return int(pt.Y - winTop)
}

func warmupWinOCR() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = recognizeWinBGRA(ctx, nil, 0, 0)
}

func captureWindowRegionBGRA(hwnd uintptr, profile ContextCropProfile) ([]byte, int, int, bool) {
	if hwnd == 0 {
		return nil, 0, 0, false
	}
	var rc winRect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); r == 0 {
		return nil, 0, 0, false
	}
	winW := int(rc.Right - rc.Left)
	winH := int(rc.Bottom - rc.Top)
	focusY := detectFocusOffsetY(hwnd, rc.Top)
	crop := ComputeContextCropForProfile(winW, winH, profile, focusY)
	if crop.W <= 0 || crop.H <= 0 {
		return nil, 0, 0, false
	}

	// Upscale compact crops so small 12-14px CJK UI fonts (even at 150% DPI)
	// recognize cleanly in Windows.Media.Ocr while staying below MaxImageDimension (2600).
	dstW, dstH := crop.W, crop.H
	switch {
	case crop.W <= 1050 && crop.H <= 900:
		dstW = crop.W * 2
		dstH = crop.H * 2
	case crop.W <= 1450 && crop.H <= 1200:
		dstW = crop.W * 3 / 2
		dstH = crop.H * 3 / 2
	}
	if dstW > 2200 || dstH > 2200 {
		scale := 2200.0 / float64(maxInt(dstW, dstH))
		dstW = int(float64(dstW) * scale)
		dstH = int(float64(dstH) * scale)
	}

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, 0, 0, false
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return nil, 0, 0, false
	}
	defer procDeleteDC.Call(memDC)

	var bmi bitmapInfo
	bmi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bmi.BmiHeader))
	bmi.BmiHeader.BiWidth = int32(dstW)
	bmi.BmiHeader.BiHeight = -int32(dstH) // top-down DIB
	bmi.BmiHeader.BiPlanes = 1
	bmi.BmiHeader.BiBitCount = 32
	bmi.BmiHeader.BiCompression = biRGB

	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(
		memDC,
		uintptr(unsafe.Pointer(&bmi)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hBmp == 0 || bits == nil {
		return nil, 0, 0, false
	}
	defer procDeleteObject.Call(hBmp)

	oldObj, _, _ := procSelectObject.Call(memDC, hBmp)
	defer procSelectObject.Call(memDC, oldObj)

	srcX := int(rc.Left) + crop.X
	srcY := int(rc.Top) + crop.Y
	var bltOK uintptr
	if dstW == crop.W && dstH == crop.H {
		bltOK, _, _ = procBitBlt.Call(
			memDC, 0, 0, uintptr(dstW), uintptr(dstH),
			screenDC, uintptr(srcX), uintptr(srcY),
			srccopy|captureBlt,
		)
	} else {
		procSetStretchBltMode.Call(memDC, stretchHalftone)
		procSetBrushOrgEx.Call(memDC, 0, 0, 0)
		bltOK, _, _ = procStretchBlt.Call(
			memDC, 0, 0, uintptr(dstW), uintptr(dstH),
			screenDC, uintptr(srcX), uintptr(srcY), uintptr(crop.W), uintptr(crop.H),
			srccopy|captureBlt,
		)
	}
	if bltOK == 0 {
		return nil, 0, 0, false
	}

	byteLen := dstW * dstH * 4
	raw := unsafe.Slice((*byte)(bits), byteLen)
	if isUniformImage(raw) {
		return nil, 0, 0, false
	}
	pixels := make([]byte, byteLen)
	copy(pixels, raw)
	return pixels, dstW, dstH, true
}

func isUniformImage(bgra []byte) bool {
	if len(bgra) < 16 {
		return true
	}
	b0, g0, r0 := bgra[0], bgra[1], bgra[2]
	step := len(bgra) / 64
	if step < 4 {
		step = 4
	}
	step -= step % 4
	for i := step; i+3 < len(bgra); i += step {
		if bgra[i] != b0 || bgra[i+1] != g0 || bgra[i+2] != r0 {
			return false
		}
	}
	return true
}

func (b *win32Bridge) IsScreenCaptureGranted() bool {
	return true
}

func (b *win32Bridge) OpenScreenCaptureSettings() {}

func (b *win32Bridge) CaptureWindowContext(ctx context.Context, target *TargetWindow, draft string) string {
	if target == nil || target.HWND == 0 || IsSensitiveContextTarget(target) {
		return ""
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), time.Duration(DefaultContextTimeout)*time.Millisecond)
		defer cancel()
	}
	profile := DetectContextCropProfile(target)
	pixels, w, h, ok := captureWindowRegionBGRA(target.HWND, profile)
	if !ok {
		return ""
	}
	lines, err := recognizeWinBGRA(ctx, pixels, w, h)
	if err != nil || len(lines) == 0 {
		return ""
	}
	return FormatOCRContext(lines, profile == CropProfileIM, draft, DefaultContextMaxRunes)
}
