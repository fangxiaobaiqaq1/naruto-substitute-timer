//go:build windows

package voice

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestSenseVoiceAndVADStructABI(t *testing.T) {
	if got := unsafe.Sizeof(sherpaOfflineSenseVoiceModelConfig{}); got != 24 {
		t.Fatalf("SenseVoiceModelConfig size = %d, want 24", got)
	}
	if got := unsafe.Sizeof(sherpaOfflineModelConfig{}); got != 408 {
		t.Fatalf("OfflineModelConfig size = %d, want 408", got)
	}
	if got := unsafe.Offsetof(sherpaOfflineModelConfig{}.Tokens); got != 96 {
		t.Fatalf("OfflineModelConfig.Tokens offset = %d, want 96", got)
	}
	if got := unsafe.Offsetof(sherpaOfflineModelConfig{}.SenseVoice); got != 152 {
		t.Fatalf("OfflineModelConfig.SenseVoice offset = %d, want 152", got)
	}
	if got := unsafe.Sizeof(sherpaOfflineRecognizerConfig{}); got != 512 {
		t.Fatalf("OfflineRecognizerConfig size = %d, want 512", got)
	}
	if got := unsafe.Offsetof(sherpaOfflineRecognizerConfig{}.DecodingMethod); got != 432 {
		t.Fatalf("OfflineRecognizerConfig.DecodingMethod offset = %d, want 432", got)
	}
	if got := unsafe.Offsetof(sherpaOfflineRecognizerConfig{}.Hr); got != 488 {
		t.Fatalf("OfflineRecognizerConfig.Hr offset = %d, want 488", got)
	}
	if got := unsafe.Sizeof(sherpaSileroVadModelConfig{}); got != 32 {
		t.Fatalf("SileroVadModelConfig size = %d, want 32", got)
	}
	if got := unsafe.Sizeof(sherpaVadModelConfig{}); got != 88 {
		t.Fatalf("VadModelConfig size = %d, want 88", got)
	}
	if got := unsafe.Offsetof(sherpaVadModelConfig{}.TenVad); got != 56 {
		t.Fatalf("VadModelConfig.TenVad offset = %d, want 56", got)
	}
	if got := unsafe.Sizeof(sherpaSpeechSegment{}); got != 24 {
		t.Fatalf("SpeechSegment size = %d, want 24", got)
	}
	if got := unsafe.Sizeof(sherpaOfflineSpeechDenoiserGtcrnModelConfig{}); got != 8 {
		t.Fatalf("GtcrnModelConfig size = %d, want 8", got)
	}
	if got := unsafe.Sizeof(sherpaOfflineSpeechDenoiserModelConfig{}); got != 32 {
		t.Fatalf("DenoiserModelConfig size = %d, want 32", got)
	}
	if got := unsafe.Sizeof(sherpaOfflineSpeechDenoiserConfig{}); got != 32 {
		t.Fatalf("DenoiserConfig size = %d, want 32", got)
	}
	if got := unsafe.Sizeof(sherpaDenoisedAudio{}); got != 16 {
		t.Fatalf("DenoisedAudio size = %d, want 16", got)
	}
}

// TestLiveGTCRNAndWordVoiceprintV2 benchmarks the embedded 0.51 MB GTCRN neural denoiser +
// v2 multi-sample word-voiceprint (42 dB dynamic-range clamped CMVN MFCC+Delta Cosine-DTW) +
// SenseVoiceSmall under moderate (SNR ~12dB) and heavy (SNR ~6dB) background noise.
func TestLiveGTCRNAndWordVoiceprintV2(t *testing.T) {
	if os.Getenv("NARUTO_VOICE_LIVE_TEST") != "1" {
		t.Skip("set NARUTO_VOICE_LIVE_TEST=1 on Windows to run live GTCRN benchmark")
	}
	denoiser, err := newGTCRNDenoiser("")
	if err != nil {
		t.Fatalf("newGTCRNDenoiser: %v", err)
	}
	defer denoiser.Close()

	svDir, hasSV := FindSenseVoiceDir("")
	var sv *senseVoiceASR
	if hasSV {
		sv, err = newSenseVoiceASR("", svDir, "zh")
		if err != nil {
			t.Fatalf("newSenseVoiceASR: %v", err)
		}
		defer sv.Close()
	}

	tmpDir := t.TempDir()
	genWav := func(name, phrase string, rate int) []float32 {
		wavPath := filepath.Join(tmpDir, name+".wav")
		ps := fmt.Sprintf(`Add-Type -AssemblyName System.Speech
$s = New-Object System.Speech.Synthesis.SpeechSynthesizer
$v = $s.GetInstalledVoices() | Where-Object { $_.VoiceInfo.Culture.Name -like 'zh-*' } | Select-Object -First 1
if ($v) { $s.SelectVoice($v.VoiceInfo.Name) }
$s.Rate = %d
$fmt = New-Object System.Speech.AudioFormat.SpeechAudioFormatInfo(16000, [System.Speech.AudioFormat.AudioBitsPerSample]::Sixteen, [System.Speech.AudioFormat.AudioChannel]::Mono)
$s.SetOutputToWaveFile('%s', $fmt)
$s.Speak('%s')
$s.Dispose()`, rate, strings.ReplaceAll(wavPath, "'", "''"), strings.ReplaceAll(phrase, "'", "''"))
		out, err := exec.Command("powershell.exe", "-NoProfile", "-Command", ps).CombinedOutput()
		if err != nil {
			t.Fatalf("TTS %q failed: %v %s", phrase, err, string(out))
		}
		raw, err := os.ReadFile(wavPath)
		if err != nil || len(raw) <= 44 {
			t.Fatalf("read wav %q failed: %v", wavPath, err)
		}
		pcm := raw[44:]
		n := len(pcm) / 2
		samples := make([]float32, n)
		for i := 0; i < n; i++ {
			v := int16(pcm[2*i]) | int16(pcm[2*i+1])<<8
			samples[i] = float32(v) / 32768.0
		}
		return samples
	}

	rng := rand.New(rand.NewSource(99))
	addGameNoise := func(in []float32, whiteAmp, bgmAmp float32) []float32 {
		out := make([]float32, len(in))
		for i, v := range in {
			tm := float64(i) / 16000.0
			bgm := float32(math.Sin(2*math.Pi*140*tm)*0.6 + math.Sin(2*math.Pi*330*tm)*0.4)
			n := (rng.Float32()*2 - 1) * whiteAmp
			out[i] = float32(math.Tanh(float64(v + n + bgm*bgmAmp)))
		}
		return out
	}

	targets := []struct {
		phrase string
		kind   CommandKind
		scroll string
	}{
		{"霸体", CommandScrollNamed, "霸体"},
		{"散", CommandScrollNamed, "解术·散"},
		{"一技能", CommandSkill1, ""},
		{"通灵", CommandSummon, ""},
	}

	// Enroll 2 GTCRN-denoised samples per target (normal + fast) — exact multi-sample workflow!
	store := NewTemplateStore("")
	var totalGTCRN time.Duration
	gtcrnCalls := 0
	enhanceTimed := func(in []float32) []float32 {
		t0 := time.Now()
		out := denoiser.Enhance(in)
		totalGTCRN += time.Since(t0)
		gtcrnCalls++
		return out
	}

	rawNormal := make(map[string][]float32)
	for _, tg := range targets {
		norm := genWav("enr_n_"+tg.phrase, tg.phrase, 0)
		fast := genWav("enr_f_"+tg.phrase, tg.phrase, 2)
		rawNormal[tg.phrase] = norm
		if _, err := store.AddFromSamples(enhanceTimed(norm), tg.kind, tg.scroll, tg.phrase, tg.phrase); err != nil {
			t.Fatalf("enroll norm %s: %v", tg.phrase, err)
		}
		if _, err := store.AddFromSamples(enhanceTimed(fast), tg.kind, tg.scroll, tg.phrase, tg.phrase); err != nil {
			t.Fatalf("enroll fast %s: %v", tg.phrase, err)
		}
	}

	posTotal, posPass := 0, 0
	for _, tg := range targets {
		slow := genWav("q_slow_"+tg.phrase, tg.phrase, -1)
		midNoise := addGameNoise(rawNormal[tg.phrase], 0.015, 0.025)
		hardNoise := addGameNoise(rawNormal[tg.phrase], 0.030, 0.045)
		for _, tc := range []struct {
			tag string
			wav []float32
		}{
			{"slow", slow},
			{"noise_mid", midNoise},
			{"noise_hard", hardNoise},
		} {
			posTotal++
			den := enhanceTimed(tc.wav)
			rep := store.MatchDetailed(den, 0.66)
			ok := rep.Matched && rep.Match.Template.Label == tg.phrase
			if ok {
				posPass++
			}
			t.Logf("GTCRN+DTWv2 POS %-5s (%-10s) -> matched=%v top=%q sim=%.3f margin=%.3f hits=%d",
				tg.phrase, tc.tag, rep.Matched, rep.TopLabel, rep.TopSim, rep.Match.Margin, rep.Match.SampleHits)
		}
	}

	// Negative tests (clean AND noisy!) — must keep 0 false positives!
	negatives := []string{"二技能", "秘卷", "气旋", "冻雪", "查克拉", "扦插", "地动", "雷电击", "风杀阵", "熊猫", "螃蟹", "今天天气不错", "对面替身好了"}
	fp := 0
	maxNeg := 0.0
	for i, neg := range negatives {
		clip := genWav(fmt.Sprintf("v2neg%d", i), neg, 0)
		den := enhanceTimed(clip)
		rep := store.MatchDetailed(den, 0.66)
		if rep.Matched {
			fp++
		}
		if rep.TopSim > maxNeg {
			maxNeg = rep.TopSim
		}
		t.Logf("GTCRN+DTWv2 NEG %-8s -> matched=%v top=%q sim=%.3f", neg, rep.Matched, rep.TopLabel, rep.TopSim)
	}
	t.Logf("=== GTCRN avg=%.1fms/clip | POS=%d/%d | NEG FP=%d/%d (maxNegSim=%.3f) ===",
		float64(totalGTCRN.Milliseconds())/float64(gtcrnCalls), posPass, posTotal, fp, len(negatives), maxNeg)

	// Also verify SenseVoiceSmall on GTCRN-denoised heavy-noise audio!
	if sv != nil {
		parser := NewParser(nil)
		pad := make([]float32, captureRate/3)
		for _, phrase := range []string{"霸体", "散", "一技能", "二技能", "秘卷", "通灵", "气旋", "查克拉"} {
			clip := rawNormal[phrase]
			if clip == nil {
				clip = genWav("sv_"+phrase, phrase, 0)
			}
			padded := append(append(append([]float32(nil), pad...), clip...), pad...)
			noisy := addGameNoise(padded, 0.025, 0.040)
			rawHeard := sv.Decode(noisy)
			denHeard := sv.Decode(enhanceTimed(noisy))
			denHits, _ := parser.ScanStream(denHeard, 0, true)
			t.Logf("SV NOISY %-5s -> raw=%-10q  gtcrn=%-10q  hit=%v", phrase, rawHeard, denHeard, len(denHits) > 0)
		}
	}
	if fp > 0 {
		t.Fatalf("expected 0 false positives on negatives, got %d", fp)
	}
}

// TestLiveSenseVoiceAndDTW benchmarks Silero VAD + SenseVoiceSmall INT8 AND
// personal acoustic CMVN MFCC+Delta DTW on real Windows Chinese TTS audio (including speed/noise perturbations).
// Triggered only when NARUTO_VOICE_LIVE_TEST=1 and NARUTO_SENSEVOICE_DIR is set.
func TestLiveSenseVoiceAndDTW(t *testing.T) {
	if os.Getenv("NARUTO_VOICE_LIVE_TEST") != "1" {
		t.Skip("set NARUTO_VOICE_LIVE_TEST=1 on Windows to run live SenseVoice + DTW benchmark")
	}
	svDir, ok := FindSenseVoiceDir("")
	if !ok {
		t.Skip("SenseVoice model not staged (set NARUTO_SENSEVOICE_DIR)")
	}

	vad, err := newSileroVAD("", 0.30)
	if err != nil {
		t.Fatalf("newSileroVAD: %v", err)
	}
	defer vad.Close()

	sv, err := newSenseVoiceASR("", svDir, "zh")
	if err != nil {
		t.Fatalf("newSenseVoiceASR: %v", err)
	}
	defer sv.Close()

	parser := NewParser(nil)
	parser.ApplyCustom(CustomKeywords{Skill1: []string{"曼波"}})

	phrases := []struct {
		text       string
		wantKind   CommandKind
		wantScroll string
	}{
		{"霸体", CommandScrollNamed, "霸体"},
		{"散", CommandScrollNamed, "解术·散"},
		{"复", CommandScrollNamed, "解术·复"},
		{"一技能", CommandSkill1, ""},
		{"二技能", CommandSkill2, ""},
		{"秘卷", CommandScroll, ""},
		{"通灵", CommandSummon, ""},
		{"曼波", CommandSkill1, ""},
		{"气旋", CommandScrollNamed, "气旋"},
		{"查克拉", CommandScrollNamed, "查克拉"},
		{"冻雪", CommandScrollNamed, "冻雪"},
		{"扦插", CommandScrollNamed, "扦插"},
		{"地动", CommandScrollNamed, "地动"},
		{"雷电击", CommandScrollNamed, "雷电击"},
		{"阴愈伤灭", CommandScrollNamed, "霸体"},
		{"风杀阵", CommandScrollNamed, "风杀阵"},
		{"裂炎弹", CommandScrollNamed, "裂炎弹"},
		{"豪炎矢", CommandScrollNamed, "豪炎矢"},
		{"雾隐", CommandScrollNamed, "雾隐之术"},
		{"反弹", CommandScrollNamed, "宇智波反弹"},
		{"熊猫", CommandSummon, ""},
		{"螃蟹", CommandSummon, ""},
	}

	tmpDir := t.TempDir()
	genWav := func(name, phrase string, rate int) []float32 {
		wavPath := filepath.Join(tmpDir, name+".wav")
		ps := fmt.Sprintf(`Add-Type -AssemblyName System.Speech
$s = New-Object System.Speech.Synthesis.SpeechSynthesizer
$v = $s.GetInstalledVoices() | Where-Object { $_.VoiceInfo.Culture.Name -like 'zh-*' } | Select-Object -First 1
if ($v) { $s.SelectVoice($v.VoiceInfo.Name) }
$s.Rate = %d
$fmt = New-Object System.Speech.AudioFormat.SpeechAudioFormatInfo(16000, [System.Speech.AudioFormat.AudioBitsPerSample]::Sixteen, [System.Speech.AudioFormat.AudioChannel]::Mono)
$s.SetOutputToWaveFile('%s', $fmt)
$s.Speak('%s')
$s.Dispose()`, rate, strings.ReplaceAll(wavPath, "'", "''"), strings.ReplaceAll(phrase, "'", "''"))
		out, err := exec.Command("powershell.exe", "-NoProfile", "-Command", ps).CombinedOutput()
		if err != nil {
			t.Fatalf("TTS %q failed: %v %s", phrase, err, string(out))
		}
		raw, err := os.ReadFile(wavPath)
		if err != nil || len(raw) <= 44 {
			t.Fatalf("read wav %q failed: %v", wavPath, err)
		}
		pcm := raw[44:]
		n := len(pcm) / 2
		samples := make([]float32, n)
		for i := 0; i < n; i++ {
			v := int16(pcm[2*i]) | int16(pcm[2*i+1])<<8
			samples[i] = float32(v) / 32768.0
		}
		return samples
	}

	padSil := make([]float32, captureRate/2) // 0.5 s silence
	var totalDecode time.Duration
	passed := 0
	wavs := make(map[string][]float32)

	for i, tc := range phrases {
		clip := genWav(fmt.Sprintf("p%d", i), tc.text, 0)
		wavs[tc.text] = clip
		vad.Reset()
		var segs [][]float32
		stream := append(append(append([]float32(nil), padSil[:captureRate/5]...), clip...), padSil...)
		for off := 0; off < len(stream); off += 1600 {
			end := off + 1600
			if end > len(stream) {
				end = len(stream)
			}
			segs = append(segs, vad.Feed(stream[off:end])...)
		}
		segs = append(segs, vad.Flush()...)
		if len(segs) == 0 {
			t.Errorf("VAD missed %q", tc.text)
			continue
		}
		t0 := time.Now()
		heard := sv.Decode(segs[0])
		dt := time.Since(t0)
		totalDecode += dt
		hits, _ := parser.ScanStream(heard, 0, true)
		matched := len(hits) > 0 && hits[0].Command.Kind == tc.wantKind && (tc.wantScroll == "" || hits[0].Command.ScrollName == tc.wantScroll)
		if matched {
			passed++
		} else {
			rawDirect := sv.Decode(clip)
			paddedClip := append(append(append([]float32(nil), padSil[:captureRate/2]...), clip...), padSil[:captureRate/2]...)
			rawPadded := sv.Decode(paddedClip)
			t.Errorf("SenseVoice MISS %q -> vad=%q direct=%q pad0.5s=%q (clip=%.2fs seg=%.2fs)",
				tc.text, heard, rawDirect, rawPadded, float64(len(clip))/16000.0, float64(len(segs[0]))/16000.0)
		}
		t.Logf("SV %-6s -> %-10s (%dms, seg=%.2fs)", tc.text, heard, dt.Milliseconds(), float64(len(segs[0]))/16000.0)
	}
	t.Logf("=== SenseVoiceSmall + Silero VAD: %d/%d passed, avg decode=%dms ===",
		passed, len(phrases), (totalDecode/time.Duration(len(phrases))).Milliseconds())

	// ---- Benchmark Acoustic DTW Template Matcher (same word at different speed/noise vs negative words) ----
	store := NewTemplateStore("")
	for _, target := range []struct {
		phrase string
		kind   CommandKind
		scroll string
	}{
		{"霸体", CommandScrollNamed, "霸体"},
		{"散", CommandScrollNamed, "解术·散"},
		{"一技能", CommandSkill1, ""},
		{"通灵", CommandSummon, ""},
	} {
		if _, err := store.AddFromSamples(wavs[target.phrase], target.kind, target.scroll, target.phrase, target.phrase); err != nil {
			t.Fatalf("AddFromSamples(%s): %v", target.phrase, err)
		}
	}

	// Test positive variants: faster (+2), slower (-1), + background white noise (SNR ~15dB)
	rng := rand.New(rand.NewSource(42))
	addNoise := func(in []float32, amp float32) []float32 {
		out := make([]float32, len(in))
		for i, v := range in {
			out[i] = float32(math.Tanh(float64(v + (rng.Float32()*2-1)*amp)))
		}
		return out
	}
	for _, phrase := range []string{"霸体", "散", "一技能", "通灵"} {
		fast := genWav("fast_"+phrase, phrase, 2)
		slow := genWav("slow_"+phrase, phrase, -1)
		noisy := addNoise(wavs[phrase], 0.025)
		for tag, sample := range map[string][]float32{"fast": fast, "slow": slow, "noisy": noisy} {
			m, ok := store.Match(sample, 0.70)
			t.Logf("DTW POS %-5s (%-5s) -> ok=%v label=%q sim=%.3f margin=%.3f", phrase, tag, ok, m.Template.Label, m.Similarity, m.Margin)
		}
	}
	// Test negative phrases (must NOT match any template!)
	negatives := []string{"二技能", "秘卷", "气旋", "冻雪", "查克拉", "扦插", "地动", "雷电击", "风杀阵", "熊猫", "螃蟹", "今天天气不错", "对面替身好了"}
	fp := 0
	maxNegSim := 0.0
	for i, neg := range negatives {
		clip := wavs[neg]
		if clip == nil {
			clip = genWav(fmt.Sprintf("neg%d", i), neg, 0)
		}
		m, ok := store.Match(clip, 0.70)
		if ok {
			fp++
		}
		if m.Similarity > maxNegSim {
			maxNegSim = m.Similarity
		}
		t.Logf("DTW NEG %-8s -> ok=%v label=%q sim=%.3f", neg, ok, m.Template.Label, m.Similarity)
	}
	t.Logf("=== DTW false positives on %d negatives: %d ===", len(negatives), fp)
}
