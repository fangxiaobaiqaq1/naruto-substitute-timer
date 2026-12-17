package neural

import (
	"image"
	"image/color"
	_ "image/jpeg"
	"os"
	"testing"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/engine"
)

type mockShadowBackend struct {
	info BackendInfo
	resp InferResponse
}

func (m *mockShadowBackend) Info() BackendInfo                    { return m.info }
func (m *mockShadowBackend) Infer(InferRequest) (InferResponse, error) { return m.resp, nil }
func (m *mockShadowBackend) Close() error                         { return nil }

func TestResolveFrameROIsAcrossResolutionsAndGeometry(t *testing.T) {
	// 1. Calibrated/engine geometry path
	img1080 := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	geom := [2]engine.SideGeometry{
		{
			BeadBox:   config.NormalizedRect{X: 0.10, Y: 0.09, Width: 0.09, Height: 0.04},
			AvatarBox: config.NormalizedRect{X: 0.02, Y: 0.02, Width: 0.06, Height: 0.10},
		},
		{
			BeadBox:   config.NormalizedRect{X: 0.81, Y: 0.09, Width: 0.09, Height: 0.04},
			AvatarBox: config.NormalizedRect{X: 0.92, Y: 0.02, Width: 0.06, Height: 0.10},
		},
	}
	rGeom := ResolveFrameROIs(img1080, geom)
	if rGeom.Source != "geometry" || rGeom.LeftBeadRect.Empty() || rGeom.RightBeadRect.Empty() || rGeom.LeftAvatarRect.Empty() || rGeom.RightAvatarRect.Empty() {
		t.Fatalf("unexpected geometry ROIs: %+v", rGeom)
	}
	// Verify asymmetric padding on 1080p: left extends further right (+0.65w) & bottom (+1.05h)
	// Base left beadbox: x=[192..365] (w=173), y=[97..140] (h=43)
	// Expected left Max.X ~= 365 + 112 = 477, Max.Y ~= 140 + 45 = 185 (full 13px energy bar & 6-slot coverage!)
	if rGeom.LeftBeadRect.Max.Y < 180 || rGeom.LeftBeadRect.Dx() < 280 {
		t.Fatalf("expected asymmetric 192x64 ROI coverage, got LeftBeadRect=%v", rGeom.LeftBeadRect)
	}
	if rGeom.LeftBeadRect.Max.X >= rGeom.RightBeadRect.Min.X {
		t.Fatalf("left/right bead rects overlap: %+v", rGeom)
	}

	// 2. Fallback edge-anchored HUD across 16:9, 21:9 ultrawide, and 4:3 tablet
	for _, sz := range [][2]int{{1920, 1080}, {2560, 1080}, {1440, 1080}, {1280, 720}} {
		img := image.NewRGBA(image.Rect(0, 0, sz[0], sz[1]))
		rois := ResolveFrameROIs(img, [2]engine.SideGeometry{})
		if rois.Source != "hud-fallback" {
			t.Fatalf("%dx%d expected hud-fallback, got %s", sz[0], sz[1], rois.Source)
		}
		if rois.LeftBeadRect.Empty() || rois.RightBeadRect.Empty() || rois.LeftAvatarRect.Empty() || rois.RightAvatarRect.Empty() {
			t.Fatalf("%dx%d produced empty ROI: %+v", sz[0], sz[1], rois)
		}
		if rois.RightBeadRect.Min.X <= sz[0]/2 {
			t.Fatalf("%dx%d right bead rect not edge-anchored: %v", sz[0], sz[1], rois.RightBeadRect)
		}
	}
}

func TestShadowRunnerDiffAndVisualSubstituteCorrelation(t *testing.T) {
	backend := &mockShadowBackend{
		info: BackendInfo{Available: true, Provider: "cpu", HasM1: true, HasM3: true, HasM2: true},
		resp: InferResponse{
			HasLeftBead:  true,
			LeftBead:     BeadPrediction{LitCount: 2, ActiveSlots: 4, Safe: true, MinSlotProb: 0.94},
			HasRightBead: true,
			RightBead:    BeadPrediction{LitCount: 4, ActiveSlots: 4, Safe: true, MinSlotProb: 0.97},
			HasLeftAvatar: true,
			LeftAvatar: AvatarMatch{
				Matched:   true,
				Entry:     AvatarEntry{ID: "90011", Name: "长门[秽土转生]"},
				Top1Score: 0.93,
				Margin:    0.25,
			},
			HasBattle: true,
			BattleHits: []BattleDetection{
				{ClassID: 1, Class: DefaultBattleClasses[1], Score: 0.88, Box: [4]float32{120, 140, 210, 230}},
			},
			M1LatencyMS: 0.9,
			M3LatencyMS: 2.1,
			M2LatencyMS: 14.5,
			Provider:    "cpu",
		},
	}

	runner := NewShadowRunner(backend, true)
	defer runner.Close()

	done := make(chan struct{}, 4)
	runner.SetOnUpdate(func() {
		select {
		case done <- struct{}{}:
		default:
		}
	})

	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 40, 60, 80, 255
	}
	t0 := time.Now()
	runner.Submit(ShadowInput{
		Img:               img,
		CapturedAt:        t0,
		Fighting:          true,
		LayoutProfile:     "duel",
		ClassicLeftLit:    3, // disagrees with AI=2!
		ClassicRightLit:   4, // agrees with AI=4!
		ClassicLeftNinja:  "长门[秽土转生]",
		ClassicRightNinja: "",
	})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async shadow runner")
	}

	// Simulate rule engine confirming substitute 120ms after AI saw smoke
	runner.RecordClassicSubstitute("left", t0.Add(120*time.Millisecond), 1)

	st := runner.Snapshot()
	if st.FramesAnalyzed != 1 || st.BeadDisagrees != 1 || !st.LeftBeadDiff || st.RightBeadDiff {
		t.Fatalf("unexpected bead diff status: %+v", st)
	}
	if st.VisualSubCount != 1 || st.ClassicSubCount != 1 || st.MatchedSubCount != 1 || !st.HasSubDelta {
		t.Fatalf("unexpected substitute correlation: %+v", st)
	}
	if st.LastSubDeltaMS < 100 || st.LastSubDeltaMS > 140 {
		t.Fatalf("expected ~120ms delta, got %.1fms", st.LastSubDeltaMS)
	}
	if tel := runner.FrameTelemetry(); tel == nil || !tel.LeftBead.Disagreed || len(tel.BattleHits) != 1 {
		t.Fatalf("unexpected frame telemetry: %+v", tel)
	}
	if prev := runner.PreviewImage(); prev == nil || prev.Bounds().Empty() {
		t.Fatal("expected rendered preview image")
	}
	// Verify CropRGBUint8 -> RGBUint8ToNCHWFloat32 round-trip for 192x64 bead strip
	rgb := CropRGBUint8(img, image.Rect(0, 0, BeadInputWidth, BeadInputHeight), BeadInputWidth, BeadInputHeight, false, nil)
	nchw := RGBUint8ToNCHWFloat32(rgb, BeadInputWidth, BeadInputHeight)
	if len(nchw) != 3*BeadInputWidth*BeadInputHeight {
		t.Fatalf("unexpected nchw len %d", len(nchw))
	}
	_ = color.RGBA{}
}

func TestM0ModalGateSkipsM1Accounting(t *testing.T) {
	backend := &mockShadowBackend{
		info: BackendInfo{Available: true, Provider: "cpu", HasM0: true, HasM1: true, HasM3: true},
		resp: InferResponse{
			HasScene:    true,
			Scene:       ScenePrediction{ClassID: 2, Label: "pause_dialog", Prob: 0.55, FightProb: 0.25, IsFight: false},
			M0LatencyMS: 0.55,
			HasLeftBead: true,
			LeftBead:    BeadPrediction{Safe: false, LitCount: -1},
			Provider:    "cpu",
		},
	}
	runner := NewShadowRunner(backend, true)
	defer runner.Close()

	done := make(chan struct{}, 4)
	runner.SetOnUpdate(func() {
		select {
		case done <- struct{}{}:
		default:
		}
	})

	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	runner.Submit(ShadowInput{Img: img, CapturedAt: time.Now(), Fighting: true, ClassicLeftLit: 4, ClassicRightLit: 4})
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for M0 modal gate")
	}

	st := runner.Snapshot()
	if st.ModalGatedCount != 1 || !st.HasScene || st.Scene.Label != "pause_dialog" {
		t.Fatalf("expected M0 modal gate to fire, got %+v", st)
	}
	if st.HasLeftBead || st.Stats.BeadFrames != 0 || st.Stats.BeadNeuralVetoed != 0 {
		t.Fatalf("modal frame must not pollute M1 live readout or veto stats: %+v", st)
	}
}

func TestTemporalStaticCrateVetoAndVSScrollGate(t *testing.T) {
	backend := &mockShadowBackend{
		info: BackendInfo{Available: true, Provider: "cpu", HasM2: true},
		resp: InferResponse{
			HasBattle: true,
			BattleHits: []BattleDetection{
				{ClassID: 0, Class: DefaultBattleClasses[0], Score: 0.72, Box: [4]float32{100, 200, 160, 260}}, // static crate sub_log
				{ClassID: 5, Class: DefaultBattleClasses[5], Score: 0.60, Box: [4]float32{180, 220, 240, 280}}, // scroll_san (should be gated!)
				{ClassID: 3, Class: DefaultBattleClasses[3], Score: 0.65, Box: [4]float32{220, 220, 280, 280}}, // scroll_bati (locked -> allowed!)
			},
			Provider: "cpu",
		},
	}

	runner := NewShadowRunner(backend, true)
	defer runner.Close()

	// Lock left=dongxue, right=bati via status (simulating VS screen lock)
	runner.mu.Lock()
	runner.status.LockedLeftScroll = "scroll_dongxue"
	runner.status.LockedLeftScrollCN = "冻雪"
	runner.status.LockedRightScroll = "scroll_bati"
	runner.status.LockedRightScrollCN = "霸体"
	runner.mu.Unlock()

	done := make(chan struct{}, 8)
	runner.SetOnUpdate(func() {
		select {
		case done <- struct{}{}:
		default:
		}
	})

	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 60, 70, 80, 255
	}
	t0 := time.Now()
	// Frame 1: establishes prevBattleRGB
	runner.Submit(ShadowInput{Img: img, CapturedAt: t0, Fighting: true})
	<-done

	// Frame 2 (+200ms): bright golden flash ONLY inside scroll_bati box [220..280] (in 416x416 -> x=676..861, y=380..484 in 1280x720),
	// while sub_log box [100..160] stays static -> static sub_log MUST be vetoed, scroll_san MUST be gated, active scroll_bati MUST pass!
	img2 := cloneRGBA(img)
	for y := 380; y < 485; y++ {
		for x := 675; x < 865; x++ {
			off := img2.PixOffset(x, y)
			img2.Pix[off], img2.Pix[off+1], img2.Pix[off+2], img2.Pix[off+3] = 250, 235, 160, 255
		}
	}
	runner.Submit(ShadowInput{Img: img2, CapturedAt: t0.Add(200 * time.Millisecond), Fighting: true})
	<-done

	st := runner.Snapshot()
	if st.StaticSubFiltered < 1 {
		t.Fatalf("expected >=1 static detection filtered, got %d", st.StaticSubFiltered)
	}
	if len(st.BattleHits) != 1 || st.BattleHits[0].Class.Name != "scroll_bati" {
		t.Fatalf("expected only active locked scroll_bati to survive gate, got %+v", st.BattleHits)
	}
}

func TestScrollIconMatcherOnRealVSFramesIfAvailable(t *testing.T) {
	const iconsDir = "/hdd/naruto-ai/clean_cutouts/scrolls_icons"
	const vsFrame = "/hdd/naruto-ai/tmp/live_test_v04/debug/sessions/session-20261212-200856-2969375033/replay/000010110.jpg"
	if _, err := os.Stat(iconsDir); err != nil {
		t.Skip("local scroll icons not present")
	}
	f, err := os.Open(vsFrame)
	if err != nil {
		t.Skip("real VS replay frame not present")
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		t.Fatalf("decode VS frame: %v", err)
	}
	m := LoadScrollIconMatcher(iconsDir)
	if m == nil {
		t.Fatal("LoadScrollIconMatcher returned nil")
	}
	left, right := m.MatchVSScreen(img)
	if !left.Matched || left.Name != "scroll_dongxue" {
		t.Fatalf("expected left=scroll_dongxue, got %+v", left)
	}
	if !right.Matched || right.Name != "scroll_bati" {
		t.Fatalf("expected right=scroll_bati, got %+v", right)
	}
	t.Logf("VS Lock Verified: L=%s(%.3f, +%0.3f) R=%s(%.3f, +%0.3f)", left.CN, left.Score, left.Margin, right.CN, right.Score, right.Margin)
}
