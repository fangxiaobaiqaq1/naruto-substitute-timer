package subtimer

import (
	"math"
	"strings"
	"testing"
	"time"

	"narutotimer/internal/catalog"
	"narutotimer/internal/config"
)

func TestEngineAutoNinjaScrollAndFixedSummon(t *testing.T) {
	eng := New(catalog.DefaultSkillBook(), Settings{SelectedScroll: "霸体"})
	eng.SetOpponentNinja("900010") // 鸣人: 10s / 12s

	t0 := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)

	r1 := eng.Trigger(SlotSkill1, t0, "快捷键 F1")
	if r1.DurationSec != 10 {
		t.Fatalf("skill1 duration = %v, want 10", r1.DurationSec)
	}
	r2 := eng.Trigger(SlotSkill2, t0, "快捷键 F2")
	if r2.DurationSec != 12 {
		t.Fatalf("skill2 duration = %v, want 12", r2.DurationSec)
	}
	r3 := eng.Trigger(SlotScroll, t0, "快捷键 F3")
	if r3.DurationSec != 35 {
		t.Fatalf("scroll (霸体) duration = %v, want 35", r3.DurationSec)
	}
	r4 := eng.Trigger(SlotSummon, t0, "快捷键 F4")
	if r4.DurationSec != 20 {
		t.Fatalf("summon duration = %v, want fixed 20", r4.DurationSec)
	}

	snap := eng.Snapshot(t0.Add(5 * time.Second))
	if !snap.AnyRunning {
		t.Fatal("expected AnyRunning=true at +5s")
	}
	if snap.Slots[SlotSkill1].DisplayText != "5.0" {
		t.Errorf("skill1 remaining = %q, want 5.0", snap.Slots[SlotSkill1].DisplayText)
	}
	if snap.Slots[SlotSkill2].DisplayText != "7.0" {
		t.Errorf("skill2 remaining = %q, want 7.0", snap.Slots[SlotSkill2].DisplayText)
	}
	if snap.Slots[SlotScroll].DisplayText != "30.0" {
		t.Errorf("scroll remaining = %q, want 30.0", snap.Slots[SlotScroll].DisplayText)
	}
	if snap.Slots[SlotSummon].DisplayText != "15.0" {
		t.Errorf("summon remaining = %q, want 15.0", snap.Slots[SlotSummon].DisplayText)
	}

	// Voice naming a specific scroll switches scroll & starts its exact max-level CD
	rNamed := eng.TriggerScrollByName("查克拉", t0.Add(6*time.Second), "语音")
	if rNamed.DurationSec != 40 || rNamed.ScrollName != "查克拉" {
		t.Fatalf("TriggerScrollByName(查克拉) = %+v, want 40s 查克拉", rNamed)
	}
	if eng.ActiveScroll().ShortName != "查克拉" {
		t.Fatalf("active scroll = %q, want 查克拉", eng.ActiveScroll().ShortName)
	}

	// Clear one slot & reset all
	eng.Clear(SlotSkill1, "手动")
	if eng.Snapshot(t0.Add(6*time.Second)).Slots[SlotSkill1].Running {
		t.Fatal("expected SlotSkill1 cleared")
	}
	if !eng.ResetAll("对局结束自动重置") {
		t.Fatal("expected ResetAll to report active timers cleared")
	}
	if eng.AnyRunning(t0.Add(6 * time.Second)) {
		t.Fatal("expected no running timers after ResetAll")
	}
}

func TestEngineLeadTimeAndPerItemOverrides(t *testing.T) {
	eng := New(catalog.DefaultSkillBook(), Settings{
		SelectedScroll:  "霸体",
		LeadTimeEnabled: true,
		LeadTimeSeconds: 0.8,
		SummonSec:       20,
		NinjaOverrides: map[string]config.NinjaCooldownOverride{
			"波风水门[百战]": {Skill1Sec: 9.0, Skill2Sec: 11.5},
		},
		ScrollOverrides: map[string]config.ScrollCooldownOverride{
			"霸体": {Seconds: 32},
		},
	})
	eng.SetOpponentNinja("波风水门[百战]")

	t0 := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	r1 := eng.Trigger(SlotSkill1, t0, "语音「曼波」")
	if math.Abs(r1.BaseSec-9.0) > 1e-6 || math.Abs(r1.DurationSec-8.2) > 1e-6 {
		t.Fatalf("expected 9.0s - 0.8s = 8.2s, got %+v", r1)
	}
	if !strings.Contains(r1.EventText, "提前0.8s") {
		t.Fatalf("expected lead time note in event text, got %q", r1.EventText)
	}

	rScroll := eng.Trigger(SlotScroll, t0, "语音「霸体」")
	if math.Abs(rScroll.BaseSec-32.0) > 1e-6 || math.Abs(rScroll.DurationSec-31.2) > 1e-6 {
		t.Fatalf("expected overridden 32s - 0.8s = 31.2s, got %+v", rScroll)
	}

	snap := eng.Snapshot(t0)
	if snap.Slots[SlotSkill1].DisplayText != "8.2" {
		t.Errorf("skill1 display = %q, want 8.2", snap.Slots[SlotSkill1].DisplayText)
	}
	if snap.Slots[SlotScroll].DisplayText != "31.2" {
		t.Errorf("scroll display = %q, want 31.2", snap.Slots[SlotScroll].DisplayText)
	}
}
