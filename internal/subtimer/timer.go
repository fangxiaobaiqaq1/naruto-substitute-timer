// Package subtimer implements the companion opponent-skill countdown engine
// (skill 1, skill 2, max-level secret scroll, and fixed 15s summon),
// with optional lead-time compensation and user-editable per-ninja / per-scroll overrides.
package subtimer

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	timerapp "narutotimer/internal/app"
	"narutotimer/internal/catalog"
	"narutotimer/internal/config"
)

// Slot identifies one of the four opponent companion timer slots.
type Slot int

const (
	SlotSkill1 Slot = iota
	SlotSkill2
	SlotScroll
	SlotSummon
	SlotCount
)

func (s Slot) String() string {
	switch s {
	case SlotSkill1:
		return "一技能"
	case SlotSkill2:
		return "二技能"
	case SlotScroll:
		return "秘卷"
	case SlotSummon:
		return "通灵"
	default:
		return "未知"
	}
}

// Settings configures user overrides, lead-time compensation, and defaults for the companion engine.
type Settings struct {
	SelectedScroll  string
	LeadTimeEnabled bool
	LeadTimeSeconds float64
	CustomSkill1Sec float64 // <= 0 means auto from opponent ninja skill table (+ per-ninja overrides)
	CustomSkill2Sec float64 // <= 0 means auto from opponent ninja skill table (+ per-ninja overrides)
	CustomScrollSec float64 // <= 0 means auto from max-level scroll table (+ per-scroll overrides)
	SummonSec       float64 // <= 0 defaults to fixed 15s
	NinjaOverrides  map[string]config.NinjaCooldownOverride
	ScrollOverrides map[string]config.ScrollCooldownOverride
}

// SlotSnapshot is the immutable render-ready state of one countdown slot.
type SlotSnapshot struct {
	Slot         Slot
	Title        string  // "一技能" / "二技能" / "秘卷" / "通灵"
	Subtitle     string  // skill/scroll name or "固定15秒"
	DurationSec  float64 // effective total CD in seconds
	Estimated    bool    // true if ninja skill CD fell back to default
	Running      bool
	RemainingSec float64
	DisplayText  string  // formatted countdown (e.g. "9.4") or "就绪"
	Progress     float64 // remaining / duration in [0, 1]
	Source       string  // last trigger source ("快捷键", "语音", "手动")
}

// Snapshot is the immutable state of the entire companion timer at one instant.
type Snapshot struct {
	OpponentNinja   string
	NinjaMatched    bool
	ScrollName      string
	ScrollFull      string
	ScrollSec       float64
	LeadTimeEnabled bool
	LeadTimeSeconds float64
	Slots           [SlotCount]SlotSnapshot
	AnyRunning      bool
	MinRemaining    float64
	LastEvent       string
	LastEventAt     time.Time
}

// TriggerResult describes the effect of a Trigger / TriggerScrollByName call.
type TriggerResult struct {
	Slot           Slot
	Label          string
	BaseSec        float64
	DurationSec    float64 // effective remaining seconds at trigger time (after lead-time deduction)
	LeadDeducted   float64
	ScrollName     string
	EventText      string
}

type slotRun struct {
	running  bool
	started  time.Time
	duration time.Duration
	source   string
	label    string
}

// Engine tracks the four opponent cooldown slots safely across UI, capture,
// global-hotkey, and voice goroutines.
type Engine struct {
	mu       sync.RWMutex
	book     *catalog.SkillBook
	settings Settings

	ninjaOvNorm  map[string]config.NinjaCooldownOverride
	scrollOvNorm map[string]config.ScrollCooldownOverride

	opponentName string
	ninjaSkills  catalog.NinjaSkills
	activeScroll catalog.SecretScroll

	runs        [SlotCount]slotRun
	lastEvent   string
	lastEventAt time.Time
}

// New creates a companion timer engine backed by book (defaults to catalog.DefaultSkillBook()).
func New(book *catalog.SkillBook, cfg Settings) *Engine {
	if book == nil {
		book = catalog.DefaultSkillBook()
	}
	e := &Engine{book: book}
	e.ApplySettings(cfg)
	e.ninjaSkills = book.LookupNinja("")
	return e
}

// ApplySettings updates scroll selection, lead time, and custom duration overrides without
// discarding currently running countdowns.
func (e *Engine) ApplySettings(cfg Settings) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.settings = cfg
	e.ninjaOvNorm = make(map[string]config.NinjaCooldownOverride, len(cfg.NinjaOverrides))
	for k, v := range cfg.NinjaOverrides {
		if nk := catalog.NormSkillKey(k); nk != "" {
			e.ninjaOvNorm[nk] = v
		}
	}
	e.scrollOvNorm = make(map[string]config.ScrollCooldownOverride, len(cfg.ScrollOverrides))
	for k, v := range cfg.ScrollOverrides {
		if nk := catalog.NormSkillKey(k); nk != "" {
			e.scrollOvNorm[nk] = v
		}
	}
	e.activeScroll = e.resolveScrollLocked(cfg.SelectedScroll)
}

func (e *Engine) resolveScrollLocked(query string) catalog.SecretScroll {
	if sc, ok := e.book.LookupScroll(query); ok {
		return sc
	}
	if sc, ok := e.book.LookupScroll(catalog.DefaultScrollName); ok {
		return sc
	}
	if list := e.book.Scrolls(); len(list) > 0 {
		return list[0]
	}
	return catalog.SecretScroll{Name: "禁术·阴愈伤灭", ShortName: "霸体", MaxLevelSeconds: 35}
}

// EffectiveScrollSeconds returns the active cooldown (with user scroll override applied)
// for a given scroll shortName or full name.
func (e *Engine) EffectiveScrollSeconds(scrollName string) float64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	sc := e.resolveScrollLocked(scrollName)
	return e.scrollSecondsLocked(sc)
}

func (e *Engine) scrollSecondsLocked(sc catalog.SecretScroll) float64 {
	for _, key := range []string{sc.ShortName, sc.Name} {
		if ov, ok := e.scrollOvNorm[catalog.NormSkillKey(key)]; ok && ov.Seconds > 0 {
			return ov.Seconds
		}
	}
	if sc.MaxLevelSeconds > 0 {
		return sc.MaxLevelSeconds
	}
	return 25
}

func (e *Engine) ninjaOverrideLocked() (config.NinjaCooldownOverride, bool) {
	for _, key := range []string{e.opponentName, e.ninjaSkills.NinjaName} {
		nk := catalog.NormSkillKey(key)
		if nk == "" {
			continue
		}
		if ov, ok := e.ninjaOvNorm[nk]; ok {
			return ov, true
		}
	}
	if e.ninjaSkills.NinjaID > 0 {
		if ov, ok := e.ninjaOvNorm[fmt.Sprintf("%d", e.ninjaSkills.NinjaID)]; ok {
			return ov, true
		}
	}
	return config.NinjaCooldownOverride{}, false
}

// SetOpponentNinja syncs the opponent ninja detected by the main timer (or manual NinjaQuery)
// and resolves skill 1 / skill 2 names and cooldowns from vision_catalog.json.
// Returns true if the resolved ninja changed.
func (e *Engine) SetOpponentNinja(name string) bool {
	trimmed := strings.TrimSpace(name)
	e.mu.Lock()
	defer e.mu.Unlock()
	if trimmed == e.opponentName {
		return false
	}
	e.opponentName = trimmed
	e.ninjaSkills = e.book.LookupNinja(trimmed)
	return true
}

// SetScroll switches the active opponent secret scroll (by name, shortName, or alias).
func (e *Engine) SetScroll(query string) catalog.SecretScroll {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.activeScroll = e.resolveScrollLocked(query)
	e.settings.SelectedScroll = e.activeScroll.ShortName
	return e.activeScroll
}

// ActiveScroll returns the currently selected secret scroll.
func (e *Engine) ActiveScroll() catalog.SecretScroll {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeScroll
}

// Trigger starts (or restarts) the countdown for slot using its effective cooldown
// and optional lead-time compensation.
func (e *Engine) Trigger(slot Slot, now time.Time, source string) TriggerResult {
	if slot < 0 || slot >= SlotCount {
		return TriggerResult{}
	}
	if now.IsZero() {
		now = time.Now()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.triggerLocked(slot, now, source)
}

// TriggerScrollByName switches the active secret scroll to scrollQuery (if recognized)
// and immediately triggers the scroll slot with that scroll's max-level (or user-edited) cooldown.
func (e *Engine) TriggerScrollByName(scrollQuery string, now time.Time, source string) TriggerResult {
	if now.IsZero() {
		now = time.Now()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if sc, ok := e.book.LookupScroll(scrollQuery); ok {
		e.activeScroll = sc
		e.settings.SelectedScroll = sc.ShortName
	}
	return e.triggerLocked(SlotScroll, now, source)
}

func (e *Engine) triggerLocked(slot Slot, now time.Time, source string) TriggerResult {
	baseSec, label, _ := e.effectiveSlotLocked(slot)
	lead := 0.0
	if e.settings.LeadTimeEnabled && e.settings.LeadTimeSeconds > 0 {
		lead = e.settings.LeadTimeSeconds
	}
	remSec := baseSec - lead
	if remSec < 0.5 {
		remSec = math.Min(baseSec, 0.5)
		lead = math.Max(0, baseSec-remSec)
	}
	baseDur := time.Duration(math.Round(baseSec * float64(time.Second)))
	leadDur := time.Duration(math.Round(lead * float64(time.Second)))
	e.runs[slot] = slotRun{
		running:  true,
		started:  now.Add(-leadDur),
		duration: baseDur,
		source:   source,
		label:    label,
	}
	src := strings.TrimSpace(source)
	if src == "" {
		src = "触发"
	}
	var ev string
	if lead > 0 {
		ev = fmt.Sprintf("%s：%s (%s - 提前%s = %s)", src, label, formatSecShort(baseSec), formatSecShort(lead), formatSecShort(remSec))
	} else {
		ev = fmt.Sprintf("%s：%s (%s)", src, label, formatSecShort(baseSec))
	}
	e.lastEvent = ev
	e.lastEventAt = now
	return TriggerResult{
		Slot:         slot,
		Label:        label,
		BaseSec:      baseSec,
		DurationSec:  remSec,
		LeadDeducted: lead,
		ScrollName:   e.activeScroll.ShortName,
		EventText:    ev,
	}
}

// Clear stops a single slot's countdown (e.g. right-click cancel).
func (e *Engine) Clear(slot Slot, source string) {
	if slot < 0 || slot >= SlotCount {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.runs[slot] = slotRun{}
	if strings.TrimSpace(source) != "" {
		e.lastEvent = fmt.Sprintf("%s：清除%s", source, slot.String())
		e.lastEventAt = time.Now()
	}
}

// ResetAll stops all four slot countdowns (e.g. on match/round end or manual reset).
func (e *Engine) ResetAll(source string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	hadAny := false
	for i := range e.runs {
		if e.runs[i].running {
			hadAny = true
		}
		e.runs[i] = slotRun{}
	}
	if strings.TrimSpace(source) != "" {
		e.lastEvent = source
		e.lastEventAt = time.Now()
	}
	return hadAny
}

// AnyRunning reports whether any of the four slots still has remaining time at now.
func (e *Engine) AnyRunning(now time.Time) bool {
	if now.IsZero() {
		now = time.Now()
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, r := range e.runs {
		if r.running && r.started.Add(r.duration).After(now) {
			return true
		}
	}
	return false
}

// Snapshot returns a full render-ready snapshot of all four slots at now.
func (e *Engine) Snapshot(now time.Time) Snapshot {
	if now.IsZero() {
		now = time.Now()
	}
	e.mu.RLock()
	defer e.mu.RUnlock()

	scrollSec := e.scrollSecondsLocked(e.activeScroll)
	if e.settings.CustomScrollSec > 0 {
		scrollSec = e.settings.CustomScrollSec
	}
	snap := Snapshot{
		OpponentNinja:   e.opponentName,
		NinjaMatched:    e.ninjaSkills.Matched,
		ScrollName:      e.activeScroll.ShortName,
		ScrollFull:      e.activeScroll.Name,
		ScrollSec:       scrollSec,
		LeadTimeEnabled: e.settings.LeadTimeEnabled,
		LeadTimeSeconds: e.settings.LeadTimeSeconds,
		LastEvent:       e.lastEvent,
		LastEventAt:     e.lastEventAt,
	}

	minRem := math.Inf(1)
	for i := Slot(0); i < SlotCount; i++ {
		durSec, subtitle, estimated := e.effectiveSlotLocked(i)
		r := e.runs[i]
		ss := SlotSnapshot{
			Slot:        i,
			Title:       i.String(),
			Subtitle:    subtitle,
			DurationSec: durSec,
			Estimated:   estimated,
			DisplayText: "就绪",
		}
		if r.running {
			rem := r.started.Add(r.duration).Sub(now).Seconds()
			if rem > 0 {
				ss.Running = true
				ss.RemainingSec = rem
				ss.DisplayText = timerapp.FormatCD([]float64{rem})
				if r.duration > 0 {
					ss.Progress = clamp01(rem / r.duration.Seconds())
					ss.DurationSec = r.duration.Seconds()
				}
				ss.Source = r.source
				snap.AnyRunning = true
				if rem < minRem {
					minRem = rem
				}
			}
		}
		snap.Slots[i] = ss
	}
	if !math.IsInf(minRem, 1) {
		snap.MinRemaining = minRem
	}
	return snap
}

func (e *Engine) effectiveSlotLocked(slot Slot) (seconds float64, subtitle string, estimated bool) {
	switch slot {
	case SlotSkill1:
		subtitle = e.ninjaSkills.Skill1Name
		if subtitle == "" {
			subtitle = "一技能"
		}
		if e.settings.CustomSkill1Sec > 0 {
			return e.settings.CustomSkill1Sec, subtitle + "（覆盖）", false
		}
		if ov, ok := e.ninjaOverrideLocked(); ok && ov.Skill1Sec > 0 {
			return ov.Skill1Sec, subtitle + "（已改）", false
		}
		return e.ninjaSkills.Skill1Seconds, subtitle, e.ninjaSkills.Skill1Estimated

	case SlotSkill2:
		subtitle = e.ninjaSkills.Skill2Name
		if subtitle == "" {
			subtitle = "二技能"
		}
		if e.settings.CustomSkill2Sec > 0 {
			return e.settings.CustomSkill2Sec, subtitle + "（覆盖）", false
		}
		if ov, ok := e.ninjaOverrideLocked(); ok && ov.Skill2Sec > 0 {
			return ov.Skill2Sec, subtitle + "（已改）", false
		}
		return e.ninjaSkills.Skill2Seconds, subtitle, e.ninjaSkills.Skill2Estimated

	case SlotScroll:
		name := e.activeScroll.ShortName
		if name == "" {
			name = e.activeScroll.Name
		}
		if e.settings.CustomScrollSec > 0 {
			return e.settings.CustomScrollSec, name + "（覆盖）", false
		}
		sec := e.scrollSecondsLocked(e.activeScroll)
		if sec != e.activeScroll.MaxLevelSeconds {
			return sec, name + "（已改）", false
		}
		return sec, name, false

	case SlotSummon:
		sec := e.settings.SummonSec
		if sec <= 0 {
			sec = e.book.SummonCooldownSeconds()
		}
		return sec, fmt.Sprintf("固定 %s", formatSecShort(sec)), false
	}
	return 10, "", true
}

func formatSecShort(sec float64) string {
	if math.Abs(sec-math.Round(sec)) < 1e-6 {
		return fmt.Sprintf("%.0fs", math.Round(sec))
	}
	return fmt.Sprintf("%.1fs", sec)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
