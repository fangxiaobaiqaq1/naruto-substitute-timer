package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"narutotimer/internal/buildinfo"
	"narutotimer/internal/neural"
	"narutotimer/internal/updates"
)

type modelPickerItem struct {
	Label      string
	Version    string
	IsBuiltin  bool
	Installed  bool
	Remote     *updates.ModelRelease
	NotesBody  string
	HeaderInfo string
}

func formatActiveModelDesc(ver string, isBuiltin bool) string {
	if ver == "" {
		ver = neural.BuiltinModelVersion
		isBuiltin = true
	}
	if isBuiltin {
		return ver + "（内置基线）"
	}
	return ver + "（独立更新）"
}

func (s *session) reloadAIModels() neural.EngineStatus {
	var st neural.EngineStatus
	if s.aiReloadModels != nil {
		st = s.aiReloadModels()
	} else if s.aiStatus != nil {
		st = s.aiStatus()
	}
	s.refreshAIStatusLabel()
	return st
}

// modelUpdateControls renders the independent AI model update, hot-reload, and
// historical version rollback card inside 「关于与更新」.
func (s *session) modelUpdateControls(ctx context.Context, w fyne.Window, source updates.Source) fyne.CanvasObject {
	client := updates.NewModelClientForSource(source)

	activeVer, activeBuiltin := neural.ActiveModelVersion()
	currentLbl := widget.NewLabelWithStyle("当前模型："+formatActiveModelDesc(activeVer, activeBuiltin), fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	statusLbl := widget.NewLabel("模型独立于软件版本更新，支持免重启热切换及保留/回滚任意历史模型版本。")
	statusLbl.Wrapping = fyne.TextWrapWord
	detailLbl := widget.NewLabel("")
	detailLbl.Wrapping = fyne.TextWrapWord

	progress := widget.NewProgressBar()
	progress.Hide()

	var downloadCancel context.CancelFunc
	cancelBtn := widget.NewButton("取消下载", func() {
		if downloadCancel != nil {
			downloadCancel()
		}
	})
	cancelBtn.Hide()

	var feed updates.ModelFeed
	var items []modelPickerItem
	var currentItem *modelPickerItem

	dateLbl := widget.NewLabel("历史模型记录来自 " + source.Label() + " 独立模型仓库与本地缓存。")
	dateLbl.Wrapping = fyne.TextWrapWord
	notesBox := container.NewStack(changelogText("点击「检查模型更新」拉取最新与历史模型版本，或直接切换本地已保留的历史版本。"))

	picker := widget.NewSelect(nil, nil)
	picker.PlaceHolder = "选择模型版本（含全部历史版本）"

	checkBtn := widget.NewButtonWithIcon("检查模型更新", theme.ViewRefreshIcon(), nil)
	applyBtn := widget.NewButtonWithIcon("下载并热更新", theme.DownloadIcon(), nil)
	applyBtn.Importance = widget.HighImportance
	applyBtn.Disable()
	restoreBtn := widget.NewButton("恢复内置模型", nil)
	repoBtn := widget.NewButton("模型发布页", func() {
		openProjectURL(updates.ModelRepositoryURL+"/releases", w)
	})

	updateButtonsForSelection := func() {
		curVer, curBuiltin := neural.ActiveModelVersion()
		currentLbl.SetText("当前模型：" + formatActiveModelDesc(curVer, curBuiltin))
		if curBuiltin {
			restoreBtn.Disable()
		} else {
			restoreBtn.Enable()
		}
		if currentItem == nil {
			applyBtn.Disable()
			return
		}
		it := *currentItem
		if it.IsBuiltin {
			applyBtn.SetText("切换到内置模型")
			if curBuiltin {
				applyBtn.Disable()
			} else {
				applyBtn.Enable()
			}
			return
		}
		if !curBuiltin && curVer == it.Version {
			applyBtn.SetText("当前已生效")
			applyBtn.Disable()
			return
		}
		if it.Installed {
			applyBtn.SetText("切换到此历史版本（免下载）")
			applyBtn.Enable()
			return
		}
		if it.Remote != nil {
			if it.Remote.Resolved && !it.Remote.Compatible {
				applyBtn.SetText("不兼容当前软件版本")
				applyBtn.Disable()
				return
			}
			applyBtn.SetText("下载并热更新 " + it.Version)
			applyBtn.Enable()
			return
		}
		applyBtn.Disable()
	}

	rebuildPicker := func(preferVersion string) {
		curVer, curBuiltin := neural.ActiveModelVersion()
		installedList := neural.InstalledModelVersions()
		installedMap := make(map[string]neural.InstalledModelVersion, len(installedList))
		for _, iv := range installedList {
			installedMap[iv.Version] = iv
		}

		seen := make(map[string]bool)
		items = items[:0]

		for idx := range feed.Releases {
			r := feed.Releases[idx]
			rCopy := r
			_, isInst := installedMap[r.Tag]
			var badges []string
			if idx == 0 {
				badges = append(badges, "最新")
			}
			if !curBuiltin && curVer == r.Tag {
				badges = append(badges, "当前")
			} else if isInst {
				badges = append(badges, "已保留")
			}
			if r.Resolved && !r.Compatible {
				badges = append(badges, "需升级软件")
			}
			label := r.Tag + "  ·  " + r.Published.Local().Format("2006-01-02")
			if len(badges) > 0 {
				label += "  [" + strings.Join(badges, "/") + "]"
			}
			header := "发布于 " + r.Published.Local().Format("2006-01-02 15:04")
			if r.Name != "" {
				header += "  ·  " + r.Name
			}
			if r.Resolved && r.Manifest.MinAppVersion != "" {
				header += "  ·  兼容软件 ≥ v" + strings.TrimPrefix(r.Manifest.MinAppVersion, "v")
			}
			if r.Resolved && !r.Compatible && r.IncompatReason != "" {
				header += "  ·  " + r.IncompatReason
			}
			items = append(items, modelPickerItem{
				Label:      label,
				Version:    r.Tag,
				Installed:  isInst,
				Remote:     &rCopy,
				NotesBody:  r.Body,
				HeaderInfo: header,
			})
			seen[r.Tag] = true
		}

		// Preserve any locally downloaded historical versions even when offline or pruned remotely.
		for _, iv := range installedList {
			if seen[iv.Version] {
				continue
			}
			tag := iv.Version
			badge := "本地历史"
			if !curBuiltin && curVer == tag {
				badge = "当前/本地历史"
			}
			body := iv.Manifest.Summary
			if body == "" {
				body = "已保存在本地的历史模型版本，可离线秒切。"
			}
			items = append(items, modelPickerItem{
				Label:      tag + "  [" + badge + "]",
				Version:    tag,
				Installed:  true,
				NotesBody:  body,
				HeaderInfo: "本地保留历史版本 · " + iv.InstalledAt.Local().Format("2006-01-02 15:04"),
			})
			seen[tag] = true
		}

		builtinLabel := neural.BuiltinModelVersion + "  [内置基线"
		if curBuiltin {
			builtinLabel += "/当前"
		}
		builtinLabel += "]"
		items = append(items, modelPickerItem{
			Label:      builtinLabel,
			Version:    neural.BuiltinModelLabel,
			IsBuiltin:  true,
			Installed:  true,
			NotesBody:  "随软件本体封装的基线端侧 AI 模型（M0 + M1 + M3 + 242 忍者图库），永久保留且离线可用。",
			HeaderInfo: "内置基线模型 · " + neural.BuiltinModelVersion,
		})

		options := make([]string, len(items))
		selectIdx := 0
		for i, it := range items {
			options[i] = it.Label
			if preferVersion != "" && it.Version == preferVersion {
				selectIdx = i
			}
		}
		picker.Options = options
		picker.Refresh()
		if len(options) > 0 {
			picker.SetSelected(options[selectIdx])
		}
	}

	picker.OnChanged = func(label string) {
		currentItem = nil
		for i := range items {
			if items[i].Label == label {
				currentItem = &items[i]
				dateLbl.SetText(items[i].HeaderInfo)
				notesBox.Objects = []fyne.CanvasObject{changelogText(items[i].NotesBody)}
				notesBox.Refresh()
				break
			}
		}
		updateButtonsForSelection()
	}

	applyFeed := func(f updates.ModelFeed, cached bool) {
		feed = f
		curVer, curBuiltin := neural.ActiveModelVersion()
		prefix := ""
		if cached {
			prefix = "缓存信息 · "
		}
		cmp, err := neural.CompareModelVersion(f.Latest.Tag, curVer)
		if err == nil && cmp > 0 {
			if f.Latest.Resolved && !f.Latest.Compatible {
				statusLbl.SetText(prefix + "发现新模型 " + f.Latest.Tag + "（需先更新软件）")
			} else {
				statusLbl.SetText(prefix + "发现新模型 " + f.Latest.Tag + "（可免重启直接热更新）")
			}
		} else {
			statusLbl.SetText(prefix + "当前模型已是最新（" + formatActiveModelDesc(curVer, curBuiltin) + "），共 " + fmt.Sprintf("%d", len(f.Releases)) + " 个历史版本可选。")
		}
		if !f.Checked.IsZero() {
			detailLbl.SetText(fmt.Sprintf("上次检查：%s · 本地已保留 %d 个历史模型版本",
				f.Checked.Local().Format("2006-01-02 15:04"), len(neural.InstalledModelVersions())))
		}
		rebuildPicker(f.Latest.Tag)
	}

	if cached, err := updates.CachedModelFeedForSource(source); err == nil {
		applyFeed(cached, true)
	} else {
		rebuildPicker("")
		updateButtonsForSelection()
	}

	checkBtn.OnTapped = func() {
		checkBtn.Disable()
		applyBtn.Disable()
		statusLbl.SetText("正在从 " + source.Label() + " 检查独立模型版本…")
		detailLbl.SetText("")
		go func() {
			reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			f, err := client.Check(reqCtx, buildinfo.Version)
			if err == nil {
				_ = updates.SaveModelFeedForSource(source, f)
			}
			fyne.Do(func() {
				if ctx.Err() != nil {
					return
				}
				checkBtn.Enable()
				if err != nil {
					statusLbl.SetText("模型检查失败，本地已保留的历史版本仍可离线切换。")
					detailLbl.SetText(err.Error())
					updateButtonsForSelection()
					return
				}
				applyFeed(f, false)
			})
		}()
	}

	switchLocal := func(targetVersion string, displayName string) {
		checkBtn.Disable()
		applyBtn.Disable()
		restoreBtn.Disable()
		statusLbl.SetText("正在热切换模型至 " + displayName + "…")
		go func() {
			err := neural.ActivateModelVersion(targetVersion)
			var st neural.EngineStatus
			if err == nil {
				st = s.reloadAIModels()
			}
			fyne.Do(func() {
				if ctx.Err() != nil {
					return
				}
				checkBtn.Enable()
				if err != nil {
					statusLbl.SetText("模型切换失败，当前模型保持不变。")
					detailLbl.SetText(err.Error())
					rebuildPicker(targetVersion)
					return
				}
				ver, isB := neural.ActiveModelVersion()
				statusLbl.SetText("已免重启热切换至模型 " + formatActiveModelDesc(ver, isB))
				if st.LastError != "" {
					detailLbl.SetText(st.LastError)
				} else {
					detailLbl.SetText("新模型已立即生效，历史模型版本均完整保留在本地。")
				}
				rebuildPicker(targetVersion)
			})
		}()
	}

	restoreBtn.OnTapped = func() {
		switchLocal(neural.BuiltinModelLabel, "内置基线 "+neural.BuiltinModelVersion)
	}

	applyBtn.OnTapped = func() {
		if currentItem == nil {
			return
		}
		it := *currentItem
		if it.IsBuiltin {
			switchLocal(neural.BuiltinModelLabel, "内置基线 "+neural.BuiltinModelVersion)
			return
		}
		if it.Installed {
			switchLocal(it.Version, it.Version)
			return
		}
		if it.Remote == nil {
			return
		}
		targetRel := *it.Remote
		dlCtx, cancelDl := context.WithCancel(ctx)
		downloadCancel = cancelDl
		cancelBtn.Show()
		checkBtn.Disable()
		applyBtn.Disable()
		restoreBtn.Disable()
		progress.SetValue(0)
		progress.Show()
		statusLbl.SetText("正在下载并校验模型 " + targetRel.Tag + "…")
		detailLbl.SetText("")
		go func() {
			defer cancelDl()
			raw, _, err := client.DownloadDesktopArchive(dlCtx, targetRel, buildinfo.Version, func(done, total int64) {
				fyne.Do(func() {
					if ctx.Err() == nil && total > 0 {
						progress.SetValue(float64(done) / float64(total))
						detailLbl.SetText(fmt.Sprintf("%.1f / %.1f MB", float64(done)/(1<<20), float64(total)/(1<<20)))
					}
				})
			})
			if err == nil {
				_, err = neural.InstallModelArchive(targetRel.Tag, raw)
			}
			if err == nil {
				err = neural.ActivateModelVersion(targetRel.Tag)
			}
			var st neural.EngineStatus
			if err == nil {
				st = s.reloadAIModels()
			}
			fyne.Do(func() {
				if ctx.Err() != nil {
					return
				}
				cancelBtn.Hide()
				progress.Hide()
				checkBtn.Enable()
				if err != nil {
					statusLbl.SetText("模型更新未完成，当前模型保持不变。")
					detailLbl.SetText(err.Error())
					rebuildPicker(targetRel.Tag)
					return
				}
				ver, isB := neural.ActiveModelVersion()
				statusLbl.SetText("模型 " + formatActiveModelDesc(ver, isB) + " 已校验并热更新生效！")
				if st.LastError != "" {
					detailLbl.SetText(st.LastError)
				} else {
					detailLbl.SetText(fmt.Sprintf("无需重启软件；本地已保留 %d 个历史模型版本，可随时在下方切换回滚。", len(neural.InstalledModelVersions())))
				}
				rebuildPicker(targetRel.Tag)
			})
		}()
	}

	return sectionCard("AI 模型独立更新与历史版本", container.NewVBox(
		currentLbl,
		statusLbl,
		detailLbl,
		progress,
		container.NewHBox(checkBtn, applyBtn, cancelBtn),
		container.NewHBox(restoreBtn, repoBtn),
		widget.NewSeparator(),
		widget.NewLabel("历史模型版本列表（支持查看变更与一键回滚）"),
		picker,
		dateLbl,
		notesBox,
	))
}
