package ui

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	fynetest "fyne.io/fyne/v2/test"

	"narutotimer/internal/config"
	"narutotimer/internal/subtimer"
	"narutotimer/internal/voice"
)

func TestSubTimerSeparateWindowAndVoiceHotkeySync(t *testing.T) {
	a := fynetest.NewApp()
	t.Cleanup(a.Quit)
	a.Settings().SetTheme(newChromaTheme())

	cfg := config.Default()
	s := newSession(cfg, nil, nil)
	s.cfgPath = filepath.Join(t.TempDir(), "config.json")
	s.win = fynetest.NewTempWindow(t, s.overlayContent())
	t.Cleanup(s.stop)

	// Main overlay must carry a toggle button for the separate companion window.
	if overlayButton(s.win.Content(), "副计时（独立窗口）") == nil {
		t.Fatal("missing 副计时（独立窗口） button on main overlay")
	}

	// Opening the companion timer creates a separate window, distinct from s.win.
	if err := s.setSubTimerEnabled(true); err != nil {
		t.Fatalf("setSubTimerEnabled(true) failed: %v", err)
	}
	if s.subWin == nil || s.subWin == s.win {
		t.Fatal("expected separate companion window distinct from main overlay")
	}

	// Opponent ninja auto-populates 一技能/二技能 CDs from embedded catalog (including skin baseNinjaId).
	s.mu.Lock()
	s.side = "left"
	s.rightNinja = "波风水门[百战]"
	s.mu.Unlock()
	s.syncSubTimerOpponent()

	snap := s.subEngine.Snapshot(time.Now())
	if !snap.NinjaMatched || snap.Slots[subtimer.SlotSkill1].Estimated || snap.Slots[subtimer.SlotSkill2].Estimated {
		t.Fatalf("expected 波风水门[百战] exact skill CDs, got %+v", snap)
	}

	// Global hotkey handler triggers fixed 15s summon countdown.
	s.handleSubTimerHotkey(subHotkeySummon)
	snap = s.subEngine.Snapshot(time.Now())
	if !snap.Slots[subtimer.SlotSummon].Running || snap.Slots[subtimer.SlotSummon].DurationSec != 15 {
		t.Fatalf("expected fixed 15s summon countdown, got %+v", snap.Slots[subtimer.SlotSummon])
	}

	// Voice event naming a specific scroll ("查克拉") switches active scroll and starts its exact Lv.30 40s CD.
	s.handleVoiceEvent(voice.Event{
		Type:       "command",
		Text:       "查克拉",
		Confidence: 0.91,
		Command:    voice.Command{Kind: voice.CommandScrollNamed, ScrollName: "查克拉"},
		At:         time.Now(),
	})
	snap = s.subEngine.Snapshot(time.Now())
	if snap.ScrollName != "查克拉" || !snap.Slots[subtimer.SlotScroll].Running || snap.Slots[subtimer.SlotScroll].DurationSec != 40 {
		t.Fatalf("expected voice 查克拉 to trigger 40s scroll CD, got scroll=%q slot=%+v", snap.ScrollName, snap.Slots[subtimer.SlotScroll])
	}

	// Match-end auto reset clears active companion countdowns.
	s.mu.Lock()
	s.resetSubTimerOnMatchEndLocked()
	s.mu.Unlock()
	if s.subEngine.AnyRunning(time.Now()) {
		t.Fatal("expected match-end auto-reset to clear companion timers")
	}

	// Dedicated companion settings window opens cleanly without altering main settings tab count.
	s.openSubTimerSettings()
	if s.subSettingsWin == nil {
		t.Fatal("expected companion settings window to open")
	}
	if !strings.Contains(s.subSettingsWin.Title(), "副计时设置") {
		t.Fatalf("unexpected companion settings title: %q", s.subSettingsWin.Title())
	}
	s.subSettingsWin.Close()

	if err := s.setSubTimerEnabled(false); err != nil {
		t.Fatalf("setSubTimerEnabled(false) failed: %v", err)
	}
}

func TestSubTimerLeadTimeCustomAliasAndTableOverrides(t *testing.T) {
	a := fynetest.NewApp()
	t.Cleanup(a.Quit)
	a.Settings().SetTheme(newChromaTheme())

	cfg := config.Default()
	cfg.UI.SubTimer.LeadTimeEnabled = true
	cfg.UI.SubTimer.LeadTimeSeconds = 0.8
	cfg.UI.SubTimer.CustomSkill1Keywords = []string{"曼波", "1"}
	cfg.UI.SubTimer.NinjaOverrides = map[string]config.NinjaCooldownOverride{
		"波风水门[百战]": {
			Skill1Sec:     9.5,
			Skill1Aliases: []string{"飞雷神"},
		},
	}
	cfg.UI.SubTimer.ScrollOverrides = map[string]config.ScrollCooldownOverride{
		"霸体": {
			Seconds: 32,
			Aliases: []string{"金身"},
		},
	}

	s := newSession(cfg, nil, nil)
	s.cfgPath = filepath.Join(t.TempDir(), "config.json")
	s.win = fynetest.NewTempWindow(t, s.overlayContent())
	t.Cleanup(s.stop)

	s.mu.Lock()
	s.side = "left"
	s.rightNinja = "波风水门[百战]"
	s.mu.Unlock()
	s.syncSubTimerOpponent()
	s.syncSubTimerVoiceKeywords()

	// Verify parser recognizes custom global alias "曼波", per-ninja nickname "飞雷神", and per-scroll alias "金身".
	if cmd := s.subVoiceParser.Parse("曼波"); cmd.Kind != voice.CommandSkill1 {
		t.Fatalf("expected 曼波 -> Skill1, got cmd=%+v", cmd)
	}
	if cmd := s.subVoiceParser.Parse("飞雷神"); cmd.Kind != voice.CommandSkill1 {
		t.Fatalf("expected 飞雷神 -> Skill1, got cmd=%+v", cmd)
	}
	if cmd := s.subVoiceParser.Parse("金身"); cmd.Kind != voice.CommandScrollNamed || cmd.ScrollName != "霸体" {
		t.Fatalf("expected 金身 -> ScrollNamed(霸体), got cmd=%+v", cmd)
	}

	// Verify lead-time deduction applies to overridden Skill1 (9.5s - 0.8s = 8.7s) and Scroll (32s - 0.8s = 31.2s).
	now := time.Now()
	s.subEngine.Trigger(subtimer.SlotSkill1, now, "测试")
	s.subEngine.TriggerScrollByName("霸体", now, "测试")
	snap := s.subEngine.Snapshot(now)
	if !snap.LeadTimeEnabled || snap.LeadTimeSeconds != 0.8 {
		t.Fatalf("expected lead time 0.8s enabled, got %+v", snap)
	}
	if snap.Slots[subtimer.SlotSkill1].DurationSec != 9.5 || snap.Slots[subtimer.SlotSkill1].RemainingSec < 8.6 || snap.Slots[subtimer.SlotSkill1].RemainingSec > 8.8 {
		t.Fatalf("expected Skill1 9.5s base / ~8.7s effective remaining, got %+v", snap.Slots[subtimer.SlotSkill1])
	}
	if snap.Slots[subtimer.SlotScroll].DurationSec != 32 || snap.Slots[subtimer.SlotScroll].RemainingSec < 31.1 || snap.Slots[subtimer.SlotScroll].RemainingSec > 31.3 {
		t.Fatalf("expected Scroll 32s base / ~31.2s effective remaining, got %+v", snap.Slots[subtimer.SlotScroll])
	}
}
