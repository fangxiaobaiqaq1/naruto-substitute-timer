package engine

import (
	"image"
	"testing"
)

type pairedControlGate struct {
	stubGate
	entry GateDecision
	calls int
}

func (g *pairedControlGate) StartFight(*image.RGBA, string) GateDecision {
	g.calls++
	return g.entry
}

type currentHUD struct{ result Result }

func (h currentHUD) Analyze(*image.RGBA) Result { return h.result }

func TestCoveredMarkerEntryNeedsCompleteLegalCurrentHUD(t *testing.T) {
	for _, name := range []string{"complete", "unknown", "missing slot", "six-slot gap", "low confidence", "illegal prefix", "duplicate label", "uncertain", "page", "blank", "different profile"} {
		t.Run(name, func(t *testing.T) {
			res := (&hudInner{profile: "duel"}).Analyze(nil)
			gate := &pairedControlGate{stubGate: stubGate{GateDecision{Kind: GateUncertain}}, entry: GateDecision{Kind: GateFight, SceneID: "fight", LayoutProfile: "duel", Confidence: .9}}
			switch name {
			case "unknown":
				res.Beads[0].Unknown = true
			case "missing slot":
				res.Beads = res.Beads[:7]
			case "six-slot gap":
				res.LeftSlots = 6
			case "low confidence":
				res.Beads[0].Conf = .59
			case "illegal prefix":
				res.Beads[0].Lit = false
			case "duplicate label":
				res.Beads[1].Label = "L1"
			case "uncertain":
				res.Uncertain = true
			case "page":
				gate.d.SceneID = "vs"
			case "blank":
				gate.d.Kind = GateBlank
			case "different profile":
				gate.entry.LayoutProfile = "camp"
			}
			g := NewGated(gate, currentHUD{res})
			got := g.Analyze(image.NewRGBA(image.Rect(0, 0, 800, 450)))
			if got.Fighting != (name == "complete") || got.RoundOpening {
				t.Fatalf("%s authorized an invalid entry: %+v", name, got)
			}
			if name != "complete" && name != "different profile" && gate.calls != 0 {
				t.Fatal("incomplete HUD or explicit page reached the entry fallback")
			}
		})
	}
}

// Without a fight context a layout binding lasts only while its HUD is complete (a stale one
// kept the covered-marker entry from the other layout, see rgb/stale_binding_test.go): a
// complete HUD keeps it although the entry is refused, and so does an occluded fight.
func TestLayoutBindingNeedsCompleteHUDOrFightContext(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 450))
	refused := GateDecision{Kind: GateUncertain}
	entry := GateDecision{Kind: GateFight, SceneID: "fight", LayoutProfile: "duel", Confidence: .9}

	inner := &hudInner{profile: "duel"}
	gate := &pairedControlGate{stubGate: stubGate{GateDecision{Kind: GateUncertain}}, entry: refused}
	g := NewGated(gate, inner)
	if got := g.Analyze(img); got.Fighting || gate.calls != 1 || inner.profile != "duel" {
		t.Fatalf("a complete HUD must keep its layout: %+v calls=%d profile=%q", got, gate.calls, inner.profile)
	}
	inner.unreadable = true
	if got := g.Analyze(img); got.Fighting || gate.calls != 1 || inner.profile != "" {
		t.Fatalf("an unreadable HUD without a fight context must drop the layout: %+v profile=%q", got, inner.profile)
	}

	for _, page := range []string{"vs", "queue"} {
		inner = &hudInner{profile: "camp", unreadable: true}
		g = NewGated(stubGate{GateDecision{Kind: GateUncertain, SceneID: page}}, inner)
		if got := g.Analyze(img); got.Fighting || inner.profile != "" {
			t.Fatalf("page %q must not carry a layout into the next match: %+v profile=%q", page, got, inner.profile)
		}
	}

	inner = &hudInner{profile: "duel"}
	gate = &pairedControlGate{stubGate: stubGate{GateDecision{Kind: GateUncertain}}, entry: entry}
	g = NewGated(gate, inner)
	if got := g.Analyze(img); !got.Fighting || inner.profile != "duel" {
		t.Fatalf("covered-marker entry: %+v profile=%q", got, inner.profile)
	}
	inner.unreadable = true
	if got := g.Analyze(img); got.Fighting || got.Scene != "fight" || inner.profile != "duel" {
		t.Fatalf("an occluded fight must keep its layout: %+v profile=%q", got, inner.profile)
	}
}

type identifiedGate struct {
	pairedControlGate
	identified GateDecision
	named      int
}

func (g *identifiedGate) StartIdentifiedFight(*image.RGBA, string) GateDecision {
	g.named++
	return g.identified
}

// One control starts a covered-marker fight only for a complete HUD that also names a ninja:
// such a HUD is put to the one-control entry (which accepts two controls as well), any other
// to the two-control entry, each frame to one of them; a ninja without a control starts nothing.
func TestIdentifiedEntryNeedsNinjaOnCompleteHUD(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 450))
	fight := GateDecision{Kind: GateFight, SceneID: "fight", LayoutProfile: "duel", Confidence: .9}
	refused := GateDecision{Kind: GateUncertain}
	for _, tc := range []struct {
		name            string
		left, right     string
		two, one        GateDecision
		unknown         bool
		want            bool
		twoCalls, named int
	}{
		{name: "left ninja, one control", left: "宇智波佐助[侠隐江湖]", two: refused, one: fight, want: true, named: 1},
		{name: "right ninja, one control", right: "神秘面具男", two: refused, one: fight, want: true, named: 1},
		{name: "no ninja, one control", two: refused, one: fight, twoCalls: 1},
		{name: "ninja, no control", left: "宇智波佐助[侠隐江湖]", two: refused, one: refused, named: 1},
		{name: "two controls need no ninja", two: fight, one: refused, want: true, twoCalls: 1},
		{name: "ninja, two controls", left: "漩涡鸣人", two: fight, one: fight, want: true, named: 1},
		{name: "ninja on an incomplete HUD", left: "宇智波佐助[侠隐江湖]", two: refused, one: fight, unknown: true},
		{name: "another profile's entry", left: "宇智波佐助[侠隐江湖]", two: refused, one: GateDecision{Kind: GateFight, SceneID: "fight", LayoutProfile: "camp", Confidence: .9}, named: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := (&hudInner{profile: "duel"}).Analyze(nil)
			res.LeftNinja, res.RightNinja = tc.left, tc.right
			res.Beads[0].Unknown = tc.unknown
			gate := &identifiedGate{
				pairedControlGate: pairedControlGate{stubGate: stubGate{GateDecision{Kind: GateUncertain}}, entry: tc.two},
				identified:        tc.one,
			}
			got := NewGated(gate, currentHUD{res}).Analyze(img)
			if got.Fighting != tc.want || got.RoundOpening || gate.calls != tc.twoCalls || gate.named != tc.named {
				t.Fatalf("fighting=%v two=%d one=%d, want %v %d %d: %+v", got.Fighting, gate.calls, gate.named, tc.want, tc.twoCalls, tc.named, got)
			}
			if tc.want && (got.Scene != "fight" || got.LayoutProfile != "duel") {
				t.Fatalf("entry lost the scene or profile: %+v", got)
			}
		})
	}
}
