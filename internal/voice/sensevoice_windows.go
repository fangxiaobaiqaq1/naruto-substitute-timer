//go:build windows

package voice

/*
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct {
    const char* model;
    float threshold;
    float min_silence_duration;
    float min_speech_duration;
    int32_t window_size;
    float max_speech_duration;
} nt_silero_vad_cfg_t;

typedef struct {
    nt_silero_vad_cfg_t silero_vad;
    int32_t sample_rate;
    int32_t num_threads;
    const char* provider;
    int32_t debug;
    nt_silero_vad_cfg_t ten_vad;
} nt_vad_cfg_t;

typedef const void* (*create_vad_fn_t)(const void* cfg, float buffer_size_in_seconds);

static const void* nt_create_silero_vad(
    void* fn,
    const char* model,
    float threshold,
    float min_silence,
    float min_speech,
    int32_t window_size,
    float max_speech,
    int32_t sample_rate,
    int32_t num_threads,
    const char* provider,
    float buffer_size_in_seconds
) {
    nt_vad_cfg_t cfg;
    memset(&cfg, 0, sizeof(cfg));
    cfg.silero_vad.model = model;
    cfg.silero_vad.threshold = threshold;
    cfg.silero_vad.min_silence_duration = min_silence;
    cfg.silero_vad.min_speech_duration = min_speech;
    cfg.silero_vad.window_size = window_size;
    cfg.silero_vad.max_speech_duration = max_speech;
    cfg.sample_rate = sample_rate;
    cfg.num_threads = num_threads;
    cfg.provider = provider;
    return ((create_vad_fn_t)fn)(&cfg, buffer_size_in_seconds);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// Exact Windows amd64 ABI structs for sherpa-onnx v1.12.32 OfflineRecognizer (SenseVoice)
// and VoiceActivityDetector (Silero VAD), verified against c-api.h via gcc offsetof/sizeof.

type sherpaOfflineSenseVoiceModelConfig struct {
	Model    *byte
	Language *byte
	UseITN   int32
	_pad0    int32
}

type sherpaOfflineModelConfig struct {
	_before       [96]byte // transducer(24) + paraformer(8) + nemo_ctc(8) + whisper(48) + tdnn(8)
	Tokens        *byte    // offset 96
	NumThreads    int32    // offset 104
	Debug         int32    // offset 108
	Provider      *byte    // offset 112
	ModelType     *byte    // offset 120
	ModelingUnit  *byte    // offset 128
	BpeVocab      *byte    // offset 136
	TelespeechCtc *byte    // offset 144
	SenseVoice    sherpaOfflineSenseVoiceModelConfig // offset 152 (size 24)
	_after        [232]byte // moonshine..fire_red_asr_ctc -> total 408
}

type sherpaOfflineLMConfig struct {
	Model *byte
	Scale float32
	_pad0 int32
}

type sherpaOfflineRecognizerConfig struct {
	FeatConfig     sherpaFeatureConfig           // offset 0 (size 8)
	ModelConfig    sherpaOfflineModelConfig      // offset 8 (size 408)
	LMConfig       sherpaOfflineLMConfig         // offset 416 (size 16)
	DecodingMethod *byte                         // offset 432 (size 8)
	MaxActivePaths int32                         // offset 440 (size 4)
	_pad0          int32                         // offset 444 (size 4)
	HotwordsFile   *byte                         // offset 448 (size 8)
	HotwordsScore  float32                       // offset 456 (size 4)
	_pad1          int32                         // offset 460 (size 4)
	RuleFsts       *byte                         // offset 464 (size 8)
	RuleFars       *byte                         // offset 472 (size 8)
	BlankPenalty   float32                       // offset 480 (size 4)
	_pad2          int32                         // offset 484 (size 4)
	Hr             sherpaHomophoneReplacerConfig // offset 488 (size 24) -> total 512
}

type sherpaOfflineRecognizerResult struct {
	Text *byte
}

type sherpaSileroVadModelConfig struct {
	Model              *byte
	Threshold          float32
	MinSilenceDuration float32
	MinSpeechDuration  float32
	WindowSize         int32
	MaxSpeechDuration  float32
	_pad0              int32
}

type sherpaVadModelConfig struct {
	SileroVad  sherpaSileroVadModelConfig // offset 0 (size 32)
	SampleRate int32                      // offset 32
	NumThreads int32                      // offset 36
	Provider   *byte                      // offset 40
	Debug      int32                      // offset 48
	_pad0      int32                      // offset 52
	TenVad     sherpaSileroVadModelConfig // offset 56 (size 32) -> total 88
}

type sherpaSpeechSegment struct {
	Start   int32
	_pad0   int32
	Samples *float32
	N       int32
	_pad1   int32
}

type sherpaOfflineSpeechDenoiserGtcrnModelConfig struct {
	Model *byte
}

type sherpaOfflineSpeechDenoiserModelConfig struct {
	Gtcrn      sherpaOfflineSpeechDenoiserGtcrnModelConfig // offset 0 (size 8)
	NumThreads int32                                       // offset 8 (size 4)
	Debug      int32                                       // offset 12 (size 4)
	Provider   *byte                                       // offset 16 (size 8)
	DpdfNet    *byte                                       // offset 24 (size 8) -> total 32
}

type sherpaOfflineSpeechDenoiserConfig struct {
	Model sherpaOfflineSpeechDenoiserModelConfig // offset 0 (size 32)
}

type sherpaDenoisedAudio struct {
	Samples    *float32 // offset 0 (size 8)
	N          int32    // offset 8 (size 4)
	SampleRate int32    // offset 12 (size 4) -> total 16
}

var (
	offlineProcsOnce sync.Once
	offlineProcsErr  error

	procCreateOfflineRec        *syscall.Proc
	procDestroyOfflineRec       *syscall.Proc
	procCreateOfflineStream     *syscall.Proc
	procDestroyOfflineStream    *syscall.Proc
	procAcceptWaveformOffline   *syscall.Proc
	procDecodeOfflineStream     *syscall.Proc
	procGetOfflineStreamResult  *syscall.Proc
	procDestroyOfflineRecResult *syscall.Proc

	procCreateVAD            *syscall.Proc
	procDestroyVAD           *syscall.Proc
	procVADAcceptWaveform    *syscall.Proc
	procVADEmpty             *syscall.Proc
	procVADDetected          *syscall.Proc
	procVADPop               *syscall.Proc
	procVADFront             *syscall.Proc
	procVADReset             *syscall.Proc
	procVADFlush             *syscall.Proc
	procDestroySpeechSegment *syscall.Proc

	procCreateDenoiser       *syscall.Proc
	procDestroyDenoiser      *syscall.Proc
	procRunDenoiser          *syscall.Proc
	procDestroyDenoisedAudio *syscall.Proc
)

func ensureOfflineAndVADProcs(executablePath string) (string, error) {
	dir, err := ensureSherpaASRLoaded(executablePath)
	if err != nil {
		return "", err
	}
	offlineProcsOnce.Do(func() {
		if sherpaDLL == nil {
			offlineProcsErr = errors.New("sherpa-onnx-c-api.dll 未加载")
			return
		}
		find := func(name string) (*syscall.Proc, error) {
			p, e := sherpaDLL.FindProc(name)
			if e != nil {
				return nil, fmt.Errorf("缺少符号 %s: %w", name, e)
			}
			return p, nil
		}
		var e error
		if procCreateOfflineRec, e = find("SherpaOnnxCreateOfflineRecognizer"); e != nil {
			offlineProcsErr = e
			return
		}
		if procDestroyOfflineRec, e = find("SherpaOnnxDestroyOfflineRecognizer"); e != nil {
			offlineProcsErr = e
			return
		}
		if procCreateOfflineStream, e = find("SherpaOnnxCreateOfflineStream"); e != nil {
			offlineProcsErr = e
			return
		}
		if procDestroyOfflineStream, e = find("SherpaOnnxDestroyOfflineStream"); e != nil {
			offlineProcsErr = e
			return
		}
		if procAcceptWaveformOffline, e = find("SherpaOnnxAcceptWaveformOffline"); e != nil {
			offlineProcsErr = e
			return
		}
		if procDecodeOfflineStream, e = find("SherpaOnnxDecodeOfflineStream"); e != nil {
			offlineProcsErr = e
			return
		}
		if procGetOfflineStreamResult, e = find("SherpaOnnxGetOfflineStreamResult"); e != nil {
			offlineProcsErr = e
			return
		}
		if procDestroyOfflineRecResult, e = find("SherpaOnnxDestroyOfflineRecognizerResult"); e != nil {
			offlineProcsErr = e
			return
		}
		if procCreateVAD, e = find("SherpaOnnxCreateVoiceActivityDetector"); e != nil {
			offlineProcsErr = e
			return
		}
		if procDestroyVAD, e = find("SherpaOnnxDestroyVoiceActivityDetector"); e != nil {
			offlineProcsErr = e
			return
		}
		if procVADAcceptWaveform, e = find("SherpaOnnxVoiceActivityDetectorAcceptWaveform"); e != nil {
			offlineProcsErr = e
			return
		}
		if procVADEmpty, e = find("SherpaOnnxVoiceActivityDetectorEmpty"); e != nil {
			offlineProcsErr = e
			return
		}
		if procVADDetected, e = find("SherpaOnnxVoiceActivityDetectorDetected"); e != nil {
			offlineProcsErr = e
			return
		}
		if procVADPop, e = find("SherpaOnnxVoiceActivityDetectorPop"); e != nil {
			offlineProcsErr = e
			return
		}
		if procVADFront, e = find("SherpaOnnxVoiceActivityDetectorFront"); e != nil {
			offlineProcsErr = e
			return
		}
		if procVADReset, e = find("SherpaOnnxVoiceActivityDetectorReset"); e != nil {
			offlineProcsErr = e
			return
		}
		if procVADFlush, e = find("SherpaOnnxVoiceActivityDetectorFlush"); e != nil {
			offlineProcsErr = e
			return
		}
		if procDestroySpeechSegment, e = find("SherpaOnnxDestroySpeechSegment"); e != nil {
			offlineProcsErr = e
			return
		}
		// Optional GTCRN neural speech denoiser (present in sherpa-onnx >= 1.12).
		procCreateDenoiser, _ = sherpaDLL.FindProc("SherpaOnnxCreateOfflineSpeechDenoiser")
		procDestroyDenoiser, _ = sherpaDLL.FindProc("SherpaOnnxDestroyOfflineSpeechDenoiser")
		procRunDenoiser, _ = sherpaDLL.FindProc("SherpaOnnxOfflineSpeechDenoiserRun")
		procDestroyDenoisedAudio, _ = sherpaDLL.FindProc("SherpaOnnxDestroyDenoisedAudio")
	})
	return dir, offlineProcsErr
}

// sileroVAD wraps SherpaOnnxVoiceActivityDetector using embedded silero_vad.int8.onnx (208 KB),
// augmented with a rolling raw-audio ring buffer so every emitted speech segment automatically
// includes 250 ms of real pre-speech audio + 150 ms of real post-speech audio (preventing
// Silero VAD from clipping soft initial stop/fricative consonants like 霸/散/复/冻/地).
type sileroVAD struct {
	mu           sync.Mutex
	vad          uintptr
	closed       bool
	windowSize   int
	pending      []float32
	ring         []float32
	ringCap      int64
	totalFed     int64
}

func newSileroVAD(executablePath string, threshold float32) (*sileroVAD, error) {
	dir, err := ensureOfflineAndVADProcs(executablePath)
	if err != nil {
		return nil, err
	}
	vadModel := filepath.Join(dir, "silero_vad.int8.onnx")
	if info, serr := os.Stat(vadModel); serr != nil || info.Size() == 0 {
		return nil, fmt.Errorf("未找到 Silero VAD 模型：%s", vadModel)
	}
	if threshold < 0.20 {
		threshold = 0.20
	}
	if threshold > 0.75 {
		threshold = 0.75
	}

	cModel := C.CString(vadModel)
	defer C.free(unsafe.Pointer(cModel))
	cProv := C.CString("cpu")
	defer C.free(unsafe.Pointer(cProv))

	// Build SherpaOnnxVadModelConfig in C and pass float32 buffer_size_in_seconds so
	// both CGO pointer rules and Windows x64 XMM1 ABI are 100% satisfied.
	vadPtr := uintptr(C.nt_create_silero_vad(
		cHeapPointer(procCreateVAD.Addr()),
		cModel,
		C.float(threshold),
		C.float(0.24), // fast 240 ms end-of-word trigger for short commands like "霸体" / "散"
		C.float(0.06), // capture crisp 1-syllable commands ("散")
		C.int32_t(512),
		C.float(5.0),
		C.int32_t(captureRate),
		C.int32_t(1),
		cProv,
		C.float(20.0),
	))
	if vadPtr == 0 {
		return nil, errors.New("创建 Silero VAD 实例失败")
	}
	const ringSec = 10
	ringCap := int64(captureRate * ringSec)
	return &sileroVAD{
		vad:        vadPtr,
		windowSize: 512,
		pending:    make([]float32, 0, 2048),
		ring:       make([]float32, ringCap),
		ringCap:    ringCap,
	}, nil
}

func (v *sileroVAD) appendRingLocked(samples []float32) {
	for _, s := range samples {
		v.ring[v.totalFed%v.ringCap] = s
		v.totalFed++
	}
}

func (v *sileroVAD) sliceRingLocked(startIdx, endIdx int64) ([]float32, bool) {
	minAvail := v.totalFed - v.ringCap
	if minAvail < 0 {
		minAvail = 0
	}
	if startIdx < minAvail {
		startIdx = minAvail
	}
	if endIdx > v.totalFed {
		endIdx = v.totalFed
	}
	if endIdx <= startIdx || endIdx-startIdx > int64(captureRate*12) {
		return nil, false
	}
	n := int(endIdx - startIdx)
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = v.ring[(startIdx+int64(i))%v.ringCap]
	}
	return out, true
}

// Feed pushes 16 kHz mono samples into Silero VAD in 512-sample windows and returns
// any completed speech segments with 250 ms real pre-speech & 150 ms post-speech padding.
func (v *sileroVAD) Feed(samples []float32) [][]float32 {
	if v == nil || len(samples) == 0 {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.vad == 0 {
		return nil
	}

	v.appendRingLocked(samples)
	v.pending = append(v.pending, samples...)
	for len(v.pending) >= v.windowSize {
		chunk := v.pending[:v.windowSize]
		procVADAcceptWaveform.Call(v.vad, uintptr(unsafe.Pointer(&chunk[0])), uintptr(len(chunk)))
		runtime.KeepAlive(chunk)
		v.pending = v.pending[v.windowSize:]
	}
	// Avoid unbounded backing array growth.
	if cap(v.pending) > 8192 && len(v.pending) < 1024 {
		v.pending = append(make([]float32, 0, 2048), v.pending...)
	}

	return v.drainSegmentsLocked()
}

// Flush flushes any buffered speech tail and returns completed segments.
func (v *sileroVAD) Flush() [][]float32 {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.vad == 0 {
		return nil
	}
	if len(v.pending) > 0 {
		pad := make([]float32, v.windowSize)
		copy(pad, v.pending)
		procVADAcceptWaveform.Call(v.vad, uintptr(unsafe.Pointer(&pad[0])), uintptr(len(pad)))
		v.pending = v.pending[:0]
	}
	procVADFlush.Call(v.vad)
	return v.drainSegmentsLocked()
}

func (v *sileroVAD) drainSegmentsLocked() [][]float32 {
	const (
		minPrePadSamples = captureRate * 45 / 100 // 450 ms minimum pre-speech pad (Silero v5 onset ramp)
		maxBacktrack     = captureRate * 75 / 100 // backtrack up to 750 ms if energy onset started earlier
		postPadSamples   = captureRate * 18 / 100 // 180 ms post-speech tail
		leadSilence      = captureRate * 15 / 100 // 150 ms zero-padded margin for SenseVoice encoder
	)
	var segs [][]float32
	for {
		empty, _, _ := procVADEmpty.Call(v.vad)
		if int32(empty) != 0 {
			break
		}
		segPtr, _, _ := procVADFront.Call(v.vad)
		if segPtr != 0 {
			seg := (*sherpaSpeechSegment)(cHeapPointer(segPtr))
			if seg.Samples != nil && seg.N > 0 && seg.N <= captureRate*15 {
				startIdx := int64(seg.Start) - int64(minPrePadSamples)
				// Backtrack further if earlier 10 ms hops still contain active speech energy.
				if back, ok := v.backtrackOnsetLocked(int64(seg.Start), int64(maxBacktrack)); ok && back < startIdx {
					startIdx = back
				}
				endIdx := int64(seg.Start) + int64(seg.N) + int64(postPadSamples)
				var body []float32
				if padded, ok := v.sliceRingLocked(startIdx, endIdx); ok && len(padded) >= int(seg.N) {
					body = padded
				} else {
					src := unsafe.Slice(seg.Samples, int(seg.N))
					body = make([]float32, len(src))
					copy(body, src)
				}
				// Surround with gentle zero-pad so SenseVoiceSmall never clips frame-0 tokens.
				out := make([]float32, leadSilence+len(body)+leadSilence)
				copy(out[leadSilence:], body)
				segs = append(segs, out)
			}
			procDestroySpeechSegment.Call(segPtr)
		}
		procVADPop.Call(v.vad)
	}
	return segs
}

func (v *sileroVAD) backtrackOnsetLocked(vadStart, maxBack int64) (int64, bool) {
	winStart := vadStart - maxBack
	minAvail := v.totalFed - v.ringCap
	if minAvail < 0 {
		minAvail = 0
	}
	if winStart < minAvail {
		winStart = minAvail
	}
	if vadStart <= winStart+320 {
		return vadStart, false
	}
	raw, ok := v.sliceRingLocked(winStart, vadStart)
	if !ok || len(raw) < 320 {
		return vadStart, false
	}
	const hop = 160 // 10 ms
	nHops := len(raw) / hop
	// Find the earliest hop in the pre-VAD window whose RMS exceeds 0.025 (clear speech onset).
	earliest := -1
	for h := 0; h < nHops; h++ {
		s0 := h * hop
		sum := float64(0)
		for i := s0; i < s0+hop; i++ {
			f := float64(raw[i])
			sum += f * f
		}
		if sum/float64(hop) > 0.025*0.025 {
			earliest = h
			break
		}
	}
	if earliest < 0 {
		return vadStart, false
	}
	// Include 80 ms before the earliest energy hop.
	onset := winStart + int64(earliest*hop) - int64(captureRate*8/100)
	if onset < minAvail {
		onset = minAvail
	}
	return onset, true
}

func (v *sileroVAD) Reset() {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.vad == 0 {
		return
	}
	v.pending = v.pending[:0]
	v.totalFed = 0
	procVADReset.Call(v.vad)
}

func (v *sileroVAD) Close() {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return
	}
	v.closed = true
	if v.vad != 0 {
		procDestroyVAD.Call(v.vad)
		v.vad = 0
	}
}

// senseVoiceASR wraps SherpaOnnxOfflineRecognizer with Alibaba FunAudioLLM SenseVoiceSmall INT8
// (400,000 hours multi-accent Mandarin, Cantonese, and dialects; bidirectional non-autoregressive).
type senseVoiceASR struct {
	mu     sync.Mutex
	rec    uintptr
	closed bool
}

func newSenseVoiceASR(executablePath, modelDir, language string) (*senseVoiceASR, error) {
	if _, err := ensureOfflineAndVADProcs(executablePath); err != nil {
		return nil, err
	}
	if !senseVoiceDirReady(modelDir) {
		return nil, fmt.Errorf("未找到 SenseVoiceSmall 模型目录：%s", modelDir)
	}
	lang := normalizeVoiceLanguage(language)

	modelC := cStr(filepath.Join(modelDir, "model.int8.onnx"))
	tokC := cStr(filepath.Join(modelDir, "tokens.txt"))
	langC := cStr(lang)
	provC := cStr("cpu")
	decC := cStr("greedy_search")

	threads := int32(runtime.NumCPU() / 2)
	if threads < 2 {
		threads = 2
	}
	if threads > 4 {
		threads = 4
	}

	cfg := sherpaOfflineRecognizerConfig{
		FeatConfig: sherpaFeatureConfig{
			SampleRate: captureRate,
			FeatureDim: 80,
		},
		ModelConfig: sherpaOfflineModelConfig{
			Tokens:     &tokC[0],
			NumThreads: threads,
			Provider:   &provC[0],
			SenseVoice: sherpaOfflineSenseVoiceModelConfig{
				Model:    &modelC[0],
				Language: &langC[0],
				UseITN:   1,
			},
		},
		DecodingMethod: &decC[0],
		MaxActivePaths: 4,
	}

	rec, _, _ := procCreateOfflineRec.Call(uintptr(unsafe.Pointer(&cfg)))
	runtime.KeepAlive(modelC)
	runtime.KeepAlive(tokC)
	runtime.KeepAlive(langC)
	runtime.KeepAlive(provC)
	runtime.KeepAlive(decC)
	runtime.KeepAlive(&cfg)
	if rec == 0 {
		return nil, errors.New("创建 SenseVoiceSmall 语音模型实例失败")
	}
	return &senseVoiceASR{rec: rec}, nil
}

// Decode transcribes one 16 kHz float32 speech clip with bidirectional SenseVoiceSmall.
func (s *senseVoiceASR) Decode(samples []float32) string {
	if s == nil || len(samples) == 0 {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.rec == 0 {
		return ""
	}
	stream, _, _ := procCreateOfflineStream.Call(s.rec)
	if stream == 0 {
		return ""
	}
	defer procDestroyOfflineStream.Call(stream)

	procAcceptWaveformOffline.Call(
		stream,
		uintptr(captureRate),
		uintptr(unsafe.Pointer(&samples[0])),
		uintptr(len(samples)),
	)
	runtime.KeepAlive(samples)

	procDecodeOfflineStream.Call(s.rec, stream)

	resPtr, _, _ := procGetOfflineStreamResult.Call(stream)
	if resPtr == 0 {
		return ""
	}
	res := (*sherpaOfflineRecognizerResult)(cHeapPointer(resPtr))
	text := strings.TrimSpace(goStringFromC(res.Text))
	procDestroyOfflineRecResult.Call(resPtr)
	return text
}

func (s *senseVoiceASR) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.rec != 0 {
		procDestroyOfflineRec.Call(s.rec)
		s.rec = 0
	}
}

func normalizeVoiceLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "yue", "cantonese":
		return "yue"
	case "auto", "":
		return "zh"
	case "multi":
		return "auto"
	default:
		return "zh"
	}
}

// gtcrnDenoiser wraps SherpaOnnxOfflineSpeechDenoiser using the embedded 0.51 MB
// gtcrn_simple.onnx neural speech enhancement model to strip background game SFX,
// BGM, keyboard clicks, and fan noise before word-voiceprint matching & ASR (~5 ms/clip).
type gtcrnDenoiser struct {
	mu     sync.Mutex
	sd     uintptr
	closed bool
}

func newGTCRNDenoiser(executablePath string) (*gtcrnDenoiser, error) {
	dir, err := ensureOfflineAndVADProcs(executablePath)
	if err != nil {
		return nil, err
	}
	if procCreateDenoiser == nil || procDestroyDenoiser == nil || procRunDenoiser == nil || procDestroyDenoisedAudio == nil {
		return nil, errors.New("当前 sherpa-onnx 运行库缺少 GTCRN 降噪接口")
	}
	modelPath := filepath.Join(dir, "gtcrn_simple.onnx")
	if info, serr := os.Stat(modelPath); serr != nil || info.Size() < 100_000 {
		return nil, fmt.Errorf("未找到 GTCRN 降噪模型：%s", modelPath)
	}
	modelC := cStr(modelPath)
	provC := cStr("cpu")
	cfg := sherpaOfflineSpeechDenoiserConfig{
		Model: sherpaOfflineSpeechDenoiserModelConfig{
			Gtcrn:      sherpaOfflineSpeechDenoiserGtcrnModelConfig{Model: &modelC[0]},
			NumThreads: 2,
			Provider:   &provC[0],
		},
	}
	sd, _, _ := procCreateDenoiser.Call(uintptr(unsafe.Pointer(&cfg)))
	runtime.KeepAlive(modelC)
	runtime.KeepAlive(provC)
	runtime.KeepAlive(&cfg)
	if sd == 0 {
		return nil, errors.New("创建 GTCRN 神经降噪实例失败")
	}
	return &gtcrnDenoiser{sd: sd}, nil
}

// Enhance denoises a 16 kHz mono float32 clip via GTCRN neural speech enhancement.
// Returns a newly allocated slice, or falls back to the input slice on any error.
func (d *gtcrnDenoiser) Enhance(samples []float32) []float32 {
	if d == nil || len(samples) < 512 {
		return samples
	}
	trimmed := TrimForDenoiser(samples)
	if len(trimmed) < 512 {
		trimmed = samples
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.sd == 0 {
		return trimmed
	}
	resPtr, _, _ := procRunDenoiser.Call(
		d.sd,
		uintptr(unsafe.Pointer(&trimmed[0])),
		uintptr(len(trimmed)),
		uintptr(captureRate),
	)
	runtime.KeepAlive(trimmed)
	if resPtr == 0 {
		return trimmed
	}
	defer procDestroyDenoisedAudio.Call(resPtr)
	res := (*sherpaDenoisedAudio)(cHeapPointer(resPtr))
	if res.Samples == nil || res.N <= 0 || res.N > captureRate*20 {
		return samples
	}
	src := unsafe.Slice(res.Samples, int(res.N))
	out := make([]float32, len(src))
	copy(out, src)
	return out
}

func (d *gtcrnDenoiser) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	d.closed = true
	if d.sd != 0 {
		procDestroyDenoiser.Call(d.sd)
		d.sd = 0
	}
}
