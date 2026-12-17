package neural

import (
	"image"
	"math"

	xdraw "golang.org/x/image/draw"
)

// BeadSlotState matches M1 (BeadNetTiny) output classes 0..3.
type BeadSlotState uint8

const (
	BeadDark    BeadSlotState = 0
	BeadLit     BeadSlotState = 1
	BeadAbsent  BeadSlotState = 2
	BeadUnknown BeadSlotState = 3
)

// BeadPrediction is the decoded output of M1 (hud_beads_int8.onnx).
type BeadPrediction struct {
	Slots        [6]BeadSlotState
	SlotProbs    [6]float32
	EnergyOffset int     // 0, 9, or 13 px
	LitCount     int     // -1 when any active slot is Unknown or below confidence threshold
	ActiveSlots  int     // count of non-absent slots
	Safe         bool    // true iff no slot triggered unknown/low-confidence safety veto
	MinSlotProb  float32 // minimum softmax probability among the 6 slots
}

// BattleEventClass describes one of the 19 classes of M2 (DEIMv2-Femto).
type BattleEventClass struct {
	ID       int
	Name     string
	CN       string
	Group    string // "substitute", "scroll", "summon"
	Cooldown int    // seconds
}

// DefaultBattleClasses matches /hdd/naruto-ai/train/configs/m2_classes_v2.json (43 classes:
// 3 substitutes + 17 scrolls + 23 full summons).
var DefaultBattleClasses = []BattleEventClass{
	{0, "sub_log", "替身木头", "substitute", 15},
	{1, "sub_smoke", "替身白烟", "substitute", 15},
	{2, "sub_skin", "替身皮肤", "substitute", 15},
	{3, "scroll_bati", "霸体", "scroll", 32},
	{4, "scroll_qixuan", "气旋", "scroll", 18},
	{5, "scroll_san", "解术·散", "scroll", 25},
	{6, "scroll_dongxue", "冻雪", "scroll", 25},
	{7, "scroll_leidian", "雷电击", "scroll", 12},
	{8, "scroll_chakra", "查克拉", "scroll", 25},
	{9, "scroll_didong", "地动", "scroll", 25},
	{10, "scroll_fengsha", "风杀阵", "scroll", 25},
	{11, "scroll_shuriken", "手里剑护身", "scroll", 20},
	{12, "scroll_zhenkong", "真空波", "scroll", 18},
	{13, "scroll_qiancha", "扦插", "scroll", 25},
	{14, "scroll_yahai", "压害", "scroll", 20},
	{15, "scroll_lieyan", "裂炎弹", "scroll", 18},
	{16, "scroll_yanchuixue", "燕吹雪", "scroll", 20},
	{17, "scroll_haoyan", "豪炎矢", "scroll", 18},
	{18, "scroll_shuichongbo", "水冲波", "scroll", 25},
	{19, "scroll_laiqu", "来去手里剑", "scroll", 20},
	{20, "summon_panda", "熊猫", "summon", 60},
	{21, "summon_crab", "螃蟹", "summon", 60},
	{22, "summon_enma", "猿魔", "summon", 60},
	{23, "summon_katsuyu", "蛞蝓", "summon", 60},
	{24, "summon_matatabi", "二尾", "summon", 60},
	{25, "summon_baku", "梦貘", "summon", 60},
	{26, "summon_clam", "蜃", "summon", 60},
	{27, "summon_manda", "万蛇", "summon", 60},
	{28, "summon_ninken", "忍犬", "summon", 60},
	{29, "summon_ningame", "忍龟", "summon", 60},
	{30, "summon_gamakichi", "蛤蟆吉", "summon", 60},
	{31, "summon_aoda", "蓝蛇", "summon", 60},
	{32, "summon_sages", "蛤蟆仙人", "summon", 60},
	{33, "summon_kamaitachi", "镰鼬", "summon", 60},
	{34, "summon_ibuse", "山椒鱼", "summon", 60},
	{35, "summon_shark", "鲛鲨", "summon", 60},
	{36, "summon_gamaken", "蛤蟆健", "summon", 60},
	{37, "summon_crow", "乌鸦", "summon", 60},
	{38, "summon_gamatatsu", "蛤蟆龙", "summon", 60},
	{39, "summon_gamahiro", "蛤蟆广", "summon", 60},
	{40, "summon_ox", "巨牛", "summon", 60},
	{41, "summon_hawk", "鹰", "summon", 60},
	{42, "summon_garaga", "辛牙", "summon", 60},
}

// BattleDetection represents one NMS-free detection from M2 (DEIMv2-Femto).
type BattleDetection struct {
	ClassID int
	Class   BattleEventClass
	Score   float32
	Box     [4]float32 // [x0, y0, x1, y1] in 416x416 input pixel coordinates
}

// AntiShortcutMasksNorm matches /hdd/naruto-ai/train/configs/m2_classes_v2.json.
// All HUD bars, left chat emoji icon, timers, buttons, and joystick regions are zeroed out before M2 inference.
var AntiShortcutMasksNorm = [][4]float64{
	{0.00, 0.00, 1.00, 0.19},  // top HUD (HP, timer, avatars, beads)
	{0.00, 0.28, 0.065, 0.45}, // left-edge chat emoji icon
	{0.85, 0.19, 1.00, 1.00},  // right edge buttons/UI
	{0.62, 0.50, 1.00, 1.00},  // bottom-right skill/sub/scroll/summon cluster
	{0.00, 0.62, 0.24, 1.00},  // bottom-left virtual joystick
}

const (
	BeadInputWidth   = 192
	BeadInputHeight  = 64
	SceneInputWidth  = 160
	SceneInputHeight = 96
)

// DefaultSceneClasses matches M0 SceneNetTiny (hud_scene_int8.onnx) 8-class UI scene order.
var DefaultSceneClasses = []string{
	"fight_duel",
	"fight_training",
	"pause_dialog",
	"vs_3v3",
	"vs_swap",
	"pick_ban",
	"result",
	"lobby_other",
}

// ScenePrediction is the decoded output of M0 (hud_scene_int8.onnx).
type ScenePrediction struct {
	ClassID   int
	Label     string
	Prob      float32
	FightProb float32 // P(fight_duel) + P(fight_training)
	IsFight   bool    // true for fight_duel (0) or fight_training (1)
}

// PreprocessBeadStrip resizes rect from src to 192x64 RGB float32 NCHW in [0, 1].
// Set flipHorizontal=true for the right-side player so slot 0 is always nearest the avatar.
func PreprocessBeadStrip(src image.Image, rect image.Rectangle, flipHorizontal bool) []float32 {
	return preprocessRGBNCHW(src, rect, BeadInputWidth, BeadInputHeight, flipHorizontal, nil)
}

// PreprocessSceneFrame resizes the full frame to 160x96 RGB float32 NCHW in [0, 1] for M0.
func PreprocessSceneFrame(src image.Image) []float32 {
	return preprocessRGBNCHW(src, src.Bounds(), SceneInputWidth, SceneInputHeight, false, nil)
}

// DecodeSceneLogits decodes M0 (SceneNetTiny) 8-class logits into ScenePrediction.
func DecodeSceneLogits(logits []float32) ScenePrediction {
	n := len(DefaultSceneClasses)
	if len(logits) < n {
		return ScenePrediction{ClassID: -1, Label: "unknown", FightProb: 1.0, IsFight: true}
	}
	maxVal := logits[0]
	cid := 0
	for i := 1; i < n; i++ {
		if logits[i] > maxVal {
			maxVal = logits[i]
			cid = i
		}
	}
	var sum float64
	var exps [8]float64
	for i := 0; i < n; i++ {
		e := math.Exp(float64(logits[i] - maxVal))
		exps[i] = e
		sum += e
	}
	var prob, fightProb float32
	if sum > 0 {
		prob = float32(exps[cid] / sum)
		fightProb = float32((exps[0] + exps[1]) / sum)
	}
	return ScenePrediction{
		ClassID:   cid,
		Label:     DefaultSceneClasses[cid],
		Prob:      prob,
		FightProb: fightProb,
		IsFight:   cid == 0 || cid == 1,
	}
}

// PreprocessAvatar resizes rect from src to 64x64 RGB float32 NCHW in [0, 1].
func PreprocessAvatar(src image.Image, rect image.Rectangle, flipHorizontal bool) []float32 {
	const outW, outH = 64, 64
	return preprocessRGBNCHW(src, rect, outW, outH, flipHorizontal, nil)
}

// PreprocessBattleFrame resizes full frame to 416x416 RGB float32 NCHW in [0, 1]
// and blacks out all AntiShortcutMasksNorm HUD regions (matching DEIMv2-Femto training).
func PreprocessBattleFrame(src image.Image) []float32 {
	const outW, outH = 416, 416
	return preprocessRGBNCHW(src, src.Bounds(), outW, outH, false, AntiShortcutMasksNorm)
}

func preprocessRGBNCHW(src image.Image, rect image.Rectangle, outW, outH int, flipH bool, masks [][4]float64) []float32 {
	resized := image.NewRGBA(image.Rect(0, 0, outW, outH))
	xdraw.BiLinear.Scale(resized, resized.Bounds(), src, rect, xdraw.Src, nil)

	for _, m := range masks {
		x0 := max(0, int(math.Round(m[0]*float64(outW))))
		y0 := max(0, int(math.Round(m[1]*float64(outH))))
		x1 := min(outW, int(math.Round(m[2]*float64(outW))))
		y1 := min(outH, int(math.Round(m[3]*float64(outH))))
		for y := y0; y < y1; y++ {
			off := y*resized.Stride + x0*4
			for x := x0; x < x1; x++ {
				resized.Pix[off] = 0
				resized.Pix[off+1] = 0
				resized.Pix[off+2] = 0
				off += 4
			}
		}
	}

	plane := outW * outH
	out := make([]float32, 3*plane)
	const inv255 = float32(1.0 / 255.0)
	for y := 0; y < outH; y++ {
		rowOff := y * resized.Stride
		for x := 0; x < outW; x++ {
			sx := x
			if flipH {
				sx = outW - 1 - x
			}
			px := rowOff + sx*4
			idx := y*outW + x
			out[idx] = float32(resized.Pix[px]) * inv255
			out[plane+idx] = float32(resized.Pix[px+1]) * inv255
			out[2*plane+idx] = float32(resized.Pix[px+2]) * inv255
		}
	}
	return out
}

// DecodeBeadLogits decodes M1 outputs: slotLogits [24] (6x4) and offsetLogits [3].
// Enforces the strict safety boundary: any Unknown slot or low-confidence slot (< minSlotProb)
// yields Safe=false and LitCount=-1 ("prefer unknown over misidentification").
func DecodeBeadLogits(slotLogits []float32, offsetLogits []float32, minSlotProb float32) BeadPrediction {
	var pred BeadPrediction
	pred.LitCount = -1
	pred.MinSlotProb = 1.0
	if len(slotLogits) < 24 {
		return pred
	}
	if minSlotProb <= 0 {
		minSlotProb = 0.65
	}

	lit := 0
	active := 0
	safe := true
	for s := 0; s < 6; s++ {
		row := slotLogits[s*4 : (s+1)*4]
		cls, prob := argmaxSoftmax(row)
		st := BeadSlotState(cls)
		pred.Slots[s] = st
		pred.SlotProbs[s] = prob
		if prob < pred.MinSlotProb {
			pred.MinSlotProb = prob
		}
		if st == BeadUnknown || prob < minSlotProb {
			safe = false
		}
		if st != BeadAbsent {
			active++
		}
		if st == BeadLit {
			lit++
		}
	}

	if len(offsetLogits) >= 3 {
		offCls, _ := argmaxSoftmax(offsetLogits[:3])
		switch offCls {
		case 1:
			pred.EnergyOffset = 9
		case 2:
			pred.EnergyOffset = 13
		default:
			pred.EnergyOffset = 0
		}
	}

	// Structural monotonicity guard: real Naruto Mobile bead strips are ALWAYS strictly L* D* A*
	// (Lit cannot appear after Dark/Absent; Dark cannot appear after Absent). Reject impossible patterns like DDDDLA/DDDDAL!
	seenDark := false
	seenAbsent := false
	for s := 0; s < 6; s++ {
		switch pred.Slots[s] {
		case BeadLit:
			if seenDark || seenAbsent {
				safe = false
			}
		case BeadDark:
			if seenAbsent {
				safe = false
			}
			seenDark = true
		case BeadAbsent:
			seenAbsent = true
		}
	}

	pred.ActiveSlots = active
	pred.Safe = safe && active >= 2
	if pred.Safe {
		pred.LitCount = lit
	}
	return pred
}

// DecodeBattleEvents filters NMS-free DEIMv2-Femto outputs (labels, boxes, scores) above scoreThresh.
func DecodeBattleEvents(labels []int64, boxes []float32, scores []float32, scoreThresh float32) []BattleDetection {
	n := min(len(labels), len(scores))
	if len(boxes) < n*4 {
		n = len(boxes) / 4
	}
	var out []BattleDetection
	for i := 0; i < n; i++ {
		sc := scores[i]
		if sc < scoreThresh {
			continue
		}
		cid := int(labels[i])
		if cid < 0 || cid >= len(DefaultBattleClasses) {
			continue
		}
		b := boxes[i*4 : (i+1)*4]
		out = append(out, BattleDetection{
			ClassID: cid,
			Class:   DefaultBattleClasses[cid],
			Score:   sc,
			Box:     [4]float32{b[0], b[1], b[2], b[3]},
		})
	}
	return out
}

func argmaxSoftmax(logits []float32) (int, float32) {
	maxVal := logits[0]
	best := 0
	for i := 1; i < len(logits); i++ {
		if logits[i] > maxVal {
			maxVal = logits[i]
			best = i
		}
	}
	var sum float64
	for _, v := range logits {
		sum += math.Exp(float64(v - maxVal))
	}
	if sum <= 0 {
		return best, 0
	}
	return best, float32(1.0 / sum)
}
