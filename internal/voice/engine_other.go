//go:build !windows

package voice

import (
	"errors"
	"sync"
	"time"
)

// EngineOptions configures the local offline voice engine (plus optional BYOK cloud ASR).
type EngineOptions struct {
	EngineMode     string
	Language       string
	MicDevice      string
	MicGain        float64
	Threshold      float64
	MinConfidence  float64
	Debounce       time.Duration
	ExecutablePath string
	Templates      *TemplateStore
	Cloud          CloudASRConfig
}

// HasEmbeddedKWS reports false on non-Windows desktop stubs.
func HasEmbeddedKWS() bool { return false }

// Engine is a non-Windows stub; Zipformer KWS runs natively on Windows and Android.
type Engine struct {
	parser  *Parser
	onEvent func(Event)
	mu      sync.Mutex
	muted   bool
}

func NewEngine(parser *Parser, opts EngineOptions, onEvent func(Event)) *Engine {
	return &Engine{parser: parser, onEvent: onEvent}
}

func (e *Engine) SetMinConfidence(float64) {}
func (e *Engine) SetThreshold(float64)     {}
func (e *Engine) SetMicGain(float64)       {}
func (e *Engine) ReloadKeywords()          {}
func (e *Engine) SetDebounce(time.Duration) {}
func (e *Engine) SetMuted(m bool) {
	e.mu.Lock()
	e.muted = m
	e.mu.Unlock()
}
func (e *Engine) IsMuted() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.muted
}
func (e *Engine) Running() bool                                                           { return false }
func (e *Engine) Backend() string                                                         { return "" }
func (e *Engine) BeginCalibration(cb func(rawSamples, cleanSamples []float32, heard string)) {}
func (e *Engine) CancelCalibration()                                                      {}
func (e *Engine) EnhanceAudio(raw []float32) []float32                                    { return raw }

func (e *Engine) Start() error {
	return errors.New("桌面端离线语音输入仅支持 Windows 系统")
}

func (e *Engine) Stop() {}
