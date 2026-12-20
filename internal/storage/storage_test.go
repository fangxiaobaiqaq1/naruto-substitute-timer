package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"narutotimer/internal/config"
	"narutotimer/internal/voice"
)

func TestPruneStaleHashDirsPreservesActiveAndNewest(t *testing.T) {
	parent := t.TempDir()
	oldDir := filepath.Join(parent, "0123456789abcdef")
	keepDir := filepath.Join(parent, "fedcba9876543210")
	unknownDir := filepath.Join(parent, "custom-user-folder")
	for _, d := range []string{oldDir, keepDir, unknownDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "blob.bin"), make([]byte, 4096), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(oldDir, oldTime, oldTime)

	removed, freed := PruneStaleHashDirs(parent, "fedcba9876543210", 24*time.Hour)
	if removed != 1 || freed < 4096 {
		t.Fatalf("expected 1 old hash dir pruned (>=4096B), got removed=%d freed=%d", removed, freed)
	}
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expected oldDir deleted")
	}
	if _, err := os.Stat(keepDir); err != nil {
		t.Fatalf("expected keepDir preserved")
	}
	if _, err := os.Stat(unknownDir); err != nil {
		t.Fatalf("expected non-hash unknownDir preserved")
	}
}

func TestCrossPlatformBackupRoundTripAndMerge(t *testing.T) {
	dir := t.TempDir()
	tplStore := voice.NewTemplateStoreWithMirror(filepath.Join(dir, "voice_templates.json"), "")
	// Minimal valid synthetic samples
	samples := make([]float32, 12000)
	for i := range samples {
		samples[i] = 0.3 * float32((i%40)-20) / 20.0
	}
	if _, err := tplStore.AddFromSamplesWithRaw(samples, samples, voice.CommandSummon, "螃蟹", "螃蟹", ""); err != nil {
		t.Fatal(err)
	}

	st := config.DefaultSubTimerConfig()
	st.CustomSummons = []string{"小乌龟"}
	st.StarredSummons = []string{"通灵", "螃蟹", "小乌龟"}
	st.StarredSummonsInit = true
	st.StarredScrolls = []string{"霸体", "解术·散"}
	st.StarredScrollsInit = true
	st.SummonOverrides = map[string]config.SummonAliasOverride{"螃蟹": {Aliases: []string{"大钳子"}}}

	b := BuildBackup(st, tplStore)
	raw, err := MarshalBackup(b)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseBackup(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.VoiceTemplates) != 1 || parsed.VoiceTemplates[0].RawPcm16Gz == "" {
		t.Fatalf("expected 1 voice template with raw master, got %+v", parsed.VoiceTemplates)
	}

	target := config.DefaultSubTimerConfig()
	target.VoiceMicDevice = "keep-my-local-mic"
	target.HotkeySkill1 = "Alt+Q"
	merged := MergeBackupIntoSubTimer(target, parsed)
	if merged.VoiceMicDevice != "keep-my-local-mic" || merged.HotkeySkill1 != "Alt+Q" {
		t.Fatalf("hardware-local mic/hotkey should not be overwritten by backup")
	}
	if len(merged.CustomSummons) != 1 || merged.CustomSummons[0] != "小乌龟" {
		t.Fatalf("expected custom summon merged, got %+v", merged.CustomSummons)
	}
	if len(merged.SummonOverrides["螃蟹"].Aliases) != 1 {
		t.Fatalf("expected summon override merged, got %+v", merged.SummonOverrides)
	}
}
