package neural

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/engine"
)

type stubClassicEngine struct {
	res engine.Result
}

func (s *stubClassicEngine) Analyze(*image.RGBA) engine.Result               { return s.res }
func (s *stubClassicEngine) AnalyzeAt(*image.RGBA, time.Time) engine.Result { return s.res }

type mockProdBackend struct {
	info      BackendInfo
	resp      InferResponse
	err       error
	calls     int
	closed    bool
	lastReq   InferRequest
}

func (m *mockProdBackend) Info() BackendInfo { return m.info }
func (m *mockProdBackend) Infer(req InferRequest) (InferResponse, error) {
	m.calls++
	m.lastReq = req
	return m.resp, m.err
}
func (m *mockProdBackend) Close() error {
	m.closed = true
	return nil
}

func makeFightResult() engine.Result {
	return engine.Result{
		Fighting:      true,
		Scene:         "fight",
		LayoutProfile: "camp",
		Name:          "rgb+gate",
		LeftSlots:     4,
		RightSlots:    4,
		LeftNinja:     "经典左忍",
		RightNinja:    "",
		Beads: []engine.BeadInfo{
			{Label: "L1", Lit: true}, {Label: "L2", Lit: true}, {Label: "L3", Unknown: true}, {Label: "L4", Unknown: true},
			{Label: "R1", Lit: true}, {Label: "R2", Lit: true}, {Label: "R3", Lit: true}, {Label: "R4", Lit: true},
		},
		Geometry: [2]engine.SideGeometry{
			{
				BeadBox:   config.NormalizedRect{X: 0.089, Y: 0.098, Width: 0.063, Height: 0.028},
				AvatarBox: config.NormalizedRect{X: 0.02, Y: 0.02, Width: 0.06, Height: 0.10},
			},
			{
				BeadBox:   config.NormalizedRect{X: 0.814, Y: 0.098, Width: 0.063, Height: 0.028},
				AvatarBox: config.NormalizedRect{X: 0.92, Y: 0.02, Width: 0.06, Height: 0.10},
			},
		},
	}
}

func TestProductionEngineAIOnOffAndModalGate(t *testing.T) {
	classic := &stubClassicEngine{res: makeFightResult()}
	var backends []*mockProdBackend
	factory := func(mode string) ShadowBackend {
		b := &mockProdBackend{
			info: BackendInfo{
				Available:   true,
				Provider:    "directml",
				DeviceMode:  mode,
				GPUName:     "AMD Radeon RX 6750 GRE 10GB",
				M0Provider:  "directml",
				M1Provider:  "directml",
				M3Provider:  "directml",
				HasDirectML: true,
				HasM0:       true,
				HasM1:       true,
				HasM3:       true,
			},
			resp: InferResponse{
				Provider: "directml",
				HasScene: true,
				Scene:    ScenePrediction{ClassID: 1, Label: "fight_training", Prob: 0.97, FightProb: 0.99, IsFight: true},
				HasLeftBead: true,
				LeftBead: BeadPrediction{
					Slots:        [6]BeadSlotState{BeadLit, BeadLit, BeadLit, BeadDark, BeadAbsent, BeadAbsent},
					SlotProbs:    [6]float32{0.99, 0.98, 0.97, 0.99, 0.99, 0.99},
					EnergyOffset: 13,
					LitCount:     3,
					ActiveSlots:  4,
					Safe:         true,
					MinSlotProb:  0.97,
				},
				HasRightBead: true,
				RightBead: BeadPrediction{
					Slots:        [6]BeadSlotState{BeadLit, BeadLit, BeadLit, BeadLit, BeadLit, BeadDark},
					SlotProbs:    [6]float32{0.99, 0.99, 0.98, 0.98, 0.96, 0.95},
					EnergyOffset: 0,
					LitCount:     5,
					ActiveSlots:  6,
					Safe:         true,
					MinSlotProb:  0.95,
				},
				HasLeftAvatar: true,
				LeftAvatar: AvatarMatch{
					Matched:   true,
					Entry:     AvatarEntry{ID: "920541", Name: "宇智波鼬[百战]"},
					Top1Score: 0.97,
					Margin:    0.45,
				},
				HasRightAvatar: true,
				RightAvatar: AvatarMatch{
					Matched:   true,
					Entry:     AvatarEntry{ID: "90001", Name: "千手柱间[秽土转生]"},
					Top1Score: 0.96,
					Margin:    0.40,
				},
				M0LatencyMS: 0.8,
				M1LatencyMS: 1.9,
				M3LatencyMS: 1.5,
			},
		}
		backends = append(backends, b)
		return b
	}

	eng := NewProductionEngineWithFactory(classic, true, DeviceGPU, factory)
	defer eng.Close()

	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	t0 := time.Now()
	res := eng.AnalyzeAt(img, t0)
	if res.Name != "ai-directml" {
		t.Fatalf("expected ai-directml engine name, got %q", res.Name)
	}
	if res.LeftNinja != "宇智波鼬[百战]" || res.RightNinja != "千手柱间[秽土转生]" {
		t.Fatalf("expected M3 ninja override, got L=%q R=%q", res.LeftNinja, res.RightNinja)
	}
	if res.LeftSlots != 4 || res.RightSlots != 6 || len(res.Beads) != 10 {
		t.Fatalf("expected 4+6=10 beads, got L=%d R=%d total=%d", res.LeftSlots, res.RightSlots, len(res.Beads))
	}
	litL, litR := 0, 0
	for _, b := range res.Beads {
		if b.Unknown {
			t.Fatalf("unexpected unknown bead %+v", b)
		}
		if b.Label[0] == 'L' && b.Lit {
			litL++
		}
		if b.Label[0] == 'R' && b.Lit {
			litR++
		}
	}
	if litL != 3 || litR != 5 {
		t.Fatalf("expected L=3 R=5 lit beads, got L=%d R=%d", litL, litR)
	}

	// M0 blocking modal -> must hold cleanly (Uncertain=true, Beads=nil) and reset M3 timer
	backends[0].resp.Scene = ScenePrediction{ClassID: 2, Label: "pause_dialog", Prob: 0.85, FightProb: 0.12, IsFight: false}
	modalRes := eng.AnalyzeAt(img, t0.Add(100*time.Millisecond))
	if !modalRes.Uncertain || len(modalRes.Beads) != 0 {
		t.Fatalf("expected M0 modal hold, got Uncertain=%v beads=%d", modalRes.Uncertain, len(modalRes.Beads))
	}
	if st := eng.AIStatus(); st.ModalGatedCount != 1 || st.GPUName != "AMD Radeon RX 6750 GRE 10GB" {
		t.Fatalf("unexpected AIStatus after modal: %+v", st)
	}

	// Returning from modal must trigger M3 immediately (<500ms)
	backends[0].resp.Scene = ScenePrediction{ClassID: 1, Label: "fight_training", Prob: 0.97, FightProb: 0.99, IsFight: true}
	_ = eng.AnalyzeAt(img, t0.Add(150*time.Millisecond))
	if len(backends[0].lastReq.LeftAvatarRGB) == 0 {
		t.Fatal("expected immediate M3 avatar request right after M0 modal closed")
	}

	// Switch to pure-code mode -> closes worker and returns classic result untouched
	eng.SetAIEnabled(false)
	if !backends[0].closed {
		t.Fatal("expected neural worker to close when AI disabled")
	}
	classicRes := eng.AnalyzeAt(img, t0.Add(200*time.Millisecond))
	if classicRes.Name != "rgb+gate" || classicRes.LeftNinja != "经典左忍" {
		t.Fatalf("expected pure-code classic result, got %+v", classicRes)
	}

	// Re-enable and switch device mode to hybrid -> creates fresh backend with hybrid mode
	eng.SetAIEnabled(true)
	eng.SetAIDevice(DeviceHybrid)
	if st := eng.AIStatus(); !st.Enabled || st.RequestedDevice != DeviceHybrid {
		t.Fatalf("expected hybrid device mode, got %+v", st)
	}

	// Backend error -> gracefully falls back to classic frame without panicking
	backends[len(backends)-1].err = errors.New("dml device lost")
	fallbackRes := eng.AnalyzeAt(img, t0.Add(300*time.Millisecond))
	if fallbackRes.Name != "rgb+gate" {
		t.Fatalf("expected graceful classic fallback on worker error, got %q", fallbackRes.Name)
	}
}

func TestContinuityRescueWithSpecialPaletteNinjas(t *testing.T) {
	classic := &stubClassicEngine{
		res: engine.Result{
			Name:          "rgb-camp+gate",
			Fighting:      true,
			Scene:         "fight",
			LayoutProfile: "camp",
			LeftSlots:     4,
			RightSlots:    4,
		},
	}
	b := &mockProdBackend{
		info: BackendInfo{
			Available: true,
			Provider:  "directml",
			HasM0:     true,
			HasM1:     true,
			HasM3:     true,
		},
		resp: InferResponse{
			Provider: "directml",
			HasScene: true,
			Scene:    ScenePrediction{ClassID: 1, Label: "fight_training", Prob: 0.96, FightProb: 0.97, IsFight: true},
			HasLeftBead: true,
			LeftBead: BeadPrediction{
				Slots:       [6]BeadSlotState{BeadLit, BeadLit, BeadLit, BeadLit, BeadAbsent, BeadAbsent},
				SlotProbs:   [6]float32{0.99, 0.99, 0.99, 0.99, 0.99, 0.99},
				LitCount:    4,
				ActiveSlots: 4,
				Safe:        true,
				MinSlotProb: 0.99,
			},
			HasRightBead: true,
			RightBead: BeadPrediction{
				Slots:       [6]BeadSlotState{BeadLit, BeadLit, BeadLit, BeadDark, BeadAbsent, BeadAbsent},
				SlotProbs:   [6]float32{0.99, 0.99, 0.99, 0.99, 0.99, 0.99},
				LitCount:    3,
				ActiveSlots: 4,
				Safe:        true,
				MinSlotProb: 0.99,
			},
			HasLeftAvatar:  true,
			LeftAvatar:     AvatarMatch{Matched: true, Entry: AvatarEntry{ID: "1", Name: "漩涡鸣人[暴怒·第六尾]"}, Top1Score: 0.95, Margin: 0.4},
			HasRightAvatar: true,
			RightAvatar:    AvatarMatch{Matched: true, Entry: AvatarEntry{ID: "2", Name: "宇智波带土[十尾人柱力]"}, Top1Score: 0.96, Margin: 0.4},
		},
	}
	eng := NewProductionEngineWithFactory(classic, true, DeviceGPU, func(string) ShadowBackend { return b })
	defer eng.Close()

	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	t0 := time.Now()

	// 1. Initial confirmed fight frame populates M3 names and steady state.
	r1 := eng.AnalyzeAt(img, t0)
	if !r1.Fighting || r1.Uncertain || r1.LeftNinja != "漩涡鸣人[暴怒·第六尾]" || r1.RightNinja != "宇智波带土[十尾人柱力]" {
		t.Fatalf("unexpected initial fight result: %+v", r1)
	}

	// 2. Simulate Gated primary template dip + skipped classic avatars on red/purple beads:
	//    inner returns Scene="fight", LayoutProfile="camp", Fighting=false, Uncertain=true.
	//    AI must force fresh M0, confirm bilateral safe M1, rescue Fighting=true, and keep cached ninja names!
	classic.res.Fighting = false
	classic.res.Uncertain = true
	classic.res.LeftNinja = ""
	classic.res.RightNinja = ""
	b.lastReq = InferRequest{}
	r2 := eng.AnalyzeAt(img, t0.Add(16*time.Millisecond))
	if len(b.lastReq.SceneRGB) == 0 {
		t.Fatal("expected continuity rescue to force fresh M0 verification even within 100ms cadence")
	}
	if !r2.Fighting || r2.Uncertain || r2.Name != "ai-directml" {
		t.Fatalf("expected continuity rescue to restore Fighting=true Uncertain=false, got %+v", r2)
	}
	if r2.LeftNinja != "漩涡鸣人[暴怒·第六尾]" || r2.RightNinja != "宇智波带土[十尾人柱力]" {
		t.Fatalf("expected cached ninja names preserved during rescue, got L=%q R=%q", r2.LeftNinja, r2.RightNinja)
	}

	// 3. If M1 sees an unsafe/obscured strip during continuity hold -> MUST stay safely held!
	b.resp.RightBead.Safe = false
	r3 := eng.AnalyzeAt(img, t0.Add(32*time.Millisecond))
	if r3.Fighting || !r3.Uncertain {
		t.Fatalf("expected unsafe bilateral M1 to stay held, got Fighting=%v Uncertain=%v", r3.Fighting, r3.Uncertain)
	}

	// 4. If M0 detects a real popup during continuity hold -> MUST gate cleanly!
	b.resp.RightBead.Safe = true
	b.resp.Scene = ScenePrediction{ClassID: 2, Label: "pause_dialog", Prob: 0.90, FightProb: 0.08, IsFight: false}
	r4 := eng.AnalyzeAt(img, t0.Add(48*time.Millisecond))
	if r4.Fighting || !r4.Uncertain || len(r4.Beads) != 0 {
		t.Fatalf("expected M0 modal gate on popup during continuity hold, got %+v", r4)
	}

	// 5. Explicit non-fight page (lobby/vs/result) -> MUST NEVER rescue!
	classic.res.Scene = "lobby"
	b.resp.Scene = ScenePrediction{ClassID: 1, Label: "fight_training", Prob: 0.96, FightProb: 0.97, IsFight: true}
	r5 := eng.AnalyzeAt(img, t0.Add(64*time.Millisecond))
	if r5.Fighting || r5.Name != "rgb-camp+gate" {
		t.Fatalf("expected explicit lobby page never to be rescued, got %+v", r5)
	}
}

func BenchmarkFastCrop1080p(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	var sc, lb, rb []byte
	lRect := image.Rect(153, 98, 369, 168)
	rRect := image.Rect(1484, 98, 1702, 168)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sc = CropRGBUint8Into(sc, img, img.Bounds(), SceneInputWidth, SceneInputHeight, false, nil)
		lb = CropRGBUint8Into(lb, img, lRect, BeadInputWidth, BeadInputHeight, false, nil)
		rb = CropRGBUint8Into(rb, img, rRect, BeadInputWidth, BeadInputHeight, true, nil)
	}
	if len(sc) == 0 || len(lb) == 0 || len(rb) == 0 {
		b.Fatal("empty crop")
	}
}

func TestEnsureEmbeddedBundleAndPathSafety(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("embedded", "models.tar.gz"))
	if err != nil {
		t.Fatalf("read embedded models.tar.gz: %v", err)
	}
	cacheDir := t.TempDir()
	dir1, err := ensureEmbeddedBundleInto(cacheDir, raw, nil)
	if err != nil {
		t.Fatalf("extract embedded models: %v", err)
	}
	p := resolvePaths(dir1)
	if !p.HasM0() || !p.HasM1() || !p.HasM3() || !fileExists(p.M0SceneFP32) || !fileExists(p.M1BeadsFP32) {
		t.Fatalf("extracted embedded bundle incomplete: %+v", p)
	}
	// Second call hits content-addressed .ready cache cleanly.
	dir2, err := ensureEmbeddedBundleInto(cacheDir, raw, nil)
	if err != nil || dir2 != dir1 {
		t.Fatalf("expected cache hit %q, got %q err=%v", dir1, dir2, err)
	}
	// Path traversal entry must be rejected.
	var bad bytes.Buffer
	gz := gzip.NewWriter(&bad)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "../escape.txt", Size: 3, Mode: 0o644, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("bad"))
	_ = tw.Close()
	_ = gz.Close()
	if err := extractTarGzInto(t.TempDir(), bad.Bytes()); err == nil {
		t.Fatal("expected path traversal tar entry to fail")
	}
}

func TestReloadModelsHotSwapAndAutoRollbackToBuiltin(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	classic := &stubClassicEngine{res: makeFightResult()}
	call := 0
	var created []*mockProdBackend
	factory := func(mode string) ShadowBackend {
		call++
		b := &mockProdBackend{
			info: BackendInfo{
				Available:    true,
				Provider:     "directml",
				DeviceMode:   mode,
				ModelVersion: "m2026.12.18",
				ModelBuiltin: true,
				HasM0:        true,
				HasM1:        true,
				HasM3:        true,
			},
		}
		if call == 2 {
			// Simulate hot-swap to a new OTA model version.
			b.info.ModelVersion = "m2026.12.20"
			b.info.ModelBuiltin = false
		}
		if call == 3 {
			// Simulate broken OTA model -> ReloadModels must auto-rollback to call 4 (builtin).
			b.info.Available = false
			b.info.ModelVersion = "m2026.12.25"
			b.info.ModelBuiltin = false
			b.info.Error = "corrupt onnx"
		}
		created = append(created, b)
		return b
	}
	eng := NewProductionEngineWithFactory(classic, true, DeviceHybrid, factory)
	defer eng.Close()

	st1 := eng.ReloadModels()
	if !created[0].closed || st1.ModelVersion != "m2026.12.20" || st1.ModelBuiltin {
		t.Fatalf("expected hot-reload to m2026.12.20, got %+v", st1)
	}
	st2 := eng.ReloadModels()
	if !st2.ModelsAvailable || !st2.ModelBuiltin || st2.ModelVersion != "m2026.12.18" {
		t.Fatalf("expected automatic rollback to builtin m2026.12.18, got %+v", st2)
	}
}
