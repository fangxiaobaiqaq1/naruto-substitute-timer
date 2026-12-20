package ui

import (
	"fmt"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	timerapp "narutotimer/internal/app"
	"narutotimer/internal/catalog"
	"narutotimer/internal/config"
	"narutotimer/internal/hotkey"
	"narutotimer/internal/ninja"
	"narutotimer/internal/subtimer"
	"narutotimer/internal/voice"
	"narutotimer/internal/win32"
)

const (
	subHotkeySkill1 = 101
	subHotkeySkill2 = 102
	subHotkeyScroll = 103
	subHotkeySummon = 104
	subHotkeyReset  = 105
	subHotkeyVoice  = 106

	subTimerTitle = "副计时 · 对面技能"
)

var (
	subTileBG      = color.NRGBA{R: 13, G: 33, B: 45, A: 255}
	subTileHoverBG = color.NRGBA{R: 20, G: 49, B: 66, A: 255}
	subTileLiveBG  = color.NRGBA{R: 12, G: 44, B: 58, A: 255}
	subTileWarnBG  = color.NRGBA{R: 48, G: 35, B: 18, A: 255}
	subBadgeBG     = color.NRGBA{R: 24, G: 56, B: 74, A: 255}
	subVoiceOnCol  = color.NRGBA{R: 84, G: 230, B: 164, A: 255}
)

// subTimerState holds all state for the separate companion timer window,
// its global hotkeys, and local offline Zipformer 3.3M neural voice recognition.
type subTimerState struct {
	subMu             sync.Mutex
	subEngine         *subtimer.Engine
	subHotkeys        *hotkey.Manager
	subVoice          *voice.Engine
	subVoiceParser    *voice.Parser
	subVoiceTemplates *voice.TemplateStore
	subHotkeyInfo     string
	subVoiceInfo      string
	subVoiceReady     bool
	subVoiceErr       string
	subVoiceLast      string
	subVoiceHeardRaw  string
	subVoiceLastAt    time.Time
	subLastOpp        string
	subLastSig        string
	subRevision       uint64

	// UI widgets (Fyne UI goroutine only)
	subWin           fyne.Window
	subSettingsWin   fyne.Window
	subSettingsChk   *widget.Check // checkbox inside main Settings -> 常规 tab
	subOppLabel      *canvas.Text
	subLeadBadge     *canvas.Text
	subScrollSelect  *widget.Select
	subScrollMap     map[string]string // option label -> shortName
	subScrollRev     map[string]string // shortName -> option label
	subVoiceBtn      *widget.Button
	subFooterLabel   *canvas.Text
	subTiles         [subtimer.SlotCount]*subTimerTile
	subHotkeyStatus  *widget.Label
	subVoiceStatus   *widget.Label
	subVoiceTestLbl  *widget.Label
	subVoiceHeardLbl *widget.Label
	subMicLevelBar   *widget.ProgressBar
	subSyncingSel    bool
}

func subTimerSettingsFromConfig(c config.SubTimerConfig) subtimer.Settings {
	c = normalizedSubTimerConfig(c)
	return subtimer.Settings{
		SelectedScroll:  c.SelectedScroll,
		LeadTimeEnabled: c.LeadTimeEnabled,
		LeadTimeSeconds: c.LeadTimeSeconds,
		CustomSkill1Sec: c.CustomSkill1Sec,
		CustomSkill2Sec: c.CustomSkill2Sec,
		CustomScrollSec: c.CustomScrollSec,
		SummonSec:       c.SummonSec,
		NinjaOverrides:  c.NinjaOverrides,
		ScrollOverrides: c.ScrollOverrides,
	}
}

func normalizedSubTimerConfig(c config.SubTimerConfig) config.SubTimerConfig {
	def := config.DefaultSubTimerConfig()
	if c.Opacity < 0.40 || c.Opacity > 1.00 {
		c.Opacity = def.Opacity
	}
	if c.SummonSec <= 0 {
		c.SummonSec = def.SummonSec
	}
	if strings.TrimSpace(c.SelectedScroll) == "" {
		c.SelectedScroll = def.SelectedScroll
	}
	if c.LeadTimeSeconds < 0 || c.LeadTimeSeconds > 10 {
		c.LeadTimeSeconds = def.LeadTimeSeconds
	}
	switch c.VoiceEngine {
	case "auto", "sensevoice", "sherpa", "cloud", "sapi":
	default:
		c.VoiceEngine = def.VoiceEngine
	}
	if c.VoiceMicGain < 0.5 || c.VoiceMicGain > 6.0 {
		c.VoiceMicGain = def.VoiceMicGain
	}
	if strings.TrimSpace(c.VoiceCloudProvider) == "" {
		c.VoiceCloudProvider = def.VoiceCloudProvider
	}
	preset := voice.FindCloudPreset(c.VoiceCloudProvider)
	if strings.TrimSpace(c.VoiceCloudURL) == "" && preset.DefaultURL != "" {
		c.VoiceCloudURL = preset.DefaultURL
	}
	if strings.TrimSpace(c.VoiceCloudModel) == "" && preset.DefaultModel != "" {
		c.VoiceCloudModel = preset.DefaultModel
	}
	switch c.VoiceLanguage {
	case "zh", "yue", "multi":
	default:
		c.VoiceLanguage = def.VoiceLanguage
	}
	if c.VoiceMinConfidence < 0.20 || c.VoiceMinConfidence > 0.95 {
		c.VoiceMinConfidence = def.VoiceMinConfidence
	}
	if c.VoiceThreshold < 0.05 || c.VoiceThreshold > 0.90 {
		c.VoiceThreshold = def.VoiceThreshold
	}
	if c.VoiceDebounceMS <= 0 {
		c.VoiceDebounceMS = def.VoiceDebounceMS
	}
	book := catalog.DefaultSkillBook()
	if !c.StarredScrollsInit {
		c.StarredScrollsInit = true
		if len(c.StarredScrolls) == 0 {
			c.StarredScrolls = book.DefaultStarredScrolls()
		}
	}
	if !c.StarredSummonsInit {
		c.StarredSummonsInit = true
		if len(c.StarredSummons) == 0 {
			c.StarredSummons = book.DefaultStarredSummons()
		}
	}
	return c
}

func (s *session) buildVoiceCustomKeywordsLocked(opp string) voice.CustomKeywords {
	st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	return voice.CustomKeywords{
		Skill1:          st.CustomSkill1Keywords,
		Skill2:          st.CustomSkill2Keywords,
		Scroll:          st.CustomScrollKeywords,
		Summon:          st.CustomSummonKeywords,
		Reset:           st.CustomResetKeywords,
		CustomSummons:   st.CustomSummons,
		OpponentNinja:   opp,
		NinjaOverrides:  st.NinjaOverrides,
		ScrollOverrides: st.ScrollOverrides,
		SummonOverrides: st.SummonOverrides,
	}
}

func (s *session) initSubTimer() {
	s.mu.Lock()
	stCfg := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	s.cfg.UI.SubTimer = stCfg
	customKW := s.buildVoiceCustomKeywordsLocked(s.opponentNinja())
	s.mu.Unlock()

	book := catalog.DefaultSkillBook()
	tplPath := s.voiceTemplatesPath()
	s.subMu.Lock()
	if s.subEngine == nil {
		s.subEngine = subtimer.New(book, subTimerSettingsFromConfig(stCfg))
	}
	if s.subVoiceParser == nil {
		s.subVoiceParser = voice.NewParser(book)
		s.subVoiceParser.ApplyCustom(customKW)
	}
	if s.subVoiceTemplates == nil {
		s.subVoiceTemplates = voice.NewTemplateStore(tplPath)
	}
	s.subMu.Unlock()
}

func (s *session) voiceTemplatesPath() string {
	s.mu.Lock()
	cfgPath := strings.TrimSpace(s.cfgPath)
	s.mu.Unlock()
	if cfgPath != "" {
		return filepath.Join(filepath.Dir(cfgPath), "voice_templates.json")
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(cacheRoot) == "" {
		cacheRoot = os.TempDir()
	}
	return filepath.Join(cacheRoot, "naruto-timer", "voice_templates.json")
}

// bindHeardPhraseToTarget appends an ASR-transcribed phrase (e.g. a user's accented
// reading like "把地" -> 霸体 or "撒" -> 解术·散) to the corresponding custom alias list,
// persists config.json, and hot-reloads the voice parser immediately.
func (s *session) bindHeardPhraseToTarget(phrase string, kind voice.CommandKind, scrollName string) (bool, error) {
	phrase = strings.TrimSpace(strings.Trim(phrase, "。，、！？.,!? "))
	if phrase == "" || utf8.RuneCountInString(phrase) > 10 {
		return false, nil
	}
	appendUnique := func(list []string, item string) ([]string, bool) {
		for _, v := range list {
			if strings.EqualFold(strings.TrimSpace(v), item) {
				return list, false
			}
		}
		return append(list, item), true
	}

	s.mu.Lock()
	next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	changed := false
	switch kind {
	case voice.CommandSkill1:
		next.CustomSkill1Keywords, changed = appendUnique(next.CustomSkill1Keywords, phrase)
	case voice.CommandSkill2:
		next.CustomSkill2Keywords, changed = appendUnique(next.CustomSkill2Keywords, phrase)
	case voice.CommandScroll:
		next.CustomScrollKeywords, changed = appendUnique(next.CustomScrollKeywords, phrase)
	case voice.CommandSummon:
		if scrollName != "" && scrollName != "通灵" {
			if next.SummonOverrides == nil {
				next.SummonOverrides = make(map[string]config.SummonAliasOverride)
			}
			ov := next.SummonOverrides[scrollName]
			ov.Aliases, changed = appendUnique(ov.Aliases, phrase)
			next.SummonOverrides[scrollName] = ov
		} else {
			next.CustomSummonKeywords, changed = appendUnique(next.CustomSummonKeywords, phrase)
		}
	case voice.CommandScrollNamed:
		if scrollName == "" {
			scrollName = next.SelectedScroll
		}
		if next.ScrollOverrides == nil {
			next.ScrollOverrides = make(map[string]config.ScrollCooldownOverride)
		}
		ov := next.ScrollOverrides[scrollName]
		ov.Aliases, changed = appendUnique(ov.Aliases, phrase)
		next.ScrollOverrides[scrollName] = ov
	}
	var snapshot config.Snapshot
	if changed {
		s.cfg.UI.SubTimer = next
		snapshot = s.settingsSnapshotLocked()
	}
	s.mu.Unlock()

	if !changed {
		return false, nil
	}
	if err := snapshot.Save(); err != nil {
		return false, err
	}
	s.syncSubTimerVoiceKeywords()
	return true, nil
}

// syncSubTimerVoiceKeywords updates the parser with current custom aliases,
// per-ninja nicknames, scroll overrides, and opponent ninja, and hot-reloads
// the live Zipformer KWS stream without interrupting audio capture.
func (s *session) syncSubTimerVoiceKeywords() {
	s.mu.Lock()
	opp := s.opponentNinja()
	if opp == "" {
		recent, _ := s.recentOpponentDisplay()
		opp = recent
	}
	customKW := s.buildVoiceCustomKeywordsLocked(opp)
	s.mu.Unlock()

	s.subMu.Lock()
	parser := s.subVoiceParser
	ve := s.subVoice
	s.subMu.Unlock()

	if parser != nil {
		parser.ApplyCustom(customKW)
	}
	if ve != nil && ve.Running() {
		ve.ReloadKeywords()
	}
}

// toggleSubTimerWindow opens or hides the separate companion timer window and
// persists the user's choice.
func (s *session) toggleSubTimerWindow() {
	if s.subWin != nil && s.isSubTimerVisible() {
		showSettingsError(s.setSubTimerEnabled(false), s.dialogWindow())
		return
	}
	showSettingsError(s.setSubTimerEnabled(true), s.dialogWindow())
}

func (s *session) isSubTimerVisible() bool {
	s.mu.Lock()
	enabled := s.cfg.UI.SubTimer.Enabled
	s.mu.Unlock()
	return enabled && s.subWin != nil
}

func (s *session) setSubTimerEnabled(on bool) error {
	s.initSubTimer()
	s.mu.Lock()
	s.cfg.UI.SubTimer.Enabled = on
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()

	err := snapshot.Save()
	if on {
		s.openSubTimerWindow()
	} else {
		s.closeSubTimerWindow(false)
	}
	s.syncSubTimerSettingsCheck()
	return err
}

func (s *session) syncSubTimerSettingsCheck() {
	if s.subSettingsChk == nil {
		return
	}
	s.mu.Lock()
	on := s.cfg.UI.SubTimer.Enabled
	s.mu.Unlock()
	if s.subSettingsChk.Checked != on {
		cb := s.subSettingsChk.OnChanged
		s.subSettingsChk.OnChanged = nil
		s.subSettingsChk.SetChecked(on)
		s.subSettingsChk.OnChanged = cb
	}
}

func (s *session) openSubTimerWindow() {
	s.initSubTimer()
	if s.subWin != nil {
		s.subWin.Show()
		s.subWin.RequestFocus()
		s.applySubTimerWindowAppearance()
		s.startSubTimerInputs()
		s.refreshSubTimerNow()
		return
	}

	app := fyne.CurrentApp()
	if app == nil {
		return
	}
	w := app.NewWindow(subTimerTitle)
	w.SetPadded(false)
	s.subWin = w

	w.SetCloseIntercept(func() {
		s.rememberSubTimerPosition()
		s.mu.Lock()
		s.cfg.UI.SubTimer.Enabled = false
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		_ = snapshot.Save()
		s.closeSubTimerWindow(false)
		s.syncSubTimerSettingsCheck()
	})

	w.SetContent(s.buildSubTimerContent())
	w.Resize(fyne.NewSize(404, 272))
	w.Show()

	s.syncSubTimerOpponent()
	s.startSubTimerInputs()
	s.refreshSubTimerNow()

	go func() {
		if !s.wait(120 * time.Millisecond) {
			return
		}
		fyne.Do(func() {
			if s.stopped() || s.subWin != w {
				return
			}
			s.restoreSubTimerPosition()
			s.applySubTimerWindowAppearance()
		})
	}()
}

func (s *session) closeSubTimerWindow(shutdown bool) {
	s.stopSubTimerInputs()
	if s.subSettingsWin != nil && shutdown {
		s.subSettingsWin.Close()
		s.subSettingsWin = nil
	}
	if s.subWin != nil {
		if shutdown {
			s.subWin.Close()
			s.subWin = nil
		} else {
			s.subWin.Hide()
		}
	}
}

func (s *session) shutdownSubTimer() {
	s.stopSubTimerInputs()
	if s.subSettingsWin != nil {
		s.subSettingsWin.Hide()
	}
	if s.subWin != nil {
		s.subWin.Hide()
	}
}

func (s *session) buildSubTimerContent() fyne.CanvasObject {
	s.subOppLabel = canvas.NewText("对面：待识别忍者", tagIdle)
	s.subOppLabel.TextSize = 13
	s.subOppLabel.TextStyle = fyne.TextStyle{Bold: true}

	s.subLeadBadge = canvas.NewText("", clockWarn)
	s.subLeadBadge.TextSize = 11

	s.subVoiceBtn = widget.NewButton("语音关", s.toggleSubTimerVoice)
	s.subVoiceBtn.Importance = widget.LowImportance
	resetBtn := widget.NewButton("重置", func() {
		s.subEngine.ResetAll("手动重置全部")
		s.refreshSubTimerNow()
	})
	resetBtn.Importance = widget.LowImportance
	cfgBtn := widget.NewButton("设置", s.openSubTimerSettings)
	cfgBtn.Importance = widget.LowImportance

	header := container.NewBorder(
		nil, nil,
		container.NewHBox(container.NewCenter(s.subOppLabel), container.NewCenter(s.subLeadBadge)),
		container.NewHBox(s.subVoiceBtn, resetBtn, cfgBtn),
	)

	// Quick secret-scroll selector reflecting official Lv.30 CDs + any user edits.
	scrollOptions, optToShort, shortToOpt := s.buildScrollSelectOptions()
	s.subScrollMap = optToShort
	s.subScrollRev = shortToOpt

	scrollLbl := canvas.NewText("秘卷", tagIdle)
	scrollLbl.TextSize = 11
	s.subScrollSelect = widget.NewSelect(scrollOptions, func(choice string) {
		if s.subSyncingSel {
			return
		}
		short := s.subScrollMap[choice]
		if short == "" {
			return
		}
		sc := s.subEngine.SetScroll(short)
		s.mu.Lock()
		s.cfg.UI.SubTimer.SelectedScroll = sc.ShortName
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		_ = snapshot.Save()
		s.refreshSubTimerNow()
	})
	s.subSyncingSel = true
	if opt, ok := s.subScrollRev[s.subEngine.ActiveScroll().ShortName]; ok {
		s.subScrollSelect.SetSelected(opt)
	} else if len(scrollOptions) > 0 {
		s.subScrollSelect.SetSelected(scrollOptions[0])
	}
	s.subSyncingSel = false

	scrollRow := container.NewBorder(nil, nil, container.NewCenter(scrollLbl), nil, s.subScrollSelect)

	// Four clickable countdown cards in a balanced 2x2 grid.
	for i := subtimer.Slot(0); i < subtimer.SlotCount; i++ {
		slot := i
		s.subTiles[i] = newSubTimerTile(
			slot.String(),
			func() {
				s.subEngine.Trigger(slot, time.Now(), "手动点击")
				s.refreshSubTimerNow()
			},
			func() {
				s.subEngine.Clear(slot, "手动")
				s.refreshSubTimerNow()
			},
		)
	}
	grid := container.NewGridWithColumns(2,
		s.subTiles[subtimer.SlotSkill1],
		s.subTiles[subtimer.SlotSkill2],
		s.subTiles[subtimer.SlotScroll],
		s.subTiles[subtimer.SlotSummon],
	)

	s.subFooterLabel = canvas.NewText("点击卡片或按快捷键计时 · 右键单格清除", tagIdle)
	s.subFooterLabel.TextSize = 11

	body := container.NewBorder(
		container.NewVBox(header, scrollRow),
		s.subFooterLabel,
		nil, nil,
		grid,
	)
	bg := canvas.NewRectangle(glassBG)
	return container.NewStack(bg, container.New(layout.NewCustomPaddedLayout(8, 8, 10, 10), body))
}

func containsStarKey(list []string, name string) bool {
	target := catalog.NormSkillKey(name)
	if target == "" {
		return false
	}
	for _, item := range list {
		if catalog.NormSkillKey(item) == target {
			return true
		}
	}
	return false
}

func toggleStarInSlice(list []string, name string) ([]string, bool) {
	name = strings.TrimSpace(name)
	target := catalog.NormSkillKey(name)
	if target == "" {
		return list, false
	}
	out := make([]string, 0, len(list)+1)
	removed := false
	for _, item := range list {
		if catalog.NormSkillKey(item) == target {
			removed = true
			continue
		}
		out = append(out, item)
	}
	if removed {
		return out, false
	}
	return append(out, name), true
}

func (s *session) starredScrollSet() map[string]bool {
	s.mu.Lock()
	list := append([]string(nil), normalizedSubTimerConfig(s.cfg.UI.SubTimer).StarredScrolls...)
	s.mu.Unlock()
	m := make(map[string]bool, len(list))
	for _, v := range list {
		if k := catalog.NormSkillKey(v); k != "" {
			m[k] = true
		}
	}
	return m
}

func (s *session) starredSummonSet() map[string]bool {
	s.mu.Lock()
	list := append([]string(nil), normalizedSubTimerConfig(s.cfg.UI.SubTimer).StarredSummons...)
	s.mu.Unlock()
	m := make(map[string]bool, len(list))
	for _, v := range list {
		if k := catalog.NormSkillKey(v); k != "" {
			m[k] = true
		}
	}
	return m
}

func (s *session) starredNinjaSet() map[string]bool {
	s.mu.Lock()
	list := append([]string(nil), normalizedSubTimerConfig(s.cfg.UI.SubTimer).StarredNinjas...)
	s.mu.Unlock()
	m := make(map[string]bool, len(list))
	for _, v := range list {
		if k := catalog.NormSkillKey(v); k != "" {
			m[k] = true
		}
	}
	return m
}

func (s *session) toggleScrollStar(shortName string) (bool, error) {
	s.mu.Lock()
	next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	var starred bool
	next.StarredScrolls, starred = toggleStarInSlice(next.StarredScrolls, shortName)
	next.StarredScrollsInit = true
	s.cfg.UI.SubTimer = next
	snap := s.settingsSnapshotLocked()
	s.mu.Unlock()
	err := snap.Save()
	s.refreshSubTimerScrollDropdown()
	return starred, err
}

func (s *session) toggleSummonStar(name string) (bool, error) {
	s.mu.Lock()
	next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	var starred bool
	next.StarredSummons, starred = toggleStarInSlice(next.StarredSummons, name)
	next.StarredSummonsInit = true
	s.cfg.UI.SubTimer = next
	snap := s.settingsSnapshotLocked()
	s.mu.Unlock()
	return starred, snap.Save()
}

func (s *session) toggleNinjaStar(name string) (bool, error) {
	s.mu.Lock()
	next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	var starred bool
	next.StarredNinjas, starred = toggleStarInSlice(next.StarredNinjas, name)
	s.cfg.UI.SubTimer = next
	snap := s.settingsSnapshotLocked()
	s.mu.Unlock()
	return starred, snap.Save()
}

func (s *session) addCustomSummon(rawName string) (string, bool, error) {
	name := strings.TrimSpace(rawName)
	if name == "" {
		return "", false, fmt.Errorf("通灵名称不能为空")
	}
	if utf8.RuneCountInString(name) > 12 {
		return "", false, fmt.Errorf("通灵名称请控制在 12 个字以内")
	}
	s.mu.Lock()
	next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	exists := false
	for _, sm := range catalog.DefaultSkillBook().Summons(next.CustomSummons...) {
		if catalog.NormSkillKey(sm.Name) == catalog.NormSkillKey(name) {
			exists = true
			name = sm.Name
			break
		}
	}
	if !exists {
		next.CustomSummons = append(next.CustomSummons, name)
	}
	// Automatically star newly added custom summon so it floats to the top right away!
	if !containsStarKey(next.StarredSummons, name) {
		next.StarredSummons = append(next.StarredSummons, name)
		next.StarredSummonsInit = true
	}
	s.cfg.UI.SubTimer = next
	snap := s.settingsSnapshotLocked()
	s.mu.Unlock()
	if err := snap.Save(); err != nil {
		return name, !exists, err
	}
	s.syncSubTimerVoiceKeywords()
	return name, !exists, nil
}

func (s *session) removeCustomSummon(name string) error {
	target := catalog.NormSkillKey(name)
	s.mu.Lock()
	next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	kept := make([]string, 0, len(next.CustomSummons))
	for _, v := range next.CustomSummons {
		if catalog.NormSkillKey(v) == target {
			continue
		}
		kept = append(kept, v)
	}
	next.CustomSummons = kept
	if next.SummonOverrides != nil {
		delete(next.SummonOverrides, name)
	}
	if containsStarKey(next.StarredSummons, name) {
		next.StarredSummons, _ = toggleStarInSlice(next.StarredSummons, name)
	}
	s.cfg.UI.SubTimer = next
	snap := s.settingsSnapshotLocked()
	s.mu.Unlock()
	if s.subVoiceTemplates != nil {
		s.subVoiceTemplates.RemoveTarget(voice.CommandSummon, name)
	}
	if err := snap.Save(); err != nil {
		return err
	}
	s.syncSubTimerVoiceKeywords()
	return nil
}

func (s *session) sortScrollsByStar(raw []catalog.SecretScroll) []catalog.SecretScroll {
	stars := s.starredScrollSet()
	starred := make([]catalog.SecretScroll, 0, len(raw))
	rest := make([]catalog.SecretScroll, 0, len(raw))
	for _, sc := range raw {
		if stars[catalog.NormSkillKey(sc.ShortName)] {
			starred = append(starred, sc)
		} else {
			rest = append(rest, sc)
		}
	}
	return append(starred, rest...)
}

func (s *session) sortSummonsByStar(raw []catalog.SummonBeast) []catalog.SummonBeast {
	stars := s.starredSummonSet()
	starred := make([]catalog.SummonBeast, 0, len(raw))
	rest := make([]catalog.SummonBeast, 0, len(raw))
	for _, sm := range raw {
		if stars[catalog.NormSkillKey(sm.Name)] {
			starred = append(starred, sm)
		} else {
			rest = append(rest, sm)
		}
	}
	return append(starred, rest...)
}

func (s *session) sortNinjasByStar(raw []catalog.NinjaSkills) []catalog.NinjaSkills {
	stars := s.starredNinjaSet()
	starred := make([]catalog.NinjaSkills, 0, len(raw))
	rest := make([]catalog.NinjaSkills, 0, len(raw))
	for _, n := range raw {
		if stars[catalog.NormSkillKey(n.NinjaName)] {
			starred = append(starred, n)
		} else {
			rest = append(rest, n)
		}
	}
	return append(starred, rest...)
}

func (s *session) buildScrollSelectOptions() (options []string, optToShort map[string]string, shortToOpt map[string]string) {
	book := catalog.DefaultSkillBook()
	stars := s.starredScrollSet()
	scrolls := s.sortScrollsByStar(book.Scrolls())
	options = make([]string, 0, len(scrolls))
	optToShort = make(map[string]string, len(scrolls))
	shortToOpt = make(map[string]string, len(scrolls))
	for _, sc := range scrolls {
		eff := sc.MaxLevelSeconds
		if s.subEngine != nil {
			eff = s.subEngine.EffectiveScrollSeconds(sc.ShortName)
		}
		secStr := formatSubCD(eff)
		tag := ""
		if math.Abs(eff-sc.MaxLevelSeconds) > 1e-6 {
			tag = " · 已改"
		}
		prefix := ""
		if stars[catalog.NormSkillKey(sc.ShortName)] {
			prefix = "★ "
		}
		label := fmt.Sprintf("%s%s (%s%s)", prefix, sc.ShortName, secStr, tag)
		options = append(options, label)
		optToShort[label] = sc.ShortName
		shortToOpt[sc.ShortName] = label
	}
	return
}

func (s *session) refreshSubTimerScrollDropdown() {
	if s.subScrollSelect == nil {
		return
	}
	opts, optToShort, shortToOpt := s.buildScrollSelectOptions()
	s.subScrollMap = optToShort
	s.subScrollRev = shortToOpt
	s.subSyncingSel = true
	s.subScrollSelect.Options = opts
	if opt, ok := shortToOpt[s.subEngine.ActiveScroll().ShortName]; ok {
		s.subScrollSelect.SetSelected(opt)
	}
	s.subScrollSelect.Refresh()
	s.subSyncingSel = false
}

// ---------- Global Hotkeys & Offline Voice Integration ----------

func (s *session) startSubTimerInputs() {
	s.rebindSubTimerHotkeys()
	s.syncSubTimerVoiceKeywords()
	s.mu.Lock()
	voiceOn := s.cfg.UI.SubTimer.VoiceEnabled
	s.mu.Unlock()
	if voiceOn {
		s.startSubTimerVoice(false)
	} else {
		s.stopSubTimerVoice()
	}
}

func (s *session) stopSubTimerInputs() {
	s.subMu.Lock()
	hk := s.subHotkeys
	s.subHotkeys = nil
	s.subMu.Unlock()
	if hk != nil {
		hk.Close()
	}
	s.stopSubTimerVoice()
}

func (s *session) rebindSubTimerHotkeys() {
	s.mu.Lock()
	st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	s.mu.Unlock()

	s.subMu.Lock()
	if s.subHotkeys == nil {
		s.subHotkeys = hotkey.New(s.handleSubTimerHotkey)
	}
	hk := s.subHotkeys
	s.subMu.Unlock()

	bindings := []hotkey.Binding{
		{ID: subHotkeySkill1, Name: "一技能", Spec: st.HotkeySkill1},
		{ID: subHotkeySkill2, Name: "二技能", Spec: st.HotkeySkill2},
		{ID: subHotkeyScroll, Name: "秘卷", Spec: st.HotkeyScroll},
		{ID: subHotkeySummon, Name: "通灵", Spec: st.HotkeySummon},
		{ID: subHotkeyReset, Name: "重置全部", Spec: st.HotkeyReset},
		{ID: subHotkeyVoice, Name: "语音静音开关", Spec: st.VoiceToggleKey},
	}
	results := hk.SetBindings(bindings)

	var errs []string
	activeCount := 0
	for _, r := range results {
		if r.Active {
			activeCount++
		} else if r.Err != "" && strings.TrimSpace(r.Spec) != "" {
			errs = append(errs, r.Name+"："+r.Err)
		}
	}
	info := fmt.Sprintf("全局快捷键已注册 %d 项", activeCount)
	if len(errs) > 0 {
		info = "快捷键提示：" + strings.Join(errs, "；")
	}
	s.subMu.Lock()
	s.subHotkeyInfo = info
	s.subMu.Unlock()

	postUI(func() {
		if s.stopped() {
			return
		}
		if s.subHotkeyStatus != nil {
			s.subHotkeyStatus.SetText(info)
		}
		s.refreshSubTimerNow()
	})
}

func (s *session) handleSubTimerHotkey(id int) {
	if s.stopped() {
		return
	}
	s.mu.Lock()
	st := s.cfg.UI.SubTimer
	s.mu.Unlock()
	now := time.Now()
	switch id {
	case subHotkeySkill1:
		s.subEngine.Trigger(subtimer.SlotSkill1, now, "快捷键 "+hotkeyLabelOrDefault(st.HotkeySkill1, "一技能"))
	case subHotkeySkill2:
		s.subEngine.Trigger(subtimer.SlotSkill2, now, "快捷键 "+hotkeyLabelOrDefault(st.HotkeySkill2, "二技能"))
	case subHotkeyScroll:
		s.subEngine.Trigger(subtimer.SlotScroll, now, "快捷键 "+hotkeyLabelOrDefault(st.HotkeyScroll, "秘卷"))
	case subHotkeySummon:
		s.subEngine.Trigger(subtimer.SlotSummon, now, "快捷键 "+hotkeyLabelOrDefault(st.HotkeySummon, "通灵"))
	case subHotkeyReset:
		s.subEngine.ResetAll("快捷键重置全部")
	case subHotkeyVoice:
		s.toggleSubTimerVoiceMute()
		return
	default:
		return
	}
	s.refreshSubTimerClock(now)
}

func hotkeyLabelOrDefault(spec, fallback string) string {
	if c, err := hotkey.ValidateSpec(spec); err == nil && c != "" {
		return c
	}
	return fallback
}

func (s *session) toggleSubTimerVoice() {
	s.mu.Lock()
	next := !s.cfg.UI.SubTimer.VoiceEnabled
	s.cfg.UI.SubTimer.VoiceEnabled = next
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	_ = snapshot.Save()

	if next {
		s.startSubTimerVoice(false)
	} else {
		s.stopSubTimerVoice()
	}
	s.refreshSubTimerNow()
}

func (s *session) toggleSubTimerVoiceMute() {
	s.subMu.Lock()
	ve := s.subVoice
	s.subMu.Unlock()
	if ve == nil || !ve.Running() {
		postUI(func() {
			if !s.stopped() {
				s.toggleSubTimerVoice()
			}
		})
		return
	}
	muted := !ve.IsMuted()
	ve.SetMuted(muted)
	s.subMu.Lock()
	if muted {
		s.subVoiceInfo = "语音已暂停（再按切换键恢复）"
	} else {
		s.subVoiceInfo = "离线语音监听中"
	}
	s.subMu.Unlock()
	s.refreshSubTimerNow()
}

func (s *session) startSubTimerVoice(forceRestart bool) {
	s.initSubTimer()
	s.syncSubTimerVoiceKeywords()
	s.mu.Lock()
	st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	exePath := s.executablePath
	s.mu.Unlock()

	if forceRestart {
		s.stopSubTimerVoice()
	}

	s.subMu.Lock()
	if s.subVoice != nil && s.subVoice.Running() {
		s.subVoice.SetMinConfidence(st.VoiceMinConfidence)
		s.subVoice.SetThreshold(st.VoiceThreshold)
		s.subVoice.SetMicGain(st.VoiceMicGain)
		s.subVoice.SetDebounce(time.Duration(st.VoiceDebounceMS) * time.Millisecond)
		s.subVoice.SetMuted(false)
		s.subMu.Unlock()
		return
	}
	ve := voice.NewEngine(
		s.subVoiceParser,
		voice.EngineOptions{
			EngineMode:     st.VoiceEngine,
			Language:       st.VoiceLanguage,
			MicDevice:      st.VoiceMicDevice,
			MicGain:        st.VoiceMicGain,
			Threshold:      st.VoiceThreshold,
			MinConfidence:  st.VoiceMinConfidence,
			Debounce:       time.Duration(st.VoiceDebounceMS) * time.Millisecond,
			ExecutablePath: exePath,
			Templates:      s.subVoiceTemplates,
			Cloud: voice.CloudASRConfig{
				Provider: st.VoiceCloudProvider,
				URL:      st.VoiceCloudURL,
				APIKey:   st.VoiceCloudAPIKey,
				Model:    st.VoiceCloudModel,
				Language: st.VoiceLanguage,
			},
		},
		s.handleVoiceEvent,
	)
	s.subVoice = ve
	s.subVoiceReady = false
	s.subVoiceErr = ""
	s.subVoiceInfo = "正在启动离线中文语音引擎…"
	s.subMu.Unlock()

	go func() {
		if err := ve.Start(); err != nil {
			s.subMu.Lock()
			if s.subVoice == ve {
				s.subVoiceErr = err.Error()
				s.subVoiceInfo = err.Error()
				s.subVoiceReady = false
			}
			s.subMu.Unlock()
			s.refreshSubTimerNow()
		}
	}()
	s.refreshSubTimerNow()
}

func (s *session) stopSubTimerVoice() {
	s.subMu.Lock()
	ve := s.subVoice
	s.subVoice = nil
	s.subVoiceReady = false
	s.subVoiceErr = ""
	s.subVoiceInfo = "语音未开启"
	s.subMu.Unlock()
	if ve != nil {
		ve.Stop()
	}
	postUI(func() {
		if s.stopped() {
			return
		}
		if s.subVoiceStatus != nil {
			s.subVoiceStatus.SetText("语音状态：未开启")
		}
		if s.subMicLevelBar != nil {
			s.subMicLevelBar.SetValue(0)
		}
	})
}

func (s *session) handleVoiceEvent(ev voice.Event) {
	if s.stopped() {
		return
	}
	switch ev.Type {
	case "level":
		lvl := float64(ev.Level)
		postUI(func() {
			if !s.stopped() && s.subMicLevelBar != nil {
				s.subMicLevelBar.SetValue(lvl)
			}
		})
		return
	case "ready":
		s.subMu.Lock()
		s.subVoiceReady = true
		s.subVoiceErr = ""
		s.subVoiceInfo = ev.Message
		s.subMu.Unlock()
	case "error":
		s.subMu.Lock()
		s.subVoiceReady = false
		s.subVoiceErr = ev.Message
		s.subVoiceInfo = ev.Message
		s.subMu.Unlock()
	case "stopped":
		s.subMu.Lock()
		s.subVoiceReady = false
		if s.subVoiceErr == "" {
			s.subVoiceInfo = "语音未开启"
		}
		s.subMu.Unlock()
	case "heard":
		rawHeard := strings.TrimSpace(strings.Trim(ev.Text, "。，、！？.,!? "))
		s.subMu.Lock()
		s.subVoiceLast = ev.Message
		s.subVoiceLastAt = ev.At
		if ev.Recognizer != "VoicePrint" && rawHeard != "" {
			s.subVoiceHeardRaw = rawHeard
		}
		s.subMu.Unlock()
		if ev.Recognizer != "VoicePrint" && rawHeard != "" {
			postUI(func() {
				if !s.stopped() && s.subVoiceHeardLbl != nil {
					s.subVoiceHeardLbl.SetText("刚听到：「" + rawHeard + "」（点击下方按钮即可一键记作口音词库）")
				}
			})
		}
	case "command":
		now := ev.At
		if now.IsZero() {
			now = time.Now()
		}
		src := fmt.Sprintf("语音「%s」", ev.Text)
		if ev.Recognizer == "SAPI" && ev.Confidence > 0 {
			src = fmt.Sprintf("语音「%s」%.0f%%", ev.Text, ev.Confidence*100)
		}
		var detail string
		switch ev.Command.Kind {
		case voice.CommandSkill1:
			res := s.subEngine.Trigger(subtimer.SlotSkill1, now, src)
			detail = res.EventText
		case voice.CommandSkill2:
			res := s.subEngine.Trigger(subtimer.SlotSkill2, now, src)
			detail = res.EventText
		case voice.CommandScroll:
			res := s.subEngine.Trigger(subtimer.SlotScroll, now, src)
			detail = res.EventText
		case voice.CommandScrollNamed:
			res := s.subEngine.TriggerScrollByName(ev.Command.ScrollName, now, src)
			detail = res.EventText
			if res.ScrollName != "" {
				s.mu.Lock()
				s.cfg.UI.SubTimer.SelectedScroll = res.ScrollName
				s.mu.Unlock()
			}
		case voice.CommandSummon:
			res := s.subEngine.Trigger(subtimer.SlotSummon, now, src)
			detail = res.EventText
		case voice.CommandReset:
			s.subEngine.ResetAll(src + " · 已重置")
			detail = src + " · 已重置全部"
		}
		s.subMu.Lock()
		s.subVoiceLast = detail
		s.subVoiceLastAt = now
		s.subMu.Unlock()
	}
	s.refreshSubTimerClock(time.Now())
}

// ---------- Sync with Main Timer Session ----------

func (s *session) syncSubTimerOpponent() {
	if s.subEngine == nil {
		return
	}
	s.mu.Lock()
	opp := s.opponentNinja()
	if opp == "" {
		recent, _ := s.recentOpponentDisplay()
		opp = recent
	}
	s.mu.Unlock()

	s.subMu.Lock()
	changed := opp != s.subLastOpp
	if changed {
		s.subLastOpp = opp
	}
	s.subMu.Unlock()

	if s.subEngine.SetOpponentNinja(opp) || changed {
		s.syncSubTimerVoiceKeywords()
		s.refreshSubTimerClock(time.Now())
	}
}

// resetSubTimerOnMatchEndLocked clears companion countdowns when a duel finishes,
// if AutoResetOnMatchEnd is enabled. Caller holds s.mu.
func (s *session) resetSubTimerOnMatchEndLocked() {
	if s.subEngine == nil || !s.cfg.UI.SubTimer.AutoResetOnMatchEnd {
		return
	}
	if s.subEngine.ResetAll("对局结束自动重置") {
		go s.refreshSubTimerNow()
	}
}

func (s *session) subTimerMinRemaining(now time.Time) (float64, bool) {
	if s.subEngine == nil {
		return 0, false
	}
	snap := s.subEngine.Snapshot(now)
	if !snap.AnyRunning {
		return 0, false
	}
	return snap.MinRemaining, true
}

func (s *session) refreshSubTimerNow() {
	s.refreshSubTimerClock(time.Now())
}

func (s *session) refreshSubTimerClock(now time.Time) {
	if s.stopped() || s.subEngine == nil {
		return
	}
	s.mu.Lock()
	stCfg := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	warnSec := s.cfg.UI.WarnSeconds
	warnRed := s.cfg.UI.WarnRed
	s.mu.Unlock()

	snap := s.subEngine.Snapshot(now)

	s.subMu.Lock()
	hkInfo := s.subHotkeyInfo
	voiceInfo := s.subVoiceInfo
	voiceReady := s.subVoiceReady
	voiceErr := s.subVoiceErr
	voiceLast := s.subVoiceLast
	voiceLastAt := s.subVoiceLastAt
	voiceMuted := s.subVoice != nil && s.subVoice.IsMuted()
	voiceRunning := s.subVoice != nil && s.subVoice.Running()
	s.subMu.Unlock()

	if s.subWin == nil && s.subSettingsWin == nil {
		return
	}

	tenths := warnTenths(warnSec)
	keys := [subtimer.SlotCount]string{
		hotkeyDisplayBadge(stCfg.HotkeySkill1),
		hotkeyDisplayBadge(stCfg.HotkeySkill2),
		hotkeyDisplayBadge(stCfg.HotkeyScroll),
		hotkeyDisplayBadge(stCfg.HotkeySummon),
	}

	oppTitle := "对面：待识别忍者（默认10s/12s）"
	oppCol := tagIdle
	if snap.OpponentNinja != "" {
		short := ninja.ShortLabel(snap.OpponentNinja)
		if snap.NinjaMatched {
			oppTitle = "对面：" + short
			oppCol = tagMine
		} else {
			oppTitle = "对面：" + short + "（默认CD）"
			oppCol = tagMine
		}
	}

	leadText := ""
	if snap.LeadTimeEnabled && snap.LeadTimeSeconds > 0 {
		leadText = fmt.Sprintf("提前-%s", formatSubCD(snap.LeadTimeSeconds))
	}

	voiceBtnLabel := "语音关"
	voiceBtnImp := widget.LowImportance
	if stCfg.VoiceEnabled {
		switch {
		case voiceErr != "":
			voiceBtnLabel = "语音异常"
			voiceBtnImp = widget.DangerImportance
		case voiceMuted:
			voiceBtnLabel = "语音暂停"
			voiceBtnImp = widget.MediumImportance
		case voiceReady:
			voiceBtnLabel = "语音中"
			voiceBtnImp = widget.HighImportance
		case voiceRunning:
			voiceBtnLabel = "语音启动…"
			voiceBtnImp = widget.MediumImportance
		}
	}

	footer := "点击卡片或按快捷键计时 · 右键单格清除"
	footerCol := tagIdle
	switch {
	case snap.LastEvent != "" && !snap.LastEventAt.IsZero() && now.Sub(snap.LastEventAt) < 6*time.Second &&
		(voiceLastAt.IsZero() || !voiceLastAt.After(snap.LastEventAt)):
		footer = snap.LastEvent
		footerCol = clockLive
	case stCfg.VoiceEnabled && voiceLast != "" && !voiceLastAt.IsZero() && now.Sub(voiceLastAt) < 5*time.Second:
		footer = voiceLast
		footerCol = subVoiceOnCol
	case voiceErr != "":
		footer = voiceErr
		footerCol = clockWarn
	case strings.HasPrefix(hkInfo, "快捷键提示："):
		footer = hkInfo
		footerCol = clockWarn
	case stCfg.VoiceEnabled && voiceMuted:
		footer = "语音已暂停（按 " + hotkeyLabelOrDefault(stCfg.VoiceToggleKey, "切换键") + " 恢复）"
		footerCol = tagIdle
	case stCfg.VoiceEnabled && voiceReady:
		footer = "离线语音监听中 · 支持自定义词与秘卷/通灵名"
		footerCol = subVoiceOnCol
	case stCfg.VoiceEnabled && voiceInfo != "":
		footer = voiceInfo
		footerCol = tagIdle
	}

	var sig strings.Builder
	sig.WriteString(oppTitle)
	sig.WriteByte('|')
	sig.WriteString(leadText)
	sig.WriteByte('|')
	sig.WriteString(snap.ScrollName)
	sig.WriteByte('|')
	sig.WriteString(voiceBtnLabel)
	sig.WriteByte('|')
	sig.WriteString(footer)
	sig.WriteByte('|')
	sig.WriteString(voiceInfo)
	sig.WriteByte('|')
	sig.WriteString(voiceLast)
	for i := subtimer.Slot(0); i < subtimer.SlotCount; i++ {
		sl := snap.Slots[i]
		fmt.Fprintf(&sig, "|%s:%s:%s:%.1f:%t", keys[i], sl.Subtitle, sl.DisplayText, sl.DurationSec, sl.Running)
	}
	sigStr := sig.String()
	s.subMu.Lock()
	if s.subLastSig == sigStr {
		s.subMu.Unlock()
		return
	}
	s.subLastSig = sigStr
	s.subMu.Unlock()

	rev := atomic.AddUint64(&s.subRevision, 1)
	postUI(func() {
		if s.stopped() || atomic.LoadUint64(&s.subRevision) != rev {
			return
		}
		if s.subVoiceStatus != nil {
			txt := "语音状态：未开启"
			if stCfg.VoiceEnabled && voiceInfo != "" {
				txt = "语音状态：" + voiceInfo
			}
			if s.subVoiceStatus.Text != txt {
				s.subVoiceStatus.SetText(txt)
			}
		}
		if s.subVoiceTestLbl != nil {
			testTxt := "最近命中：暂无（开启语音后对着麦克风说出触发词即可实时验证）"
			if voiceLast != "" {
				testTxt = "最近命中：" + voiceLast
			}
			if s.subVoiceTestLbl.Text != testTxt {
				s.subVoiceTestLbl.SetText(testTxt)
			}
		}
		if s.subWin == nil {
			return
		}
		if s.subOppLabel != nil && (s.subOppLabel.Text != oppTitle || s.subOppLabel.Color != oppCol) {
			s.subOppLabel.Text = oppTitle
			s.subOppLabel.Color = oppCol
			refreshUI(s.subOppLabel)
		}
		if s.subLeadBadge != nil && s.subLeadBadge.Text != leadText {
			s.subLeadBadge.Text = leadText
			refreshUI(s.subLeadBadge)
		}
		if s.subVoiceBtn != nil && (s.subVoiceBtn.Text != voiceBtnLabel || s.subVoiceBtn.Importance != voiceBtnImp) {
			s.subVoiceBtn.Text = voiceBtnLabel
			s.subVoiceBtn.Importance = voiceBtnImp
			refreshUI(s.subVoiceBtn)
		}
		if s.subScrollSelect != nil && snap.ScrollName != "" {
			if opt, ok := s.subScrollRev[snap.ScrollName]; ok && s.subScrollSelect.Selected != opt {
				s.subSyncingSel = true
				s.subScrollSelect.SetSelected(opt)
				s.subSyncingSel = false
			}
		}
		for i := subtimer.Slot(0); i < subtimer.SlotCount; i++ {
			tile := s.subTiles[i]
			if tile == nil {
				continue
			}
			sl := snap.Slots[i]
			col := clockIdle
			accent := panelBorder
			bg := subTileBG
			if sl.Running {
				if timerapp.DisplayTenths(sl.RemainingSec) <= tenths {
					col = clockWarn
					if warnRed {
						col = clockAlert
					}
					accent = col
					bg = subTileWarnBG
				} else {
					col = clockLive
					accent = clockLive
					bg = subTileLiveBG
				}
			}
			subText := fmt.Sprintf("%s · %s", sl.Subtitle, formatSubCD(sl.DurationSec))
			if sl.Estimated {
				subText += "（默认）"
			}
			tile.Update(sl.Title, keys[i], subText, sl.DisplayText, col, accent, bg)
		}
		if s.subFooterLabel != nil && (s.subFooterLabel.Text != footer || s.subFooterLabel.Color != footerCol) {
			s.subFooterLabel.Text = footer
			s.subFooterLabel.Color = footerCol
			refreshUI(s.subFooterLabel)
		}
	})
}

func hotkeyDisplayBadge(spec string) string {
	c, err := hotkey.ValidateSpec(spec)
	if err != nil || c == "" {
		return "未设"
	}
	return c
}

func formatSubCD(sec float64) string {
	if math.Abs(sec-math.Round(sec)) < 1e-6 {
		return fmt.Sprintf("%.0fs", math.Round(sec))
	}
	return fmt.Sprintf("%.1fs", sec)
}

func formatOverrideInput(v float64) string {
	if v <= 0 {
		return ""
	}
	if math.Abs(v-math.Round(v)) < 1e-6 {
		return fmt.Sprintf("%.0f", math.Round(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// ---------- Window Appearance & Position Persistence ----------

func (s *session) applySubTimerWindowAppearance() {
	if s.subWin == nil {
		return
	}
	s.mu.Lock()
	st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	s.mu.Unlock()
	_ = s.runNativeWindowHWND(s.subWin, func(hwnd uintptr) error {
		_ = win32.SetWindowTopmost(hwnd, st.AlwaysOnTop)
		return win32.SetWindowOpacity(hwnd, st.Opacity)
	})
}

func (s *session) rememberSubTimerPosition() {
	if s.subWin == nil {
		return
	}
	var x, y int32
	if err := s.runNativeWindowHWND(s.subWin, func(hwnd uintptr) (err error) {
		x, y, err = win32.WindowPos(hwnd)
		return err
	}); err != nil {
		return
	}
	s.mu.Lock()
	s.cfg.UI.SubTimer.Position = &config.ScreenPoint{X: int(x), Y: int(y)}
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	_ = snapshot.Save()
}

func (s *session) restoreSubTimerPosition() {
	if s.subWin == nil {
		return
	}
	s.mu.Lock()
	p := s.cfg.UI.SubTimer.Position
	s.mu.Unlock()
	if p == nil {
		return
	}
	_ = s.runNativeWindowHWND(s.subWin, func(hwnd uintptr) error {
		return win32.MoveWindowOnScreen(hwnd, int32(p.X), int32(p.Y))
	})
}

// ---------- Custom Clickable Countdown Tile Widget ----------

type subTimerTile struct {
	widget.BaseWidget

	onTap      func()
	onRightTap func()
	hovered    bool
	baseBG     color.NRGBA

	bg       *canvas.Rectangle
	accent   *canvas.Rectangle
	badgeBG  *canvas.Rectangle
	titleTxt *canvas.Text
	keyTxt   *canvas.Text
	subTxt   *canvas.Text
	cdTxt    *canvas.Text
}

func newSubTimerTile(title string, onTap, onRightTap func()) *subTimerTile {
	t := &subTimerTile{
		onTap:      onTap,
		onRightTap: onRightTap,
		baseBG:     subTileBG,
		bg:         canvas.NewRectangle(subTileBG),
		accent:     canvas.NewRectangle(panelBorder),
		badgeBG:    canvas.NewRectangle(subBadgeBG),
		titleTxt:   canvas.NewText(title, tagMine),
		keyTxt:     canvas.NewText("—", tagIdle),
		subTxt:     canvas.NewText("—", tagIdle),
		cdTxt:      canvas.NewText("就绪", clockIdle),
	}
	t.bg.CornerRadius = 8
	t.bg.StrokeColor = panelBorder
	t.bg.StrokeWidth = 1
	t.accent.SetMinSize(fyne.NewSize(0, 3))
	t.badgeBG.CornerRadius = 4
	t.titleTxt.TextSize = 12
	t.titleTxt.TextStyle = fyne.TextStyle{Bold: true}
	t.keyTxt.TextSize = 10
	t.keyTxt.Alignment = fyne.TextAlignCenter
	t.subTxt.TextSize = 10
	t.cdTxt.TextSize = 24
	t.cdTxt.TextStyle = fyne.TextStyle{Bold: true}
	t.cdTxt.Alignment = fyne.TextAlignCenter
	t.ExtendBaseWidget(t)
	return t
}

func (t *subTimerTile) CreateRenderer() fyne.WidgetRenderer {
	badge := container.NewStack(t.badgeBG, container.New(layout.NewCustomPaddedLayout(1, 1, 5, 5), t.keyTxt))
	topRow := container.NewBorder(nil, nil, t.titleTxt, badge)
	inner := container.NewBorder(
		container.NewVBox(topRow, t.subTxt),
		t.accent,
		nil, nil,
		container.NewCenter(t.cdTxt),
	)
	content := container.NewStack(t.bg, container.New(layout.NewCustomPaddedLayout(6, 5, 8, 8), inner))
	return widget.NewSimpleRenderer(content)
}

func (t *subTimerTile) MinSize() fyne.Size {
	return fyne.NewSize(176, 76)
}

func (t *subTimerTile) Update(title, keyBadge, subtitle, cdText string, cdCol, accentCol, bgCol color.NRGBA) {
	changed := false
	if t.titleTxt.Text != title {
		t.titleTxt.Text = title
		refreshUI(t.titleTxt)
		changed = true
	}
	if t.keyTxt.Text != keyBadge {
		t.keyTxt.Text = keyBadge
		refreshUI(t.keyTxt)
		changed = true
	}
	if t.subTxt.Text != subtitle {
		t.subTxt.Text = subtitle
		refreshUI(t.subTxt)
		changed = true
	}
	if t.cdTxt.Text != cdText || t.cdTxt.Color != cdCol {
		t.cdTxt.Text = cdText
		t.cdTxt.Color = cdCol
		refreshUI(t.cdTxt)
		changed = true
	}
	if t.accent.FillColor != accentCol {
		t.accent.FillColor = accentCol
		refreshUI(t.accent)
		changed = true
	}
	if t.baseBG != bgCol {
		t.baseBG = bgCol
		if !t.hovered {
			t.bg.FillColor = bgCol
			refreshUI(t.bg)
		}
		changed = true
	}
	if changed {
		t.Refresh()
	}
}

func (t *subTimerTile) Tapped(*fyne.PointEvent) {
	if t.onTap != nil {
		t.onTap()
	}
}

func (t *subTimerTile) TappedSecondary(*fyne.PointEvent) {
	if t.onRightTap != nil {
		t.onRightTap()
	}
}

func (t *subTimerTile) MouseIn(*desktop.MouseEvent) {
	t.hovered = true
	t.bg.FillColor = subTileHoverBG
	refreshUI(t.bg)
}

func (t *subTimerTile) MouseMoved(*desktop.MouseEvent) {}

func (t *subTimerTile) MouseOut() {
	t.hovered = false
	t.bg.FillColor = t.baseBG
	refreshUI(t.bg)
}
