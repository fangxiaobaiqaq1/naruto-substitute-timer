package neural

import (
	"fmt"
	"image"
	"io"
	"math"
	"sync"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/engine"
)

// EngineStatus is an immutable snapshot of the production AI engine state
// shown in the Settings UI and support diagnostics.
type EngineStatus struct {
	Enabled         bool
	RequestedDevice string // "gpu", "hybrid", "cpu"
	ActiveProvider  string // "directml", "hybrid", "cpu", "classic", "unavailable"
	GPUName         string
	M0Provider      string
	M1Provider      string
	M3Provider      string
	HasDirectML     bool
	ModelsAvailable bool
	ModelVersion    string
	ModelBuiltin    bool
	HasM0           bool
	HasM1           bool
	HasM3           bool
	M0LatencyMS     float64
	M1LatencyMS     float64
	M3LatencyMS     float64
	ModalGatedCount uint64
	LastError       string
}

const (
	defaultM0Interval        = 100 * time.Millisecond
	defaultM3SettledInterval = 2 * time.Second
)

// Engine is the v0.4.0 production hybrid AI engine decorator.
// It wraps the classic engine (which provides layout geometry, region calibration,
// round-opening markers, VS account recognition, and pure-code fallback) and uses
// local ONNX models (M0 scene/modal gate + M1 192x64 beads + M3 calibrated avatars)
// to drive the live substitute timer whenever AI mode is enabled.
type Engine struct {
	inner      engine.Engine
	newBackend func(deviceMode string) ShadowBackend

	inferMu   sync.Mutex // serializes inference, reusable crop buffers, and backend lifecycle swaps
	backend   ShadowBackend
	scScratch []byte
	lbScratch []byte
	rbScratch []byte
	laScratch []byte
	raScratch []byte

	mu               sync.Mutex
	closed           bool
	aiEnabled        bool
	deviceMode       string
	pendingReanalyze bool
	backendInfo      BackendInfo
	lastProfile      string
	lastM0At         time.Time
	lastModalGated   bool
	lastM3At         time.Time
	cachedLeftName   string
	cachedRightName  string
	m0LatencyMS      float64
	m1LatencyMS      float64
	m3LatencyMS      float64
	modalGatedCount  uint64
	lastError        string
}

// NewProductionEngine creates a production AI engine wrapping inner.
// Pass executablePath to discover models/ next to the binary; deviceMode is
// "gpu", "hybrid", or "cpu".
func NewProductionEngine(inner engine.Engine, executablePath string, aiEnabled bool, deviceMode string) *Engine {
	return NewProductionEngineWithFactory(inner, aiEnabled, deviceMode, func(mode string) ShadowBackend {
		return NewLocalBackend(executablePath, mode)
	})
}

// NewProductionEngineWithFactory constructs Engine with a custom backend factory (used in tests).
func NewProductionEngineWithFactory(inner engine.Engine, aiEnabled bool, deviceMode string, factory func(deviceMode string) ShadowBackend) *Engine {
	mode := NormalizeDeviceMode(deviceMode)
	e := &Engine{
		inner:      inner,
		newBackend: factory,
		aiEnabled:  aiEnabled,
		deviceMode: mode,
	}
	if factory != nil {
		b := factory(mode)
		if b != nil {
			info := b.Info()
			e.backendInfo = info
			if aiEnabled && info.Available {
				e.backend = b
			} else {
				_ = b.Close()
			}
		}
	}
	return e
}

// Analyze implements engine.Engine.
func (e *Engine) Analyze(img *image.RGBA) engine.Result {
	return e.AnalyzeAt(img, time.Now())
}

// AnalyzeAt implements engine.TimedEngine.
func (e *Engine) AnalyzeAt(img *image.RGBA, at time.Time) engine.Result {
	if at.IsZero() {
		at = time.Now()
	}
	var res engine.Result
	if timed, ok := e.inner.(engine.TimedEngine); ok {
		res = timed.AnalyzeAt(img, at)
	} else if e.inner != nil {
		res = e.inner.Analyze(img)
	}

	e.mu.Lock()
	e.pendingReanalyze = false
	enabled := e.aiEnabled && !e.closed
	aiActive := enabled && e.backend != nil && e.backendInfo.Available
	e.mu.Unlock()
	if skipper, ok := e.inner.(interface{ SetSkipClassicAvatars(bool) }); ok {
		skipper.SetSkipClassicAvatars(aiActive)
	}
	if !enabled || img == nil {
		return res
	}

	// Only run neural HUD models on active fighting frames or Gated fight-continuity
	// holds (Scene=="fight" with established camp/duel profile where the classic
	// grayscale template dipped and classic RGB couldn't verify special/energy-bar
	// beads). Clear cached identity on explicit non-fight pages so the next match
	// starts fresh with instant M3.
	continuityRescue := false
	if !res.Fighting || res.Uncertain {
		canRescue := res.Scene == "fight" && (res.LayoutProfile == "camp" || res.LayoutProfile == "duel")
		if !canRescue {
			if !res.Fighting {
				e.resetFightCache()
			}
			return res
		}
		continuityRescue = true
	}

	e.inferMu.Lock()
	defer e.inferMu.Unlock()

	e.mu.Lock()
	if !e.aiEnabled || e.closed {
		e.mu.Unlock()
		return res
	}
	if e.backend == nil && e.newBackend != nil {
		b := e.newBackend(e.deviceMode)
		if b != nil {
			info := b.Info()
			e.backendInfo = info
			if info.Available {
				e.backend = b
			} else {
				_ = b.Close()
			}
		}
	}
	backend := e.backend
	if backend == nil {
		e.mu.Unlock()
		return res
	}
	info := backend.Info()
	if !info.Available {
		e.backendInfo = info
		e.mu.Unlock()
		return res
	}
	if res.LayoutProfile != "" && e.lastProfile != "" && res.LayoutProfile != e.lastProfile {
		e.lastM0At = time.Time{}
		e.lastModalGated = false
		e.lastM3At = time.Time{}
		e.cachedLeftName = ""
		e.cachedRightName = ""
	}
	if res.LayoutProfile != "" {
		e.lastProfile = res.LayoutProfile
	}
	if res.RoundOpening {
		e.lastM0At = time.Time{}
		e.lastModalGated = false
		e.lastM3At = time.Time{}
		e.cachedLeftName = ""
		e.cachedRightName = ""
	}
	// Smart M0 cadence: run immediately on fight entry, round opening, continuity
	// rescue, while modal-gated, or every 100ms during steady combat. If skipped
	// and M1 later sees an unsafe/obscured strip, we immediately verify with M0.
	runM0 := info.HasM0 && (continuityRescue || e.lastM0At.IsZero() || e.lastModalGated || at.Sub(e.lastM0At) >= defaultM0Interval)
	m3Interval := defaultM3Interval
	if e.cachedLeftName != "" && e.cachedRightName != "" {
		m3Interval = defaultM3SettledInterval
	}
	runM3 := info.HasM3 && (e.lastM3At.IsZero() || at.Sub(e.lastM3At) >= m3Interval)
	e.mu.Unlock()

	rois := ResolveFrameROIs(img, res.Geometry)
	var req InferRequest
	if runM0 {
		e.scScratch = CropRGBUint8Into(e.scScratch, img, img.Bounds(), SceneInputWidth, SceneInputHeight, false, nil)
		req.SceneRGB = e.scScratch
	}
	if info.HasM1 {
		if !rois.LeftBeadRect.Empty() {
			e.lbScratch = CropRGBUint8Into(e.lbScratch, img, rois.LeftBeadRect, BeadInputWidth, BeadInputHeight, false, nil)
			req.LeftBeadRGB = e.lbScratch
		}
		if !rois.RightBeadRect.Empty() {
			e.rbScratch = CropRGBUint8Into(e.rbScratch, img, rois.RightBeadRect, BeadInputWidth, BeadInputHeight, true, nil)
			req.RightBeadRGB = e.rbScratch
		}
	}
	if runM3 {
		if !rois.LeftAvatarRect.Empty() {
			e.laScratch = CropRGBUint8Into(e.laScratch, img, rois.LeftAvatarRect, 64, 64, false, nil)
			req.LeftAvatarRGB = e.laScratch
		}
		if !rois.RightAvatarRect.Empty() {
			e.raScratch = CropRGBUint8Into(e.raScratch, img, rois.RightAvatarRect, 64, 64, false, nil)
			req.RightAvatarRGB = e.raScratch
		}
	}
	if len(req.SceneRGB) == 0 && len(req.LeftBeadRGB) == 0 && len(req.RightBeadRGB) == 0 && len(req.LeftAvatarRGB) == 0 && len(req.RightAvatarRGB) == 0 {
		return res
	}

	resp, err := backend.Infer(req)
	updatedInfo := backend.Info()
	if err != nil {
		e.mu.Lock()
		e.backendInfo = updatedInfo
		e.lastError = err.Error()
		e.mu.Unlock()
		return res
	}

	// Zero-delay modal safety guarantee: if M0 was skipped on this steady frame
	// and M1 saw an unsafe/obscured strip (e.g. a popup just covered the HUD),
	// immediately verify with M0 on the same frame before emitting beads.
	if !runM0 && info.HasM0 && ((resp.HasLeftBead && !resp.LeftBead.Safe) || (resp.HasRightBead && !resp.RightBead.Safe)) {
		e.scScratch = CropRGBUint8Into(e.scScratch, img, img.Bounds(), SceneInputWidth, SceneInputHeight, false, nil)
		if m0Resp, m0Err := backend.Infer(InferRequest{SceneRGB: e.scScratch}); m0Err == nil && m0Resp.HasScene {
			runM0 = true
			resp.HasScene = true
			resp.Scene = m0Resp.Scene
			resp.M0LatencyMS = m0Resp.M0LatencyMS
		}
	}

	e.mu.Lock()
	e.backendInfo = updatedInfo
	e.lastError = resp.Error
	if resp.M0LatencyMS > 0 {
		e.m0LatencyMS = resp.M0LatencyMS
	}
	if resp.M1LatencyMS > 0 {
		e.m1LatencyMS = resp.M1LatencyMS
	}
	if resp.M3LatencyMS > 0 {
		e.m3LatencyMS = resp.M3LatencyMS
	}

	// 1. M0 modal/scene gate: hold timer cleanly on blocking overlays (Change-Ninja,
	// Resource Loading, Pause dialog, KO/Result) and trigger immediate M3 on resume.
	if resp.HasScene {
		e.lastM0At = at
		if resp.Scene.FightProb < defaultM0MinFightProb {
			e.lastModalGated = true
			e.modalGatedCount++
			e.lastM3At = time.Time{}
			e.cachedLeftName = ""
			e.cachedRightName = ""
			e.mu.Unlock()
			res.Uncertain = true
			res.Beads = nil
			res.Name = formatAIEngineName(resp.Provider, updatedInfo.Provider)
			return res
		}
		e.lastModalGated = false
	}

	// Continuity rescue requires BOTH current-frame M0 fight confirmation AND
	// bilateral safe M1 beads (AI equivalent of Gated.supportsCurrent). If either
	// fails, keep the frame safely held without inventing bead counts.
	if continuityRescue {
		m0Confirmed := resp.HasScene && resp.Scene.FightProb >= defaultM0MinFightProb
		bilateralSafe := resp.HasLeftBead && resp.LeftBead.Safe && resp.HasRightBead && resp.RightBead.Safe
		if !m0Confirmed || !bilateralSafe {
			e.mu.Unlock()
			res.Fighting = false
			res.Uncertain = true
			res.Name = formatAIEngineName(resp.Provider, updatedInfo.Provider)
			return res
		}
		res.Fighting = true
		res.Uncertain = false
	}

	// 2. M3 calibrated avatar recognition (0.76 / 0.12).
	if runM3 {
		e.lastM3At = at
		if resp.HasLeftAvatar {
			if resp.LeftAvatar.Matched {
				e.cachedLeftName = resp.LeftAvatar.Entry.Name
			} else {
				e.cachedLeftName = ""
			}
		}
		if resp.HasRightAvatar {
			if resp.RightAvatar.Matched {
				e.cachedRightName = resp.RightAvatar.Entry.Name
			} else {
				e.cachedRightName = ""
			}
		}
	}
	leftM3 := e.cachedLeftName
	rightM3 := e.cachedRightName
	e.mu.Unlock()

	if leftM3 != "" {
		res.LeftNinja = leftM3
	}
	if rightM3 != "" {
		res.RightNinja = rightM3
	}

	// 3. M1 192x64 BeadNetV3 bead counts (strict safety boundary + 4/6-slot support).
	if resp.HasLeftBead || resp.HasRightBead {
		var aiBeads []engine.BeadInfo
		if resp.HasLeftBead {
			slots, sideBeads := beadPredictionToInfos(resp.LeftBead, rois.LeftBeadRect, true, fallbackSlotCount(res.LeftSlots))
			res.LeftSlots = slots
			aiBeads = append(aiBeads, sideBeads...)
		} else {
			aiBeads = append(aiBeads, filterSideBeads(res.Beads, 'L')...)
		}
		if resp.HasRightBead {
			slots, sideBeads := beadPredictionToInfos(resp.RightBead, rois.RightBeadRect, false, fallbackSlotCount(res.RightSlots))
			res.RightSlots = slots
			aiBeads = append(aiBeads, sideBeads...)
		} else {
			aiBeads = append(aiBeads, filterSideBeads(res.Beads, 'R')...)
		}
		res.Beads = aiBeads
	}

	res.Name = formatAIEngineName(resp.Provider, updatedInfo.Provider)
	return res
}

func (e *Engine) resetFightCache() {
	e.mu.Lock()
	e.lastM0At = time.Time{}
	e.lastModalGated = false
	e.lastM3At = time.Time{}
	e.cachedLeftName = ""
	e.cachedRightName = ""
	e.mu.Unlock()
}

// SetAIEnabled switches live between AI mode and pure-code mode without restarting.
func (e *Engine) SetAIEnabled(on bool) {
	e.inferMu.Lock()
	defer e.inferMu.Unlock()

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.aiEnabled = on
	e.pendingReanalyze = true
	e.lastM3At = time.Time{}
	e.cachedLeftName = ""
	e.cachedRightName = ""
	if !on {
		old := e.backend
		e.backend = nil
		e.lastError = ""
		e.mu.Unlock()
		if skipper, ok := e.inner.(interface{ SetSkipClassicAvatars(bool) }); ok {
			skipper.SetSkipClassicAvatars(false)
		}
		if old != nil {
			_ = old.Close()
		}
		return
	}
	needCreate := e.backend == nil && e.newBackend != nil
	mode := e.deviceMode
	e.mu.Unlock()

	if needCreate {
		b := e.newBackend(mode)
		if b != nil {
			info := b.Info()
			e.mu.Lock()
			e.backendInfo = info
			if e.aiEnabled && !e.closed && info.Available {
				e.backend = b
			} else {
				_ = b.Close()
			}
			e.mu.Unlock()
		}
	}
}

// SetAIDevice switches the ONNX execution device ("gpu", "hybrid", or "cpu") live.
func (e *Engine) SetAIDevice(mode string) {
	mode = NormalizeDeviceMode(mode)
	e.inferMu.Lock()
	defer e.inferMu.Unlock()

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	if e.deviceMode == mode && (e.backend != nil || !e.aiEnabled) {
		e.mu.Unlock()
		return
	}
	e.deviceMode = mode
	e.pendingReanalyze = true
	old := e.backend
	e.backend = nil
	e.lastError = ""
	e.lastM3At = time.Time{}
	enabled := e.aiEnabled
	factory := e.newBackend
	e.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	if factory != nil {
		b := factory(mode)
		if b != nil {
			info := b.Info()
			e.mu.Lock()
			e.backendInfo = info
			if enabled && !e.closed && info.Available {
				e.backend = b
			} else {
				_ = b.Close()
			}
			e.mu.Unlock()
		}
	}
}

// ReloadModels hot-reloads the AI inference backend from the currently activated
// model version (active.json or built-in baseline) without restarting the app.
// If an external OTA model version fails to load, it automatically rolls back to
// the built-in baseline model so recognition keeps working safely.
func (e *Engine) ReloadModels() EngineStatus {
	e.inferMu.Lock()
	defer e.inferMu.Unlock()

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return e.AIStatus()
	}
	old := e.backend
	e.backend = nil
	e.pendingReanalyze = true
	e.lastError = ""
	e.lastM0At = time.Time{}
	e.lastModalGated = false
	e.lastM3At = time.Time{}
	e.cachedLeftName = ""
	e.cachedRightName = ""
	enabled := e.aiEnabled
	mode := e.deviceMode
	factory := e.newBackend
	e.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	if factory != nil {
		b := factory(mode)
		if b != nil {
			info := b.Info()
			if !info.Available && !info.ModelBuiltin {
				_ = b.Close()
				// Automatic safety rollback to built-in baseline model.
				_ = ActivateModelVersion(BuiltinModelLabel)
				if fallback := factory(mode); fallback != nil {
					fbInfo := fallback.Info()
					if fbInfo.Error == "" && info.Error != "" {
						fbInfo.Error = "已自动回退内置模型：" + info.Error
					}
					b = fallback
					info = fbInfo
				}
			}
			e.mu.Lock()
			e.backendInfo = info
			if enabled && !e.closed && info.Available {
				e.backend = b
			} else {
				_ = b.Close()
			}
			e.mu.Unlock()
		}
	}
	return e.AIStatus()
}

// AIStatus returns a non-blocking status snapshot for Settings UI and diagnostics.
func (e *Engine) AIStatus() EngineStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	info := e.backendInfo
	prov := "classic"
	if e.aiEnabled {
		if info.Available {
			prov = info.Provider
		} else {
			prov = "unavailable"
		}
	}
	errMsg := e.lastError
	if errMsg == "" && e.aiEnabled {
		errMsg = info.Error
	}
	modelVer := info.ModelVersion
	modelBuiltin := info.ModelBuiltin
	if modelVer == "" {
		modelVer, modelBuiltin = ActiveModelVersion()
	}
	return EngineStatus{
		Enabled:         e.aiEnabled,
		RequestedDevice: e.deviceMode,
		ActiveProvider:  prov,
		GPUName:         info.GPUName,
		M0Provider:      info.M0Provider,
		M1Provider:      info.M1Provider,
		M3Provider:      info.M3Provider,
		HasDirectML:     info.HasDirectML,
		ModelsAvailable: info.Available,
		ModelVersion:    modelVer,
		ModelBuiltin:    modelBuiltin,
		HasM0:           info.HasM0,
		HasM1:           info.HasM1,
		HasM3:           info.HasM3,
		M0LatencyMS:     e.m0LatencyMS,
		M1LatencyMS:     e.m1LatencyMS,
		M3LatencyMS:     e.m3LatencyMS,
		ModalGatedCount: e.modalGatedCount,
		LastError:       errMsg,
	}
}

// Forwarded controls for hudtext.Engine / Gated / Calibrator compatibility.
func (e *Engine) SetCalibration(c *config.RegionCalibration) {
	if cal, ok := e.inner.(engine.Calibrator); ok {
		cal.SetCalibration(c)
	}
}

func (e *Engine) CalibrationRevision() uint64 {
	if cal, ok := e.inner.(engine.Calibrator); ok {
		return cal.CalibrationRevision()
	}
	return 0
}

func (e *Engine) SetEnabled(on bool) {
	if ctrl, ok := e.inner.(interface{ SetEnabled(bool) }); ok {
		ctrl.SetEnabled(on)
	}
}

func (e *Engine) SetPreMatchSideRecognition(on bool) {
	if ctrl, ok := e.inner.(interface{ SetPreMatchSideRecognition(bool) }); ok {
		ctrl.SetPreMatchSideRecognition(on)
	}
}

func (e *Engine) NeedsAnalysis(at time.Time) bool {
	e.mu.Lock()
	pending := e.pendingReanalyze
	e.mu.Unlock()
	if pending {
		return true
	}
	if checker, ok := e.inner.(interface{ NeedsAnalysis(time.Time) bool }); ok {
		return checker.NeedsAnalysis(at)
	}
	return false
}

func (e *Engine) Close() error {
	e.inferMu.Lock()
	e.mu.Lock()
	e.closed = true
	old := e.backend
	e.backend = nil
	e.mu.Unlock()
	e.inferMu.Unlock()

	var err error
	if old != nil {
		err = old.Close()
	}
	if closer, ok := e.inner.(io.Closer); ok {
		if cerr := closer.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}
	return err
}

// Exact 192x64 normalized slot X centers and energy-bar row Y centers (matching build_m1_v3_data.py).
var (
	slotXNorm = [6]float64{29.0 / 192.0, 56.0 / 192.0, 83.0 / 192.0, 109.0 / 192.0, 136.0 / 192.0, 163.0 / 192.0}
)

func offsetYNorm(offsetPx int) float64 {
	switch offsetPx {
	case 9:
		return 36.0 / 64.0
	case 13:
		return 40.0 / 64.0
	default:
		return 21.0 / 64.0
	}
}

func fallbackSlotCount(n int) int {
	if n == 6 {
		return 6
	}
	return 4
}

func beadPredictionToInfos(pred BeadPrediction, rect image.Rectangle, left bool, fallbackSlots int) (int, []engine.BeadInfo) {
	prefix := "R"
	if left {
		prefix = "L"
	}
	validSlots := pred.Safe && (pred.ActiveSlots == 4 || pred.ActiveSlots == 6)
	slots := fallbackSlotCount(fallbackSlots)
	if validSlots {
		slots = pred.ActiveSlots
	}

	rw := float64(rect.Dx())
	rh := float64(rect.Dy())
	y := rect.Min.Y + int(math.Round(offsetYNorm(pred.EnergyOffset)*rh))
	out := make([]engine.BeadInfo, slots)
	allGold := validSlots && slots == 4 && pred.LitCount == 4
	for k := 0; k < slots; k++ {
		var x int
		if left {
			x = rect.Min.X + int(math.Round(slotXNorm[k]*rw))
		} else {
			x = rect.Max.X - int(math.Round(slotXNorm[k]*rw))
		}
		info := engine.BeadInfo{
			X:     x,
			Y:     y,
			Label: fmt.Sprintf("%s%d", prefix, k+1),
			Conf:  float64(pred.SlotProbs[k]),
		}
		if !validSlots {
			info.Unknown = true
		} else {
			st := pred.Slots[k]
			switch st {
			case BeadLit:
				info.Lit = true
				info.Gold = allGold
			case BeadDark:
				info.Lit = false
			default:
				info.Unknown = true
			}
		}
		out[k] = info
	}
	return slots, out
}

func filterSideBeads(beads []engine.BeadInfo, sideByte byte) []engine.BeadInfo {
	var out []engine.BeadInfo
	for _, b := range beads {
		if len(b.Label) > 0 && b.Label[0] == sideByte {
			out = append(out, b)
		}
	}
	return out
}

func formatAIEngineName(respProv, infoProv string) string {
	p := respProv
	if p == "" {
		p = infoProv
	}
	if p == "" {
		p = "cpu"
	}
	return "ai-" + p
}
