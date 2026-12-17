// Package rgb 实现 RGBEngine：基于纯 RGB 区间判色的检测引擎。
// 配置布局使用固定菱形核心，旧校准工具保留兼容采样接口。
package rgb

import (
	"image"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/detect"
	"narutotimer/internal/engine"
	"narutotimer/internal/ninja"
	"narutotimer/internal/safego"
)

// Engine 保存同步保护的布局偏好，可并发调用。
type Engine struct {
	layout             engine.LayoutProvider
	prefer             string
	mu                 sync.Mutex
	locked             string
	vision             config.VisionConfig
	names              *ninja.Reader
	nameTracker        [2][2]ninja.Tracker
	avatarTracker      [2][2]ninja.AvatarTracker
	skipClassicAvatars atomic.Bool
}

// SetSkipClassicAvatars disables redundant classic 242-avatar & title NCC matching
// inside already-confirmed fights when the neural AI engine (M0+M1+M3) is active.
func (e *Engine) SetSkipClassicAvatars(on bool) {
	if e != nil {
		e.skipClassicAvatars.Store(on)
	}
}

func New(layout engine.LayoutProvider) *Engine {
	return NewConfigured(layout, config.Default().Vision)
}

func NewConfigured(layout engine.LayoutProvider, vision config.VisionConfig) *Engine {
	return &Engine{layout: layout, vision: vision, names: ninja.NewReader()}
}

// SetCalibration replaces the player's region calibration (engine.Calibrator).
func (e *Engine) SetCalibration(c *config.RegionCalibration) {
	if l, ok := e.layout.(engine.Calibrator); ok {
		l.SetCalibration(c)
	}
}

func (e *Engine) CalibrationRevision() uint64 {
	if l, ok := e.layout.(engine.Calibrator); ok {
		return l.CalibrationRevision()
	}
	return 0
}

// Prefer receives a template's explicit layout binding, or clears it at an end scene.
func (e *Engine) Prefer(kind string) {
	e.mu.Lock()
	e.prefer = kind
	e.locked = kind
	e.mu.Unlock()
}

// Analyze 实现 engine.Engine：RGB 区间判色 + 递增规则。
// A scene-bound profile samples only its own calibrated slots.
func (e *Engine) Analyze(img *image.RGBA) engine.Result { return e.AnalyzeAt(img, time.Now()) }

// AnalyzeAt uses acquisition time for retry scheduling so live and replay frames
// make the same name decisions, independent of analysis speed.
func (e *Engine) AnalyzeAt(img *image.RGBA, at time.Time) engine.Result {
	if at.IsZero() {
		at = time.Now()
	}
	res := engine.Result{Name: "rgb"}
	if img == nil {
		return res
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	area := detect.ComputeContentArea(w, h, e.layout.Mode())
	var calibrated *engine.ConfiguredLayout
	vision := e.vision
	if p, ok := e.layout.(*engine.ConfiguredLayout); ok {
		// One region calibration for the whole frame.
		calibrated = p.Pinned()
		var supported bool
		area, supported = p.ContentArea(img)
		if !supported {
			res.Uncertain = true
			res.Scene = "unsupported-resolution"
			return res
		}
		ref := p.ReferenceSize()
		scale := float64(detect.LogicHeight) / float64(ref.Y)
		vision.SampleWidthReferencePX *= scale
		vision.SampleHeightReferencePX *= scale
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	prefer := e.prefer
	positions := func(name string) []detect.BeadPosition {
		if calibrated != nil {
			return calibrated.PositionsInImage(name, img, area)
		}
		if p, ok := e.layout.(engine.ProfiledLayout); ok {
			return p.PositionsFor(name, w, h)
		}
		if name == "duel" {
			return detect.Layout(w, h, e.layout.Mode(), detect.DuelBeads())
		}
		return e.layout.Positions(w, h)
	}
	// sample writes only its own readout, geometry and its profile's trackers,
	// so camp and duel can run concurrently. Non-profiled layouts leave them zero.
	sample := func(name string, pos []detect.BeadPosition, readout *[2]ninja.Readout, geometry *[2]engine.SideGeometry) []engine.BeadInfo {
		if _, profiled := e.layout.(engine.ProfiledLayout); profiled {
			special, identified, sides := e.specialRowsAt(name, img, pos, area, at)
			*readout = identified
			beads := sampleCalibratedSpecial(img, special, area, vision, identified)
			*geometry = completeGeometry(sides, calibrated, name, img, area, pos, special, beads)
			return beads
		}
		return sampleLayout(img, pos)
	}
	if p, ok := e.layout.(engine.ProfiledLayout); ok {
		if manual := p.PreferredProfile(); manual == "camp" || manual == "duel" {
			prefer = manual
		}
	}
	if prefer == "camp" || prefer == "duel" {
		res.Name = "rgb-" + prefer
		res.LayoutProfile = prefer
		var readout [2]ninja.Readout
		res.Beads = sample(prefer, positions(prefer), &readout, &res.Geometry)
		applyNames(&res, readout)
		e.locked = prefer
		return res
	}
	// Layout positions are resolved here so only sampling leaves this goroutine.
	campPositions, duelPositions := positions("camp"), positions("duel")
	var camp, duel []engine.BeadInfo
	var campReadout, duelReadout [2]ninja.Readout
	var campGeometry, duelGeometry [2]engine.SideGeometry
	if parallelSides {
		// A panic on either side reaches this goroutine after both finished.
		var wg safego.Group
		wg.Go(func() { duel = sample("duel", duelPositions, &duelReadout, &duelGeometry) })
		wg.Run(func() { camp = sample("camp", campPositions, &campReadout, &campGeometry) })
		wg.Wait()
	} else {
		camp = sample("camp", campPositions, &campReadout, &campGeometry)
		duel = sample("duel", duelPositions, &duelReadout, &duelGeometry)
	}
	chosen, name := pickLayout(camp, duel)
	chosen, name = e.stickLayout(camp, duel, chosen, name)
	res.Name = "rgb-" + name
	res.LayoutProfile = name
	res.Beads = chosen
	readout, geometry := campReadout, campGeometry
	if name == "duel" {
		readout, geometry = duelReadout, duelGeometry
	}
	res.Geometry = geometry
	applyNames(&res, readout)
	return res
}

// sampleCalibrated keeps each core inside its calibrated slot. Searching for the
// brightest nearby pixel follows the cyan rim of an EMPTY bead and turns 2 into 4.
// Ambiguous cores stay unknown; sequence constraints never invent missing votes.
func sampleCalibrated(img *image.RGBA, positions []detect.BeadPosition, area detect.ContentArea, cfg config.VisionConfig) []engine.BeadInfo {
	return sampleCalibratedSpecial(img, positions, area, cfg, [2]ninja.Readout{})
}

// sampleUnverifiedSpecial reads only strong, current-frame evidence during a
// brief special-name gap. It never reuses an old count. Dark cores remain
// observable for every skin; a bright result is allowed only for a verified
// saturated purple body and still has to pass the current-frame wash guard.
func sampleUnverifiedSpecial(img *image.RGBA, p detect.BeadPosition, w, h, guard int, palette ninja.Palette) (detect.BeadState, float64) {
	if img == nil || w <= 0 || h <= 0 {
		return detect.StateUnknown, 0
	}
	dark, purple, total := 0, 0, 0
	for dy := -h / 2; dy <= h/2; dy++ {
		for dx := -w / 2; dx <= w/2; dx++ {
			if !detect.InBeadDiamond(0, 0, w, h, dx, dy) {
				continue
			}
			point := image.Pt(p.X+dx, p.Y+dy)
			if !point.In(img.Bounds()) {
				continue
			}
			total++
			c := img.RGBAAt(point.X, point.Y)
			r, g, b := int(c.R), int(c.G), int(c.B)
			if (detect.DarkRange.Contains(r, g, b) && b-r >= 15 && b-g >= 8) ||
				(palette == ninja.Purple && specialPixel(ninja.Purple, r, g, b) == detect.StateDark) {
				dark++
			}
			if palette == ninja.Purple && specialPixel(ninja.Purple, r, g, b) == detect.StateLight {
				purple++
			}
		}
	}
	if total == 0 {
		return detect.StateUnknown, 0
	}
	darkConfidence := float64(dark) / float64(total)
	if darkConfidence >= 0.60 {
		return detect.StateDark, darkConfidence
	}
	purpleConfidence := float64(purple) / float64(total)
	if palette == ninja.Purple && purpleConfidence >= 0.60 && !specialWash(img, p, ninja.Purple, max(3, guard)) {
		return detect.StateLight, purpleConfidence
	}
	return detect.StateUnknown, max(darkConfidence, purpleConfidence)
}

func sampleCalibratedSpecial(img *image.RGBA, positions []detect.BeadPosition, area detect.ContentArea, cfg config.VisionConfig, identified [2]ninja.Readout) []engine.BeadInfo {
	var out []engine.BeadInfo
	for index, side := range []engine.Side{engine.Left, engine.Right} {
		var row []detect.BeadPosition
		start := len(out)
		for _, p := range positions {
			if p.Side == side.String() {
				row = append(row, p)
			}
		}
		// A calibrated side has its own scale.
		scale := detect.RowHUDScale(row, area, detect.LogicWidth, detect.LogicHeight)
		w := max(2, int(math.Round(cfg.SampleWidthReferencePX*cfg.CoreScale*scale)))
		h := max(2, int(math.Round(cfg.SampleHeightReferencePX*cfg.CoreScale*scale)))
		palette := identified[index].Palette
		if identified[index].Unverified {
			palette = identified[index].PaletteHint
		}
		xiayin := palette == ninja.Xiayin
		if xiayin {
			palette = xiayinPalette(img, positions, side.String(), w, h)
		}
		var states []detect.BeadState
		if identified[index].Unverified {
			for _, p := range row {
				// Keep the row topology, but decide each bean from this frame only.
				// Hints permit current saturated purple bodies; Xiayin also permits
				// spatially isolated red cores. White flares/gold remain unknown.
				guard := max(3, int(math.Round(cfg.SampleHeightReferencePX*scale*1.2)))
				hint := identified[index].PaletteHint
				if xiayin {
					hint = palette
				}
				var st detect.BeadState
				var conf float64
				if xiayin && palette == ninja.Red {
					st, conf = sampleUnverifiedXiayinRed(img, p, w, h, guard)
				} else {
					st, conf = sampleUnverifiedSpecial(img, p, w, h, guard, hint)
				}
				states = append(states, st)
				out = append(out, engine.BeadInfo{X: p.X, Y: p.Y, Label: label(side, p.Idx), Lit: st == detect.StateLight, Unknown: st == detect.StateUnknown, Conf: conf})
			}
		} else {
			// A hand-calibrated offset (energy-gauge variants) can drift a few
			// pixels at some window renderings, and the 5x7 calibrated core then
			// misses every diamond. When a whole row stays unknown, re-sample
			// it on a bounded offset grid and keep the best legal row. Identity
			// stays independent; all evidence is still this frame's pixels.
			rowInfos, rowStates := sampleCalibratedRow(img, row, area, cfg, palette, xiayin, identified[index], image.Point{})
			if identified[index].RowOffsetY != 0 && allUnknownStates(rowStates) && len(row) >= 2 {
				for _, delta := range []image.Point{{3, 0}, {-3, 0}, {0, -3}, {0, 3}, {6, 0}, {-6, 0}, {0, -6}, {0, 6}} {
					candidateInfos, candidateStates := sampleCalibratedRow(img, row, area, cfg, palette, xiayin, identified[index], delta)
					if rowInfosScore(candidateInfos) > rowInfosScore(rowInfos) {
						rowInfos, rowStates = candidateInfos, candidateStates
					}
					if !allUnknownStates(rowStates) {
						break
					}
				}
			}
			// Without an identity offset, an energy gauge may still cover the
			// default row. Re-read the 13px@540 row; keep it only when complete
			// and legal. Special palettes and offset identities are excluded.
			if identified[index].RowOffsetY == 0 && palette == "" && !xiayin && len(row) == 4 && energyGaugeBand(img, row, area) {
				dy := int(math.Round(ninja.EnergyGaugeRowOffset * detect.RowHUDScale(row, area, 960, 540)))
				candidateInfos, candidateStates := sampleCalibratedRow(img, row, area, cfg, palette, xiayin, identified[index], image.Pt(0, dy))
				if detect.IsLegalPrefix(candidateStates) && !slices.Contains(candidateStates, detect.StateUnknown) {
					rowInfos, rowStates = candidateInfos, candidateStates
				}
			}
			out = append(out, rowInfos...)
			states = rowStates
		}
		if !detect.IsPossiblePrefix(states) {
			for i := start; i < len(out); i++ {
				out[i].Lit = false
				out[i].Gold = false
				out[i].Unknown = true
			}
		}
	}
	return out
}

// sampleCalibratedRow samples one side's complete bean row at calibrated
// centers shifted by delta. It is the strict core sampler; the retry grid only
// re-centers the diamond, every judgment stays at the calibrated thresholds.
func sampleCalibratedRow(img *image.RGBA, row []detect.BeadPosition, area detect.ContentArea, cfg config.VisionConfig, palette ninja.Palette, xiayin bool, identified ninja.Readout, delta image.Point) ([]engine.BeadInfo, []detect.BeadState) {
	scale := detect.RowHUDScale(row, area, detect.LogicWidth, detect.LogicHeight)
	w := max(2, int(math.Round(cfg.SampleWidthReferencePX*cfg.CoreScale*scale)))
	h := max(2, int(math.Round(cfg.SampleHeightReferencePX*cfg.CoreScale*scale)))
	var infos []engine.BeadInfo
	var states []detect.BeadState
	for _, p := range row {
		p = detect.BeadPosition{Bead: p.Bead, X: p.X + delta.X, Y: p.Y + delta.Y}
		gap := beadHalfPitch(row, p, 2*w)
		redHighlight := palette == ninja.Red && redLowerBody(img, p, w, h)
		purpleHighlight := palette == ninja.Purple && (purpleGlintBody(img, p, w, h, gap) || purplePairedBody(img, p, w, h, gap))
		goldHighlight := (palette == "" || palette == ninja.Warm) && goldGlintBody(img, p, w, h)
		blueHighlight := (palette == "" || palette == ninja.Warm) && blueGlintBody(img, p, w, h, gap)
		// 神驹佑将 uses the established four-slot layout, but its bounded warm
		// body has the same current-pixel white-glint proof as a six-slot warm
		// variant. This stays restricted to the exact, current-frame title;
		// topology hints and other four-slot identities cannot enable it.
		// A wrong topology (Madara with a stale/derived six-slot readout) is
		// never a six-slot warm variant and must not enable white votes.
		warmHighlight := palette == ninja.Warm && ((identified.Slots == 6 && identified.Name != ninja.Madara) || (identified.Name == ninja.Madara && identified.Slots == 4)) && warmGlintBody(img, p, w, h)
		light, dark, gold, paleGold, blue, total := 0, 0, 0, 0, 0, 0
		for dy := -h / 2; dy <= h/2; dy++ {
			for dx := -w / 2; dx <= w/2; dx++ {
				if !detect.InBeadDiamond(0, 0, w, h, dx, dy) {
					continue
				}
				total++
				if !image.Pt(p.X+dx, p.Y+dy).In(img.Bounds()) {
					continue
				}
				c := img.RGBAAt(p.X+dx, p.Y+dy)
				r, g, b := int(c.R), int(c.G), int(c.B)
				if blueHighlight && g >= 190 && b >= 185 && g+15 >= r && b+45 >= r {
					light++
					blue++
					continue
				}
				if warmHighlight && r >= 235 && g >= 210 && r+12 >= g && g >= b {
					light++
					continue
				}
				if purpleHighlight && r >= 235 && b >= 235 && g >= 210 && r+12 >= g && b+12 >= g {
					light++
					continue
				}
				// The gold idle glint clips the middle to white. Accept that
				// white only with BOTH current gold body lobes and bounded
				// spatial contrast; not a nearby rim, bar, or cached count.
				if goldHighlight && r >= 235 && g >= 210 && r+12 >= g && g >= b {
					light++
					gold++
					continue
				}
				// Naruto's charged red bean can flash yellow/white in its core.
				// This exception needs the exact skin and its own red lower body;
				// a bright rim/white cover on an empty core is not enough.
				if redHighlight && r >= 235 && g >= 190 && r >= g && g >= b {
					light++
					continue
				}
				if st := specialPixel(palette, r, g, b); st != detect.StateUnknown {
					if st == detect.StateLight {
						light++
					} else {
						dark++
					}
					continue
				}
				switch {
				case r >= 190 && g >= 110 && r-b >= 80 && g-b >= 70:
					light++
					gold++
				case r >= 210 && g >= 180 && r-b >= 35 && g-b >= 30:
					paleGold++
				case g >= 120 && b >= 150 && b-r >= 20:
					light++
					blue++
				case detect.DarkRange.Contains(r, g, b) && b-r >= 15 && b-g >= 8:
					dark++
				}
			}
		}
		// A gold sparkle fades towards pale yellow. Count this highlight
		// only with substantial saturated gold in the same calibrated core;
		// white or pale effects alone remain unknown.
		if gold*4 >= total {
			light += paleGold
			gold += paleGold
		}
		conf := float64(max(light, dark)) / float64(max(1, total))
		margin := 0.0
		if total > 0 {
			margin = math.Abs(float64(light-dark)) / float64(total)
		}
		st := detect.StateUnknown
		if conf >= max(0.60, cfg.UnknownBelow) && margin >= max(0.15, cfg.MinimumMargin) {
			if light > dark {
				st = detect.StateLight
			} else {
				st = detect.StateDark
			}
		}
		if st == detect.StateUnknown && darkGlintBody(img, p, w, h, palette) {
			st, conf = detect.StateDark, 1
		}
		guard := max(3, int(math.Round(cfg.SampleHeightReferencePX*scale*1.2)))
		// Xiayin's extra gauge can leave a thin red band inside the wash
		// guard. An exact name is not evidence of filled diamonds: require
		// each red core to be distinct from both slot gaps even when verified.
		if st == detect.StateLight && xiayin && palette == ninja.Red && !isolatedRedHalo(img, p, guard) {
			st = detect.StateUnknown
		}
		if st == detect.StateLight && specialWash(img, p, palette, guard) {
			if !warmHighlight && (palette != ninja.Purple || identified.Name != ninja.SasukeXiayin || (!purpleHighlight && !isolatedPurpleHalo(img, p, w, h, guard, gap))) {
				st = detect.StateUnknown
			}
		}
		if st == detect.StateLight && blue > light/2 && !blueBodyVisible(img, p, w, h) {
			st = detect.StateUnknown
		}
		if st == detect.StateLight && gold > light/2 && !goldHighlight && !goldBodyVisible(img, p, w, h) {
			st = detect.StateUnknown
		}
		states = append(states, st)
		sideName := engine.Left
		if p.Bead.Side == "right" {
			sideName = engine.Right
		}
		infos = append(infos, engine.BeadInfo{X: p.X, Y: p.Y, Label: label(sideName, p.Bead.Idx), Lit: st == detect.StateLight, Gold: st == detect.StateLight && gold > light/2, Unknown: st == detect.StateUnknown, Conf: conf})
	}
	return infos, states
}

func allUnknownStates(states []detect.BeadState) bool {
	for _, st := range states {
		if st != detect.StateUnknown {
			return false
		}
	}
	return len(states) > 0
}

func rowInfosScore(infos []engine.BeadInfo) float64 {
	score := 0.0
	for _, info := range infos {
		if !info.Unknown {
			score += 1 + info.Conf
		}
	}
	return score
}

func pickLayout(camp, duel []engine.BeadInfo) ([]engine.BeadInfo, string) {
	if legalSides(duel) > legalSides(camp) || (legalSides(duel) == legalSides(camp) && knownCount(duel) > knownCount(camp)) {
		return duel, "duel"
	}
	return camp, "camp"
}

func (e *Engine) stickLayout(camp, duel []engine.BeadInfo, chosen []engine.BeadInfo, name string) ([]engine.BeadInfo, string) {
	if e.locked == "" {
		if legalSides(chosen) >= 1 {
			e.locked = name
		}
		return chosen, name
	}
	cur := camp
	if e.locked == "duel" {
		cur = duel
	}
	alt, altName := duel, "duel"
	if e.locked == "duel" {
		alt, altName = camp, "camp"
	}
	// 已锁定的布局仍然合法就别换，避免 4/3 来回切把开钟拖成十几秒。
	if legalSides(cur) >= 1 {
		return cur, e.locked
	}
	if legalSides(alt) >= 1 {
		e.locked = altName
		return alt, altName
	}
	return cur, e.locked
}

func sampleLayout(img *image.RGBA, positions []detect.BeadPosition) []engine.BeadInfo {
	var out []engine.BeadInfo
	for _, side := range []engine.Side{engine.Left, engine.Right} {
		sideStr := side.String()
		var pos []detect.BeadPosition
		var states []detect.BeadState
		for _, p := range positions {
			if p.Side != sideStr {
				continue
			}
			st, nx, ny := locateBead(img, p.X, p.Y, p.Idx)
			p.X, p.Y = nx, ny
			pos = append(pos, p)
			states = append(states, st)
		}
		states = detect.ApplyIncrementRule(states)
		for i, p := range pos {
			c := img.RGBAAt(p.X, p.Y)
			gold := states[i] == detect.StateLight && detect.IsGold(int(c.R), int(c.G), int(c.B))
			out = append(out, engine.BeadInfo{
				X:       p.X,
				Y:       p.Y,
				Label:   label(side, p.Idx),
				Lit:     states[i] == detect.StateLight,
				Gold:    gold,
				Unknown: states[i] == detect.StateUnknown || states[i] == detect.StateGone,
				Conf:    1.0,
			})
		}
	}
	return out
}

func legalSides(beads []engine.BeadInfo) int {
	n := 0
	for _, side := range []byte{'L', 'R'} {
		var st []detect.BeadState
		for _, b := range beads {
			if len(b.Label) == 0 || b.Label[0] != side {
				continue
			}
			switch {
			case b.Unknown:
				st = append(st, detect.StateUnknown)
			case b.Lit:
				st = append(st, detect.StateLight)
			default:
				st = append(st, detect.StateDark)
			}
		}
		if detect.IsLegalPrefix(st) {
			n++
		}
	}
	return n
}

func knownCount(beads []engine.BeadInfo) int {
	n := 0
	for _, b := range beads {
		if !b.Unknown {
			n++
		}
	}
	return n
}

// beadLabels are the L1..L6 / R1..R6 labels: no formatting per bean and frame.
var beadLabels = [2][6]string{{"L1", "L2", "L3", "L4", "L5", "L6"}, {"R1", "R2", "R3", "R4", "R5", "R6"}}

// label 生成豆子编号（L1..L6 / R1..R6）。
func label(side engine.Side, idx int) string {
	prefix, row := "L", 0
	if side == engine.Right {
		prefix, row = "R", 1
	}
	if idx >= 0 && idx < len(beadLabels[row]) {
		return beadLabels[row][idx]
	}
	return prefix + strconv.Itoa(idx+1)
}

// locateBead 在标定附近找豆。亮豆中间有一条暗青装饰带，中心常被判暗，
// 所以一旦附近出现亮核就用亮核，不要被中间那条带子带走。
func locateBead(img *image.RGBA, cx, cy, idx int) (detect.BeadState, int, int) {
	// 第 5/6 槽：4 豆 HUD 这里是血条/木纹。只认标定中心，别漂到邻豆上。
	if idx >= 4 {
		return voteBead(img, cx, cy), cx, cy
	}
	bestS, bestN, bx, by := voteBead(img, cx, cy), classifiedAt(img, cx, cy), cx, cy
	lightS, lightN, lx, ly := detect.StateUnknown, 0, cx, cy
	if bestS == detect.StateLight {
		lightS, lightN, lx, ly = bestS, bestN, cx, cy
	}
	for dy := -6; dy <= 8; dy += 2 {
		for dx := -6; dx <= 6; dx += 2 {
			if dx == 0 && dy == 0 {
				continue
			}
			s := voteBead(img, cx+dx, cy+dy)
			n := classifiedAt(img, cx+dx, cy+dy)
			if s == detect.StateLight && n > lightN {
				lightS, lightN, lx, ly = s, n, cx+dx, cy+dy
			}
			if s != detect.StateUnknown && n > bestN {
				bestS, bestN, bx, by = s, n, cx+dx, cy+dy
			}
		}
	}
	if lightS == detect.StateLight && lightN >= 5 {
		return lightS, lx, ly
	}
	return bestS, bx, by
}

func classifiedAt(img *image.RGBA, cx, cy int) int {
	const w, h = detect.BeadW, detect.BeadH
	n := 0
	b := img.Bounds()
	for dy := -h / 2; dy <= h/2; dy++ {
		for dx := -w / 2; dx <= w/2; dx++ {
			if !detect.InBeadDiamond(0, 0, w, h, dx, dy) {
				continue
			}
			x, y := cx+dx, cy+dy
			if x < b.Min.X || y < b.Min.Y || x >= b.Max.X || y >= b.Max.Y {
				continue
			}
			c := img.RGBAAt(x, y)
			if detect.Classify(int(c.R), int(c.G), int(c.B)) != detect.StateUnknown {
				n++
			}
		}
	}
	return n
}

// voteBead 在菱形采样区域内逐像素分类并投票，返回多数状态。
func voteBead(img *image.RGBA, cx, cy int) detect.BeadState {
	const w, h = detect.BeadW, detect.BeadH
	light, dark, other := 0, 0, 0
	b := img.Bounds()
	for dy := -h / 2; dy <= h/2; dy++ {
		for dx := -w / 2; dx <= w/2; dx++ {
			if !detect.InBeadDiamond(0, 0, w, h, dx, dy) {
				continue
			}
			x, y := cx+dx, cy+dy
			if x < b.Min.X || y < b.Min.Y || x >= b.Max.X || y >= b.Max.Y {
				continue
			}
			c := img.RGBAAt(x, y)
			switch detect.Classify(int(c.R), int(c.G), int(c.B)) {
			case detect.StateLight:
				light++
			case detect.StateDark:
				dark++
			default:
				other++
			}
		}
	}
	// 亮豆中部那条暗青装饰带会拉高 dark。附近有成片亮核就当亮。
	switch {
	case light >= 4 && light*2 >= dark && light+dark > other:
		return detect.StateLight
	case light > dark && light > other:
		return detect.StateLight
	case dark > light && dark > other:
		return detect.StateDark
	default:
		return detect.StateUnknown
	}
}
