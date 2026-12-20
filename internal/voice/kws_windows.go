//go:build windows

package voice

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"narutotimer/internal/cacheprune"
	"narutotimer/internal/neural"
	"narutotimer/internal/ocr"
)

//go:embed embedded/kws_windows.tar.gz
var embeddedASRWindows []byte

// Exact Windows amd64 ABI layout for sherpa-onnx v1.12.32 c-api.h OnlineRecognizer structs.
type sherpaFeatureConfig struct {
	SampleRate int32
	FeatureDim int32
}

type sherpaOnlineTransducerModelConfig struct {
	Encoder *byte
	Decoder *byte
	Joiner  *byte
}

type sherpaOnlineParaformerModelConfig struct {
	Encoder *byte
	Decoder *byte
}

type sherpaOnlineZipformer2CtcModelConfig struct {
	Model *byte
}

type sherpaOnlineNemoCtcModelConfig struct {
	Model *byte
}

type sherpaOnlineToneCtcModelConfig struct {
	Model *byte
}

type sherpaOnlineModelConfig struct {
	Transducer    sherpaOnlineTransducerModelConfig
	Paraformer    sherpaOnlineParaformerModelConfig
	Zipformer2Ctc sherpaOnlineZipformer2CtcModelConfig
	Tokens        *byte
	NumThreads    int32
	_pad0         int32
	Provider      *byte
	Debug         int32
	_pad1         int32
	ModelType     *byte
	ModelingUnit  *byte
	BpeVocab      *byte
	TokensBuf     *byte
	TokensBufSize int32
	_pad2         int32
	NemoCtc       sherpaOnlineNemoCtcModelConfig
	ToneCtc       sherpaOnlineToneCtcModelConfig
}

type sherpaOnlineCtcFstDecoderConfig struct {
	Graph     *byte
	MaxActive int32
	_pad0     int32
}

type sherpaHomophoneReplacerConfig struct {
	DictDir  *byte
	Lexicon  *byte
	RuleFsts *byte
}

type sherpaOnlineRecognizerConfig struct {
	FeatConfig              sherpaFeatureConfig
	ModelConfig             sherpaOnlineModelConfig
	DecodingMethod          *byte
	MaxActivePaths          int32
	EnableEndpoint          int32
	Rule1MinTrailingSilence float32
	Rule2MinTrailingSilence float32
	Rule3MinUtteranceLength float32
	_padA                   int32
	HotwordsFile            *byte
	HotwordsScore           float32
	_padB                   int32
	CtcFstDecoderConfig     sherpaOnlineCtcFstDecoderConfig
	RuleFsts                *byte
	RuleFars                *byte
	BlankPenalty            float32
	_padC                   int32
	HotwordsBuf             *byte
	HotwordsBufSize         int32
	_padD                   int32
	Hr                      sherpaHomophoneReplacerConfig
}

type sherpaOnlineRecognizerResult struct {
	Text *byte
}

var (
	sherpaOnce sync.Once
	sherpaErr  error
	sherpaDir  string

	sherpaDLL                  *syscall.DLL
	procCreateOnlineRec        *syscall.Proc
	procDestroyOnlineRec       *syscall.Proc
	procCreateOnlineStream     *syscall.Proc
	procDestroyOnlineStream    *syscall.Proc
	procAcceptWaveform         *syscall.Proc
	procIsOnlineStreamReady    *syscall.Proc
	procDecodeOnlineStream     *syscall.Proc
	procGetOnlineStreamResult  *syscall.Proc
	procDestroyOnlineRecResult *syscall.Proc
	procResetOnlineStream      *syscall.Proc
	procIsOnlineEndpoint       *syscall.Proc
)

// HasEmbeddedKWS reports whether the Windows binary includes the offline Zipformer voice bundle.
func HasEmbeddedKWS() bool {
	return len(embeddedASRWindows) > 0
}

func ensureSherpaASRLoaded(executablePath string) (string, error) {
	sherpaOnce.Do(func() {
		dir, err := resolveOrExtractASRBundle(executablePath)
		if err != nil {
			sherpaErr = err
			return
		}
		sherpaDir = dir

		// Pre-load our already-bundled onnxruntime.dll (1.24.4 DirectML) so sherpa-onnx-c-api.dll
		// binds to it directly without duplicating onnxruntime.dll.
		ortPath := findORTForVoice(executablePath, dir)
		if ortPath != "" {
			if _, loadErr := syscall.LoadDLL(ortPath); loadErr != nil {
				sherpaErr = fmt.Errorf("加载 onnxruntime.dll 失败：%w", loadErr)
				return
			}
		}

		dllPath := filepath.Join(dir, "sherpa-onnx-c-api.dll")
		dll, err := syscall.LoadDLL(dllPath)
		if err != nil {
			sherpaErr = fmt.Errorf("加载 sherpa-onnx-c-api.dll 失败：%w", err)
			return
		}
		find := func(name string) (*syscall.Proc, error) {
			p, e := dll.FindProc(name)
			if e != nil {
				return nil, fmt.Errorf("缺少符号 %s: %w", name, e)
			}
			return p, nil
		}
		if procCreateOnlineRec, err = find("SherpaOnnxCreateOnlineRecognizer"); err != nil {
			sherpaErr = err
			return
		}
		if procDestroyOnlineRec, err = find("SherpaOnnxDestroyOnlineRecognizer"); err != nil {
			sherpaErr = err
			return
		}
		if procCreateOnlineStream, err = find("SherpaOnnxCreateOnlineStream"); err != nil {
			sherpaErr = err
			return
		}
		if procDestroyOnlineStream, err = find("SherpaOnnxDestroyOnlineStream"); err != nil {
			sherpaErr = err
			return
		}
		if procAcceptWaveform, err = find("SherpaOnnxOnlineStreamAcceptWaveform"); err != nil {
			sherpaErr = err
			return
		}
		if procIsOnlineStreamReady, err = find("SherpaOnnxIsOnlineStreamReady"); err != nil {
			sherpaErr = err
			return
		}
		if procDecodeOnlineStream, err = find("SherpaOnnxDecodeOnlineStream"); err != nil {
			sherpaErr = err
			return
		}
		if procGetOnlineStreamResult, err = find("SherpaOnnxGetOnlineStreamResult"); err != nil {
			sherpaErr = err
			return
		}
		if procDestroyOnlineRecResult, err = find("SherpaOnnxDestroyOnlineRecognizerResult"); err != nil {
			sherpaErr = err
			return
		}
		if procResetOnlineStream, err = find("SherpaOnnxOnlineStreamReset"); err != nil {
			sherpaErr = err
			return
		}
		if procIsOnlineEndpoint, err = find("SherpaOnnxOnlineStreamIsEndpoint"); err != nil {
			sherpaErr = err
			return
		}
		sherpaDLL = dll
	})
	return sherpaDir, sherpaErr
}

func findORTForVoice(executablePath, asrDir string) string {
	if env := strings.TrimSpace(os.Getenv("NARUTO_ORT_DLL")); env != "" {
		if info, err := os.Stat(env); err == nil && info.Size() > 0 {
			return env
		}
	}
	if strings.TrimSpace(executablePath) == "" {
		if exe, err := os.Executable(); err == nil {
			executablePath = exe
		}
	}
	mp := neural.FindModelsDir(executablePath)
	if mp.DirectMLORTDLL != "" {
		if info, err := os.Stat(mp.DirectMLORTDLL); err == nil && info.Size() > 0 {
			return mp.DirectMLORTDLL
		}
	}
	for _, cand := range []string{
		filepath.Join(asrDir, "onnxruntime.dll"),
		filepath.Join(filepath.Dir(executablePath), "onnxruntime.dll"),
		filepath.Join(filepath.Dir(executablePath), "models", "directml", "onnxruntime.dll"),
	} {
		if info, err := os.Stat(cand); err == nil && info.Size() > 0 {
			return cand
		}
	}
	if dllPath, _, err := ocr.PrepareRuntimeLibrary(); err == nil && dllPath != "" {
		return dllPath
	}
	return ""
}

func resolveOrExtractASRBundle(executablePath string) (string, error) {
	if env := strings.TrimSpace(os.Getenv("NARUTO_VOICE_DIR")); env != "" && asrFilesPresent(env) {
		return env, nil
	}
	if executablePath != "" {
		ext := filepath.Join(filepath.Dir(executablePath), "models", "voice_asr")
		if asrFilesPresent(ext) {
			return ext, nil
		}
	}
	if len(embeddedASRWindows) == 0 {
		return "", errors.New("未内置离线 Zipformer 流式中文语音模型")
	}

	cacheRoot, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(cacheRoot) == "" {
		cacheRoot = os.TempDir()
	}
	sum := sha256.Sum256(embeddedASRWindows)
	key := hex.EncodeToString(sum[:])[:16]
	dstDir := filepath.Join(cacheRoot, "naruto-timer", "voice-asr", key)
	marker := filepath.Join(dstDir, ".ready")
	if _, err := os.Stat(marker); err == nil && asrFilesPresent(dstDir) {
		cacheprune.RegisterAndPruneAsync("voice-asr", dstDir)
		return dstDir, nil
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return "", err
	}
	if err := unpackTarGzVoice(dstDir, embeddedASRWindows); err != nil {
		return "", err
	}
	_ = os.WriteFile(marker, []byte("ok"), 0o600)
	cacheprune.RegisterAndPruneAsync("voice-asr", dstDir)
	return dstDir, nil
}

func asrFilesPresent(dir string) bool {
	for _, name := range []string{"sherpa-onnx-c-api.dll", "model.int8.onnx", "tokens.txt"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.IsDir() || info.Size() == 0 {
			return false
		}
	}
	return true
}

func unpackTarGzVoice(dstDir string, raw []byte) error {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	cleanRoot := filepath.Clean(dstDir)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		base := filepath.Base(hdr.Name)
		if base == "" || base == "." || base == ".." {
			continue
		}
		target := filepath.Join(cleanRoot, base)
		tmp, err := os.CreateTemp(cleanRoot, ".asr-*.tmp")
		if err != nil {
			return err
		}
		tmpName := tmp.Name()
		if _, err := io.Copy(tmp, tr); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
			return err
		}
		_ = tmp.Close()
		if err := os.Rename(tmpName, target); err != nil {
			_ = os.Remove(tmpName)
			if info, se := os.Stat(target); se != nil || info.Size() == 0 {
				return err
			}
		}
	}
}

type sherpaASR struct {
	mu     sync.Mutex
	rec    uintptr
	stream uintptr
	closed bool
}

func newSherpaASR(executablePath string) (*sherpaASR, error) {
	dir, err := ensureSherpaASRLoaded(executablePath)
	if err != nil {
		return nil, err
	}

	modelC := cStr(filepath.Join(dir, "model.int8.onnx"))
	tokC := cStr(filepath.Join(dir, "tokens.txt"))
	provC := cStr("cpu")
	decC := cStr("greedy_search")

	cfg := sherpaOnlineRecognizerConfig{
		FeatConfig: sherpaFeatureConfig{
			SampleRate: captureRate,
			FeatureDim: 80,
		},
		ModelConfig: sherpaOnlineModelConfig{
			Zipformer2Ctc: sherpaOnlineZipformer2CtcModelConfig{Model: &modelC[0]},
			Tokens:        &tokC[0],
			NumThreads:    2,
			Provider:      &provC[0],
		},
		DecodingMethod:          &decC[0],
		MaxActivePaths:          4,
		EnableEndpoint:          1,
		Rule1MinTrailingSilence: 10.0,
		Rule2MinTrailingSilence: 0.65,
		Rule3MinUtteranceLength: 12.0,
	}

	rec, _, _ := procCreateOnlineRec.Call(uintptr(unsafe.Pointer(&cfg)))
	runtime.KeepAlive(modelC)
	runtime.KeepAlive(tokC)
	runtime.KeepAlive(provC)
	runtime.KeepAlive(decC)
	if rec == 0 {
		return nil, errors.New("创建 Zipformer 流式中文语音模型实例失败")
	}

	stream, _, _ := procCreateOnlineStream.Call(rec)
	if stream == 0 {
		procDestroyOnlineRec.Call(rec)
		return nil, errors.New("创建流式语音解码流失败")
	}
	return &sherpaASR{rec: rec, stream: stream}, nil
}

// FeedSamples pushes 16 kHz mono float32 PCM samples and returns the current streaming
// Chinese transcript and whether an utterance endpoint (trailing silence) was reached.
func (a *sherpaASR) FeedSamples(samples []float32) (text string, isEndpoint bool) {
	if a == nil || len(samples) == 0 {
		return "", false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.rec == 0 || a.stream == 0 {
		return "", false
	}

	procAcceptWaveform.Call(
		a.stream,
		uintptr(captureRate),
		uintptr(unsafe.Pointer(&samples[0])),
		uintptr(len(samples)),
	)
	runtime.KeepAlive(samples)

	for {
		ready, _, _ := procIsOnlineStreamReady.Call(a.rec, a.stream)
		if int32(ready) == 0 {
			break
		}
		procDecodeOnlineStream.Call(a.rec, a.stream)
	}

	resPtr, _, _ := procGetOnlineStreamResult.Call(a.rec, a.stream)
	if resPtr != 0 {
		res := (*sherpaOnlineRecognizerResult)(cHeapPointer(resPtr))
		text = strings.TrimSpace(goStringFromC(res.Text))
		procDestroyOnlineRecResult.Call(resPtr)
	}
	ep, _, _ := procIsOnlineEndpoint.Call(a.rec, a.stream)
	return text, int32(ep) != 0
}

// Reset recreates a brand-new OnlineStream (<0.05ms, zero model reload).
// For Zipformer2Ctc, recreating the stream avoids stale chunk/left-context carryover
// that SherpaOnnxOnlineStreamReset leaves behind on the first syllable of the next utterance.
func (a *sherpaASR) Reset() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.rec == 0 {
		return
	}
	newStream, _, _ := procCreateOnlineStream.Call(a.rec)
	if newStream != 0 {
		if a.stream != 0 {
			procDestroyOnlineStream.Call(a.stream)
		}
		a.stream = newStream
		return
	}
	if a.stream != 0 {
		procResetOnlineStream.Call(a.rec, a.stream)
	}
}

func (a *sherpaASR) Close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	a.closed = true
	if a.stream != 0 {
		procDestroyOnlineStream.Call(a.stream)
		a.stream = 0
	}
	if a.rec != 0 {
		procDestroyOnlineRec.Call(a.rec)
		a.rec = 0
	}
}

func cStr(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// cHeapPointer converts a non-Go C-heap address returned by syscall.LazyProc.Call
// into an unsafe.Pointer. Only valid for pointers allocated by native C/C++ code.
func cHeapPointer(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func goStringFromC(p *byte) string {
	if p == nil {
		return ""
	}
	buf := unsafe.Slice(p, 4096)
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i])
		}
	}
	return string(buf)
}
