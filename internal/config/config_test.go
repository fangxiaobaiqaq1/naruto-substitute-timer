package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultValid(t *testing.T) {
	if err := Validate(Default()); err != nil {
		t.Fatalf("default config should be valid: %v", err)
	}
	if Default().UI.UpdateSource != "gitee" {
		t.Fatalf("default update source = %q, want gitee", Default().UI.UpdateSource)
	}
}

func TestAutoContentDefaultPreservesExplicitModes(t *testing.T) {
	if Default().Layout.ContentMode != "auto" {
		t.Fatal("default must allow pixel-backed black-bar detection")
	}
	for _, mode := range []string{"auto", "stretch", "letterbox"} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"schemaVersion":1,"layout":{"contentMode":"`+mode+`"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || got.Layout.ContentMode != mode {
			t.Fatalf("explicit %q overwritten: mode=%q err=%v", mode, got.Layout.ContentMode, err)
		}
	}
}

func TestUpdateSourceValidationAndLegacyDefault(t *testing.T) {
	cfg := Default()
	cfg.UI.UpdateSource = "github"
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.UI.UpdateSource = "invalid"
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "updateSource") {
		t.Fatalf("Validate = %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":1,"ui":{"autoCheckUpdates":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.UI.UpdateSource != "gitee" {
		t.Fatalf("legacy source = %q", loaded.UI.UpdateSource)
	}
	loaded.UI.UpdateSource = "github"
	if err := Save(path, loaded); err != nil {
		t.Fatal(err)
	}
	persisted, err := Load(path)
	if err != nil || persisted.UI.UpdateSource != "github" {
		t.Fatalf("persistence = %+v, %v", persisted.UI, err)
	}
}

func TestLeidianConfigValidatesProviderAndSerial(t *testing.T) {
	cfg := Default()
	cfg.Capture.Provider = "leidian-adb"
	cfg.Capture.PreferredMethods = []string{"leidian-adb"}
	cfg.Capture.Leidian.Selection = "manual"
	cfg.Capture.Leidian.InstallDir = `E:\\leidian\\LDPlayer14`
	cfg.Capture.Leidian.Serial = "127.0.0.1:5555"
	if err := Validate(cfg); err != nil {
		t.Fatalf("雷电配置应通过校验: %v", err)
	}
	cfg.Capture.Leidian.Serial = "5555"
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "serial") {
		t.Fatalf("expected serial validation error, got %v", err)
	}
}

func TestDefaultDuelProfileUsesNeutralBeanRow(t *testing.T) {
	p := Default().Layout.Profile("duel")
	for _, tc := range []struct {
		side   string
		points []NormalizedPoint
	}{
		{"left", p.Left.NominalCenters},
		{"right", p.Right.NominalCenters},
	} {
		for i, point := range tc.points {
			if point.Y != 103.0/900 {
				t.Fatalf("duel %s center %d y=%g, want %g", tc.side, i+1, point.Y, 103.0/900)
			}
		}
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":1,"unexpected":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("expected unknown field error, got %v", err)
	}
}

func TestValidateRejectsWrongCenterCount(t *testing.T) {
	cfg := Default()
	cfg.Layout.Left.NominalCenters = cfg.Layout.Left.NominalCenters[:3]
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "layout.left.nominalCenters") {
		t.Fatalf("expected center count error, got %v", err)
	}
}

func TestValidateRejectsWeightsThatDoNotSumToOne(t *testing.T) {
	cfg := Default()
	cfg.Vision.ColorWeight = 0.1
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "vision weights") {
		t.Fatalf("expected weight error, got %v", err)
	}
}

func TestValidateRejectsBadPlayerSide(t *testing.T) {
	cfg := Default()
	cfg.UI.PlayerSide = "middle"
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "playerSide") {
		t.Fatalf("expected playerSide error, got %v", err)
	}
}

func TestLoadOrCreateWritesDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.PlayerSide != "auto" {
		t.Fatalf("playerSide = %q", cfg.UI.PlayerSide)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.UI.MiniWidth != cfg.UI.MiniWidth {
		t.Fatalf("round trip mini width %d vs %d", again.UI.MiniWidth, cfg.UI.MiniWidth)
	}
}

func TestLegacyConfigInheritsNewAppearanceAndUpdateDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":1,"ui":{"autoTextRecognition":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.UI.AutoCheckUpdates || cfg.UI.WindowOpacity != 1 || cfg.UI.FontScale != 1 || cfg.UI.MiniOpacity != 0.85 || cfg.UI.MiniFloating {
		t.Fatalf("legacy UI defaults were not preserved: %+v", cfg.UI)
	}
}

func TestValidateAppearanceBoundsAreInclusiveAndRejectInvalidValues(t *testing.T) {
	cfg := Default()
	cfg.UI.WindowOpacity, cfg.UI.FontScale, cfg.UI.MiniOpacity = 0.40, 0.25, 0.20
	if err := Validate(cfg); err != nil {
		t.Fatalf("lower bounds should be valid: %v", err)
	}
	cfg.UI.WindowOpacity, cfg.UI.FontScale, cfg.UI.MiniOpacity = 1.00, 3.00, 1.00
	if err := Validate(cfg); err != nil {
		t.Fatalf("upper bounds should be valid: %v", err)
	}
	for _, tc := range []struct {
		name string
		set  func(*Config)
		want string
	}{
		{"opacity too low", func(c *Config) { c.UI.WindowOpacity = 0.39 }, "windowOpacity"},
		{"opacity too high", func(c *Config) { c.UI.WindowOpacity = 1.01 }, "windowOpacity"},
		{"mini opacity too low", func(c *Config) { c.UI.MiniOpacity = 0.19 }, "miniOpacity"},
		{"mini opacity too high", func(c *Config) { c.UI.MiniOpacity = 1.01 }, "miniOpacity"},
		{"font too low", func(c *Config) { c.UI.FontScale = 0.24 }, "fontScale"},
		{"font too high", func(c *Config) { c.UI.FontScale = 3.01 }, "fontScale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := Default()
			tc.set(&bad)
			if err := Validate(bad); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLeidianCaptureMethodsValidate(t *testing.T) {
	for _, provider := range []string{"leidian-adb", "leidian-adb-raw", "leidian-window"} {
		cfg := Default()
		cfg.Capture.Provider = provider
		cfg.Capture.PreferredMethods = []string{"leidian-window", "leidian-adb-raw", "leidian-adb"}
		if err := Validate(cfg); err != nil {
			t.Fatalf("provider %s should validate: %v", provider, err)
		}
	}
	cfg := Default()
	cfg.Capture.PreferredMethods = []string{"leidian-raw"}
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "preferredMethods") {
		t.Fatalf("expected preferredMethods error, got %v", err)
	}
	cfg = Default()
	cfg.Capture.Provider = "leidian-png"
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "provider") {
		t.Fatalf("expected provider error, got %v", err)
	}
	cfg = Default()
	cfg.Capture.Leidian.ADBServerPort = 70000
	if err := Validate(cfg); err == nil || !strings.Contains(err.Error(), "adbServerPort") {
		t.Fatalf("expected adbServerPort error, got %v", err)
	}
}

func TestDefaultCaptureKeepsMuMuMethods(t *testing.T) {
	cfg := Default()
	if cfg.Capture.Provider != "mumu-sdk" || len(cfg.Capture.PreferredMethods) != 1 || cfg.Capture.PreferredMethods[0] != "mumu-sdk" || cfg.Capture.Leidian.ADBServerPort != 0 {
		t.Fatalf("MuMu defaults changed: %+v", cfg.Capture)
	}
}

func TestRegionCalibrationIsOptionalAndValidated(t *testing.T) {
	c := Default()
	if err := Validate(c); err != nil || c.Layout.Calibration != nil {
		t.Fatalf("default calibration %+v err %v", c.Layout.Calibration, err)
	}
	c.Layout.Calibration = &RegionCalibration{Profile: "duel", LeftBeads: &NormalizedRect{X: 0.08, Y: 0.1, Width: 0.05, Height: 0.02}}
	if err := Validate(c); err != nil {
		t.Fatal(err)
	}
	c.Layout.Calibration.RightAvatar = &NormalizedRect{X: 0.95, Y: 0, Width: 0.1, Height: 0.1}
	if Validate(c) == nil {
		t.Fatal("rect outside the frame accepted")
	}
	c.Layout.Calibration = &RegionCalibration{Profile: "lobby"}
	if Validate(c) == nil {
		t.Fatal("unknown profile accepted")
	}
}

func TestLegacyV041SummonCooldownMigratesTo20s(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	// Legacy v0.4.1 config persisted summonSec=15 with no summonSecVersion.
	if err := os.WriteFile(path, []byte(`{"ui":{"subTimer":{"summonSec":15}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load legacy v0.4.1 config failed: %v", err)
	}
	if loaded.UI.SubTimer.SummonSec != 20 || loaded.UI.SubTimer.SummonSecVersion != 2 {
		t.Fatalf("expected legacy 15s summonSec migrated to 20s (v2), got sec=%v ver=%d",
			loaded.UI.SubTimer.SummonSec, loaded.UI.SubTimer.SummonSecVersion)
	}

	// Explicit v0.4.2+ user override to 15s must be respected on subsequent loads.
	loaded.UI.SubTimer.SummonSec = 15
	if err := Save(path, loaded); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.UI.SubTimer.SummonSec != 15 {
		t.Fatalf("expected explicit v0.4.2+ user override 15s preserved, got %v", reloaded.UI.SubTimer.SummonSec)
	}
}
