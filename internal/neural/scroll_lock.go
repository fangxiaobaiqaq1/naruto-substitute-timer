package neural

import (
	"image"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"

	xdraw "golang.org/x/image/draw"

	"narutotimer/internal/detect"
)

// ScrollIconMatcher identifies the left/right carried scrolls directly from the
// clean VS / ninja-swap screen (< 0.3 ms pure Go, zero ONNX overhead).
// Once locked, in-fight M2 scroll detections are hard-gated to only the locked
// scrolls, eliminating false positives from unrelated scroll classes.
type ScrollIconMatcher struct {
	entries []scrollTemplate
}

type scrollTemplate struct {
	Name string
	CN   string
	Vec  []float32 // L2-normalized circular 24x24 RGB template vector
}

type ScrollMatch struct {
	Matched bool
	Name    string
	CN      string
	Score   float32
	Margin  float32
}

// LoadScrollIconMatcher loads clean 64x64 PNG icons from dir (e.g. models/scroll_icons/).
func LoadScrollIconMatcher(dir string) *ScrollIconMatcher {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	cnByName := make(map[string]string, len(DefaultBattleClasses))
	for _, c := range DefaultBattleClasses {
		cnByName[c.Name] = c.CN
	}
	var list []scrollTemplate
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".png") {
			continue
		}
		name := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		img, _, err := image.Decode(f)
		_ = f.Close()
		if err != nil {
			continue
		}
		vec := extractCircularIconVec(img, img.Bounds(), 0.16)
		if len(vec) == 0 {
			continue
		}
		cn := cnByName[name]
		if cn == "" {
			cn = name
		}
		list = append(list, scrollTemplate{Name: name, CN: cn, Vec: vec})
	}
	if len(list) == 0 {
		return nil
	}
	return &ScrollIconMatcher{entries: list}
}

// MatchVSScreen crops the fixed left/right circular scroll icons on the VS /
// ninja-swap screen (edge-anchored in 1600x900 HUD coordinates) and returns both matches.
func (m *ScrollIconMatcher) MatchVSScreen(img image.Image) (left, right ScrollMatch) {
	if m == nil || len(m.entries) == 0 || img == nil {
		return
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 160 || h < 90 {
		return
	}
	ca := detect.ComputeContentArea(w, h, detect.ModeAuto)
	ca.X += b.Min.X
	ca.Y += b.Min.Y

	// Pixel-verified VS screen scroll icon boxes in 1600x900 HUD space:
	// Left center (170, 456), Right center (1452, 456), half-size 38px.
	// Tiny 3x3 shift search (±3 HUD px) absorbs 720p/1080p/2K rounding while staying <0.5ms.
	left = m.matchHUDCentered(img, ca, b, 170, 456, 38, "left")
	right = m.matchHUDCentered(img, ca, b, 1452, 456, 38, "right")
	return
}

func (m *ScrollIconMatcher) matchHUDCentered(img image.Image, ca detect.ContentArea, bounds image.Rectangle, cx, cy, rad float64, edge string) ScrollMatch {
	bestPerTpl := make([]float32, len(m.entries))
	for i := range bestPerTpl {
		bestPerTpl[i] = -2
	}
	for _, dx := range []float64{-3, 0, 3} {
		for _, dy := range []float64{-3, 0, 3} {
			p0 := ca.MapHUDPixel(cx+dx-rad, cy+dy-rad, edge, detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			p1 := ca.MapHUDPixel(cx+dx+rad, cy+dy+rad, edge, detect.HUDReferenceWidth, detect.HUDReferenceHeight)
			rect := clampRect(image.Rectangle{Min: p0, Max: p1}, bounds)
			if rect.Empty() {
				continue
			}
			q := extractCircularIconVec(img, rect, 0.10)
			if len(q) == 0 {
				continue
			}
			for i, tpl := range m.entries {
				var dot float32
				for j := range q {
					dot += q[j] * tpl.Vec[j]
				}
				if dot > bestPerTpl[i] {
					bestPerTpl[i] = dot
				}
			}
		}
	}
	bestIdx := -1
	bestScore := float32(-2)
	secondScore := float32(-2)
	for i, sc := range bestPerTpl {
		if sc > bestScore {
			secondScore = bestScore
			bestScore = sc
			bestIdx = i
		} else if sc > secondScore {
			secondScore = sc
		}
	}
	if bestIdx < 0 {
		return ScrollMatch{}
	}
	margin := bestScore - secondScore
	// Strict gate verified on real VS frames (~0.89-0.94) vs exclusive scrolls (<0.30) & fight frames (<0.55).
	matched := bestScore >= 0.72 && margin >= 0.08
	return ScrollMatch{
		Matched: matched,
		Name:    m.entries[bestIdx].Name,
		CN:      m.entries[bestIdx].CN,
		Score:   bestScore,
		Margin:  margin,
	}
}

// extractCircularIconVec trims outer ring border (innerCrop fraction on each side),
// resizes to 24x24, and extracts zero-mean L2-normalized RGB pixels inside the inner circle.
func extractCircularIconVec(src image.Image, rect image.Rectangle, innerCrop float64) []float32 {
	const sz = 24
	w, h := rect.Dx(), rect.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	if innerCrop > 0 {
		minDim := w
		if h < minDim {
			minDim = h
		}
		m := int(math.Round(float64(minDim) * innerCrop))
		if w > 2*m+4 && h > 2*m+4 {
			rect = image.Rect(rect.Min.X+m, rect.Min.Y+m, rect.Max.X-m, rect.Max.Y-m)
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, sz, sz))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, rect, xdraw.Src, nil)

	var vec []float32
	var sum float64
	for y := 0; y < sz; y++ {
		dy := float64(y) - 11.5
		for x := 0; x < sz; x++ {
			dx := float64(x) - 11.5
			if dx*dx+dy*dy > 10.5*10.5 {
				continue
			}
			off := y*dst.Stride + x*4
			r := float32(dst.Pix[off]) / 255.0
			g := float32(dst.Pix[off+1]) / 255.0
			b := float32(dst.Pix[off+2]) / 255.0
			vec = append(vec, r, g, b)
			sum += float64(r) + float64(g) + float64(b)
		}
	}
	if len(vec) == 0 {
		return nil
	}
	mean := float32(sum / float64(len(vec)))
	var norm2 float64
	for i := range vec {
		vec[i] -= mean
		norm2 += float64(vec[i]) * float64(vec[i])
	}
	if norm2 < 1e-6 {
		return nil
	}
	inv := float32(1.0 / math.Sqrt(norm2))
	for i := range vec {
		vec[i] *= inv
	}
	return vec
}
