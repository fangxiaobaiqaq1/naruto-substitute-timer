//go:build windows && amd64 && cgo

package neural

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	ort "github.com/yalue/onnxruntime_go"
	"golang.org/x/sys/windows"

	"narutotimer/internal/ocr"
	"narutotimer/internal/win"
)

const (
	neuralWorkerArgument = "--timer-local-neural-worker-v1"
	neuralBenchArgument  = "--timer-neural-bench"
)

// Self-re-exec helper worker: keeps ONNX Runtime + DirectML/CPU sessions completely
// isolated from the Fyne GUI and capture process (same pattern as internal/ocr).
func init() {
	if len(os.Args) == 2 && os.Args[1] == neuralWorkerArgument {
		if err := runNeuralWorker(); err != nil {
			_ = json.NewEncoder(os.Stdout).Encode(workerReady{Error: err.Error()})
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) >= 2 && os.Args[1] == neuralBenchArgument {
		mode := DeviceHybrid
		iters := 40
		if len(os.Args) >= 3 {
			mode = NormalizeDeviceMode(os.Args[2])
		}
		if len(os.Args) >= 4 {
			if n, err := strconv.Atoi(os.Args[3]); err == nil && n > 0 {
				iters = n
			}
		}
		if err := runNeuralBench(mode, iters); err != nil {
			fmt.Fprintf(os.Stderr, "bench error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

type workerReady struct {
	Ready      bool   `json:"ready"`
	Provider   string `json:"provider,omitempty"`
	DeviceMode string `json:"device_mode,omitempty"`
	GPUName    string `json:"gpu_name,omitempty"`
	M0Provider string `json:"m0_provider,omitempty"`
	M1Provider string `json:"m1_provider,omitempty"`
	M3Provider string `json:"m3_provider,omitempty"`
	HasM0      bool   `json:"has_m0"`
	HasM1      bool   `json:"has_m1"`
	HasM3      bool   `json:"has_m3"`
	HasM2      bool   `json:"has_m2"`
	Error      string `json:"error,omitempty"`
}

type workerReqHeader struct {
	SceneLen       int `json:"sc"`
	LeftBeadLen    int `json:"lb"`
	RightBeadLen   int `json:"rb"`
	LeftAvatarLen  int `json:"la"`
	RightAvatarLen int `json:"ra"`
	BattleLen      int `json:"bt"`
}

type localWorkerBackend struct {
	mu         sync.Mutex
	exe        string
	deviceMode string
	paths      ModelPaths
	info       BackendInfo
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdinBuf   *bufio.Writer
	stdout     *bufio.Reader
	closed     bool
	startFails int
}

// NewLocalBackend discovers local AI models next to executablePath and creates
// an isolated Windows ONNX Runtime subprocess backend using deviceMode ("gpu", "hybrid", or "cpu").
// If no models are present, it returns a safe unavailable backend without launching any child process.
func NewLocalBackend(executablePath string, deviceMode string) ShadowBackend {
	mode := NormalizeDeviceMode(deviceMode)
	paths := FindModelsDir(executablePath)
	provider := "cpu"
	if mode == DeviceGPU && paths.HasDirectML() {
		provider = "directml"
	} else if mode == DeviceHybrid && paths.HasDirectML() {
		provider = "hybrid"
	}
	info := BackendInfo{
		Available:   paths.HasAny(),
		Provider:    provider,
		DeviceMode:  mode,
		ModelsDir:    paths.Root,
		ModelVersion: paths.ModelVersion,
		ModelBuiltin: paths.IsBuiltin,
		HasDirectML:  paths.HasDirectML(),
		HasM0:       paths.HasM0(),
		HasM1:       paths.HasM1(),
		HasM3:       paths.HasM3(),
		HasM2:       paths.HasM2(),
	}
	if !paths.HasAny() {
		info.Provider = "unavailable"
		info.Error = "未找到 models/ 目录下的 AI 模型（m0_scene / m1_beads / m3_avatar）"
	}
	if executablePath == "" {
		executablePath, _ = os.Executable()
	}
	return &localWorkerBackend{
		exe:        executablePath,
		deviceMode: mode,
		paths:      paths,
		info:       info,
	}
}

func (b *localWorkerBackend) Info() BackendInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.info
}

func (b *localWorkerBackend) Infer(req InferRequest) (InferResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return InferResponse{}, errors.New("neural worker closed")
	}
	if !b.info.Available {
		return InferResponse{}, errors.New(b.info.Error)
	}
	if err := b.ensureStartedLocked(); err != nil {
		b.info.Error = err.Error()
		return InferResponse{}, err
	}

	hdr := workerReqHeader{
		SceneLen:       len(req.SceneRGB),
		LeftBeadLen:    len(req.LeftBeadRGB),
		RightBeadLen:   len(req.RightBeadRGB),
		LeftAvatarLen:  len(req.LeftAvatarRGB),
		RightAvatarLen: len(req.RightAvatarRGB),
		BattleLen:      len(req.BattleRGB),
	}
	hdrBytes, err := json.Marshal(hdr)
	if err != nil {
		return InferResponse{}, err
	}
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(hdrBytes)))
	writeAll := func(p []byte) error {
		if len(p) == 0 {
			return nil
		}
		_, werr := b.stdinBuf.Write(p)
		return werr
	}
	if err := writeAll(lenBuf[:]); err != nil {
		b.killLocked()
		return InferResponse{}, err
	}
	if err := writeAll(hdrBytes); err != nil {
		b.killLocked()
		return InferResponse{}, err
	}
	for _, buf := range [][]byte{req.SceneRGB, req.LeftBeadRGB, req.RightBeadRGB, req.LeftAvatarRGB, req.RightAvatarRGB, req.BattleRGB} {
		if err := writeAll(buf); err != nil {
			b.killLocked()
			return InferResponse{}, err
		}
	}
	if err := b.stdinBuf.Flush(); err != nil {
		b.killLocked()
		return InferResponse{}, err
	}

	line, err := b.stdout.ReadBytes('\n')
	if err != nil {
		b.killLocked()
		return InferResponse{}, fmt.Errorf("读取 AI 推理结果失败: %w", err)
	}
	var resp InferResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return InferResponse{}, fmt.Errorf("解析 AI 推理结果失败: %w", err)
	}
	if resp.Provider != "" {
		b.info.Provider = resp.Provider
	}
	return resp, nil
}

func (b *localWorkerBackend) ensureStartedLocked() error {
	if b.cmd != nil {
		return nil
	}
	if b.startFails >= 3 {
		return fmt.Errorf("AI 子进程连续启动失败: %s", b.info.Error)
	}
	cmd := exec.Command(b.exe, neuralWorkerArgument)
	cmd.Env = append(os.Environ(),
		"NARUTO_MODELS_DIR="+b.paths.Root,
		"NARUTO_NEURAL_DEVICE_MODE="+b.deviceMode,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		b.startFails++
		return err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		b.startFails++
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		b.startFails++
		return fmt.Errorf("启动 AI 推理子进程失败: %w", err)
	}
	reader := bufio.NewReaderSize(stdoutPipe, 256*1024)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		b.startFails++
		return fmt.Errorf("AI 推理子进程握手失败: %w", err)
	}
	var ready workerReady
	if err := json.Unmarshal(line, &ready); err != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		b.startFails++
		return fmt.Errorf("AI 推理子进程握手响应异常: %w", err)
	}
	if !ready.Ready {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		b.startFails++
		return fmt.Errorf("AI 模型加载失败: %s", ready.Error)
	}
	b.cmd = cmd
	b.stdin = stdin
	b.stdinBuf = bufio.NewWriterSize(stdin, 256*1024)
	b.stdout = reader
	b.startFails = 0
	b.info.Provider = ready.Provider
	b.info.DeviceMode = ready.DeviceMode
	b.info.GPUName = ready.GPUName
	b.info.M0Provider = ready.M0Provider
	b.info.M1Provider = ready.M1Provider
	b.info.M3Provider = ready.M3Provider
	b.info.HasM0 = ready.HasM0
	b.info.HasM1 = ready.HasM1
	b.info.HasM3 = ready.HasM3
	b.info.HasM2 = ready.HasM2
	b.info.Error = ready.Error
	return nil
}

func (b *localWorkerBackend) killLocked() {
	b.stdinBuf = nil
	if b.stdin != nil {
		_ = b.stdin.Close()
		b.stdin = nil
	}
	if b.cmd != nil {
		if b.cmd.Process != nil {
			_ = b.cmd.Process.Kill()
		}
		_ = b.cmd.Wait()
		b.cmd = nil
	}
	b.stdout = nil
}

func (b *localWorkerBackend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.killLocked()
	return nil
}

type workerRuntime struct {
	m0         *SceneSession
	m1         *BeadSession
	m3         *AvatarSession
	m2         *BattleSession
	ready      workerReady
	closeFuncs []func()
}

func (w *workerRuntime) close() {
	if w.m2 != nil {
		_ = w.m2.Close()
	}
	if w.m3 != nil {
		_ = w.m3.Close()
	}
	if w.m1 != nil {
		_ = w.m1.Close()
	}
	if w.m0 != nil {
		_ = w.m0.Close()
	}
	for i := len(w.closeFuncs) - 1; i >= 0; i-- {
		if w.closeFuncs[i] != nil {
			w.closeFuncs[i]()
		}
	}
}

func preloadDirectMLRuntime(paths ModelPaths) (string, func(), error) {
	closeVC, err := ocr.PrepareVCRuntimeOnly()
	if err != nil {
		return "", nil, err
	}
	var handles []windows.Handle
	cleanup := func() {
		for i := len(handles) - 1; i >= 0; i-- {
			_ = windows.FreeLibrary(handles[i])
		}
		if closeVC != nil {
			closeVC()
		}
	}
	dllList := []string{paths.DirectMLDLL}
	if fileExists(paths.DirectMLSharedDLL) {
		dllList = append(dllList, paths.DirectMLSharedDLL)
	}
	dllList = append(dllList, paths.DirectMLORTDLL)
	for _, p := range dllList {
		abs, aerr := filepath.Abs(p)
		if aerr == nil {
			p = abs
		}
		h, lerr := windows.LoadLibraryEx(p, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
		if lerr != nil {
			cleanup()
			return "", nil, fmt.Errorf("load %s: %w", filepath.Base(p), lerr)
		}
		handles = append(handles, h)
	}
	ortAbs, _ := filepath.Abs(paths.DirectMLORTDLL)
	return ortAbs, cleanup, nil
}

func initWorkerRuntime(paths ModelPaths, mode string) (*workerRuntime, error) {
	mode = NormalizeDeviceMode(mode)
	wr := &workerRuntime{}
	var errs []string

	wantDML := (mode == DeviceGPU || mode == DeviceHybrid) && paths.HasDirectML()
	var ortDLL string
	var dmlLoaded bool
	if wantDML {
		dll, closeFn, err := preloadDirectMLRuntime(paths)
		if err != nil {
			errs = append(errs, "DirectML预加载失败(已回退CPU):"+err.Error())
		} else {
			ortDLL = dll
			dmlLoaded = true
			wr.closeFuncs = append(wr.closeFuncs, closeFn)
		}
	}
	if ortDLL == "" {
		dll, closeFn, err := ocr.PrepareRuntimeLibrary()
		if err != nil {
			wr.close()
			return nil, err
		}
		ortDLL = dll
		wr.closeFuncs = append(wr.closeFuncs, closeFn)
	}

	ort.SetSharedLibraryPath(ortDLL)
	if err := ort.InitializeEnvironment(); err != nil {
		wr.close()
		return nil, fmt.Errorf("初始化 ONNX Runtime 环境失败: %w", err)
	}
	wr.closeFuncs = append(wr.closeFuncs, func() { _ = ort.DestroyEnvironment() })

	cpuOpts, err := ort.NewSessionOptions()
	if err != nil {
		wr.close()
		return nil, err
	}
	wr.closeFuncs = append(wr.closeFuncs, func() { _ = cpuOpts.Destroy() })
	_ = cpuOpts.SetIntraOpNumThreads(2)
	_ = cpuOpts.SetInterOpNumThreads(1)

	var gpuOpts *ort.SessionOptions
	var gpuName string
	if dmlLoaded {
		deviceID, name, _, found := selectBestDirectMLAdapter()
		if found {
			gpuName = name
		} else {
			deviceID = 0
		}
		gOpts, gerr := ort.NewSessionOptions()
		if gerr == nil {
			_ = gOpts.SetExecutionMode(ort.ExecutionModeSequential)
			_ = gOpts.SetMemPattern(false)
			_ = gOpts.SetIntraOpNumThreads(1)
			_ = gOpts.SetInterOpNumThreads(1)
			if derr := gOpts.AppendExecutionProviderDirectML(deviceID); derr == nil {
				gpuOpts = gOpts
				wr.closeFuncs = append(wr.closeFuncs, func() { _ = gOpts.Destroy() })
			} else {
				_ = gOpts.Destroy()
				errs = append(errs, "DirectML不可用(已回退CPU):"+derr.Error())
			}
		}
	} else if mode == DeviceGPU || mode == DeviceHybrid {
		if !paths.HasDirectML() {
			errs = append(errs, "未找到 models/directml 运行库，已自动使用 CPU 推理")
		}
	}

	m0WantGPU := gpuOpts != nil && mode == DeviceGPU && fileExists(paths.M0SceneFP32)
	m1WantGPU := gpuOpts != nil && (mode == DeviceGPU || mode == DeviceHybrid) && fileExists(paths.M1BeadsFP32)
	m3WantGPU := gpuOpts != nil && mode == DeviceGPU && fileExists(paths.M3AvatarFP32)

	var m0Prov, m1Prov, m3Prov string

	if paths.HasM0() {
		if m0WantGPU {
			if s, e := NewSceneSession(paths.SelectM0(true), gpuOpts); e == nil {
				wr.m0, m0Prov = s, "directml"
			} else {
				errs = append(errs, "M0-GPU回退CPU:"+e.Error())
			}
		}
		if wr.m0 == nil {
			if s, e := NewSceneSession(paths.SelectM0(false), cpuOpts); e != nil {
				errs = append(errs, "M0:"+e.Error())
			} else {
				wr.m0, m0Prov = s, "cpu"
			}
		}
	}
	if paths.HasM1() {
		if m1WantGPU {
			if s, e := NewBeadSession(paths.SelectM1(true), gpuOpts); e == nil {
				wr.m1, m1Prov = s, "directml"
			} else {
				errs = append(errs, "M1-GPU回退CPU:"+e.Error())
			}
		}
		if wr.m1 == nil {
			if s, e := NewBeadSession(paths.SelectM1(false), cpuOpts); e != nil {
				errs = append(errs, "M1:"+e.Error())
			} else {
				wr.m1, m1Prov = s, "cpu"
			}
		}
	}
	if paths.HasM3() {
		if m3WantGPU {
			if s, e := NewAvatarSession(paths.SelectM3(true), paths.M3GalMeta, paths.M3GalBin, gpuOpts); e == nil {
				wr.m3, m3Prov = s, "directml"
			} else {
				errs = append(errs, "M3-GPU回退CPU:"+e.Error())
			}
		}
		if wr.m3 == nil {
			if s, e := NewAvatarSession(paths.SelectM3(false), paths.M3GalMeta, paths.M3GalBin, cpuOpts); e != nil {
				errs = append(errs, "M3:"+e.Error())
			} else {
				wr.m3, m3Prov = s, "cpu"
			}
		}
	}
	if paths.HasM2() {
		m2Opts := cpuOpts
		if gpuOpts != nil {
			m2Opts = gpuOpts
		}
		if s, e := NewBattleSession(paths.M2Battle, m2Opts); e != nil {
			errs = append(errs, "M2:"+e.Error())
		} else {
			wr.m2 = s
		}
	}

	if wr.m0 == nil && wr.m1 == nil && wr.m3 == nil && wr.m2 == nil {
		wr.close()
		msg := "没有成功加载任何 AI 模型"
		if len(errs) > 0 {
			msg += ": " + fmt.Sprint(errs)
		}
		return nil, errors.New(msg)
	}

	gpuCount, cpuCount := 0, 0
	for _, p := range []string{m0Prov, m1Prov, m3Prov} {
		if p == "directml" {
			gpuCount++
		} else if p == "cpu" {
			cpuCount++
		}
	}
	overallProvider := "cpu"
	if gpuCount > 0 && cpuCount == 0 {
		overallProvider = "directml"
	} else if gpuCount > 0 && cpuCount > 0 {
		overallProvider = "hybrid"
	}

	wr.ready = workerReady{
		Ready:      true,
		Provider:   overallProvider,
		DeviceMode: mode,
		GPUName:    gpuName,
		M0Provider: m0Prov,
		M1Provider: m1Prov,
		M3Provider: m3Prov,
		HasM0:      wr.m0 != nil,
		HasM1:      wr.m1 != nil,
		HasM3:      wr.m3 != nil,
		HasM2:      wr.m2 != nil,
	}
	if len(errs) > 0 {
		wr.ready.Error = fmt.Sprint(errs)
	}
	return wr, nil
}

func runNeuralWorker() error {
	_ = win.RestrictDLLSearchPath()
	mode := os.Getenv("NARUTO_NEURAL_DEVICE_MODE")
	if mode == "" {
		mode = os.Getenv("NARUTO_NEURAL_EXECUTION_PROVIDER")
	}
	exe, _ := os.Executable()
	paths := FindModelsDir(exe)
	wr, err := initWorkerRuntime(paths, mode)
	if err != nil {
		return err
	}
	defer wr.close()

	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(wr.ready); err != nil {
		return err
	}

	in := bufio.NewReaderSize(os.Stdin, 1024*1024)
	var lenBuf [4]byte
	// Pre-allocated scratch buffers eliminate per-frame heap churn in the worker loop.
	var hdrBuf, scBuf, lbBuf, rbBuf, laBuf, raBuf, btBuf []byte
	const (
		scenePlane = SceneInputWidth * SceneInputHeight * 3
		beadBytes  = BeadInputWidth * BeadInputHeight * 3
		avatarSize = 64 * 64 * 3
	)
	scF32 := make([]float32, scenePlane)
	beadBatchF32 := make([]float32, 2*beadBytes)
	avatarBatchF32 := make([]float32, 2*avatarSize)
	var btF32 []float32

	readInto := func(buf *[]byte, n int) ([]byte, error) {
		if n <= 0 {
			return nil, nil
		}
		if n > 2*1024*1024 {
			return nil, fmt.Errorf("payload too large: %d", n)
		}
		if cap(*buf) < n {
			*buf = make([]byte, n)
		} else {
			*buf = (*buf)[:n]
		}
		_, rerr := io.ReadFull(in, *buf)
		return *buf, rerr
	}

	for {
		if _, err := io.ReadFull(in, lenBuf[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		hdrLen := binary.LittleEndian.Uint32(lenBuf[:])
		if hdrLen == 0 || hdrLen > 64*1024 {
			return fmt.Errorf("invalid header length: %d", hdrLen)
		}
		hdrBytes, err := readInto(&hdrBuf, int(hdrLen))
		if err != nil {
			return err
		}
		var hdr workerReqHeader
		if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
			return err
		}
		sc, err := readInto(&scBuf, hdr.SceneLen)
		if err != nil {
			return err
		}
		lb, err := readInto(&lbBuf, hdr.LeftBeadLen)
		if err != nil {
			return err
		}
		rb, err := readInto(&rbBuf, hdr.RightBeadLen)
		if err != nil {
			return err
		}
		la, err := readInto(&laBuf, hdr.LeftAvatarLen)
		if err != nil {
			return err
		}
		ra, err := readInto(&raBuf, hdr.RightAvatarLen)
		if err != nil {
			return err
		}
		bt, err := readInto(&btBuf, hdr.BattleLen)
		if err != nil {
			return err
		}

		resp := InferResponse{Provider: wr.ready.Provider}
		modalGated := false
		if wr.m0 != nil && len(sc) == scenePlane {
			t0 := time.Now()
			RGBUint8ToNCHWFloat32Into(scF32, sc, SceneInputWidth, SceneInputHeight)
			if pred, ierr := wr.m0.InferTensor(scF32); ierr == nil {
				resp.HasScene = true
				resp.Scene = pred
				if pred.FightProb < defaultM0MinFightProb {
					modalGated = true
				}
			} else {
				resp.Error = ierr.Error()
			}
			resp.M0LatencyMS = float64(time.Since(t0).Microseconds()) / 1000.0
		}
		if !modalGated && wr.m1 != nil && (len(lb) == beadBytes || len(rb) == beadBytes) {
			t0 := time.Now()
			if len(lb) == beadBytes && len(rb) == beadBytes {
				RGBUint8ToNCHWFloat32Into(beadBatchF32[:beadBytes], lb, BeadInputWidth, BeadInputHeight)
				RGBUint8ToNCHWFloat32Into(beadBatchF32[beadBytes:], rb, BeadInputWidth, BeadInputHeight)
				if lp, rp, ierr := wr.m1.InferBatch2(beadBatchF32, defaultM1MinProb); ierr == nil {
					resp.HasLeftBead, resp.LeftBead = true, lp
					resp.HasRightBead, resp.RightBead = true, rp
				} else if resp.Error == "" {
					resp.Error = ierr.Error()
				}
			} else {
				if len(lb) == beadBytes {
					RGBUint8ToNCHWFloat32Into(beadBatchF32[:beadBytes], lb, BeadInputWidth, BeadInputHeight)
					if pred, ierr := wr.m1.InferTensor(beadBatchF32[:beadBytes], defaultM1MinProb); ierr == nil {
						resp.HasLeftBead = true
						resp.LeftBead = pred
					} else if resp.Error == "" {
						resp.Error = ierr.Error()
					}
				}
				if len(rb) == beadBytes {
					RGBUint8ToNCHWFloat32Into(beadBatchF32[:beadBytes], rb, BeadInputWidth, BeadInputHeight)
					if pred, ierr := wr.m1.InferTensor(beadBatchF32[:beadBytes], defaultM1MinProb); ierr == nil {
						resp.HasRightBead = true
						resp.RightBead = pred
					} else if resp.Error == "" {
						resp.Error = ierr.Error()
					}
				}
			}
			resp.M1LatencyMS = float64(time.Since(t0).Microseconds()) / 1000.0
		}
		if !modalGated && wr.m3 != nil && (len(la) == avatarSize || len(ra) == avatarSize) {
			t0 := time.Now()
			if len(la) == avatarSize && len(ra) == avatarSize {
				RGBUint8ToNCHWFloat32Into(avatarBatchF32[:avatarSize], la, 64, 64)
				RGBUint8ToNCHWFloat32Into(avatarBatchF32[avatarSize:], ra, 64, 64)
				if lm, rm, ierr := wr.m3.MatchBatch2(avatarBatchF32, defaultM3MinScore, defaultM3MinMargin); ierr == nil {
					resp.HasLeftAvatar, resp.LeftAvatar = true, lm
					resp.HasRightAvatar, resp.RightAvatar = true, rm
				} else if resp.Error == "" {
					resp.Error = ierr.Error()
				}
			} else {
				if len(la) == avatarSize {
					RGBUint8ToNCHWFloat32Into(avatarBatchF32[:avatarSize], la, 64, 64)
					if match, ierr := wr.m3.MatchTensor(avatarBatchF32[:avatarSize], defaultM3MinScore, defaultM3MinMargin); ierr == nil {
						resp.HasLeftAvatar = true
						resp.LeftAvatar = match
					} else if resp.Error == "" {
						resp.Error = ierr.Error()
					}
				}
				if len(ra) == avatarSize {
					RGBUint8ToNCHWFloat32Into(avatarBatchF32[:avatarSize], ra, 64, 64)
					if match, ierr := wr.m3.MatchTensor(avatarBatchF32[:avatarSize], defaultM3MinScore, defaultM3MinMargin); ierr == nil {
						resp.HasRightAvatar = true
						resp.RightAvatar = match
					} else if resp.Error == "" {
						resp.Error = ierr.Error()
					}
				}
			}
			resp.M3LatencyMS = float64(time.Since(t0).Microseconds()) / 1000.0
		}
		if !modalGated && wr.m2 != nil && len(bt) == 416*416*3 {
			t0 := time.Now()
			btF32 = RGBUint8ToNCHWFloat32Into(btF32, bt, 416, 416)
			if hits, ierr := wr.m2.DetectTensor(btF32, defaultM2EvtScoreThresh); ierr == nil {
				resp.HasBattle = true
				resp.BattleHits = hits
			} else if resp.Error == "" {
				resp.Error = ierr.Error()
			}
			resp.M2LatencyMS = float64(time.Since(t0).Microseconds()) / 1000.0
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
}

func runNeuralBench(mode string, iters int) error {
	_ = win.RestrictDLLSearchPath()
	exe, _ := os.Executable()
	paths := FindModelsDir(exe)
	wr, err := initWorkerRuntime(paths, mode)
	if err != nil {
		return err
	}
	defer wr.close()

	scIn := make([]float32, 3*SceneInputHeight*SceneInputWidth)
	for i := range scIn {
		scIn[i] = 0.25
	}
	b2In := make([]float32, 2*3*BeadInputHeight*BeadInputWidth)
	a2In := make([]float32, 2*3*64*64)
	for i := range b2In {
		b2In[i] = 0.5
	}
	for i := range a2In {
		a2In[i] = 0.3
	}
	// Warmup
	for i := 0; i < 5; i++ {
		if wr.m0 != nil {
			_, _ = wr.m0.InferTensor(scIn)
		}
		if wr.m1 != nil {
			_, _, _ = wr.m1.InferBatch2(b2In, defaultM1MinProb)
		}
		if wr.m3 != nil {
			_, _, _ = wr.m3.MatchBatch2(a2In, defaultM3MinScore, defaultM3MinMargin)
		}
	}
	var m0MS, m1B2MS, m3B2MS float64
	if wr.m0 != nil {
		t0 := time.Now()
		for i := 0; i < iters; i++ {
			_, _ = wr.m0.InferTensor(scIn)
		}
		m0MS = float64(time.Since(t0).Microseconds()) / 1000.0 / float64(iters)
	}
	if wr.m1 != nil {
		t0 := time.Now()
		for i := 0; i < iters; i++ {
			_, _, _ = wr.m1.InferBatch2(b2In, defaultM1MinProb)
		}
		m1B2MS = float64(time.Since(t0).Microseconds()) / 1000.0 / float64(iters)
	}
	if wr.m3 != nil {
		t0 := time.Now()
		for i := 0; i < iters; i++ {
			_, _, _ = wr.m3.MatchBatch2(a2In, defaultM3MinScore, defaultM3MinMargin)
		}
		m3B2MS = float64(time.Since(t0).Microseconds()) / 1000.0 / float64(iters)
	}
	out := map[string]any{
		"ready":        wr.ready,
		"iters":        iters,
		"m0_avg_ms":    m0MS,
		"m1_b2_avg_ms": m1B2MS,
		"m3_b2_avg_ms": m3B2MS,
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}
