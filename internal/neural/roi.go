package neural

import (
	"image"
	"image/color"
	"math"

	xdraw "golang.org/x/image/draw"

	"narutotimer/internal/config"
	"narutotimer/internal/detect"
	"narutotimer/internal/engine"
)

// FrameROIs holds pixel-space bounding boxes resolved for a single frame of any
// resolution (16:9, 21:9 ultrawide, 4:3/16:10 tablet, letterboxed, or user-calibrated).
type FrameROIs struct {
	Source          string // "geometry" or "hud-fallback"
	LeftBeadRect    image.Rectangle
	RightBeadRect   image.Rectangle
	LeftAvatarRect  image.Rectangle
	RightAvatarRect image.Rectangle
}

// ResolveFrameROIs maps per-frame engine geometry (including user region calibration)
// into exact training-aligned pixel crops for M1 v3 (192x64 asymmetric ROI:
// inner=0.15, outer=0.65, top=0.25, bottom=1.05 around unshifted 0px 4-slot DefaultBeadBox,
// giving full unclipped coverage of 9px/13px energy-bar beads AND all 6 Hashirama slots)
// and M3 (padX=0.05, padY=0.05).
// When engine geometry is unavailable, falls back to edge-anchored 1600x900 HUD space.
func ResolveFrameROIs(img image.Image, geom [2]engine.SideGeometry) FrameROIs {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	var out FrameROIs
	if w <= 0 || h <= 0 {
		return out
	}

	hasGeom := false
	if r := normRectToPxPaddedAsym(geom[0].BeadBox, b, 0.15, 0.25, 0.65, 1.05); !r.Empty() {
		out.LeftBeadRect = r
		hasGeom = true
	}
	if r := normRectToPxPaddedAsym(geom[1].BeadBox, b, 0.65, 0.25, 0.15, 1.05); !r.Empty() {
		out.RightBeadRect = r
		hasGeom = true
	}
	if r := normRectToPxPadded(geom[0].AvatarBox, b, 0.05, 0.05); !r.Empty() {
		out.LeftAvatarRect = r
		hasGeom = true
	} else if r := padRect(geom[0].AvatarROI, b, 0.05, 0.05); !r.Empty() {
		out.LeftAvatarRect = r
		hasGeom = true
	}
	if r := normRectToPxPadded(geom[1].AvatarBox, b, 0.05, 0.05); !r.Empty() {
		out.RightAvatarRect = r
		hasGeom = true
	} else if r := padRect(geom[1].AvatarROI, b, 0.05, 0.05); !r.Empty() {
		out.RightAvatarRect = r
		hasGeom = true
	}

	if hasGeom {
		out.Source = "geometry"
	} else {
		out.Source = "hud-fallback"
	}

	// Fill any missing rect with edge-anchored 1600x900 HUD space so arbitrary
	// aspect ratios (ultrawide / tablet / letterbox) still map accurately.
	if out.LeftBeadRect.Empty() || out.RightBeadRect.Empty() || out.LeftAvatarRect.Empty() || out.RightAvatarRect.Empty() {
		ca := detect.ComputeContentArea(w, h, detect.ModeAuto)
		ca.X += b.Min.X
		ca.Y += b.Min.Y
		if out.LeftBeadRect.Empty() {
			p0 := ca.MapHUDPixel(128, 82, "left", detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			p1 := ca.MapHUDPixel(308, 140, "left", detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			out.LeftBeadRect = clampRect(image.Rectangle{Min: p0, Max: p1}, b)
		}
		if out.RightBeadRect.Empty() {
			p0 := ca.MapHUDPixel(1292, 82, "right", detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			p1 := ca.MapHUDPixel(1472, 140, "right", detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			out.RightBeadRect = clampRect(image.Rectangle{Min: p0, Max: p1}, b)
		}
		if out.LeftAvatarRect.Empty() {
			p0 := ca.MapHUDPixel(44, 24, "left", detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			p1 := ca.MapHUDPixel(132, 112, "left", detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			out.LeftAvatarRect = clampRect(image.Rectangle{Min: p0, Max: p1}, b)
		}
		if out.RightAvatarRect.Empty() {
			p0 := ca.MapHUDPixel(1468, 24, "right", detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			p1 := ca.MapHUDPixel(1556, 112, "right", detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			out.RightAvatarRect = clampRect(image.Rectangle{Min: p0, Max: p1}, b)
		}
	}

	return out
}

func normRectToPxPadded(nr config.NormalizedRect, bounds image.Rectangle, padX, padY float64) image.Rectangle {
	return normRectToPxPaddedAsym(nr, bounds, padX, padY, padX, padY)
}

func normRectToPxPaddedAsym(nr config.NormalizedRect, bounds image.Rectangle, padL, padT, padR, padB float64) image.Rectangle {
	if nr.Width <= 0 || nr.Height <= 0 {
		return image.Rectangle{}
	}
	w, h := float64(bounds.Dx()), float64(bounds.Dy())
	raw := image.Rect(
		bounds.Min.X+int(math.Round(nr.X*w)),
		bounds.Min.Y+int(math.Round(nr.Y*h)),
		bounds.Min.X+int(math.Round((nr.X+nr.Width)*w)),
		bounds.Min.Y+int(math.Round((nr.Y+nr.Height)*h)),
	)
	return padRectAsym(raw, bounds, padL, padT, padR, padB)
}

func padRect(r, bounds image.Rectangle, padX, padY float64) image.Rectangle {
	return padRectAsym(r, bounds, padX, padY, padX, padY)
}

func padRectAsym(r, bounds image.Rectangle, padL, padT, padR, padB float64) image.Rectangle {
	if r.Empty() {
		return image.Rectangle{}
	}
	rw, rh := float64(r.Dx()), float64(r.Dy())
	return clampRect(image.Rect(
		r.Min.X-int(math.Round(rw*padL)),
		r.Min.Y-int(math.Round(rh*padT)),
		r.Max.X+int(math.Round(rw*padR)),
		r.Max.Y+int(math.Round(rh*padB)),
	), bounds)
}

func clampRect(r, bounds image.Rectangle) image.Rectangle {
	out := r.Intersect(bounds)
	if out.Dx() < 2 || out.Dy() < 2 {
		return image.Rectangle{}
	}
	return out
}

// CropRGBUint8 resizes rect from src into an interleaved HWC RGB uint8 slice (outW*outH*3),
// optionally flipping horizontally and applying normalized anti-shortcut masks.
// Used for ultra-fast binary IPC to the isolated neural worker subprocess.
func CropRGBUint8(src image.Image, rect image.Rectangle, outW, outH int, flipH bool, masks [][4]float64) []byte {
	return CropRGBUint8Into(nil, src, rect, outW, outH, flipH, masks)
}

// CropRGBUint8Into writes the resized HWC RGB uint8 crop into dst (reusing its backing array
// when large enough). For *image.RGBA sources (the live capture path), it performs a direct
// single-pass fixed-point bilinear sample touching ONLY the outW*outH output coordinates
// (up to 135x less memory bandwidth than 2-pass xdraw.BiLinear on 1080p full frames).
func CropRGBUint8Into(dst []byte, src image.Image, rect image.Rectangle, outW, outH int, flipH bool, masks [][4]float64) []byte {
	need := outW * outH * 3
	if cap(dst) < need {
		dst = make([]byte, need)
	} else {
		dst = dst[:need]
	}
	if outW <= 0 || outH <= 0 || src == nil || rect.Empty() {
		clear(dst)
		return dst
	}

	if rgba, ok := src.(*image.RGBA); ok {
		fastCropRGBABilinear(dst, rgba, rect, outW, outH, flipH)
		applyMasksRGBUint8(dst, outW, outH, masks)
		return dst
	}

	resized := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.BiLinear.Scale(resized, resized.Bounds(), src, rect, xdraw.Src, nil)
	pos := 0
	for y := 0; y < outH; y++ {
		rowOff := y * resized.Stride
		for x := 0; x < outW; x++ {
			sx := x
			if flipH {
				sx = outW - 1 - x
			}
			px := rowOff + sx*4
			dst[pos] = resized.Pix[px]
			dst[pos+1] = resized.Pix[px+1]
			dst[pos+2] = resized.Pix[px+2]
			pos += 3
		}
	}
	applyMasksRGBUint8(dst, outW, outH, masks)
	return dst
}

// fastCropRGBABilinear performs single-pass 16-bit fixed-point bilinear interpolation
// directly from rgba into interleaved HWC RGB uint8 dst, with optional horizontal flip.
func fastCropRGBABilinear(dst []byte, rgba *image.RGBA, rect image.Rectangle, outW, outH int, flipH bool) {
	b := rgba.Bounds()
	r := rect.Intersect(b)
	if r.Empty() {
		clear(dst)
		return
	}
	srcW := r.Dx()
	srcH := r.Dy()
	minX := r.Min.X - b.Min.X
	minY := r.Min.Y - b.Min.Y
	maxX := minX + srcW - 1
	maxY := minY + srcH - 1
	stride := rgba.Stride
	pix := rgba.Pix

	// Precompute X offsets and weights (stack-allocated for common sizes <= 512).
	var x0Stack, x1Stack, wxStack [512]int
	var x0Arr, x1Arr, wxArr []int
	if outW <= len(x0Stack) {
		x0Arr, x1Arr, wxArr = x0Stack[:outW], x1Stack[:outW], wxStack[:outW]
	} else {
		x0Arr = make([]int, outW)
		x1Arr = make([]int, outW)
		wxArr = make([]int, outW)
	}
	scaleX := float64(srcW) / float64(outW)
	scaleY := float64(srcH) / float64(outH)
	for dx := 0; dx < outW; dx++ {
		ox := dx
		if flipH {
			ox = outW - 1 - dx
		}
		fx := (float64(ox)+0.5)*scaleX - 0.5
		if fx < 0 {
			fx = 0
		} else if lim := float64(srcW - 1); fx > lim {
			fx = lim
		}
		ix := int(fx)
		wx := int((fx - float64(ix)) * 256.0)
		ix0 := minX + ix
		ix1 := ix0 + 1
		if ix1 > maxX {
			ix1 = maxX
		}
		x0Arr[dx] = ix0 * 4
		x1Arr[dx] = ix1 * 4
		wxArr[dx] = wx
	}

	pos := 0
	for dy := 0; dy < outH; dy++ {
		fy := (float64(dy)+0.5)*scaleY - 0.5
		if fy < 0 {
			fy = 0
		} else if lim := float64(srcH - 1); fy > lim {
			fy = lim
		}
		iy := int(fy)
		wy := int((fy - float64(iy)) * 256.0)
		iwy := 256 - wy
		iy0 := minY + iy
		iy1 := iy0 + 1
		if iy1 > maxY {
			iy1 = maxY
		}
		row0 := pix[iy0*stride:]
		row1 := pix[iy1*stride:]
		for dx := 0; dx < outW; dx++ {
			o0 := x0Arr[dx]
			o1 := x1Arr[dx]
			wx := wxArr[dx]
			iwx := 256 - wx

			w00 := iwx * iwy
			w10 := wx * iwy
			w01 := iwx * wy
			w11 := wx * wy

			p00 := row0[o0 : o0+3 : o0+3]
			p10 := row0[o1 : o1+3 : o1+3]
			p01 := row1[o0 : o0+3 : o0+3]
			p11 := row1[o1 : o1+3 : o1+3]

			dst[pos] = byte((w00*int(p00[0]) + w10*int(p10[0]) + w01*int(p01[0]) + w11*int(p11[0]) + 32768) >> 16)
			dst[pos+1] = byte((w00*int(p00[1]) + w10*int(p10[1]) + w01*int(p01[1]) + w11*int(p11[1]) + 32768) >> 16)
			dst[pos+2] = byte((w00*int(p00[2]) + w10*int(p10[2]) + w01*int(p01[2]) + w11*int(p11[2]) + 32768) >> 16)
			pos += 3
		}
	}
}

func applyMasksRGBUint8(dst []byte, outW, outH int, masks [][4]float64) {
	if len(masks) == 0 {
		return
	}
	for _, m := range masks {
		x0 := max(0, int(math.Round(m[0]*float64(outW))))
		y0 := max(0, int(math.Round(m[1]*float64(outH))))
		x1 := min(outW, int(math.Round(m[2]*float64(outW))))
		y1 := min(outH, int(math.Round(m[3]*float64(outH))))
		for y := y0; y < y1; y++ {
			off := (y*outW + x0) * 3
			end := (y*outW + x1) * 3
			clear(dst[off:end])
		}
	}
}

// RGBUint8ToNCHWFloat32 converts an interleaved HWC RGB uint8 slice into NCHW float32 in [0, 1].
func RGBUint8ToNCHWFloat32(rgb []byte, w, h int) []float32 {
	return RGBUint8ToNCHWFloat32Into(nil, rgb, w, h)
}

// RGBUint8ToNCHWFloat32Into writes an NCHW float32 tensor in [0, 1] into dst (reusing backing array).
func RGBUint8ToNCHWFloat32Into(dst []float32, rgb []byte, w, h int) []float32 {
	plane := w * h
	if len(rgb) < plane*3 {
		return nil
	}
	need := 3 * plane
	if cap(dst) < need {
		dst = make([]float32, need)
	} else {
		dst = dst[:need]
	}
	const inv255 = float32(1.0 / 255.0)
	rPlane := dst[0:plane]
	gPlane := dst[plane : 2*plane]
	bPlane := dst[2*plane : 3*plane]
	for i := 0; i < plane; i++ {
		o := i * 3
		rPlane[i] = float32(rgb[o]) * inv255
		gPlane[i] = float32(rgb[o+1]) * inv255
		bPlane[i] = float32(rgb[o+2]) * inv255
	}
	return dst
}

// RenderAnnotatedPreview downscales src to maxW wide and draws M1/M3 ROI frames
// and M2 battle event detections for the live AI Shadow Monitor preview.
func RenderAnnotatedPreview(src *image.RGBA, maxW int, rois FrameROIs, hits []BattleDetection) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	b := src.Bounds()
	outW, outH := b.Dx(), b.Dy()
	if maxW > 0 && outW > maxW {
		outH = max(1, outH*maxW/outW)
		outW = maxW
	}
	dst := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)

	sx := float64(outW) / float64(b.Dx())
	sy := float64(outH) / float64(b.Dy())
	scaleRect := func(r image.Rectangle) image.Rectangle {
		if r.Empty() {
			return image.Rectangle{}
		}
		return image.Rect(
			int(math.Round(float64(r.Min.X-b.Min.X)*sx)),
			int(math.Round(float64(r.Min.Y-b.Min.Y)*sy)),
			int(math.Round(float64(r.Max.X-b.Min.X)*sx)),
			int(math.Round(float64(r.Max.Y-b.Min.Y)*sy)),
		)
	}

	// Draw M1 bead strips (cyan) and M3 avatars (sky blue) so resolution alignment is visible at a glance.
	cyan := color.RGBA{R: 56, G: 210, B: 255, A: 255}
	sky := color.RGBA{R: 120, G: 170, B: 255, A: 255}
	drawBox(dst, scaleRect(rois.LeftBeadRect), cyan, 1)
	drawBox(dst, scaleRect(rois.RightBeadRect), cyan, 1)
	drawBox(dst, scaleRect(rois.LeftAvatarRect), sky, 1)
	drawBox(dst, scaleRect(rois.RightAvatarRect), sky, 1)

	// Draw M2 battle detections (416x416 coords -> preview coords).
	bxScale := float64(outW) / 416.0
	byScale := float64(outH) / 416.0
	for _, h := range hits {
		c := color.RGBA{R: 74, G: 222, B: 128, A: 255} // green for substitute
		switch h.Class.Group {
		case "scroll":
			c = color.RGBA{R: 251, G: 191, B: 36, A: 255} // amber for scroll
		case "summon":
			c = color.RGBA{R: 244, G: 114, B: 182, A: 255} // pink for summon
		}
		r := image.Rect(
			int(math.Round(float64(h.Box[0])*bxScale)),
			int(math.Round(float64(h.Box[1])*byScale)),
			int(math.Round(float64(h.Box[2])*bxScale)),
			int(math.Round(float64(h.Box[3])*byScale)),
		)
		drawBox(dst, r, c, 2)
	}
	return dst
}

func drawBox(dst *image.RGBA, r image.Rectangle, c color.RGBA, thickness int) {
	if r.Empty() {
		return
	}
	b := dst.Bounds()
	r = r.Intersect(b)
	if r.Empty() {
		return
	}
	for t := 0; t < thickness; t++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			setPixel(dst, x, r.Min.Y+t, c)
			setPixel(dst, x, r.Max.Y-1-t, c)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			setPixel(dst, r.Min.X+t, y, c)
			setPixel(dst, r.Max.X-1-t, y, c)
		}
	}
}

func setPixel(dst *image.RGBA, x, y int, c color.RGBA) {
	if image.Pt(x, y).In(dst.Bounds()) {
		dst.SetRGBA(x, y, c)
	}
}
