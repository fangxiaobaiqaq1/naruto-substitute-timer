package ui

import (
	"path/filepath"
	"testing"
	"time"

	"narutotimer/internal/config"
)

func TestParsePollInterval(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int
		ok   bool
	}{
		{"16", 16, true}, {" 100 ", 100, true}, {"1000", 1000, true},
		{"15", 0, false}, {"1001", 0, false}, {"33.3", 0, false}, {"", 0, false}, {"abc", 0, false},
	} {
		got, err := parsePollInterval(tc.text)
		if (err == nil) != tc.ok || got != tc.want {
			t.Fatalf("parsePollInterval(%q) = %d, %v; want %d ok=%v", tc.text, got, err, tc.want, tc.ok)
		}
	}
}

// The setting is ui.pollIntervalMs: saved at once, and the next fight capture waits for it.
func TestPollIntervalSettingAppliesAndSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := &session{cfg: config.Default(), cfgPath: path, fighting: true, done: make(chan struct{})}
	if got := s.poll(); got != 16*time.Millisecond {
		t.Fatalf("default fight poll = %s", got)
	}
	if err := s.setPollInterval(120); err != nil {
		t.Fatal(err)
	}
	if got := s.poll(); got != 120*time.Millisecond {
		t.Fatalf("fight poll after the setting = %s", got)
	}
	saved, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.UI.PollIntervalMS != 120 || saved.UI.IdlePollIntervalMS != 400 {
		t.Fatalf("saved poll %d idle %d", saved.UI.PollIntervalMS, saved.UI.IdlePollIntervalMS)
	}
	s.fighting = false
	if got := s.poll(); got != 400*time.Millisecond {
		t.Fatalf("outside a fight the idle interval applies, got %s", got)
	}
}

func TestMeasuredIntervalText(t *testing.T) {
	s := &session{cfg: config.Default(), done: make(chan struct{})}
	if got := s.measuredIntervalText(); got != "实际间隔：不在对局（对局外每 400 毫秒看一次画面）" {
		t.Fatalf("idle: %q", got)
	}
	s.fighting = true
	if got := s.measuredIntervalText(); got != "实际间隔：等待截图" {
		t.Fatalf("no frames: %q", got)
	}
	for i, t0 := 0, time.Unix(1_700_000_000, 0); i < 30; i++ {
		s.cadence.Next(t0.Add(time.Duration(i)*45*time.Millisecond), 16*time.Millisecond)
	}
	if got := s.measuredIntervalText(); got != "实际间隔：约 45 毫秒一帧（含截图和识别耗时）" {
		t.Fatalf("measured: %q", got)
	}
}
