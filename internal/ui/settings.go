package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"narutotimer/internal/config"
	"narutotimer/internal/identity"
	"narutotimer/internal/neural"
	"narutotimer/internal/ninja"
)

// scrollableTab wraps a vertical settings page with a dedicated right-side
// gutter so the scrollbar never overlaps section cards or interactive controls.
func scrollableTab(body fyne.CanvasObject) *container.Scroll {
	gutter := canvas.NewRectangle(transparentColor)
	gutter.SetMinSize(fyne.NewSize(16, 0))
	return container.NewVScroll(container.NewBorder(nil, nil, nil, gutter, body))
}

const identityFreshFor = 2 * time.Second

func manualSide(side string) bool { return side == "left" || side == "right" }

func sideMode(label string) string {
	switch label {
	case "左边", "left":
		return "left"
	case "右边", "right":
		return "right"
	default:
		return "auto"
	}
}

func sideLabel(mode string) string {
	switch mode {
	case "left":
		return "左边"
	case "right":
		return "右边"
	default:
		return "自动认边"
	}
}

func (s *session) restoreSide() {
	s.remember = s.cfg.UI.RememberSide
	mode := sideMode(s.cfg.UI.PlayerSide)
	if !s.remember {
		mode = "auto"
	}
	s.setSideModeLocked(mode)
}

// The caller holds s.mu (or is initializing an unpublished session).
func (s *session) setSideModeLocked(mode string) {
	oldMode := sideMode(s.cfg.UI.PlayerSide)
	s.cfg.UI.PlayerSide = mode
	if manualSide(mode) {
		if s.side != mode {
			s.oppName = ""
		}
		s.side = mode
		return
	}
	// Saving other settings in auto does not discard a valid VS recognition.
	if oldMode == "auto" && manualSide(s.side) {
		return
	}
	s.side, s.oppName = "", ""
	if manualSide(s.autoIdentity.Side) && time.Since(s.autoIdentityAt) < identityFreshFor {
		s.side = s.autoIdentity.Side
		s.oppName = s.autoIdentity.Opp
		if s.autoIdentity.Mine != "" {
			s.myName = s.autoIdentity.Mine
		}
	}
}

func (s *session) clearAutoIdentity() {
	s.autoIdentity = identity.Readout{}
	s.autoIdentityAt = time.Time{}
	s.autoIdentityFromVS = false
	if !manualSide(s.cfg.UI.PlayerSide) {
		s.side, s.oppName = "", ""
	}
}

// settingsSnapshotLocked captures the settings to persist; the caller holds
// s.mu and calls Save on the result after releasing it. The capture loop takes
// s.mu on every frame, so the disk write (fsync, antivirus) must not run under
// it. Snapshots are ordered by s.cfgWriter: an older one never overwrites the
// user's more recent selection.
func (s *session) settingsSnapshotLocked() config.Snapshot {
	cfg := s.cfg
	cfg.UI.RememberSide = s.remember
	if !s.remember {
		cfg.UI.PlayerSide = "auto"
	}
	return s.cfgWriter.Snapshot(s.cfgPath, cfg)
}

func (s *session) selectSideMode(mode string) error {
	mode = sideMode(mode)
	s.mu.Lock()
	s.setSideModeLocked(mode)
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	err := snapshot.Save()
	s.syncSettingsSide()
	s.refreshOverlay()
	s.syncSubTimerOpponent()
	return err
}

func (s *session) setRememberSide(remember bool) error {
	s.mu.Lock()
	s.remember, s.cfg.UI.RememberSide = remember, remember
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	return snapshot.Save()
}

func (s *session) syncSettingsSide() {
	if s.settingsSide == nil {
		return
	}
	s.mu.Lock()
	label := sideLabel(s.cfg.UI.PlayerSide)
	s.mu.Unlock()
	if s.settingsSide.Selected != label {
		onChanged := s.settingsSide.OnChanged
		s.settingsSide.OnChanged = nil
		s.settingsSide.SetSelected(label)
		s.settingsSide.OnChanged = onChanged
	}
}

func showSettingsError(err error, w fyne.Window) {
	if err != nil && w != nil {
		dialog.ShowError(fmt.Errorf("设置已应用，但保存失败：%w", err), w)
	}
}

// settingsWindow is where errors from overlay/mini actions are shown: the
// open settings window if any, else the full overlay.
func (s *session) dialogWindow() fyne.Window {
	if s.settings != nil {
		return s.settings
	}
	return s.win
}

// openSettings shows the settings window. An existing window is only brought
// forward: rebuilding it would cancel a running update download or emulator
// scan and lose the selected tab. Live-applied controls are kept in sync by
// syncSettingsControls, so nothing in it can be stale.
func (s *session) openSettings() {
	if s.settings != nil && s.settingsTabs != nil {
		s.syncSettingsControls()
		s.settings.Show()
		s.settings.RequestFocus()
		return
	}
	s.buildSettings(0)
}

// rebuildSettings replaces the content in place (e.g. after the update source
// changes), keeping the selected tab.
func (s *session) rebuildSettings() {
	tab := 0
	if s.settingsTabs != nil {
		tab = s.settingsTabs.SelectedIndex()
	}
	s.buildSettings(tab)
}

func (s *session) buildSettings(tab int) {
	w := s.settings
	if w == nil {
		w = fyne.CurrentApp().NewWindow("替身设置")
		s.settings = w
		addToggleMiniShortcut(w, s)
		w.SetOnClosed(func() {
			if s.captureCancel != nil {
				s.captureCancel()
			}
			if s.aboutCancel != nil {
				s.aboutCancel()
			}
			s.settings, s.settingsSide = nil, nil
			s.settingsMini, s.settingsBoth = nil, nil
			s.aiEnableChk, s.aiDeviceRadio, s.aiStatusLabel = nil, nil, nil
			s.settingsReplayChk = nil
			s.subSettingsChk = nil
			s.textStatusLabel = nil
			if s.intervalCancel != nil {
				s.intervalCancel()
				s.intervalCancel = nil
			}
			s.intervalLabel = nil
			s.settingsTabs = nil
			s.performanceView = nil // The recorder keeps running.
		})
		s.intervalCancel = s.startIntervalRefresh()
	}
	s.mu.Lock()
	name := strings.Join(s.cfg.UI.PlayerNames, "，")
	ninjaText := s.cfg.UI.NinjaQuery
	mode, remember, top := s.cfg.UI.PlayerSide, s.remember, s.topmost
	autoText, preMatchSide := s.cfg.UI.AutoTextRecognition, s.cfg.UI.PreMatchSideRecognition
	opacity, fontScale := s.cfg.UI.WindowOpacity, s.cfg.UI.FontScale
	overlayMode, showBoth, gpuAccel := s.cfg.UI.OverlayMode, s.cfg.UI.ShowBothSides, s.cfg.UI.GPUAcceleration
	aiEnabled, aiDevice := s.cfg.UI.AIEnabled, neural.NormalizeDeviceMode(s.cfg.UI.AIDevice)
	miniOpacity, miniAutoScale := s.cfg.UI.MiniOpacity, s.cfg.UI.MiniAutoScale
	appearanceError := s.appearanceError
	textStatus := s.textStatusText()
	s.mu.Unlock()

	wrapped := func(text string) *widget.Label {
		l := widget.NewLabel(text)
		l.Wrapping = fyne.TextWrapWord
		l.Importance = widget.LowImportance
		return l
	}

	// ---- 认边 ----
	sideSel := widget.NewRadioGroup([]string{"自动认边", "左边", "右边"}, nil)
	sideSel.Required, sideSel.Horizontal = true, true
	sideSel.SetSelected(sideLabel(mode))
	s.settingsSide = sideSel
	sideSel.OnChanged = func(label string) {
		showSettingsError(s.selectSideMode(sideMode(label)), w)
	}
	rememberChk := widget.NewCheck("记住认边方式（下次启动沿用）", nil)
	rememberChk.SetChecked(remember)
	rememberChk.OnChanged = func(checked bool) { showSettingsError(s.setRememberSide(checked), w) }
	preMatchSideCheck := widget.NewCheck("开局/换人画面自动认边", nil)
	preMatchSideCheck.SetChecked(preMatchSide)
	preMatchSideCheck.OnChanged = func(on bool) { showSettingsError(s.setPreMatchSideRecognition(on), w) }

	// ---- 名字与忍者（点保存生效） ----
	nameEntry := widget.NewEntry()
	nameEntry.SetPlaceHolder("自己的账号名，用来自动认边；多个用逗号分隔")
	nameEntry.SetText(name)
	ninjaEntry := widget.NewSelectEntry([]string{"", ninja.FifthMizukage, ninja.Hashirama, ninja.Madara, ninja.Obito, ninja.Naruto, ninja.HanzoEdo})
	ninjaEntry.SetPlaceHolder("留空自动；或选择完整忍者版本")
	ninjaEntry.SetText(ninjaText)
	textCheck := widget.NewCheck("战斗画面识别名字（内置本地 OCR）", nil)
	textCheck.SetChecked(autoText)
	textCheck.OnChanged = func(on bool) { showSettingsError(s.setTextRecognition(on), w) }
	s.textStatusLabel = wrapped(textStatus)
	gpuChk := widget.NewCheck("OCR 使用 GPU 加速（DirectML，重启生效）", nil)
	gpuChk.SetChecked(gpuAccel)
	gpuChk.OnChanged = func(on bool) {
		s.mu.Lock()
		s.cfg.UI.GPUAcceleration = on
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		showSettingsError(snapshot.Save(), w)
	}
	topChk := widget.NewCheck("窗口置顶", nil)
	topChk.SetChecked(top)
	save := widget.NewButtonWithIcon("保存名字与忍者", theme.DocumentSaveIcon(), func() {
		if err := s.applySettings(nameEntry.Text, ninjaEntry.Text, sideSel.Selected, rememberChk.Checked, topChk.Checked); err != nil {
			showSettingsError(err, w)
			return
		}
		w.Hide()
	})
	save.Importance = widget.HighImportance

	// ---- 浮窗显示（立即生效） ----
	miniSel := widget.NewRadioGroup([]string{"完整浮窗", "仅计时器"}, nil)
	miniSel.Horizontal, miniSel.Required = true, true
	if overlayMode == "mini" {
		miniSel.SetSelected("仅计时器")
	} else {
		miniSel.SetSelected("完整浮窗")
	}
	miniSel.OnChanged = func(label string) {
		if on := label == "仅计时器"; on != s.isMini() {
			showSettingsError(s.setMiniMode(on), w)
		}
	}
	s.settingsMini = miniSel
	bothChk := widget.NewCheck("左右两边都显示替身倒计时", nil)
	bothChk.SetChecked(showBoth)
	bothChk.OnChanged = func(on bool) { showSettingsError(s.setShowBothSides(on), w) }
	s.settingsBoth = bothChk
	// Topmost applies at once like the other display options.
	topChk.OnChanged = func(on bool) {
		s.mu.Lock()
		s.topmost, s.cfg.UI.AlwaysOnTop = on, on
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		err := snapshot.Save()
		s.applyFullTopmost()
		showSettingsError(err, w)
	}
	autoScaleChk := widget.NewCheck("仅计时器贴合文字", nil)
	autoScaleChk.SetChecked(miniAutoScale)
	autoScaleChk.OnChanged = func(on bool) {
		s.mu.Lock()
		s.cfg.UI.MiniAutoScale = on
		snapshot := s.settingsSnapshotLocked()
		s.mu.Unlock()
		err := snapshot.Save()
		s.applyMiniContentScale()
		showSettingsError(err, w)
	}

	// ---- 外观（拖动即预览，松手保存） ----
	opacityText := widget.NewLabel("")
	fontScaleText := widget.NewLabel("")
	miniOpacityText := widget.NewLabel("")
	appearanceNote := wrapped(appearanceError)
	opacitySlider := widget.NewSlider(minimumOverlayOpacity, maximumOverlayOpacity)
	opacitySlider.Step = 0.05
	opacitySlider.SetValue(opacity)
	fontScaleSlider := widget.NewSlider(minimumOverlayScale, maximumOverlayScale)
	fontScaleSlider.Step = 0.01
	fontScaleSlider.SetValue(fontScale)
	miniOpacitySlider := widget.NewSlider(minimumMiniOpacity, maximumMiniOpacity)
	miniOpacitySlider.Step = 0.05
	miniOpacitySlider.SetValue(miniOpacity)
	updateAppearanceLabels := func() {
		opacityText.SetText(fmt.Sprintf("完整浮窗不透明度：%.0f%%", opacitySlider.Value*100))
		fontScaleText.SetText(fmt.Sprintf("计时字号：%.0f%%", fontScaleSlider.Value*100))
		miniOpacityText.SetText(fmt.Sprintf("仅计时器不透明度：%.0f%%", miniOpacitySlider.Value*100))
	}
	previewAppearance := func() {
		if err := s.previewAppearance(opacitySlider.Value, fontScaleSlider.Value); err != nil {
			appearanceNote.SetText("未应用：" + err.Error())
			return
		}
		appearanceNote.SetText("")
	}
	opacitySlider.OnChanged = func(float64) { updateAppearanceLabels(); previewAppearance() }
	fontScaleSlider.OnChanged = func(float64) { updateAppearanceLabels(); previewAppearance() }
	commitAppearance := func(float64) {
		if err := s.previewAppearance(opacitySlider.Value, fontScaleSlider.Value); err != nil {
			dialog.ShowError(err, w)
			return
		}
		showSettingsError(s.saveAppearance(), w)
	}
	opacitySlider.OnChangeEnded = commitAppearance
	fontScaleSlider.OnChangeEnded = commitAppearance
	miniOpacitySlider.OnChanged = func(v float64) {
		updateAppearanceLabels()
		_ = s.setMiniOpacity(v, false)
	}
	miniOpacitySlider.OnChangeEnded = func(v float64) { showSettingsError(s.setMiniOpacity(v, true), w) }
	resetAppearance := widget.NewButton("恢复默认外观", func() {
		opacitySlider.SetValue(1)
		fontScaleSlider.SetValue(1)
		updateAppearanceLabels()
		previewAppearance()
		showSettingsError(s.saveAppearance(), w)
	})
	updateAppearanceLabels()

	// ---- AI 智能识别（默认开启，可实时切换设备或切回纯代码模式） ----
	aiStatusLbl := wrapped(s.aiStatusText())
	s.aiStatusLabel = aiStatusLbl
	aiDeviceSel := widget.NewRadioGroup(neural.DeviceModeLabels(), nil)
	aiDeviceSel.Required = true
	aiDeviceSel.SetSelected(neural.DeviceModeLabel(aiDevice))
	if !aiEnabled {
		aiDeviceSel.Disable()
	}
	s.aiDeviceRadio = aiDeviceSel
	aiDeviceSel.OnChanged = func(label string) {
		mode := neural.ParseDeviceModeLabel(label)
		showSettingsError(s.setAIDevice(mode), w)
	}
	aiEnableChk := widget.NewCheck("启用 AI 智能识别（默认开启，关闭用回纯代码模式）", nil)
	aiEnableChk.SetChecked(aiEnabled)
	s.aiEnableChk = aiEnableChk
	aiEnableChk.OnChanged = func(on bool) {
		if on {
			aiDeviceSel.Enable()
		} else {
			aiDeviceSel.Disable()
		}
		showSettingsError(s.setAIEnabled(on), w)
	}

	// ---- 独立副计时窗口（对面技能 / 秘卷 / 通灵） ----
	s.mu.Lock()
	subEnabled := s.cfg.UI.SubTimer.Enabled
	s.mu.Unlock()
	subEnableChk := widget.NewCheck("开启独立副计时窗口（一技能 / 二技能 / 秘卷 / 通灵）", nil)
	subEnableChk.SetChecked(subEnabled)
	s.subSettingsChk = subEnableChk
	subEnableChk.OnChanged = func(on bool) {
		showSettingsError(s.setSubTimerEnabled(on), w)
	}
	subConfigBtn := widget.NewButtonWithIcon("配置副计时快捷键、语音与冷却…", theme.SettingsIcon(), s.openSubTimerSettings)

	calibrationEntry := widget.NewButtonWithIcon("区域校准（豆/头像）", theme.MediaPhotoIcon(), s.openCalibration)
	diagnosticEntry := widget.NewButtonWithIcon("采集与延迟诊断 / 原帧录制", theme.MediaRecordIcon(), s.openDiagnostics)
	replayChk := widget.NewCheck("开启即时回放（最近 3 分钟，1fps JPEG）", nil)
	s.diagnosticMu.Lock()
	replayActive := s.diagnostic != nil && s.diagnosticReplay
	s.diagnosticMu.Unlock()
	replayChk.SetChecked(replayActive)
	s.settingsReplayChk = replayChk
	replayChk.OnChanged = func(on bool) {
		if on {
			if s.currentDiagnostics() != nil {
				s.diagnosticMu.Lock()
				alreadyReplay := s.diagnosticReplay
				s.diagnosticMu.Unlock()
				if !alreadyReplay {
					dialog.ShowInformation("即时回放", "当前诊断会话正在运行，请先在「采集与延迟诊断」停止后再开启即时回放。", w)
					s.syncSettingsReplay()
				}
				return
			}
			if err := s.startDiagnostics(false, true); err != nil {
				dialog.ShowError(err, w)
				s.syncSettingsReplay()
				return
			}
			s.refreshDiagnosticLabel()
		} else {
			if s.currentDiagnostics() != nil {
				s.stopDiagnostics()
				s.refreshDiagnosticLabel()
			}
		}
	}
	var exportReplayBtn *widget.Button
	exportReplayBtn = widget.NewButtonWithIcon("导出即时回放（ZIP）", theme.DocumentSaveIcon(), func() {
		s.diagnosticMu.Lock()
		r := s.diagnosticLast
		s.diagnosticMu.Unlock()
		if r == nil {
			dialog.ShowInformation("即时回放", "尚未录制即时回放。请先勾选上方「开启即时回放」，对局结束后取消勾选再导出。", w)
			return
		}
		if s.currentDiagnostics() != nil {
			s.stopDiagnostics()
			s.syncSettingsReplay()
			s.refreshDiagnosticLabel()
		}
		exportReplayBtn.Disable()
		s.exportReplayAsync(func() (string, error) { return r.ExportReplay("") }, func(path string, err error) {
			fyne.Do(func() {
				if s.stopped() || s.settings != w {
					return
				}
				exportReplayBtn.Enable()
				if err != nil {
					dialog.ShowInformation("即时回放", err.Error(), w)
					return
				}
				exportSaved(w, "即时回放", path)
			})
		})
	})
	general := scrollableTab(container.NewVBox(
		sectionCard("AI 智能识别（v0.4）", container.NewVBox(
			aiEnableChk,
			widget.NewLabel("推理设备（实时切换，无需重启）"),
			aiDeviceSel,
			aiStatusLbl,
			widget.NewButtonWithIcon("AI 模型独立更新 / 历史版本回滚", theme.DownloadIcon(), s.openAbout),
			wrapped("模拟器较吃 CPU 时，推荐选择“GPU + CPU 混合”或“纯独显推理（DirectML）”，将 AI 豆数与头像模型放到独立显卡执行；模型支持免重启独立热更新与历史回滚，取消勾选即可随时切回纯代码 RGB 识别模式。"))),
		sectionCard("独立副计时窗口（对面技能 / 秘卷 / 通灵）", container.NewVBox(
			subEnableChk,
			subConfigBtn,
			wrapped("独立悬浮窗显示对面一技能、二技能（按内置游戏技能表自动查 CD）、秘卷（内置满级冷却表）与通灵（固定 20 秒）；支持自定义全局快捷键（模拟器前台有效）与 Windows 本地离线中文语音输入，不挤占主替身浮窗。"))),
		sectionCard("我方所在边", container.NewVBox(sideSel, rememberChk,
			wrapped("点选即生效。选的是我方，浮窗计时的是另一边；自动尚未认出时显示“待认边”。"),
			preMatchSideCheck,
			wrapped("默认关闭。先在下方“我的名字”填写并保存我的账号名，开局和换人的 VS 底部仅按账号名精确匹配；不改手动选择的左/右边。此开关独立于战斗名字 OCR，战斗 OCR 关闭也可用。"))),
		sectionCard("名字与对面忍者", container.NewVBox(
			widget.NewLabel("我的名字"), nameEntry, textCheck, s.textStatusLabel, gpuChk,
			widget.NewLabel("指定对面忍者（留空自动识别）"), ninjaEntry,
			wrapped("照美冥［五代目水影］和半藏［秽土转生］同时显示 15 秒 / 10 秒。名字和忍者点下方按钮保存。"),
			save)),
		sectionCard("浮窗显示", container.NewVBox(miniSel, bothChk, topChk, autoScaleChk,
			wrapped("关闭“仅计时器贴合文字”后，可拖动右边缘调长度、下边缘调高度和字号。"),
			s.noticeToggle(w),
			wrapped("Ctrl+M 随时切换仅计时器；点击仅计时器展开设置、换边、两边计时和退出，拖动可移动。"))),
		sectionCard("外观", container.NewVBox(
			opacityText, opacitySlider, fontScaleText, fontScaleSlider, miniOpacityText, miniOpacitySlider,
			resetAppearance, appearanceNote)),
		sectionCard("倒计时提醒（可选）", s.warnControls(w)),
		sectionCard("截图间隔", s.intervalControls(w)),
		sectionCard("区域校准", container.NewVBox(
			wrapped("少见分辨率识别不准时，在对局/训练场画面上自己框出豆和头像"), calibrationEntry)),
		sectionCard("即时回放与诊断", container.NewVBox(
			replayChk,
			wrapped("即时回放以 1fps 保存原图与带识别标注的 JPEG（循环上限 64MiB，几乎不占 CPU）；如需录制高占用的无损 PNG 原帧或导出支持包，请点下方打开诊断窗口。"),
			container.NewGridWithColumns(2, exportReplayBtn, diagnosticEntry))),
	))
	bg := canvas.NewRectangle(panelBG)
	if s.aboutCancel != nil {
		s.aboutCancel()
	}
	if s.captureCancel != nil {
		s.captureCancel()
	}
	tabs := container.NewAppTabs(
		container.NewTabItemWithIcon("常规", theme.SettingsIcon(), general),
		container.NewTabItemWithIcon("模拟器", theme.ComputerIcon(), s.captureControls(w)),
		container.NewTabItemWithIcon("关于与更新", theme.InfoIcon(), s.aboutControls(w)),
		// Appended last: openAbout and the tests address the first three by index.
		container.NewTabItemWithIcon(performanceTabTitle, theme.ComputerIcon(), s.performanceControls(w)),
		container.NewTabItemWithIcon("使用教程", theme.HelpIcon(), s.buildMainTutorialTab()),
	)
	s.settingsTabs = tabs
	scanned := false
	tabs.OnSelected = func(tab *container.TabItem) {
		// Scan once per window: a rescan on every visit would re-highlight the
		// saved instance over the user's not-yet-applied choice.
		if tab.Text == "模拟器" && s.captureRefresh != nil && !scanned {
			scanned = true
			s.captureRefresh()
		}
		// Live numbers are skipped while the tab is hidden: catch up on show.
		if tab.Text == performanceTabTitle && s.performanceView != nil {
			s.refreshPerformanceView()
		}
	}
	tabs.SelectIndex(tab)
	w.SetContent(container.NewStack(bg, container.NewPadded(tabs)))
	w.Resize(fyne.NewSize(600, 660))
	w.Show()
	w.RequestFocus()
}

// syncSettingsControls mirrors changes made from the overlay, mini window or
// shortcuts into an open (or hidden) settings window.
func (s *session) syncSettingsControls() {
	s.syncSettingsSide()
	s.syncSettingsReplay()
	s.syncSubTimerSettingsCheck()
	s.mu.Lock()
	mini, both := s.miniMode, s.cfg.UI.ShowBothSides
	s.mu.Unlock()
	if s.settingsMini != nil {
		label := "完整浮窗"
		if mini {
			label = "仅计时器"
		}
		if s.settingsMini.Selected != label {
			onChanged := s.settingsMini.OnChanged
			s.settingsMini.OnChanged = nil
			s.settingsMini.SetSelected(label)
			s.settingsMini.OnChanged = onChanged
		}
	}
	if s.settingsBoth != nil && s.settingsBoth.Checked != both {
		onChanged := s.settingsBoth.OnChanged
		s.settingsBoth.OnChanged = nil
		s.settingsBoth.SetChecked(both)
		s.settingsBoth.OnChanged = onChanged
	}
}

func (s *session) applySettings(nameText, ninjaText, sideText string, remember, top bool) error {
	names := splitNames(nameText)
	s.mu.Lock()
	if !slices.Equal(names, s.cfg.UI.PlayerNames) {
		s.clearAutoIdentity()
		// Clear even if a manual selection was active before switching back to auto.
		if sideMode(sideText) == "auto" {
			s.side = ""
		}
	}
	s.cfg.UI.PlayerNames = names
	s.cfg.UI.NinjaQuery = strings.TrimSpace(ninjaText)
	s.remember, s.cfg.UI.RememberSide = remember, remember
	topChanged := s.topmost != top
	s.topmost, s.cfg.UI.AlwaysOnTop = top, top
	s.myName = ""
	if len(names) > 0 {
		s.myName = names[0]
	}
	s.setSideModeLocked(sideMode(sideText))
	identity.SetMineNames(names)
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	err := snapshot.Save()
	if topChanged {
		s.applyFullTopmost()
	}
	s.syncSettingsSide()
	s.refreshOverlay()
	s.syncSubTimerOpponent()
	return err
}

func (s *session) swapSide() {
	s.mu.Lock()
	next := "left"
	switch s.side {
	case "left":
		next = "right"
	case "right":
		next = "auto"
	}
	s.mu.Unlock()
	if next == "auto" {
		showSettingsError(s.selectSideMode(next), s.dialogWindow())
		return
	}
	s.lockSide(next)
}

func (s *session) lockSide(side string) {
	if !manualSide(side) {
		return
	}
	showSettingsError(s.selectSideMode(side), s.dialogWindow())
}

func (s *session) pick(side string) { s.lockSide(side) }

func (s *session) setTextRecognition(on bool) error {
	s.mu.Lock()
	s.cfg.UI.AutoTextRecognition = on
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	err := snapshot.Save()
	if s.textControl != nil {
		s.textControl(on)
	}
	s.refreshOverlay()
	return err
}

func (s *session) setPreMatchSideRecognition(on bool) error {
	s.mu.Lock()
	s.cfg.UI.PreMatchSideRecognition = on
	if !on && s.autoIdentityFromVS {
		s.clearAutoIdentity()
	}
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	// Apply before disk I/O; a slow or failed save must not delay the toggle.
	if s.preMatchSideControl != nil {
		s.preMatchSideControl(on)
	}
	return snapshot.Save()
}

func (s *session) setAIEnabled(on bool) error {
	s.mu.Lock()
	s.cfg.UI.AIEnabled = on
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	if s.aiSetEnabled != nil {
		s.aiSetEnabled(on)
	}
	s.refreshAIStatusLabel()
	return snapshot.Save()
}

func (s *session) setAIDevice(mode string) error {
	mode = neural.NormalizeDeviceMode(mode)
	s.mu.Lock()
	s.cfg.UI.AIDevice = mode
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	if s.aiSetDevice != nil {
		s.aiSetDevice(mode)
	}
	s.refreshAIStatusLabel()
	return snapshot.Save()
}

func (s *session) refreshAIStatusLabel() {
	if s.aiStatusLabel == nil {
		return
	}
	text := s.aiStatusText()
	if s.aiStatusLabel.Text != text {
		s.aiStatusLabel.SetText(text)
	}
}

func (s *session) aiStatusText() string {
	s.mu.Lock()
	enabled := s.cfg.UI.AIEnabled
	device := neural.NormalizeDeviceMode(s.cfg.UI.AIDevice)
	s.mu.Unlock()

	if !enabled {
		return "当前状态：纯代码 RGB 识别模式（AI 已关闭，可随时重新开启）"
	}
	if s.aiStatus == nil {
		return fmt.Sprintf("当前状态：AI 已开启 · 目标设备：%s", neural.DeviceModeLabel(device))
	}
	st := s.aiStatus()
	if !st.Enabled {
		return "当前状态：纯代码 RGB 识别模式（AI 已关闭，可随时重新开启）"
	}
	if !st.ModelsAvailable {
		msg := "当前状态：未找到本地 models/ 模型，已自动回退纯代码模式"
		if st.LastError != "" {
			msg += "（" + st.LastError + "）"
		}
		return msg
	}
	provDesc := "CPU"
	switch st.ActiveProvider {
	case "directml":
		provDesc = "纯独显 DirectML"
	case "hybrid":
		provDesc = "GPU + CPU 混合（DirectML）"
	case "cpu":
		provDesc = "纯 CPU"
	}
	var parts []string
	parts = append(parts, "当前状态：AI 运行中 · "+provDesc)
	if st.ModelVersion != "" {
		parts = append(parts, "模型："+formatActiveModelDesc(st.ModelVersion, st.ModelBuiltin))
	}
	if st.GPUName != "" && (st.ActiveProvider == "directml" || st.ActiveProvider == "hybrid") {
		parts = append(parts, "显卡："+st.GPUName)
	} else if !st.HasDirectML && (st.RequestedDevice == neural.DeviceGPU || st.RequestedDevice == neural.DeviceHybrid) {
		parts = append(parts, "未检测到 DirectML 加速库，已自动使用 CPU")
	}
	if st.M0LatencyMS > 0 || st.M1LatencyMS > 0 || st.M3LatencyMS > 0 {
		parts = append(parts, fmt.Sprintf("延迟：场景 %.1fms / 豆 %.1fms / 头像 %.1fms", st.M0LatencyMS, st.M1LatencyMS, st.M3LatencyMS))
	} else {
		parts = append(parts, "进入对局后自动加载推理")
	}
	if st.LastError != "" {
		parts = append(parts, "提示："+st.LastError)
	}
	return strings.Join(parts, " · ")
}

// Caller holds s.mu. Text recognition is an optional aid, never a replacement
// for unknown/obscured bean states or the manually selected opponent variant.
func (s *session) textStatusText() string {
	if !s.cfg.UI.AutoTextRecognition {
		return "战斗名字识别已关闭，使用模板和手动选择"
	}
	if s.textError != "" {
		return s.textError
	}
	switch s.textStatus {
	case "template":
		return "现有模板已识别，后台文字暂不需要补充"
	case "ready":
		return "已核对到文字；模板和手动选择优先"
	case "reading", "pending":
		return "后台核对文字中，采豆和倒计时不等待"
	case "unavailable":
		return "本地 OCR 暂不可用，特殊豆型模板和手动选择仍可用；请到诊断查看原因"
	default:
		return "等候清晰对局姓名；OCR 不上传截图"
	}
}

func (s *session) syncSettingsReplay() {
	if s.settingsReplayChk == nil {
		return
	}
	s.diagnosticMu.Lock()
	active := s.diagnostic != nil && s.diagnosticReplay
	s.diagnosticMu.Unlock()
	if s.settingsReplayChk.Checked != active {
		onChanged := s.settingsReplayChk.OnChanged
		s.settingsReplayChk.OnChanged = nil
		s.settingsReplayChk.SetChecked(active)
		s.settingsReplayChk.OnChanged = onChanged
	}
}

func (s *session) openAbout() {
	s.openSettings()
	if s.settingsTabs != nil {
		s.settingsTabs.SelectIndex(2)
	}
}
