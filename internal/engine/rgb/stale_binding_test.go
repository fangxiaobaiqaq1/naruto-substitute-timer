package rgb

import (
	"image"
	"image/color"
	"testing"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/detect"
	"narutotimer/internal/engine"
)

// coveredMarkerGate has no scene evidence of its own (the round label is under an overlay):
// the page decision it is given, and the two-control entry for a duel.
type coveredMarkerGate struct {
	decision engine.GateDecision
	starts   int
	sampled  string
}

func (g *coveredMarkerGate) Decide(*image.RGBA) engine.GateDecision { return g.decision }

func (g *coveredMarkerGate) StartFight(_ *image.RGBA, profile string) engine.GateDecision {
	g.starts++
	g.sampled = profile
	return engine.GateDecision{Kind: engine.GateFight, SceneID: "fight", Confidence: .91, LayoutProfile: "duel"}
}

// A layout binding left by an earlier page must not keep the covered-marker entry from a duel
// whose own rows are complete. Recorded on a phone-sized capture (HUD scale 1.0): a matching
// page gave "camp" one legal side from a single bead-coloured spot, and on the duel HUD the camp
// slots fall on the neighbouring duel beads, so one camp side stayed legal and the engine never
// let go of it. Mirrors testStaleLayoutBinding in android/app/src/main/cpp/tests/hud_start_test.cpp.
func TestStaleLayoutBindingCannotHideCoveredMarkerDuel(t *testing.T) {
	size := image.Pt(960, 540)
	page, fight := newEnergyHUD(t, size, "camp"), newEnergyHUD(t, size, "duel")
	spot := page.rows[1][0]
	rx, ry := page.px(4.8), page.px(6.5)
	for y := -ry; y <= ry; y++ {
		for x := -rx; x <= rx; x++ {
			if detect.InBeadDiamond(0, 0, 2*rx, 2*ry, x, y) {
				page.img.SetRGBA(spot.X+x, spot.Y+y, beanBlue)
			}
		}
	}
	for side := range 2 {
		fight.beans(side, 0, [4]color.RGBA{beanBlue, beanBlue, beanDark, beanDark})
	}
	layout := func() engine.LayoutProvider {
		return engine.NewConfiguredLayout(detect.ModeAuto, config.Default().Layout)
	}
	at := time.Unix(1700000000, 0)
	only := func(profile string, img *image.RGBA) []engine.BeadInfo {
		e := New(layout())
		e.Prefer(profile)
		return e.AnalyzeAt(img, at).Beads
	}
	// The situation itself; without it the checks below would prove nothing.
	if camp, duel := legalSides(only("camp", page.img)), legalSides(only("duel", page.img)); camp != 1 || duel != 0 {
		t.Fatalf("the page must give camp one legal side: camp=%d duel=%d", camp, duel)
	}
	duel, camp := only("duel", fight.img), only("camp", fight.img)
	if legalSides(duel) != 2 || knownCount(duel) != 8 || legalSides(camp) != 1 || knownCount(camp) == 8 {
		t.Fatalf("complete duel rows must leave camp one legal side: duel=%+v camp=%+v", duel, camp)
	}
	alone := New(layout())
	if first, second := alone.AnalyzeAt(page.img, at), alone.AnalyzeAt(fight.img, at.Add(400*time.Millisecond)); first.LayoutProfile != "camp" || second.LayoutProfile != "camp" {
		t.Fatalf("the engine alone keeps the page's layout: %q then %q", first.LayoutProfile, second.LayoutProfile)
	}
	// Whatever the page was (unknown, or a recognised hold page), the first duel frame starts.
	for _, scene := range []string{"", "queue", "vs"} {
		gate := &coveredMarkerGate{decision: engine.GateDecision{Kind: engine.GateUncertain, SceneID: scene}}
		g := engine.NewGated(gate, New(layout())).(engine.TimedEngine)
		if res := g.AnalyzeAt(page.img, at); res.Fighting || gate.starts != 0 {
			t.Fatalf("page %q is not a fight: %+v starts=%d", scene, res, gate.starts)
		}
		gate.decision = engine.GateDecision{Kind: engine.GateUncertain}
		res := g.AnalyzeAt(fight.img, at.Add(400*time.Millisecond))
		if !res.Fighting || res.LayoutProfile != "duel" || knownCount(res.Beads) != 8 || gate.starts != 1 || gate.sampled != "duel" {
			t.Fatalf("the duel must start after page %q: fighting=%v profile=%q known=%d starts=%d sampled=%q",
				scene, res.Fighting, res.LayoutProfile, knownCount(res.Beads), gate.starts, gate.sampled)
		}
	}
}
