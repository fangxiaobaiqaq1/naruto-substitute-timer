//go:build windows

package voice

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsSherpaASRRealPhrasesIfRequested(t *testing.T) {
	dir := os.Getenv("NARUTO_ASR_BENCH_DIR")
	if dir == "" {
		t.Skip("set NARUTO_ASR_BENCH_DIR to run live streaming Chinese ASR phrase benchmark")
	}
	mics := ListMicrophones()
	t.Logf("Enumerated %d Windows microphones: %+v", len(mics), mics)

	exe, _ := os.Executable()
	asr, err := newSherpaASR(exe)
	if err != nil {
		t.Fatalf("newSherpaASR failed: %v", err)
	}
	defer asr.Close()

	p := NewParser(nil)
	p.ApplyCustom(CustomKeywords{
		Skill1: []string{"曼波", "飞雷神", "1"},
		Skill2: []string{"2"},
	})

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".wav") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		idx := bytes.Index(raw, []byte("data"))
		if idx < 0 || idx+8 >= len(raw) {
			continue
		}
		pcm := raw[idx+8:]
		samples := make([]float32, len(pcm)/2)
		for i := range samples {
			samples[i] = float32(int16(binary.LittleEndian.Uint16(pcm[i*2:i*2+2]))) / 32768.0
		}
		padded := make([]float32, 0, len(samples)+14400)
		padded = append(padded, make([]float32, 1600)...)
		padded = append(padded, samples...)
		padded = append(padded, make([]float32, 12800)...)

		asr.Reset()
		consumed := 0
		var lastText string
		var matched []string
		for off := 0; off < len(padded); off += 1600 {
			end := off + 1600
			if end > len(padded) {
				end = len(padded)
			}
			txt, ep := asr.FeedSamples(padded[off:end])
			if txt != "" {
				lastText = txt
				hits, next := p.ScanStream(txt, consumed, ep)
				consumed = next
				for _, h := range hits {
					label := h.Command.Kind.String()
					if h.Command.ScrollName != "" {
						label += "(" + h.Command.ScrollName + ")"
					}
					matched = append(matched, label)
				}
			}
			if ep && lastText != "" {
				break
			}
		}
		t.Logf("  wav=%-22s text=%-18q matched=%v", e.Name(), lastText, matched)
		if len(matched) == 0 {
			t.Errorf("wav %s (text=%q) matched NO command", e.Name(), lastText)
		}
	}
}
