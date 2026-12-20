package config

import (
	"os"

	"narutotimer/internal/domain"
)

const SchemaVersion = 1

type Config struct {
	SchemaVersion int            `json:"schemaVersion"`
	Device        DeviceConfig   `json:"device"`
	Capture       CaptureConfig  `json:"capture"`
	Layout        LayoutConfig   `json:"layout"`
	Vision        VisionConfig   `json:"vision"`
	Scene         SceneConfig    `json:"scene"`
	Sequence      SequenceConfig `json:"sequence"`
	Tracking      TrackingConfig `json:"tracking"`
	Debug         DebugConfig    `json:"debug"`
	UI            UIConfig       `json:"ui"`
}

// SceneConfig 是场景模板门闩的策略。模板清单在 manifest，这里只写表决规则。
type SceneConfig struct {
	Enabled        bool     `json:"enabled"`
	Manifest       string   `json:"manifest"`
	FightScenes    []string `json:"fightScenes"`
	EndScenes      []string `json:"endScenes"`
	HoldScenes     []string `json:"holdScenes"`
	MinFightScore  float64  `json:"minFightScore"`
	MinOtherScore  float64  `json:"minOtherScore"`
	Margin         float64  `json:"margin"`
	UncertainBelow float64  `json:"uncertainBelow"`
}

type DeviceConfig struct {
	ProcessNames     []string `json:"processNames"`
	TitlePatterns    []string `json:"titlePatterns"`
	SelectionPolicy  string   `json:"selectionPolicy"`
	RestoreMinimized bool     `json:"restoreMinimized"`
}

type CaptureConfig struct {
	// Provider selects the primary emulator adapter. Empty keeps legacy MuMu behavior.
	Provider string               `json:"provider,omitempty"`
	MuMu     MuMuCaptureConfig    `json:"mumu"`
	Leidian  LeidianCaptureConfig `json:"leidian"`
	// PreferredMethods is the ordered method chain. Accepted values:
	// mumu-sdk, printwindow-fullcontent, and the 雷电 per-frame methods
	// leidian-window (PrintWindow of the LDPlayer render HWND),
	// leidian-adb-raw (uncompressed screencap over the adb host protocol)
	// and leidian-adb (adb exec-out screencap -p). Without explicit 雷电
	// entries the chain uses raw ADB followed by PNG. PreferWindow can
	// put the selected instance's render window first.
	PreferredMethods []string `json:"preferredMethods"`
	// TimeoutMS is the per-frame capture budget. 雷电 frame commands use a
	// timeout slightly below it (minimum 300 ms); setup commands such as
	// adb connect and ldconsole list2 keep a separate 5 s timeout.
	TimeoutMS int            `json:"timeoutMs"`
	HUDRegion NormalizedRect `json:"hudRegion"`
}

type MuMuCaptureConfig struct {
	Selection  string `json:"selection,omitempty"`
	InstallDir string `json:"installDir"`
	DLLPath    string `json:"dllPath"`
	Instance   int    `json:"instance"`
	DisplayID  int    `json:"displayId"`
	Package    string `json:"package"`
}

type LeidianCaptureConfig struct {
	Selection      string `json:"selection,omitempty"`
	InstallDir     string `json:"installDir"`
	ConsolePath    string `json:"consolePath"`
	ADBPath        string `json:"adbPath"`
	Index          int    `json:"index"`
	Serial         string `json:"serial"`
	Package        string `json:"package"`
	ConnectOnStart bool   `json:"connectOnStart"`
	PreferWindow   bool   `json:"preferWindow,omitempty"`
	// ADBServerPort is the local adb host server port used by
	// leidian-adb-raw. Zero means 5037.
	ADBServerPort int `json:"adbServerPort,omitempty"`
}

type NormalizedRect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type NormalizedPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type SideLayout struct {
	Search NormalizedRect `json:"search"`
	// NominalCenters are normalized in the fixed-height 1600x900 HUD
	// calibration space. Layout.ReferenceWidth/Height still describe the
	// scene/content transform and are not the HUD width basis.
	NominalCenters []NormalizedPoint `json:"nominalCenters"`
}

type LayoutConfig struct {
	PreferredProfile                   string                   `json:"preferredProfile"`
	Profiles                           map[string]LayoutProfile `json:"profiles,omitempty"`
	ReferenceWidth                     int                      `json:"referenceWidth"`
	ReferenceHeight                    int                      `json:"referenceHeight"`
	ContentMode                        string                   `json:"contentMode"`
	AutoAspectTolerance                float64                  `json:"autoAspectTolerance"`
	BeadsPerSide                       int                      `json:"beadsPerSide"`
	Left                               SideLayout               `json:"left"`
	Right                              SideLayout               `json:"right"`
	SearchRadiusX                      float64                  `json:"searchRadiusX"`
	SearchRadiusY                      float64                  `json:"searchRadiusY"`
	SpacingTolerance                   float64                  `json:"spacingTolerance"`
	MirrorTolerance                    float64                  `json:"mirrorTolerance"`
	RelocalizeAfterLowConfidenceFrames int                      `json:"relocalizeAfterLowConfidenceFrames"`
	// Calibration holds the player's own boxes; nil keeps the automatic layout.
	Calibration *RegionCalibration `json:"calibration,omitempty"`
}

// RegionCalibration is drawn by the player on one captured frame (see
// docs/区域校准.md). Rects are fractions of the whole frame; each one is
// independent and nil means automatic for that region and side.
type RegionCalibration struct {
	// Profile is the layout (camp/duel) of the frame the boxes were drawn on.
	Profile     string          `json:"profile"`
	LeftBeads   *NormalizedRect `json:"leftBeads,omitempty"`
	RightBeads  *NormalizedRect `json:"rightBeads,omitempty"`
	LeftAvatar  *NormalizedRect `json:"leftAvatar,omitempty"`
	RightAvatar *NormalizedRect `json:"rightAvatar,omitempty"`
}

// LayoutProfile keeps camp and duel calibration independent. Coordinates are
// normalized to the game content area, before window scaling or letterboxing.
type LayoutProfile struct {
	Left  SideLayout `json:"left"`
	Right SideLayout `json:"right"`
}

// Profile resolves legacy left/right as camp when an explicit camp is absent.
// The built-in duel profile has four verified slots; six require explicit data.
func (l LayoutConfig) Profile(name string) LayoutProfile {
	if p, ok := l.Profiles[name]; ok {
		return p
	}
	if name == "duel" {
		return DefaultDuelProfile()
	}
	return LayoutProfile{Left: l.Left, Right: l.Right}
}

func DefaultDuelProfile() LayoutProfile {
	points := func(xs ...float64) []NormalizedPoint {
		out := make([]NormalizedPoint, len(xs))
		for i, x := range xs {
			out[i] = NormalizedPoint{X: x / 1600, Y: 103.0 / 900}
		}
		return out
	}
	return LayoutProfile{
		Left:  SideLayout{Search: NormalizedRect{X: 0.04, Y: 0.07, Width: 0.18, Height: 0.09}, NominalCenters: points(172, 198, 223, 249)},
		Right: SideLayout{Search: NormalizedRect{X: 0.78, Y: 0.07, Width: 0.18, Height: 0.09}, NominalCenters: points(1423, 1398, 1373, 1348)},
	}
}

type HSVRange struct {
	HMin float64 `json:"hMin"`
	HMax float64 `json:"hMax"`
	SMin float64 `json:"sMin"`
	SMax float64 `json:"sMax"`
	VMin float64 `json:"vMin"`
	VMax float64 `json:"vMax"`
}

type VisionConfig struct {
	Dark                    []HSVRange `json:"dark"`
	Light                   []HSVRange `json:"light"`
	Gold                    []HSVRange `json:"gold"`
	SampleWidthReferencePX  float64    `json:"sampleWidthReferencePx"`
	SampleHeightReferencePX float64    `json:"sampleHeightReferencePx"`
	CoreScale               float64    `json:"coreScale"`
	ColorWeight             float64    `json:"colorWeight"`
	ShapeWeight             float64    `json:"shapeWeight"`
	PositionWeight          float64    `json:"positionWeight"`
	SymmetryWeight          float64    `json:"symmetryWeight"`
	UnknownBelow            float64    `json:"unknownBelow"`
	MinimumMargin           float64    `json:"minimumMargin"`
	ScreenFightThreshold    float64    `json:"screenFightThreshold"`
}

type SequenceConfig struct {
	Allowed                  [][]domain.BeadState `json:"allowed"`
	UnknownPenalty           float64              `json:"unknownPenalty"`
	MinimumDecodedConfidence float64              `json:"minimumDecodedConfidence"`
}

type TrackingConfig struct {
	PollIntervalMS       int     `json:"pollIntervalMs"`
	WindowFrames         int     `json:"windowFrames"`
	MinimumConfirmFrames int     `json:"minimumConfirmFrames"`
	EnterFightFrames     int     `json:"enterFightFrames"`
	LeaveFightFrames     int     `json:"leaveFightFrames"`
	StateChangeMargin    float64 `json:"stateChangeMargin"`
	UnknownHoldMS        int     `json:"unknownHoldMs"`
	StaleAfterMS         int     `json:"staleAfterMs"`
	ResetAfterMS         int     `json:"resetAfterMs"`
}

// DebugConfig: Directory holds diagnostics, bead dumps and crash.log;
// RetentionFiles is how many bead dump files are kept there (0 = all).
// SaveRaw, SaveAnnotated, SaveOnLowConfidence, MinimumIntervalMS and LogFile
// have no consumer; they stay so existing config.json files keep loading under
// strict decoding.
type DebugConfig struct {
	Enabled             bool   `json:"enabled"`
	Directory           string `json:"directory"`
	SaveRaw             bool   `json:"saveRaw"`
	SaveAnnotated       bool   `json:"saveAnnotated"`
	SaveOnLowConfidence bool   `json:"saveOnLowConfidence"`
	MinimumIntervalMS   int    `json:"minimumIntervalMs"`
	RetentionFiles      int    `json:"retentionFiles"`
	LogFile             string `json:"logFile"`
}

// DebugOn 只认配置和环境变量，不猜。NARUTO_DEBUG=1 或 debug.enabled=true。
func (c Config) DebugOn() bool {
	if c.Debug.Enabled {
		return true
	}
	v := os.Getenv("NARUTO_DEBUG")
	return v == "1" || v == "true" || v == "TRUE"
}

type UIConfig struct {
	AutoTextRecognition bool `json:"autoTextRecognition"`
	// PreMatchSideRecognition reads VS footer accounts independently of battle-name OCR.
	PreMatchSideRecognition   bool    `json:"preMatchSideRecognition"`
	PollIntervalMS            int     `json:"pollIntervalMs"`
	IdlePollIntervalMS        int     `json:"idlePollIntervalMs"`
	WindowWidth               int     `json:"windowWidth"`
	WindowHeight              int     `json:"windowHeight"`
	MiniWidth                 int     `json:"miniWidth"`
	MiniHeight                int     `json:"miniHeight"`
	SubstituteCooldownSeconds float64 `json:"substituteCooldownSeconds"` // Legacy setting retained for compatibility; current timer policy is 15s.
	SubstituteTable           string  `json:"substituteTable"`           // Historical data, not authoritative for live cooldown selection.
	NinjaQuery                string  `json:"ninjaQuery"`                // Full opponent variant override; empty means visual recognition.
	PlayerSide                string  `json:"playerSide"`
	RememberSide              bool    `json:"rememberSide"`
	AlwaysOnTop               bool    `json:"alwaysOnTop"`
	// AutoCheckUpdates only checks and notifies. Downloads and restarts always require a user action.
	AutoCheckUpdates bool   `json:"autoCheckUpdates"`
	UpdateSource     string `json:"updateSource,omitempty"`
	// WindowOpacity applies only to the compact timer overlay, in [0.40, 1.00].
	WindowOpacity float64 `json:"windowOpacity"`
	// FontScale scales compact-overlay text, in [0.25, 3.00].
	FontScale     float64 `json:"fontScale"`
	OverlayMode   string  `json:"overlayMode"`
	ShowBothSides bool    `json:"showBothSides"`
	// MiniOpacity replaces WindowOpacity while the mini overlay is shown, in [0.20, 1.00].
	MiniOpacity float64 `json:"miniOpacity"`
	// MiniFloating is retained for config compatibility; desktop mini mode is always a separate floating window.
	MiniFloating    bool     `json:"miniFloating"`
	MiniAutoScale   bool     `json:"miniAutoScale"`
	GPUAcceleration bool     `json:"gpuAcceleration"`
	// AIEnabled enables local ONNX AI recognition (M0 scene/modal gate + M1 beads + M3 avatars).
	// Enabled by default in v0.4.0; disable to switch back to pure-code RGB mode.
	AIEnabled bool `json:"aiEnabled"`
	// AIDevice selects AI inference hardware: "gpu" (discrete GPU DirectML),
	// "hybrid" (GPU+CPU mixed), or "cpu" (CPU only). Empty defaults to "hybrid".
	AIDevice    string   `json:"aiDevice,omitempty"`
	PlayerNames []string `json:"playerNames"`
	// Last top-left corners (screen pixels) of the full overlay and the mini
	// window; nil centres the window. Restores are clamped to a visible monitor.
	WindowPosition *ScreenPoint `json:"windowPosition,omitempty"`
	MiniPosition   *ScreenPoint `json:"miniPosition,omitempty"`
	// MiniSize is the timer-only pill size the user dragged its edges to
	// (Fyne units); nil fits the text. The height also sets the clock size.
	MiniSize *ScreenSize `json:"miniSize,omitempty"`
	// ShowNotice shows the launch notice on every start (default on).
	ShowNotice bool `json:"showNotice"`
	// WarnSeconds is the reminder threshold in seconds (0.1 steps, [0.1, 15.0]):
	// the countdown turns amber (or red) and the optional sound plays there.
	WarnSeconds float64 `json:"warnSeconds"`
	// WarnRed shows the reminder window of a countdown in red instead of amber.
	WarnRed bool `json:"warnRed"`
	// WarnSound plays a reminder once when a countdown enters its last 3 s.
	WarnSound bool `json:"warnSound"`
	// WarnSoundFile is an imported WAV/MP3 copy; empty uses the built-in chime.
	WarnSoundFile string `json:"warnSoundFile,omitempty"`
	// SubTimer configures the separate opponent-skill companion timer window.
	SubTimer SubTimerConfig `json:"subTimer,omitempty"`
}

// NinjaCooldownOverride stores per-ninja custom cooldowns and voice nicknames.
type NinjaCooldownOverride struct {
	Skill1Sec     float64  `json:"skill1Sec,omitempty"`
	Skill2Sec     float64  `json:"skill2Sec,omitempty"`
	Skill1Aliases []string `json:"skill1Aliases,omitempty"`
	Skill2Aliases []string `json:"skill2Aliases,omitempty"`
}

// ScrollCooldownOverride stores per-scroll custom cooldown and voice aliases.
type ScrollCooldownOverride struct {
	Seconds float64  `json:"seconds,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
}

// SummonAliasOverride stores per-summon custom voice/accent aliases (e.g. 螃蟹 -> 旁蟹).
type SummonAliasOverride struct {
	Aliases []string `json:"aliases,omitempty"`
}

// SubTimerConfig stores settings for the separate companion skill timer window
// (skill 1, skill 2, max-level secret scroll, and fixed 20s summon).
type SubTimerConfig struct {
	Enabled              bool                              `json:"enabled"`
	AlwaysOnTop          bool                              `json:"alwaysOnTop"`
	Opacity              float64                           `json:"opacity"`
	Position             *ScreenPoint                      `json:"position,omitempty"`
	AutoResetOnMatchEnd  bool                              `json:"autoResetOnMatchEnd"`
	SelectedScroll       string                            `json:"selectedScroll,omitempty"`
	LeadTimeEnabled      bool                              `json:"leadTimeEnabled"`
	LeadTimeSeconds      float64                           `json:"leadTimeSeconds"`
	CustomSkill1Sec      float64                           `json:"customSkill1Sec,omitempty"`
	CustomSkill2Sec      float64                           `json:"customSkill2Sec,omitempty"`
	CustomScrollSec      float64                           `json:"customScrollSec,omitempty"`
	SummonSec            float64                           `json:"summonSec"`
	SummonSecVersion     int                               `json:"summonSecVersion,omitempty"`
	HotkeySkill1         string                            `json:"hotkeySkill1,omitempty"`
	HotkeySkill2         string                            `json:"hotkeySkill2,omitempty"`
	HotkeyScroll         string                            `json:"hotkeyScroll,omitempty"`
	HotkeySummon         string                            `json:"hotkeySummon,omitempty"`
	HotkeyReset          string                            `json:"hotkeyReset,omitempty"`
	VoiceEnabled         bool                              `json:"voiceEnabled"`
	VoiceEngine          string                            `json:"voiceEngine,omitempty"`   // "auto" (local default), "sensevoice", "sherpa", "cloud" (optional BYOK URL/APIKey), or "sapi"
	VoiceLanguage        string                            `json:"voiceLanguage,omitempty"` // "zh" (普通话与各省口音), "yue" (粤语), "multi" (中粤英自动)
	VoiceMicDevice       string                            `json:"voiceMicDevice,omitempty"`
	VoiceMicGain         float64                           `json:"voiceMicGain,omitempty"` // 0.5..6.0 microphone input boost multiplier (1.0 = original)
	VoiceToggleKey       string                            `json:"voiceToggleKey,omitempty"`
	VoiceMinConfidence   float64                           `json:"voiceMinConfidence"`
	VoiceThreshold       float64                           `json:"voiceThreshold"`
	VoiceDebounceMS      int                               `json:"voiceDebounceMs"`
	VoiceCloudProvider   string                            `json:"voiceCloudProvider,omitempty"` // "siliconflow", "aliyun", "zhipu", "stepfun", "groq", "custom"
	VoiceCloudURL        string                            `json:"voiceCloudUrl,omitempty"`
	VoiceCloudAPIKey     string                            `json:"voiceCloudApiKey,omitempty"`
	VoiceCloudModel      string                            `json:"voiceCloudModel,omitempty"`
	CustomSkill1Keywords []string                          `json:"customSkill1Keywords,omitempty"`
	CustomSkill2Keywords []string                          `json:"customSkill2Keywords,omitempty"`
	CustomScrollKeywords []string                          `json:"customScrollKeywords,omitempty"`
	CustomSummonKeywords []string                          `json:"customSummonKeywords,omitempty"`
	CustomResetKeywords  []string                          `json:"customResetKeywords,omitempty"`
	CustomSummons        []string                          `json:"customSummons,omitempty"`
	StarredScrolls       []string                          `json:"starredScrolls,omitempty"`
	StarredScrollsInit   bool                              `json:"starredScrollsInit,omitempty"`
	StarredSummons       []string                          `json:"starredSummons,omitempty"`
	StarredSummonsInit   bool                              `json:"starredSummonsInit,omitempty"`
	StarredNinjas        []string                          `json:"starredNinjas,omitempty"`
	NinjaOverrides       map[string]NinjaCooldownOverride  `json:"ninjaOverrides,omitempty"`
	ScrollOverrides      map[string]ScrollCooldownOverride `json:"scrollOverrides,omitempty"`
	SummonOverrides      map[string]SummonAliasOverride    `json:"summonOverrides,omitempty"`
}

// DefaultSubTimerConfig returns the default settings for the companion timer.
func DefaultSubTimerConfig() SubTimerConfig {
	return SubTimerConfig{
		Enabled:             false,
		AlwaysOnTop:         true,
		Opacity:             0.94,
		AutoResetOnMatchEnd: true,
		SelectedScroll:      "霸体",
		LeadTimeEnabled:     false,
		LeadTimeSeconds:     0.8,
		SummonSec:           20,
		SummonSecVersion:    2,
		HotkeySkill1:        "F1",
		HotkeySkill2:        "F2",
		HotkeyScroll:        "F3",
		HotkeySummon:        "F4",
		HotkeyReset:         "F5",
		VoiceEnabled:        false,
		VoiceEngine:         "auto",
		VoiceLanguage:       "zh",
		VoiceMicDevice:      "",
		VoiceMicGain:        1.0,
		VoiceToggleKey:      "F6",
		VoiceMinConfidence:  0.55,
		VoiceThreshold:      0.25,
		VoiceDebounceMS:     1200,
		VoiceCloudProvider:  "siliconflow",
		VoiceCloudURL:       "https://api.siliconflow.cn/v1/audio/transcriptions",
		VoiceCloudModel:     "FunAudioLLM/SenseVoiceSmall",
	}
}

type ScreenPoint struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type ScreenSize struct {
	Width  float32 `json:"width"`
	Height float32 `json:"height"`
}

func Default() Config {
	return Config{
		SchemaVersion: SchemaVersion,
		Device: DeviceConfig{
			ProcessNames:     []string{"MuMuNxDevice.exe", "MuMuPlayer.exe", "NemuPlayer.exe"},
			TitlePatterns:    []string{"MuMu"},
			SelectionPolicy:  "best-visible-client",
			RestoreMinimized: false,
		},
		Capture: CaptureConfig{
			Provider:         "mumu-sdk",
			MuMu:             MuMuCaptureConfig{Package: "com.tencent.KiHan"},
			Leidian:          LeidianCaptureConfig{Package: "com.tencent.KiHan", ConnectOnStart: true},
			PreferredMethods: []string{"mumu-sdk"},
			TimeoutMS:        1200,
			HUDRegion:        NormalizedRect{X: 0, Y: 0, Width: 1, Height: 0.24},
		},
		Layout: LayoutConfig{
			PreferredProfile: "auto",
			// Auto crops only pixel-proven, centered black bars. Native wide/tall
			// surfaces without that evidence keep their full bounds; an explicit
			// saved stretch mode and player-drawn boxes remain authoritative.
			ReferenceWidth: 1920, ReferenceHeight: 1080, ContentMode: "auto",
			AutoAspectTolerance: 0.015, BeadsPerSide: 4,
			Left: SideLayout{
				Search:         NormalizedRect{X: 0.04, Y: 0.05, Width: 0.18, Height: 0.12},
				NominalCenters: []NormalizedPoint{{155.0 / 1600, 101.0 / 900}, {180.0 / 1600, 101.0 / 900}, {205.0 / 1600, 101.0 / 900}, {230.0 / 1600, 101.0 / 900}},
			},
			Right: SideLayout{
				Search:         NormalizedRect{X: 0.78, Y: 0.05, Width: 0.18, Height: 0.12},
				NominalCenters: []NormalizedPoint{{1391.0 / 1600, 101.0 / 900}, {1366.0 / 1600, 101.0 / 900}, {1340.0 / 1600, 101.0 / 900}, {1315.0 / 1600, 101.0 / 900}},
			},
			SearchRadiusX: 0.012, SearchRadiusY: 0.018,
			SpacingTolerance: 0.22, MirrorTolerance: 0.025,
			RelocalizeAfterLowConfidenceFrames: 3,
		},
		Vision: VisionConfig{
			// 空豆暗青实测 V≈0.35~0.40；亮豆 V≈0.85+。亮蓝下限必须高于空豆，否则第 4 颗会被算亮。
			Dark: []HSVRange{{HMin: 0.45, HMax: 0.80, SMin: 0.20, SMax: 1, VMin: 0.08, VMax: 0.52}},
			Light: []HSVRange{
				{HMin: 0.42, HMax: 0.68, SMin: 0.18, SMax: 1, VMin: 0.58, VMax: 1},
			},
			Gold: []HSVRange{
				{HMin: 0.00, HMax: 0.20, SMin: 0.25, SMax: 1, VMin: 0.45, VMax: 1},
				{HMin: 0.90, HMax: 1.00, SMin: 0.25, SMax: 1, VMin: 0.45, VMax: 1},
			},
			SampleWidthReferencePX: 13, SampleHeightReferencePX: 16, CoreScale: 0.55,
			ColorWeight: 0.55, ShapeWeight: 0.20, PositionWeight: 0.15, SymmetryWeight: 0.10,
			UnknownBelow: 0.35, MinimumMargin: 0.08, ScreenFightThreshold: 0.75,
		},
		Sequence: SequenceConfig{
			Allowed: [][]domain.BeadState{
				{domain.BeadDark, domain.BeadDark, domain.BeadDark, domain.BeadDark},
				{domain.BeadLight, domain.BeadDark, domain.BeadDark, domain.BeadDark},
				{domain.BeadLight, domain.BeadLight, domain.BeadDark, domain.BeadDark},
				{domain.BeadLight, domain.BeadLight, domain.BeadLight, domain.BeadDark},
				{domain.BeadLight, domain.BeadLight, domain.BeadLight, domain.BeadLight},
			},
			UnknownPenalty: 0.35, MinimumDecodedConfidence: 0.70,
		},
		Tracking: TrackingConfig{
			PollIntervalMS: 16, WindowFrames: 7, MinimumConfirmFrames: 2,
			EnterFightFrames: 1, LeaveFightFrames: 10, StateChangeMargin: 0.16,
			UnknownHoldMS: 1200, StaleAfterMS: 3000, ResetAfterMS: 8000,
		},
		Scene: SceneConfig{
			Enabled:        true,
			Manifest:       "assets/templates/manifest.json",
			FightScenes:    []string{"fight"},
			EndScenes:      []string{"lobby", "result"},
			HoldScenes:     []string{"vs", "queue", "pick", "ban"},
			MinFightScore:  0.62,
			MinOtherScore:  0.80,
			Margin:         0.05,
			UncertainBelow: 0.55,
		},
		Debug: DebugConfig{Directory: "debug", SaveOnLowConfidence: true, MinimumIntervalMS: 5000, RetentionFiles: 100},
		UI: UIConfig{
			PollIntervalMS: 16, IdlePollIntervalMS: 400,
			WindowWidth: 420, WindowHeight: 320,
			MiniWidth: 280, MiniHeight: 48,
			SubstituteCooldownSeconds: 15,
			SubstituteTable:           "assets/game/substitutes.json",
			PlayerSide:                "auto",
			AutoTextRecognition:       true,
			PreMatchSideRecognition:   false,
			RememberSide:              true,
			AlwaysOnTop:               true,
			AutoCheckUpdates:          true,
			UpdateSource:              "gitee",
			WindowOpacity:             1,
			FontScale:                 1,
			OverlayMode:               "full",
			ShowBothSides:             false,
			MiniOpacity:               0.85,
			MiniFloating:              false,
			MiniAutoScale:             false,
			GPUAcceleration:           false,
			AIEnabled:                 true,
			AIDevice:                  "hybrid",
			ShowNotice:                true,
			WarnSeconds:               3,
			SubTimer:                  DefaultSubTimerConfig(),
			// Keep the published default neutral. Users can add their own names
			// in config.json or through the settings window.
			PlayerNames: []string{},
		},
	}
}
