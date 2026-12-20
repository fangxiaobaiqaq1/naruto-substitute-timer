package ui

import (
	"context"
	"fmt"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"image/color"
	"narutotimer/internal/buildinfo"
	"narutotimer/internal/support"
	"narutotimer/internal/updates"
	"net/url"
	"strings"
	"time"
)

func openProjectURL(raw string, w fyne.Window) {
	u, err := url.Parse(raw)
	if err == nil && (u.Scheme != "https" || u.Host != "github.com") {
		err = fmt.Errorf("无效项目链接")
	}
	if err == nil {
		err = fyne.CurrentApp().OpenURL(u)
	}
	if err != nil {
		dialog.ShowError(err, w)
	}
}
func sectionCard(title string, body fyne.CanvasObject) fyne.CanvasObject {
	// Accent colour, not bold: Fyne's CJK fallback font has no bold face.
	text := canvas.NewText(title, clockLive)
	text.TextSize = 15
	text.TextStyle.Bold = true
	heading := container.NewPadded(text)
	bg := canvas.NewRectangle(color.NRGBA{R: 16, G: 36, B: 48, A: 255})
	bg.CornerRadius = 12
	bg.StrokeColor = panelBorder
	bg.StrokeWidth = 1
	return container.NewStack(bg, container.NewPadded(container.NewVBox(heading, body)))
}
func changelogText(body string) *widget.RichText {
	// Render release notes as text, never load remote images or run embedded HTML.
	var segments []widget.RichTextSegment
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		style := widget.RichTextStyle{Inline: false}
		if strings.HasPrefix(line, "#") {
			line = strings.TrimLeft(line, "# ")
			style.TextStyle.Bold = true
		}
		if strings.HasPrefix(line, "- ") {
			line = "• " + strings.TrimPrefix(line, "- ")
		}
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "`", "")
		segments = append(segments, &widget.TextSegment{Text: line, Style: style})
	}
	if len(segments) == 0 {
		segments = append(segments, &widget.TextSegment{Text: "此版本尚未填写更新说明。"})
	}
	r := widget.NewRichText(segments...)
	r.Wrapping = fyne.TextWrapWord
	return r
}
func (s *session) aboutControls(w fyne.Window) fyne.CanvasObject {
	ctx, cancel := context.WithCancel(context.Background())
	s.aboutCancel = cancel
	updatesService := s.updateFeeds()
	s.mu.Lock()
	source := updates.Source(s.cfg.UI.UpdateSource)
	autoUpdates := s.cfg.UI.AutoCheckUpdates
	s.mu.Unlock()
	client := updates.NewClientForSource(source)
	autoUpdateCheck := widget.NewCheck("自动检查软件更新（只提醒，不自动下载或重启）", nil)
	autoUpdateCheck.SetChecked(autoUpdates)
	autoUpdateCheck.OnChanged = func(on bool) { showSettingsError(s.setAutoCheckUpdates(on), w) }
	sourceSelect := widget.NewRadioGroup([]string{updates.Gitee.Label(), updates.GitHub.Label()}, nil)
	sourceSelect.Horizontal, sourceSelect.Required = true, true
	if source == updates.GitHub {
		sourceSelect.SetSelected(updates.GitHub.Label())
	} else {
		sourceSelect.SetSelected(updates.Gitee.Label())
	}
	sourceSelect.OnChanged = func(label string) {
		next := updates.Gitee
		if label == updates.GitHub.Label() {
			next = updates.GitHub
		}
		if next == source {
			return
		}
		if err := s.setUpdateSource(next); err != nil {
			showSettingsError(err, w)
			return
		}
		// Rebuild so checks/downloads use the new client and its own cached feed.
		s.rebuildSettings()
	}
	title := canvas.NewText("替身计时器", clockIdle)
	title.TextSize = 28
	title.TextStyle.Bold = true
	subtitle := widget.NewLabel("纯视觉识别 · 本地 AI / OCR · Windows x64")
	version := widget.NewLabelWithStyle(buildinfo.Version, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	status := widget.NewLabel("点击检查更新，从 " + source.Label() + " 获取最新正式版。")
	status.Wrapping = fyne.TextWrapWord
	progress := widget.NewProgressBar()
	progress.Hide()
	detail := widget.NewLabel("")
	detail.Wrapping = fyne.TextWrapWord
	date := widget.NewLabel("版本记录来自 " + source.Label() + " Releases，按发布时间排列。")
	notes := container.NewStack(changelogText("选择版本查看更新内容。"))
	var feed updates.Feed
	var downloaded string
	var downloadCancel context.CancelFunc
	cancelButton := widget.NewButton("取消下载", func() {
		if downloadCancel != nil {
			downloadCancel()
		}
	})
	cancelButton.Hide()
	var selected updates.Release
	picker := widget.NewSelect(nil, nil)
	picker.PlaceHolder = "检查更新后选择版本"
	var refreshHistory func()
	refreshHistory = func() {
		labels := make([]string, len(feed.Releases))
		for i, r := range feed.Releases {
			labels[i] = r.Tag + "  ·  " + r.Published.Local().Format("2006-01-02")
		}
		picker.Options = labels
		picker.Refresh()
		if len(labels) > 0 {
			picker.SetSelected(labels[0])
		}
	}
	picker.OnChanged = func(label string) {
		for i, item := range picker.Options {
			if item == label && i < len(feed.Releases) {
				r := feed.Releases[i]
				date.SetText("发布于 " + r.Published.Local().Format("2006-01-02 15:04") + "  ·  " + r.Name)
				notes.Objects = []fyne.CanvasObject{changelogText(r.Body)}
				notes.Refresh()
				break
			}
		}
	}
	action := widget.NewButtonWithIcon("下载更新", theme.DownloadIcon(), nil)
	action.Importance = widget.HighImportance
	action.Disable()
	check := widget.NewButtonWithIcon("检查更新", theme.ViewRefreshIcon(), nil)
	applyFeed := func(f updates.Feed, cached bool) {
		feed = f
		refreshHistory()
		cmp, err := updates.Compare(f.Latest.Tag, buildinfo.Version)
		prefix := ""
		if cached {
			prefix = "缓存信息 · "
			action.Disable()
		}
		if err != nil {
			status.SetText("当前为开发构建，可查看发布记录。")
			return
		}
		if cmp > 0 {
			status.SetText(prefix + "发现新版本 " + f.Latest.Tag)
			if _, err := f.Latest.Executable(); err == nil && !cached {
				action.Enable()
			} else if err != nil {
				detail.SetText(err.Error())
			}
		}
		if cmp == 0 {
			status.SetText(prefix + "你正在使用最新正式版 " + buildinfo.Version)
			action.Disable()
		}
		if cmp < 0 {
			status.SetText(prefix + "当前版本比 " + source.Label() + " 已发布版本更新。")
			action.Disable()
		}
		if !f.Checked.IsZero() {
			detail.SetText("上次检查：" + f.Checked.Local().Format("2006-01-02 15:04"))
		}
	}
	s.mu.Lock()
	automaticFeed := s.updateFeed
	s.mu.Unlock()
	if automaticFeed.Latest.Tag != "" && automaticFeed.Latest.UpdateSource() == source {
		applyFeed(automaticFeed, false)
	} else if f, err := updates.CachedFeedForSource(source); err == nil {
		applyFeed(f, true)
	}
	check.OnTapped = func() {
		check.Disable()
		action.Disable()
		status.SetText("正在连接 " + source.Label() + "…")
		detail.SetText("")
		go func() {
			request, c := context.WithTimeout(ctx, 25*time.Second)
			defer c()
			f, err := updatesService.Check(request)
			fyne.Do(func() {
				if ctx.Err() != nil {
					return
				}
				check.Enable()
				if err != nil {
					status.SetText("检查失败，已有更新记录仍可查看。")
					detail.SetText(err.Error())
					return
				}
				downloaded = ""
				action.SetText("下载更新")
				progress.Hide()
				applyFeed(f, false)
			})
		}()
	}
	action.OnTapped = func() {
		if downloaded != "" {
			action.Disable()
			check.Disable()
			status.SetText("正在准备重启…")
			go func() {
				err := updates.PrepareRestart(downloaded, selected)
				fyne.Do(func() {
					if ctx.Err() != nil {
						return
					}
					if err != nil {
						status.SetText("更新未安装，当前版本保持不变。")
						detail.SetText(err.Error())
						action.Enable()
						check.Enable()
						return
					}
					// Stop while the windowing backend is still alive; the deferred
					// stop in Run would otherwise touch a window after shutdown.
					s.stop()
					fyne.CurrentApp().Quit()
				})
			}()
			return
		}
		selected = feed.Latest
		downloadCtx, cancelDownload := context.WithCancel(ctx)
		downloadCancel = cancelDownload
		cancelButton.Show()
		action.Disable()
		check.Disable()
		progress.SetValue(0)
		progress.Show()
		status.SetText("正在下载 " + selected.Tag + "…")
		go func() {
			defer cancelDownload()
			file, err := client.Download(downloadCtx, selected, func(done, total int64) {
				fyne.Do(func() {
					if ctx.Err() == nil {
						progress.SetValue(float64(done) / float64(total))
						detail.SetText(fmt.Sprintf("%.1f / %.1f MB", float64(done)/(1<<20), float64(total)/(1<<20)))
					}
				})
			})
			fyne.Do(func() {
				if ctx.Err() != nil {
					return
				}
				check.Enable()
				action.Enable()
				if err != nil {
					cancelButton.Hide()
					status.SetText("下载未完成，当前版本保持不变。")
					detail.SetText(err.Error())
					return
				}
				cancelButton.Hide()
				downloaded = file
				action.SetText("重启并更新")
				status.SetText("下载完成，文件校验通过。")
				detail.SetText("点击重启安装新版本。设置和日志会保留；对局中建议稍后更新。")
			})
		}()
	}
	links := container.NewHBox(widget.NewButton("GitHub 仓库", func() { openProjectURL(updates.RepositoryURL, w) }), widget.NewButton("发布与下载", func() { openProjectURL(updates.RepositoryURL+"/releases", w) }))
	copyQQ := widget.NewButton("复制群号", func() {
		fyne.CurrentApp().Clipboard().SetContent(support.BugReportQQGroup)
		dialog.ShowInformation("BUG 反馈", "已复制 QQ 群号："+support.BugReportQQGroup, w)
	})
	openDiagnostics := widget.NewButton("打开支持诊断", s.openDiagnostics)
	feedbackHint := widget.NewLabel("遇到 MuMu SDK、截图或多开实例问题时，请导出支持诊断包后在群内反馈。")
	feedbackHint.Wrapping = fyne.TextWrapWord
	feedback := sectionCard("BUG 反馈", container.NewVBox(
		widget.NewLabel("QQ 群："+support.BugReportQQGroup),
		feedbackHint,
		container.NewHBox(copyQQ, openDiagnostics),
	))
	updateCard := sectionCard("软件更新", container.NewVBox(status, detail, progress, container.NewHBox(check, action, cancelButton),
		widget.NewSeparator(), autoUpdateCheck, widget.NewLabel("更新源（软件与独立模型共用）"), sourceSelect))
	modelCard := s.modelUpdateControls(ctx, w, source)
	history := sectionCard("软件更新日志", container.NewVBox(picker, date, notes))
	licenseNote := widget.NewLabel("原创代码与自研 AI 模型权重采用 MITNC-1.0（MIT + NO CLAUDE）许可；第三方组件保留各自许可。")
	licenseNote.Wrapping = fyne.TextWrapWord
	return scrollableTab(container.NewVBox(container.NewPadded(container.NewVBox(title, subtitle, version)), feedback, updateCard, modelCard, history, sectionCard("关于项目", container.NewVBox(licenseNote, links))))
}
