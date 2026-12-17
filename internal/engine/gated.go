package engine

import (
	"hash/maphash"
	"image"
	"sync"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/detect"
)

// GateKind 是场景门闩的四种结论。场景名本身来自资源，不写死在代码里。
type GateKind int

const (
	GateFight GateKind = iota
	GateNotFight
	GateUncertain
	GateBlank
)

// GateDecision 是门闩对一帧画面的判断。
type GateDecision struct {
	Kind          GateKind
	SceneID       string
	Confidence    float64
	LayoutProfile string
	RoundOpening  bool
}

// Gate 只负责「这帧是不是对局」，不采豆。
type Gate interface {
	Decide(img *image.RGBA) GateDecision
}

type FightSupportGate interface {
	SupportsFight(img *image.RGBA, profile string) bool
}

// HUDStartGate may recover a covered primary marker only with multiple
// independent current battle controls. Gated additionally requires complete,
// legal, freshly sampled bean rows; a single continuity control is not enough.
type HUDStartGate interface {
	StartFight(img *image.RGBA, profile string) GateDecision
}

// IdentifiedStartGate is the same entry with one current battle control, for a
// HUD on which the inner engine also read a ninja (title or portrait). The
// attack control is drawn per ninja, so many duels show one matching control
// only; the ninja is the third independent piece of evidence in its place.
// It accepts whatever StartFight accepts, with the same decision, so Gated asks
// it instead of StartFight (one scan) for such a HUD, with the same complete rows.
type IdentifiedStartGate interface {
	StartIdentifiedFight(img *image.RGBA, profile string) GateDecision
}

// TimedGate receives the acquisition time so bounded rescans follow frame time
// in recorded replay exactly as in live capture.
type TimedGate interface {
	DecideAt(img *image.RGBA, at time.Time) GateDecision
}

// FrameScopedGate may share one frame's work (gray views, full-ROI scores)
// between DecideAt and the StartFight/SupportsFight calls that follow on the
// same image. Gated brackets each AnalyzeAt with BeginFrame/EndFrame; the
// image is not modified in between. Results are identical with or without it.
type FrameScopedGate interface {
	BeginFrame(img *image.RGBA)
	EndFrame()
}

// Identity 是 VS / 换人画面上认出的双方账号。
type Identity struct {
	Side string
	Mine string
	Opp  string
}

// SideGuesser 在 VS / 换人画面上认人。
type SideGuesser func(img *image.RGBA, scene string) Identity

// Gated 先过门闩，再把对局帧交给内层引擎采豆。
type Gated struct {
	Gate                    Gate
	Inner                   Engine
	Guess                   SideGuesser
	preMatchSideRecognition bool
	name                    string
	mu                      sync.Mutex // Prefer and Analyze must belong to the same frame.
	lastFight               GateDecision
	lastAt                  time.Time
	lastBounds              image.Rectangle
	pendingProfile          string
	pendingAt               time.Time
	pendingImage            uint64
}

var pixelHashSeed = maphash.MakeSeed()

// pixelHashHook is a test-only counter hook; nil in production.
var pixelHashHook func()

// pixelHash distinguishes two captures during profile-switch confirmation; a
// process-local 64-bit hash is sufficient and far cheaper than a digest.
func pixelHash(img *image.RGBA) uint64 {
	if pixelHashHook != nil {
		pixelHashHook()
	}
	return maphash.Bytes(pixelHashSeed, img.Pix)
}

// NewGated 包装任意 Engine。gate 或 inner 为 nil 时退回 inner / 空结果。
func NewGated(gate Gate, inner Engine) Engine {
	return NewGatedWithGuess(gate, inner, nil)
}

func NewGatedWithGuess(gate Gate, inner Engine, guess SideGuesser) Engine {
	if inner == nil {
		return nopEngine{}
	}
	if gate == nil {
		return inner
	}
	name := inner.Analyze(nil).Name
	if name == "" {
		name = "engine"
	}
	return &Gated{Gate: gate, Inner: inner, Guess: guess, name: name, preMatchSideRecognition: true}
}

type nopEngine struct{}

func (nopEngine) Analyze(*image.RGBA) Result { return Result{Name: "nop"} }

func (g *Gated) Analyze(img *image.RGBA) Result {
	return g.AnalyzeAt(img, time.Now())
}

// SetPreMatchSideRecognition also gates optional VS account-image templates.
func (g *Gated) SetPreMatchSideRecognition(on bool) {
	g.mu.Lock()
	g.preMatchSideRecognition = on
	g.mu.Unlock()
}

// SetSkipClassicAvatars forwards the AI fast-path hint to the inner RGB engine.
func (g *Gated) SetSkipClassicAvatars(on bool) {
	if g == nil {
		return
	}
	if skipper, ok := g.Inner.(interface{ SetSkipClassicAvatars(bool) }); ok {
		skipper.SetSkipClassicAvatars(on)
	}
}

// SetCalibration forwards a live region calibration to the inner engine.
func (g *Gated) SetCalibration(c *config.RegionCalibration) {
	if inner, ok := g.Inner.(Calibrator); ok {
		inner.SetCalibration(c)
	}
}

func (g *Gated) CalibrationRevision() uint64 {
	if inner, ok := g.Inner.(Calibrator); ok {
		return inner.CalibrationRevision()
	}
	return 0
}

const profileSwitchConfirmation = 300 * time.Millisecond
const profileEvidenceMaxGap = 300 * time.Millisecond

func (g *Gated) AnalyzeAt(img *image.RGBA, at time.Time) Result {
	g.mu.Lock()
	defer g.mu.Unlock()
	if at.IsZero() {
		at = time.Now()
	}
	if img == nil {
		g.pendingProfile = "" // An explicit missing frame breaks confirmation.
		return Result{Name: g.name + "+gate", Uncertain: true}
	}
	if scoped, ok := g.Gate.(FrameScopedGate); ok {
		scoped.BeginFrame(img)
		defer scoped.EndFrame()
	}
	if img.Bounds() != g.lastBounds || (!g.lastAt.IsZero() && at.Before(g.lastAt)) {
		g.clearScene()
		g.lastBounds = img.Bounds()
	}
	// Capture failures can bypass the engine altogether. Preserve the last
	// established scene, but never count missing time as candidate persistence.
	if !g.lastAt.IsZero() && (!at.After(g.lastAt) || at.Sub(g.lastAt) > profileEvidenceMaxGap) {
		g.pendingProfile = ""
	}
	g.lastAt = at
	var d GateDecision
	if timed, ok := g.Gate.(TimedGate); ok {
		d = timed.DecideAt(img, at)
	} else {
		d = g.Gate.Decide(img)
	}
	var sampled *Result
	// Compare a competing label against fresh evidence in the established
	// coordinate system BEFORE changing it. Animated backgrounds may match a
	// different label twice; that is not evidence that a readable HUD moved.
	if d.Kind == GateFight && g.lastFight.SceneID != "" && d.LayoutProfile != g.lastFight.LayoutProfile {
		r := g.analyzeInner(img, at)
		sampled = &r
		if g.supportsCurrent(img, r) {
			d = g.lastFight
			d.Confidence = 0 // Continuation, not a fresh primary-template score.
		}
	}
	// A single competing marker cannot switch coordinate profiles and erase
	// active clocks. Require a second independent image of the new profile.
	if d.Kind == GateFight && g.lastFight.SceneID != "" && d.LayoutProfile != g.lastFight.LayoutProfile {
		// The pending image is hashed once when the candidate starts; later
		// frames are hashed only once the confirmation window has elapsed, as
		// earlier frames stay uncertain regardless of their pixels.
		if g.pendingProfile != d.LayoutProfile {
			g.pendingProfile, g.pendingAt, g.pendingImage = d.LayoutProfile, at, pixelHash(img)
			d = GateDecision{Kind: GateUncertain}
		} else if at.Sub(g.pendingAt) < profileSwitchConfirmation || pixelHash(img) == g.pendingImage {
			d = GateDecision{Kind: GateUncertain}
		} else {
			g.pendingProfile = ""
		}
	} else {
		g.pendingProfile = ""
	}
	// Explicit ordinary pages, including VS and result, take priority over any
	// old battle context. They must never be hidden by a sticky fight state.
	if d.Kind == GateNotFight || (d.Kind != GateFight && d.SceneID != "" && d.SceneID != "blank") {
		g.clearScene()
	}
	id := Identity{}
	if g.Guess != nil && img != nil && (d.SceneID != "vs" || g.preMatchSideRecognition) {
		id = g.Guess(img, d.SceneID)
	}

	if p, ok := g.Inner.(LayoutPreferrer); ok {
		if d.Kind == GateNotFight {
			p.Prefer("")
		} else if d.Kind == GateFight && (d.LayoutProfile == "camp" || d.LayoutProfile == "duel") {
			if sampled != nil && sampled.LayoutProfile != d.LayoutProfile {
				sampled = nil // A confirmed transition needs the new coordinates.
			}
			p.Prefer(d.LayoutProfile)
		}
	}

	// 大厅/结算：明确不在对局，不采豆。
	if d.Kind == GateNotFight {
		return Result{
			Name:         g.name + "+gate",
			Fighting:     false,
			Scene:        d.SceneID,
			GateScore:    d.Confidence,
			RoundOpening: d.RoundOpening,
			PlayerSide:   id.Side,
			PlayerName:   id.Mine,
			OppName:      id.Opp,
		}
	}

	// 对局、换人、看不清：都采豆。模板偶发认丢不能把豆清空。
	var res Result
	if sampled != nil {
		res = *sampled
	} else {
		res = g.analyzeInner(img, at)
	}
	if d.Kind == GateUncertain && d.SceneID == "" && g.lastFight.SceneID == "" && !res.Uncertain && hasCompleteHUD(res) {
		if start, ok := g.Gate.(HUDStartGate); ok {
			var candidate GateDecision
			if named, ok := g.Gate.(IdentifiedStartGate); ok && (res.LeftNinja != "" || res.RightNinja != "") {
				candidate = named.StartIdentifiedFight(img, res.LayoutProfile)
			} else {
				candidate = start.StartFight(img, res.LayoutProfile)
			}
			if candidate.Kind == GateFight && candidate.LayoutProfile == res.LayoutProfile {
				d = candidate
				if p, ok := g.Inner.(LayoutPreferrer); ok {
					p.Prefer(d.LayoutProfile)
				}
			}
		}
	}
	// Without a fight context, a layout binding is only as good as the HUD it reads now. The
	// inner engine keeps its layout while one side still reads as a legal row, and a queue or
	// loading page can supply that (a single bead-coloured pixel): it then held "camp" through
	// the duel that followed, whose own row was complete the whole time, so a covered round
	// label never reached StartFight above. Drop the binding; the next frame picks afresh.
	// (An accepted fight, whatever its fields, is a context: only the cleared value is none.)
	if d.Kind != GateFight && g.lastFight.SceneID == "" && g.lastFight.LayoutProfile == "" && !hasCompleteHUD(res) {
		if p, ok := g.Inner.(LayoutPreferrer); ok {
			p.Prefer("")
		}
	}
	if res.Name == "" {
		res.Name = g.name
	}
	res.Name += "+gate"
	res.Scene = d.SceneID
	res.GateScore = d.Confidence
	res.RoundOpening = d.RoundOpening
	res.PlayerSide = id.Side
	res.PlayerName = id.Mine
	res.OppName = id.Opp
	if d.Kind == GateFight {
		g.lastFight = d
		res.Fighting = true
		if len(res.Beads) == 0 {
			res.Uncertain = true
		}
		return res
	}
	if (d.SceneID == "" || d.SceneID == "blank") && g.lastFight.SceneID != "" {
		// Require current evidence in three separate areas: a battle control
		// and readable calibrated beads at BOTH corners. Never reuse old beads.
		if d.Kind != GateBlank && g.supportsCurrent(img, res) {
			res.Scene, res.Fighting = g.lastFight.SceneID, true
			return res
		}
		// Retain context, NEVER permission to count. An occlusion is not a
		// scene transition, regardless of duration. Only current bilateral HUD
		// + control can resume observation; explicit pages/geometry clear it.
		res.Scene = g.lastFight.SceneID
	}
	if d.SceneID != "" {
		// VS / 换人 / 选人：场景认出来了，冻结，不开钟。
		res.Fighting = false
		res.Uncertain = true
		return res
	}
	// No scene evidence: colored pixels cannot prove that a match is in progress.
	res.Fighting = false
	res.Uncertain = true
	return res
}

func (g *Gated) clearScene() {
	g.lastFight = GateDecision{}
	g.pendingProfile = ""
}

func (g *Gated) analyzeInner(img *image.RGBA, at time.Time) Result {
	if timed, ok := g.Inner.(TimedEngine); ok {
		return timed.AnalyzeAt(img, at)
	}
	return g.Inner.Analyze(img)
}

func (g *Gated) supportsCurrent(img *image.RGBA, res Result) bool {
	if res.Uncertain || !hasBilateralHUD(res.Beads) || res.LayoutProfile != g.lastFight.LayoutProfile {
		return false
	}
	support, ok := g.Gate.(FightSupportGate)
	return ok && support.SupportsFight(img, g.lastFight.LayoutProfile)
}

func hasBilateralHUD(beads []BeadInfo) bool {
	var known [2]int
	seen := map[string]bool{}
	for _, b := range beads {
		if b.Unknown || b.Conf < .6 || len(b.Label) < 2 || seen[b.Label] {
			continue
		}
		seen[b.Label] = true
		if b.Label[0] == 'L' {
			known[0]++
		}
		if b.Label[0] == 'R' {
			known[1]++
		}
	}
	return known[0] >= 3 && known[1] >= 3
}

func hasCompleteHUD(res Result) bool {
	if res.LayoutProfile != "camp" && res.LayoutProfile != "duel" {
		return false
	}
	for _, side := range []byte{'L', 'R'} {
		var states []detect.BeadState
		for _, b := range res.Beads {
			if len(b.Label) == 0 || b.Label[0] != side {
				continue
			}
			if b.Unknown || b.Conf < .6 || len(b.Label) != 2 || b.Label[1] != byte('1'+len(states)) {
				return false
			}
			st := detect.StateDark
			if b.Lit || b.Gold {
				st = detect.StateLight
			}
			states = append(states, st)
		}
		slots := res.LeftSlots
		if side == 'R' {
			slots = res.RightSlots
		}
		if (slots > 0 && len(states) != slots) || (len(states) != 4 && len(states) != 6) || !detect.IsLegalPrefix(states) {
			return false
		}
	}
	return true
}

func readyBeads(beads []BeadInfo) int {
	n := 0
	for _, b := range beads {
		if b.Lit && !b.Unknown {
			n++
		}
	}
	return n
}
