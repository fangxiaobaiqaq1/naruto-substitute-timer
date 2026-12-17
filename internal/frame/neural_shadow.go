package frame

import (
	"image"
	"time"
)

// NeuralBeadSide holds M1 (BeadNetTiny INT8) shadow output for one player side.
type NeuralBeadSide struct {
	Lit          int       `json:"lit"` // -1 when vetoed/unknown
	ActiveSlots  int       `json:"active_slots"`
	EnergyOffset int       `json:"energy_offset"` // 0, 9, or 13 px
	Safe         bool      `json:"safe"`
	MinProb      float32   `json:"min_prob"`
	Slots        [6]string `json:"slots"` // "dark", "lit", "absent", "unknown"
	ClassicLit   int       `json:"classic_lit"`
	Disagreed    bool      `json:"disagreed"`
}

// NeuralAvatarSide holds M3 (MobileNetV4-Small INT8) shadow output for one player side.
type NeuralAvatarSide struct {
	Matched     bool    `json:"matched"`
	NinjaID     string  `json:"ninja_id,omitempty"`
	NinjaName   string  `json:"ninja_name,omitempty"`
	Score       float32 `json:"score"`
	Margin      float32 `json:"margin"`
	RejectWhy   string  `json:"reject_why,omitempty"`
	ClassicName string  `json:"classic_name,omitempty"`
	Disagreed   bool    `json:"disagreed"`
}

// NeuralBattleHit holds one NMS-free detection from M2 (DEIMv2-Femto INT8) in 416x416 pixel space.
type NeuralBattleHit struct {
	ClassID  int        `json:"class_id"`
	Name     string     `json:"name"`
	CN       string     `json:"cn"`
	Group    string     `json:"group"` // "substitute", "scroll", "summon"
	Score    float32    `json:"score"`
	Box      [4]float32 `json:"box"` // [x0, y0, x1, y1] in 416x416 coordinates
	Cooldown int        `json:"cooldown"`
}

// NeuralShadow attaches the latest asynchronous AI shadow-mode observation to a
// captured Frame for live comparison and Instant Replay (即时回放) diagnostics.
// It is strictly read-only telemetry and never alters production timer clocks.
type NeuralShadow struct {
	Enabled         bool              `json:"enabled"`
	Provider        string            `json:"provider,omitempty"` // "directml", "cpu", "unavailable"
	EvaluatedAt     time.Time         `json:"evaluated_at,omitempty"`
	SourceWidth     int               `json:"source_width"`
	SourceHeight    int               `json:"source_height"`
	ROISource       string            `json:"roi_source,omitempty"`
	LeftBeadRect    image.Rectangle   `json:"left_bead_rect"`
	RightBeadRect   image.Rectangle   `json:"right_bead_rect"`
	LeftAvatarRect  image.Rectangle   `json:"left_avatar_rect"`
	RightAvatarRect image.Rectangle   `json:"right_avatar_rect"`
	LeftBead        NeuralBeadSide    `json:"left_bead"`
	RightBead       NeuralBeadSide    `json:"right_bead"`
	LeftAvatar      NeuralAvatarSide  `json:"left_avatar"`
	RightAvatar     NeuralAvatarSide  `json:"right_avatar"`
	BattleHits      []NeuralBattleHit `json:"battle_hits,omitempty"`
	SceneLabel      string            `json:"scene_label,omitempty"`
	SceneProb       float32           `json:"scene_prob,omitempty"`
	M0LatencyMS     float64           `json:"m0_latency_ms,omitempty"`
	ModalGatedCount uint64            `json:"modal_gated_count,omitempty"`
	M1LatencyMS     float64           `json:"m1_latency_ms"`
	M3LatencyMS     float64           `json:"m3_latency_ms"`
	M2LatencyMS     float64           `json:"m2_latency_ms"`
	BeadAgreeRate   float64           `json:"bead_agree_rate"`
	BeadDisagrees   uint64            `json:"bead_disagrees"`
	AvatarAgreeRate float64           `json:"avatar_agree_rate"`
	VisualSubCount    uint64 `json:"visual_sub_count"`
	ClassicSubCount   uint64 `json:"classic_sub_count"`
	StaticSubFiltered uint64 `json:"static_sub_filtered,omitempty"`
	LockedLeftScroll  string `json:"locked_left_scroll,omitempty"`
	LockedRightScroll string `json:"locked_right_scroll,omitempty"`
	LastDiffSummary   string `json:"last_diff_summary,omitempty"`
}
