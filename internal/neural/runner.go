package neural

import (
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"narutotimer/internal/engine"
	"narutotimer/internal/frame"
)

const (
	defaultM3Interval       = 500 * time.Millisecond
	defaultM2Interval       = 120 * time.Millisecond // ~8 Hz visual battle detection
	defaultSubDebounce      = 1500 * time.Millisecond
	defaultSubMatchWindow   = 1800 * time.Millisecond
	maxDiffEvents           = 40
	previewRenderMaxWidth   = 560
	defaultM0MinFightProb   = float32(0.42)
	defaultM1MinProb        = float32(0.65)
	defaultM3MinScore       = float32(0.76)
	defaultM3MinMargin      = float32(0.12)
	defaultM2SubScoreThresh   = float32(0.45)
	defaultM2EvtScoreThresh   = float32(0.45)
	defaultM2UnlockedScroll   = float32(0.58)
	defaultSubTemporalBurst   = float32(0.065)
	defaultEvtTemporalBurst   = float32(0.045)
	defaultVSObserveInterval  = 150 * time.Millisecond
)

// ShadowBackend executes one batched M1/M3/M2 inference request.
// On Windows amd64 cgo this talks to the isolated ONNX Runtime subprocess worker;
// in tests or non-Windows hosts a stub or mock backend can be injected.
type ShadowBackend interface {
	Info() BackendInfo
	Infer(req InferRequest) (InferResponse, error)
	Close() error
}

type BackendInfo struct {
	Available   bool
	Provider    string // "directml", "hybrid", "cpu", "unavailable"
	DeviceMode  string // requested mode: "gpu", "hybrid", "cpu"
	GPUName     string // discrete GPU adapter name when DirectML is active
	M0Provider  string // "directml" or "cpu"
	M1Provider  string // "directml" or "cpu"
	M3Provider   string // "directml" or "cpu"
	ModelsDir    string
	ModelVersion string
	ModelBuiltin bool
	HasDirectML  bool
	HasM0       bool
	HasM1       bool
	HasM3       bool
	HasM2       bool
	Error       string
}

type InferRequest struct {
	SceneRGB       []byte // 160x96x3 RGB uint8 (optional, M0 modal/scene gate)
	LeftBeadRGB    []byte // 192x64x3 RGB uint8 (optional)
	RightBeadRGB   []byte // 192x64x3 RGB uint8, already horizontally flipped (optional)
	LeftAvatarRGB  []byte // 64x64x3 RGB uint8 (optional)
	RightAvatarRGB []byte // 64x64x3 RGB uint8 (optional)
	BattleRGB      []byte // 416x416x3 masked RGB uint8 (optional)
}

type InferResponse struct {
	HasScene       bool
	Scene          ScenePrediction
	HasLeftBead    bool
	LeftBead       BeadPrediction
	HasRightBead   bool
	RightBead      BeadPrediction
	HasLeftAvatar  bool
	LeftAvatar     AvatarMatch
	HasRightAvatar bool
	RightAvatar    AvatarMatch
	HasBattle      bool
	BattleHits     []BattleDetection
	M0LatencyMS    float64
	M1LatencyMS    float64
	M3LatencyMS    float64
	M2LatencyMS    float64
	Provider       string
	Error          string
}

// ShadowInput is one fighting frame handed asynchronously to ShadowRunner.
type ShadowInput struct {
	Img                 *image.RGBA
	CapturedAt          time.Time
	FrameSeq            uint64
	Fighting            bool
	Hold                bool
	LayoutProfile       string
	Geometry            [2]engine.SideGeometry
	ClassicLeftLit      int // -1 when unknown
	ClassicRightLit     int // -1 when unknown
	ClassicLeftNinja    string
	ClassicRightNinja   string
	ClassicLeftSubCnt   uint64
	ClassicRightSubCnt  uint64
}

// DiffEvent is one timestamped discrepancy or battle-event trigger shown live in
// the AI Shadow Monitor window and persisted into Replay metadata.
type DiffEvent struct {
	At      time.Time
	Kind    string // "bead_diff", "avatar_diff", "ai_sub", "rule_sub", "ai_event"
	Summary string
}

// LiveStatus is an immutable snapshot read by the UI and Instant Replay.
type LiveStatus struct {
	Enabled         bool
	Backend         BackendInfo
	FramesAnalyzed  uint64
	FramesDropped   uint64
	SourceWidth     int
	SourceHeight    int
	LayoutProfile   string
	ROISource       string
	ROIs            FrameROIs
	UpdatedAt       time.Time
	ClassicLeftLit  int
	ClassicRightLit int
	LeftBead        BeadPrediction
	RightBead       BeadPrediction
	HasLeftBead     bool
	HasRightBead    bool
	LeftBeadDiff    bool
	RightBeadDiff   bool

	ClassicLeftNinja  string
	ClassicRightNinja string
	LeftAvatar        AvatarMatch
	RightAvatar       AvatarMatch
	HasLeftAvatar     bool
	HasRightAvatar    bool
	LeftAvatarDiff    bool
	RightAvatarDiff   bool

	BattleHits      []BattleDetection
	HasScene        bool
	Scene           ScenePrediction
	ModalGatedCount uint64
	M0LatencyMS     float64
	M1LatencyMS     float64
	M3LatencyMS     float64
	M2LatencyMS     float64
	Stats           ShadowStats
	BeadDisagrees   uint64
	AvatarDisagrees uint64
	VisualSubCount     uint64
	ClassicSubCount    uint64
	MatchedSubCount    uint64
	StaticSubFiltered  uint64
	LockedLeftScroll   string // class name e.g. "scroll_dongxue"
	LockedLeftScrollCN string // e.g. "冻雪"
	LockedRightScroll  string
	LockedRightScrollCN string
	HasScrollMatcher   bool
	LastSubDeltaMS     float64
	HasSubDelta        bool
	Events             []DiffEvent
	LastError          string
}

// ShadowRunner asynchronously runs M1/M3/M2 alongside the rule engine using a
// 1-slot latest-frame mailbox so it NEVER stalls or slows down capture/UI.
type ShadowRunner struct {
	backend       ShadowBackend
	scrollMatcher *ScrollIconMatcher

	mu         sync.Mutex
	enabled    bool
	closed     bool
	pending    *ShadowInput
	wake       chan struct{}
	done       chan struct{}
	comparator ShadowComparator

	lastM3At         time.Time
	lastM2At         time.Time
	lastVSAt         time.Time
	lastVisualSubAt  time.Time
	lastClassicSubAt time.Time
	lastPreviewAt    time.Time
	lastEventAt      map[string]time.Time
	prevBattleRGB    []byte
	prevBattleAt     time.Time

	status  LiveStatus
	preview *image.RGBA
	onEvent func()
}

// NewShadowRunner starts a background goroutine backed by backend.
// Pass enabled=true to run shadow inference automatically when backend is available.
func NewShadowRunner(backend ShadowBackend, enabled bool) *ShadowRunner {
	info := BackendInfo{Provider: "unavailable", Error: "未初始化推理后端"}
	if backend != nil {
		info = backend.Info()
	}
	r := &ShadowRunner{
		backend:     backend,
		enabled:     enabled && info.Available,
		wake:        make(chan struct{}, 1),
		done:        make(chan struct{}),
		lastEventAt: make(map[string]time.Time),
		status: LiveStatus{
			Enabled:         enabled && info.Available,
			Backend:         info,
			ClassicLeftLit:  -1,
			ClassicRightLit: -1,
		},
	}
	go r.loop()
	return r
}

func (r *ShadowRunner) SetOnUpdate(fn func()) {
	r.mu.Lock()
	r.onEvent = fn
	r.mu.Unlock()
}

// SetScrollMatcher attaches a pure-Go VS-screen scroll icon matcher (<0.3ms).
func (r *ShadowRunner) SetScrollMatcher(m *ScrollIconMatcher) {
	r.mu.Lock()
	r.scrollMatcher = m
	r.status.HasScrollMatcher = m != nil
	r.mu.Unlock()
}

// ObserveVSFrame inspects a non-fighting VS / ninja-swap frame (<0.3ms pure Go)
// to lock each side's carried scroll before combat resumes.
func (r *ShadowRunner) ObserveVSFrame(img *image.RGBA, capturedAt time.Time) {
	if img == nil {
		return
	}
	if capturedAt.IsZero() {
		capturedAt = time.Now()
	}
	r.mu.Lock()
	m := r.scrollMatcher
	if !r.enabled || r.closed || m == nil {
		r.mu.Unlock()
		return
	}
	// Entering VS resets the previous combat frame so the next fight starts fresh.
	r.prevBattleRGB = nil
	r.prevBattleAt = time.Time{}
	if !r.lastVSAt.IsZero() && capturedAt.Sub(r.lastVSAt) < defaultVSObserveInterval {
		r.mu.Unlock()
		return
	}
	r.lastVSAt = capturedAt
	r.mu.Unlock()

	left, right := m.MatchVSScreen(img)
	if !left.Matched && !right.Matched {
		return
	}

	r.mu.Lock()
	changed := false
	if left.Matched && r.status.LockedLeftScroll != left.Name {
		r.status.LockedLeftScroll = left.Name
		r.status.LockedLeftScrollCN = left.CN
		changed = true
	}
	if right.Matched && r.status.LockedRightScroll != right.Name {
		r.status.LockedRightScroll = right.Name
		r.status.LockedRightScrollCN = right.CN
		changed = true
	}
	if changed {
		lTxt, rTxt := r.status.LockedLeftScrollCN, r.status.LockedRightScrollCN
		if lTxt == "" {
			lTxt = "未知/专属"
		}
		if rTxt == "" {
			rTxt = "未知/专属"
		}
		r.appendEventLocked(DiffEvent{
			At:      capturedAt,
			Kind:    "vs_scroll",
			Summary: fmt.Sprintf("VS 画面锁定秘卷：左=%s · 右=%s", lTxt, rTxt),
		})
	}
	cb := r.onEvent
	r.mu.Unlock()
	if changed && cb != nil {
		cb()
	}
}

func (r *ShadowRunner) SetEnabled(on bool) {
	r.mu.Lock()
	if !r.status.Backend.Available {
		on = false
	}
	r.enabled = on
	r.status.Enabled = on
	cb := r.onEvent
	r.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (r *ShadowRunner) Enabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.enabled
}

// ClearLiveReadout clears per-frame live bead/avatar/battle readouts when
// leaving an active fight (e.g. pause dialog, lobby, pick/ban, VS, result) so
// stale previous-match readouts are never displayed in the UI or stamped onto
// non-fighting Instant Replay frames. Cumulative session stats are preserved.
func (r *ShadowRunner) ClearLiveReadout() {
	r.mu.Lock()
	hadLive := r.status.HasLeftBead || r.status.HasRightBead ||
		r.status.HasLeftAvatar || r.status.HasRightAvatar ||
		len(r.status.BattleHits) > 0 || r.pending != nil
	r.pending = nil
	r.prevBattleRGB = nil
	r.prevBattleAt = time.Time{}
	r.status.HasLeftBead = false
	r.status.HasRightBead = false
	r.status.LeftBead = BeadPrediction{LitCount: -1}
	r.status.RightBead = BeadPrediction{LitCount: -1}
	r.status.LeftBeadDiff = false
	r.status.RightBeadDiff = false
	r.status.ClassicLeftLit = -1
	r.status.ClassicRightLit = -1
	r.status.HasLeftAvatar = false
	r.status.HasRightAvatar = false
	r.status.LeftAvatar = AvatarMatch{}
	r.status.RightAvatar = AvatarMatch{}
	r.status.LeftAvatarDiff = false
	r.status.RightAvatarDiff = false
	r.status.ClassicLeftNinja = ""
	r.status.ClassicRightNinja = ""
	r.status.BattleHits = nil
	cb := r.onEvent
	r.mu.Unlock()
	if hadLive && cb != nil {
		cb()
	}
}

func (r *ShadowRunner) ResetStats() {
	r.mu.Lock()
	r.comparator = ShadowComparator{}
	r.status.Stats = ShadowStats{}
	r.status.FramesAnalyzed = 0
	r.status.FramesDropped = 0
	r.status.ModalGatedCount = 0
	r.status.HasScene = false
	r.status.Scene = ScenePrediction{}
	r.status.BeadDisagrees = 0
	r.status.AvatarDisagrees = 0
	r.status.VisualSubCount = 0
	r.status.ClassicSubCount = 0
	r.status.MatchedSubCount = 0
	r.status.StaticSubFiltered = 0
	r.status.LockedLeftScroll = ""
	r.status.LockedLeftScrollCN = ""
	r.status.LockedRightScroll = ""
	r.status.LockedRightScrollCN = ""
	r.status.HasSubDelta = false
	r.status.LastSubDeltaMS = 0
	r.status.Events = nil
	r.lastVisualSubAt = time.Time{}
	r.lastClassicSubAt = time.Time{}
	r.prevBattleRGB = nil
	r.prevBattleAt = time.Time{}
	cb := r.onEvent
	r.mu.Unlock()
	if cb != nil {
		cb()
	}
}

// Submit offers a frame to the 1-slot async mailbox without blocking capture.
// It makes a shallow pixel copy only when enabled and fighting.
func (r *ShadowRunner) Submit(in ShadowInput) {
	if in.Img == nil || !in.Fighting || in.Hold {
		return
	}
	r.mu.Lock()
	if !r.enabled || r.closed || r.backend == nil {
		r.mu.Unlock()
		return
	}
	if r.pending != nil {
		r.status.FramesDropped++
	}
	cp := in
	cp.Img = cloneRGBA(in.Img)
	r.pending = &cp
	r.mu.Unlock()

	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// RecordClassicSubstitute records a confirmed substitute event from the rule engine
// so we can measure real-time agreement and latency delta against M2 visual hits.
func (r *ShadowRunner) RecordClassicSubstitute(side string, at time.Time, count uint64) {
	if at.IsZero() {
		at = time.Now()
	}
	r.mu.Lock()
	r.status.ClassicSubCount++
	r.lastClassicSubAt = at
	deltaNote := ""
	if !r.lastVisualSubAt.IsZero() {
		delta := at.Sub(r.lastVisualSubAt)
		if delta >= -defaultSubMatchWindow && delta <= defaultSubMatchWindow {
			ms := float64(delta) / float64(time.Millisecond)
			r.status.MatchedSubCount++
			r.status.LastSubDeltaMS = ms
			r.status.HasSubDelta = true
			if ms >= 0 {
				deltaNote = fmt.Sprintf("（AI 视觉早 %.0fms 看到替身）", ms)
			} else {
				deltaNote = fmt.Sprintf("（规则掉豆早 %.0fms 触发）", -ms)
			}
		}
	}
	sideCN := "左侧"
	if side == "right" {
		sideCN = "右侧"
	}
	r.appendEventLocked(DiffEvent{
		At:      at,
		Kind:    "rule_sub",
		Summary: fmt.Sprintf("规则确认 %s第%d次替身 %s", sideCN, count, deltaNote),
	})
	cb := r.onEvent
	r.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (r *ShadowRunner) Snapshot() LiveStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := r.status
	cp.Stats = r.comparator.Snapshot()
	cp.BattleHits = append([]BattleDetection(nil), r.status.BattleHits...)
	cp.Events = append([]DiffEvent(nil), r.status.Events...)
	return cp
}

func (r *ShadowRunner) PreviewImage() *image.RGBA {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.preview
}

// FrameTelemetry builds a compact frame.NeuralShadow snapshot suitable for
// attaching to frame.Frame and Instant Replay (即时回放) annotations.
func (r *ShadowRunner) FrameTelemetry() *frame.NeuralShadow {
	st := r.Snapshot()
	if !st.Enabled || st.FramesAnalyzed == 0 {
		return nil
	}
	if !st.HasLeftBead && !st.HasRightBead && !st.HasLeftAvatar && !st.HasRightAvatar && len(st.BattleHits) == 0 {
		return nil
	}
	hits := make([]frame.NeuralBattleHit, 0, len(st.BattleHits))
	for _, h := range st.BattleHits {
		hits = append(hits, frame.NeuralBattleHit{
			ClassID:  h.ClassID,
			Name:     h.Class.Name,
			CN:       h.Class.CN,
			Group:    h.Class.Group,
			Score:    h.Score,
			Box:      h.Box,
			Cooldown: h.Class.Cooldown,
		})
	}
	lastDiff := ""
	if len(st.Events) > 0 {
		lastDiff = st.Events[0].Summary
	}
	return &frame.NeuralShadow{
		Enabled:         st.Enabled,
		Provider:        st.Backend.Provider,
		EvaluatedAt:     st.UpdatedAt,
		SourceWidth:     st.SourceWidth,
		SourceHeight:    st.SourceHeight,
		ROISource:       st.ROISource,
		LeftBeadRect:    st.ROIs.LeftBeadRect,
		RightBeadRect:   st.ROIs.RightBeadRect,
		LeftAvatarRect:  st.ROIs.LeftAvatarRect,
		RightAvatarRect: st.ROIs.RightAvatarRect,
		LeftBead:        toBeadSide(st.LeftBead, st.ClassicLeftLit, st.LeftBeadDiff),
		RightBead:       toBeadSide(st.RightBead, st.ClassicRightLit, st.RightBeadDiff),
		LeftAvatar:      toAvatarSide(st.LeftAvatar, st.ClassicLeftNinja, st.LeftAvatarDiff),
		RightAvatar:     toAvatarSide(st.RightAvatar, st.ClassicRightNinja, st.RightAvatarDiff),
		BattleHits:      hits,
		SceneLabel:      st.Scene.Label,
		SceneProb:       st.Scene.Prob,
		M0LatencyMS:     st.M0LatencyMS,
		ModalGatedCount: st.ModalGatedCount,
		M1LatencyMS:     st.M1LatencyMS,
		M3LatencyMS:     st.M3LatencyMS,
		M2LatencyMS:     st.M2LatencyMS,
		BeadAgreeRate:   st.Stats.BeadAgreementRate(),
		BeadDisagrees:   st.BeadDisagrees,
		AvatarAgreeRate: st.Stats.AvatarAgreementRate(),
		VisualSubCount:    st.VisualSubCount,
		ClassicSubCount:   st.ClassicSubCount,
		StaticSubFiltered: st.StaticSubFiltered,
		LockedLeftScroll:  st.LockedLeftScrollCN,
		LockedRightScroll: st.LockedRightScrollCN,
		LastDiffSummary:   lastDiff,
	}
}

func (r *ShadowRunner) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.enabled = false
	close(r.wake)
	r.mu.Unlock()
	<-r.done
	if r.backend != nil {
		_ = r.backend.Close()
	}
}

func (r *ShadowRunner) loop() {
	defer close(r.done)
	for range r.wake {
		for {
			r.mu.Lock()
			if r.closed {
				r.mu.Unlock()
				return
			}
			in := r.pending
			r.pending = nil
			enabled := r.enabled
			r.mu.Unlock()
			if in == nil || !enabled {
				break
			}
			r.process(*in)
		}
	}
}

func (r *ShadowRunner) process(in ShadowInput) {
	now := in.CapturedAt
	if now.IsZero() {
		now = time.Now()
	}
	b := in.Img.Bounds()
	rois := ResolveFrameROIs(in.Img, in.Geometry)
	info := r.backend.Info()

	var req InferRequest
	if info.HasM0 {
		req.SceneRGB = CropRGBUint8(in.Img, b, SceneInputWidth, SceneInputHeight, false, nil)
	}
	if info.HasM1 {
		if !rois.LeftBeadRect.Empty() {
			req.LeftBeadRGB = CropRGBUint8(in.Img, rois.LeftBeadRect, BeadInputWidth, BeadInputHeight, false, nil)
		}
		if !rois.RightBeadRect.Empty() {
			req.RightBeadRGB = CropRGBUint8(in.Img, rois.RightBeadRect, BeadInputWidth, BeadInputHeight, true, nil)
		}
	}
	runM3 := info.HasM3 && (r.lastM3At.IsZero() || now.Sub(r.lastM3At) >= defaultM3Interval)
	if runM3 {
		if !rois.LeftAvatarRect.Empty() {
			req.LeftAvatarRGB = CropRGBUint8(in.Img, rois.LeftAvatarRect, 64, 64, false, nil)
		}
		if !rois.RightAvatarRect.Empty() {
			req.RightAvatarRGB = CropRGBUint8(in.Img, rois.RightAvatarRect, 64, 64, false, nil)
		}
		r.lastM3At = now
	}
	runM2 := info.HasM2 && (r.lastM2At.IsZero() || now.Sub(r.lastM2At) >= defaultM2Interval)
	if runM2 {
		req.BattleRGB = CropRGBUint8(in.Img, b, 416, 416, false, AntiShortcutMasksNorm)
		r.lastM2At = now
	}
	if len(req.SceneRGB) == 0 && len(req.LeftBeadRGB) == 0 && len(req.RightBeadRGB) == 0 && len(req.LeftAvatarRGB) == 0 && len(req.RightAvatarRGB) == 0 && len(req.BattleRGB) == 0 {
		return
	}

	resp, err := r.backend.Infer(req)
	if err != nil {
		r.mu.Lock()
		r.status.LastError = err.Error()
		cb := r.onEvent
		r.mu.Unlock()
		if cb != nil {
			cb()
		}
		return
	}

	r.mu.Lock()
	r.status.FramesAnalyzed++
	r.status.UpdatedAt = now
	r.status.SourceWidth = b.Dx()
	r.status.SourceHeight = b.Dy()
	r.status.LayoutProfile = in.LayoutProfile
	r.status.ROISource = rois.Source
	r.status.ROIs = rois
	r.status.LastError = resp.Error
	if resp.Provider != "" {
		r.status.Backend.Provider = resp.Provider
	}
	if resp.M0LatencyMS > 0 {
		r.status.M0LatencyMS = resp.M0LatencyMS
	}
	if resp.HasScene {
		r.status.HasScene = true
		r.status.Scene = resp.Scene
		// M0 scene gate: when combined fighting probability P(fight_duel)+P(fight_training) drops below 0.42
		// (Change-Ninja modal, Loading scrim, Pause dialog, KO/Result, Lobby), clear live readouts and skip
		// M1/M3/M2 accounting so overlays never pollute stats or safety vetoes!
		if resp.Scene.FightProb < defaultM0MinFightProb {
			r.status.ModalGatedCount++
			r.status.HasLeftBead = false
			r.status.HasRightBead = false
			r.status.LeftBead = BeadPrediction{LitCount: -1}
			r.status.RightBead = BeadPrediction{LitCount: -1}
			r.status.LeftBeadDiff = false
			r.status.RightBeadDiff = false
			r.status.HasLeftAvatar = false
			r.status.HasRightAvatar = false
			r.status.LeftAvatar = AvatarMatch{}
			r.status.RightAvatar = AvatarMatch{}
			r.status.LeftAvatarDiff = false
			r.status.RightAvatarDiff = false
			r.status.BattleHits = nil
			cb := r.onEvent
			r.mu.Unlock()
			if cb != nil {
				cb()
			}
			return
		}
	}
	if resp.M1LatencyMS > 0 {
		r.status.M1LatencyMS = resp.M1LatencyMS
	}
	if resp.M3LatencyMS > 0 {
		r.status.M3LatencyMS = resp.M3LatencyMS
	}
	if resp.M2LatencyMS > 0 {
		r.status.M2LatencyMS = resp.M2LatencyMS
	}

	interesting := false

	// M1 bead comparison (left & right)
	r.status.ClassicLeftLit = in.ClassicLeftLit
	r.status.ClassicRightLit = in.ClassicRightLit
	if resp.HasLeftBead {
		r.status.HasLeftBead = true
		r.status.LeftBead = resp.LeftBead
		diff := r.comparator.RecordBead(in.ClassicLeftLit, resp.LeftBead)
		r.status.LeftBeadDiff = diff
		if diff {
			r.status.BeadDisagrees++
			interesting = true
			r.appendEventLocked(DiffEvent{
				At:      now,
				Kind:    "bead_diff",
				Summary: fmt.Sprintf("左豆差异: 规则=%d vs AI=%d (minProb=%.0f%% off=%dpx)", in.ClassicLeftLit, resp.LeftBead.LitCount, resp.LeftBead.MinSlotProb*100, resp.LeftBead.EnergyOffset),
			})
		}
	}
	if resp.HasRightBead {
		r.status.HasRightBead = true
		r.status.RightBead = resp.RightBead
		diff := r.comparator.RecordBead(in.ClassicRightLit, resp.RightBead)
		r.status.RightBeadDiff = diff
		if diff {
			r.status.BeadDisagrees++
			interesting = true
			r.appendEventLocked(DiffEvent{
				At:      now,
				Kind:    "bead_diff",
				Summary: fmt.Sprintf("右豆差异: 规则=%d vs AI=%d (minProb=%.0f%% off=%dpx)", in.ClassicRightLit, resp.RightBead.LitCount, resp.RightBead.MinSlotProb*100, resp.RightBead.EnergyOffset),
			})
		}
	}

	// M3 avatar comparison
	r.status.ClassicLeftNinja = in.ClassicLeftNinja
	r.status.ClassicRightNinja = in.ClassicRightNinja
	if resp.HasLeftAvatar {
		r.status.HasLeftAvatar = true
		r.status.LeftAvatar = resp.LeftAvatar
		diff := r.comparator.RecordAvatar(in.ClassicLeftNinja, resp.LeftAvatar)
		r.status.LeftAvatarDiff = diff
		if diff {
			r.status.AvatarDisagrees++
			r.appendEventLocked(DiffEvent{
				At:      now,
				Kind:    "avatar_diff",
				Summary: fmt.Sprintf("左忍者差异: 规则=%s vs AI=%s (%.2f)", in.ClassicLeftNinja, resp.LeftAvatar.Entry.Name, resp.LeftAvatar.Top1Score),
			})
		}
	}
	if resp.HasRightAvatar {
		r.status.HasRightAvatar = true
		r.status.RightAvatar = resp.RightAvatar
		diff := r.comparator.RecordAvatar(in.ClassicRightNinja, resp.RightAvatar)
		r.status.RightAvatarDiff = diff
		if diff {
			r.status.AvatarDisagrees++
			r.appendEventLocked(DiffEvent{
				At:      now,
				Kind:    "avatar_diff",
				Summary: fmt.Sprintf("右忍者差异: 规则=%s vs AI=%s (%.2f)", in.ClassicRightNinja, resp.RightAvatar.Entry.Name, resp.RightAvatar.Top1Score),
			})
		}
	}

	// M2 battle events & visual substitute tracking (with temporal static-prop veto + VS scroll prior gate)
	if resp.HasBattle {
		hasPrev := len(r.prevBattleRGB) == len(req.BattleRGB) && len(req.BattleRGB) == 416*416*3 && !r.prevBattleAt.IsZero() && now.Sub(r.prevBattleAt) <= 1500*time.Millisecond
		lockL := r.status.LockedLeftScroll
		lockR := r.status.LockedRightScroll
		bothLocked := lockL != "" && lockR != ""
		anyLocked := lockL != "" || lockR != ""

		filtered := make([]BattleDetection, 0, len(resp.BattleHits))
		var bestSub *BattleDetection
		for i := range resp.BattleHits {
			h := resp.BattleHits[i]
			if h.Class.Group == "substitute" {
				if hasPrev {
					burst := boxTemporalBurstRGB(r.prevBattleRGB, req.BattleRGB, h.Box)
					if burst < defaultSubTemporalBurst {
						r.status.StaticSubFiltered++
						continue
					}
				}
				filtered = append(filtered, h)
				if h.Score >= defaultM2SubScoreThresh {
					if bestSub == nil || h.Score > bestSub.Score {
						cp := h
						bestSub = &cp
					}
				}
			} else if h.Class.Group == "scroll" {
				if hasPrev && boxTemporalBurstRGB(r.prevBattleRGB, req.BattleRGB, h.Box) < defaultEvtTemporalBurst {
					r.status.StaticSubFiltered++
					continue
				}
				matchesLock := (lockL != "" && h.Class.Name == lockL) || (lockR != "" && h.Class.Name == lockR)
				if bothLocked && !matchesLock {
					continue
				}
				minScore := defaultM2EvtScoreThresh
				if anyLocked && !matchesLock {
					minScore = defaultM2UnlockedScroll
				}
				if h.Score < minScore {
					continue
				}
				filtered = append(filtered, h)
				if last := r.lastEventAt[h.Class.Name]; last.IsZero() || now.Sub(last) >= 3*time.Second {
					r.lastEventAt[h.Class.Name] = now
					interesting = true
					r.appendEventLocked(DiffEvent{
						At:      now,
						Kind:    "ai_event",
						Summary: fmt.Sprintf("AI 识别%s: %s (%.0f%%)", groupCN(h.Class.Group), h.Class.CN, h.Score*100),
					})
				}
			} else if h.Class.Group == "summon" {
				if hasPrev && boxTemporalBurstRGB(r.prevBattleRGB, req.BattleRGB, h.Box) < defaultEvtTemporalBurst {
					r.status.StaticSubFiltered++
					continue
				}
				if h.Score < defaultM2EvtScoreThresh {
					continue
				}
				filtered = append(filtered, h)
				if last := r.lastEventAt[h.Class.Name]; last.IsZero() || now.Sub(last) >= 3*time.Second {
					r.lastEventAt[h.Class.Name] = now
					interesting = true
					r.appendEventLocked(DiffEvent{
						At:      now,
						Kind:    "ai_event",
						Summary: fmt.Sprintf("AI 识别%s: %s (%.0f%%)", groupCN(h.Class.Group), h.Class.CN, h.Score*100),
					})
				}
			}
		}
		if len(req.BattleRGB) == 416*416*3 {
			if len(r.prevBattleRGB) != len(req.BattleRGB) {
				r.prevBattleRGB = make([]byte, len(req.BattleRGB))
			}
			copy(r.prevBattleRGB, req.BattleRGB)
			r.prevBattleAt = now
		}
		r.status.BattleHits = filtered
		if bestSub != nil && (r.lastVisualSubAt.IsZero() || now.Sub(r.lastVisualSubAt) >= defaultSubDebounce) {
			r.lastVisualSubAt = now
			r.status.VisualSubCount++
			interesting = true
			deltaNote := ""
			if !r.lastClassicSubAt.IsZero() {
				delta := r.lastClassicSubAt.Sub(now)
				if delta >= -defaultSubMatchWindow && delta <= defaultSubMatchWindow {
					ms := float64(delta) / float64(time.Millisecond)
					r.status.MatchedSubCount++
					r.status.LastSubDeltaMS = ms
					r.status.HasSubDelta = true
					deltaNote = fmt.Sprintf("（较规则掉豆 Δ=%.0fms）", ms)
				}
			}
			r.appendEventLocked(DiffEvent{
				At:      now,
				Kind:    "ai_sub",
				Summary: fmt.Sprintf("AI 视觉替身#%d: %s (%.0f%%) %s", r.status.VisualSubCount, bestSub.Class.CN, bestSub.Score*100, deltaNote),
			})
		}
	}

	hitsForPreview := append([]BattleDetection(nil), r.status.BattleHits...)
	needPreview := interesting || r.lastPreviewAt.IsZero() || now.Sub(r.lastPreviewAt) >= 400*time.Millisecond
	if needPreview {
		r.lastPreviewAt = now
	}
	cb := r.onEvent
	r.mu.Unlock()

	if needPreview {
		prev := RenderAnnotatedPreview(in.Img, previewRenderMaxWidth, rois, hitsForPreview)
		if prev != nil {
			r.mu.Lock()
			r.preview = prev
			r.mu.Unlock()
		}
	}
	if cb != nil {
		cb()
	}
}

func (r *ShadowRunner) appendEventLocked(ev DiffEvent) {
	ev.Summary = strings.TrimSpace(ev.Summary)
	r.status.Events = append([]DiffEvent{ev}, r.status.Events...)
	if len(r.status.Events) > maxDiffEvents {
		r.status.Events = r.status.Events[:maxDiffEvents]
	}
}

func toBeadSide(p BeadPrediction, classic int, disagreed bool) frame.NeuralBeadSide {
	var slots [6]string
	for i, st := range p.Slots {
		switch st {
		case BeadDark:
			slots[i] = "dark"
		case BeadLit:
			slots[i] = "lit"
		case BeadAbsent:
			slots[i] = "absent"
		default:
			slots[i] = "unknown"
		}
	}
	return frame.NeuralBeadSide{
		Lit:          p.LitCount,
		ActiveSlots:  p.ActiveSlots,
		EnergyOffset: p.EnergyOffset,
		Safe:         p.Safe,
		MinProb:      p.MinSlotProb,
		Slots:        slots,
		ClassicLit:   classic,
		Disagreed:    disagreed,
	}
}

func toAvatarSide(m AvatarMatch, classic string, disagreed bool) frame.NeuralAvatarSide {
	return frame.NeuralAvatarSide{
		Matched:     m.Matched,
		NinjaID:     m.Entry.ID,
		NinjaName:   m.Entry.Name,
		Score:       m.Top1Score,
		Margin:      m.Margin,
		RejectWhy:   m.RejectWhy,
		ClassicName: classic,
		Disagreed:   disagreed,
	}
}

func groupCN(g string) string {
	switch g {
	case "scroll":
		return "秘卷"
	case "summon":
		return "通灵"
	default:
		return "替身"
	}
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	rowBytes := b.Dx() * 4
	for y := 0; y < b.Dy(); y++ {
		s := src.PixOffset(b.Min.X, b.Min.Y+y)
		d := y * dst.Stride
		copy(dst.Pix[d:d+rowBytes], src.Pix[s:s+rowBytes])
	}
	return dst
}

// boxTemporalBurstRGB measures the fraction of pixels inside box [x0,y0,x1,y1] (in 416x416 RGB space)
// that changed by >26 intensity levels relative to the previous battle frame.
// Static background wooden crates/jars score ~0.00-0.03; sudden substitute log/smoke pops score >0.12.
func boxTemporalBurstRGB(prev, cur []byte, box [4]float32) float32 {
	const side = 416
	if len(prev) != side*side*3 || len(cur) != side*side*3 {
		return 1.0
	}
	x0 := int(box[0])
	y0 := int(box[1])
	x1 := int(box[2] + 0.5)
	y1 := int(box[3] + 0.5)
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > side {
		x1 = side
	}
	if y1 > side {
		y1 = side
	}
	if x1 <= x0+2 || y1 <= y0+2 {
		return 0
	}
	// Stride by 2px for ultra-fast <0.02ms evaluation
	var changed, total int
	for y := y0; y < y1; y += 2 {
		rowOff := y * side * 3
		for x := x0; x < x1; x += 2 {
			off := rowOff + x*3
			dr := int(cur[off]) - int(prev[off])
			if dr < 0 {
				dr = -dr
			}
			dg := int(cur[off+1]) - int(prev[off+1])
			if dg < 0 {
				dg = -dg
			}
			db := int(cur[off+2]) - int(prev[off+2])
			if db < 0 {
				db = -db
			}
			if dr > 26 || dg > 26 || db > 26 {
				changed++
			}
			total++
		}
	}
	if total == 0 {
		return 0
	}
	return float32(changed) / float32(total)
}
