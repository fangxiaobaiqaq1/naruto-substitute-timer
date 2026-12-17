package neural

import (
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestPreprocessBeadStripFlipAndRange(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, BeadInputWidth, BeadInputHeight))
	// Left half bright red, right half bright blue
	for y := 0; y < BeadInputHeight; y++ {
		for x := 0; x < BeadInputWidth/2; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
		for x := BeadInputWidth / 2; x < BeadInputWidth; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 255, A: 255})
		}
	}

	normal := PreprocessBeadStrip(img, img.Bounds(), false)
	flipped := PreprocessBeadStrip(img, img.Bounds(), true)
	plane := BeadInputWidth * BeadInputHeight
	if len(normal) != 3*plane {
		t.Fatalf("unexpected tensor length %d", len(normal))
	}
	// Pixel (0,0) in normal should be Red (R=1, B=0); in flipped should be Blue (R=0, B=1)
	if normal[0] < 0.99 || normal[2*plane] > 0.01 {
		t.Fatalf("normal (0,0) expected red, got R=%v B=%v", normal[0], normal[2*plane])
	}
	if flipped[0] > 0.01 || flipped[2*plane] < 0.99 {
		t.Fatalf("flipped (0,0) expected blue, got R=%v B=%v", flipped[0], flipped[2*plane])
	}
}

func TestDecodeSceneLogits(t *testing.T) {
	fight := DecodeSceneLogits([]float32{-1, 4.0, -2, -2, -2, -2, -2, -2})
	if !fight.IsFight || fight.Label != "fight_training" || fight.Prob < 0.95 {
		t.Fatalf("unexpected fight scene decode: %+v", fight)
	}
	modal := DecodeSceneLogits([]float32{-2, -2, 5.0, -2, -2, -2, -2, -2})
	if modal.IsFight || modal.Label != "pause_dialog" || modal.Prob < 0.95 {
		t.Fatalf("unexpected modal scene decode: %+v", modal)
	}
}

func TestPreprocessBattleFrameAntiShortcutMasks(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 416, 416))
	for y := 0; y < 416; y++ {
		for x := 0; x < 416; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 150, B: 100, A: 255})
		}
	}
	out := PreprocessBattleFrame(img)
	if len(out) != 3*416*416 {
		t.Fatalf("unexpected battle tensor length %d", len(out))
	}
	// Top HUD (y=20, x=200) must be masked to 0
	if out[20*416+200] != 0 {
		t.Fatalf("top HUD should be zeroed out, got %v", out[20*416+200])
	}
	// Bottom-right button area (y=320, x=350) must be masked to 0
	if out[320*416+350] != 0 {
		t.Fatalf("bottom-right buttons should be zeroed out, got %v", out[320*416+350])
	}
	// Center arena (y=208, x=208) must remain intact
	if out[208*416+208] < 0.7 {
		t.Fatalf("center arena should be preserved, got %v", out[208*416+208])
	}
}

func TestDecodeBeadLogitsAndSafetyVeto(t *testing.T) {
	// 4 active slots: 3 lit + 1 dark + 2 absent, offset=9px (class 1)
	slots := make([]float32, 24)
	set := func(s int, cls int, hi float32) {
		for c := 0; c < 4; c++ {
			slots[s*4+c] = -3.0
		}
		slots[s*4+cls] = hi
	}
	set(0, int(BeadLit), 4.0)
	set(1, int(BeadLit), 4.0)
	set(2, int(BeadLit), 4.0)
	set(3, int(BeadDark), 4.0)
	set(4, int(BeadAbsent), 4.0)
	set(5, int(BeadAbsent), 4.0)

	pred := DecodeBeadLogits(slots, []float32{-1.0, 3.0, -1.0}, 0.65)
	if !pred.Safe || pred.LitCount != 3 || pred.ActiveSlots != 4 || pred.EnergyOffset != 9 {
		t.Fatalf("unexpected clean decode: %+v", pred)
	}

	// Mark slot 2 as Unknown -> must veto cleanly (Safe=false, LitCount=-1)
	set(2, int(BeadUnknown), 4.0)
	vetoed := DecodeBeadLogits(slots, []float32{3.0, -1.0, -1.0}, 0.65)
	if vetoed.Safe || vetoed.LitCount != -1 {
		t.Fatalf("expected safety veto on unknown slot, got %+v", vetoed)
	}

	// Impossible non-monotonic pattern DDDDAL (Lit after Absent) -> must veto cleanly!
	set(0, int(BeadDark), 4.0)
	set(1, int(BeadDark), 4.0)
	set(2, int(BeadDark), 4.0)
	set(3, int(BeadDark), 4.0)
	set(4, int(BeadAbsent), 4.0)
	set(5, int(BeadLit), 4.0)
	nonMono := DecodeBeadLogits(slots, []float32{3.0, -1.0, -1.0}, 0.65)
	if nonMono.Safe || nonMono.LitCount != -1 {
		t.Fatalf("expected monotonicity veto on DDDDAL, got %+v", nonMono)
	}
}

func TestAvatarGalleryStrictOODAndZeroRetrainAppend(t *testing.T) {
	dir := t.TempDir()
	metaP := filepath.Join(dir, "avatar_gallery_128d.json")
	binP := filepath.Join(dir, "avatar_gallery_128d.bin")

	meta := galleryMeta{
		Dim:   4,
		Count: 2,
		Classes: []AvatarEntry{
			{Cls: 0, ID: "1001", Name: "长门[秽土转生]"},
			{Cls: 1, ID: "1002", Name: "猿飞日斩[秽土转生]"},
		},
	}
	mb, _ := json.Marshal(meta)
	if err := os.WriteFile(metaP, mb, 0o644); err != nil {
		t.Fatal(err)
	}
	raw := []float32{1, 0, 0, 0, 0, 1, 0, 0}
	buf := make([]byte, len(raw)*4)
	for i, v := range raw {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	if err := os.WriteFile(binP, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	g, err := LoadAvatarGallery(metaP, binP)
	if err != nil {
		t.Fatalf("LoadAvatarGallery failed: %v", err)
	}

	// Exact match passes strict gate
	m1 := g.Match([]float32{0.98, 0.10, 0, 0}, 0.72, 0.08)
	if !m1.Matched || m1.Entry.Name != "长门[秽土转生]" {
		t.Fatalf("expected exact match, got %+v", m1)
	}

	// Lookalike halfway between 0 and 1 must be rejected for ambiguous margin!
	m2 := g.Match([]float32{0.71, 0.70, 0, 0}, 0.72, 0.08)
	if m2.Matched {
		t.Fatalf("expected OOD/margin rejection, got %+v", m2)
	}

	// Unseen OOD ninja along orthogonal axis must be rejected for low Top-1!
	m3 := g.Match([]float32{0, 0, 1, 0}, 0.72, 0.08)
	if m3.Matched || m3.RejectWhy != "below_top1_threshold" {
		t.Fatalf("expected below_top1_threshold rejection, got %+v", m3)
	}

	// Append new ninja without retraining -> immediately recognized!
	if err := g.AppendNinja(AvatarEntry{ID: "9999", Name: "新忍者[高招]"}, []float32{0, 0, 1, 0}); err != nil {
		t.Fatal(err)
	}
	m4 := g.Match([]float32{0, 0, 0.99, 0.05}, 0.72, 0.08)
	if !m4.Matched || m4.Entry.Name != "新忍者[高招]" {
		t.Fatalf("expected appended ninja match, got %+v", m4)
	}
}

func TestDecodeBattleEventsAndShadowComparator(t *testing.T) {
	dets := DecodeBattleEvents(
		[]int64{1, 3, 99},
		[]float32{10, 20, 80, 90, 100, 100, 200, 200, 0, 0, 10, 10},
		[]float32{0.85, 0.30, 0.99},
		0.50,
	)
	if len(dets) != 1 || dets[0].Class.Name != "sub_smoke" || dets[0].Class.Cooldown != 15 {
		t.Fatalf("unexpected decoded battle events: %+v", dets)
	}

	var sc ShadowComparator
	if sc.RecordBead(3, BeadPrediction{Safe: true, LitCount: 3}) {
		t.Fatal("expected agreement")
	}
	if !sc.RecordBead(3, BeadPrediction{Safe: true, LitCount: 2}) {
		t.Fatal("expected disagreement")
	}
	sc.RecordBead(3, BeadPrediction{Safe: false, LitCount: -1})
	st := sc.Snapshot()
	if st.BeadFrames != 3 || st.BeadBothValid != 2 || st.BeadExactAgree != 1 || st.BeadNeuralVetoed != 1 {
		t.Fatalf("unexpected shadow stats: %+v", st)
	}
}
