package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

const defaultAppVersion = "0.1.0"

type icoFrame struct {
	Size    int
	Payload []byte // 32-bit BGRA DIB (+AND mask) for <=64px, PNG for >=128px
	IsPNG   bool
}

func main() {
	var srcPath, outAssetsDir, outSysoPath, previewPath, versionStr, goarch string
	var sysoOnly bool
	flag.StringVar(&srcPath, "src", "", "path to 1024x1024 source master PNG")
	flag.StringVar(&outAssetsDir, "assets", "assets", "output directory for AppIcon-1024.png, Reword.ico, Reword.icns")
	flag.StringVar(&outSysoPath, "syso", "rsrc_windows_amd64.syso", "output path for Windows COFF resource .syso")
	flag.StringVar(&versionStr, "version", defaultAppVersion, "application version embedded in Windows VS_VERSION_INFO")
	flag.StringVar(&goarch, "arch", "amd64", "target Windows GOARCH for .syso (amd64, arm64, 386)")
	flag.BoolVar(&sysoOnly, "syso-only", false, "only generate the Windows .syso file without rewriting assets/")
	flag.StringVar(&previewPath, "preview", "", "optional PNG preview path decoding written .ico and .icns")
	flag.Parse()

	if srcPath == "" {
		fmt.Fprintln(os.Stderr, "genicons: -src is required")
		os.Exit(1)
	}

	rawSrc, err := os.ReadFile(srcPath)
	if err != nil {
		fatalf("read source: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(rawSrc))
	if err != nil {
		fatalf("decode source PNG: %v", err)
	}
	master := toNRGBA(decoded)
	if master.Bounds().Dx() != 1024 || master.Bounds().Dy() != 1024 {
		master = resizeLanczos3(master, 1024, 1024)
	}

	if !sysoOnly {
		if err := os.MkdirAll(outAssetsDir, 0o755); err != nil {
			fatalf("mkdir assets: %v", err)
		}

		// 1. assets/AppIcon-1024.png — clean full-bleed lossless 1024x1024 master.
		appIconPath := filepath.Join(outAssetsDir, "AppIcon-1024.png")
		if decoded.Bounds().Dx() == 1024 && decoded.Bounds().Dy() == 1024 {
			if err := os.WriteFile(appIconPath, rawSrc, 0o644); err != nil {
				fatalf("write %s: %v", appIconPath, err)
			}
		} else {
			if err := writePNG(appIconPath, master); err != nil {
				fatalf("write %s: %v", appIconPath, err)
			}
		}
	}

	// 2. Windows multi-resolution icon frames — 16, 24, 32, 48, 64 (32-bit BGRA DIB+AND) + 128, 256 (PNG).
	icoSizes := []int{16, 24, 32, 48, 64, 128, 256}
	frames := make([]icoFrame, 0, len(icoSizes))
	for _, s := range icoSizes {
		img := renderWin11Icon(master, s)
		if s <= 64 {
			frames = append(frames, icoFrame{
				Size:    s,
				Payload: encodeIconDIB(img),
				IsPNG:   false,
			})
		} else {
			var p bytes.Buffer
			if err := png.Encode(&p, img); err != nil {
				fatalf("encode %d PNG: %v", s, err)
			}
			frames = append(frames, icoFrame{
				Size:    s,
				Payload: p.Bytes(),
				IsPNG:   true,
			})
		}
	}

	var icoBytes, icnsBytes []byte
	appIconPath := filepath.Join(outAssetsDir, "AppIcon-1024.png")
	icoPath := filepath.Join(outAssetsDir, "Reword.ico")
	icnsPath := filepath.Join(outAssetsDir, "Reword.icns")
	if !sysoOnly {
		icoBytes = encodeICO(frames)
		if err := os.WriteFile(icoPath, icoBytes, 0o644); err != nil {
			fatalf("write %s: %v", icoPath, err)
		}
	}

	// 3. Windows .syso — RT_GROUP_ICON ID 1 + RT_ICON 1..N + RT_VERSION ID 1 (NO XML manifest!).
	if outSysoPath != "" {
		sysoBytes, err := buildWinIconSyso(frames, versionStr, goarch)
		if err != nil {
			fatalf("build syso: %v", err)
		}
		if err := os.WriteFile(outSysoPath, sysoBytes, 0o644); err != nil {
			fatalf("write %s: %v", outSysoPath, err)
		}
	}

	if sysoOnly {
		return
	}

	// 4. assets/Reword.icns — macOS HIG squircle + ~10% safe margin + subtle glass rim + shadow.
	macMaster := renderMacSquircle1024(master)
	icnsBytes, err = encodeICNS(macMaster)
	if err != nil {
		fatalf("encode icns: %v", err)
	}
	if err := os.WriteFile(icnsPath, icnsBytes, 0o644); err != nil {
		fatalf("write %s: %v", icnsPath, err)
	}

	fmt.Printf("Generated:\n  %s (%d bytes)\n  %s (%d bytes, %d frames)\n  %s (%d bytes)\n",
		appIconPath, fileLen(appIconPath),
		icoPath, len(icoBytes), len(frames),
		icnsPath, len(icnsBytes))
	if outSysoPath != "" {
		fmt.Printf("  %s (%d bytes)\n", outSysoPath, fileLen(outSysoPath))
	}

	// 5. Optional round-trip decode & visual verification preview sheet.
	if previewPath != "" {
		if err := renderDecodePreview(icoBytes, icnsBytes, previewPath); err != nil {
			fatalf("render decode preview: %v", err)
		}
		fmt.Printf("  %s (decoded round-trip visual verification)\n", previewPath)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "genicons: "+format+"\n", args...)
	os.Exit(1)
}

func fileLen(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}

func writePNG(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func toNRGBA(src image.Image) *image.NRGBA {
	if n, ok := src.(*image.NRGBA); ok && n.Bounds().Min == (image.Point{}) {
		cp := image.NewNRGBA(n.Rect)
		copy(cp.Pix, n.Pix)
		return cp
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			dst.SetNRGBA(x, y, color.NRGBAModel.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA))
		}
	}
	return dst
}

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	px := math.Pi * x
	return math.Sin(px) / px
}

func lanczos3(x float64) float64 {
	ax := math.Abs(x)
	if ax >= 3 {
		return 0
	}
	return sinc(ax) * sinc(ax/3.0)
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

// resizeLanczos3 performs separable two-pass Lanczos-3 resampling in premultiplied
// alpha space with proper downsampling filter support scaling.
func resizeLanczos3(src *image.NRGBA, dstW, dstH int) *image.NRGBA {
	srcW, srcH := src.Bounds().Dx(), src.Bounds().Dy()
	if srcW == dstW && srcH == dstH {
		cp := image.NewNRGBA(src.Rect)
		copy(cp.Pix, src.Pix)
		return cp
	}

	// Horizontal pass into float64 premultiplied buffer [dstW * srcH * 4].
	tmp := make([]float64, dstW*srcH*4)
	scaleX := float64(srcW) / float64(dstW)
	filterScaleX := math.Max(1.0, scaleX)
	radiusX := 3.0 * filterScaleX

	for dx := 0; dx < dstW; dx++ {
		center := (float64(dx)+0.5)*scaleX - 0.5
		left := max(0, int(math.Floor(center-radiusX)))
		right := min(srcW-1, int(math.Ceil(center+radiusX)))

		weights := make([]float64, right-left+1)
		var sumW float64
		for sx := left; sx <= right; sx++ {
			w := lanczos3((float64(sx) - center) / filterScaleX)
			weights[sx-left] = w
			sumW += w
		}
		if sumW == 0 {
			sumW = 1
		}
		for i := range weights {
			weights[i] /= sumW
		}

		for y := 0; y < srcH; y++ {
			var pr, pg, pb, pa float64
			rowOff := y * src.Stride
			for sx := left; sx <= right; sx++ {
				w := weights[sx-left]
				if w == 0 {
					continue
				}
				o := rowOff + sx*4
				a := float64(src.Pix[o+3]) / 255.0
				pr += float64(src.Pix[o+0]) * a * w
				pg += float64(src.Pix[o+1]) * a * w
				pb += float64(src.Pix[o+2]) * a * w
				pa += a * w
			}
			to := (y*dstW + dx) * 4
			tmp[to+0], tmp[to+1], tmp[to+2], tmp[to+3] = pr, pg, pb, pa
		}
	}

	// Vertical pass into final NRGBA image.
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	scaleY := float64(srcH) / float64(dstH)
	filterScaleY := math.Max(1.0, scaleY)
	radiusY := 3.0 * filterScaleY

	for dy := 0; dy < dstH; dy++ {
		center := (float64(dy)+0.5)*scaleY - 0.5
		top := max(0, int(math.Floor(center-radiusY)))
		bot := min(srcH-1, int(math.Ceil(center+radiusY)))

		weights := make([]float64, bot-top+1)
		var sumW float64
		for sy := top; sy <= bot; sy++ {
			w := lanczos3((float64(sy) - center) / filterScaleY)
			weights[sy-top] = w
			sumW += w
		}
		if sumW == 0 {
			sumW = 1
		}
		for i := range weights {
			weights[i] /= sumW
		}

		dstRow := dy * dst.Stride
		for dx := 0; dx < dstW; dx++ {
			var pr, pg, pb, pa float64
			for sy := top; sy <= bot; sy++ {
				w := weights[sy-top]
				if w == 0 {
					continue
				}
				to := (sy*dstW + dx) * 4
				pr += tmp[to+0] * w
				pg += tmp[to+1] * w
				pb += tmp[to+2] * w
				pa += tmp[to+3] * w
			}
			do := dstRow + dx*4
			if pa <= 0.0005 {
				continue
			}
			if pa > 1 {
				pa = 1
			}
			dst.Pix[do+0] = clampU8(pr / pa)
			dst.Pix[do+1] = clampU8(pg / pa)
			dst.Pix[do+2] = clampU8(pb / pa)
			dst.Pix[do+3] = clampU8(pa * 255.0)
		}
	}
	return dst
}

// roundedRectSDF returns signed distance (negative inside) from point (px, py)
// to a rectangle centered at (cx, cy) with half-extents (hx, hy) and corner radius r.
func roundedRectSDF(px, py, cx, cy, hx, hy, r float64) float64 {
	qx := math.Abs(px-cx) - (hx - r)
	qy := math.Abs(py-cy) - (hy - r)
	out := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	in := math.Min(math.Max(qx, qy), 0)
	return out + in - r
}

// renderWin11Icon downsamples the full-bleed opaque master with Lanczos-3 and
// applies an 8x8 supersampled ~22% rounded-square alpha mask at target resolution.
func renderWin11Icon(master *image.NRGBA, size int) *image.NRGBA {
	img := resizeLanczos3(master, size, size)
	half := float64(size) / 2.0
	rad := float64(size) * 0.22
	const ss = 8
	const invSS = 1.0 / float64(ss)
	const invTotal = 1.0 / float64(ss*ss)

	for y := 0; y < size; y++ {
		row := y * img.Stride
		for x := 0; x < size; x++ {
			// Fast path: interior pixels well away from rounded corners are fully opaque.
			if d := roundedRectSDF(float64(x)+0.5, float64(y)+0.5, half, half, half, half, rad); d < -1.2 {
				continue
			} else if d > 1.2 {
				o := row + x*4
				img.Pix[o+0], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = 0, 0, 0, 0
				continue
			}

			hits := 0
			for sy := 0; sy < ss; sy++ {
				py := float64(y) + (float64(sy)+0.5)*invSS
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)*invSS
					if roundedRectSDF(px, py, half, half, half, half, rad) <= 0 {
						hits++
					}
				}
			}
			cov := float64(hits) * invTotal
			o := row + x*4
			a := clampU8(float64(img.Pix[o+3]) * cov)
			if a == 0 {
				img.Pix[o+0], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = 0, 0, 0, 0
			} else {
				img.Pix[o+3] = a
			}
		}
	}
	return img
}

// squircleVal evaluates (|x/r|^n + |y/r|^n)^(1/n) - 1 for Apple's continuous superellipse (n=5).
func squircleNorm(px, py, cx, cy, half float64) float64 {
	const n = 5.0
	ax := math.Abs(px-cx) / half
	ay := math.Abs(py-cy) / half
	return math.Pow(math.Pow(ax, n)+math.Pow(ay, n), 1.0/n)
}

// renderMacSquircle1024 renders a 1024x1024 Apple macOS HIG app icon:
// 824x824 continuous superellipse squircle (~10% safe margin) + soft grounded shadow
// + delicate crisp glass specular top rim.
func renderMacSquircle1024(master *image.NRGBA) *image.NRGBA {
	const canvas = 1024
	const sqSize = 824
	const margin = (canvas - sqSize) / 2 // 100px safe margin (~9.77%)
	const cx, cy = 512.0, 512.0
	const half = float64(sqSize) / 2.0

	// 1. Precompute high-res squircle mask & inner distance.
	mask := make([]float64, canvas*canvas)
	normVal := make([]float64, canvas*canvas)
	const ss = 4
	const invSS = 1.0 / float64(ss)
	const invTotal = 1.0 / float64(ss*ss)

	for y := 0; y < canvas; y++ {
		for x := 0; x < canvas; x++ {
			nv := squircleNorm(float64(x)+0.5, float64(y)+0.5, cx, cy, half)
			normVal[y*canvas+x] = nv
			if nv < 0.992 {
				mask[y*canvas+x] = 1
				continue
			}
			if nv > 1.008 {
				continue
			}
			hits := 0
			for sy := 0; sy < ss; sy++ {
				py := float64(y) + (float64(sy)+0.5)*invSS
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)*invSS
					if squircleNorm(px, py, cx, cy, half) <= 1.0 {
						hits++
					}
				}
			}
			mask[y*canvas+x] = float64(hits) * invTotal
		}
	}

	// 2. Soft grounded shadow beneath the squircle (dy=+14px, sigma=18px, peak alpha=0.25).
	shadowSrc := make([]float64, canvas*canvas)
	const shadowDy = 14
	for y := shadowDy; y < canvas; y++ {
		copy(shadowSrc[y*canvas:(y+1)*canvas], mask[(y-shadowDy)*canvas:(y-shadowDy+1)*canvas])
	}
	shadow := gaussianBlurScalar(shadowSrc, canvas, canvas, 18.0)

	// 3. Downsample master into the 824x824 squircle interior.
	scaled := resizeLanczos3(master, sqSize, sqSize)

	out := image.NewNRGBA(image.Rect(0, 0, canvas, canvas))
	for y := 0; y < canvas; y++ {
		for x := 0; x < canvas; x++ {
			idx := y*canvas + x
			// Base: shadow (pure black with soft alpha)
			sa := shadow[idx] * 0.25

			cov := mask[idx]
			if cov <= 0 {
				if sa > 0.001 {
					o := y*out.Stride + x*4
					out.Pix[o+0], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = 0, 0, 0, clampU8(sa*255.0)
				}
				continue
			}

			// Sample foreground color from scaled master inside squircle bounds.
			sx := min(max(x-margin, 0), sqSize-1)
			sy := min(max(y-margin, 0), sqSize-1)
			so := sy*scaled.Stride + sx*4
			fr := float64(scaled.Pix[so+0])
			fg := float64(scaled.Pix[so+1])
			fb := float64(scaled.Pix[so+2])

			// Delicate macOS glass inner rim (~2.5px band inside the squircle edge):
			// stronger specular glint at top, subtle ambient sheen along sides/bottom.
			nv := normVal[idx]
			innerPx := (1.0 - nv) * half
			if innerPx >= 0 && innerPx <= 3.0 {
				rimProfile := 1.0 - innerPx/3.0
				verticalT := float64(y-margin) / float64(sqSize)
				verticalT = math.Max(0, math.Min(1, verticalT))
				rimAlpha := rimProfile * (0.24*(1.0-verticalT)*(1.0-verticalT) + 0.05)
				fr = fr*(1.0-rimAlpha) + 255.0*rimAlpha
				fg = fg*(1.0-rimAlpha) + 255.0*rimAlpha
				fb = fb*(1.0-rimAlpha) + 255.0*rimAlpha
			}

			// Porter-Duff source-over: foreground (cov) over shadow (sa, black).
			outA := cov + sa*(1.0-cov)
			if outA <= 0.0005 {
				continue
			}
			o := y*out.Stride + x*4
			out.Pix[o+0] = clampU8((fr * cov) / outA)
			out.Pix[o+1] = clampU8((fg * cov) / outA)
			out.Pix[o+2] = clampU8((fb * cov) / outA)
			out.Pix[o+3] = clampU8(outA * 255.0)
		}
	}
	return out
}

func gaussianBlurScalar(src []float64, w, h int, sigma float64) []float64 {
	rad := int(math.Ceil(sigma * 3.0))
	kernel := make([]float64, 2*rad+1)
	var sum float64
	for i := -rad; i <= rad; i++ {
		v := math.Exp(-float64(i*i) / (2.0 * sigma * sigma))
		kernel[i+rad] = v
		sum += v
	}
	for i := range kernel {
		kernel[i] /= sum
	}

	tmp := make([]float64, w*h)
	for y := 0; y < h; y++ {
		row := y * w
		for x := 0; x < w; x++ {
			var acc float64
			for k := -rad; k <= rad; k++ {
				xx := min(max(x+k, 0), w-1)
				acc += src[row+xx] * kernel[k+rad]
			}
			tmp[row+x] = acc
		}
	}
	dst := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var acc float64
			for k := -rad; k <= rad; k++ {
				yy := min(max(y+k, 0), h-1)
				acc += tmp[yy*w+x] * kernel[k+rad]
			}
			dst[y*w+x] = acc
		}
	}
	return dst
}

// encodeIconDIB encodes a square *image.NRGBA as a 32-bit BGRA bottom-up DIB
// with a 4-byte-aligned 1-bpp AND mask for native Windows <=64px ICO/RT_ICON frames.
func encodeIconDIB(img *image.NRGBA) []byte {
	s := img.Bounds().Dx()
	andStride := ((s + 31) / 32) * 4
	xorBytes := s * s * 4
	andBytes := andStride * s

	out := make([]byte, 40+xorBytes+andBytes)
	le := binary.LittleEndian

	// BITMAPINFOHEADER (40 bytes)
	le.PutUint32(out[0:], 40)                      // biSize
	le.PutUint32(out[4:], uint32(s))               // biWidth
	le.PutUint32(out[8:], uint32(s*2))             // biHeight = 2*height (XOR + AND)
	le.PutUint16(out[12:], 1)                      // biPlanes
	le.PutUint16(out[14:], 32)                     // biBitCount
	le.PutUint32(out[16:], 0)                      // biCompression (BI_RGB)
	le.PutUint32(out[20:], uint32(xorBytes+andBytes)) // biSizeImage

	// XOR bitmap: bottom-up BGRA
	off := 40
	for y := s - 1; y >= 0; y-- {
		row := y * img.Stride
		for x := 0; x < s; x++ {
			o := row + x*4
			a := img.Pix[o+3]
			if a == 0 {
				out[off+0], out[off+1], out[off+2], out[off+3] = 0, 0, 0, 0
			} else {
				out[off+0] = img.Pix[o+2] // B
				out[off+1] = img.Pix[o+1] // G
				out[off+2] = img.Pix[o+0] // R
				out[off+3] = a            // A
			}
			off += 4
		}
	}

	// AND mask: bottom-up 1-bpp, MSB-first, 1 = transparent, 0 = opaque
	andBase := 40 + xorBytes
	for y := s - 1; y >= 0; y-- {
		row := y * img.Stride
		dstRow := andBase + (s-1-y)*andStride
		for x := 0; x < s; x++ {
			if img.Pix[row+x*4+3] == 0 {
				out[dstRow+x/8] |= 0x80 >> uint(x%8)
			}
		}
	}
	return out
}

func encodeICO(frames []icoFrame) []byte {
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, [3]uint16{0, 1, uint16(len(frames))})
	offset := uint32(6 + 16*len(frames))
	for _, f := range frames {
		dim := byte(f.Size)
		if f.Size >= 256 {
			dim = 0
		}
		out.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&out, binary.LittleEndian, [2]uint16{1, 32})
		_ = binary.Write(&out, binary.LittleEndian, [2]uint32{uint32(len(f.Payload)), offset})
		offset += uint32(len(f.Payload))
	}
	for _, f := range frames {
		out.Write(f.Payload)
	}
	return out.Bytes()
}

func encodeICNS(mac1024 *image.NRGBA) ([]byte, error) {
	// Include standard PNG chunks (ic07..ic10 + Retina ic11..ic14); omit legacy icp4/icp5 ARGB chunks.
	entries := []struct {
		kind string
		size int
	}{
		{"ic11", 32},
		{"ic12", 64},
		{"ic07", 128},
		{"ic13", 256},
		{"ic08", 256},
		{"ic14", 512},
		{"ic09", 512},
		{"ic10", 1024},
	}
	rendered := make(map[int][]byte)
	var body bytes.Buffer
	for _, e := range entries {
		data, ok := rendered[e.size]
		if !ok {
			img := mac1024
			if e.size != 1024 {
				img = resizeLanczos3(mac1024, e.size, e.size)
			}
			var p bytes.Buffer
			if err := png.Encode(&p, img); err != nil {
				return nil, err
			}
			data = p.Bytes()
			rendered[e.size] = data
		}
		body.WriteString(e.kind)
		_ = binary.Write(&body, binary.BigEndian, uint32(len(data)+8))
		body.Write(data)
	}
	var out bytes.Buffer
	out.WriteString("icns")
	_ = binary.Write(&out, binary.BigEndian, uint32(body.Len()+8))
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

func parseVersionQuad(ver string) ([4]uint16, string) {
	clean := strings.TrimPrefix(strings.TrimSpace(ver), "v")
	if clean == "" {
		clean = defaultAppVersion
	}
	core, _, _ := strings.Cut(clean, "-")
	parts := strings.Split(core, ".")
	var quad [4]uint16
	for i := 0; i < len(parts) && i < 4; i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil && n >= 0 && n <= 65535 {
			quad[i] = uint16(n)
		}
	}
	return quad, clean
}

func encodeVersionNode(wType uint16, key string, val []byte, valLenField uint16, children ...[]byte) []byte {
	le := binary.LittleEndian
	buf := make([]byte, 6) // wLength, wValueLength, wType
	le.PutUint16(buf[2:4], valLenField)
	le.PutUint16(buf[4:6], wType)

	keyU16 := append(utf16.Encode([]rune(key)), 0)
	for _, u := range keyU16 {
		var b [2]byte
		le.PutUint16(b[:], u)
		buf = append(buf, b[:]...)
	}
	for len(buf)%4 != 0 {
		buf = append(buf, 0)
	}
	if len(val) > 0 {
		buf = append(buf, val...)
	}
	for _, ch := range children {
		for len(buf)%4 != 0 {
			buf = append(buf, 0)
		}
		buf = append(buf, ch...)
	}
	le.PutUint16(buf[0:2], uint16(len(buf)))
	return buf
}

func encodeVersionString(key, value string) []byte {
	valU16 := append(utf16.Encode([]rune(value)), 0)
	valBytes := make([]byte, len(valU16)*2)
	for i, u := range valU16 {
		binary.LittleEndian.PutUint16(valBytes[i*2:], u)
	}
	return encodeVersionNode(1, key, valBytes, uint16(len(valU16)))
}

// buildWinVersionInfo encodes a Win32 VS_VERSION_INFO resource block (Simplified
// Chinese 0x0804 / UTF-16LE 0x04B0) so Windows Task Manager, Startup Apps, Volume
// Mixer, and Explorer Properties display "辞达" instead of "Reword.exe".
func buildWinVersionInfo(version string) []byte {
	quad, cleanVer := parseVersionQuad(version)
	le := binary.LittleEndian

	var ffi [52]byte
	le.PutUint32(ffi[0:], 0xFEEF04BD)                                // dwSignature
	le.PutUint32(ffi[4:], 0x00010000)                                // dwStrucVersion
	le.PutUint32(ffi[8:], (uint32(quad[0])<<16)|uint32(quad[1]))     // dwFileVersionMS
	le.PutUint32(ffi[12:], (uint32(quad[2])<<16)|uint32(quad[3]))    // dwFileVersionLS
	le.PutUint32(ffi[16:], (uint32(quad[0])<<16)|uint32(quad[1]))    // dwProductVersionMS
	le.PutUint32(ffi[20:], (uint32(quad[2])<<16)|uint32(quad[3]))    // dwProductVersionLS
	le.PutUint32(ffi[24:], 0x0000003F)                               // dwFileFlagsMask
	le.PutUint32(ffi[28:], 0)                                        // dwFileFlags
	le.PutUint32(ffi[32:], 0x00040004)                               // dwFileOS (VOS_NT_WINDOWS32)
	le.PutUint32(ffi[36:], 0x00000001)                               // dwFileType (VFT_APP)

	strTable := encodeVersionNode(1, "080404b0", nil, 0,
		encodeVersionString("CompanyName", "辞达"),
		encodeVersionString("FileDescription", "辞达"),
		encodeVersionString("FileVersion", cleanVer),
		encodeVersionString("InternalName", "Reword"),
		encodeVersionString("LegalCopyright", "© 2027 辞达"),
		encodeVersionString("OriginalFilename", "Reword.exe"),
		encodeVersionString("ProductName", "辞达"),
		encodeVersionString("ProductVersion", cleanVer),
	)
	strFileInfo := encodeVersionNode(1, "StringFileInfo", nil, 0, strTable)

	var trans [4]byte
	le.PutUint16(trans[0:2], 0x0804) // zh-CN
	le.PutUint16(trans[2:4], 0x04B0) // 1200 (UTF-16LE)
	varTranslation := encodeVersionNode(0, "Translation", trans[:], 4)
	varFileInfo := encodeVersionNode(1, "VarFileInfo", nil, 0, varTranslation)

	return encodeVersionNode(0, "VS_VERSION_INFO", ffi[:], uint16(len(ffi)), strFileInfo, varFileInfo)
}

// buildWinIconSyso builds a pure-Go Windows COFF .syso containing RT_ICON (IDs 1..N),
// RT_GROUP_ICON (ID 1), and RT_VERSION (ID 1, Chinese "辞达" metadata) — intentionally
// omitting RT_MANIFEST so it never conflicts with MyGo's own DPI awareness setup.
func buildWinIconSyso(frames []icoFrame, version string, goarch string) ([]byte, error) {
	arch, ok := map[string]struct{ machine, relocation uint16 }{
		"amd64": {0x8664, 0x0003}, // IMAGE_REL_AMD64_ADDR32NB
		"arm64": {0xAA64, 0x0002}, // IMAGE_REL_ARM64_ADDR32NB
		"386":   {0x014C, 0x0007}, // IMAGE_REL_I386_DIR32NB
	}[goarch]
	if !ok {
		return nil, fmt.Errorf("unsupported goarch %q", goarch)
	}

	const (
		rtIcon      = 3
		rtGroupIcon = 14
		rtVersion   = 16
		langENUS    = 0x0409
		langZhCN    = 0x0804
	)

	iconMap := make(map[uint16][]byte, len(frames))
	var group bytes.Buffer
	_ = binary.Write(&group, binary.LittleEndian, [3]uint16{0, 1, uint16(len(frames))})
	for i, f := range frames {
		id := uint16(i + 1)
		iconMap[id] = f.Payload
		dim := byte(f.Size)
		if f.Size >= 256 {
			dim = 0
		}
		group.Write([]byte{dim, dim, 0, 0})
		_ = binary.Write(&group, binary.LittleEndian, [2]uint16{1, 32})
		_ = binary.Write(&group, binary.LittleEndian, uint32(len(f.Payload)))
		_ = binary.Write(&group, binary.LittleEndian, id)
	}

	res := map[uint16]map[uint16][]byte{
		rtIcon:      iconMap,
		rtGroupIcon: {1: group.Bytes()},
		rtVersion:   {1: buildWinVersionInfo(version)},
	}

	sortedKeys := func(m map[uint16][]byte) []uint16 {
		ks := make([]uint16, 0, len(m))
		for k := range m {
			ks = append(ks, k)
		}
		slices.Sort(ks)
		return ks
	}
	types := []uint16{rtIcon, rtGroupIcon, rtVersion}

	dirSize := func(n int) int { return 16 + 8*n }
	size := dirSize(len(types))
	count := 0
	for _, t := range types {
		size += dirSize(len(res[t])) + len(res[t])*dirSize(1)
		count += len(res[t])
	}
	entriesAt := size
	dataAt := entriesAt + 16*count

	raw := make([]byte, dataAt)
	le := binary.LittleEndian
	setDirCount := func(at, n int) { le.PutUint16(raw[at+14:], uint16(n)) }

	var relocs []uint32
	var data bytes.Buffer
	setDirCount(0, len(types))
	next := dirSize(len(types))
	entry := entriesAt

	for i, t := range types {
		le.PutUint32(raw[16+8*i:], uint32(t))
		le.PutUint32(raw[16+8*i+4:], uint32(next)|0x80000000)
		ids := sortedKeys(res[t])
		idDir := next
		setDirCount(idDir, len(ids))
		next += dirSize(len(ids))
		leafLang := uint32(langENUS)
		if t == rtVersion {
			leafLang = langZhCN
		}
		for j, id := range ids {
			le.PutUint32(raw[idDir+16+8*j:], uint32(id))
			le.PutUint32(raw[idDir+16+8*j+4:], uint32(next)|0x80000000)
			setDirCount(next, 1)
			le.PutUint32(raw[next+16:], leafLang)
			le.PutUint32(raw[next+20:], uint32(entry))
			next += dirSize(1)

			for data.Len()%8 != 0 {
				data.WriteByte(0)
			}
			le.PutUint32(raw[entry:], uint32(dataAt+data.Len()))
			le.PutUint32(raw[entry+4:], uint32(len(res[t][id])))
			relocs = append(relocs, uint32(entry))
			entry += 16
			data.Write(res[t][id])
		}
	}
	raw = append(raw, data.Bytes()...)
	for len(raw)%4 != 0 {
		raw = append(raw, 0)
	}

	var out bytes.Buffer
	const headerSize, sectionHeaderSize = 20, 40
	rawAt := headerSize + sectionHeaderSize
	relocAt := rawAt + len(raw)
	symbolsAt := relocAt + 10*len(relocs)
	_ = binary.Write(&out, le, struct {
		Machine, Sections                   uint16
		Time, Symbols, SymbolCount          uint32
		OptionalHeaderSize, Characteristics uint16
	}{arch.machine, 1, 0, uint32(symbolsAt), 1, 0, 0})
	_ = binary.Write(&out, le, struct {
		Name                                        [8]byte
		VirtualSize, VirtualAddress, RawSize, RawAt uint32
		RelocAt, LineNumbersAt                      uint32
		Relocs, LineNumbers                         uint16
		Characteristics                             uint32
	}{[8]byte{'.', 'r', 's', 'r', 'c'}, 0, 0, uint32(len(raw)), uint32(rawAt), uint32(relocAt), 0, uint16(len(relocs)), 0, 0x40000040})
	out.Write(raw)
	for _, r := range relocs {
		_ = binary.Write(&out, le, r)
		_ = binary.Write(&out, le, uint32(0))
		_ = binary.Write(&out, le, arch.relocation)
	}
	out.Write([]byte{'.', 'r', 's', 'r', 'c', 0, 0, 0})
	_ = binary.Write(&out, le, uint32(0))
	_ = binary.Write(&out, le, uint16(1))
	_ = binary.Write(&out, le, uint16(0))
	out.Write([]byte{3, 0})
	_ = binary.Write(&out, le, uint32(4))
	return out.Bytes(), nil
}

// ==================== Binary Round-Trip Decoder & Preview Sheet ====================

func decodeICOFrames(raw []byte) (map[int]*image.NRGBA, error) {
	if len(raw) < 6 {
		return nil, fmt.Errorf("ico too short")
	}
	le := binary.LittleEndian
	count := int(le.Uint16(raw[4:6]))
	if len(raw) < 6+16*count {
		return nil, fmt.Errorf("ico directory truncated")
	}
	out := make(map[int]*image.NRGBA, count)
	for i := 0; i < count; i++ {
		e := raw[6+16*i : 6+16*(i+1)]
		w := int(e[0])
		if w == 0 {
			w = 256
		}
		sz := int(le.Uint32(e[8:12]))
		off := int(le.Uint32(e[12:16]))
		if off+sz > len(raw) {
			return nil, fmt.Errorf("ico frame %d out of bounds", i)
		}
		payload := raw[off : off+sz]
		if len(payload) >= 8 && string(payload[:4]) == "\x89PNG" {
			img, err := png.Decode(bytes.NewReader(payload))
			if err != nil {
				return nil, fmt.Errorf("decode ico PNG %d: %w", w, err)
			}
			out[w] = toNRGBA(img)
		} else {
			img, err := decodeIconDIB(payload)
			if err != nil {
				return nil, fmt.Errorf("decode ico DIB %d: %w", w, err)
			}
			out[w] = img
		}
	}
	return out, nil
}

func decodeIconDIB(b []byte) (*image.NRGBA, error) {
	if len(b) < 40 {
		return nil, fmt.Errorf("dib too short")
	}
	le := binary.LittleEndian
	hdr := le.Uint32(b[0:4])
	w := int(int32(le.Uint32(b[4:8])))
	h2 := int(int32(le.Uint32(b[8:12])))
	bpp := le.Uint16(b[14:16])
	h := h2 / 2
	if hdr != 40 || bpp != 32 || w <= 0 || h <= 0 {
		return nil, fmt.Errorf("unexpected dib header hdr=%d w=%d h2=%d bpp=%d", hdr, w, h2, bpp)
	}
	xorEnd := 40 + w*h*4
	if len(b) < xorEnd {
		return nil, fmt.Errorf("dib pixel data truncated")
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	off := 40
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: b[off+2],
				G: b[off+1],
				B: b[off+0],
				A: b[off+3],
			})
			off += 4
		}
	}
	return img, nil
}

func decodeICNSFrames(raw []byte) (map[string]*image.NRGBA, error) {
	if len(raw) < 8 || string(raw[:4]) != "icns" {
		return nil, fmt.Errorf("invalid icns magic")
	}
	total := int(binary.BigEndian.Uint32(raw[4:8]))
	if total > len(raw) {
		return nil, fmt.Errorf("icns truncated")
	}
	out := make(map[string]*image.NRGBA)
	pos := 8
	for pos+8 <= total {
		kind := string(raw[pos : pos+4])
		sz := int(binary.BigEndian.Uint32(raw[pos+4 : pos+8]))
		if sz < 8 || pos+sz > total {
			return nil, fmt.Errorf("invalid chunk %q size %d", kind, sz)
		}
		img, err := png.Decode(bytes.NewReader(raw[pos+8 : pos+sz]))
		if err != nil {
			return nil, fmt.Errorf("decode icns chunk %q: %w", kind, err)
		}
		out[kind] = toNRGBA(img)
		pos += sz
	}
	return out, nil
}

func renderDecodePreview(icoBytes, icnsBytes []byte, outPath string) error {
	icoMap, err := decodeICOFrames(icoBytes)
	if err != nil {
		return err
	}
	icnsMap, err := decodeICNSFrames(icnsBytes)
	if err != nil {
		return err
	}

	// Build a crisp 1040x620 preview canvas: top row Light background, bottom row Dark background.
	// Shows decoded ICO 256, 64, 48, 32, 24, 16 + decoded ICNS ic08 (256px) & ic07 (128px).
	const W, H = 1040, 620
	canvas := image.NewNRGBA(image.Rect(0, 0, W, H))
	fillBand := func(y0, y1 int, c1, c2 color.NRGBA) {
		for y := y0; y < y1; y++ {
			for x := 0; x < W; x++ {
				if ((x/12)+(y/12))%2 == 0 {
					canvas.SetNRGBA(x, y, c1)
				} else {
					canvas.SetNRGBA(x, y, c2)
				}
			}
		}
	}
	fillBand(0, H/2, color.NRGBA{244, 245, 247, 255}, color.NRGBA{235, 237, 240, 255})
	fillBand(H/2, H, color.NRGBA{28, 31, 36, 255}, color.NRGBA{35, 39, 46, 255})

	composite := func(src *image.NRGBA, dx, dy int) {
		if src == nil {
			return
		}
		b := src.Bounds()
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				sc := src.NRGBAAt(b.Min.X+x, b.Min.Y+y)
				if sc.A == 0 {
					continue
				}
				tx, ty := dx+x, dy+y
				if tx < 0 || tx >= W || ty < 0 || ty >= H {
					continue
				}
				dc := canvas.NRGBAAt(tx, ty)
				a := float64(sc.A) / 255.0
				ia := 1.0 - a
				canvas.SetNRGBA(tx, ty, color.NRGBA{
					R: clampU8(float64(sc.R)*a + float64(dc.R)*ia),
					G: clampU8(float64(sc.G)*a + float64(dc.G)*ia),
					B: clampU8(float64(sc.B)*a + float64(dc.B)*ia),
					A: 255,
				})
			}
		}
	}

	drawRow := func(baseY int) {
		// Left: ICNS 256px (ic08) + 128px (ic07)
		composite(icnsMap["ic08"], 24, baseY+27)
		composite(icnsMap["ic07"], 300, baseY+91)
		// Middle: ICO 256px (PNG)
		composite(icoMap[256], 456, baseY+27)
		// Right: ICO 64, 48, 32, 24, 16 (32-bit BGRA DIBs decoded directly from binary!)
		composite(icoMap[64], 736, baseY+123)
		composite(icoMap[48], 816, baseY+131)
		composite(icoMap[32], 880, baseY+139)
		composite(icoMap[24], 928, baseY+143)
		composite(icoMap[16], 968, baseY+147)
	}
	drawRow(0)
	drawRow(H / 2)

	return writePNG(outPath, canvas)
}
