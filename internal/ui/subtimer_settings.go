package ui

import (
	"context"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	fynestorage "fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"narutotimer/internal/catalog"
	"narutotimer/internal/config"
	"narutotimer/internal/hotkey"
	appstorage "narutotimer/internal/storage"
	"narutotimer/internal/voice"
)

// openSubTimerSettings opens the dedicated, modern 5-tab companion settings window:
//  1. 基础与热键（提前冷却 X 秒、窗口外观、星标置顶默认秘卷、全局快捷键）
//  2. 声纹校准（独立分组：基础槽位 / 秘卷组 / 通灵组；支持名字旁 ★ 标星置顶、搜索、自定义通灵、原始音频母带防重录）
//  3. 语音与麦克风（SenseVoice 方言高精度包、现代麦克风选择、实时音量条、全局触发词如“曼波/1/2”）
//  4. 冷却表与简称（忍者 / 秘卷 / 通灵三组全虚拟滚动，支持 ★ 标星置顶、编辑别名与一键跳转录声纹）
//  5. 数据与缓存（声纹母带保护状态、跨端导出/导入备份、安全清理过期运行缓存）
func (s *session) openSubTimerSettings() {
	s.initSubTimer()
	if s.subSettingsWin != nil {
		s.subSettingsWin.Show()
		s.subSettingsWin.RequestFocus()
		return
	}
	app := fyne.CurrentApp()
	if app == nil {
		return
	}
	w := app.NewWindow("副计时设置（声纹分组 · 语音麦克风 · 冷却表 · 数据备份）")
	s.subSettingsWin = w
	w.SetOnClosed(func() {
		s.subSettingsWin = nil
		s.subHotkeyStatus = nil
		s.subVoiceStatus = nil
		s.subVoiceTestLbl = nil
		s.subVoiceHeardLbl = nil
		s.subMicLevelBar = nil
	})

	var tabs *container.AppTabs
	var jumpToVoiceprint func(group string, itemKey string)
	var refreshVoiceTabKW func()
	var refreshVoiceprintUI func()
	var refreshCatalogUI func()
	var refreshBasicScrolls func()

	basicTabContent, basicRefresh := s.buildSubBasicTab(w)
	refreshBasicScrolls = basicRefresh

	voiceTabContent, kwSync := s.buildSubVoiceTab(w)
	refreshVoiceTabKW = kwSync

	vpTabContent, vpJump, vpRefresh := s.buildSubVoiceprintTab(w, func() {
		if refreshVoiceTabKW != nil {
			refreshVoiceTabKW()
		}
		if refreshCatalogUI != nil {
			refreshCatalogUI()
		}
		if refreshBasicScrolls != nil {
			refreshBasicScrolls()
		}
	})
	jumpToVoiceprint = func(group, itemKey string) {
		if tabs != nil {
			tabs.SelectIndex(1)
		}
		if vpJump != nil {
			vpJump(group, itemKey)
		}
	}
	refreshVoiceprintUI = vpRefresh

	catalogTabContent, catRefresh := s.buildSubCatalogTab(w, jumpToVoiceprint, func() {
		if refreshVoiceprintUI != nil {
			refreshVoiceprintUI()
		}
		if refreshBasicScrolls != nil {
			refreshBasicScrolls()
		}
	})
	refreshCatalogUI = catRefresh

	dataTabContent := s.buildSubDataTab(w, func() {
		if refreshVoiceprintUI != nil {
			refreshVoiceprintUI()
		}
		if refreshCatalogUI != nil {
			refreshCatalogUI()
		}
		if refreshVoiceTabKW != nil {
			refreshVoiceTabKW()
		}
		if refreshBasicScrolls != nil {
			refreshBasicScrolls()
		}
	})

	tabs = container.NewAppTabs(
		container.NewTabItemWithIcon("基础与热键", theme.SettingsIcon(), basicTabContent),
		container.NewTabItemWithIcon("声纹校准", theme.MediaRecordIcon(), vpTabContent),
		container.NewTabItemWithIcon("语音与麦克风", theme.VolumeUpIcon(), voiceTabContent),
		container.NewTabItemWithIcon("冷却表与简称", theme.SearchIcon(), catalogTabContent),
		container.NewTabItemWithIcon("数据与缓存", theme.StorageIcon(), dataTabContent),
		container.NewTabItemWithIcon("使用教程", theme.HelpIcon(), s.buildSubTimerTutorialTab()),
	)

	bg := canvas.NewRectangle(panelBG)
	w.SetContent(container.NewStack(bg, container.NewPadded(tabs)))
	w.Resize(fyne.NewSize(750, 720))
	w.Show()
	w.RequestFocus()
}

func subWrappedNote(text string) *widget.Label {
	l := widget.NewLabel(text)
	l.Wrapping = fyne.TextWrapWord
	l.Importance = widget.LowImportance
	return l
}

// applyStarButtonStyle styles a row's inline ★/☆ button right next to the item name.
func applyStarButtonStyle(btn *widget.Button, starred bool) {
	if starred {
		btn.SetText("★")
		btn.Importance = widget.WarningImportance
	} else {
		btn.SetText("☆")
		btn.Importance = widget.LowImportance
	}
	btn.Refresh()
}

// ---------- Tab 1: 基础、提前冷却 X 秒、全局快捷键 ----------

func (s *session) buildSubBasicTab(w fyne.Window) (fyne.CanvasObject, func()) {
	s.mu.Lock()
	st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	s.mu.Unlock()

	s.subMu.Lock()
	hkInfo := s.subHotkeyInfo
	s.subMu.Unlock()
	if hkInfo == "" {
		hkInfo = "打开副计时窗口后自动注册全局快捷键（模拟器在前台也生效）"
	}

	topChk := widget.NewCheck("副计时窗口置顶", nil)
	topChk.SetChecked(st.AlwaysOnTop)
	autoResetChk := widget.NewCheck("对局结束自动清空副计时", nil)
	autoResetChk.SetChecked(st.AutoResetOnMatchEnd)

	opacityLbl := widget.NewLabel(fmt.Sprintf("副计时不透明度：%.0f%%", st.Opacity*100))
	opacitySlider := widget.NewSlider(0.40, 1.00)
	opacitySlider.Step = 0.05
	opacitySlider.SetValue(st.Opacity)
	opacitySlider.OnChanged = func(v float64) {
		opacityLbl.SetText(fmt.Sprintf("副计时不透明度：%.0f%%", v*100))
	}

	scrollOptions, optToShort, shortToOpt := s.buildScrollSelectOptions()
	scrollSel := widget.NewSelect(scrollOptions, nil)
	if opt, ok := shortToOpt[s.subEngine.ActiveScroll().ShortName]; ok {
		scrollSel.SetSelected(opt)
	} else if len(scrollOptions) > 0 {
		scrollSel.SetSelected(scrollOptions[0])
	}
	refreshScrollSel := func() {
		scrollOptions, optToShort, shortToOpt = s.buildScrollSelectOptions()
		scrollSel.Options = scrollOptions
		if opt, ok := shortToOpt[s.subEngine.ActiveScroll().ShortName]; ok {
			scrollSel.SetSelected(opt)
		} else if len(scrollOptions) > 0 {
			scrollSel.SetSelected(scrollOptions[0])
		}
		scrollSel.Refresh()
	}

	// ---- 提前冷却 X 秒 ----
	leadChk := widget.NewCheck("开启提前冷却补偿（抵消人眼反应与语音延迟）", nil)
	leadChk.SetChecked(st.LeadTimeEnabled)
	leadEntry := widget.NewEntry()
	leadEntry.SetPlaceHolder("例如 0.8（支持 0.0–10.0 秒）")
	leadEntry.SetText(formatOverrideInput(st.LeadTimeSeconds))
	if leadEntry.Text == "" {
		leadEntry.SetText("0.8")
	}
	leadPreview := subWrappedNote("")
	updateLeadPreview := func() {
		if !leadChk.Checked {
			leadPreview.SetText("已关闭：触发 10 秒技能时完整从 10.0 秒开始倒计时。")
			leadEntry.Disable()
			return
		}
		leadEntry.Enable()
		v, err := strconv.ParseFloat(strings.TrimSpace(leadEntry.Text), 64)
		if err != nil || v < 0 || v > 10 {
			leadPreview.SetText("请输入 0.0 到 10.0 之间的数字（例如 0.8）。")
			return
		}
		rem := math.Max(0.5, 10.0-v)
		leadPreview.SetText(fmt.Sprintf("已开启：触发 10 秒技能时立即从 %.1f 秒开始倒计时（提前 %.1f 秒）。", rem, v))
	}
	leadChk.OnChanged = func(bool) { updateLeadPreview() }
	leadEntry.OnChanged = func(string) { updateLeadPreview() }
	updateLeadPreview()

	// ---- 全局快捷键 ----
	hk1 := widget.NewEntry()
	hk1.SetPlaceHolder("如 F1、Alt+1、Num1")
	hk1.SetText(st.HotkeySkill1)
	hk2 := widget.NewEntry()
	hk2.SetPlaceHolder("如 F2、Alt+2、Num2")
	hk2.SetText(st.HotkeySkill2)
	hkScroll := widget.NewEntry()
	hkScroll.SetPlaceHolder("如 F3、Alt+3、Num3")
	hkScroll.SetText(st.HotkeyScroll)
	hkSummon := widget.NewEntry()
	hkSummon.SetPlaceHolder("如 F4、Alt+4、Num4")
	hkSummon.SetText(st.HotkeySummon)
	hkReset := widget.NewEntry()
	hkReset.SetPlaceHolder("如 F5（留空禁用）")
	hkReset.SetText(st.HotkeyReset)
	hkVoice := widget.NewEntry()
	hkVoice.SetPlaceHolder("如 F6、Alt+V（一键暂停/恢复语音）")
	hkVoice.SetText(st.VoiceToggleKey)

	hkStatus := subWrappedNote(hkInfo)
	s.subHotkeyStatus = hkStatus

	resetKeysBtn := widget.NewButton("恢复默认键位（F1–F6）", func() {
		def := config.DefaultSubTimerConfig()
		hk1.SetText(def.HotkeySkill1)
		hk2.SetText(def.HotkeySkill2)
		hkScroll.SetText(def.HotkeyScroll)
		hkSummon.SetText(def.HotkeySummon)
		hkReset.SetText(def.HotkeyReset)
		hkVoice.SetText(def.VoiceToggleKey)
	})

	hotkeyGrid := container.NewGridWithColumns(2,
		container.NewVBox(widget.NewLabel("一技能"), hk1),
		container.NewVBox(widget.NewLabel("二技能"), hk2),
		container.NewVBox(widget.NewLabel("秘卷"), hkScroll),
		container.NewVBox(widget.NewLabel("通灵"), hkSummon),
		container.NewVBox(widget.NewLabel("重置全部"), hkReset),
		container.NewVBox(widget.NewLabel("语音静音切换"), hkVoice),
	)

	saveBtn := widget.NewButtonWithIcon("保存基础与快捷键设置", theme.DocumentSaveIcon(), func() {
		leadSec := st.LeadTimeSeconds
		if strings.TrimSpace(leadEntry.Text) != "" {
			v, err := strconv.ParseFloat(strings.TrimSpace(leadEntry.Text), 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 10 {
				dialog.ShowError(fmt.Errorf("提前冷却秒数请输入 0.0 到 10.0 之间的数字"), w)
				return
			}
			leadSec = math.Round(v*10) / 10
		}
		validateKey := func(raw, label string) (string, error) {
			c, err := hotkey.ValidateSpec(raw)
			if err != nil {
				return "", fmt.Errorf("%s：%w", label, err)
			}
			return c, nil
		}
		k1, err := validateKey(hk1.Text, "一技能快捷键")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		k2, err := validateKey(hk2.Text, "二技能快捷键")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		kScroll, err := validateKey(hkScroll.Text, "秘卷快捷键")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		kSummon, err := validateKey(hkSummon.Text, "通灵快捷键")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		kReset, err := validateKey(hkReset.Text, "重置全部快捷键")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		kVoice, err := validateKey(hkVoice.Text, "语音切换快捷键")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}

		chosenScroll := optToShort[scrollSel.Selected]
		if chosenScroll == "" {
			chosenScroll = s.subEngine.ActiveScroll().ShortName
		}

		s.mu.Lock()
		next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		next.AlwaysOnTop = topChk.Checked
		next.AutoResetOnMatchEnd = autoResetChk.Checked
		next.Opacity = math.Round(opacitySlider.Value*100) / 100
		next.SelectedScroll = chosenScroll
		next.LeadTimeEnabled = leadChk.Checked
		next.LeadTimeSeconds = leadSec
		next.HotkeySkill1 = k1
		next.HotkeySkill2 = k2
		next.HotkeyScroll = kScroll
		next.HotkeySummon = kSummon
		next.HotkeyReset = kReset
		next.VoiceToggleKey = kVoice
		s.cfg.UI.SubTimer = next
		snapshot := s.settingsSnapshotLocked()
		subActive := next.Enabled && s.subWin != nil
		s.mu.Unlock()

		s.subEngine.ApplySettings(subTimerSettingsFromConfig(next))
		if err := snapshot.Save(); err != nil {
			showSettingsError(err, w)
			return
		}
		if subActive {
			s.applySubTimerWindowAppearance()
			s.rebindSubTimerHotkeys()
		}
		s.refreshSubTimerScrollDropdown()
		s.refreshSubTimerNow()
		dialog.ShowInformation("已保存", "副计时基础设置与快捷键已立即生效。", w)
	})
	saveBtn.Importance = widget.HighImportance

	content := scrollableTab(container.NewVBox(
		sectionCard("提前冷却补偿（推荐）", container.NewVBox(
			leadChk,
			container.NewBorder(nil, nil, widget.NewLabel("提前秒数（秒）"), nil, leadEntry),
			leadPreview,
		)),
		sectionCard("窗口与默认秘卷（★ 星标秘卷自动置顶）", container.NewVBox(
			container.NewGridWithColumns(2, topChk, autoResetChk),
			opacityLbl,
			opacitySlider,
			widget.NewLabel("默认对面秘卷（可在「声纹校准 / 冷却表」点 ★ 置顶常用秘卷）"),
			scrollSel,
		)),
		sectionCard("全局快捷键（模拟器前台同样有效）", container.NewVBox(
			hotkeyGrid,
			resetKeysBtn,
			hkStatus,
			subWrappedNote("支持 F1–F12、Num0–Num9、0–9、A–Z、Insert/Home/PgUp 及 Ctrl+/Alt+/Shift+ 组合键；留空表示禁用。"),
		)),
		saveBtn,
	))
	return content, refreshScrollSel
}

// ---------- Tab 2: 独立分组式「个人词声纹校准」（基础槽位 / 秘卷组 / 通灵组 + ★星标置顶） ----------

const (
	vpGroupBase   = "基础槽位"
	vpGroupScroll = "秘卷组"
	vpGroupSummon = "通灵组"
)

type voiceprintRow struct {
	group    string
	kind     voice.CommandKind
	itemKey  string // "" for base slots; scroll shortName for SCROLL_NAMED; summon name ("" for generic 通灵) for SUMMON
	name     string
	subLabel string
	starred  bool
	starrable bool
	custom   bool
	cdText   string
}

func (s *session) buildSubVoiceprintTab(w fyne.Window, onDataChanged func()) (fyne.CanvasObject, func(group, itemKey string), func()) {
	book := catalog.DefaultSkillBook()

	currentGroup := vpGroupSummon
	onlyStarOrRec := false
	var rows []voiceprintRow
	selectedIdx := 0

	searchEntry := widget.NewEntry()
	searchEntry.SetPlaceHolder("搜索秘卷名或通灵名（如：霸体、散、螃蟹、熊猫、猿魔、蜃）…")
	clearSearchBtn := widget.NewButtonWithIcon("", theme.ContentClearIcon(), func() {
		searchEntry.SetText("")
	})
	onlyFilterChk := widget.NewCheck("仅看星标/已录", nil)
	countLbl := subWrappedNote("")

	var list *widget.List
	var refilter func()

	addSummonBtn := widget.NewButtonWithIcon("添加通灵", theme.ContentAddIcon(), func() {
		nameEntry := widget.NewEntry()
		nameEntry.SetPlaceHolder("输入通灵名字或口头简称（如：贝壳、大螃蟹、小熊猫）")
		dialog.ShowForm("添加自定义通灵（统一固定 20 秒冷却）", "添加并置顶", "取消", []*widget.FormItem{
			widget.NewFormItem("通灵名称", nameEntry),
		}, func(ok bool) {
			if !ok {
				return
			}
			addedName, isNew, err := s.addCustomSummon(nameEntry.Text)
			if err != nil {
				dialog.ShowError(err, w)
				return
			}
			currentGroup = vpGroupSummon
			searchEntry.SetText("")
			if refilter != nil {
				refilter()
			}
			for i, r := range rows {
				if r.name == addedName {
					selectedIdx = i
					if list != nil {
						list.Select(i)
					}
					break
				}
			}
			if onDataChanged != nil {
				onDataChanged()
			}
			if isNew {
				dialog.ShowInformation("已添加", fmt.Sprintf("已添加自定义通灵「%s」并自动 ★ 置顶！现在可直接为它录制词声纹（喊出统一触发 20 秒通灵冷却）。", addedName), w)
			} else {
				dialog.ShowInformation("已置顶", fmt.Sprintf("「%s」已在通灵组中，已为你自动 ★ 置顶。", addedName), w)
			}
		}, w)
	})

	selectedTitleLbl := widget.NewLabel("请从列表选择目标词")
	selectedTitleLbl.TextStyle = fyne.TextStyle{Bold: true}
	calibHintLbl := subWrappedNote("已内置 GTCRN 0.51MB 神经降噪 + 原始音频母带防丢：点「连录 2 遍」（正常语速 + 实战快语速），未来软件更新自动迁移无需重录！")
	tplSummaryLbl := subWrappedNote("")

	s.subMu.Lock()
	initHeard := s.subVoiceHeardRaw
	s.subMu.Unlock()
	heardText := "刚听到：暂无（打开语音说一句后，可点右侧按钮一键记住为当前选中词的口音别名）"
	if initHeard != "" {
		heardText = "刚听到：「" + initHeard + "」"
	}
	heardLbl := subWrappedNote(heardText)
	s.subVoiceHeardLbl = heardLbl

	var quickBindSelectedBtn *widget.Button

	selectedRow := func() (voiceprintRow, bool) {
		if selectedIdx < 0 || selectedIdx >= len(rows) {
			return voiceprintRow{}, false
		}
		return rows[selectedIdx], true
	}

	updateSelectedBar := func() {
		r, ok := selectedRow()
		if !ok {
			selectedTitleLbl.SetText("未选中目标词（请调整筛选条件或从列表点击一项）")
			if quickBindSelectedBtn != nil {
				quickBindSelectedBtn.SetText("记作当前词")
				quickBindSelectedBtn.Disable()
			}
			return
		}
		cnt := 0
		if s.subVoiceTemplates != nil {
			cnt = s.subVoiceTemplates.CountForTarget(r.kind, r.itemKey)
		}
		starMark := ""
		if r.starred {
			starMark = "★ "
		}
		selectedTitleLbl.SetText(fmt.Sprintf("当前目标：%s%s（%s · %s · 已录 %d/5 遍）", starMark, r.name, r.group, r.cdText, cnt))
		if quickBindSelectedBtn != nil {
			quickBindSelectedBtn.SetText("刚听到记作「" + r.name + "」")
			quickBindSelectedBtn.Enable()
		}
	}

	refreshTplSummary := func() {
		if s.subVoiceTemplates == nil || s.subVoiceTemplates.Count() == 0 {
			tplSummaryLbl.SetText("声纹总览：暂无（建议先给常用的「霸体 / 解术·散 / 通灵 / 螃蟹 / 熊猫」各连录 2 遍）")
			return
		}
		total := s.subVoiceTemplates.Count()
		rawCnt := s.subVoiceTemplates.RawMasterCount()
		listAll := s.subVoiceTemplates.List()
		counts := make(map[string]int)
		var order []string
		for _, t := range listAll {
			if counts[t.Label] == 0 {
				order = append(order, t.Label)
			}
			counts[t.Label]++
		}
		parts := make([]string, 0, len(order))
		for _, lbl := range order {
			parts = append(parts, fmt.Sprintf("%s×%d", lbl, counts[lbl]))
		}
		tplSummaryLbl.SetText(fmt.Sprintf("已录 %d 条声纹（含防重录母带 %d 条）：%s", total, rawCnt, strings.Join(parts, "、")))
	}

	refilter = func() {
		q := strings.TrimSpace(searchEntry.Text)
		s.mu.Lock()
		st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		s.mu.Unlock()
		summonCD := formatSubCD(st.SummonSec)

		var prevKind voice.CommandKind
		var prevKey string
		if prev, ok := selectedRow(); ok {
			prevKind = prev.kind
			prevKey = prev.itemKey
		}

		rows = rows[:0]
		switch currentGroup {
		case vpGroupBase:
			baseItems := []voiceprintRow{
				{group: vpGroupBase, kind: voice.CommandSkill1, itemKey: "", name: "一技能", subLabel: "触发对面一技能倒计时（如喊 1技能 / 曼波）", cdText: "按忍者CD"},
				{group: vpGroupBase, kind: voice.CommandSkill2, itemKey: "", name: "二技能", subLabel: "触发对面二技能倒计时（如喊 2技能）", cdText: "按忍者CD"},
				{group: vpGroupBase, kind: voice.CommandScroll, itemKey: "", name: "秘卷（通用）", subLabel: "喊「秘卷」触发当前已选中的秘卷冷却", cdText: "当前秘卷CD"},
				{group: vpGroupBase, kind: voice.CommandSummon, itemKey: "", name: "通灵（通用）", subLabel: "喊「通灵 / 交通灵」触发固定通灵冷却", cdText: "固定 " + summonCD},
			}
			for _, it := range baseItems {
				if q != "" && !strings.Contains(catalog.NormSkillKey(it.name+it.subLabel), catalog.NormSkillKey(q)) {
					continue
				}
				if onlyStarOrRec && (s.subVoiceTemplates == nil || s.subVoiceTemplates.CountForTarget(it.kind, it.itemKey) == 0) {
					continue
				}
				rows = append(rows, it)
			}
			countLbl.SetText(fmt.Sprintf("基础槽位组：共 %d 项（直接点选录声纹）", len(rows)))

		case vpGroupScroll:
			stars := s.starredScrollSet()
			scrolls := s.sortScrollsByStar(book.SearchScrolls(q))
			for _, sc := range scrolls {
				isStar := stars[catalog.NormSkillKey(sc.ShortName)]
				cnt := 0
				if s.subVoiceTemplates != nil {
					cnt = s.subVoiceTemplates.CountForTarget(voice.CommandScrollNamed, sc.ShortName)
				}
				if onlyStarOrRec && !isStar && cnt == 0 {
					continue
				}
				eff := s.subEngine.EffectiveScrollSeconds(sc.ShortName)
				rows = append(rows, voiceprintRow{
					group:     vpGroupScroll,
					kind:      voice.CommandScrollNamed,
					itemKey:   sc.ShortName,
					name:      sc.ShortName,
					subLabel:  sc.Name,
					starred:   isStar,
					starrable: true,
					cdText:    formatSubCD(eff),
				})
			}
			countLbl.SetText(fmt.Sprintf("秘卷组：显示 %d / 54 种（点名字旁 ★/☆ 置顶或取消，热门已默认标星）", len(rows)))

		case vpGroupSummon:
			stars := s.starredSummonSet()
			summons := s.sortSummonsByStar(book.SearchSummons(q, st.CustomSummons...))
			for _, sm := range summons {
				isStar := stars[catalog.NormSkillKey(sm.Name)]
				itemKey := sm.Name
				if sm.Name == "通灵" {
					itemKey = "" // generic "通灵" shares the ("SUMMON", "") bucket cleanly
				}
				cnt := 0
				if s.subVoiceTemplates != nil {
					cnt = s.subVoiceTemplates.CountForTarget(voice.CommandSummon, itemKey)
				}
				if onlyStarOrRec && !isStar && cnt == 0 {
					continue
				}
				sub := "喊出即可触发通灵计时 · 统一固定 " + summonCD
				if sm.Custom {
					sub = "自定义通灵 · 统一固定 " + summonCD
				} else if len(sm.Aliases) > 1 {
					sub = "别名：" + strings.Join(sm.Aliases[1:], "/") + " · 固定 " + summonCD
				}
				rows = append(rows, voiceprintRow{
					group:     vpGroupSummon,
					kind:      voice.CommandSummon,
					itemKey:   itemKey,
					name:      sm.Name,
					subLabel:  sub,
					starred:   isStar,
					starrable: true,
					custom:    sm.Custom,
					cdText:    "固定 " + summonCD,
				})
			}
			countLbl.SetText(fmt.Sprintf("通灵组：显示 %d 个通灵（全部统一 %s · 点 ★/☆ 置顶 · 可点右侧「添加通灵」自由新增）", len(rows), summonCD))
		}

		// Restore selection to the same item if still visible!
		newIdx := -1
		for i, r := range rows {
			if r.kind == prevKind && r.itemKey == prevKey {
				newIdx = i
				break
			}
		}
		if newIdx < 0 && len(rows) > 0 {
			newIdx = 0
		}
		selectedIdx = newIdx
		if list != nil {
			list.UnselectAll()
			list.Refresh()
			if selectedIdx >= 0 {
				list.Select(selectedIdx)
			}
		}
		updateSelectedBar()
		refreshTplSummary()
	}

	// Virtualized Fyne List with inline ★/☆ star button right next to every item name!
	list = widget.NewList(
		func() int { return len(rows) },
		func() fyne.CanvasObject {
			starBtn := widget.NewButton("☆", nil)
			starBtn.Importance = widget.LowImportance
			nameLbl := widget.NewLabel("占位目标名称")
			nameLbl.TextStyle = fyne.TextStyle{Bold: true}
			badgeLbl := widget.NewLabel("未录 · 20s")
			badgeLbl.Importance = widget.LowImportance
			left := container.NewHBox(starBtn, nameLbl)
			box := container.NewBorder(nil, nil, left, badgeLbl)
			return box
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(rows) {
				return
			}
			r := rows[id]
			box := obj.(*fyne.Container)
			var leftBox *fyne.Container
			var badgeLbl *widget.Label
			for _, child := range box.Objects {
				switch c := child.(type) {
				case *fyne.Container:
					leftBox = c
				case *widget.Label:
					badgeLbl = c
				}
			}
			if leftBox == nil || len(leftBox.Objects) < 2 || badgeLbl == nil {
				return
			}
			starBtn := leftBox.Objects[0].(*widget.Button)
			nameLbl := leftBox.Objects[1].(*widget.Label)

			if r.starrable {
				starBtn.Show()
				applyStarButtonStyle(starBtn, r.starred)
				itemName := r.name
				grp := r.group
				starBtn.OnTapped = func() {
					var err error
					if grp == vpGroupScroll {
						_, err = s.toggleScrollStar(itemName)
					} else if grp == vpGroupSummon {
						_, err = s.toggleSummonStar(itemName)
					}
					if err != nil {
						showSettingsError(err, w)
						return
					}
					refilter()
					if onDataChanged != nil {
						onDataChanged()
					}
				}
			} else {
				starBtn.Hide()
			}

			displayName := r.name
			if r.custom {
				displayName += " [自建]"
			}
			nameLbl.SetText(displayName)

			cnt := 0
			if s.subVoiceTemplates != nil {
				cnt = s.subVoiceTemplates.CountForTarget(r.kind, r.itemKey)
			}
			if cnt > 0 {
				badgeLbl.SetText(fmt.Sprintf("🎙×%d · %s", cnt, r.cdText))
				badgeLbl.Importance = widget.SuccessImportance
			} else {
				badgeLbl.SetText("未录 · " + r.cdText)
				badgeLbl.Importance = widget.LowImportance
			}
			badgeLbl.Refresh()
		},
	)
	list.OnSelected = func(id widget.ListItemID) {
		selectedIdx = id
		updateSelectedBar()
	}

	var calib2Btn, calib1Btn *widget.Button
	startGuidedCalibration := func(rounds int) {
		target, ok := selectedRow()
		if !ok {
			dialog.ShowInformation("提示", "请先从上方列表选中一个要录声纹的目标（例如 霸体、解术·散、螃蟹、熊猫）。", w)
			return
		}
		shortLbl := target.name
		s.mu.Lock()
		wasEnabled := s.cfg.UI.SubTimer.VoiceEnabled
		if !wasEnabled {
			s.cfg.UI.SubTimer.VoiceEnabled = true
			snap := s.settingsSnapshotLocked()
			s.mu.Unlock()
			_ = snap.Save()
			s.startSubTimerVoice(false)
		} else {
			s.mu.Unlock()
			s.startSubTimerVoice(false)
		}

		calib2Btn.Disable()
		calib1Btn.Disable()
		calibHintLbl.SetText(fmt.Sprintf("🔴 准备录音：即将为「%s」录制 %d 遍降噪词声纹（含防重录音频母带）…", shortLbl, rounds))

		go func() {
			defer postUI(func() {
				calib2Btn.Enable()
				calib1Btn.Enable()
				if list != nil {
					list.Refresh()
				}
				updateSelectedBar()
				refreshTplSummary()
				if onDataChanged != nil {
					onDataChanged()
				}
			})

			var ve *voice.Engine
			for i := 0; i < 40; i++ {
				s.subMu.Lock()
				ve = s.subVoice
				s.subMu.Unlock()
				if ve != nil && ve.Running() {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			if ve == nil || !ve.Running() {
				postUI(func() {
					calibHintLbl.SetText("❌ 语音引擎未就绪，请先到「语音与麦克风」检查麦克风权限或设备后再试。")
				})
				return
			}
			if ve.Backend() == "sapi" {
				postUI(func() {
					calibHintLbl.SetText("❌ Windows 旧版 SAPI 不支持词声纹校准，请在「语音与麦克风」切换为 SenseVoice 或内置 Zipformer。")
				})
				return
			}

			savedCount := 0
			var heardSamples []string
			for r := 1; r <= rounds; r++ {
				prompt := fmt.Sprintf("🔴 第 %d/%d 遍：请用你平时正常语速清晰说一遍「%s」…（说完自动停录）", r, rounds, shortLbl)
				if rounds >= 2 && r == 2 {
					prompt = fmt.Sprintf("🔴 第 %d/%d 遍：很好！请再用对局实战的快语速说一遍「%s」…", r, rounds, shortLbl)
				}
				postUI(func() { calibHintLbl.SetText(prompt) })

				type capRes struct {
					raw   []float32
					clean []float32
					heard string
				}
				ch := make(chan capRes, 1)
				ve.BeginCalibration(func(rawSamples, cleanSamples []float32, heard string) {
					select {
					case ch <- capRes{raw: rawSamples, clean: cleanSamples, heard: heard}:
					default:
					}
				})

				var got capRes
				select {
				case got = <-ch:
				case <-time.After(10 * time.Second):
					ve.CancelCalibration()
					postUI(func() {
						if savedCount > 0 {
							calibHintLbl.SetText(fmt.Sprintf("⏱️ 第 %d 遍超时，但前 %d 遍「%s」词声纹已保存生效。", r, savedCount, shortLbl))
						} else {
							calibHintLbl.SetText("⏱️ 等待超时（未检测到说话声），请点击按钮后直接对着麦克风说一遍。")
						}
					})
					return
				}

				_, err := s.subVoiceTemplates.AddFromSamplesWithRaw(got.raw, got.clean, target.kind, target.itemKey, shortLbl, got.heard)
				if err != nil {
					postUI(func() {
						calibHintLbl.SetText(fmt.Sprintf("❌ 第 %d/%d 遍录制失败：%s（请靠近麦克风重试）", r, rounds, err.Error()))
					})
					return
				}
				savedCount++
				cleanHeard := strings.TrimSpace(strings.Trim(got.heard, "。，、！？.,!? "))
				if cleanHeard != "" && utf8.RuneCountInString(cleanHeard) <= 6 && !isGenericStopWord(cleanHeard) {
					bindKey := target.itemKey
					if target.kind == voice.CommandSummon && target.name != "通灵" && target.name != "通灵（通用）" {
						bindKey = target.name
					}
					_, _ = s.bindHeardPhraseToTarget(cleanHeard, target.kind, bindKey)
					heardSamples = append(heardSamples, cleanHeard)
				}
				postUI(func() {
					if list != nil {
						list.Refresh()
					}
					updateSelectedBar()
					refreshTplSummary()
				})
				if r < rounds {
					time.Sleep(380 * time.Millisecond)
				}
			}

			extra := ""
			if len(heardSamples) > 0 {
				extra = fmt.Sprintf("（同步记住听写：「%s」）", strings.Join(heardSamples, " / "))
			}
			postUI(func() {
				calibHintLbl.SetText(fmt.Sprintf("✅ 完成！已为「%s」保存 %d 遍降噪词声纹 + 原始音频母带%s。现在直接对着麦喊一遍即可测分！",
					shortLbl, savedCount, extra))
			})
		}()
	}

	calib2Btn = widget.NewButtonWithIcon("🎙️ 连录 2 遍（推荐：正常 + 快语速）", theme.MediaRecordIcon(), func() {
		startGuidedCalibration(2)
	})
	calib2Btn.Importance = widget.HighImportance

	calib1Btn = widget.NewButton("补录 1 遍", func() {
		startGuidedCalibration(1)
	})

	playTplBtn := widget.NewButton("▶ 试听", func() {
		target, ok := selectedRow()
		if !ok || s.subVoiceTemplates == nil {
			return
		}
		var rawEnc string
		for _, t := range s.subVoiceTemplates.List() {
			if t.TargetKind == target.kind && t.ScrollName == target.itemKey && strings.TrimSpace(t.RawPcm16Gz) != "" {
				rawEnc = t.RawPcm16Gz // latest sample for this target
			}
		}
		if rawEnc == "" {
			dialog.ShowInformation("暂无可试听音频", fmt.Sprintf("「%s」还没有含原始母带的声纹录音，请先点「连录 2 遍」录制后再试听。", target.name), w)
			return
		}
		pcm, err := voice.DecodeRawAudioPCM16Gz(rawEnc)
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		calibHintLbl.SetText(fmt.Sprintf("🔊 正在试听「%s」最近一条声纹母带…", target.name))
		go func() {
			perr := voice.PlayPCM16k(pcm)
			postUI(func() {
				if perr != nil {
					calibHintLbl.SetText("❌ 试听失败：" + perr.Error())
				} else {
					calibHintLbl.SetText(fmt.Sprintf("✅ 已播放完「%s」声纹录音（如声音偏小可在「语音与麦克风」调高麦克风增益后重录）。", target.name))
				}
			})
		}()
	})

	delTargetBtn := widget.NewButton("删当前词", func() {
		target, ok := selectedRow()
		if !ok || s.subVoiceTemplates == nil {
			return
		}
		n := s.subVoiceTemplates.RemoveTarget(target.kind, target.itemKey)
		if list != nil {
			list.Refresh()
		}
		updateSelectedBar()
		refreshTplSummary()
		if n > 0 {
			calibHintLbl.SetText(fmt.Sprintf("已删除「%s」的 %d 条词声纹模板。", target.name, n))
		} else {
			calibHintLbl.SetText(fmt.Sprintf("「%s」目前还没有录制模板。", target.name))
		}
	})

	clearTplBtn := widget.NewButton("清空全部", func() {
		dialog.ShowConfirm("清空全部声纹", "确定要清空全部已录制的个人词声纹吗？（建议先在「数据与缓存」导出备份）", func(yes bool) {
			if !yes {
				return
			}
			if s.subVoiceTemplates != nil {
				s.subVoiceTemplates.ClearAll()
			}
			if list != nil {
				list.Refresh()
			}
			updateSelectedBar()
			refreshTplSummary()
			calibHintLbl.SetText("已清空全部个人词声纹模板。")
		}, w)
	})

	quickBindSelectedBtn = widget.NewButton("刚听到记作当前词", func() {
		target, ok := selectedRow()
		if !ok {
			return
		}
		s.subMu.Lock()
		raw := s.subVoiceHeardRaw
		s.subMu.Unlock()
		if raw == "" {
			dialog.ShowInformation("提示", "请先开启语音并对着麦克风说一遍目标词，再点击一键记住。", w)
			return
		}
		bindKey := target.itemKey
		if target.kind == voice.CommandSummon && target.name != "通灵" && target.name != "通灵（通用）" {
			bindKey = target.name
		}
		added, err := s.bindHeardPhraseToTarget(raw, target.kind, bindKey)
		if err != nil {
			showSettingsError(err, w)
			return
		}
		if onDataChanged != nil {
			onDataChanged()
		}
		if added {
			calibHintLbl.SetText(fmt.Sprintf("✅ 已记住口音听写：「%s」→ %s（立即生效！）", raw, target.name))
		} else {
			calibHintLbl.SetText(fmt.Sprintf("「%s」已在「%s」的口音词库中。", raw, target.name))
		}
	})

	groupRadio := widget.NewRadioGroup([]string{vpGroupBase, vpGroupScroll, vpGroupSummon}, func(sel string) {
		currentGroup = sel
		if sel == vpGroupSummon {
			addSummonBtn.Show()
		} else {
			addSummonBtn.Hide()
		}
		refilter()
	})
	groupRadio.Horizontal = true
	groupRadio.Required = true
	groupRadio.SetSelected(vpGroupSummon)

	searchEntry.OnChanged = func(string) { refilter() }
	onlyFilterChk.OnChanged = func(on bool) {
		onlyStarOrRec = on
		refilter()
	}

	topControls := sectionCard("分组选择（基础槽位 · 秘卷组 · 通灵组）", container.NewVBox(
		container.NewBorder(nil, nil, nil, addSummonBtn, groupRadio),
		container.NewBorder(nil, nil, nil, container.NewHBox(clearSearchBtn, onlyFilterChk), searchEntry),
		countLbl,
	))

	listBG := canvas.NewRectangle(panelInput)
	listBG.CornerRadius = 8
	listBG.StrokeColor = panelBorder
	listBG.StrokeWidth = 1
	listContainer := container.NewStack(listBG, container.NewPadded(list))

	bottomPanel := sectionCard("录制、试听与纠偏（选中上方任意词即可操作）", container.NewVBox(
		selectedTitleLbl,
		container.NewBorder(nil, nil, nil, container.NewHBox(calib1Btn, playTplBtn, delTargetBtn, clearTplBtn), calib2Btn),
		calibHintLbl,
		tplSummaryLbl,
		widget.NewSeparator(),
		container.NewBorder(nil, nil, nil, quickBindSelectedBtn, heardLbl),
	))

	refilter()

	jumpFn := func(group, itemKey string) {
		searchEntry.SetText("")
		onlyFilterChk.SetChecked(false)
		onlyStarOrRec = false
		groupRadio.SetSelected(group)
		refilter()
		for i, r := range rows {
			if r.itemKey == itemKey || r.name == itemKey {
				selectedIdx = i
				if list != nil {
					list.Select(i)
					list.ScrollTo(i)
				}
				updateSelectedBar()
				break
			}
		}
	}

	return container.NewPadded(container.NewBorder(topControls, bottomPanel, nil, nil, listContainer)), jumpFn, refilter
}

// ---------- Tab 3: 现代化麦克风选择、SenseVoice 方言高精度包与全局自定义触发词 ----------

func (s *session) buildSubVoiceTab(w fyne.Window) (fyne.CanvasObject, func()) {
	s.mu.Lock()
	st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
	exePath := s.executablePath
	s.mu.Unlock()

	s.subMu.Lock()
	voiceInfo := s.subVoiceInfo
	voiceLast := s.subVoiceLast
	s.subMu.Unlock()
	if voiceInfo == "" {
		voiceInfo = "未开启"
	}

	voiceChk := widget.NewCheck("开启本地离线中文语音识别（纯本地推理，不联网）", nil)
	voiceChk.SetChecked(st.VoiceEnabled)

	// ---- Card 1: SenseVoiceSmall 40万小时方言/粤语高精度模型包 ----
	_, svReady := voice.FindSenseVoiceDir(exePath)
	svStatusLbl := subWrappedNote("")
	updateSVStatus := func(ready bool) {
		if ready {
			svStatusLbl.SetText("✅ 已安装 SenseVoiceSmall（40万小时全中文/各省口音/粤语，跨版本共享免重下）")
		} else {
			svStatusLbl.SetText("未安装高精度方言包（当前使用内置 20MB 轻量流式模型；如带口音或霸体/散识别不稳，强烈建议点击下方一键下载）")
		}
	}
	updateSVStatus(svReady)

	svProgBar := widget.NewProgressBar()
	svProgBar.Min = 0
	svProgBar.Max = 1
	svProgBar.Hide()

	var svCancel context.CancelFunc
	var svDlBtn *widget.Button
	svDlBtn = widget.NewButtonWithIcon("一键下载高精度方言模型（国内高速镜像 · 226MB）", theme.DownloadIcon(), func() {
		if svCancel != nil {
			svCancel()
			svCancel = nil
			svDlBtn.SetText("一键下载高精度方言模型（国内高速镜像 · 226MB）")
			svProgBar.Hide()
			svStatusLbl.SetText("已取消下载，随时可重新点击下载。")
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		svCancel = cancel
		svDlBtn.SetText("取消下载")
		svProgBar.SetValue(0)
		svProgBar.Show()
		svStatusLbl.SetText("正在连接国内高速镜像 (hf-mirror.com)…")

		go func() {
			_, err := voice.DownloadSenseVoice(ctx, func(done, total int64, stage string) {
				frac := 0.0
				if total > 0 {
					frac = float64(done) / float64(total)
					if frac > 1 {
						frac = 1
					}
				}
				postUI(func() {
					svProgBar.SetValue(frac)
					svStatusLbl.SetText(stage)
				})
			})
			postUI(func() {
				svCancel = nil
				svProgBar.Hide()
				if err != nil {
					svDlBtn.SetText("重新下载高精度方言模型（国内高速镜像 · 226MB）")
					svStatusLbl.SetText("下载失败：" + err.Error())
					return
				}
				svDlBtn.SetText("高精度方言模型已安装（点击可校验）")
				svDlBtn.Importance = widget.LowImportance
				updateSVStatus(true)

				s.mu.Lock()
				next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
				next.VoiceEngine = "sensevoice"
				s.cfg.UI.SubTimer = next
				snapshot := s.settingsSnapshotLocked()
				voiceOn := next.VoiceEnabled
				s.mu.Unlock()
				_ = snapshot.Save()
				if voiceOn {
					s.startSubTimerVoice(true)
				}
				dialog.ShowInformation("方言模型就绪", "SenseVoiceSmall 40万小时方言高精度模型已下载并启用！", w)
			})
		}()
	})
	if svReady {
		svDlBtn.SetText("高精度方言模型已安装（点击可校验）")
		svDlBtn.Importance = widget.LowImportance
	} else {
		svDlBtn.Importance = widget.HighImportance
	}

	const (
		langZhLabel    = "普通话与各省口音（推荐）"
		langYueLabel   = "粤语模式（广东/广西/港澳口音）"
		langMultiLabel = "中粤英自动混合"
	)
	langSelect := widget.NewSelect([]string{langZhLabel, langYueLabel, langMultiLabel}, nil)
	switch st.VoiceLanguage {
	case "yue":
		langSelect.SetSelected(langYueLabel)
	case "multi":
		langSelect.SetSelected(langMultiLabel)
	default:
		langSelect.SetSelected(langZhLabel)
	}
	langRow := container.NewBorder(nil, nil, widget.NewLabel("口音/方言偏好"), nil, langSelect)

	// ---- Card 2: 现代化麦克风设备选择 + 实时音量条 + 识别引擎 ----
	buildMicOptions := func() ([]string, map[string]string) {
		devs := voice.ListMicrophones()
		opts := make([]string, 0, len(devs))
		labelToID := make(map[string]string, len(devs))
		for _, d := range devs {
			opts = append(opts, d.Name)
			labelToID[d.Name] = d.ID
		}
		return opts, labelToID
	}
	micOptions, micLabelToID := buildMicOptions()
	micSelect := widget.NewSelect(micOptions, nil)
	selectMicByID := func(id string) {
		if id == "" {
			micSelect.SetSelected(voice.DefaultMicLabel)
			return
		}
		for label, devID := range micLabelToID {
			if strings.EqualFold(devID, id) || strings.EqualFold(label, id) {
				micSelect.SetSelected(label)
				return
			}
		}
		micSelect.SetSelected(voice.DefaultMicLabel)
	}
	selectMicByID(st.VoiceMicDevice)

	refreshMicBtn := widget.NewButtonWithIcon("刷新麦克风", theme.ViewRefreshIcon(), func() {
		cur := micLabelToID[micSelect.Selected]
		micOptions, micLabelToID = buildMicOptions()
		micSelect.Options = micOptions
		micSelect.Refresh()
		selectMicByID(cur)
	})
	micRow := container.NewBorder(nil, nil, nil, refreshMicBtn, micSelect)

	micLevelBar := widget.NewProgressBar()
	micLevelBar.Min = 0
	micLevelBar.Max = 1
	micLevelBar.TextFormatter = func() string { return "麦克风实时音量" }
	s.subMicLevelBar = micLevelBar

	// ---- 麦克风音量增益（加大声音）+ 3秒录音试听 ----
	gainVal := st.VoiceMicGain
	if gainVal < 0.5 || gainVal > 6.0 {
		gainVal = 1.0
	}
	gainLbl := widget.NewLabel(fmt.Sprintf("麦克风音量增益（加大声音）：%.1fx（1.0x 原声 · 声音小可拉到 2.0x~4.0x）", gainVal))
	gainSlider := widget.NewSlider(0.5, 6.0)
	gainSlider.Step = 0.5
	gainSlider.SetValue(gainVal)
	gainSlider.OnChanged = func(v float64) {
		v = math.Round(v*10) / 10
		tag := "原声"
		if v > 1.05 {
			tag = "已放大"
		} else if v < 0.95 {
			tag = "已衰减"
		}
		gainLbl.SetText(fmt.Sprintf("麦克风音量增益（加大声音）：%.1fx（%s · 内置防爆麦限幅）", v, tag))
		// Live hot-update running mic gain immediately so user feels the boost right away!
		s.subMu.Lock()
		ve := s.subVoice
		s.subMu.Unlock()
		if ve != nil && ve.Running() {
			ve.SetMicGain(v)
		}
	}

	var lastAuditionClip []float32
	auditionStatusLbl := subWrappedNote("试听提示：点「录音试听 3 秒」对着麦说两句，将按当前增益回放并检测音量是否合适。")
	var auditionRecBtn, auditionPlayBtn *widget.Button
	auditionPlayBtn = widget.NewButton("▶ 重放试听", func() {
		if len(lastAuditionClip) == 0 {
			dialog.ShowInformation("提示", "请先点击「录音试听 3 秒」录制一段声音。", w)
			return
		}
		clip := append([]float32(nil), lastAuditionClip...)
		auditionPlayBtn.Disable()
		auditionStatusLbl.SetText("🔊 正在重放刚才的试听录音…")
		go func() {
			err := voice.PlayPCM16k(clip)
			postUI(func() {
				auditionPlayBtn.Enable()
				if err != nil {
					auditionStatusLbl.SetText("❌ 回放失败：" + err.Error())
				} else {
					st := voice.AnalyzeAuditionClip(clip)
					auditionStatusLbl.SetText(fmt.Sprintf("回放完成（峰值 %.0f%%）· %s", st.Peak*100, st.Advice))
				}
			})
		}()
	})
	auditionPlayBtn.Disable()

	auditionRecBtn = widget.NewButtonWithIcon("🎧 录音试听 3 秒（测麦 + 测增益）", theme.VolumeUpIcon(), func() {
		micID := micLabelToID[micSelect.Selected]
		curGain := math.Round(gainSlider.Value*10) / 10
		auditionRecBtn.Disable()
		auditionPlayBtn.Disable()
		auditionStatusLbl.SetText(fmt.Sprintf("🔴 正在录音（3 秒 · 当前增益 %.1fx）：请对着麦克风正常说“霸体、螃蟹、一技能”…", curGain))

		// Temporarily pause active voice capture if running so exclusive mic drivers don't conflict.
		s.subMu.Lock()
		ve := s.subVoice
		wasRunning := ve != nil && ve.Running()
		s.subMu.Unlock()
		if wasRunning {
			s.stopSubTimerVoice()
		}

		go func() {
			clip, err := voice.RecordAuditionClip(micID, curGain, 3*time.Second, func(lv float32) {
				postUI(func() { micLevelBar.SetValue(float64(lv)) })
			})
			if err != nil {
				postUI(func() {
					auditionRecBtn.Enable()
					auditionStatusLbl.SetText("❌ 录音失败：" + err.Error())
					if wasRunning {
						s.startSubTimerVoice(false)
					}
				})
				return
			}
			stats := voice.AnalyzeAuditionClip(clip)
			postUI(func() {
				lastAuditionClip = clip
				auditionStatusLbl.SetText(fmt.Sprintf("🔊 录音完成（峰值 %.0f%%），正在回放试听…", stats.Peak*100))
			})
			perr := voice.PlayPCM16k(clip)
			postUI(func() {
				auditionRecBtn.Enable()
				auditionPlayBtn.Enable()
				if perr != nil {
					auditionStatusLbl.SetText(fmt.Sprintf("录音成功（峰值 %.0f%%），但播放失败：%s", stats.Peak*100, perr.Error()))
				} else {
					auditionStatusLbl.SetText(fmt.Sprintf("试听完成（增益 %.1fx · 峰值 %.0f%%）· %s", curGain, stats.Peak*100, stats.Advice))
				}
				if wasRunning {
					s.startSubTimerVoice(false)
				}
			})
		}()
	})
	auditionRow := container.NewBorder(nil, nil, nil, auditionPlayBtn, auditionRecBtn)

	const (
		engineAutoLabel   = "本地离线自动优选（默认免费 · 已装方言包用 SenseVoice，否则用内置 20MB 轻量）"
		engineSherpaLabel = "仅内置轻量流式中文（Zipformer 20MB · 极低内存）"
		engineCloudLabel  = "云端高精度 API 扩展（自填下方 URL / API Key · 断网自动回退本地）"
		engineSAPILabel   = "Windows 系统内置语音（旧版备选，不支持选麦）"
	)
	engineRadio := widget.NewRadioGroup([]string{engineAutoLabel, engineSherpaLabel, engineCloudLabel, engineSAPILabel}, nil)
	engineRadio.Required = true
	switch st.VoiceEngine {
	case "sapi":
		engineRadio.SetSelected(engineSAPILabel)
	case "sherpa":
		engineRadio.SetSelected(engineSherpaLabel)
	case "cloud":
		engineRadio.SetSelected(engineCloudLabel)
	default:
		engineRadio.SetSelected(engineAutoLabel)
	}

	// ---- Card 3: 可选云端高精度语音 API 扩展（参考 Mimi：大厂预设 + URL + API Key + 测速） ----
	presets := voice.CloudProviderPresets()
	presetLabels := make([]string, len(presets))
	labelToPreset := make(map[string]voice.CloudProviderPreset, len(presets))
	idToPresetLabel := make(map[string]string, len(presets))
	for i, p := range presets {
		presetLabels[i] = p.Label
		labelToPreset[p.Label] = p
		idToPresetLabel[p.ID] = p.Label
	}
	cloudURLEntry := widget.NewEntry()
	cloudURLEntry.SetPlaceHolder("如 https://api.siliconflow.cn/v1/audio/transcriptions")
	cloudURLEntry.SetText(st.VoiceCloudURL)

	cloudKeyEntry := widget.NewPasswordEntry()
	cloudKeyEntry.SetPlaceHolder("粘贴你的 API Key（仅存本机 config.json，绝不上传或打入诊断包）")
	cloudKeyEntry.SetText(st.VoiceCloudAPIKey)

	cloudModelEntry := widget.NewEntry()
	cloudModelEntry.SetPlaceHolder("如 FunAudioLLM/SenseVoiceSmall 或 qwen3-asr-flash")
	cloudModelEntry.SetText(st.VoiceCloudModel)

	cloudHintLbl := subWrappedNote("")
	syncingPreset := true
	cloudProviderSel := widget.NewSelect(presetLabels, func(sel string) {
		p, ok := labelToPreset[sel]
		if !ok {
			return
		}
		cloudHintLbl.SetText("配置说明：" + p.ConsoleHint)
		if syncingPreset {
			return
		}
		if p.DefaultURL != "" {
			cloudURLEntry.SetText(p.DefaultURL)
		}
		if p.DefaultModel != "" {
			cloudModelEntry.SetText(p.DefaultModel)
		}
	})
	if lbl, ok := idToPresetLabel[st.VoiceCloudProvider]; ok {
		cloudProviderSel.SetSelected(lbl)
	} else {
		cloudProviderSel.SetSelected(presetLabels[0])
	}
	cloudHintLbl.SetText("配置说明：" + voice.FindCloudPreset(st.VoiceCloudProvider).ConsoleHint)
	syncingPreset = false

	cloudTestStatusLbl := subWrappedNote("本地免费模型始终为默认；如需更极限准确率，可按需填入大厂 API Key 并在上方选择「云端高精度 API 扩展」。")
	var cloudTestBtn *widget.Button
	cloudTestBtn = widget.NewButtonWithIcon("测试云端连通性", theme.ConfirmIcon(), func() {
		p := labelToPreset[cloudProviderSel.Selected]
		voiceLang := "zh"
		switch langSelect.Selected {
		case langYueLabel:
			voiceLang = "yue"
		case langMultiLabel:
			voiceLang = "multi"
		}
		cl, err := voice.NewCloudASRClient(voice.CloudASRConfig{
			Provider: p.ID,
			URL:      cloudURLEntry.Text,
			APIKey:   cloudKeyEntry.Text,
			Model:    cloudModelEntry.Text,
			Language: voiceLang,
		})
		if err != nil {
			cloudTestStatusLbl.SetText("❌ 配置不完整：" + err.Error())
			return
		}
		cloudTestBtn.Disable()
		cloudTestStatusLbl.SetText("正在发送测试短音频验证 URL / API Key / 模型名…")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			dur, _, terr := cl.TestConnection(ctx)
			postUI(func() {
				cloudTestBtn.Enable()
				if terr != nil {
					cloudTestStatusLbl.SetText("❌ 连通失败：" + terr.Error())
				} else {
					cloudTestStatusLbl.SetText(fmt.Sprintf("✅ 连通成功！往返延迟 %d ms（可在上方识别引擎选「云端高精度 API 扩展」并点击保存启用）", dur.Milliseconds()))
				}
			})
		}()
	})

	threshLbl := widget.NewLabel(fmt.Sprintf("收音抗噪门限：%.2f（0.15~0.25 推荐；越高越抗游戏外放噪声）", st.VoiceThreshold))
	threshSlider := widget.NewSlider(0.10, 0.65)
	threshSlider.Step = 0.05
	threshSlider.SetValue(st.VoiceThreshold)
	threshSlider.OnChanged = func(v float64) {
		threshLbl.SetText(fmt.Sprintf("收音抗噪门限：%.2f（0.15~0.25 推荐；越高越抗游戏外放噪声）", v))
	}

	debLbl := widget.NewLabel(fmt.Sprintf("同槽位防抖间隔：%d 毫秒", st.VoiceDebounceMS))
	debSlider := widget.NewSlider(400, 3000)
	debSlider.Step = 100
	debSlider.SetValue(float64(st.VoiceDebounceMS))
	debSlider.OnChanged = func(v float64) {
		debLbl.SetText(fmt.Sprintf("同槽位防抖间隔：%.0f 毫秒", v))
	}

	voiceStatus := subWrappedNote("语音状态：" + voiceInfo)
	s.subVoiceStatus = voiceStatus
	testMsg := "最近命中：暂无（开启语音后对着麦克风说“曼波 / 一技能 / 霸体 / 散 / 螃蟹”即可实时验证）"
	if voiceLast != "" {
		testMsg = "最近命中：" + voiceLast
	}
	voiceTestLbl := subWrappedNote(testMsg)
	s.subVoiceTestLbl = voiceTestLbl

	// ---- Card 3: 全局自定义触发词（如 曼波 / 1 / 2） ----
	kw1 := widget.NewEntry()
	kw1.SetPlaceHolder("如：曼波，1，1技能，一（逗号分隔）")
	kw1.SetText(voice.FormatAliasList(st.CustomSkill1Keywords))
	kw2 := widget.NewEntry()
	kw2.SetPlaceHolder("如：2，2技能，二（逗号分隔）")
	kw2.SetText(voice.FormatAliasList(st.CustomSkill2Keywords))
	kwScroll := widget.NewEntry()
	kwScroll.SetPlaceHolder("如：放秘卷，卷（具体秘卷名如霸体/散/气旋已自动支持）")
	kwScroll.SetText(voice.FormatAliasList(st.CustomScrollKeywords))
	kwSummon := widget.NewEntry()
	kwSummon.SetPlaceHolder("如：放通灵，叫通灵（全部通灵兽名如熊猫/螃蟹/猿魔均已支持）")
	kwSummon.SetText(voice.FormatAliasList(st.CustomSummonKeywords))
	kwReset := widget.NewEntry()
	kwReset.SetPlaceHolder("如：清空，重来")
	kwReset.SetText(voice.FormatAliasList(st.CustomResetKeywords))

	syncKwEntries := func() {
		s.mu.Lock()
		cur := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		s.mu.Unlock()
		kw1.SetText(voice.FormatAliasList(cur.CustomSkill1Keywords))
		kw2.SetText(voice.FormatAliasList(cur.CustomSkill2Keywords))
		kwScroll.SetText(voice.FormatAliasList(cur.CustomScrollKeywords))
		kwSummon.SetText(voice.FormatAliasList(cur.CustomSummonKeywords))
		kwReset.SetText(voice.FormatAliasList(cur.CustomResetKeywords))
	}

	kwForm := widget.NewForm(
		widget.NewFormItem("一技能触发词", kw1),
		widget.NewFormItem("二技能触发词", kw2),
		widget.NewFormItem("秘卷触发词", kwScroll),
		widget.NewFormItem("通灵触发词", kwSummon),
		widget.NewFormItem("重置触发词", kwReset),
	)

	saveVoiceBtn := widget.NewButtonWithIcon("保存语音、麦克风与扩展配置", theme.DocumentSaveIcon(), func() {
		engineMode := "auto"
		switch engineRadio.Selected {
		case engineSAPILabel:
			engineMode = "sapi"
		case engineSherpaLabel:
			engineMode = "sherpa"
		case engineCloudLabel:
			engineMode = "cloud"
		}
		voiceLang := "zh"
		switch langSelect.Selected {
		case langYueLabel:
			voiceLang = "yue"
		case langMultiLabel:
			voiceLang = "multi"
		}
		micID := micLabelToID[micSelect.Selected]
		cloudPreset := labelToPreset[cloudProviderSel.Selected]
		if engineMode == "cloud" {
			if _, err := voice.NewCloudASRClient(voice.CloudASRConfig{
				Provider: cloudPreset.ID,
				URL:      cloudURLEntry.Text,
				APIKey:   cloudKeyEntry.Text,
				Model:    cloudModelEntry.Text,
				Language: voiceLang,
			}); err != nil {
				dialog.ShowError(err, w)
				return
			}
		}

		s.mu.Lock()
		prevMic := s.cfg.UI.SubTimer.VoiceMicDevice
		prevEngine := s.cfg.UI.SubTimer.VoiceEngine
		prevLang := s.cfg.UI.SubTimer.VoiceLanguage
		prevCloudURL := s.cfg.UI.SubTimer.VoiceCloudURL
		prevCloudKey := s.cfg.UI.SubTimer.VoiceCloudAPIKey
		prevCloudModel := s.cfg.UI.SubTimer.VoiceCloudModel
		next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		next.VoiceEnabled = voiceChk.Checked
		next.VoiceEngine = engineMode
		next.VoiceLanguage = voiceLang
		next.VoiceMicDevice = micID
		next.VoiceMicGain = math.Round(gainSlider.Value*10) / 10
		next.VoiceThreshold = math.Round(threshSlider.Value*100) / 100
		next.VoiceDebounceMS = int(math.Round(debSlider.Value))
		next.VoiceCloudProvider = cloudPreset.ID
		next.VoiceCloudURL = strings.TrimSpace(cloudURLEntry.Text)
		next.VoiceCloudAPIKey = strings.TrimSpace(cloudKeyEntry.Text)
		next.VoiceCloudModel = strings.TrimSpace(cloudModelEntry.Text)
		next.CustomSkill1Keywords = voice.ParseAliasList(kw1.Text)
		next.CustomSkill2Keywords = voice.ParseAliasList(kw2.Text)
		next.CustomScrollKeywords = voice.ParseAliasList(kwScroll.Text)
		next.CustomSummonKeywords = voice.ParseAliasList(kwSummon.Text)
		next.CustomResetKeywords = voice.ParseAliasList(kwReset.Text)
		s.cfg.UI.SubTimer = next
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()

		if err := snapshot.Save(); err != nil {
			showSettingsError(err, w)
			return
		}
		s.syncSubTimerVoiceKeywords()
		if next.VoiceEnabled {
			needRestart := prevMic != next.VoiceMicDevice ||
				prevEngine != next.VoiceEngine ||
				prevLang != next.VoiceLanguage ||
				(next.VoiceEngine == "cloud" && (prevCloudURL != next.VoiceCloudURL || prevCloudKey != next.VoiceCloudAPIKey || prevCloudModel != next.VoiceCloudModel))
			s.startSubTimerVoice(needRestart)
		} else {
			s.stopSubTimerVoice()
		}
		s.refreshSubTimerNow()
		dialog.ShowInformation("已保存", "语音设备、麦克风增益、引擎配置与自定义触发词已热更新生效。", w)
	})
	saveVoiceBtn.Importance = widget.HighImportance

	content := scrollableTab(container.NewVBox(
		sectionCard("高精度方言语音包（本地免费 · 强烈推荐）", container.NewVBox(
			svStatusLbl,
			svProgBar,
			svDlBtn,
			langRow,
		)),
		sectionCard("麦克风设备、音量放大（增益）与 3 秒试听", container.NewVBox(
			voiceChk,
			widget.NewLabel("选择麦克风输入设备"),
			micRow,
			micLevelBar,
			gainLbl,
			gainSlider,
			auditionRow,
			auditionStatusLbl,
			widget.NewSeparator(),
			widget.NewLabel("识别引擎（默认纯本地免费，按需可扩展云端大厂 API）"),
			engineRadio,
			threshLbl,
			threshSlider,
			debLbl,
			debSlider,
			voiceStatus,
			voiceTestLbl,
		)),
		sectionCard("云端高精度语音 API 扩展（可选 · 支持阿里云/硅基流动/智谱/阶跃/自定义 URL）", container.NewVBox(
			widget.NewForm(
				widget.NewFormItem("服务商预设", cloudProviderSel),
				widget.NewFormItem("接口 URL", cloudURLEntry),
				widget.NewFormItem("API Key", cloudKeyEntry),
				widget.NewFormItem("模型名称", cloudModelEntry),
			),
			cloudHintLbl,
			container.NewBorder(nil, nil, nil, cloudTestBtn, cloudTestStatusLbl),
		)),
		sectionCard("全局自定义触发词（任意中文词或 1 / 2 均可）", container.NewVBox(
			kwForm,
			subWrappedNote("例：在一技能填入「曼波，1」，说出「曼波」或「1」即刻计时；需要录声纹请切到「声纹校准」标签页（支持基础槽位 / 秘卷组 / 通灵组分别录制）。"),
		)),
		saveVoiceBtn,
	))
	return content, syncKwEntries
}

func isGenericStopWord(s string) bool {
	switch strings.TrimSpace(s) {
	case "的", "了", "啊", "嗯", "哦", "呃", "是", "我", "你", "他", "好", "对", "不", "有", "这", "那":
		return true
	default:
		return false
	}
}

// ---------- Tab 4: 现代化搜索 + 全虚拟滚动可编辑冷却表（忍者 / 秘卷 / 通灵，全支持 ★ 星标置顶） ----------

func (s *session) buildSubCatalogTab(w fyne.Window, jumpToVoiceprint func(group, itemKey string), onDataChanged func()) (fyne.CanvasObject, func()) {
	book := catalog.DefaultSkillBook()

	const (
		modeNinja  = "忍者技能表"
		modeScroll = "秘卷满级表"
		modeSummon = "通灵表与冷却"
	)

	currentMode := modeNinja
	onlyModified := false
	var filteredNinjas []catalog.NinjaSkills
	var filteredScrolls []catalog.SecretScroll
	var filteredSummons []catalog.SummonBeast
	selectedIdx := -1

	searchEntry := widget.NewEntry()
	searchEntry.SetPlaceHolder("搜索忍者名、技能名、秘卷名或通灵名（如 螃蟹、熊猫、霸体）…")
	clearSearchBtn := widget.NewButtonWithIcon("", theme.ContentClearIcon(), func() {
		searchEntry.SetText("")
	})
	onlyModChk := widget.NewCheck("仅看已改/星标", nil)
	countLbl := subWrappedNote("")

	// Inline summon global CD bar (visible in modeSummon)
	s.mu.Lock()
	initSummonSec := normalizedSubTimerConfig(s.cfg.UI.SubTimer).SummonSec
	s.mu.Unlock()
	sumSecEntry := widget.NewEntry()
	sumSecEntry.SetPlaceHolder("默认 20")
	sumSecEntry.SetText(formatOverrideInput(initSummonSec))

	var list *widget.List
	var refilter func()

	saveSumCDBtn := widget.NewButton("保存通灵CD", func() {
		v, err := strconv.ParseFloat(strings.TrimSpace(sumSecEntry.Text), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 1 || v > 120 {
			dialog.ShowError(fmt.Errorf("通灵固定冷却请输入 1 到 120 之间的秒数（官方固定 20 秒）"), w)
			return
		}
		v = math.Round(v*10) / 10
		s.mu.Lock()
		s.cfg.UI.SubTimer.SummonSec = v
		s.cfg.UI.SubTimer.SummonSecVersion = 2
		next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		s.subEngine.ApplySettings(subTimerSettingsFromConfig(next))
		showSettingsError(snapshot.Save(), w)
		if refilter != nil {
			refilter()
		}
		if onDataChanged != nil {
			onDataChanged()
		}
		s.refreshSubTimerNow()
		dialog.ShowInformation("已保存", fmt.Sprintf("所有通灵的固定冷却已更新为 %s。", formatSubCD(v)), w)
	})
	resetSumCDBtn := widget.NewButton("恢复20s", func() {
		sumSecEntry.SetText("20")
		s.mu.Lock()
		s.cfg.UI.SubTimer.SummonSec = catalog.DefaultSummonSeconds
		s.cfg.UI.SubTimer.SummonSecVersion = 2
		next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		s.subEngine.ApplySettings(subTimerSettingsFromConfig(next))
		showSettingsError(snapshot.Save(), w)
		if refilter != nil {
			refilter()
		}
		if onDataChanged != nil {
			onDataChanged()
		}
		s.refreshSubTimerNow()
	})
	addCustomSumBtn := widget.NewButtonWithIcon("添加通灵", theme.ContentAddIcon(), func() {
		nameEntry := widget.NewEntry()
		nameEntry.SetPlaceHolder("如：贝壳、大螃蟹、小熊猫")
		dialog.ShowForm("添加自定义通灵（统一触发固定冷却）", "添加并置顶", "取消", []*widget.FormItem{
			widget.NewFormItem("通灵名称", nameEntry),
		}, func(ok bool) {
			if !ok {
				return
			}
			_, _, err := s.addCustomSummon(nameEntry.Text)
			if err != nil {
				dialog.ShowError(err, w)
				return
			}
			if refilter != nil {
				refilter()
			}
			if onDataChanged != nil {
				onDataChanged()
			}
		}, w)
	})
	summonCDBar := container.NewBorder(
		nil, nil,
		widget.NewLabel("通灵固定冷却(秒)"),
		container.NewHBox(saveSumCDBtn, resetSumCDBtn, addCustomSumBtn),
		sumSecEntry,
	)
	summonCDBar.Hide()

	// Bottom detail editor widgets
	editorTitle := widget.NewLabel("请从上方列表选择一项进行编辑")
	editorTitle.TextStyle = fyne.TextStyle{Bold: true}
	editorSub := subWrappedNote("")

	nS1Sec := widget.NewEntry()
	nS1Sec.SetPlaceHolder("留空 = 使用内置表")
	nS1Alias := widget.NewEntry()
	nS1Alias.SetPlaceHolder("如：飞雷神，曼波（逗号分隔）")
	nS2Sec := widget.NewEntry()
	nS2Sec.SetPlaceHolder("留空 = 使用内置表")
	nS2Alias := widget.NewEntry()
	nS2Alias.SetPlaceHolder("如：螺旋丸，抓（逗号分隔）")

	scSec := widget.NewEntry()
	scSec.SetPlaceHolder("留空 = 使用官方满级冷却")
	scAlias := widget.NewEntry()
	scAlias.SetPlaceHolder("如：金身，防反（逗号分隔）")

	smAlias := widget.NewEntry()
	smAlias.SetPlaceHolder("如：旁蟹，大螃蟹，贝壳（逗号分隔，喊出统一计时 20s）")

	var ninjaEditorBox, scrollEditorBox, summonEditorBox *fyne.Container
	var delCustomSumBtn *widget.Button

	isNinjaModified := func(n catalog.NinjaSkills) bool {
		s.mu.Lock()
		ov, ok := s.cfg.UI.SubTimer.NinjaOverrides[n.NinjaName]
		s.mu.Unlock()
		return ok && (ov.Skill1Sec > 0 || ov.Skill2Sec > 0 || len(ov.Skill1Aliases) > 0 || len(ov.Skill2Aliases) > 0)
	}
	isScrollModified := func(sc catalog.SecretScroll) bool {
		s.mu.Lock()
		ov, ok := s.cfg.UI.SubTimer.ScrollOverrides[sc.ShortName]
		s.mu.Unlock()
		return ok && (ov.Seconds > 0 || len(ov.Aliases) > 0)
	}
	isSummonModified := func(sm catalog.SummonBeast) bool {
		if sm.Custom {
			return true
		}
		s.mu.Lock()
		ov, ok := s.cfg.UI.SubTimer.SummonOverrides[sm.Name]
		s.mu.Unlock()
		return ok && len(ov.Aliases) > 0
	}

	loadSelectedIntoEditor := func() {
		switch currentMode {
		case modeNinja:
			scrollEditorBox.Hide()
			summonEditorBox.Hide()
			if selectedIdx < 0 || selectedIdx >= len(filteredNinjas) {
				editorTitle.SetText("请点击上方列表中的任意忍者进行修改")
				editorSub.SetText("")
				ninjaEditorBox.Hide()
				return
			}
			n := filteredNinjas[selectedIdx]
			s.mu.Lock()
			ov := s.cfg.UI.SubTimer.NinjaOverrides[n.NinjaName]
			s.mu.Unlock()
			editorTitle.SetText(fmt.Sprintf("%s  (ID %d)", n.NinjaName, n.NinjaID))
			editorSub.SetText(fmt.Sprintf("官方原表：一技能「%s」%s  /  二技能「%s」%s",
				n.Skill1Name, formatSubCD(n.Skill1Seconds), n.Skill2Name, formatSubCD(n.Skill2Seconds)))
			nS1Sec.SetText(formatOverrideInput(ov.Skill1Sec))
			nS2Sec.SetText(formatOverrideInput(ov.Skill2Sec))
			nS1Alias.SetText(voice.FormatAliasList(ov.Skill1Aliases))
			nS2Alias.SetText(voice.FormatAliasList(ov.Skill2Aliases))
			ninjaEditorBox.Show()
		case modeScroll:
			ninjaEditorBox.Hide()
			summonEditorBox.Hide()
			if selectedIdx < 0 || selectedIdx >= len(filteredScrolls) {
				editorTitle.SetText("请点击上方列表中的任意秘卷进行修改")
				editorSub.SetText("")
				scrollEditorBox.Hide()
				return
			}
			sc := filteredScrolls[selectedIdx]
			s.mu.Lock()
			ov := s.cfg.UI.SubTimer.ScrollOverrides[sc.ShortName]
			s.mu.Unlock()
			editorTitle.SetText(fmt.Sprintf("%s（%s）", sc.ShortName, sc.Name))
			editorSub.SetText(fmt.Sprintf("官方 1.78.78.8 满级冷却：%s（1 级 %s）", formatSubCD(sc.MaxLevelSeconds), formatSubCD(sc.Lv1Seconds)))
			scSec.SetText(formatOverrideInput(ov.Seconds))
			scAlias.SetText(voice.FormatAliasList(ov.Aliases))
			scrollEditorBox.Show()
		case modeSummon:
			ninjaEditorBox.Hide()
			scrollEditorBox.Hide()
			if selectedIdx < 0 || selectedIdx >= len(filteredSummons) {
				editorTitle.SetText("请点击上方列表中的任意通灵进行编辑或录声纹")
				editorSub.SetText("")
				summonEditorBox.Hide()
				return
			}
			sm := filteredSummons[selectedIdx]
			s.mu.Lock()
			st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
			ov := st.SummonOverrides[sm.Name]
			s.mu.Unlock()
			editorTitle.SetText(fmt.Sprintf("通灵：%s（固定冷却 %s）", sm.Name, formatSubCD(st.SummonSec)))
			builtinAliases := strings.Join(sm.Aliases, "、")
			if builtinAliases == "" {
				builtinAliases = sm.Name
			}
			editorSub.SetText(fmt.Sprintf("内置识别词：%s（喊任意别名均统一触发固定 %s 通灵倒计时）", builtinAliases, formatSubCD(st.SummonSec)))
			smAlias.SetText(voice.FormatAliasList(ov.Aliases))
			if delCustomSumBtn != nil {
				if sm.Custom {
					delCustomSumBtn.Show()
				} else {
					delCustomSumBtn.Hide()
				}
			}
			summonEditorBox.Show()
		}
	}

	refilter = func() {
		q := strings.TrimSpace(searchEntry.Text)
		s.mu.Lock()
		st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		s.mu.Unlock()

		switch currentMode {
		case modeNinja:
			stars := s.starredNinjaSet()
			raw := s.sortNinjasByStar(book.SearchNinjas(q))
			if onlyModified {
				filteredNinjas = filteredNinjas[:0]
				for _, n := range raw {
					if isNinjaModified(n) || stars[catalog.NormSkillKey(n.NinjaName)] {
						filteredNinjas = append(filteredNinjas, n)
					}
				}
			} else {
				filteredNinjas = raw
			}
			countLbl.SetText(fmt.Sprintf("忍者技能表：匹配 %d 项（点名字旁 ★/☆ 置顶常用忍者）", len(filteredNinjas)))
			if len(filteredNinjas) > 0 {
				if selectedIdx < 0 || selectedIdx >= len(filteredNinjas) {
					selectedIdx = 0
				}
			} else {
				selectedIdx = -1
			}
		case modeScroll:
			stars := s.starredScrollSet()
			raw := s.sortScrollsByStar(book.SearchScrolls(q))
			if onlyModified {
				filteredScrolls = filteredScrolls[:0]
				for _, sc := range raw {
					if isScrollModified(sc) || stars[catalog.NormSkillKey(sc.ShortName)] {
						filteredScrolls = append(filteredScrolls, sc)
					}
				}
			} else {
				filteredScrolls = raw
			}
			countLbl.SetText(fmt.Sprintf("秘卷满级表：匹配 %d 项（★ 热门秘卷自动置顶，点 ★/☆ 可自由开关）", len(filteredScrolls)))
			if len(filteredScrolls) > 0 {
				if selectedIdx < 0 || selectedIdx >= len(filteredScrolls) {
					selectedIdx = 0
				}
			} else {
				selectedIdx = -1
			}
		case modeSummon:
			stars := s.starredSummonSet()
			raw := s.sortSummonsByStar(book.SearchSummons(q, st.CustomSummons...))
			if onlyModified {
				filteredSummons = filteredSummons[:0]
				for _, sm := range raw {
					if isSummonModified(sm) || stars[catalog.NormSkillKey(sm.Name)] {
						filteredSummons = append(filteredSummons, sm)
					}
				}
			} else {
				filteredSummons = raw
			}
			countLbl.SetText(fmt.Sprintf("通灵表：匹配 %d 项（全部统一固定 %s · 点 ★/☆ 置顶 · 支持添加自定义通灵）", len(filteredSummons), formatSubCD(st.SummonSec)))
			if len(filteredSummons) > 0 {
				if selectedIdx < 0 || selectedIdx >= len(filteredSummons) {
					selectedIdx = 0
				}
			} else {
				selectedIdx = -1
			}
		}
		if list != nil {
			list.UnselectAll()
			list.Refresh()
			if selectedIdx >= 0 {
				list.Select(selectedIdx)
			}
		}
		loadSelectedIntoEditor()
	}

	// Virtualized Fyne List for ALL 3 catalog modes with inline ★/☆ star toggle right next to the name!
	list = widget.NewList(
		func() int {
			switch currentMode {
			case modeScroll:
				return len(filteredScrolls)
			case modeSummon:
				return len(filteredSummons)
			default:
				return len(filteredNinjas)
			}
		},
		func() fyne.CanvasObject {
			starBtn := widget.NewButton("☆", nil)
			starBtn.Importance = widget.LowImportance
			name := widget.NewLabel("名称占位")
			name.TextStyle = fyne.TextStyle{Bold: true}
			detail := widget.NewLabel("冷却")
			detail.Importance = widget.LowImportance
			return container.NewBorder(nil, nil, container.NewHBox(starBtn, name), detail)
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			box := obj.(*fyne.Container)
			var leftBox *fyne.Container
			var rightLbl *widget.Label
			for _, o := range box.Objects {
				switch c := o.(type) {
				case *fyne.Container:
					leftBox = c
				case *widget.Label:
					rightLbl = c
				}
			}
			if leftBox == nil || len(leftBox.Objects) < 2 || rightLbl == nil {
				return
			}
			starBtn := leftBox.Objects[0].(*widget.Button)
			leftLbl := leftBox.Objects[1].(*widget.Label)
			starBtn.Show()

			switch currentMode {
			case modeScroll:
				if id < 0 || id >= len(filteredScrolls) {
					return
				}
				sc := filteredScrolls[id]
				stars := s.starredScrollSet()
				applyStarButtonStyle(starBtn, stars[catalog.NormSkillKey(sc.ShortName)])
				shortName := sc.ShortName
				starBtn.OnTapped = func() {
					if _, err := s.toggleScrollStar(shortName); err != nil {
						showSettingsError(err, w)
						return
					}
					refilter()
					if onDataChanged != nil {
						onDataChanged()
					}
				}
				eff := s.subEngine.EffectiveScrollSeconds(sc.ShortName)
				mark := ""
				if isScrollModified(sc) {
					mark = " [已改]"
				}
				vpTag := ""
				if s.subVoiceTemplates != nil {
					if cnt := s.subVoiceTemplates.CountForTarget(voice.CommandScrollNamed, sc.ShortName); cnt > 0 {
						vpTag = fmt.Sprintf(" · 🎙×%d", cnt)
					}
				}
				leftLbl.SetText(sc.ShortName + mark)
				rightLbl.SetText(fmt.Sprintf("%s · %s%s", sc.Name, formatSubCD(eff), vpTag))

			case modeSummon:
				if id < 0 || id >= len(filteredSummons) {
					return
				}
				sm := filteredSummons[id]
				stars := s.starredSummonSet()
				applyStarButtonStyle(starBtn, stars[catalog.NormSkillKey(sm.Name)])
				smName := sm.Name
				starBtn.OnTapped = func() {
					if _, err := s.toggleSummonStar(smName); err != nil {
						showSettingsError(err, w)
						return
					}
					refilter()
					if onDataChanged != nil {
						onDataChanged()
					}
				}
				s.mu.Lock()
				st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
				ov := st.SummonOverrides[sm.Name]
				s.mu.Unlock()
				mark := ""
				if sm.Custom {
					mark = " [自建]"
				} else if len(ov.Aliases) > 0 {
					mark = " [已改]"
				}
				itemKey := sm.Name
				if sm.Name == "通灵" {
					itemKey = ""
				}
				vpTag := ""
				if s.subVoiceTemplates != nil {
					if cnt := s.subVoiceTemplates.CountForTarget(voice.CommandSummon, itemKey); cnt > 0 {
						vpTag = fmt.Sprintf(" · 🎙×%d", cnt)
					}
				}
				aliasTag := ""
				if len(ov.Aliases) > 0 {
					aliasTag = " · 词:" + strings.Join(ov.Aliases, "/")
				}
				leftLbl.SetText(sm.Name + mark)
				rightLbl.SetText(fmt.Sprintf("固定 %s%s%s", formatSubCD(st.SummonSec), vpTag, aliasTag))

			default:
				if id < 0 || id >= len(filteredNinjas) {
					return
				}
				n := filteredNinjas[id]
				stars := s.starredNinjaSet()
				applyStarButtonStyle(starBtn, stars[catalog.NormSkillKey(n.NinjaName)])
				nName := n.NinjaName
				starBtn.OnTapped = func() {
					if _, err := s.toggleNinjaStar(nName); err != nil {
						showSettingsError(err, w)
						return
					}
					refilter()
				}
				s.mu.Lock()
				ov := s.cfg.UI.SubTimer.NinjaOverrides[n.NinjaName]
				s.mu.Unlock()
				s1 := n.Skill1Seconds
				if ov.Skill1Sec > 0 {
					s1 = ov.Skill1Sec
				}
				s2 := n.Skill2Seconds
				if ov.Skill2Sec > 0 {
					s2 = ov.Skill2Sec
				}
				mark := ""
				if isNinjaModified(n) {
					mark = " [已改]"
				}
				leftLbl.SetText(n.NinjaName + mark)
				rightLbl.SetText(fmt.Sprintf("1:%s / 2:%s", formatSubCD(s1), formatSubCD(s2)))
			}
		},
	)
	list.OnSelected = func(id widget.ListItemID) {
		selectedIdx = id
		loadSelectedIntoEditor()
	}

	parseOptionalCD := func(raw, label string) (float64, error) {
		txt := strings.TrimSpace(raw)
		if txt == "" || txt == "0" {
			return 0, nil
		}
		v, err := strconv.ParseFloat(txt, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 120 {
			return 0, fmt.Errorf("%s 请输入 0 到 120 之间的秒数（留空为默认）", label)
		}
		return math.Round(v*10) / 10, nil
	}

	// ---- Ninja save / reset ----
	saveNinjaBtn := widget.NewButtonWithIcon("保存此忍者修改", theme.DocumentSaveIcon(), func() {
		if selectedIdx < 0 || selectedIdx >= len(filteredNinjas) {
			return
		}
		n := filteredNinjas[selectedIdx]
		v1, err := parseOptionalCD(nS1Sec.Text, "一技能冷却")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		v2, err := parseOptionalCD(nS2Sec.Text, "二技能冷却")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		a1 := voice.ParseAliasList(nS1Alias.Text)
		a2 := voice.ParseAliasList(nS2Alias.Text)

		s.mu.Lock()
		if s.cfg.UI.SubTimer.NinjaOverrides == nil {
			s.cfg.UI.SubTimer.NinjaOverrides = map[string]config.NinjaCooldownOverride{}
		}
		if v1 == 0 && v2 == 0 && len(a1) == 0 && len(a2) == 0 {
			delete(s.cfg.UI.SubTimer.NinjaOverrides, n.NinjaName)
		} else {
			s.cfg.UI.SubTimer.NinjaOverrides[n.NinjaName] = config.NinjaCooldownOverride{
				Skill1Sec:     v1,
				Skill2Sec:     v2,
				Skill1Aliases: a1,
				Skill2Aliases: a2,
			}
		}
		next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()

		s.subEngine.ApplySettings(subTimerSettingsFromConfig(next))
		s.syncSubTimerVoiceKeywords()
		showSettingsError(snapshot.Save(), w)
		list.Refresh()
		s.refreshSubTimerNow()
	})
	saveNinjaBtn.Importance = widget.HighImportance

	resetNinjaBtn := widget.NewButton("恢复此忍者默认", func() {
		if selectedIdx < 0 || selectedIdx >= len(filteredNinjas) {
			return
		}
		n := filteredNinjas[selectedIdx]
		s.mu.Lock()
		delete(s.cfg.UI.SubTimer.NinjaOverrides, n.NinjaName)
		next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		s.subEngine.ApplySettings(subTimerSettingsFromConfig(next))
		s.syncSubTimerVoiceKeywords()
		showSettingsError(snapshot.Save(), w)
		refilter()
		s.refreshSubTimerNow()
	})

	ninjaEditorBox = container.NewVBox(
		container.NewGridWithColumns(2,
			container.NewVBox(widget.NewLabel("一技能冷却覆盖(秒，留空用原表)"), nS1Sec),
			container.NewVBox(widget.NewLabel("一技能语音简称（如 飞雷神，曼波）"), nS1Alias),
			container.NewVBox(widget.NewLabel("二技能冷却覆盖(秒，留空用原表)"), nS2Sec),
			container.NewVBox(widget.NewLabel("二技能语音简称（如 螺旋丸）"), nS2Alias),
		),
		container.NewGridWithColumns(2, saveNinjaBtn, resetNinjaBtn),
	)

	// ---- Scroll save / reset / jump to voiceprint ----
	saveScrollBtn := widget.NewButtonWithIcon("保存秘卷修改", theme.DocumentSaveIcon(), func() {
		if selectedIdx < 0 || selectedIdx >= len(filteredScrolls) {
			return
		}
		sc := filteredScrolls[selectedIdx]
		v, err := parseOptionalCD(scSec.Text, "秘卷冷却")
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		aliases := voice.ParseAliasList(scAlias.Text)

		s.mu.Lock()
		if s.cfg.UI.SubTimer.ScrollOverrides == nil {
			s.cfg.UI.SubTimer.ScrollOverrides = map[string]config.ScrollCooldownOverride{}
		}
		if v == 0 && len(aliases) == 0 {
			delete(s.cfg.UI.SubTimer.ScrollOverrides, sc.ShortName)
		} else {
			s.cfg.UI.SubTimer.ScrollOverrides[sc.ShortName] = config.ScrollCooldownOverride{
				Seconds: v,
				Aliases: aliases,
			}
		}
		next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()

		s.subEngine.ApplySettings(subTimerSettingsFromConfig(next))
		s.syncSubTimerVoiceKeywords()
		showSettingsError(snapshot.Save(), w)
		s.refreshSubTimerScrollDropdown()
		if onDataChanged != nil {
			onDataChanged()
		}
		list.Refresh()
		s.refreshSubTimerNow()
	})
	saveScrollBtn.Importance = widget.HighImportance

	resetScrollBtn := widget.NewButton("恢复默认", func() {
		if selectedIdx < 0 || selectedIdx >= len(filteredScrolls) {
			return
		}
		sc := filteredScrolls[selectedIdx]
		s.mu.Lock()
		delete(s.cfg.UI.SubTimer.ScrollOverrides, sc.ShortName)
		next := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		s.subEngine.ApplySettings(subTimerSettingsFromConfig(next))
		s.syncSubTimerVoiceKeywords()
		showSettingsError(snapshot.Save(), w)
		s.refreshSubTimerScrollDropdown()
		if onDataChanged != nil {
			onDataChanged()
		}
		refilter()
		s.refreshSubTimerNow()
	})

	jumpScrollVPBtn := widget.NewButtonWithIcon("去录此秘卷声纹", theme.MediaRecordIcon(), func() {
		if selectedIdx < 0 || selectedIdx >= len(filteredScrolls) || jumpToVoiceprint == nil {
			return
		}
		jumpToVoiceprint(vpGroupScroll, filteredScrolls[selectedIdx].ShortName)
	})

	scrollEditorBox = container.NewVBox(
		container.NewGridWithColumns(2,
			container.NewVBox(widget.NewLabel("满级冷却覆盖(秒，留空用官方表)"), scSec),
			container.NewVBox(widget.NewLabel("自定义语音别名（逗号分隔）"), scAlias),
		),
		container.NewGridWithColumns(3, saveScrollBtn, jumpScrollVPBtn, resetScrollBtn),
	)
	scrollEditorBox.Hide()

	// ---- Summon per-beast alias editor + jump to voiceprint + delete custom ----
	saveSummonAliasBtn := widget.NewButtonWithIcon("保存此通灵别名", theme.DocumentSaveIcon(), func() {
		if selectedIdx < 0 || selectedIdx >= len(filteredSummons) {
			return
		}
		sm := filteredSummons[selectedIdx]
		aliases := voice.ParseAliasList(smAlias.Text)
		s.mu.Lock()
		if s.cfg.UI.SubTimer.SummonOverrides == nil {
			s.cfg.UI.SubTimer.SummonOverrides = map[string]config.SummonAliasOverride{}
		}
		if len(aliases) == 0 {
			delete(s.cfg.UI.SubTimer.SummonOverrides, sm.Name)
		} else {
			s.cfg.UI.SubTimer.SummonOverrides[sm.Name] = config.SummonAliasOverride{Aliases: aliases}
		}
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		s.syncSubTimerVoiceKeywords()
		showSettingsError(snapshot.Save(), w)
		list.Refresh()
		if onDataChanged != nil {
			onDataChanged()
		}
	})
	saveSummonAliasBtn.Importance = widget.HighImportance

	jumpSummonVPBtn := widget.NewButtonWithIcon("去录此通灵声纹", theme.MediaRecordIcon(), func() {
		if selectedIdx < 0 || selectedIdx >= len(filteredSummons) || jumpToVoiceprint == nil {
			return
		}
		sm := filteredSummons[selectedIdx]
		itemKey := sm.Name
		if sm.Name == "通灵" {
			itemKey = ""
		}
		jumpToVoiceprint(vpGroupSummon, itemKey)
	})

	delCustomSumBtn = widget.NewButton("删除自建通灵", func() {
		if selectedIdx < 0 || selectedIdx >= len(filteredSummons) {
			return
		}
		sm := filteredSummons[selectedIdx]
		if !sm.Custom {
			return
		}
		if err := s.removeCustomSummon(sm.Name); err != nil {
			showSettingsError(err, w)
			return
		}
		refilter()
		if onDataChanged != nil {
			onDataChanged()
		}
	})
	delCustomSumBtn.Hide()

	summonEditorBox = container.NewVBox(
		widget.NewLabel("此通灵的自定义语音/口音别名（逗号分隔，喊出统一计时固定通灵冷却）"),
		smAlias,
		container.NewGridWithColumns(3, saveSummonAliasBtn, jumpSummonVPBtn, delCustomSumBtn),
	)
	summonEditorBox.Hide()

	searchBar := container.NewBorder(nil, nil, nil, container.NewHBox(clearSearchBtn, onlyModChk), searchEntry)

	editorCard := sectionCard("选中项编辑", container.NewVBox(
		editorTitle,
		editorSub,
		ninjaEditorBox,
		scrollEditorBox,
		summonEditorBox,
	))

	listBG := canvas.NewRectangle(panelInput)
	listBG.CornerRadius = 8
	listBG.StrokeColor = panelBorder
	listBG.StrokeWidth = 1
	listContainer := container.NewStack(listBG, container.NewPadded(list))

	modeRadio := widget.NewRadioGroup([]string{modeNinja, modeScroll, modeSummon}, func(sel string) {
		currentMode = sel
		selectedIdx = 0
		if sel == modeSummon {
			summonCDBar.Show()
		} else {
			summonCDBar.Hide()
		}
		refilter()
	})
	modeRadio.Horizontal = true
	modeRadio.Required = true
	modeRadio.SetSelected(modeNinja)

	searchEntry.OnChanged = func(string) {
		selectedIdx = 0
		refilter()
	}
	onlyModChk.OnChanged = func(on bool) {
		onlyModified = on
		selectedIdx = 0
		refilter()
	}

	refilter()

	topSection := sectionCard("选择要修改的冷却表（三组均支持名字旁 ★ 标星置顶）", container.NewVBox(
		modeRadio,
		summonCDBar,
		searchBar,
		countLbl,
	))
	return container.NewPadded(container.NewBorder(topSection, editorCard, nil, nil, listContainer)), refilter
}

// ---------- Tab 5: 数据安全、声纹防重录备份与缓存清理 ----------

func (s *session) buildSubDataTab(w fyne.Window, onImported func()) fyne.CanvasObject {
	vpHealthLbl := subWrappedNote("")
	userDataLbl := subWrappedNote("")
	modelsLbl := subWrappedNote("")
	cacheLbl := subWrappedNote("")
	pathLbl := subWrappedNote("")

	refreshSummary := func() {
		s.mu.Lock()
		cfgPath := s.cfgPath
		s.mu.Unlock()
		tplPath := s.voiceTemplatesPath()
		sum := appstorage.ComputeSummary(cfgPath, tplPath)

		totalVP := 0
		rawVP := 0
		recovered := ""
		mirrorActive := false
		if s.subVoiceTemplates != nil {
			totalVP = s.subVoiceTemplates.Count()
			rawVP = s.subVoiceTemplates.RawMasterCount()
			recovered = s.subVoiceTemplates.RecoveredFrom()
			mirrorActive = s.subVoiceTemplates.MirrorPath() != ""
		}

		mirrorText := "已开启配置目录持久保存 + .bak 自动容灾备份"
		if mirrorActive {
			if sum.MirrorPresent {
				mirrorText = "✅ 便携版漫游防丢已就绪（%APPDATA%\\NarutoTimer\\voice_templates.mirror.json）：以后换新文件夹解压新版会自动继承声纹！"
			} else {
				mirrorText = "便携版漫游防丢已开启：录完第一条声纹后会自动同步镜像到 %APPDATA%\\NarutoTimer\\"
			}
		}
		recNote := ""
		if recovered == "mirror" {
			recNote = "\n✨ 本次启动已自动从漫游备份恢复了你的历史声纹。"
		} else if recovered == "bak" {
			recNote = "\n✨ 本次启动已自动从 .bak 容灾备份修复了声纹文件。"
		}
		vpHealthLbl.SetText(fmt.Sprintf(
			"已录制词声纹：%d 条（其中含原始音频母带 %d 条 —— 未来升级降噪/声纹引擎时将自动后台重算特征，无需重新录制）\n%s%s",
			totalVP, rawVP, mirrorText, recNote,
		))
		userDataLbl.SetText(fmt.Sprintf("核心用户数据（配置 + 声纹母带 + 容灾备份 · 永不自动清理）：%s", appstorage.FormatBytes(sum.UserDataBytes)))
		modelsLbl.SetText(fmt.Sprintf("离线模型库（独立 OTA AI 模型历史版本 + SenseVoice 方言模型 · 跨版本共享免重下）：%s", appstorage.FormatBytes(sum.ModelsBytes)))
		cacheLbl.SetText(fmt.Sprintf("运行解压缓存：当前版本 %s  |  可安全清理的旧版本残余缓存：%s（%d 个目录）",
			appstorage.FormatBytes(sum.RuntimeCacheBytes), appstorage.FormatBytes(sum.CleanableCacheBytes), sum.StaleDirCount))
		pathLbl.SetText(fmt.Sprintf("数据目录：%s\n缓存目录：%s", sum.ConfigDir, sum.CacheDir))
	}
	refreshSummary()

	refreshBtn := widget.NewButtonWithIcon("刷新空间统计", theme.ViewRefreshIcon(), func() {
		refreshSummary()
	})

	cleanCacheBtn := widget.NewButtonWithIcon("清理过期运行缓存（绝不删声纹和配置）", theme.DeleteIcon(), func() {
		dirs, freed := appstorage.CleanStaleCaches()
		refreshSummary()
		if dirs == 0 {
			dialog.ShowInformation("已是最新状态", "当前没有旧版本残余运行缓存需要清理。", w)
		} else {
			dialog.ShowInformation("清理完成", fmt.Sprintf("已安全清理 %d 个旧版本运行缓存目录，释放 %s 空间。\n你的声纹、配置、标星与已下载模型均完好保留。", dirs, appstorage.FormatBytes(freed)), w)
		}
	})

	exportBtn := widget.NewButtonWithIcon("一键导出个人备份（Windows ↔ Android 互通）", theme.DocumentSaveIcon(), func() {
		s.mu.Lock()
		st := normalizedSubTimerConfig(s.cfg.UI.SubTimer)
		s.mu.Unlock()
		b := appstorage.BuildBackup(st, s.subVoiceTemplates)
		raw, err := appstorage.MarshalBackup(b)
		if err != nil {
			dialog.ShowError(err, w)
			return
		}
		d := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
			if err != nil {
				dialog.ShowError(err, w)
				return
			}
			if writer == nil {
				return
			}
			defer writer.Close()
			if _, werr := writer.Write(raw); werr != nil {
				dialog.ShowError(werr, w)
				return
			}
			dialog.ShowInformation("导出成功", fmt.Sprintf("已导出 %d 条声纹（含音频母带）、所有 ★ 标星、自定义通灵及冷却/口音配置。\n该文件可直接导入到另一台电脑或安卓手机！", len(b.VoiceTemplates)), w)
		}, w)
		d.SetFileName(fmt.Sprintf("naruto-timer-backup-%s.ntbackup.json", time.Now().Format("20060102-1504")))
		d.SetFilter(fynestorage.NewExtensionFileFilter([]string{".json"}))
		d.Show()
	})
	exportBtn.Importance = widget.HighImportance

	importBtn := widget.NewButtonWithIcon("一键导入恢复备份（合并保留现有数据）", theme.FolderOpenIcon(), func() {
		d := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
			if err != nil {
				dialog.ShowError(err, w)
				return
			}
			if reader == nil {
				return
			}
			defer reader.Close()
			raw, rerr := io.ReadAll(io.LimitReader(reader, 64<<20))
			if rerr != nil {
				dialog.ShowError(rerr, w)
				return
			}
			b, perr := appstorage.ParseBackup(raw)
			if perr != nil {
				dialog.ShowError(perr, w)
				return
			}

			var enhance func([]float32) []float32
			s.subMu.Lock()
			if s.subVoice != nil && s.subVoice.Running() {
				enhance = s.subVoice.EnhanceAudio
			}
			s.subMu.Unlock()

			addedVP := 0
			if s.subVoiceTemplates != nil && len(b.VoiceTemplates) > 0 {
				addedVP = s.subVoiceTemplates.MergeTemplates(b.VoiceTemplates, enhance)
			}

			s.mu.Lock()
			next := appstorage.MergeBackupIntoSubTimer(normalizedSubTimerConfig(s.cfg.UI.SubTimer), b)
			s.cfg.UI.SubTimer = next
			snapshot := s.settingsSnapshotLocked()
			s.mu.Unlock()

			s.subEngine.ApplySettings(subTimerSettingsFromConfig(next))
			s.syncSubTimerVoiceKeywords()
			if serr := snapshot.Save(); serr != nil {
				showSettingsError(serr, w)
				return
			}
			s.refreshSubTimerScrollDropdown()
			s.refreshSubTimerNow()
			refreshSummary()
			if onImported != nil {
				onImported()
			}
			dialog.ShowInformation("导入成功", fmt.Sprintf("已合并导入 %d 条词声纹以及所有标星、自定义通灵与口音配置（你的本地麦克风与快捷键保持不变）。", addedVP), w)
		}, w)
		d.SetFilter(fynestorage.NewExtensionFileFilter([]string{".json"}))
		d.Show()
	})

	return scrollableTab(container.NewVBox(
		sectionCard("声纹防重录保护（原始音频母带 + 自动容灾）", container.NewVBox(
			vpHealthLbl,
			subWrappedNote("隐私承诺：你的个人语音声纹母带严格保存在本地，绝不会上传联网，也不会包含在任何诊断日志压缩包中。"),
		)),
		sectionCard("跨设备个人数据备份（换电脑 / 换手机 / 电脑↔手机互通）", container.NewVBox(
			subWrappedNote("一键打包导出你的全部词声纹母带、★ 标星列表、自定义通灵、秘卷/忍者冷却覆盖和口音关键词。导入时自动智能合并，不会覆盖目标设备的麦克风与快捷键。"),
			container.NewGridWithColumns(2, exportBtn, importBtn),
		)),
		sectionCard("数据与缓存空间管理", container.NewVBox(
			userDataLbl,
			modelsLbl,
			cacheLbl,
			widget.NewSeparator(),
			pathLbl,
			container.NewGridWithColumns(2, cleanCacheBtn, refreshBtn),
		)),
	))
}
