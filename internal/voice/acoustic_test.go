package voice

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"narutotimer/internal/catalog"
	"narutotimer/internal/config"
)

func synthSpeechTone(freq1, freq2 float64, durSec float64) []float32 {
	n := int(durSec * acousticSampleRate)
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(acousticSampleRate)
		env := 1.0
		if i < 1600 {
			env = float64(i) / 1600.0
		} else if i > n-1600 {
			env = float64(n-i) / 1600.0
		}
		f := freq1 + (freq2-freq1)*(float64(i)/float64(n))
		// Multi-harmonic formant-like synthetic utterance for deterministic MFCC/DTW tests.
		sig := 0.45*math.Sin(2*math.Pi*f*t) +
			0.25*math.Sin(2*math.Pi*(f*2.3)*t) +
			0.15*math.Sin(2*math.Pi*(f*4.1)*t)
		out[i] = float32(env * sig * 0.45)
	}
	return out
}

func TestRawMasterPersistenceBackupAndMigration(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "voice_templates.json")
	mirror := filepath.Join(dir, "roaming", "voice_templates.mirror.json")

	store := NewTemplateStoreWithMirror(primary, mirror)
	crab := synthSpeechTone(280, 520, 0.75)
	panda := synthSpeechTone(620, 310, 0.80)

	// Enroll two distinct summons into independent per-summon buckets (never evicting each other!).
	t1, err := store.AddFromSamplesWithRaw(crab, crab, CommandSummon, "螃蟹", "螃蟹", "旁蟹")
	if err != nil {
		t.Fatalf("enroll 螃蟹 failed: %v", err)
	}
	if t1.RawPcm16Gz == "" || t1.TargetKindName != "SUMMON" {
		t.Fatalf("expected raw master and SUMMON code, got raw=%d name=%q", len(t1.RawPcm16Gz), t1.TargetKindName)
	}
	if _, err := store.AddFromSamplesWithRaw(panda, panda, CommandSummon, "熊猫", "熊猫", "胸毛"); err != nil {
		t.Fatalf("enroll 熊猫 failed: %v", err)
	}
	if store.CountForTarget(CommandSummon, "螃蟹") != 1 || store.CountForTarget(CommandSummon, "熊猫") != 1 {
		t.Fatalf("expected separate summon buckets, got crab=%d panda=%d",
			store.CountForTarget(CommandSummon, "螃蟹"), store.CountForTarget(CommandSummon, "熊猫"))
	}
	if store.RawMasterCount() != 2 {
		t.Fatalf("expected 2 raw masters, got %d", store.RawMasterCount())
	}

	// Corrupt primary file -> Load() must quarantine it and auto-recover from .bak / mirror!
	if err := os.WriteFile(primary, []byte("{broken truncated json"), 0o600); err != nil {
		t.Fatalf("corrupt write failed: %v", err)
	}
	recovered := NewTemplateStoreWithMirror(primary, mirror)
	if recovered.Count() != 2 {
		t.Fatalf("expected 2 recovered templates after corruption, got %d", recovered.Count())
	}
	if recovered.RecoveredFrom() == "" {
		t.Fatalf("expected RecoveredFrom to be populated")
	}

	// Simulate extracting a brand-new portable folder (missing primary & .bak) -> auto-inherit from mirror!
	newPortable := filepath.Join(dir, "v0.4.2-portable", "voice_templates.json")
	inherited := NewTemplateStoreWithMirror(newPortable, mirror)
	if inherited.Count() != 2 || inherited.RecoveredFrom() != "mirror" {
		t.Fatalf("expected auto-inherit 2 templates from roaming mirror, got count=%d from=%q",
			inherited.Count(), inherited.RecoveredFrom())
	}

	// Simulate future feature-version bump (Version=1 -> CurrentFeatureVersion=2): MigrateFeatures re-extracts from RawPcm16Gz!
	inherited.mu.Lock()
	for i := range inherited.templates {
		inherited.templates[i].Version = 1
		inherited.templates[i].Features = nil
		inherited.templates[i].NumFrames = 0
	}
	inherited.mu.Unlock()
	migrated := inherited.MigrateFeatures(nil)
	if migrated != 2 {
		t.Fatalf("expected 2 migrated templates from raw audio master, got %d", migrated)
	}
	if rep := inherited.MatchDetailed(crab, 0.66); !rep.Matched || rep.Match.Command.Kind != CommandSummon || rep.Match.Template.Label != "螃蟹" {
		t.Fatalf("expected migrated 螃蟹 voiceprint to trigger CommandSummon, got %+v", rep)
	}
}

func TestSameActionSummonsDoNotBlockMargin(t *testing.T) {
	store := NewTemplateStore("")
	crab := synthSpeechTone(300, 560, 0.75)
	// Record two very similar summon templates ("螃蟹" and "大螃蟹"): both trigger fixed 20s CommandSummon!
	if _, err := store.AddFromSamples(crab, CommandSummon, "螃蟹", "螃蟹", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddFromSamples(crab, CommandSummon, "大螃蟹", "大螃蟹", ""); err != nil {
		t.Fatal(err)
	}
	rep := store.MatchDetailed(crab, 0.66)
	if !rep.Matched || rep.Match.Command.Kind != CommandSummon {
		t.Fatalf("same-action summon variants must not suppress each other's margin: %+v", rep)
	}
}

func TestAndroidStringKindJSONCompatibility(t *testing.T) {
	// Android serializes targetKind as string "SUMMON"; Go must parse it seamlessly!
	crab := synthSpeechTone(280, 520, 0.70)
	rawEnc := EncodeRawAudioPCM16Gz(crab)
	androidJSON := `[{"id":"android_1","version":1,"targetKind":"SUMMON","scrollName":"螃蟹","label":"螃蟹","rawPcm16Gz":"` + rawEnc + `"}]`
	list, err := ParseTemplatesJSON([]byte(androidJSON))
	if err != nil {
		t.Fatalf("ParseTemplatesJSON failed on Android payload: %v", err)
	}
	if len(list) != 1 || list[0].TargetKind != CommandSummon || list[0].ScrollName != "螃蟹" {
		t.Fatalf("unexpected parsed Android template: %+v", list)
	}
}

func TestSummonCustomAndAcousticAliasesInParser(t *testing.T) {
	book := catalog.DefaultSkillBook()
	p := NewParser(book)
	p.ApplyCustom(CustomKeywords{
		CustomSummons: []string{"小乌龟"},
		SummonOverrides: map[string]config.SummonAliasOverride{
			"螃蟹": {Aliases: []string{"大钳子"}},
		},
	})
	for _, phrase := range []string{"螃蟹", "旁蟹", "贝壳", "阔鱼", "小乌龟", "大钳子"} {
		hits, _ := p.ScanStream(phrase, 0, true)
		if len(hits) == 0 || hits[0].Command.Kind != CommandSummon {
			t.Fatalf("expected %q to trigger CommandSummon, got %+v", phrase, hits)
		}
	}
}
