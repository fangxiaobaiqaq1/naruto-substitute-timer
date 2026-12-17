package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

const (
	minimumPollIntervalMS = 16
	maximumPollIntervalMS = 1000
	defaultPollIntervalMS = 16
)

// parsePollInterval accepts a whole number of milliseconds, 16–1000.
func parsePollInterval(text string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || v < minimumPollIntervalMS || v > maximumPollIntervalMS {
		return 0, fmt.Errorf("请输入 %d–%d 之间的整数毫秒", minimumPollIntervalMS, maximumPollIntervalMS)
	}
	return v, nil
}

// setPollInterval changes ui.pollIntervalMs: the next capture of a fight waits
// at least this long after the previous one started (see poll).
func (s *session) setPollInterval(ms int) error {
	s.mu.Lock()
	s.cfg.UI.PollIntervalMS = ms
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	return snapshot.Save()
}

// measuredIntervalText reports the real spacing of delivered frames, which also
// includes capture and recognition time, so it can be longer than the setting.
func (s *session) measuredIntervalText() string {
	s.mu.Lock()
	interval, fighting, idle := s.cadence.Interval(), s.fighting, s.cfg.UI.IdlePollIntervalMS
	s.mu.Unlock()
	switch {
	case !fighting:
		return fmt.Sprintf("实际间隔：不在对局（对局外每 %d 毫秒看一次画面）", idle)
	case interval <= 0:
		return "实际间隔：等待截图"
	default:
		return fmt.Sprintf("实际间隔：约 %d 毫秒一帧（含截图和识别耗时）", interval.Round(time.Millisecond).Milliseconds())
	}
}

func (s *session) intervalControls(w fyne.Window) fyne.CanvasObject {
	s.mu.Lock()
	ms := s.cfg.UI.PollIntervalMS
	s.mu.Unlock()
	entry := widget.NewEntry()
	entry.SetText(strconv.Itoa(ms))
	invalid := widget.NewLabel("")
	invalid.Importance = widget.DangerImportance
	invalid.Hide()
	entry.OnChanged = func(text string) {
		v, err := parsePollInterval(text)
		if err != nil {
			invalid.SetText(err.Error())
			invalid.Show()
			return
		}
		invalid.Hide()
		showSettingsError(s.setPollInterval(v), w)
	}
	row := container.NewBorder(nil, nil, widget.NewLabel("对局中截图间隔"),
		widget.NewLabel(fmt.Sprintf("毫秒（默认 %d）", defaultPollIntervalMS)), entry)
	measured := widget.NewLabel(s.measuredIntervalText())
	measured.Wrapping = fyne.TextWrapWord
	measured.Importance = widget.LowImportance
	s.intervalLabel = measured
	// Fyne wraps at spaces: a line break may only fall after the short first sentence.
	note := widget.NewLabel(fmt.Sprintf("可填 %d–%d，立即生效；填 %d 就是尽快截图。", minimumPollIntervalMS, maximumPollIntervalMS, defaultPollIntervalMS))
	note.Wrapping = fyne.TextWrapWord
	note.Importance = widget.LowImportance
	why := widget.NewLabel("调大更省电脑资源，但替身那一下的画面更容易被跳过。实际间隔不会小于截图加识别的耗时，见上一行。")
	why.Wrapping = fyne.TextWrapWord
	why.Importance = widget.LowImportance
	return container.NewVBox(row, invalid, measured, note, why)
}

// startIntervalRefresh updates the measured interval once a second while the
// settings window is open; the returned function stops it.
func (s *session) startIntervalRefresh() context.CancelFunc {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				text := s.measuredIntervalText()
				aiText := s.aiStatusText()
				postUI(func() {
					if ctx.Err() == nil && s.intervalLabel != nil && s.intervalLabel.Text != text {
						s.intervalLabel.SetText(text)
					}
					if ctx.Err() == nil && s.aiStatusLabel != nil && s.aiStatusLabel.Text != aiText {
						s.aiStatusLabel.SetText(aiText)
					}
				})
			}
		}
	}()
	return cancel
}
