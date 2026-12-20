// Package ui 悬浮窗只显示左右替身读秒，设置单独开。
package ui

import (
	"context"
	"fmt"
	"image/color"
	"math"
	"narutotimer/internal/buildinfo"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	timerapp "narutotimer/internal/app"
	"narutotimer/internal/catalog"
	"narutotimer/internal/config"
	"narutotimer/internal/diagnostics"
	"narutotimer/internal/frame"
	"narutotimer/internal/identity"
	"narutotimer/internal/neural"
	"narutotimer/internal/ninja"
	"narutotimer/internal/sound"
	"narutotimer/internal/updates"
)

var overlayTitle = "替身 · " + buildinfo.Version

// postUI and refreshUI are the overlay's per-frame Fyne calls. They are package
// seams so tests can count posted closures and widget refreshes.
var (
	postUI    = fyne.Do
	refreshUI = func(o fyne.CanvasObject) { o.Refresh() }
)

type session struct {
	captureCancel        context.CancelFunc
	captureRefresh       func()
	sourceRevision       uint64
	captureControl       func(config.MuMuCaptureConfig) uint64
	captureConfigControl func(config.CaptureConfig) uint64
	captureState         func() frame.CaptureState
	captureSource        string
	executablePath       string
	supportRoot          string
	initialAbout         bool
	settingsTabs         *container.AppTabs
	aboutCancel          context.CancelFunc
	updateCancel         context.CancelFunc
	updateService        *updates.FeedService
	updateFeed           updates.Feed
	updateNotice         string
	diagnosticsState
	performanceState
	subTimerState
	aiSetEnabled          func(bool)
	aiSetDevice           func(string)
	aiStatus              func() neural.EngineStatus
	aiReloadModels        func() neural.EngineStatus
	aiEnableChk           *widget.Check
	aiDeviceRadio         *widget.RadioGroup
	aiStatusLabel         *widget.Label
	done                  chan struct{}
	stopOnce              sync.Once
	textControl           func(bool)
	preMatchSideControl   func(bool)
	textStatus, textError string
	textStatusLabel       *widget.Label
	intervalLabel         *widget.Label      // settings window: measured capture interval
	intervalCancel        context.CancelFunc // stops its once-a-second refresh
	cfg                   config.Config
	cfgPath               string
	cfgWriter             config.Writer // Orders settings saves made outside s.mu.
	provider              frame.Provider

	// Region calibration (calibrate.go). The feed copies frames only while
	// calibrationWin is open; calibrationWin is UI goroutine only.
	calibrationApply func(*config.RegionCalibration)
	calibrationFeed  calibrationFeed
	calibrationWin   *calibrationWindow

	mu                  sync.Mutex
	beads               []frame.Bead
	status              string
	fighting            bool
	fightHits           int
	leaveHits           int
	sceneObservedAt     time.Time
	holdFreeze          bool
	inheritOnReturn     bool
	roundBaseline       [2]bool // Each side leaves opening calibration independently.
	roundOpeningActive  bool    // Opening marker can briefly disappear behind animation effects.
	roundOpeningSeenAt  time.Time
	cadence             timerapp.ObservationCadence
	syncLeft            bool
	syncRight           bool
	scene               string
	hold                bool // Scene/capture uncertainty, never an individual bean's confidence.
	captureLost         bool
	engine              string
	layoutProfile       string
	observationSpace    timerapp.ObservationSpace
	side                string
	autoIdentity        identity.Readout
	autoIdentityAt      time.Time
	autoIdentityFromVS  bool
	autoScene           string
	noFightHoldSince    time.Time
	myName              string
	oppName             string
	leftNinja           string
	leftNinjaCandidate  string
	rightNinjaCandidate string
	rightNinja          string
	ninjaDisplays       [2]ninjaDisplay
	ninjaDisplayAt      time.Time
	leftSlots           int
	rightSlots          int
	remember            bool
	dumpNext            bool
	busy                bool

	left  timerapp.SideClock
	right timerapp.SideClock
	subs  *catalog.Table

	clockOnce      sync.Once
	lastCD         string
	lastEventText  string
	lastClockColor color.Color
	lastAlt        string
	lastAltColor   color.Color
	lastDual       bool
	lastLeftBoth   string
	lastRightBoth  string
	lastLeftColor  color.Color
	lastRightColor color.Color
	// warnLatched is true while the opponent countdown is in its last 3 s,
	// so the optional reminder sound plays once per countdown.
	warnLatched     bool
	lastMiniDisplay string
	lastMiniCaption string
	clockRevision   uint64 // Accessed only through sync/atomic.
	overlayRevision uint64 // Accessed only through sync/atomic.
	overlayPosted   overlayPost
	overlayPostOK   bool // overlayPosted describes the newest posted overlay closure.
	altDirty        bool // UI goroutine only: altCD changed while hidden.
	leftBothDirty   bool // UI goroutine only: leftBothCD changed while hidden.
	rightBothDirty  bool // UI goroutine only: rightBothCD changed while hidden.
	clockPending    latestCoalescer[clockUpdate]
	slowCapture     slowCaptureStreak
	slowCaptureRuns uint64 // Accessed only through sync/atomic.

	overlay            *fyne.Container
	win                fyne.Window
	miniWin            fyne.Window
	settings           fyne.Window
	settingsSide       *widget.RadioGroup
	settingsMini       *widget.RadioGroup
	settingsBoth       *widget.Check
	cd                 *canvas.Text
	leftBothCD         *canvas.Text
	rightBothCD        *canvas.Text
	leftBothLabel      *canvas.Text
	rightBothLabel     *canvas.Text
	accent             *canvas.Rectangle
	bothSideBox        *fyne.Container
	singleClockRow     *fyne.Container
	altCD              *canvas.Text
	primaryLabel       *canvas.Text
	alternateBox       *fyne.Container
	alternateLabel     *canvas.Text
	alternateSeparator *canvas.Text
	eventTag           *canvas.Text
	tag                *canvas.Text
	info               *canvas.Text
	updateButton       *widget.Button
	footer             *fyne.Container
	miniMode           bool
	miniLayer          *fyne.Container
	miniControls       *fyne.Container
	miniSurface        *miniSurface
	miniBothButton     *miniButton
	miniSurfaceHover   bool // UI goroutine only
	miniButtonHover    bool // UI goroutine only
	floatingApplied    bool
	savedStyle         uintptr
	floatingHook       func(bool) error   // test seam for the native frame/topmost change
	moveHook           func(dx, dy int32) // test seam for native window drags
	dragAnchor         *miniDragAnchor    // UI goroutine only
	detachedDragAnchor *miniDragAnchor    // UI goroutine only
	hoverSettleHook    func(func())       // test seam for the delayed hover hide check
	topmost            bool
	overlayOpacity     func(fyne.Window, float64) error // test seam for native HWND application
	appearanceError    string
	miniRoot           *fyne.Container
	miniPillBox        *fyne.Container
	miniPill           *canvas.Rectangle
	miniEdges          *fyne.Container
	miniStatus         *canvas.Text
	miniCaption        *canvas.Text
	miniWindowSurface  *miniSurface
	miniWindowControls *fyne.Container
	miniWindowButtons  []*scaledMiniButton
	miniWindowBoth     *scaledMiniButton
	miniWindowExpanded bool
	miniAdaptiveScale  float32
}

type Option func(*session)

func WithTextRecognitionControl(set func(bool)) Option {
	return func(s *session) { s.textControl = set }
}

// WithPreMatchSideRecognitionControl controls VS account recognition independently
// of battle-name OCR, including when WithTextRecognitionControl is disabled.
func WithPreMatchSideRecognitionControl(set func(bool)) Option {
	return func(s *session) { s.preMatchSideControl = set }
}

// WithAIControl connects the Settings UI to the live production AI engine
// (default ON, switchable to pure-code mode and GPU/Hybrid/CPU execution).
func WithAIControl(setEnabled func(bool), setDevice func(string), status func() neural.EngineStatus) Option {
	return func(s *session) {
		s.aiSetEnabled = setEnabled
		s.aiSetDevice = setDevice
		s.aiStatus = status
	}
}

// WithAIModelReload connects the independent model updater UI to hot-reload
// the live production AI engine without restarting the desktop app.
func WithAIModelReload(reload func() neural.EngineStatus) Option {
	return func(s *session) { s.aiReloadModels = reload }
}

func WithCaptureState(state func() frame.CaptureState) Option {
	return func(s *session) { s.captureState = state }
}

func WithSupportContext(executable, root string) Option {
	return func(s *session) {
		s.executablePath = executable
		s.supportRoot = root
	}
}

// WithCalibrationApply lets the engine apply the player's region calibration
// live. It is called on the UI goroutine with a private copy after the
// calibration window saves (nil after 全部恢复自动 = automatic layout).
func WithCalibrationApply(apply func(*config.RegionCalibration)) Option {
	return func(s *session) { s.calibrationApply = apply }
}

func Run(cfg config.Config, provider frame.Provider, options ...Option) error {
	if provider == nil {
		return fmt.Errorf("provider 不能为 nil")
	}
	if err := config.Validate(cfg); err != nil {
		return err
	}
	identity.SetMineNames(cfg.UI.PlayerNames)
	a := newFyneApp()
	if a == nil {
		return fmt.Errorf("当前平台没有桌面窗口后端")
	}
	a.Settings().SetTheme(newChromaTheme())
	w := a.NewWindow(overlayTitle)
	w.SetMaster() // Closing the timer also quits hidden settings windows.
	s := newSession(cfg, provider, w)
	for _, option := range options {
		option(s)
	}
	w.SetOnClosed(s.stop)
	// Record the position while the HWND still exists; OnClosed is too late.
	w.SetCloseIntercept(func() {
		s.rememberWindowPosition()
		s.rememberSubTimerPosition()
		w.Close()
	})
	defer func() {
		s.stop()
		s.performanceWorkers.Wait()
		s.diagnosticWriters.Wait()
	}()
	if len(cfg.UI.PlayerNames) > 0 {
		s.myName = cfg.UI.PlayerNames[0]
	}
	s.restoreSide()
	w.SetContent(s.overlayContent())
	s.setupDetachedMiniWindow(a)
	addToggleMiniShortcut(w, s)
	if s.miniWin != nil {
		addToggleMiniShortcut(s.miniWin, s)
	}
	s.installDrawTrace()
	if cfg.DebugOn() {
		if err := s.startDiagnostics(false); err != nil {
			s.diagnosticError = err.Error()
		}
	}
	w.SetPadded(false)
	s.fitOverlayWindow()
	w.SetFixedSize(true)
	w.CenterOnScreen()
	if s.miniMode {
		w.Hide()
		s.miniWin.CenterOnScreen()
		s.miniWin.Show()
		fyne.Do(func() {
			if !s.stopped() {
				s.applyInitialWindowAppearance()
			}
		})
	} else {
		s.miniWin.Hide()
	}
	go s.loop()
	s.startAutomaticUpdateChecks()
	if cfg.UI.ShowNotice {
		go func() {
			if !s.wait(400 * time.Millisecond) {
				return
			}
			fyne.Do(func() {
				if !s.stopped() {
					s.showLaunchNotice()
				}
			})
		}()
	}
	go func() {
		if !s.wait(250 * time.Millisecond) {
			return
		}
		fyne.Do(func() {
			if s.stopped() {
				return
			}
			s.applyInitialWindowAppearance()
		})
	}()
	if s.initialAbout {
		w.Show()
		s.openAbout()
	}
	if cfg.UI.SubTimer.Enabled {
		s.openSubTimerWindow()
	}
	// ShowAndRun always shows its receiver. A saved mini-mode session must
	// keep the full overlay hidden while the detached window owns the UI loop.
	if s.miniMode && !s.initialAbout {
		a.Run()
	} else {
		w.ShowAndRun()
	}
	return nil
}

func newSession(cfg config.Config, provider frame.Provider, w fyne.Window) *session {
	s := &session{
		done:        make(chan struct{}),
		cfg:         cfg,
		cfgPath:     config.DefaultPath,
		provider:    provider,
		supportRoot: cfg.Debug.Directory,
		remember:    cfg.UI.RememberSide,
		side:        "",
		win:         w,
		topmost:     cfg.UI.AlwaysOnTop,
		miniMode:    cfg.UI.OverlayMode == "mini",
	}
	s.initSubTimer()
	return s
}

func (s *session) overlayContent() fyne.CanvasObject {
	s.mu.Lock()
	scale := s.cfg.UI.FontScale
	// New widgets show their defaults, not the last posted overlay values.
	s.overlayPostOK = false
	s.mu.Unlock()
	s.altDirty, s.leftBothDirty, s.rightBothDirty = false, false, false
	scale = normalizedOverlayScale(scale)
	s.cd = canvas.NewText("—", clockIdle)
	s.cd.TextSize = overlayTextSize(44, scale)
	s.cd.TextStyle = fyne.TextStyle{Bold: true}
	s.cd.Alignment = fyne.TextAlignCenter
	s.primaryLabel = canvas.NewText("15秒", tagIdle)
	s.primaryLabel.TextSize = overlayTextSize(10, scale)
	s.primaryLabel.Alignment = fyne.TextAlignCenter
	s.primaryLabel.Hide()
	s.altCD = canvas.NewText("—", clockIdle)
	s.altCD.TextSize = overlayTextSize(32, scale)
	s.altCD.TextStyle = fyne.TextStyle{Bold: true}
	s.altCD.Alignment = fyne.TextAlignCenter
	s.alternateLabel = canvas.NewText("10秒", tagIdle)
	s.alternateLabel.TextSize = overlayTextSize(10, scale)
	s.alternateLabel.Alignment = fyne.TextAlignCenter
	s.alternateSeparator = canvas.NewText(" / ", tagIdle)
	s.alternateSeparator.TextSize = overlayTextSize(24, scale)
	s.alternateBox = container.NewHBox(container.NewCenter(s.alternateSeparator), container.NewVBox(s.alternateLabel, s.altCD))
	s.alternateBox.Hide()
	s.leftBothCD = canvas.NewText("—", clockIdle)
	s.leftBothCD.TextSize, s.leftBothCD.TextStyle = overlayTextSize(36, scale), fyne.TextStyle{Bold: true}
	s.rightBothCD = canvas.NewText("—", clockIdle)
	s.rightBothCD.TextSize, s.rightBothCD.TextStyle = overlayTextSize(36, scale), fyne.TextStyle{Bold: true}
	s.leftBothLabel = canvas.NewText("左", tagIdle)
	s.rightBothLabel = canvas.NewText("右", tagIdle)
	s.leftBothLabel.TextSize = overlayTextSize(12, scale)
	s.rightBothLabel.TextSize = overlayTextSize(12, scale)
	leftBoth := container.NewVBox(container.NewCenter(s.leftBothLabel), container.NewCenter(s.leftBothCD))
	rightBoth := container.NewVBox(container.NewCenter(s.rightBothLabel), container.NewCenter(s.rightBothCD))
	divider := canvas.NewRectangle(panelBorder)
	divider.SetMinSize(fyne.NewSize(1, 0))
	s.bothSideBox = container.NewHBox(leftBoth, container.NewPadded(divider), rightBoth)
	s.bothSideBox.Hide()
	primaryBox := container.NewVBox(s.primaryLabel, s.cd)
	s.eventTag = canvas.NewText("第 0 次", tagIdle)
	s.eventTag.TextSize = overlayTextSize(13, scale)
	s.eventTag.TextStyle = fyne.TextStyle{Bold: true}
	// The event count is a small chip beside the clock, not loose text.
	chip := canvas.NewRectangle(panelBtn)
	chip.CornerRadius = 9
	eventChip := container.NewStack(chip, container.New(layout.NewCustomPaddedLayout(2, 2, 8, 8), s.eventTag))
	s.tag = canvas.NewText("对面·待认边", tagIdle)
	s.tag.TextSize = overlayTextSize(13, scale)
	s.tag.Alignment = fyne.TextAlignCenter
	s.info = canvas.NewText("等待画面", tagIdle)
	s.info.TextSize = overlayTextSize(11, scale)
	s.info.Alignment = fyne.TextAlignCenter

	// Text-only: four icon buttons would not fit the 280 px compact width.
	set := widget.NewButton("设置", s.openSettings)
	// The settings button doubles as the "performance recording" indicator.
	s.performanceButton = set
	s.performanceMu.Lock()
	set.Text = performanceButtonText(s.performanceUpdateLocked(false))
	s.performanceMu.Unlock()
	swap := widget.NewButton("换边", s.swapSide)
	subBtn := widget.NewButton("副计时（独立窗口）", s.toggleSubTimerWindow)
	subBtn.Importance = widget.LowImportance
	diag := widget.NewButton("诊断", s.openDiagnostics)
	about := widget.NewButton("关于", s.openAbout)
	s.updateButton = widget.NewButtonWithIcon("发现新版本", theme.DownloadIcon(), s.openAbout)
	s.updateButton.Importance = widget.HighImportance
	s.updateButton.Hide()
	glass := canvas.NewRectangle(glassBG)
	// State stripe: cyan while the opponent's substitute cools down, amber in
	// the last three seconds, neutral otherwise (same as the Android card).
	s.accent = canvas.NewRectangle(panelBorder)
	s.accent.SetMinSize(fyne.NewSize(3, 0))
	s.footer = container.NewVBox(s.updateButton, container.NewGridWithColumns(4, swap, set, diag, about), subBtn)
	s.singleClockRow = container.NewHBox(primaryBox, s.alternateBox, container.NewCenter(eventChip))
	body := container.NewBorder(nil, container.NewPadded(s.footer), s.accent, nil,
		container.NewVBox(
			container.NewCenter(s.tag),
			container.NewCenter(s.singleClockRow),
			container.NewCenter(s.bothSideBox),
			container.NewCenter(s.info),
		),
	)
	s.overlay = container.NewStack(glass, body, s.buildMiniControls())
	s.applyMiniVisibility()
	s.applyBothSideVisibility()
	return s.overlay
}

func (s *session) applyBothSideVisibility() {
	if s.bothSideBox == nil {
		return
	}
	s.mu.Lock()
	both := s.cfg.UI.ShowBothSides
	s.mu.Unlock()
	if both {
		s.bothSideBox.Show()
		if s.singleClockRow != nil {
			s.singleClockRow.Hide()
		}
	} else {
		s.bothSideBox.Hide()
		if s.singleClockRow != nil {
			s.singleClockRow.Show()
		}
	}
	s.bothSideBox.Refresh()
	if s.singleClockRow != nil {
		s.singleClockRow.Refresh()
	}
}

func (s *session) applyMiniVisibility() {
	mini := s.isMini()
	if s.miniLayer != nil {
		if mini {
			s.miniLayer.Show()
		} else {
			s.miniLayer.Hide()
		}
	}
	s.syncMiniControls()
	if mini {
		if s.tag != nil {
			s.tag.Hide()
		}
		if s.info != nil {
			s.info.Hide()
		}
		if s.eventTag != nil {
			s.eventTag.Hide()
		}
		if s.footer != nil {
			s.footer.Hide()
		}
	} else {
		if s.tag != nil {
			s.tag.Show()
		}
		if s.info != nil {
			s.info.Show()
		}
		if s.eventTag != nil {
			s.eventTag.Show()
		}
		if s.footer != nil {
			s.footer.Show()
		}
	}
	if s.overlay != nil {
		s.overlay.Refresh()
	}
	if s.win != nil {
		s.fitOverlayWindow()
	}
}

func (s *session) toggleMini() {
	showSettingsError(s.setMiniMode(!s.isMini()), s.dialogWindow())
}

// The current policy is user-confirmed: all primary clocks are 15 seconds.
// Only 照美冥[五代目水影] and 半藏[秽土转生] also display a simultaneous 10-second estimate.
func (s *session) cooldown() time.Duration { return ninja.DefaultCooldown }

func (s *session) opponentNinja() string {
	if manual := strings.TrimSpace(s.cfg.UI.NinjaQuery); manual != "" {
		return manual
	}
	switch s.side {
	case "left":
		return s.rightNinja
	case "right":
		return s.leftNinja
	}
	return ""
}

func (s *session) opponentClock() *timerapp.SideClock {
	switch s.side {
	case "left":
		return &s.right
	case "right":
		return &s.left
	}
	return nil
}

func (s *session) dualClockText(now time.Time) (bool, string, color.NRGBA) {
	clock := s.opponentClock()
	if clock == nil || !ninja.DualCooldown(s.opponentNinja()) {
		return false, "", clockIdle
	}
	remaining, confirmed := clock.LatestRemainingFor(now, ninja.AlternateCooldown)
	if !confirmed {
		return true, "—", clockIdle
	}
	if remaining <= 0 {
		return true, "就绪", clockIdle
	}
	return true, timerapp.FormatCD([]float64{remaining}), clockColor([]float64{remaining}, warnTenths(s.cfg.UI.WarnSeconds))
}

func (s *session) loop() {
	s.clockOnce.Do(func() { go s.clockLoop() })
	for {
		select {
		case <-s.done:
			return
		default:
		}
		started := time.Now()
		s.captureOnce()
		if s.performanceActive.Load() != nil {
			s.observePerformanceLoop(started)
		}
		interval, elapsed := s.poll(), time.Since(started)
		if s.slowCapture.Observe(elapsed, interval) {
			runs := atomic.AddUint64(&s.slowCaptureRuns, 1)
			s.mu.Lock()
			s.debugf("capture slow: %d consecutive frames over poll interval %s (last %s, streaks=%d)",
				slowCaptureFrames, interval, elapsed.Round(time.Millisecond), runs)
			s.mu.Unlock()
		}
		// 采集和检测已经占用了本轮预算；处理超时则从下一轮重新计时，
		// 不积压旧帧，也不在每轮处理结束后再额外等一个完整间隔。
		if !s.wait(nextCaptureWait(interval, elapsed)) {
			return
		}
	}
}

// slowCaptureFrames is how many consecutive over-budget captures are reported
// as one diagnostic streak.
const slowCaptureFrames = 10

// slowCaptureStreak counts consecutive captures whose elapsed time exceeds the
// poll interval. It is used only by the capture loop goroutine.
type slowCaptureStreak struct {
	run int
}

// Observe reports true each time the current streak reaches another multiple of
// slowCaptureFrames. Any capture within budget ends the streak.
func (c *slowCaptureStreak) Observe(elapsed, interval time.Duration) bool {
	if elapsed <= interval {
		c.run = 0
		return false
	}
	c.run++
	return c.run%slowCaptureFrames == 0
}

// latestCoalescer keeps only the newest value and lets at most one consumer be
// scheduled at a time. Offer returns true when the caller must schedule a
// consumer; the consumer calls Take, which may return nil if a previous
// consumer already took the newest value.
type latestCoalescer[T any] struct {
	pending atomic.Bool
	latest  atomic.Pointer[T]
}

func (c *latestCoalescer[T]) Offer(v *T) bool {
	c.latest.Store(v)
	return c.pending.CompareAndSwap(false, true)
}

func (c *latestCoalescer[T]) Take() *T {
	// Clear pending before taking, so an Offer racing with this consumer either
	// is seen here or schedules a new consumer.
	c.pending.Store(false)
	return c.latest.Swap(nil)
}

func (s *session) stop() {
	s.stopOnce.Do(func() {
		close(s.done)
		s.shutdownSubTimer()
		s.shutdownPerformance()
		s.stopDiagnostics()
		s.mu.Lock()
		aboutCancel, captureCancel := s.aboutCancel, s.captureCancel
		updateCancel, updateService := s.updateCancel, s.updateService
		s.mu.Unlock()
		if aboutCancel != nil {
			aboutCancel()
		}
		if captureCancel != nil {
			captureCancel()
		}
		if updateCancel != nil {
			updateCancel()
		}
		if updateService != nil {
			updateService.Close()
		}
		if s.miniWin != nil {
			s.miniWin.Hide()
		}
	})
}

func (s *session) stopped() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *session) wait(delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-s.done:
		return false
	case <-timer.C:
		return true
	}
}

func nextCaptureWait(interval, elapsed time.Duration) time.Duration {
	delay := interval - elapsed
	if delay < time.Millisecond {
		return time.Millisecond
	}
	return delay
}

func (s *session) clockLoop() {
	for {
		select {
		case <-s.done:
			return
		default:
		}
		now := time.Now()
		s.refreshClockAt(now)
		s.refreshSubTimerClock(now)
		if !s.wait(s.nextTenthWait()) {
			return
		}
	}
}

func (s *session) nextTenthWait() time.Duration {
	s.mu.Lock()
	now := time.Now()
	secs := s.oppRemaining(now)
	if s.cfg.UI.ShowBothSides {
		secs = append(secs, s.left.LatestRemaining(now)...)
		secs = append(secs, s.right.LatestRemaining(now)...)
	}
	s.mu.Unlock()
	if rem, ok := s.subTimerMinRemaining(now); ok {
		secs = append(secs, rem)
	}
	if len(secs) == 0 {
		return 200 * time.Millisecond
	}
	minimum := secs[0]
	for _, value := range secs[1:] {
		if value < minimum {
			minimum = value
		}
	}
	return timerapp.NextTenthDelay(minimum)
}

func (s *session) oppRemaining(now time.Time) []float64 {
	left := s.left.LatestRemaining(now)
	right := s.right.LatestRemaining(now)
	switch s.side {
	case "left":
		return right
	case "right":
		return left
	default:
		// A running clock alone cannot tell us which player is the opponent.
		return nil
	}
}

func (s *session) detectedText() string {
	switch s.side {
	case "left":
		return fmt.Sprintf("第 %d 次", s.right.EventCount())
	case "right":
		return fmt.Sprintf("第 %d 次", s.left.EventCount())
	default:
		// Until the player side is known, never label one side as the opponent.
		return fmt.Sprintf("左%d次 / 右%d次", s.left.EventCount(), s.right.EventCount())
	}
}

func (s *session) poll() time.Duration {
	s.mu.Lock()
	ms := s.cfg.UI.IdlePollIntervalMS
	if s.fighting {
		ms = s.cfg.UI.PollIntervalMS
	}
	s.mu.Unlock()
	if ms < 16 {
		ms = 16
	}
	return time.Duration(ms) * time.Millisecond
}

func (s *session) captureOnce() {
	s.mu.Lock()
	if s.busy || s.stopped() {
		s.mu.Unlock()
		return
	}
	s.busy = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	recorder := s.currentDiagnostics()
	// Read before the capture: its analysis uses this calibration or a newer one.
	calibrationGen := s.calibrationFeed.gen.Load()
	f := s.provider()
	// Keep the disabled path to one atomic load, without even copying Frame
	// into the observation helper. No pixels are retained or UI work posted.
	if s.performanceActive.Load() != nil {
		s.observePerformanceFrame(f)
	}
	// One atomic load unless the calibration window is open.
	s.offerCalibrationFrame(f, calibrationGen)
	trace := traceRef{recorder: recorder}
	if recorder != nil {
		trace.id = recorder.Observe(f, time.Now())
	}
	s.mu.Lock()
	if s.stopped() {
		s.mu.Unlock()
		return
	}
	if f.SourceRevision != s.sourceRevision {
		s.mu.Unlock()
		return
	}
	s.traceFrame = trace
	// Every delivered frame is a cadence sample, holds and duplicates included;
	// the bound for this frame comes from the cadence before it.
	gap := s.cadence.Next(f.CapturedAt, time.Duration(s.cfg.UI.PollIntervalMS)*time.Millisecond)
	s.left.SetObservationGap(gap)
	s.right.SetObservationGap(gap)
	width, height := 0, 0
	if f.Img != nil {
		width, height = f.Img.Bounds().Dx(), f.Img.Bounds().Dy()
	}
	if s.observationSpace.Update(width, height, f.CaptureMethod) {
		s.left.ResyncObservation()
		s.right.ResyncObservation()
		s.ninjaDisplays = [2]ninjaDisplay{}
	}
	if f.Status != "" {
		s.status = f.Status
	}
	if f.Err != nil {
		s.status = f.Err.Error()
	}
	s.scene = f.Scene
	s.captureSource = f.CaptureMethod
	s.textStatus, s.textError = f.TextStatus, f.TextError
	s.captureLost = f.Err != nil
	s.hold = f.Hold || s.captureLost
	// Detect a verified round-opening marker even when bean cores are briefly
	// obscured by the opening animation. It is scene evidence, not a bean vote.
	s.observeRoundOpening(f)
	// 豆数只展示这次可信对局画面的观测。旧豆不能冒充当前豆；
	// 已确认的冷却独立保存在 SideClock 中，不受显示清空影响。
	if f.Fighting && f.Err == nil {
		s.updateHUD(f)
		s.commitBeads(f.Beads)
	} else {
		s.updateNinjaDisplay(f)
		s.commitBeads(nil)
	}
	if f.Engine != "" {
		s.engine = f.Engine
	}
	if f.Hold || f.Err != nil {
		if f.Err != nil && (s.holdFreeze || s.syncLeft || s.syncRight) {
			s.left.ResyncObservation()
			s.right.ResyncObservation()
		}
		s.leaveHits = 0 // Exit evidence must be consecutive, not accumulated across animations.
		s.invalidateObservation(f.CapturedAt)
		if isHoldScene(s.cfg.Scene.HoldScenes, f.Scene) {
			s.inheritOnReturn = f.Scene == "vs" && s.fighting
			s.holdFreeze = true
		}
		if s.expireNoFightHold(f) {
			s.mu.Unlock()
			s.refreshOverlay()
			return
		}
		s.maybeAutoSide(f)
		s.mu.Unlock()
		s.refreshOverlay()
		return
	}
	s.noFightHoldSince = time.Time{}
	if f.Fighting && f.LayoutProfile != "" {
		if s.layoutProfile != "" && s.layoutProfile != f.LayoutProfile {
			// Different HUDs belong to different matches, never a bean drop.
			s.left.Reset()
			s.right.Reset()
			s.fighting, s.holdFreeze, s.inheritOnReturn = false, false, false
			s.clearRoundOpening()
			s.fightHits, s.leaveHits = 0, 0
			s.syncLeft, s.syncRight = false, false
			s.clearAutoIdentity()
		}
		s.layoutProfile = f.LayoutProfile
	}
	s.applyScene(f)
	s.maybeAutoSide(f)
	if !s.fighting || !f.Fighting {
		s.invalidateObservation(f.CapturedAt)
		s.mu.Unlock()
		s.refreshOverlay()
		return
	}
	// A bean's sparkle is not a scene transition. visibleReady exposes each
	// uncertain side as '?' and observeBeads invalidates only that side's votes.
	// Leave hold bound to the actual scene/capture decision above.
	if f.Status != "" {
		s.status = f.Status
	}
	if s.fighting {
		_, leftBefore := s.left.LastEvent()
		_, rightBefore := s.right.LastEvent()
		s.observeBeads(f)
		confirmedAt := time.Now()
		s.traceConfirmed(trace, leftBefore, rightBefore, confirmedAt)
		// Formatting the debug line costs allocations on every fighting
		// frame; build it only when debug output is on.
		if s.cfg.DebugOn() {
			lc, rc := countReady(f.Beads)
			s.debugf("fight=%v scene=%s hold=%v beads L=%d R=%d side=%s leftCD=%s rightCD=%s",
				f.Fighting, f.Scene, f.Hold, lc, rc, s.side,
				timerapp.FormatCD(s.left.Remaining(f.CapturedAt)),
				timerapp.FormatCD(s.right.Remaining(f.CapturedAt)))
		}
	}
	dump := s.dumpNext
	s.dumpNext = false
	debugCfg := s.cfg.Debug
	beads := append([]frame.Bead(nil), s.beads...)
	s.mu.Unlock()

	if dump && f.Img != nil {
		path, err := timerapp.SaveBeadDump(debugCfg, f.Img, beads)
		s.mu.Lock()
		if err != nil {
			s.status = "保存截图失败: " + err.Error()
		} else {
			s.status = "已保存 " + path
		}
		s.mu.Unlock()
	}
	s.refreshOverlay()
}

func (s *session) invalidateObservation(capturedAt time.Time) {
	s.left.InvalidateObservation(capturedAt)
	s.right.InvalidateObservation(capturedAt)
}

const roundOpeningMarkerGap = 250 * time.Millisecond

func frameTime(at time.Time) time.Time {
	if at.IsZero() {
		return time.Now()
	}
	return at
}

func (s *session) beginVerifiedRound() {
	// A real "第 N 回 / 60" marker is stronger than VS/character-swap
	// continuity. Cooldowns belong to the just-finished round and cannot leak
	// into the new one, but the displayed event number remains match-wide.
	s.left.ResetRound()
	s.right.ResetRound()
	s.syncLeft, s.syncRight = false, false
	s.inheritOnReturn = false
	s.holdFreeze = false
	s.armRoundBaseline()
}

func (s *session) armRoundBaseline() { s.roundBaseline = [2]bool{true, true} }

func (s *session) clearRoundBaseline() { s.roundBaseline = [2]bool{} }

func (s *session) clearRoundOpening() {
	s.roundOpeningActive = false
	s.roundOpeningSeenAt = time.Time{}
	s.clearRoundBaseline()
}

// observeRoundOpening turns the real "第 N 回 / 60" marker into a short-lived
// observation boundary. It stays active while 60 is visibly present, rather
// than using a fixed time from the first frame: large resolutions, capture FPS
// and the game animation duration all vary across machines.
func (s *session) observeRoundOpening(f frame.Frame) {
	at := frameTime(f.CapturedAt)
	if f.Fighting && f.RoundOpening {
		if !s.roundOpeningActive {
			s.beginVerifiedRound()
		} else {
			s.armRoundBaseline()
		}
		s.roundOpeningActive = true
		s.roundOpeningSeenAt = at
		return
	}
	// An unknown/capture-hold frame is not evidence that the marker vanished.
	if f.Hold || f.Err != nil || !f.Fighting || !s.roundOpeningActive {
		return
	}
	// A skill/banner can hide the marker for one sampled frame. Do not let that
	// single gap turn a 3→4→3 opening animation into a substitute use.
	if at.Sub(s.roundOpeningSeenAt) <= roundOpeningMarkerGap {
		return
	}
	// The marker has genuinely gone. Consume one complete current HUD frame as
	// a final baseline, then normal drop confirmation resumes on the next frame.
	s.roundOpeningActive = false
	s.armRoundBaseline()
}

// observeBeads feeds one usable fight frame to the clocks. captureOnce has
// already set their observation gap from the capture cadence.
func (s *session) observeBeads(f frame.Frame) {
	lc, rc := countReady(f.Beads)
	cd := s.cooldown()
	need := s.cfg.Tracking.MinimumConfirmFrames
	leftObserved := sideObservable(f.Beads, true) && len(sideBeads(f.Beads, true)) == s.expectedSlots(true)
	rightObserved := sideObservable(f.Beads, false) && len(sideBeads(f.Beads, false)) == s.expectedSlots(false)
	if f.Duplicate {
		// These are newly captured identical pixels, not a timer heartbeat.
		// Keep continuity without giving pending drops another vote.
		if !leftObserved || !s.left.HoldObservation(lc, f.CapturedAt) {
			s.left.InvalidateObservation(f.CapturedAt)
		}
		if !rightObserved || !s.right.HoldObservation(rc, f.CapturedAt) {
			s.right.InvalidateObservation(f.CapturedAt)
		}
		return
	}

	// A round-opening fade can make an empty slot briefly look available. While
	// the verified 60-second opening marker remains visible, beans are baseline
	// evidence only, so an opening 3→4→3 (or a special ninja skin's equivalent)
	// cannot become a cooldown. After it clears, each side consumes its own
	// first complete observation. An obscured opponent must not keep resetting
	// the readable side's baseline and silently swallow its real substitutes.
	if s.roundBaseline[0] {
		if leftObserved {
			s.left.SyncReady(lc)
			s.syncLeft = false
			s.roundBaseline[0] = s.roundOpeningActive
		} else {
			s.left.InvalidateObservation(f.CapturedAt)
		}
	} else if leftObserved {
		if s.syncLeft {
			if s.inheritOnReturn {
				s.syncLeft = !s.left.ResumeInheritedObservation(f.CapturedAt)
			} else {
				s.left.SyncReady(lc)
				s.syncLeft = false
			}
		}
		s.left.Observe(lc, true, f.CapturedAt, cd, need)
	} else {
		s.left.InvalidateObservation(f.CapturedAt)
	}
	if s.roundBaseline[1] {
		if rightObserved {
			s.right.SyncReady(rc)
			s.syncRight = false
			s.roundBaseline[1] = s.roundOpeningActive
		} else {
			s.right.InvalidateObservation(f.CapturedAt)
		}
	} else if rightObserved {
		if s.syncRight {
			if s.inheritOnReturn {
				s.syncRight = !s.right.ResumeInheritedObservation(f.CapturedAt)
			} else {
				s.right.SyncReady(rc)
				s.syncRight = false
			}
		}
		s.right.Observe(rc, true, f.CapturedAt, cd, need)
	} else {
		s.right.InvalidateObservation(f.CapturedAt)
	}
}

func sideObservable(beads []frame.Bead, left bool) bool {
	side := sideBeads(beads, left)
	if len(side) == 0 {
		return false
	}
	for _, b := range side {
		if b.Unknown || (!b.Lit && !b.Gold && !b.Dark) || (b.Dark && (b.Lit || b.Gold)) {
			return false
		}
	}
	return true
}

func (s *session) commitBeads(next []frame.Bead) bool {
	s.beads = append(s.beads[:0], next...)
	return true
}

func readyCount(beads []frame.Bead) int {
	n := 0
	for _, b := range beads {
		if !b.Unknown && (b.Lit || b.Gold) && !b.Dark {
			n++
		}
	}
	return n
}

func sideBeads(beads []frame.Bead, left bool) []frame.Bead {
	var out []frame.Bead
	for _, b := range beads {
		if len(b.Label) == 0 {
			continue
		}
		if left && b.Label[0] != 'R' {
			out = append(out, b)
		}
		if !left && b.Label[0] == 'R' {
			out = append(out, b)
		}
	}
	return out
}

func (s *session) applyFight(raw bool) {
	enterN := s.cfg.Tracking.EnterFightFrames
	leaveN := s.cfg.Tracking.LeaveFightFrames
	if enterN < 1 {
		enterN = 1
	}
	if leaveN < 10 {
		leaveN = 10
	}
	if raw {
		s.leaveHits = 0
		s.fightHits++
		if !s.fighting && s.fightHits >= enterN {
			s.fighting = true
		}
		return
	}
	s.fightHits = 0
	if s.fighting {
		s.leaveHits++
		if s.leaveHits >= leaveN {
			s.fighting = false
			s.noFightHoldSince = time.Time{}
			s.clearRoundOpening()
			s.left.Reset()
			s.right.Reset()
			s.syncLeft, s.syncRight = false, false
			s.clearAutoIdentity()
			s.resetSubTimerOnMatchEndLocked()
		}
	}
}

func (s *session) applyScene(f frame.Frame) {
	if !f.CapturedAt.IsZero() {
		if !s.sceneObservedAt.IsZero() && !f.CapturedAt.After(s.sceneObservedAt) {
			s.leaveHits = 0
			return
		}
		s.sceneObservedAt = f.CapturedAt
	}
	if f.Hold || f.Err != nil || !isEndScene(s.cfg.Scene.EndScenes, f.Scene) {
		s.leaveHits = 0
	}
	if isHoldScene(s.cfg.Scene.HoldScenes, f.Scene) {
		s.inheritOnReturn = f.Scene == "vs" && s.fighting
		s.holdFreeze = true
		return
	}
	if f.Hold || f.Err != nil {
		return
	}
	if f.Fighting {
		if s.holdFreeze {
			s.syncLeft, s.syncRight = true, true
			// Resume each inherited baseline only when that side has a fresh,
			// complete observation; first-frame transition glints cannot replace it.
			s.holdFreeze = false
		}
		s.applyFight(true)
		return
	}
	// A static result page is valid persistence evidence on fresh captures;
	// duplicate pixels only prohibit bean-event votes, not scene confirmation.
	if isEndScene(s.cfg.Scene.EndScenes, f.Scene) {
		s.applyFight(false)
	}
}

func isHoldScene(holds []string, scene string) bool {
	if scene == "" {
		return false
	}
	for _, h := range holds {
		if h == scene {
			return true
		}
	}
	return false
}

func isEndScene(ends []string, scene string) bool {
	if scene == "" {
		return false
	}
	for _, e := range ends {
		if e == scene {
			return true
		}
	}
	return false
}

const fightHoldExitDelay = 8 * time.Second

// expireNoFightHold ends a match stuck in an unrecognized non-fight hold (e.g.
// an unindexed game mode menu, room, or desktop where Gated retains sticky
// scene="fight" with Hold=true, Fighting=false) after fightHoldExitDelay, once
// no substitute countdown is still ticking. Explicit hold scenes (VS/character
// swap), blank cinematic fades, and capture errors do not count toward this
// timeout.
func (s *session) expireNoFightHold(f frame.Frame) bool {
	if !s.fighting || f.Err != nil || !f.Hold || f.Fighting ||
		isHoldScene(s.cfg.Scene.HoldScenes, f.Scene) || f.Scene == "blank" || f.CapturedAt.IsZero() {
		s.noFightHoldSince = time.Time{}
		return false
	}
	if s.noFightHoldSince.IsZero() || f.CapturedAt.Before(s.noFightHoldSince) {
		s.noFightHoldSince = f.CapturedAt
		return false
	}
	if f.CapturedAt.Sub(s.noFightHoldSince) < fightHoldExitDelay {
		return false
	}
	if len(s.left.LatestRemaining(f.CapturedAt)) > 0 || len(s.right.LatestRemaining(f.CapturedAt)) > 0 {
		return false
	}
	s.noFightHoldSince = time.Time{}
	s.fighting = false
	s.holdFreeze = false
	s.inheritOnReturn = false
	s.clearRoundOpening()
	s.left.Reset()
	s.right.Reset()
	s.fightHits, s.leaveHits = 0, 0
	s.syncLeft, s.syncRight = false, false
	s.autoScene = f.Scene
	s.clearAutoIdentity()
	s.resetSubTimerOnMatchEndLocked()
	return true
}

func (s *session) maybeAutoSide(f frame.Frame) {
	if f.Err != nil {
		return
	}
	prevScene := s.autoScene
	s.autoScene = f.Scene
	// A VS result may already be in flight when the user disables the option.
	// Reject it before caching identity as well as before changing the live side.
	if f.Scene == "vs" && !s.cfg.UI.PreMatchSideRecognition {
		return
	}
	if f.Scene == "vs" && !s.fighting && s.autoIdentityFromVS && prevScene != "vs" {
		s.clearAutoIdentity()
	}
	if f.Scene != "" && f.Scene != "fight" && f.Scene != "vs" && f.Scene != "blank" {
		s.clearAutoIdentity()
		return
	}
	if !manualSide(f.PlayerSide) {
		return
	}
	if f.PlayerName != "" {
		mine := false
		for _, name := range s.cfg.UI.PlayerNames {
			if identity.NormalizeName(name) == identity.NormalizeName(f.PlayerName) {
				mine = true
				break
			}
		}
		// A frame already in flight when the account changed is not current evidence.
		if !mine {
			return
		}
	}
	s.autoIdentity = identity.Readout{Side: f.PlayerSide, Mine: f.PlayerName, Opp: f.OppName}
	s.autoIdentityAt = time.Now()
	s.autoIdentityFromVS = f.Scene == "vs"
	// Remember the latest recognition even under a manual lock so switching back
	// to auto can take effect immediately. It must never override that lock.
	if manualSide(s.cfg.UI.PlayerSide) {
		return
	}
	s.side = f.PlayerSide
	if f.PlayerName != "" {
		s.myName = f.PlayerName
	}
	s.oppName = f.OppName
	// Recognition is runtime state. Persisting it asynchronously can overwrite a
	// newer settings save, and must never turn "auto" into a saved left/right.
}

// warnTenths is the configured reminder threshold in tenths of a second.
func warnTenths(seconds float64) int {
	return min(150, max(1, int(math.Round(seconds*10))))
}

func clockColor(secs []float64, tenths int) color.NRGBA {
	if len(secs) == 0 {
		return clockIdle
	}
	if timerapp.DisplayTenths(secs[0]) <= tenths {
		return clockWarn
	}
	return clockLive
}

// warnTint swaps the last-3-seconds amber for the optional red.
func warnTint(c color.NRGBA) color.NRGBA {
	if c == clockWarn {
		return clockAlert
	}
	return c
}

// playWarnSound is a seam so tests can observe reminders without audio.
var playWarnSound = func(path string) {
	if err := sound.Play(path); err != nil && path != "" {
		_ = sound.Play("") // A missing/broken import falls back to the chime.
	}
}

func (s *session) refreshClock() {
	s.refreshClockAt(time.Now())
}

// clockUpdate is one prepared clock refresh. Only the newest pending update is
// applied on the Fyne thread.
type clockUpdate struct {
	revision              uint64
	trace                 traceRef
	leftEvent, rightEvent uint64
	txt, eventText        string
	col                   color.NRGBA
	dual                  bool
	altText               string
	altColor              color.NRGBA
	leftText, rightText   string
	leftColor, rightColor color.NRGBA
	miniText, miniCaption string
	scale                 float64
}

func (s *session) refreshClockAt(now time.Time) {
	if s.stopped() || s.cd == nil {
		return
	}
	s.mu.Lock()
	secs := s.oppRemaining(now)
	eventText := s.detectedText()
	txt := timerapp.FormatCD(secs)
	tenths := warnTenths(s.cfg.UI.WarnSeconds)
	col := clockColor(secs, tenths)
	dual, altText, altColor := s.dualClockText(now)
	leftSecs := s.left.LatestRemaining(now)
	rightSecs := s.right.LatestRemaining(now)
	leftText, leftColor := timerapp.FormatCD(leftSecs), clockColor(leftSecs, tenths)
	rightText, rightColor := timerapp.FormatCD(rightSecs), clockColor(rightSecs, tenths)
	if s.cfg.UI.WarnRed {
		col, altColor, leftColor, rightColor = warnTint(col), warnTint(altColor), warnTint(leftColor), warnTint(rightColor)
	}
	warnNow := len(secs) > 0 && secs[0] > 0 && timerapp.DisplayTenths(secs[0]) <= tenths
	if warnNow && !s.warnLatched && s.cfg.UI.WarnSound {
		go playWarnSound(s.cfg.UI.WarnSoundFile)
	}
	s.warnLatched = warnNow
	miniText, miniCaption := s.miniTextLocked(txt, altText, leftText, rightText, dual), s.miniSideTextLocked()
	same := s.lastCD == txt && s.lastEventText == eventText && s.lastClockColor == col && s.lastDual == dual && s.lastAlt == altText && s.lastAltColor == altColor && s.lastLeftBoth == leftText && s.lastRightBoth == rightText && s.lastLeftColor == leftColor && s.lastRightColor == rightColor && s.lastMiniDisplay == miniText && s.lastMiniCaption == miniCaption
	trace := s.traceFrame
	if same && (trace.id == 0 || trace == s.traceClock) {
		// The applied trace already recorded this exact UI state (first write wins).
		s.mu.Unlock()
		return
	}
	leftEvent, rightEvent := s.visibleEventSerials()
	var replay diagnostics.ReplayUIState
	if trace.recorder != nil && trace.id != 0 {
		opponentSide := ""
		opponentNinja := ""
		switch s.side {
		case "left":
			opponentSide, opponentNinja = "right", s.rightNinja
		case "right":
			opponentSide, opponentNinja = "left", s.leftNinja
		}
		replay = diagnostics.ReplayUIState{FrameID: trace.id,
			PlayerSide: s.side, OpponentSide: opponentSide, OpponentNinja: opponentNinja,
			PrimaryText: txt, AlternateText: altText, EventText: eventText,
			LeftEventCount: s.left.EventCount(), RightEventCount: s.right.EventCount()}
	}
	s.lastCD, s.lastEventText, s.lastClockColor = txt, eventText, col
	s.lastDual, s.lastAlt, s.lastAltColor = dual, altText, altColor
	s.lastLeftBoth, s.lastRightBoth = leftText, rightText
	s.lastLeftColor, s.lastRightColor = leftColor, rightColor
	s.lastMiniDisplay, s.lastMiniCaption = miniText, miniCaption
	update := &clockUpdate{revision: atomic.AddUint64(&s.clockRevision, 1), trace: trace,
		leftEvent: leftEvent, rightEvent: rightEvent, txt: txt, eventText: eventText, col: col,
		dual: dual, altText: altText, altColor: altColor,
		leftText: leftText, rightText: rightText, leftColor: leftColor, rightColor: rightColor,
		miniText: miniText, miniCaption: miniCaption,
		scale: s.cfg.UI.FontScale}
	// Offer under s.mu so the coalescer always holds the highest revision;
	// Offer is only atomic stores.
	schedule := s.clockPending.Offer(update)
	s.mu.Unlock()
	if replay.FrameID != 0 {
		// The recorder has its own locks; keep it off the session lock.
		replay.PreparedAt = time.Now()
		trace.recorder.RecordReplayUIState(replay)
	}
	trace.mark("queued", time.Now())
	if schedule {
		postUI(s.applyPendingClock)
	}
}

// applyPendingClock runs on the Fyne thread and applies only the newest
// prepared clock update.
func (s *session) applyPendingClock() {
	u := s.clockPending.Take()
	if u == nil || s.stopped() {
		return
	}
	if atomic.LoadUint64(&s.clockRevision) != u.revision {
		return
	}
	trace := u.trace
	// Both-side labels track the clocks even while hidden, so turning the
	// option on never shows a stale value until the next change. Showing the
	// box refreshes its children; a change made while hidden is also redrawn
	// on the first update after it becomes visible.
	if s.bothSideBox != nil {
		visible := s.bothSideBox.Visible()
		s.leftBothDirty = applyClockText(s.leftBothCD, u.leftText, u.leftColor, visible, s.leftBothDirty)
		s.rightBothDirty = applyClockText(s.rightBothCD, u.rightText, u.rightColor, visible, s.rightBothDirty)
	}
	clockSize := s.cd.MinSize()
	layoutChanged := false
	if s.alternateBox != nil {
		layoutChanged = s.alternateBox.Visible() != u.dual || s.altCD.Text != u.altText
		if u.dual {
			s.primaryLabel.Show()
			s.alternateBox.Show()
			s.cd.TextSize = overlayTextSize(32, u.scale)
		} else {
			s.primaryLabel.Hide()
			s.alternateBox.Hide()
			s.cd.TextSize = overlayTextSize(44, u.scale)
		}
		s.altDirty = applyClockText(s.altCD, u.altText, u.altColor, u.dual, s.altDirty)
	}
	var badgeSize fyne.Size
	if s.eventTag != nil {
		badgeSize = s.eventTag.MinSize()
	}
	if s.cd.Text != u.txt || s.cd.Color != u.col {
		s.cd.Text = u.txt
		s.cd.Color = u.col
		refreshUI(s.cd)
	}
	if s.accent != nil {
		both := s.bothSideBox != nil && s.bothSideBox.Visible()
		if accent := stripeColor(u, both); s.accent.FillColor != accent {
			s.accent.FillColor = accent
			refreshUI(s.accent)
		}
	}
	if s.eventTag != nil && s.eventTag.Text != u.eventText {
		s.eventTag.Text = u.eventText
		refreshUI(s.eventTag)
	}
	if s.miniWin != nil {
		s.applyDetachedMiniClockText(u.miniCaption, u.miniText, u.col)
	}
	// canvas.Text.Refresh repaints but does not reflow the neighboring badge.
	// Going from "—" to a multi-digit clock must also recompute its row layout.
	if s.overlay != nil && (layoutChanged || s.cd.MinSize() != clockSize || (s.eventTag != nil && s.eventTag.MinSize() != badgeSize)) {
		refreshUI(s.overlay)
		s.fitOverlayWindow()
	}
	if trace.recorder != nil && trace.id != 0 {
		trace.recorder.CarryEvents(trace.id, u.leftEvent, u.rightEvent)
	}
	s.traceApplied(trace, false)
}

// stripeColor is the state stripe beside the clock: the running countdown's
// colour (cyan, or amber in the last 3 s), otherwise the neutral border.
func stripeColor(u *clockUpdate, both bool) color.NRGBA {
	if both {
		for _, warn := range []color.NRGBA{clockAlert, clockWarn} {
			if u.leftColor == warn || u.rightColor == warn {
				return warn
			}
		}
		if u.leftColor == clockLive || u.rightColor == clockLive {
			return clockLive
		}
		return panelBorder
	}
	if u.col == clockIdle {
		return panelBorder
	}
	return u.col
}

// applyClockText stores a clock label's text and colour and refreshes it only
// when it is visible and differs from what it last drew. It returns whether a
// change is still waiting to be drawn because the label is hidden.
func applyClockText(t *canvas.Text, text string, col color.NRGBA, visible, dirty bool) bool {
	if t.Text != text || t.Color != col {
		t.Text, t.Color = text, col
		dirty = true
	}
	if dirty && visible {
		refreshUI(t)
		return false
	}
	return dirty
}

// overlayPost is everything a posted overlay closure applies or that the open
// diagnostics label reads. An identical post would only repeat the same work.
type overlayPost struct {
	label, info, textStatus string
	col                     color.NRGBA
	trace                   traceRef
	status, textError       string
	rawTextStatus           string
	diagnosticError         string
	captureLost             bool
}

func (s *session) refreshOverlay() {
	if s.stopped() || s.tag == nil {
		return
	}
	// A recorder's live counters and finalization only reach the diagnostics
	// label through this closure, so keep posting every frame while one exists.
	s.diagnosticMu.Lock()
	diagnosing := s.diagnosticLast != nil
	diagnosticError := s.diagnosticError
	s.diagnosticMu.Unlock()
	s.mu.Lock()
	side := s.side
	trainingNeedsSide := s.scene == "fight" && s.layoutProfile == "camp" && !manualSide(side)
	ninjaName := s.opponentNinja()
	if strings.TrimSpace(s.cfg.UI.NinjaQuery) == "" && (s.hold || s.captureLost || !s.fighting) {
		ninjaName = ""
	}
	recentName, needsRecheck := s.recentOpponentDisplay()
	candidate := ""
	if side == "left" {
		candidate = s.rightNinjaCandidate
	} else if side == "right" {
		candidate = s.leftNinjaCandidate
	}
	info := s.statusLine()
	textStatus := s.textStatusText()
	trace := s.traceFrame
	label := "对面·待认边"
	if trainingNeedsSide {
		label = "训练场·请选我方边"
	}
	col := tagIdle
	switch side {
	case "left":
		label, col = "对面·右", tagMine
	case "right":
		label, col = "对面·左", tagMine
	}
	if manualSide(side) && ninjaName != "" {
		label += " · " + ninja.ShortLabel(ninjaName)
	} else if manualSide(side) && recentName != "" {
		label += " · " + ninja.ShortLabel(recentName)
		if needsRecheck {
			label += "（待复核）"
		}
	} else if manualSide(side) {
		if candidate != "" {
			label += " · " + ninja.ShortLabel(candidate) + "（待确认）"
		} else {
			label += " · 忍者未确认"
		}
	}
	post := overlayPost{label: label, info: info, textStatus: textStatus, col: col, trace: trace,
		status: s.status, textError: s.textError, rawTextStatus: s.textStatus,
		diagnosticError: diagnosticError, captureLost: s.captureLost}
	// The newest posted closure always applies (its revision is the latest),
	// so a frame equal to it, including its trace, would repeat that work.
	if !diagnosing && s.overlayPostOK && post == s.overlayPosted {
		s.mu.Unlock()
		trace.mark("queued", time.Now())
		s.refreshClock()
		return
	}
	s.overlayPosted, s.overlayPostOK = post, true
	revision := atomic.AddUint64(&s.overlayRevision, 1)
	s.mu.Unlock()
	trace.mark("queued", time.Now())
	postUI(func() {
		if s.stopped() {
			return
		}
		if atomic.LoadUint64(&s.overlayRevision) != revision {
			return
		}
		layoutChanged := s.tag.Text != label || (s.info != nil && s.info.Text != info)
		if s.textStatusLabel != nil && s.textStatusLabel.Text != textStatus {
			s.textStatusLabel.SetText(textStatus)
		}
		if s.tag.Text != label || s.tag.Color != col {
			s.tag.Text = label
			s.tag.Color = col
			refreshUI(s.tag)
		}
		if s.info != nil && s.info.Text != info {
			s.info.Text = info
			refreshUI(s.info)
		}
		if layoutChanged && s.overlay != nil {
			refreshUI(s.overlay)
			s.fitOverlayWindow()
		}
		s.traceApplied(trace, true)
		s.refreshDiagnosticLabel()
	})
	s.refreshClock()
	s.syncSubTimerOpponent()
}

func (s *session) statusLine() string {
	scene := s.scene
	mode := "等待"
	switch {
	case s.captureLost:
		mode = "采集异常"
	case s.holdFreeze:
		mode = "画面切换"
	case s.hold:
		mode = "待识别"
	case s.fighting:
		mode = "对局"
	}
	name := sceneName(scene)
	if s.captureLost {
		name = "等待画面"
	} else if s.hold && scene == "" {
		name = "画面未识别"
	}
	if !s.captureLost && scene == "fight" && s.layoutProfile == "camp" {
		name = "训练场"
	}
	if !s.captureLost && s.fighting && s.hold && (scene == "" || scene == "blank" || scene == "fight") {
		// The match is still open, but this animation cannot supply bean
		// observations. Expose that distinction rather than implying exit.
		switch s.layoutProfile {
		case "duel":
			name, mode = "决斗场", "画面遮挡"
		case "camp":
			name, mode = "训练场", "画面遮挡"
		}
	}
	line := fmt.Sprintf("%s · %s  豆 左%s/右%s", name, mode,
		s.visibleReady(true), s.visibleReady(false))
	return line
}

func (s *session) expectedSlots(left bool) int {
	n := s.rightSlots
	if left {
		n = s.leftSlots
	}
	if n == 4 || n == 6 {
		return n
	}
	return s.cfg.Layout.BeadsPerSide
}

func (s *session) updateHUD(f frame.Frame) {
	if s.layoutProfile != "" && f.LayoutProfile != "" && s.layoutProfile != f.LayoutProfile {
		s.ninjaDisplays = [2]ninjaDisplay{}
	}
	s.updateNinjaDisplay(f)
	left, right := f.Slots(true, s.cfg.Layout.BeadsPerSide), f.Slots(false, s.cfg.Layout.BeadsPerSide)
	if s.leftSlots != 0 && s.leftSlots != left {
		s.left.ResyncObservation()
	}
	if s.rightSlots != 0 && s.rightSlots != right {
		s.right.ResyncObservation()
	}
	s.leftSlots, s.rightSlots = left, right
	s.leftNinja, s.rightNinja = f.LeftNinja, f.RightNinja
	s.leftNinjaCandidate, s.rightNinjaCandidate = f.LeftNinjaCandidate, f.RightNinjaCandidate
}

func (s *session) visibleReady(left bool) string {
	if !sideObservable(s.beads, left) || len(sideBeads(s.beads, left)) != s.expectedSlots(left) {
		return "?"
	}
	count := fmt.Sprint(readyCount(sideBeads(s.beads, left)))
	if s.expectedSlots(true) == 6 || s.expectedSlots(false) == 6 {
		return fmt.Sprintf("%s/%d", count, s.expectedSlots(left))
	}
	return count
}

func sceneName(scene string) string {
	switch scene {
	case "fight":
		return "决斗场"
	case "lobby":
		return "大厅"
	case "result":
		return "结算"
	case "vs":
		return "VS"
	case "queue":
		return "匹配"
	case "pick":
		return "选人"
	case "ban":
		return "禁用忍者"
	case "blank":
		return "画面遮挡"
	case "unsupported-resolution":
		return "画面比例未校准"
	case "":
		return "未知"
	default:
		return scene
	}
}

func countReady(beads []frame.Bead) (lc, rc int) {
	for _, b := range beads {
		if b.Unknown || b.Dark || len(b.Label) == 0 {
			continue
		}
		if !b.Lit && !b.Gold {
			continue
		}
		if b.Label[0] == 'R' {
			rc++
		} else {
			lc++
		}
	}
	return
}

func (s *session) debugf(format string, args ...any) {
	if !s.cfg.DebugOn() {
		return
	}
	fmt.Fprintf(os.Stderr, "[timer] "+format+"\n", args...)
}

func splitNames(s string) []string {
	s = strings.ReplaceAll(s, "，", ",")
	s = strings.ReplaceAll(s, "、", ",")
	s = strings.ReplaceAll(s, " ", ",")
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		n := identity.NormalizeName(p)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func (s *session) updateFeeds() *updates.FeedService {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updateService == nil {
		s.updateService = updates.NewFeedService(updates.NewClientForSource(updates.Source(s.cfg.UI.UpdateSource)))
	}
	return s.updateService
}

func (s *session) setUpdateSource(source updates.Source) error {
	if !source.Valid() {
		return fmt.Errorf("无效更新源 %q", source)
	}
	s.mu.Lock()
	if s.cfg.UI.UpdateSource == string(source) {
		s.mu.Unlock()
		return nil
	}
	oldService, oldCancel := s.updateService, s.updateCancel
	s.cfg.UI.UpdateSource, s.updateService, s.updateCancel = string(source), nil, nil
	s.updateFeed, s.updateNotice = updates.Feed{}, ""
	snapshot := s.settingsSnapshotLocked()
	s.mu.Unlock()
	err := snapshot.Save()
	if oldCancel != nil {
		oldCancel()
	}
	if oldService != nil {
		oldService.Close()
	}
	// The old source's "发现新版本" notice no longer applies.
	if s.updateButton != nil {
		s.updateButton.Hide()
		s.fitOverlayWindow()
	}
	if err == nil {
		s.startAutomaticUpdateChecks()
	}
	return err
}

func (s *session) startAutomaticUpdateChecks() {
	s.mu.Lock()
	if !s.cfg.UI.AutoCheckUpdates || !updates.IsReleaseVersion(buildinfo.Version) || s.updateCancel != nil || s.stopOnceDoneLocked() {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.updateCancel = cancel
	service := s.updateService
	if service == nil {
		service = updates.NewFeedService(updates.NewClientForSource(updates.Source(s.cfg.UI.UpdateSource)))
		s.updateService = service
	}
	s.mu.Unlock()
	go updates.Monitor{
		Checker:      service,
		LocalVersion: buildinfo.Version,
		OnResult: func(result updates.MonitorResult) {
			s.handleAutomaticUpdateResult(result)
		},
	}.Run(ctx)
}

func (s *session) stopAutomaticUpdateChecks() {
	s.mu.Lock()
	cancel := s.updateCancel
	s.updateCancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// stopOnceDoneLocked is intentionally cheap. The channel closes before this
// check can race with a UI option change, so no new monitor survives shutdown.
func (s *session) stopOnceDoneLocked() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *session) handleAutomaticUpdateResult(result updates.MonitorResult) {
	if result.Err != nil || !result.Notify || s.stopped() {
		return
	}
	s.mu.Lock()
	selected := updates.Source(s.cfg.UI.UpdateSource)
	s.mu.Unlock()
	if result.Feed.Latest.UpdateSource() != selected {
		return
	}
	fyne.Do(func() {
		if s.stopped() || s.updateButton == nil {
			return
		}
		s.mu.Lock()
		if s.updateNotice == result.Feed.Latest.Tag {
			s.mu.Unlock()
			return
		}
		s.updateFeed = result.Feed
		s.updateNotice = result.Feed.Latest.Tag
		s.mu.Unlock()
		s.updateButton.SetText("发现新版本 " + result.Feed.Latest.Tag)
		s.updateButton.Show()
		if s.overlay != nil {
			s.overlay.Refresh()
		}
		s.fitOverlayWindow()
	})
}

// addToggleMiniShortcut binds Ctrl+M on one window; the settings promise it
// works from every timer window, including the settings window.
func addToggleMiniShortcut(w fyne.Window, s *session) {
	w.Canvas().AddShortcut(&desktop.CustomShortcut{KeyName: fyne.KeyM, Modifier: fyne.KeyModifierControl},
		func(fyne.Shortcut) { s.toggleMini() })
}

func (s *session) applyInitialWindowAppearance() {
	s.mu.Lock()
	opacity, top, mini := s.effectiveOpacityLocked(), s.topmost, s.miniMode
	s.mu.Unlock()
	if mini {
		s.restoreMiniPosition()
		s.applyMiniWindowState()
		return
	}
	s.restoreWindowPosition()
	if opacity < 1 {
		if err := s.nativeOverlayOpacity(opacity); err != nil {
			s.mu.Lock()
			s.appearanceError = "窗口透明度未应用：" + err.Error()
			s.mu.Unlock()
			s.debugf("apply window opacity: %v", err)
		}
	}
	if top {
		s.applyFullTopmost()
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
