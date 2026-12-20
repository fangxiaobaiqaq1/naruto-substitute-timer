//go:build windows

package voice

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	winmm                    = syscall.NewLazyDLL("winmm.dll")
	kernel32Audio            = syscall.NewLazyDLL("kernel32.dll")
	procWaveInGetNumDevs     = winmm.NewProc("waveInGetNumDevs")
	procWaveInGetDevCapsW    = winmm.NewProc("waveInGetDevCapsW")
	procWaveInOpen           = winmm.NewProc("waveInOpen")
	procWaveInPrepareHeader  = winmm.NewProc("waveInPrepareHeader")
	procWaveInUnprepareHdr   = winmm.NewProc("waveInUnprepareHeader")
	procWaveInAddBuffer      = winmm.NewProc("waveInAddBuffer")
	procWaveInStart          = winmm.NewProc("waveInStart")
	procWaveInStop           = winmm.NewProc("waveInStop")
	procWaveInReset          = winmm.NewProc("waveInReset")
	procWaveInClose          = winmm.NewProc("waveInClose")
	procWaveOutOpen          = winmm.NewProc("waveOutOpen")
	procWaveOutPrepareHeader = winmm.NewProc("waveOutPrepareHeader")
	procWaveOutWrite         = winmm.NewProc("waveOutWrite")
	procWaveOutUnprepareHdr  = winmm.NewProc("waveOutUnprepareHeader")
	procWaveOutReset         = winmm.NewProc("waveOutReset")
	procWaveOutClose         = winmm.NewProc("waveOutClose")
	procCreateEventW         = kernel32Audio.NewProc("CreateEventW")
	procSetEvent             = kernel32Audio.NewProc("SetEvent")
	procWaitForSingleObject  = kernel32Audio.NewProc("WaitForSingleObject")
	procCloseHandle          = kernel32Audio.NewProc("CloseHandle")
)

const (
	waveMapper     = ^uintptr(0) // (UINT)-1 = WAVE_MAPPER
	waveFormatPCM  = 1
	callbackEvent  = 0x00050000
	whdrDone       = 0x00000001
	captureRate    = 16000
	captureSamples = 1600 // 100 ms per chunk at 16 kHz mono
	captureBufCnt  = 4
)

type waveInCapsW struct {
	Mid           uint16
	Pid           uint16
	DriverVersion uint32
	Pname         [32]uint16
	Formats       uint32
	Channels      uint16
	Reserved1     uint16
}

type waveFormatEx struct {
	FormatTag      uint16
	Channels       uint16
	SamplesPerSec  uint32
	AvgBytesPerSec uint32
	BlockAlign     uint16
	BitsPerSample  uint16
	Size           uint16
}

type waveHdr struct {
	Data          uintptr
	BufferLength  uint32
	BytesRecorded uint32
	User          uintptr
	Flags         uint32
	Loops         uint32
	Next          uintptr
	Reserved      uintptr
}

// ListMicrophones enumerates all active Windows audio capture devices via winmm.
func ListMicrophones() []MicDevice {
	out := []MicDevice{{ID: "", Name: DefaultMicLabel, IsDefault: true}}
	n, _, _ := procWaveInGetNumDevs.Call()
	for i := uintptr(0); i < n; i++ {
		var caps waveInCapsW
		r, _, _ := procWaveInGetDevCapsW.Call(i, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r != 0 {
			continue
		}
		name := strings.TrimSpace(syscall.UTF16ToString(caps.Pname[:]))
		if name == "" {
			name = fmt.Sprintf("麦克风 #%d", i+1)
		}
		out = append(out, MicDevice{
			ID:   name,
			Name: name,
		})
	}
	return out
}

func resolveWaveInDeviceID(preferred string) (uintptr, string) {
	pref := strings.TrimSpace(preferred)
	if pref == "" || pref == DefaultMicLabel {
		return waveMapper, DefaultMicLabel
	}
	n, _, _ := procWaveInGetNumDevs.Call()
	for i := uintptr(0); i < n; i++ {
		var caps waveInCapsW
		r, _, _ := procWaveInGetDevCapsW.Call(i, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r != 0 {
			continue
		}
		name := strings.TrimSpace(syscall.UTF16ToString(caps.Pname[:]))
		if strings.EqualFold(name, pref) {
			return i, name
		}
	}
	// Fallback substring match if Windows appended/changed a suffix.
	for i := uintptr(0); i < n; i++ {
		var caps waveInCapsW
		r, _, _ := procWaveInGetDevCapsW.Call(i, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r != 0 {
			continue
		}
		name := strings.TrimSpace(syscall.UTF16ToString(caps.Pname[:]))
		if strings.Contains(strings.ToLower(name), strings.ToLower(pref)) {
			return i, name
		}
	}
	return waveMapper, DefaultMicLabel
}

// AudioCapture streams 16 kHz mono float32 PCM chunks from a specific Windows microphone.
type AudioCapture struct {
	deviceName  string
	hWaveIn     uintptr
	hEvent      uintptr
	bufs        [captureBufCnt][]int16
	hdrs        [captureBufCnt]waveHdr
	micGainBits uint64 // float64 bits for user mic gain [0.5, 6.0]

	stopCh    chan struct{}
	doneCh    chan struct{}
	closeOnce sync.Once
}

func clampMicGain(g float64) float64 {
	if math.IsNaN(g) || math.IsInf(g, 0) || g <= 0 {
		return 1.0
	}
	if g < 0.5 {
		return 0.5
	}
	if g > 6.0 {
		return 6.0
	}
	return g
}

func (ac *AudioCapture) SetGain(g float64) {
	if ac == nil {
		return
	}
	atomic.StoreUint64(&ac.micGainBits, math.Float64bits(clampMicGain(g)))
}

func (ac *AudioCapture) getGain() float64 {
	if ac == nil {
		return 1.0
	}
	return clampMicGain(math.Float64frombits(atomic.LoadUint64(&ac.micGainBits)))
}

func startAudioCapture(preferredMic string, initialGain float64, onChunk func(samples []float32, level float32)) (*AudioCapture, error) {
	devID, resolvedName := resolveWaveInDeviceID(preferredMic)

	hEvent, _, err := procCreateEventW.Call(0, 0, 0, 0)
	if hEvent == 0 {
		return nil, fmt.Errorf("创建音频事件失败：%v", err)
	}

	wfx := waveFormatEx{
		FormatTag:      waveFormatPCM,
		Channels:       1,
		SamplesPerSec:  captureRate,
		AvgBytesPerSec: captureRate * 2,
		BlockAlign:     2,
		BitsPerSample:  16,
		Size:           0,
	}

	var hWaveIn uintptr
	mmr, _, _ := procWaveInOpen.Call(
		uintptr(unsafe.Pointer(&hWaveIn)),
		devID,
		uintptr(unsafe.Pointer(&wfx)),
		hEvent,
		0,
		callbackEvent,
	)
	if mmr != 0 {
		procCloseHandle.Call(hEvent)
		return nil, fmt.Errorf("无法打开麦克风「%s」（错误码 %d），请检查麦克风连接或系统隐私权限", resolvedName, mmr)
	}

	ac := &AudioCapture{
		deviceName:  resolvedName,
		hWaveIn:     hWaveIn,
		hEvent:      hEvent,
		micGainBits: math.Float64bits(clampMicGain(initialGain)),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}

	hdrSize := unsafe.Sizeof(waveHdr{})
	for i := 0; i < captureBufCnt; i++ {
		ac.bufs[i] = make([]int16, captureSamples)
		ac.hdrs[i] = waveHdr{
			Data:         uintptr(unsafe.Pointer(&ac.bufs[i][0])),
			BufferLength: uint32(captureSamples * 2),
		}
		if r, _, _ := procWaveInPrepareHeader.Call(hWaveIn, uintptr(unsafe.Pointer(&ac.hdrs[i])), hdrSize); r != 0 {
			ac.cleanupHardware()
			return nil, errors.New("麦克风缓冲区初始化失败")
		}
		if r, _, _ := procWaveInAddBuffer.Call(hWaveIn, uintptr(unsafe.Pointer(&ac.hdrs[i])), hdrSize); r != 0 {
			ac.cleanupHardware()
			return nil, errors.New("麦克风缓冲区投递失败")
		}
	}

	if r, _, _ := procWaveInStart.Call(hWaveIn); r != 0 {
		ac.cleanupHardware()
		return nil, fmt.Errorf("启动麦克风录音失败（错误码 %d）", r)
	}

	go ac.loop(onChunk)
	return ac, nil
}

func (ac *AudioCapture) DeviceName() string { return ac.deviceName }

func (ac *AudioCapture) loop(onChunk func(samples []float32, level float32)) {
	defer close(ac.doneCh)
	defer ac.cleanupHardware()

	hdrSize := unsafe.Sizeof(waveHdr{})
	floats := make([]float32, captureSamples)
	nextIdx := 0
	agcGain := 1.0

	for {
		select {
		case <-ac.stopCh:
			return
		default:
		}
		procWaitForSingleObject.Call(ac.hEvent, 150)
		select {
		case <-ac.stopCh:
			return
		default:
		}
		// Drain completed buffers strictly in FIFO ring order so speech chunks are never scrambled.
		for drained := 0; drained < captureBufCnt; drained++ {
			hdr := &ac.hdrs[nextIdx]
			if hdr.Flags&whdrDone == 0 {
				break
			}
			n := int(hdr.BytesRecorded / 2)
			if n > captureSamples {
				n = captureSamples
			}
			if n > 0 && onChunk != nil {
				userGain := ac.getGain()
				var sumSq float64
				src := ac.bufs[nextIdx]
				for j := 0; j < n; j++ {
					v := float32(float64(src[j]) / 32768.0 * userGain)
					if v > 0.96 || v < -0.96 {
						v = float32(math.Tanh(float64(v)))
					}
					floats[j] = v
					sumSq += float64(v) * float64(v)
				}
				rms := math.Sqrt(sumSq / float64(n))

				// Smooth Adaptive Gain Control (AGC): gently supplements quiet mics without
				// fighting explicit user gain boost.
				maxAGC := 4.5 / math.Max(1.0, userGain*0.75)
				if maxAGC < 1.0 {
					maxAGC = 1.0
				}
				if rms > 0.0025 {
					desired := 0.12 / rms
					if desired < 1.0 {
						desired = 1.0
					}
					if desired > maxAGC {
						desired = maxAGC
					}
					if desired > agcGain {
						agcGain = agcGain*0.7 + desired*0.3
					} else {
						agcGain = agcGain*0.4 + desired*0.6
					}
				} else {
					agcGain = agcGain*0.92 + 1.0*0.08
				}
				if agcGain > 1.05 {
					g := float32(agcGain)
					for j := 0; j < n; j++ {
						s := floats[j] * g
						if s > 0.95 || s < -0.95 {
							s = float32(math.Tanh(float64(s)))
						}
						floats[j] = s
					}
				}

				// Boost RMS gently for visual level bar responsiveness.
				level := float32(math.Min(1.0, rms*agcGain*3.5))
				onChunk(floats[:n], level)
			}
			hdr.BytesRecorded = 0
			hdr.Flags &^= whdrDone
			procWaveInAddBuffer.Call(ac.hWaveIn, uintptr(unsafe.Pointer(hdr)), hdrSize)
			nextIdx = (nextIdx + 1) % captureBufCnt
		}
	}
}

func (ac *AudioCapture) cleanupHardware() {
	if ac.hWaveIn != 0 {
		procWaveInStop.Call(ac.hWaveIn)
		procWaveInReset.Call(ac.hWaveIn)
		hdrSize := unsafe.Sizeof(waveHdr{})
		for i := 0; i < captureBufCnt; i++ {
			if ac.hdrs[i].Data != 0 {
				procWaveInUnprepareHdr.Call(ac.hWaveIn, uintptr(unsafe.Pointer(&ac.hdrs[i])), hdrSize)
			}
		}
		procWaveInClose.Call(ac.hWaveIn)
		ac.hWaveIn = 0
	}
	if ac.hEvent != 0 {
		procCloseHandle.Call(ac.hEvent)
		ac.hEvent = 0
	}
}

func (ac *AudioCapture) Close() {
	if ac == nil {
		return
	}
	ac.closeOnce.Do(func() {
		close(ac.stopCh)
		if ac.hEvent != 0 {
			procSetEvent.Call(ac.hEvent)
		}
		<-ac.doneCh
	})
}

var playAudioMu sync.Mutex

// PlayPCM16k plays a 16 kHz mono float32 audio clip through Windows default output via winmm.dll.
// Used for both 3-second microphone audition and stored voiceprint playback!
func PlayPCM16k(samples []float32) error {
	if len(samples) < 320 {
		return errors.New("音频片段过短，无法试听")
	}
	playAudioMu.Lock()
	defer playAudioMu.Unlock()

	pcm := make([]int16, len(samples))
	for i, v := range samples {
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		pcm[i] = int16(math.Round(float64(v) * 32767.0))
	}

	hEvent, _, err := procCreateEventW.Call(0, 0, 0, 0)
	if hEvent == 0 {
		return fmt.Errorf("创建播放事件失败：%v", err)
	}
	defer procCloseHandle.Call(hEvent)

	wfx := waveFormatEx{
		FormatTag:      waveFormatPCM,
		Channels:       1,
		SamplesPerSec:  captureRate,
		AvgBytesPerSec: captureRate * 2,
		BlockAlign:     2,
		BitsPerSample:  16,
		Size:           0,
	}
	var hWaveOut uintptr
	mmr, _, _ := procWaveOutOpen.Call(
		uintptr(unsafe.Pointer(&hWaveOut)),
		waveMapper,
		uintptr(unsafe.Pointer(&wfx)),
		hEvent,
		0,
		callbackEvent,
	)
	if mmr != 0 {
		return fmt.Errorf("无法打开默认扬声器/耳机（错误码 %d）", mmr)
	}
	defer func() {
		procWaveOutReset.Call(hWaveOut)
		procWaveOutClose.Call(hWaveOut)
	}()

	hdr := waveHdr{
		Data:         uintptr(unsafe.Pointer(&pcm[0])),
		BufferLength: uint32(len(pcm) * 2),
	}
	hdrSize := unsafe.Sizeof(waveHdr{})
	if r, _, _ := procWaveOutPrepareHeader.Call(hWaveOut, uintptr(unsafe.Pointer(&hdr)), hdrSize); r != 0 {
		return fmt.Errorf("准备播放缓冲区失败（错误码 %d）", r)
	}
	defer procWaveOutUnprepareHdr.Call(hWaveOut, uintptr(unsafe.Pointer(&hdr)), hdrSize)

	if r, _, _ := procWaveOutWrite.Call(hWaveOut, uintptr(unsafe.Pointer(&hdr)), hdrSize); r != 0 {
		return fmt.Errorf("播放音频失败（错误码 %d）", r)
	}
	maxWaitMS := uint32(len(samples)*1000/captureRate + 1500)
	deadline := time.Now().Add(time.Duration(maxWaitMS) * time.Millisecond)
	for hdr.Flags&whdrDone == 0 && time.Now().Before(deadline) {
		procWaitForSingleObject.Call(hEvent, 120)
	}
	return nil
}

// RecordAuditionClip captures dur of 16 kHz mono audio from preferredMic using the specified
// user gain (with soft-knee limiter, WITHOUT extra AGC so the user hears their true mic gain!).
func RecordAuditionClip(preferredMic string, gain float64, dur time.Duration, onLevel func(float32)) ([]float32, error) {
	if dur <= 0 {
		dur = 3 * time.Second
	}
	if dur > 8*time.Second {
		dur = 8 * time.Second
	}
	devID, resolvedName := resolveWaveInDeviceID(preferredMic)
	hEvent, _, err := procCreateEventW.Call(0, 0, 0, 0)
	if hEvent == 0 {
		return nil, fmt.Errorf("创建录音事件失败：%v", err)
	}
	defer procCloseHandle.Call(hEvent)

	wfx := waveFormatEx{
		FormatTag:      waveFormatPCM,
		Channels:       1,
		SamplesPerSec:  captureRate,
		AvgBytesPerSec: captureRate * 2,
		BlockAlign:     2,
		BitsPerSample:  16,
		Size:           0,
	}
	var hWaveIn uintptr
	if mmr, _, _ := procWaveInOpen.Call(
		uintptr(unsafe.Pointer(&hWaveIn)),
		devID,
		uintptr(unsafe.Pointer(&wfx)),
		hEvent,
		0,
		callbackEvent,
	); mmr != 0 {
		return nil, fmt.Errorf("无法打开麦克风「%s」（错误码 %d）", resolvedName, mmr)
	}
	defer func() {
		procWaveInStop.Call(hWaveIn)
		procWaveInReset.Call(hWaveIn)
		procWaveInClose.Call(hWaveIn)
	}()

	var bufs [captureBufCnt][]int16
	var hdrs [captureBufCnt]waveHdr
	hdrSize := unsafe.Sizeof(waveHdr{})
	for i := 0; i < captureBufCnt; i++ {
		bufs[i] = make([]int16, captureSamples)
		hdrs[i] = waveHdr{
			Data:         uintptr(unsafe.Pointer(&bufs[i][0])),
			BufferLength: uint32(captureSamples * 2),
		}
		if r, _, _ := procWaveInPrepareHeader.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), hdrSize); r != 0 {
			return nil, errors.New("试听录音缓冲区初始化失败")
		}
		defer procWaveInUnprepareHdr.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), hdrSize)
		if r, _, _ := procWaveInAddBuffer.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), hdrSize); r != 0 {
			return nil, errors.New("试听录音缓冲区投递失败")
		}
	}
	if r, _, _ := procWaveInStart.Call(hWaveIn); r != 0 {
		return nil, fmt.Errorf("启动试听录音失败（错误码 %d）", r)
	}

	g := clampMicGain(gain)
	targetSamples := int(dur.Seconds() * captureRate)
	out := make([]float32, 0, targetSamples+captureSamples)
	nextIdx := 0
	deadline := time.Now().Add(dur + 800*time.Millisecond)
	for len(out) < targetSamples && time.Now().Before(deadline) {
		procWaitForSingleObject.Call(hEvent, 150)
		for drained := 0; drained < captureBufCnt && len(out) < targetSamples; drained++ {
			hdr := &hdrs[nextIdx]
			if hdr.Flags&whdrDone == 0 {
				break
			}
			n := int(hdr.BytesRecorded / 2)
			if n > captureSamples {
				n = captureSamples
			}
			if n > 0 {
				var sumSq float64
				src := bufs[nextIdx]
				for j := 0; j < n; j++ {
					v := float32(float64(src[j]) / 32768.0 * g)
					if v > 0.96 || v < -0.96 {
						v = float32(math.Tanh(float64(v)))
					}
					out = append(out, v)
					sumSq += float64(v) * float64(v)
				}
				if onLevel != nil {
					rms := math.Sqrt(sumSq / float64(n))
					onLevel(float32(math.Min(1.0, rms*3.5)))
				}
			}
			hdr.BytesRecorded = 0
			hdr.Flags &^= whdrDone
			procWaveInAddBuffer.Call(hWaveIn, uintptr(unsafe.Pointer(hdr)), hdrSize)
			nextIdx = (nextIdx + 1) % captureBufCnt
		}
	}
	if onLevel != nil {
		onLevel(0)
	}
	return out, nil
}
