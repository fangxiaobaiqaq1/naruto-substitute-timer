//go:build (windows && amd64 && cgo) || ocrhost

package neural

import (
	"fmt"
	"image"

	ort "github.com/yalue/onnxruntime_go"
)

// SceneSession wraps M0 (hud_scene_int8.onnx, SceneNetTiny 160x96 8-class UI scene classifier).
type SceneSession struct {
	sess *ort.DynamicAdvancedSession
}

// NewSceneSession loads hud_scene_int8.onnx using the shared ONNX Runtime environment.
func NewSceneSession(modelPath string, opts *ort.SessionOptions) (*SceneSession, error) {
	s, err := ort.NewDynamicAdvancedSession(
		modelPath,
		[]string{"scene_rgb"},
		[]string{"scene_logits"},
		opts,
	)
	if err != nil {
		return nil, fmt.Errorf("open M0 scene session: %w", err)
	}
	return &SceneSession{sess: s}, nil
}

func (s *SceneSession) Close() error {
	if s == nil || s.sess == nil {
		return nil
	}
	return s.sess.Destroy()
}

// Infer runs M0 on a full game frame and returns the 8-class scene classification.
func (s *SceneSession) Infer(src image.Image) (ScenePrediction, error) {
	return s.InferTensor(PreprocessSceneFrame(src))
}

// InferTensor runs M0 directly on a preprocessed 1x3x96x160 RGB float32 NCHW slice.
func (s *SceneSession) InferTensor(input []float32) (ScenePrediction, error) {
	inTensor, err := ort.NewTensor(ort.NewShape(1, 3, SceneInputHeight, SceneInputWidth), input)
	if err != nil {
		return ScenePrediction{}, err
	}
	defer inTensor.Destroy()

	outputs := []ort.Value{nil}
	if err := s.sess.Run([]ort.Value{inTensor}, outputs); err != nil {
		return ScenePrediction{}, err
	}
	defer outputs[0].Destroy()

	outTensor, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return ScenePrediction{}, fmt.Errorf("unexpected M0 scene_logits tensor type")
	}
	return DecodeSceneLogits(outTensor.GetData()), nil
}

// BeadSession wraps M1 (hud_beads_int8.onnx) via the already-embedded ONNX Runtime DLL.
type BeadSession struct {
	sess *ort.DynamicAdvancedSession
}

// NewBeadSession loads hud_beads_int8.onnx (or fp32) using shared ONNX Runtime environment.
func NewBeadSession(modelPath string, opts *ort.SessionOptions) (*BeadSession, error) {
	s, err := ort.NewDynamicAdvancedSession(
		modelPath,
		[]string{"bead_strip"},
		[]string{"slot_logits", "offset_logits"},
		opts,
	)
	if err != nil {
		return nil, fmt.Errorf("open M1 bead session: %w", err)
	}
	return &BeadSession{sess: s}, nil
}

func (b *BeadSession) Close() error {
	if b == nil || b.sess == nil {
		return nil
	}
	return b.sess.Destroy()
}

// Infer runs M1 on a cropped HUD bead strip and decodes slot states with safety gating.
func (b *BeadSession) Infer(src image.Image, rect image.Rectangle, flipHorizontal bool, minSlotProb float32) (BeadPrediction, error) {
	return b.InferTensor(PreprocessBeadStrip(src, rect, flipHorizontal), minSlotProb)
}

// InferTensor runs M1 directly on a preprocessed 1x3x64x192 RGB float32 NCHW slice.
func (b *BeadSession) InferTensor(input []float32, minSlotProb float32) (BeadPrediction, error) {
	inTensor, err := ort.NewTensor(ort.NewShape(1, 3, BeadInputHeight, BeadInputWidth), input)
	if err != nil {
		return BeadPrediction{}, err
	}
	defer inTensor.Destroy()

	outputs := []ort.Value{nil, nil}
	if err := b.sess.Run([]ort.Value{inTensor}, outputs); err != nil {
		return BeadPrediction{}, err
	}
	defer outputs[0].Destroy()
	defer outputs[1].Destroy()

	slotOut, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return BeadPrediction{}, fmt.Errorf("unexpected M1 slot_logits tensor type")
	}
	offOut, ok := outputs[1].(*ort.Tensor[float32])
	if !ok {
		return BeadPrediction{}, fmt.Errorf("unexpected M1 offset_logits tensor type")
	}
	return DecodeBeadLogits(slotOut.GetData(), offOut.GetData(), minSlotProb), nil
}

// InferBatch2 runs M1 on two concatenated 3x64x192 NCHW strips in a single [2, 3, 64, 192]
// dispatch, halving DirectML GPU submission & fence-wait overhead on live fighting frames.
func (b *BeadSession) InferBatch2(batch2 []float32, minSlotProb float32) (BeadPrediction, BeadPrediction, error) {
	inTensor, err := ort.NewTensor(ort.NewShape(2, 3, BeadInputHeight, BeadInputWidth), batch2)
	if err != nil {
		return BeadPrediction{}, BeadPrediction{}, err
	}
	defer inTensor.Destroy()

	outputs := []ort.Value{nil, nil}
	if err := b.sess.Run([]ort.Value{inTensor}, outputs); err != nil {
		return BeadPrediction{}, BeadPrediction{}, err
	}
	defer outputs[0].Destroy()
	defer outputs[1].Destroy()

	slotOut, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return BeadPrediction{}, BeadPrediction{}, fmt.Errorf("unexpected M1 slot_logits tensor type")
	}
	offOut, ok := outputs[1].(*ort.Tensor[float32])
	if !ok {
		return BeadPrediction{}, BeadPrediction{}, fmt.Errorf("unexpected M1 offset_logits tensor type")
	}
	slots := slotOut.GetData()
	offs := offOut.GetData()
	if len(slots) < 48 || len(offs) < 6 {
		return BeadPrediction{}, BeadPrediction{}, fmt.Errorf("unexpected M1 batch2 output len: slots=%d offs=%d", len(slots), len(offs))
	}
	left := DecodeBeadLogits(slots[:24], offs[:3], minSlotProb)
	right := DecodeBeadLogits(slots[24:48], offs[3:6], minSlotProb)
	return left, right, nil
}

// AvatarSession wraps M3 (avatar_emb_int8.onnx) + AvatarGallery.
type AvatarSession struct {
	sess    *ort.DynamicAdvancedSession
	Gallery *AvatarGallery
}

func NewAvatarSession(modelPath, galleryMetaPath, galleryBinPath string, opts *ort.SessionOptions) (*AvatarSession, error) {
	gal, err := LoadAvatarGallery(galleryMetaPath, galleryBinPath)
	if err != nil {
		return nil, err
	}
	s, err := ort.NewDynamicAdvancedSession(
		modelPath,
		[]string{"avatar_rgb"},
		[]string{"embedding_128d"},
		opts,
	)
	if err != nil {
		return nil, fmt.Errorf("open M3 avatar session: %w", err)
	}
	return &AvatarSession{sess: s, Gallery: gal}, nil
}

func (a *AvatarSession) Close() error {
	if a == nil || a.sess == nil {
		return nil
	}
	return a.sess.Destroy()
}

// Embed computes the 128D L2-normalized embedding for a cropped avatar patch.
func (a *AvatarSession) Embed(src image.Image, rect image.Rectangle, flipHorizontal bool) ([]float32, error) {
	return a.EmbedTensor(PreprocessAvatar(src, rect, flipHorizontal))
}

// EmbedTensor computes the 128D L2-normalized embedding directly from a 1x3x64x64 float32 NCHW tensor.
func (a *AvatarSession) EmbedTensor(input []float32) ([]float32, error) {
	inTensor, err := ort.NewTensor(ort.NewShape(1, 3, 64, 64), input)
	if err != nil {
		return nil, err
	}
	defer inTensor.Destroy()

	outputs := []ort.Value{nil}
	if err := a.sess.Run([]ort.Value{inTensor}, outputs); err != nil {
		return nil, err
	}
	defer outputs[0].Destroy()

	embOut, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return nil, fmt.Errorf("unexpected M3 embedding tensor type")
	}
	data := embOut.GetData()
	cp := make([]float32, len(data))
	copy(cp, data)
	return cp, nil
}

// Match extracts the avatar embedding and runs strict Top-1 + Margin gallery matching.
func (a *AvatarSession) Match(src image.Image, rect image.Rectangle, flipHorizontal bool, minScore, minMargin float32) (AvatarMatch, error) {
	emb, err := a.Embed(src, rect, flipHorizontal)
	if err != nil {
		return AvatarMatch{}, err
	}
	return a.Gallery.Match(emb, minScore, minMargin), nil
}

// MatchTensor matches a preprocessed 1x3x64x64 float32 NCHW tensor against the gallery.
func (a *AvatarSession) MatchTensor(input []float32, minScore, minMargin float32) (AvatarMatch, error) {
	emb, err := a.EmbedTensor(input)
	if err != nil {
		return AvatarMatch{}, err
	}
	return a.Gallery.Match(emb, minScore, minMargin), nil
}

// MatchBatch2 embeds and matches two concatenated 3x64x64 avatars in a single [2, 3, 64, 64]
// dispatch, cutting DirectML GPU launches in half on round start / periodic refresh.
func (a *AvatarSession) MatchBatch2(batch2 []float32, minScore, minMargin float32) (AvatarMatch, AvatarMatch, error) {
	inTensor, err := ort.NewTensor(ort.NewShape(2, 3, 64, 64), batch2)
	if err != nil {
		return AvatarMatch{}, AvatarMatch{}, err
	}
	defer inTensor.Destroy()

	outputs := []ort.Value{nil}
	if err := a.sess.Run([]ort.Value{inTensor}, outputs); err != nil {
		return AvatarMatch{}, AvatarMatch{}, err
	}
	defer outputs[0].Destroy()

	embOut, ok := outputs[0].(*ort.Tensor[float32])
	if !ok {
		return AvatarMatch{}, AvatarMatch{}, fmt.Errorf("unexpected M3 embedding tensor type")
	}
	data := embOut.GetData()
	dim := a.Gallery.Dim
	if dim <= 0 {
		dim = 128
	}
	if len(data) < 2*dim {
		return AvatarMatch{}, AvatarMatch{}, fmt.Errorf("unexpected M3 batch2 output len: %d", len(data))
	}
	return a.Gallery.Match(data[:dim], minScore, minMargin), a.Gallery.Match(data[dim:2*dim], minScore, minMargin), nil
}

// BattleSession wraps M2 (battle_events_int8.onnx, DEIMv2-Femto NMS-free 416x416).
type BattleSession struct {
	sess *ort.DynamicAdvancedSession
}

func NewBattleSession(modelPath string, opts *ort.SessionOptions) (*BattleSession, error) {
	s, err := ort.NewDynamicAdvancedSession(
		modelPath,
		[]string{"images", "orig_target_sizes"},
		[]string{"labels", "boxes", "scores"},
		opts,
	)
	if err != nil {
		return nil, fmt.Errorf("open M2 battle session: %w", err)
	}
	return &BattleSession{sess: s}, nil
}

func (m *BattleSession) Close() error {
	if m == nil || m.sess == nil {
		return nil
	}
	return m.sess.Destroy()
}

// Detect masks all HUD regions, runs DEIMv2-Femto (416x416), and returns detections above scoreThresh.
func (m *BattleSession) Detect(src image.Image, scoreThresh float32) ([]BattleDetection, error) {
	return m.DetectTensor(PreprocessBattleFrame(src), scoreThresh)
}

// DetectTensor runs DEIMv2-Femto directly on a preprocessed 1x3x416x416 masked RGB float32 NCHW slice.
func (m *BattleSession) DetectTensor(input []float32, scoreThresh float32) ([]BattleDetection, error) {
	imgTensor, err := ort.NewTensor(ort.NewShape(1, 3, 416, 416), input)
	if err != nil {
		return nil, err
	}
	defer imgTensor.Destroy()

	sizeTensor, err := ort.NewTensor(ort.NewShape(1, 2), []int64{416, 416})
	if err != nil {
		return nil, err
	}
	defer sizeTensor.Destroy()

	outputs := []ort.Value{nil, nil, nil}
	if err := m.sess.Run([]ort.Value{imgTensor, sizeTensor}, outputs); err != nil {
		return nil, err
	}
	defer outputs[0].Destroy()
	defer outputs[1].Destroy()
	defer outputs[2].Destroy()

	labels, ok1 := outputs[0].(*ort.Tensor[int64])
	boxes, ok2 := outputs[1].(*ort.Tensor[float32])
	scores, ok3 := outputs[2].(*ort.Tensor[float32])
	if !ok1 || !ok2 || !ok3 {
		return nil, fmt.Errorf("unexpected M2 output tensor types")
	}
	return DecodeBattleEvents(labels.GetData(), boxes.GetData(), scores.GetData(), scoreThresh), nil
}
