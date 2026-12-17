package rgb

import (
	"image"
	"math"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/detect"
	"narutotimer/internal/engine"
	"narutotimer/internal/ninja"
	"narutotimer/internal/safego"
)

// parallelSides lets tests compare concurrent side/profile sampling against
// the original sequential order.
var parallelSides = true

func (e *Engine) specialPositions(img *image.RGBA, positions []detect.BeadPosition, area detect.ContentArea) ([]detect.BeadPosition, [2]ninja.Readout) {
	return e.specialPositionsFor("camp", img, positions, area)
}

func (e *Engine) specialPositionsFor(profile string, img *image.RGBA, positions []detect.BeadPosition, area detect.ContentArea) ([]detect.BeadPosition, [2]ninja.Readout) {
	return e.specialPositionsForAt(profile, img, positions, area, time.Now())
}

func (e *Engine) specialPositionsForAt(profile string, img *image.RGBA, positions []detect.BeadPosition, area detect.ContentArea, at time.Time) ([]detect.BeadPosition, [2]ninja.Readout) {
	rows, identified, _ := e.specialRowsAt(profile, img, positions, area, at)
	return rows, identified
}

// specialRowsAt also returns each side's name/portrait regions and portrait
// box (frame geometry).
func (e *Engine) specialRowsAt(profile string, img *image.RGBA, positions []detect.BeadPosition, area detect.ContentArea, at time.Time) ([]detect.BeadPosition, [2]ninja.Readout, [2]engine.SideGeometry) {
	profileIndex := 0
	if profile == "duel" {
		profileIndex = 1
	}
	var identified [2]ninja.Readout
	var rows [2][]detect.BeadPosition
	var geometry [2]engine.SideGeometry
	// Caller (AnalyzeAt) holds e.mu when sampling live frames; read e.prefer without re-locking.
	skipClassic := e.skipClassicAvatars.Load() && (e.prefer == "camp" || e.prefer == "duel")
	// Each side touches only its own trackers and its own result slots; the
	// shared Reader and catalog are safe for concurrent tracker calls.
	side := func(index int, name string) {
		var row []detect.BeadPosition
		for _, p := range positions {
			if p.Side == name {
				row = append(row, p)
			}
		}
		if len(row) >= 2 {
			// Stored name strips use the 960-wide HUD reference. Individual
			// integer-rounded bean centers may alternate 15/16px; their first
			// interval must not accidentally stretch all of the name lettering.
			// Use the same fitted HUD scale as the centers and sampling cores.
			scale := detect.RowHUDScale(row, area, 960, 540)
			first := image.Pt(row[0].X, row[0].Y)
			cal := row[0].Cal
			nameROI, avatarROI, avatarScale := ninja.NameRegion(first, scale, index == 0), ninja.AvatarRegion(first, scale, index == 0), scale
			tracker, avatar := &e.nameTracker[profileIndex][index], &e.avatarTracker[profileIndex][index]
			if cal != nil && cal.Portrait() {
				// A drawn portrait box wins over the bead-derived window.
				avatarROI, avatarScale = ninja.AvatarRegionFromBox(cal.Avatar.X, cal.Avatar.Y, cal.Avatar.W, cal.Avatar.H, index == 0)
			}
			if !skipClassic {
				if cal != nil {
					identified[index] = tracker.ReadCalibrated(e.names, avatar, img, nameROI, avatarROI, scale, avatarScale, index == 1, at)
				} else {
					identified[index] = tracker.ReadWithAvatar(e.names, avatar, img, nameROI, avatarROI, scale, at)
				}
			}
			geometry[index] = regionGeometry(img.Bounds(), nameROI, avatarROI, avatarScale, index == 0)
			// Only a recognized six-slot NAME permits usable slots five and six.
			// A brief label gap retains six UNKNOWN placeholders, never extra votes.
			if len(row) == 4 && identified[index].Slots == 6 {
				// Extend the calibrated pitch in its own 1600x900 units, not
				// the old 1920-wide 30px constant (which skips slots 5/6).
				last := row[len(row)-1]
				dx := (last.LX - row[0].LX) / float64(len(row)-1)
				dy := (last.LY - row[0].LY) / float64(len(row)-1)
				xOffset := 0
				if !cal.Beads() {
					xOffset = row[0].X - area.MapHUDPixel(row[0].LX, row[0].LY, name, detect.HUDReferenceWidth, detect.HUDReferenceHeight).X
				}
				for i := 4; i < 6; i++ {
					lx, ly := row[0].LX+float64(i)*dx, row[0].LY+float64(i)*dy
					var mapped image.Point
					if cal.Beads() {
						// Calibrated rows extrapolate their own pixel pitch.
						mapped = cal.Map(lx, ly)
					} else {
						mapped = area.MapHUDPixel(lx, ly, name, detect.HUDReferenceWidth, detect.HUDReferenceHeight)
						mapped.X += xOffset
					}
					row = append(row, detect.BeadPosition{Bead: detect.Bead{Side: name, Idx: i, LX: lx, LY: ly}, X: mapped.X, Y: mapped.Y, Cal: cal})
				}
			}
			// Some exact variants have an extra energy bar above their ordinary
			// colored beans. Shift only a name-verified row (or its bounded
			// geometry hint), after name search so its ROI cannot drift on
			// subsequent frames. This applies to Sasuke Xiayin and Minato Kyubi.
			if offset := identified[index].RowOffsetY; offset != 0 {
				for i := range row {
					row[i].LY += offset * detect.HUDReferenceHeight / 540
					if cal.Beads() {
						row[i].Y = cal.Map(row[i].LX, row[i].LY).Y
					} else {
						row[i].Y = area.MapHUDPixel(row[i].LX, row[i].LY, name, detect.HUDReferenceWidth, detect.HUDReferenceHeight).Y
					}
				}
			}
		}
		rows[index] = row
	}
	if parallelSides {
		var wg safego.Group
		wg.Go(func() { side(1, "right") })
		wg.Run(func() { side(0, "left") })
		wg.Wait()
	} else {
		side(0, "left")
		side(1, "right")
	}
	return append(rows[0], rows[1]...), identified, geometry
}

// regionGeometry is a side's search regions and the portrait box that
// reproduces its window.
func regionGeometry(frame, nameROI, avatarROI image.Rectangle, avatarScale float64, left bool) engine.SideGeometry {
	g := engine.SideGeometry{NameROI: nameROI, AvatarROI: avatarROI}
	if !avatarROI.Empty() && avatarScale > 0 && !frame.Empty() {
		x, y, w, h := ninja.AvatarBoxFromRegion(avatarROI, avatarScale, left)
		g.AvatarBox = fraction(x, y, w, h, frame)
	}
	return g
}

// fraction is a pixel box as fractions of frame.
func fraction(x, y, w, h float64, frame image.Rectangle) config.NormalizedRect {
	fw, fh := float64(frame.Dx()), float64(frame.Dy())
	return config.NormalizedRect{X: (x - float64(frame.Min.X)) / fw, Y: (y - float64(frame.Min.Y)) / fh, Width: w / fw, Height: h / fh}
}

// completeGeometry adds the sampled centres and, on a configured layout, the
// default bead boxes of the layout rows (before identity offsets) that also
// reproduce the rows derived from them (special: identity drop, slots 5/6).
func completeGeometry(sides [2]engine.SideGeometry, layout *engine.ConfiguredLayout, profile string, img *image.RGBA, area detect.ContentArea, positions, special []detect.BeadPosition, beads []engine.BeadInfo) [2]engine.SideGeometry {
	for i, name := range [2]string{"left", "right"} {
		if layout != nil {
			var row, derived []detect.BeadPosition
			for _, p := range positions {
				if p.Side == name {
					row = append(row, p)
				}
			}
			for _, p := range special {
				if p.Side == name {
					derived = append(derived, p)
				}
			}
			sides[i].BeadBox, _ = layout.DefaultBeadBox(profile, row, img.Bounds(), area, derived...)
		}
		for _, b := range beads {
			if len(b.Label) > 0 && b.Label[0] == "LR"[i] {
				sides[i].Beads = append(sides[i].Beads, image.Pt(b.X, b.Y))
			}
		}
	}
	return sides
}

func applyNames(res *engine.Result, readouts [2]ninja.Readout) {
	res.LeftNinja, res.RightNinja = readouts[0].Name, readouts[1].Name
	for _, b := range res.Beads {
		if len(b.Label) > 0 && b.Label[0] == 'L' {
			res.LeftSlots++
		} else if len(b.Label) > 0 && b.Label[0] == 'R' {
			res.RightSlots++
		}
	}
}

// energyGaugeBand is the unidentified energy-gauge signature on the default
// row: a THIN gold band through every slot center (not gold 4px@540 above and
// below, unlike real gold diamonds or a broad wash) that runs unbroken from
// slot to slot (gold at every quarter of each interval). Blank cores alone are
// no band: gold diamonds sampled near their tips (a box misdrawn by a few
// pixels) are thin and unreadable there too, but leave a gap of about a third
// of the pitch between two diamonds. It only permits a re-read; never a vote.
func energyGaugeBand(img *image.RGBA, row []detect.BeadPosition, area detect.ContentArea) bool {
	gold := func(x, y int) bool {
		if !image.Pt(x, y).In(img.Bounds()) {
			return false
		}
		c := img.RGBAAt(x, y)
		r, g, b := int(c.R), int(c.G), int(c.B)
		return r >= 190 && g >= 110 && r-b >= 80 && g-b >= 70
	}
	d := max(2, int(math.Round(4*detect.RowHUDScale(row, area, 960, 540))))
	for i, p := range row {
		if !gold(p.X, p.Y) || gold(p.X, p.Y-d) || gold(p.X, p.Y+d) {
			return false
		}
		if i == 0 {
			continue
		}
		q := row[i-1]
		for k := 1; k < 4; k++ {
			if !gold(q.X+(p.X-q.X)*k/4, q.Y+(p.Y-q.Y)*k/4) {
				return false
			}
		}
	}
	return len(row) > 0
}

func specialPixel(palette ninja.Palette, r, g, b int) detect.BeadState {
	switch palette {
	case ninja.Warm:
		// Six-slot end flares become pale yellow when scaled, while retaining
		// clear yellow chroma. Do not require a saturated-red center in that slot.
		if r >= 225 && g >= 175 && r-b >= 55 && g-b >= 45 {
			return detect.StateLight
		}
		if r >= 145 && r-g >= 50 && r-b >= 45 {
			return detect.StateLight
		}
		// Yellow/gold and blue continue through the ordinary calibrated path.
	case ninja.Purple:
		if r >= 100 && b >= 165 && r-g >= 40 && b-g >= 55 {
			return detect.StateLight
		}
		if r >= 200 && b >= 225 && b-g >= 25 && r-g >= 15 {
			return detect.StateLight
		}
		if r <= 85 && g <= 55 && b <= 125 && b-r >= 10 && b-g >= 15 {
			return detect.StateDark
		}
	case ninja.Red:
		if r >= 130 && r-g >= 65 && r-b >= 55 {
			return detect.StateLight
		}
		// 烬影绝踪 empty cores reach R≈100 but retain almost zero G/B.
		// Keep the brighter/desaturated transition and red rims unknown.
		if ((r <= 85 && g <= 50 && b <= 55) || (r <= 110 && g <= 15 && b <= 15)) && r-g >= 12 && r-b >= 12 {
			return detect.StateDark
		}
	}
	return detect.StateUnknown
}

// A broad colored wash is not a row of beans. Strong special-color pixels
// above AND below the body must be treated as obscured rather than six votes.
func specialWash(img *image.RGBA, p detect.BeadPosition, palette ninja.Palette, guard int) bool {
	if palette == "" {
		return false
	}
	for _, dy := range []int{-guard, guard} {
		point := image.Pt(p.X, p.Y+dy)
		if !point.In(img.Bounds()) {
			return false
		}
		c := img.RGBAAt(point.X, point.Y)
		if specialPixel(palette, int(c.R), int(c.G), int(c.B)) != detect.StateLight {
			return false
		}
	}
	if palette == ninja.Red && isolatedRedHalo(img, p, guard) {
		return false
	}
	return true
}

// Read only the lower portion of this calibrated body, without moving the core
// to a brighter pixel. Empty red beans have dim shoulders even during rim glow.
func redLowerBody(img *image.RGBA, p detect.BeadPosition, w, h int) bool {
	red, total := 0, 0
	for dy := h/2 + 1; dy <= h; dy++ {
		for _, dx := range []int{-max(1, w/3), 0, max(1, w/3)} {
			point := image.Pt(p.X+dx, p.Y+dy)
			if !point.In(img.Bounds()) {
				return false
			}
			c := img.RGBAAt(point.X, point.Y)
			total++
			if specialPixel(ninja.Red, int(c.R), int(c.G), int(c.B)) == detect.StateLight {
				red++
			}
		}
	}
	return total > 0 && red*3 >= total*2
}

// A red health bar above and this skin's short halo below may trip the normal
// wash guard. Accept that case only with a distinct core against BOTH slot gaps
// and a halo that has already faded further below. A flat red/white band still
// fails; this never enlarges the sample core or relaxes ordinary/purple skins.
func isolatedRedHalo(img *image.RGBA, p detect.BeadPosition, guard int) bool {
	far := image.Pt(p.X, p.Y+2*guard)
	if !far.In(img.Bounds()) {
		return false
	}
	c := img.RGBAAt(far.X, far.Y)
	if specialPixel(ninja.Red, int(c.R), int(c.G), int(c.B)) == detect.StateLight {
		return false
	}
	radius := max(1, guard/8)
	chromaLight := func(x, y int) (float64, bool) {
		sum, n := 0, 0
		for dx := -radius; dx <= radius; dx++ {
			point := image.Pt(x+dx, y)
			if !point.In(img.Bounds()) {
				return 0, false
			}
			c := img.RGBAAt(point.X, point.Y)
			// R is saturated across the halo; G+B distinguishes the hot body.
			sum += int(c.G) + int(c.B)
			n++
		}
		return float64(sum) / float64(n), true
	}
	gap := max(2, int(math.Round(float64(guard)*.75)))
	halfBody, consecutive := max(2, guard*3/8), 0
	// The glint travels horizontally across the midpoint. Verify the bounded
	// body's shape on two adjacent scanlines instead of treating one bright gap
	// at the midpoint as proof that the entire body is an obscuring wash.
	for y := p.Y - halfBody; y <= p.Y+halfBody; y++ {
		core, ok := chromaLight(p.X, y)
		left, leftOK := chromaLight(p.X-gap, y)
		right, rightOK := chromaLight(p.X+gap, y)
		if ok && leftOK && rightOK && core-max(left, right) >= 32 {
			consecutive++
			if consecutive >= 2 {
				return true
			}
		} else {
			consecutive = 0
		}
	}
	return false
}
