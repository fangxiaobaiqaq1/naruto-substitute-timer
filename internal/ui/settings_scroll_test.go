package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	fynetest "fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"narutotimer/internal/config"
	"narutotimer/internal/neural"
)

func findFirstScroll(root fyne.CanvasObject) *container.Scroll {
	if sc, ok := root.(*container.Scroll); ok {
		return sc
	}
	if c, ok := root.(*fyne.Container); ok {
		for _, child := range c.Objects {
			if found := findFirstScroll(child); found != nil {
				return found
			}
		}
	}
	return nil
}

func collectAllTexts(root fyne.CanvasObject, out *[]string) {
	if root == nil {
		return
	}
	switch obj := root.(type) {
	case *widget.Label:
		*out = append(*out, obj.Text)
	case *widget.Button:
		*out = append(*out, obj.Text)
	case *widget.Check:
		*out = append(*out, obj.Text)
	case *container.AppTabs:
		for _, item := range obj.Items {
			collectAllTexts(item.Content, out)
		}
	case *container.Scroll:
		collectAllTexts(obj.Content, out)
	case *fyne.Container:
		for _, child := range obj.Objects {
			collectAllTexts(child, out)
		}
	}
}

func TestSettingsScrollWheelAndScrollbarDrag(t *testing.T) {
	a := fynetest.NewApp()
	t.Cleanup(a.Quit)
	th := newChromaTheme()
	a.Settings().SetTheme(th)

	if got, want := th.Size(theme.SizeNameScrollBar), float32(14); got != want {
		t.Fatalf("SizeNameScrollBar = %v, want %v", got, want)
	}
	if got, want := th.Size(theme.SizeNameScrollBarSmall), float32(7); got != want {
		t.Fatalf("SizeNameScrollBarSmall = %v, want %v", got, want)
	}

	s := &session{
		cfg:     config.Default(),
		cfgPath: filepath.Join(t.TempDir(), "config.json"),
		done:    make(chan struct{}),
	}
	s.win = fynetest.NewTempWindow(t, s.overlayContent())
	s.openSettings()
	t.Cleanup(func() {
		if s.settings != nil {
			s.settings.Close()
		}
	})
	s.settings.Resize(fyne.NewSize(600, 660))
	_ = s.settings.Canvas().Capture()

	general := findFirstScroll(s.settingsTabs.Items[0].Content)
	if general == nil {
		t.Fatal("general tab missing vertical scroll container")
	}
	if general.Direction != container.ScrollVerticalOnly {
		t.Fatalf("general scroll direction = %v, want vertical", general.Direction)
	}
	view := general.Size()
	min := general.Content.MinSize()
	if min.Width > view.Width+1 {
		t.Fatalf("general tab overflows horizontally: content min width %.1f > scroll width %.1f", min.Width, view.Width)
	}
	if min.Height <= view.Height {
		t.Fatalf("general tab unexpectedly short: content height %.1f <= view height %.1f", min.Height, view.Height)
	}

	// 1. Mouse wheel scrolling down and back up.
	general.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, -180)})
	if general.Offset.Y <= 0 {
		t.Fatalf("wheel down did not scroll general tab: offset=%v", general.Offset)
	}
	midY := general.Offset.Y
	general.Scrolled(&fyne.ScrollEvent{Scrolled: fyne.NewDelta(0, 180)})
	if general.Offset.Y >= midY {
		t.Fatalf("wheel up did not scroll back: before=%.1f after=%.1f", midY, general.Offset.Y)
	}

	// 2. Scrollbar thumb hover expansion and drag-to-scroll.
	scrollObjs := fynetest.WidgetRenderer(general).Objects()
	var vertArea fyne.Widget
	for _, obj := range scrollObjs {
		w, ok := obj.(fyne.Widget)
		if !ok || !obj.Visible() {
			continue
		}
		if _, hover := obj.(desktop.Hoverable); hover {
			if _, tap := obj.(fyne.Tappable); tap {
				vertArea = w
				break
			}
		}
	}
	if vertArea == nil {
		t.Fatal("visible vertical scrollbar area not found")
	}
	if vertArea.Size().Width < 12 {
		t.Fatalf("scrollbar hit area too narrow: %.1fpx", vertArea.Size().Width)
	}
	vertArea.(desktop.Hoverable).MouseIn(&desktop.MouseEvent{})

	var thumb fyne.Draggable
	for _, child := range fynetest.WidgetRenderer(vertArea).Objects() {
		if d, ok := child.(fyne.Draggable); ok {
			thumb = d
			if child.Size().Width < 12 {
				t.Fatalf("hovered scrollbar thumb too narrow: %.1fpx", child.Size().Width)
			}
			break
		}
	}
	if thumb == nil {
		t.Fatal("draggable scrollbar thumb not found")
	}
	general.ScrollToTop()
	thumb.Dragged(&fyne.DragEvent{Dragged: fyne.NewDelta(0, 120)})
	thumb.DragEnd()
	if general.Offset.Y <= 100 {
		t.Fatalf("dragging scrollbar thumb did not scroll content: offset.Y=%.1f", general.Offset.Y)
	}
}

func TestSettingsAIControlsLiveSwitchAndNoDevShadowUI(t *testing.T) {
	a := fynetest.NewApp()
	t.Cleanup(a.Quit)
	a.Settings().SetTheme(newChromaTheme())

	var gotEnabled []bool
	var gotDevices []string
	curStatus := neural.EngineStatus{
		Enabled:         true,
		RequestedDevice: neural.DeviceHybrid,
		ActiveProvider:  "hybrid",
		GPUName:         "AMD Radeon RX 6750 GRE 10GB",
		HasDirectML:     true,
		ModelsAvailable: true,
		HasM0:           true,
		HasM1:           true,
		HasM3:           true,
		M0LatencyMS:     1.0,
		M1LatencyMS:     2.2,
		M3LatencyMS:     1.8,
	}

	s := &session{
		cfg:     config.Default(),
		cfgPath: filepath.Join(t.TempDir(), "config.json"),
		done:    make(chan struct{}),
		aiSetEnabled: func(on bool) {
			gotEnabled = append(gotEnabled, on)
			curStatus.Enabled = on
		},
		aiSetDevice: func(mode string) {
			gotDevices = append(gotDevices, mode)
			curStatus.RequestedDevice = mode
			switch mode {
			case neural.DeviceGPU:
				curStatus.ActiveProvider = "directml"
			case neural.DeviceCPU:
				curStatus.ActiveProvider = "cpu"
			default:
				curStatus.ActiveProvider = "hybrid"
			}
		},
		aiStatus: func() neural.EngineStatus { return curStatus },
	}
	s.win = fynetest.NewTempWindow(t, s.overlayContent())
	s.openSettings()
	t.Cleanup(func() {
		if s.settings != nil {
			s.settings.Close()
		}
		if s.diagnosticWindow != nil {
			s.diagnosticWindow.Close()
		}
	})

	// Ensure NO dev-only AI shadow comparison UI exists anywhere in Settings or Diagnostics.
	var texts []string
	collectAllTexts(s.settings.Content(), &texts)
	s.openDiagnostics()
	collectAllTexts(s.diagnosticWindow.Content(), &texts)
	for _, txt := range texts {
		if strings.Contains(txt, "影子对比") {
			t.Fatalf("dev-only shadow comparison UI leaked into public build: %q", txt)
		}
	}

	if s.aiEnableChk == nil || !s.aiEnableChk.Checked {
		t.Fatal("AI toggle should be checked by default")
	}
	if s.aiDeviceRadio == nil || s.aiDeviceRadio.Selected != neural.DeviceModeLabel(neural.DeviceHybrid) {
		t.Fatalf("unexpected default AI device selection: %v", s.aiDeviceRadio)
	}
	if !strings.Contains(s.aiStatusLabel.Text, "AMD Radeon RX 6750 GRE 10GB") {
		t.Fatalf("AI status label missing GPU name: %q", s.aiStatusLabel.Text)
	}

	// Switch to pure GPU mode.
	s.aiDeviceRadio.SetSelected(neural.DeviceModeLabel(neural.DeviceGPU))
	if len(gotDevices) != 1 || gotDevices[0] != neural.DeviceGPU {
		t.Fatalf("expected live SetAIDevice(gpu), got %v", gotDevices)
	}
	persisted, err := config.Load(s.cfgPath)
	if err != nil || persisted.UI.AIDevice != neural.DeviceGPU {
		t.Fatalf("persisted aiDevice=%q err=%v", persisted.UI.AIDevice, err)
	}

	// Switch back to pure-code mode.
	s.aiEnableChk.SetChecked(false)
	if len(gotEnabled) != 1 || gotEnabled[0] != false {
		t.Fatalf("expected live SetAIEnabled(false), got %v", gotEnabled)
	}
	if !s.aiDeviceRadio.Disabled() {
		t.Fatal("device radio should disable when AI is turned off")
	}
	if !strings.Contains(s.aiStatusLabel.Text, "纯代码") {
		t.Fatalf("status label should show pure-code mode when disabled: %q", s.aiStatusLabel.Text)
	}
	persisted, err = config.Load(s.cfgPath)
	if err != nil || persisted.UI.AIEnabled {
		t.Fatalf("persisted aiEnabled=%v err=%v", persisted.UI.AIEnabled, err)
	}

	// Re-enable AI mode.
	s.aiEnableChk.SetChecked(true)
	if s.aiDeviceRadio.Disabled() {
		t.Fatal("device radio should re-enable when AI is turned back on")
	}
	if len(gotEnabled) != 2 || gotEnabled[1] != true {
		t.Fatalf("expected live SetAIEnabled(true), got %v", gotEnabled)
	}
}
