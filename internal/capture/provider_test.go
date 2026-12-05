package capture

import (
	"reflect"
	"testing"
	"time"

	"narutotimer/internal/config"
)

func TestLeidianMethodChain(t *testing.T) {
	for _, tc := range []struct {
		name      string
		preferred []string
		want      []string
	}{
		{"default MuMu config", []string{MethodMuMuSDK}, []string{MethodLeidianADBRaw, MethodLeidianADB}},
		{"empty", nil, []string{MethodLeidianADBRaw, MethodLeidianADB}},
		{"explicit adb only", []string{MethodLeidianADB}, []string{MethodLeidianADB}},
		{"ordered with others", []string{MethodMuMuSDK, MethodLeidianADBRaw, MethodPrintWindow, MethodLeidianADB, MethodLeidianADBRaw}, []string{MethodLeidianADBRaw, MethodLeidianADB}},
	} {
		got := LeidianMethodChain(config.CaptureConfig{PreferredMethods: tc.preferred})
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestLeidianCaptureTimeout(t *testing.T) {
	for ms, want := range map[int]time.Duration{1200: 1100 * time.Millisecond, 350: 300 * time.Millisecond, 0: 300 * time.Millisecond} {
		if got := LeidianCaptureTimeout(ms); got != want {
			t.Fatalf("timeout %d: got %v want %v", ms, got, want)
		}
	}
}

func TestLeidianWindowPreference(t *testing.T) {
	for _, tc := range []struct {
		name      string
		serial    string
		preferred []string
		want      []string
	}{
		{"legacy player config", "", []string{MethodMuMuSDK}, []string{MethodLeidianWindow, MethodLeidianADBRaw, MethodLeidianADB}},
		{"mapped serial", "127.0.0.1:5557", []string{MethodLeidianADB, MethodLeidianWindow, MethodLeidianADBRaw}, []string{MethodLeidianWindow, MethodLeidianADB, MethodLeidianADBRaw}},
		{"explicit PNG fallback", "", []string{MethodLeidianADB}, []string{MethodLeidianWindow, MethodLeidianADB}},
		{"other instance", "127.0.0.1:5555", nil, []string{MethodLeidianADBRaw, MethodLeidianADB}},
		{"explicit custom serial chain", "localhost:6000", []string{MethodLeidianADBRaw, MethodLeidianWindow}, []string{MethodLeidianADBRaw, MethodLeidianWindow}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default().Capture
			cfg.Provider = "auto"
			cfg.Leidian.Index, cfg.Leidian.Serial, cfg.Leidian.PreferWindow = 2, tc.serial, true
			cfg.PreferredMethods = tc.preferred
			before := append([]string(nil), tc.preferred...)
			if got := LeidianOptions(cfg).Methods; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("methods = %v, want %v", got, tc.want)
			}
			if !reflect.DeepEqual(cfg.PreferredMethods, before) {
				t.Fatalf("modified fallback order: %v", cfg.PreferredMethods)
			}
		})
	}
}
