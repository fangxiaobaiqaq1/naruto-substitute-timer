//go:build windows

package voice

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const createNoWindow = 0x08000000

//go:embed sapi_host_windows.ps1
var windowsSAPIScript string

// EngineOptions configures the local offline voice engine (plus optional BYOK cloud ASR).
type EngineOptions struct {
	EngineMode     string         // "auto" (local default), "sensevoice", "sherpa", "cloud" (BYOK), or "sapi"
	Language       string         // "zh" (普通话与各省口音), "yue" (粤语), "multi" (中粤英自动)
	MicDevice      string         // "" = system default microphone
	MicGain        float64        // 0.5..6.0 microphone input boost (default 1.0)
	Threshold      float64
	MinConfidence  float64
	Debounce       time.Duration
	ExecutablePath string
	Templates      *TemplateStore // optional personal acoustic voiceprint templates (CMVN MFCC+Delta DTW)
	Cloud          CloudASRConfig // optional BYOK cloud ASR config (only used when EngineMode == "cloud")
}

// Engine manages local offline Chinese speech recognition:
//   - Preferred when installed: Silero VAD (onset-backtracked) + SenseVoiceSmall INT8 (40万小时方言/粤语)
//   - Built-in zero-download default: Streaming Zipformer Small CTC INT8 + toneless dialect-fuzzy pinyin
//   - Personal Acoustic Voiceprint Matcher (CMVN MFCC+Delta Cosine-DTW) running in parallel on both modes
//   - Optional Windows SAPI legacy fallback
type Engine struct {
	parser  *Parser
	onEvent func(Event)

	mu            sync.Mutex
	opts          EngineOptions
	debouncer     *Debouncer
	muted         bool
	running       bool
	activeBackend string // "sensevoice", "sherpa", or "sapi"
	calibCB       func(rawSamples, cleanSamples []float32, heard string)

	// Sherpa-ONNX state (SenseVoice + Silero VAD + GTCRN neural denoiser and/or Streaming Zipformer CTC)
	sv       *senseVoiceASR
	vad      *sileroVAD
	denoiser *gtcrnDenoiser
	asr      *sherpaASR
	capture  *AudioCapture
	lastLvl  time.Time

	// Legacy Windows SAPI fallback state
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stopCh chan struct{}
	doneCh chan struct{}
}

// NewEngine creates a Windows offline voice engine. Call Start() to begin listening.
func NewEngine(parser *Parser, opts EngineOptions, onEvent func(Event)) *Engine {
	if parser == nil {
		parser = NewParser(nil)
	}
	if opts.MinConfidence <= 0 || opts.MinConfidence > 1 {
		opts.MinConfidence = 0.55
	}
	if opts.Threshold < 0.05 || opts.Threshold > 0.90 {
		opts.Threshold = 0.25
	}
	if opts.EngineMode == "" {
		opts.EngineMode = "auto"
	}
	return &Engine{
		parser:    parser,
		onEvent:   onEvent,
		opts:      opts,
		debouncer: NewDebouncer(opts.Debounce),
	}
}

func (e *Engine) SetMinConfidence(v float64) {
	if v < 0.20 {
		v = 0.20
	}
	if v > 0.95 {
		v = 0.95
	}
	e.mu.Lock()
	e.opts.MinConfidence = v
	e.mu.Unlock()
}

func (e *Engine) SetThreshold(v float64) {
	if v < 0.05 {
		v = 0.05
	}
	if v > 0.90 {
		v = 0.90
	}
	e.mu.Lock()
	e.opts.Threshold = v
	e.mu.Unlock()
}

// SetMicGain hot-updates the live microphone input gain multiplier (0.5x..6.0x).
func (e *Engine) SetMicGain(g float64) {
	g = clampMicGain(g)
	e.mu.Lock()
	e.opts.MicGain = g
	capDev := e.capture
	e.mu.Unlock()
	if capDev != nil {
		capDev.SetGain(g)
	}
}

// ReloadKeywords notifies the running voice engine after custom aliases or opponent ninja changed.
// Both SenseVoice and Zipformer CTC apply parser rule updates instantaneously with zero model reload.
func (e *Engine) ReloadKeywords() {}

func (e *Engine) SetDebounce(d time.Duration) {
	e.debouncer.SetWindow(d)
}

func (e *Engine) SetMuted(muted bool) {
	e.mu.Lock()
	e.muted = muted
	e.mu.Unlock()
}

func (e *Engine) IsMuted() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.muted
}

func (e *Engine) Running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running
}

func (e *Engine) Backend() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.activeBackend
}

// BeginCalibration arms one-shot voiceprint calibration: the very next clean speech
// utterance detected by Silero VAD is delivered to cb(rawSamples, cleanSamples, heardText)
// instead of triggering a live timer countdown.
func (e *Engine) BeginCalibration(cb func(rawSamples, cleanSamples []float32, heard string)) {
	e.mu.Lock()
	e.calibCB = cb
	e.mu.Unlock()
}

// CancelCalibration aborts any pending one-shot calibration capture.
func (e *Engine) CancelCalibration() {
	e.mu.Lock()
	e.calibCB = nil
	e.mu.Unlock()
}

func (e *Engine) takeCalibrationCallback() func([]float32, []float32, string) {
	e.mu.Lock()
	cb := e.calibCB
	e.calibCB = nil
	e.mu.Unlock()
	return cb
}

// EnhanceAudio runs the active GTCRN denoiser (if loaded) on a 16 kHz clip; used when
// migrating or importing cross-platform raw audio masters.
func (e *Engine) EnhanceAudio(raw []float32) []float32 {
	if e == nil || len(raw) == 0 {
		return raw
	}
	e.mu.Lock()
	den := e.denoiser
	e.mu.Unlock()
	if den == nil {
		return raw
	}
	return den.Enhance(raw)
}

func (e *Engine) isCalibrating() bool {
	e.mu.Lock()
	on := e.calibCB != nil
	e.mu.Unlock()
	return on
}

// Start launches the configured offline voice engine:
//   - "auto" / "sensevoice": uses Silero VAD + SenseVoiceSmall INT8 when installed,
//     seamlessly falling back to built-in Zipformer Streaming CTC if not downloaded yet.
//   - "sherpa": uses built-in Zipformer Streaming CTC (+ Silero VAD for personal voiceprints).
//   - "sapi": legacy Windows SAPI fallback.
func (e *Engine) Start() error {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return nil
	}
	opts := e.opts
	e.mu.Unlock()

	if opts.EngineMode == "sapi" {
		return e.startSAPI()
	}

	if opts.EngineMode == "cloud" {
		if err := e.startCloud(opts); err == nil {
			return nil
		} else if strings.Contains(err.Error(), "麦克风") {
			return err
		} else if e.onEvent != nil {
			e.onEvent(Event{
				Type:       "heard",
				Recognizer: "CloudASR",
				Message:    "云端扩展初始化失败（" + err.Error() + "），已自动回退本地离线模型",
				At:         time.Now(),
			})
		}
	}

	if opts.EngineMode == "auto" || opts.EngineMode == "sensevoice" || opts.EngineMode == "cloud" {
		if svDir, ok := FindSenseVoiceDir(opts.ExecutablePath); ok {
			err := e.startSenseVoice(opts, svDir)
			if err == nil {
				return nil
			}
			if strings.Contains(err.Error(), "麦克风") {
				return err
			}
			// If SenseVoice initialization failed unexpectedly, fall through to built-in Zipformer.
		}
	}

	err := e.startSherpa(opts)
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "麦克风") {
		return err
	}
	if sapiErr := e.startSAPI(); sapiErr == nil {
		return nil
	}
	return err
}

func vadThresholdFromSlider(slider float64) float32 {
	// Slider 0.15~0.25 -> VAD threshold 0.28~0.32 (sensitive, fast);
	// Slider 0.50~0.65 -> VAD threshold 0.48~0.58 (strong noise rejection).
	v := float32(0.24 + slider*0.50)
	if v < 0.24 {
		v = 0.24
	}
	if v > 0.62 {
		v = 0.62
	}
	return v
}

func (e *Engine) startSenseVoice(opts EngineOptions, svDir string) error {
	vad, err := newSileroVAD(opts.ExecutablePath, vadThresholdFromSlider(opts.Threshold))
	if err != nil {
		return err
	}
	sv, err := newSenseVoiceASR(opts.ExecutablePath, svDir, opts.Language)
	if err != nil {
		vad.Close()
		return err
	}
	// Best-effort 0.51 MB GTCRN neural denoiser (~5 ms/clip) to strip fan/BGM/SFX noise
	// before both word-voiceprint matching and SenseVoice recognition.
	denoiser, _ := newGTCRNDenoiser(opts.ExecutablePath)
	if opts.Templates != nil {
		var enhance func([]float32) []float32
		if denoiser != nil {
			enhance = denoiser.Enhance
		}
		go opts.Templates.MigrateFeatures(enhance)
	}

	capDev, err := startAudioCapture(opts.MicDevice, opts.MicGain, func(samples []float32, level float32) {
		now := time.Now()
		e.mu.Lock()
		muted := e.muted
		shouldEmitLevel := now.Sub(e.lastLvl) >= 85*time.Millisecond
		if shouldEmitLevel {
			e.lastLvl = now
		}
		e.mu.Unlock()

		if shouldEmitLevel && e.onEvent != nil {
			lvl := level
			if muted {
				lvl = 0
			}
			e.onEvent(Event{Type: "level", Level: lvl, At: now})
		}
		if muted {
			return
		}

		segs := vad.Feed(samples)
		for _, seg := range segs {
			// Calibration capture takes priority and does not fire live timers:
			// enroll GTCRN-denoised waveform for word-voiceprint, and transcribe raw audio
			// with SenseVoiceSmall (which preserves soft plosives better than denoised speech).
			if cb := e.takeCalibrationCallback(); cb != nil {
				rawCopy := append([]float32(nil), seg...)
				cleanSeg := seg
				if denoiser != nil {
					cleanSeg = denoiser.Enhance(seg)
				}
				heard := sv.Decode(seg)
				if heard == "" && denoiser != nil {
					heard = sv.Decode(cleanSeg)
				}
				go cb(rawCopy, cleanSeg, heard)
				continue
			}

			// 1. Fast GTCRN-denoised Personal Word-Voiceprint Matcher (only runs GTCRN when user
			// has enrolled templates -> 0 ms extra latency otherwise, 100% noise-robust when enrolled!).
			var vpNote string
			if opts.Templates != nil && opts.Templates.Count() > 0 {
				cleanSeg := seg
				if denoiser != nil {
					cleanSeg = denoiser.Enhance(seg)
				}
				rep := opts.Templates.MatchDetailed(cleanSeg, 0.66)
				if rep.Matched {
					m := rep.Match
					if e.onEvent != nil {
						e.onEvent(Event{
							Type:       "heard",
							Recognizer: "VoicePrint",
							Text:       m.Template.Label,
							Confidence: m.Similarity,
							Message:    fmt.Sprintf("词声纹命中：「%s」(%.0f%%)", m.Template.Label, m.Similarity*100),
							At:         now,
						})
					}
					if e.debouncer.Allow(m.Command.Kind, now) && e.onEvent != nil {
						e.onEvent(Event{
							Type:       "command",
							Recognizer: "VoicePrint",
							Text:       m.Template.Label,
							Confidence: m.Similarity,
							Command:    m.Command,
							At:         now,
						})
					}
					continue
				}
				if rep.TopLabel != "" && rep.TopSim >= 0.45 {
					vpNote = fmt.Sprintf(" · 声纹参考 %s %.0f%%", rep.TopLabel, rep.TopSim*100)
				}
			}

			// 2. Bidirectional SenseVoiceSmall INT8 on raw VAD speech (~55 ms CPU, avoids GTCRN
			// plosive smearing on 霸/查), falling back to GTCRN-denoised only if raw returns empty.
			text := sv.Decode(seg)
			if text == "" && denoiser != nil {
				text = sv.Decode(denoiser.Enhance(seg))
			}
			if text == "" {
				continue
			}
			if e.onEvent != nil {
				e.onEvent(Event{
					Type:       "heard",
					Recognizer: "SenseVoice",
					Text:       text,
					Message:    "听写：「" + text + "」" + vpNote,
					At:         now,
				})
			}
			hits, _ := e.parser.ScanStream(text, 0, true)
			for _, hit := range hits {
				if !e.debouncer.Allow(hit.Command.Kind, now) {
					continue
				}
				if e.onEvent != nil {
					e.onEvent(Event{
						Type:       "command",
						Recognizer: "SenseVoice",
						Text:       hit.SpokenText,
						Confidence: 0.98,
						Command:    hit.Command,
						At:         now,
					})
				}
			}
		}
	})
	if err != nil {
		if denoiser != nil {
			denoiser.Close()
		}
		sv.Close()
		vad.Close()
		return err
	}

	e.mu.Lock()
	e.sv = sv
	e.vad = vad
	e.denoiser = denoiser
	e.capture = capDev
	e.running = true
	e.activeBackend = "sensevoice"
	e.mu.Unlock()

	langLabel := "普通话/各省口音"
	switch normalizeVoiceLanguage(opts.Language) {
	case "yue":
		langLabel = "粤语"
	case "auto":
		langLabel = "中粤英自动"
	}
	denoiseTag := ""
	if denoiser != nil {
		denoiseTag = " + GTCRN降噪"
	}
	if e.onEvent != nil {
		e.onEvent(Event{
			Type:       "ready",
			Recognizer: "SenseVoice",
			Message:    fmt.Sprintf("方言高精度语音中（SenseVoice%s · %s · %s）", denoiseTag, langLabel, capDev.DeviceName()),
			At:         time.Now(),
		})
	}
	return nil
}

// startCloud runs hybrid local Silero VAD + local GTCRN word-voiceprints + optional BYOK
// cloud ASR HTTP endpoint (SiliconFlow / Aliyun Qwen3-ASR / Zhipu / StepFun / Groq / Custom),
// with automatic local SenseVoice fallback if network drops mid-match.
func (e *Engine) startCloud(opts EngineOptions) error {
	cloudCfg := opts.Cloud
	if cloudCfg.Language == "" {
		cloudCfg.Language = opts.Language
	}
	client, err := NewCloudASRClient(cloudCfg)
	if err != nil {
		return err
	}
	vad, err := newSileroVAD(opts.ExecutablePath, vadThresholdFromSlider(opts.Threshold))
	if err != nil {
		return err
	}
	denoiser, _ := newGTCRNDenoiser(opts.ExecutablePath)
	if opts.Templates != nil {
		var enhance func([]float32) []float32
		if denoiser != nil {
			enhance = denoiser.Enhance
		}
		go opts.Templates.MigrateFeatures(enhance)
	}
	// Optional local SenseVoice fail-safe fallback if already installed on disk.
	var fallbackSV *senseVoiceASR
	if svDir, ok := FindSenseVoiceDir(opts.ExecutablePath); ok {
		fallbackSV, _ = newSenseVoiceASR(opts.ExecutablePath, svDir, opts.Language)
	}

	preset := FindCloudPreset(client.Config().Provider)
	capDev, err := startAudioCapture(opts.MicDevice, opts.MicGain, func(samples []float32, level float32) {
		now := time.Now()
		e.mu.Lock()
		muted := e.muted
		shouldEmitLevel := now.Sub(e.lastLvl) >= 85*time.Millisecond
		if shouldEmitLevel {
			e.lastLvl = now
		}
		e.mu.Unlock()

		if shouldEmitLevel && e.onEvent != nil {
			lvl := level
			if muted {
				lvl = 0
			}
			e.onEvent(Event{Type: "level", Level: lvl, At: now})
		}
		if muted {
			return
		}

		segs := vad.Feed(samples)
		for _, seg := range segs {
			if cb := e.takeCalibrationCallback(); cb != nil {
				rawCopy := append([]float32(nil), seg...)
				cleanSeg := seg
				if denoiser != nil {
					cleanSeg = denoiser.Enhance(seg)
				}
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 3500*time.Millisecond)
					defer cancel()
					heard, cerr := client.Transcribe(ctx, rawCopy, "")
					if (cerr != nil || heard == "") && fallbackSV != nil {
						heard = fallbackSV.Decode(rawCopy)
					}
					cb(rawCopy, cleanSeg, heard)
				}()
				continue
			}

			// 1. Local GTCRN Word-Voiceprint runs FIRST (<5 ms, 0 API latency & 0 cost!).
			var vpNote string
			if opts.Templates != nil && opts.Templates.Count() > 0 {
				cleanSeg := seg
				if denoiser != nil {
					cleanSeg = denoiser.Enhance(seg)
				}
				rep := opts.Templates.MatchDetailed(cleanSeg, 0.66)
				if rep.Matched {
					m := rep.Match
					if e.onEvent != nil {
						e.onEvent(Event{
							Type:       "heard",
							Recognizer: "VoicePrint",
							Text:       m.Template.Label,
							Confidence: m.Similarity,
							Message:    fmt.Sprintf("词声纹命中：「%s」(%.0f%%)", m.Template.Label, m.Similarity*100),
							At:         now,
						})
					}
					if e.debouncer.Allow(m.Command.Kind, now) && e.onEvent != nil {
						e.onEvent(Event{
							Type:       "command",
							Recognizer: "VoicePrint",
							Text:       m.Template.Label,
							Confidence: m.Similarity,
							Command:    m.Command,
							At:         now,
						})
					}
					continue
				}
				if rep.TopLabel != "" && rep.TopSim >= 0.45 {
					vpNote = fmt.Sprintf(" · 声纹参考 %s %.0f%%", rep.TopLabel, rep.TopSim*100)
				}
			}

			// 2. Dispatch trimmed WAV utterance to cloud ASR off the audio thread so capture never blocks.
			rawCopy := append([]float32(nil), seg...)
			capturedAt := now
			noteCopy := vpNote
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3200*time.Millisecond)
				defer cancel()
				text, cerr := client.Transcribe(ctx, rawCopy, "")
				recTag := "Cloud:" + client.Config().Model
				if cerr != nil {
					if fallbackSV != nil {
						text = fallbackSV.Decode(rawCopy)
						recTag = "SenseVoice(云端回退)"
					} else if e.onEvent != nil {
						e.onEvent(Event{
							Type:       "heard",
							Recognizer: "CloudASR",
							Message:    "云端识别失败：" + cerr.Error(),
							At:         time.Now(),
						})
						return
					}
				}
				if text == "" {
					return
				}
				if e.onEvent != nil {
					e.onEvent(Event{
						Type:       "heard",
						Recognizer: recTag,
						Text:       text,
						Message:    "云端听写：「" + text + "」" + noteCopy,
						At:         capturedAt,
					})
				}
				hits, _ := e.parser.ScanStream(text, 0, true)
				for _, hit := range hits {
					if !e.debouncer.Allow(hit.Command.Kind, time.Now()) {
						continue
					}
					if e.onEvent != nil {
						e.onEvent(Event{
							Type:       "command",
							Recognizer: recTag,
							Text:       hit.SpokenText,
							Confidence: 0.99,
							Command:    hit.Command,
							At:         time.Now(),
						})
					}
				}
			}()
		}
	})
	if err != nil {
		if fallbackSV != nil {
			fallbackSV.Close()
		}
		if denoiser != nil {
			denoiser.Close()
		}
		vad.Close()
		return err
	}

	e.mu.Lock()
	e.sv = fallbackSV
	e.vad = vad
	e.denoiser = denoiser
	e.capture = capDev
	e.running = true
	e.activeBackend = "cloud"
	e.mu.Unlock()

	if e.onEvent != nil {
		e.onEvent(Event{
			Type:       "ready",
			Recognizer: "CloudASR",
			Message:    fmt.Sprintf("云端扩展语音中（%s · %s · %s）", preset.ID, client.Config().Model, capDev.DeviceName()),
			At:         time.Now(),
		})
	}
	return nil
}

func (e *Engine) startSherpa(opts EngineOptions) error {
	asr, err := newSherpaASR(opts.ExecutablePath)
	if err != nil {
		return err
	}
	// Best-effort embedded Silero VAD (208 KB) + GTCRN neural denoiser (0.51 MB) so personal
	// noise-robust word-voiceprints work EVEN WITHOUT downloading the optional SenseVoice pack!
	vad, _ := newSileroVAD(opts.ExecutablePath, vadThresholdFromSlider(opts.Threshold))
	denoiser, _ := newGTCRNDenoiser(opts.ExecutablePath)
	if opts.Templates != nil {
		var enhance func([]float32) []float32
		if denoiser != nil {
			enhance = denoiser.Enhance
		}
		go opts.Templates.MigrateFeatures(enhance)
	}

	var (
		consumedRunes int
		lastText      string
		quietChunks   int
		silenceBuf    = make([]float32, captureSamples)
	)

	capDev, err := startAudioCapture(opts.MicDevice, opts.MicGain, func(samples []float32, level float32) {
		now := time.Now()
		e.mu.Lock()
		muted := e.muted
		thresh := e.opts.Threshold
		shouldEmitLevel := now.Sub(e.lastLvl) >= 90*time.Millisecond
		if shouldEmitLevel {
			e.lastLvl = now
		}
		e.mu.Unlock()

		if shouldEmitLevel && e.onEvent != nil {
			lvl := level
			if muted {
				lvl = 0
			}
			e.onEvent(Event{Type: "level", Level: lvl, At: now})
		}
		if muted {
			return
		}

		// Run embedded Silero VAD + GTCRN denoiser for calibration & personal word-voiceprints.
		calibrating := e.isCalibrating()
		hasTemplates := opts.Templates != nil && opts.Templates.Count() > 0
		dtwMatched := false
		if vad != nil && (calibrating || hasTemplates) {
			segs := vad.Feed(samples)
			for _, seg := range segs {
				cleanSeg := seg
				if denoiser != nil {
					cleanSeg = denoiser.Enhance(seg)
				}
				if cb := e.takeCalibrationCallback(); cb != nil {
					rawCopy := append([]float32(nil), seg...)
					heard := lastText
					asr.Reset()
					consumedRunes = 0
					lastText = ""
					go cb(rawCopy, cleanSeg, heard)
					return
				}
				if hasTemplates {
					if m, ok := opts.Templates.Match(cleanSeg, 0.66); ok {
						dtwMatched = true
						if e.onEvent != nil {
							e.onEvent(Event{
								Type:       "heard",
								Recognizer: "VoicePrint",
								Text:       m.Template.Label,
								Confidence: m.Similarity,
								Message:    fmt.Sprintf("词声纹命中：「%s」(%.0f%%)", m.Template.Label, m.Similarity*100),
								At:         now,
							})
						}
						if e.debouncer.Allow(m.Command.Kind, now) && e.onEvent != nil {
							e.onEvent(Event{
								Type:       "command",
								Recognizer: "VoicePrint",
								Text:       m.Template.Label,
								Confidence: m.Similarity,
								Command:    m.Command,
								At:         now,
							})
						}
					}
				}
			}
			if dtwMatched {
				asr.Reset()
				consumedRunes = 0
				lastText = ""
				return
			}
		}

		if level < 0.04 {
			quietChunks++
		} else {
			quietChunks = 0
		}

		gate := float32(0)
		if thresh > 0.25 {
			gate = float32((thresh - 0.25) * 0.28)
		}
		feed := samples
		if gate > 0 && level < gate && quietChunks > 6 {
			if lastText == "" {
				return
			}
			feed = silenceBuf[:len(samples)]
		}

		text, endpoint := asr.FeedSamples(feed)
		if text != "" && text != lastText {
			lastText = text
			if !calibrating && e.onEvent != nil {
				e.onEvent(Event{
					Type:       "heard",
					Recognizer: "Zipformer-CTC",
					Text:       text,
					Message:    "实时听写：「" + text + "」",
					At:         now,
				})
			}
		}

		if text != "" && !calibrating {
			hits, nextConsumed := e.parser.ScanStream(text, consumedRunes, endpoint)
			consumedRunes = nextConsumed
			for _, hit := range hits {
				if !e.debouncer.Allow(hit.Command.Kind, now) {
					continue
				}
				if e.onEvent != nil {
					e.onEvent(Event{
						Type:       "command",
						Recognizer: "Zipformer-CTC",
						Text:       hit.SpokenText,
						Confidence: 0.96,
						Command:    hit.Command,
						At:         now,
					})
				}
			}
		}

		shouldReset := (endpoint && (text != "" || quietChunks >= 8)) || utf8.RuneCountInString(text) >= 18
		if shouldReset {
			asr.Reset()
			consumedRunes = 0
			lastText = ""
		}
	})
	if err != nil {
		asr.Close()
		if denoiser != nil {
			denoiser.Close()
		}
		if vad != nil {
			vad.Close()
		}
		return err
	}

	e.mu.Lock()
	e.asr = asr
	e.vad = vad
	e.denoiser = denoiser
	e.capture = capDev
	e.running = true
	e.activeBackend = "sherpa"
	e.mu.Unlock()

	denoiseTag := ""
	if denoiser != nil {
		denoiseTag = " + GTCRN降噪"
	}
	if e.onEvent != nil {
		e.onEvent(Event{
			Type:       "ready",
			Recognizer: "Zipformer-CTC",
			Message:    fmt.Sprintf("内置轻量语音中（Zipformer%s · %s）", denoiseTag, capDev.DeviceName()),
			At:         time.Now(),
		})
	}
	return nil
}

func (e *Engine) startSAPI() error {
	psPath, err := exec.LookPath("powershell.exe")
	if err != nil {
		psPath = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	}
	encoded := encodeUTF16LEBase64(windowsSAPIScript)
	cmd := exec.Command(psPath, "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", encoded)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("语音管道初始化失败：%w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("语音输出管道初始化失败：%w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fmt.Errorf("无法启动 Windows 语音服务：%w", err)
	}

	phrasesJSON, _ := json.Marshal(e.parser.GrammarPhrases())
	payload := base64.StdEncoding.EncodeToString(phrasesJSON) + "\n"
	if _, err := io.WriteString(stdin, payload); err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("发送语音词库失败：%w", err)
	}

	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	e.mu.Lock()
	e.cmd = cmd
	e.stdin = stdin
	e.stopCh = stopCh
	e.doneCh = doneCh
	e.running = true
	e.activeBackend = "sapi"
	e.mu.Unlock()

	go e.readSAPILoop(cmd, stdout, stopCh, doneCh)
	return nil
}

func (e *Engine) readSAPILoop(cmd *exec.Cmd, stdout io.ReadCloser, stopCh, doneCh chan struct{}) {
	defer close(doneCh)
	defer func() {
		_ = stdout.Close()
		_ = cmd.Wait()
		e.mu.Lock()
		if e.cmd == cmd {
			e.running = false
			e.cmd = nil
			e.stdin = nil
			e.activeBackend = ""
		}
		e.mu.Unlock()
		if e.onEvent != nil {
			e.onEvent(Event{Type: "stopped", Message: "语音监听已停止", At: time.Now()})
		}
	}()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		select {
		case <-stopCh:
			return
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var msg struct {
			Type       string  `json:"type"`
			Recognizer string  `json:"recognizer"`
			Text       string  `json:"text"`
			Conf       float64 `json:"conf"`
			Message    string  `json:"message"`
		}
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		now := time.Now()
		switch msg.Type {
		case "ready":
			if e.onEvent != nil {
				e.onEvent(Event{
					Type:       "ready",
					Recognizer: msg.Recognizer,
					Message:    "系统语音监听中（" + msg.Recognizer + "）",
					At:         now,
				})
			}
		case "error":
			if e.onEvent != nil {
				e.onEvent(Event{Type: "error", Message: msg.Message, At: now})
			}
		case "heard":
			e.mu.Lock()
			muted := e.muted
			minConf := e.opts.MinConfidence
			e.mu.Unlock()
			if muted {
				continue
			}
			if msg.Conf < minConf {
				if e.onEvent != nil {
					e.onEvent(Event{
						Type:       "heard",
						Text:       msg.Text,
						Confidence: msg.Conf,
						Message:    fmt.Sprintf("已忽略低置信度「%s」(%.0f%% < %.0f%%)", msg.Text, msg.Conf*100, minConf*100),
						At:         now,
					})
				}
				continue
			}
			parsed := e.parser.Parse(msg.Text)
			if parsed.Kind == CommandNone {
				continue
			}
			if !e.debouncer.Allow(parsed.Kind, now) {
				continue
			}
			if e.onEvent != nil {
				e.onEvent(Event{
					Type:       "command",
					Recognizer: "SAPI",
					Text:       msg.Text,
					Confidence: msg.Conf,
					Command:    parsed,
					At:         now,
				})
			}
		}
	}
}

// Stop terminates the active voice engine and releases the microphone cleanly.
func (e *Engine) Stop() {
	if e == nil {
		return
	}
	e.mu.Lock()
	if !e.running {
		e.mu.Unlock()
		return
	}
	sv := e.sv
	vad := e.vad
	denoiser := e.denoiser
	asr := e.asr
	capDev := e.capture
	cmd := e.cmd
	stdin := e.stdin
	stopCh := e.stopCh
	doneCh := e.doneCh
	e.running = false
	e.activeBackend = ""
	e.calibCB = nil
	e.sv = nil
	e.vad = nil
	e.denoiser = nil
	e.asr = nil
	e.capture = nil
	e.cmd = nil
	e.stdin = nil
	e.mu.Unlock()

	if capDev != nil {
		capDev.Close()
	}
	if denoiser != nil {
		denoiser.Close()
	}
	if sv != nil {
		sv.Close()
	}
	if vad != nil {
		vad.Close()
	}
	if asr != nil {
		asr.Close()
	}
	if stopCh != nil {
		select {
		case <-stopCh:
		default:
			close(stopCh)
		}
	}
	if stdin != nil {
		_, _ = io.WriteString(stdin, "quit\n")
		_ = stdin.Close()
	}
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(1500 * time.Millisecond):
			if cmd != nil && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-doneCh
		}
	}
	if capDev != nil && e.onEvent != nil {
		e.onEvent(Event{Type: "stopped", Message: "语音监听已停止", At: time.Now()})
	}
}

func encodeUTF16LEBase64(s string) string {
	u16 := utf16.Encode([]rune(s))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}
