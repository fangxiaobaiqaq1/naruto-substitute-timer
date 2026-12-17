package diagnostics

import (
	"archive/zip"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"

	"narutotimer/internal/frame"
)

func TestReplayAnnotatesNeuralShadowTelemetryAndOverlay(t *testing.T) {
	dir := t.TempDir()
	rec, err := New(Options{
		Root:           dir,
		Replay:         true,
		ReplayInterval: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New recorder: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for y := 0; y < 720; y++ {
		for x := 0; x < 1280; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 20, G: 30, B: 45, A: 255})
		}
	}
	now := time.Now()
	f := frame.Frame{
		Img:             img,
		Fighting:        true,
		Scene:           "fight",
		CapturedAt:      now,
		CaptureStarted:  now.Add(-2 * time.Millisecond),
		AnalysisStarted: now,
		AnalyzedAt:      now.Add(time.Millisecond),
		CaptureMethod:   "test",
		Neural: &frame.NeuralShadow{
			Enabled:        true,
			Provider:       "cpu",
			SourceWidth:    1280,
			SourceHeight:   720,
			ROISource:      "geometry",
			LeftBeadRect:   image.Rect(100, 60, 260, 100),
			RightBeadRect:  image.Rect(1020, 60, 1180, 100),
			LeftAvatarRect: image.Rect(20, 20, 90, 90),
			LeftBead:       frame.NeuralBeadSide{Lit: 2, ClassicLit: 3, Safe: true, MinProb: 0.91, Disagreed: true},
			RightBead:      frame.NeuralBeadSide{Lit: 4, ClassicLit: 4, Safe: true, MinProb: 0.98},
			BattleHits: []frame.NeuralBattleHit{
				{ClassID: 1, Name: "sub_smoke", CN: "替身白烟", Group: "substitute", Score: 0.89, Box: [4]float32{100, 120, 200, 220}},
			},
			M1LatencyMS:     0.9,
			M3LatencyMS:     2.2,
			M2LatencyMS:     14.8,
			BeadAgreeRate:   0.95,
			BeadDisagrees:   1,
			VisualSubCount:  1,
			ClassicSubCount: 1,
		},
	}
	id := rec.Observe(f, now.Add(2*time.Millisecond))
	rec.RecordReplayUIState(ReplayUIState{FrameID: id, PrimaryText: "14.8s"})
	if err := rec.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	zipPath, err := rec.ExportReplay(dir)
	if err != nil {
		t.Fatalf("ExportReplay: %v", err)
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open replay zip: %v", err)
	}
	defer zr.Close()

	var manifest replayManifest
	var annotatedH int
	for _, zf := range zr.File {
		if zf.Name == "manifest.json" {
			rc, _ := zf.Open()
			_ = json.NewDecoder(rc).Decode(&manifest)
			_ = rc.Close()
		}
		if len(zf.Name) > 17 && zf.Name[:17] == "replay/annotated/" {
			rc, _ := zf.Open()
			cfg, err := jpeg.DecodeConfig(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatalf("decode annotated jpeg: %v", err)
			}
			annotatedH = cfg.Height
		}
	}
	if len(manifest.Frames) == 0 || manifest.Frames[0].StateEvidence.Neural == nil {
		t.Fatalf("expected neural telemetry in replay manifest, got: %+v", manifest.Frames)
	}
	if !manifest.Frames[0].StateEvidence.Neural.LeftBead.Disagreed {
		t.Fatal("expected neural left bead disagreement persisted in replay manifest")
	}
	// Scaled 1280x720 -> 720x405 + 240 neural footer = 645px
	if annotatedH != 405+240 {
		t.Fatalf("expected neural-annotated replay height 645, got %d", annotatedH)
	}
}
