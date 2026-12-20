package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"narutotimer/internal/cacheprune"
	"narutotimer/internal/config"
	"narutotimer/internal/voice"
)

const (
	BackupFormat  = "naruto-timer-backup"
	BackupVersion = 1
)

// RegisterActiveCacheDir delegates to cacheprune so callers can register active runtime dirs.
func RegisterActiveCacheDir(category, dir string) {
	cacheprune.RegisterActiveDir(category, dir)
}

func activeDirFor(category string) string {
	return cacheprune.ActiveDir(category)
}

// CacheRoot returns the per-user local cache root (%LOCALAPPDATA%\naruto-timer on Windows).
func CacheRoot() string {
	if runtime.GOOS == "windows" {
		if d := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); d != "" {
			return filepath.Join(d, "naruto-timer")
		}
	}
	d, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(d) == "" {
		return ""
	}
	return filepath.Join(d, "naruto-timer")
}

// PruneStaleHashDirs removes older versioned hash subdirectories inside parentDir.
func PruneStaleHashDirs(parentDir, keepName string, minAge time.Duration) (int, int64) {
	return cacheprune.PruneStaleHashDirs(parentDir, keepName, minAge)
}

func looksLikeHashDir(name string) bool { return cacheprune.LooksLikeHashDir(name) }
func equalFileName(a, b string) bool    { return cacheprune.EqualName(a, b) }
func dirSizeBytes(root string) int64    { return cacheprune.DirSizeBytes(root) }

// StorageSummary reports disk usage split cleanly into:
//   - UserDataBytes: config, voiceprints (+ raw audio masters & .bak), imported reminders (NEVER auto-deleted)
//   - ModelsBytes: downloaded offline AI models + SenseVoice 226MB voice pack (long-term, user-controlled)
//   - RuntimeCacheBytes: current extracted runtime DLLs/bundles
//   - CleanableCacheBytes: obsolete older-version hash caches & finished update temp folders (safe to clean)
type StorageSummary struct {
	UserDataBytes       int64
	ModelsBytes         int64
	RuntimeCacheBytes   int64
	CleanableCacheBytes int64
	StaleDirCount       int
	ConfigDir           string
	CacheDir            string
	MirrorPath          string
	MirrorPresent       bool
}

// ComputeSummary measures user data, downloaded models, and cleanable stale caches.
func ComputeSummary(configPath, templatesPath string) StorageSummary {
	var sum StorageSummary
	if configPath != "" {
		sum.ConfigDir = filepath.Dir(configPath)
	}
	cacheRoot := CacheRoot()
	sum.CacheDir = cacheRoot

	// 1. User data files (config + voiceprints + .bak + sounds).
	counted := map[string]bool{}
	addFile := func(p string) {
		if p == "" {
			return
		}
		cp := filepath.Clean(p)
		if counted[cp] {
			return
		}
		counted[cp] = true
		if info, err := os.Stat(cp); err == nil && !info.IsDir() {
			sum.UserDataBytes += info.Size()
		}
	}
	addFile(configPath)
	addFile(configPath + ".bak")
	addFile(templatesPath)
	addFile(templatesPath + ".bak")
	if sum.ConfigDir != "" {
		sum.UserDataBytes += dirSizeBytes(filepath.Join(sum.ConfigDir, "sounds"))
	}
	mirror := voice.DefaultRoamingMirrorPath()
	sum.MirrorPath = mirror
	if mirror != "" {
		if info, err := os.Stat(mirror); err == nil && !info.IsDir() && info.Size() > 0 {
			sum.MirrorPresent = true
			addFile(mirror)
		}
	}

	if cacheRoot == "" {
		return sum
	}

	// 2. Long-term downloaded models (OTA neural model versions + SenseVoice dialect model).
	sum.ModelsBytes += dirSizeBytes(filepath.Join(cacheRoot, "models"))
	sum.ModelsBytes += dirSizeBytes(filepath.Join(cacheRoot, "voice-models"))

	// 3. Versioned runtime extraction caches (separate active dir vs stale older-hash dirs).
	for _, cat := range []string{"ocr", "neural", "voice-asr"} {
		parent := filepath.Join(cacheRoot, cat)
		keep := filepath.Base(activeDirFor(cat))
		if keep == "." || keep == "" {
			keep = newestHashSubdir(parent)
		}
		entries, err := os.ReadDir(parent)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 || !looksLikeHashDir(e.Name()) {
				continue
			}
			sz := dirSizeBytes(filepath.Join(parent, e.Name()))
			if keep != "" && equalFileName(e.Name(), keep) {
				sum.RuntimeCacheBytes += sz
			} else {
				sum.CleanableCacheBytes += sz
				sum.StaleDirCount++
			}
		}
	}

	// 4. Update download cache (old .part / installer helper folders).
	updatesDir := filepath.Join(cacheRoot, "updates")
	if entries, err := os.ReadDir(updatesDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			if looksLikeHashDir(name) || strings.HasPrefix(name, "apply-") {
				sum.CleanableCacheBytes += dirSizeBytes(filepath.Join(updatesDir, name))
				sum.StaleDirCount++
			}
		}
	}
	return sum
}

// CleanStaleCaches safely removes obsolete versioned runtime caches (ocr/neural/voice-asr
// other than active/newest) and temporary update caches. NEVER touches user config,
// voiceprints, or downloaded models.
func CleanStaleCaches() (int, int64) {
	cacheRoot := CacheRoot()
	if cacheRoot == "" {
		return 0, 0
	}
	totalDirs := 0
	var totalBytes int64
	for _, cat := range []string{"ocr", "neural", "voice-asr"} {
		parent := filepath.Join(cacheRoot, cat)
		keep := filepath.Base(activeDirFor(cat))
		if keep == "." {
			keep = ""
		}
		d, b := PruneStaleHashDirs(parent, keep, 0)
		totalDirs += d
		totalBytes += b
	}
	updatesDir := filepath.Join(cacheRoot, "updates")
	if entries, err := os.ReadDir(updatesDir); err == nil {
		for _, e := range entries {
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			if looksLikeHashDir(name) || strings.HasPrefix(name, "apply-") {
				p := filepath.Join(updatesDir, name)
				sz := dirSizeBytes(p)
				if err := os.RemoveAll(p); err == nil {
					totalDirs++
					totalBytes += sz
				}
			}
		}
	}
	return totalDirs, totalBytes
}

func newestHashSubdir(parent string) string {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return ""
	}
	var bestName string
	var bestTime time.Time
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 || !looksLikeHashDir(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if bestName == "" || info.ModTime().After(bestTime) {
			bestName = e.Name()
			bestTime = info.ModTime()
		}
	}
	return bestName
}

// FormatBytes formats a byte count into a clean human-readable MB/KB label.
func FormatBytes(n int64) string {
	if n <= 0 {
		return "0 KB"
	}
	if n < 1024*1024 {
		kb := float64(n) / 1024.0
		if kb < 1 {
			return "< 1 KB"
		}
		return fmt.Sprintf("%.0f KB", kb)
	}
	mb := float64(n) / (1024.0 * 1024.0)
	if mb >= 100 {
		return fmt.Sprintf("%.0f MB", mb)
	}
	return fmt.Sprintf("%.1f MB", mb)
}

// ---- Cross-Platform Personal Backup (.ntbackup.json) shared between Windows & Android ----

// BackupSubTimerData holds portable user preferences, stars, custom summons, aliases, and CD overrides.
// Hardware-local fields (window coordinates, mic device ID, Windows hotkeys) are intentionally excluded
// so backups import cleanly across different PCs and between Windows and Android!
type BackupSubTimerData struct {
	SelectedScroll       string                                  `json:"selectedScroll,omitempty"`
	LeadTimeEnabled      bool                                    `json:"leadTimeEnabled"`
	LeadTimeSeconds      float64                                 `json:"leadTimeSeconds,omitempty"`
	SummonSec            float64                                 `json:"summonSec,omitempty"`
	CustomSkill1Keywords []string                                `json:"customSkill1Keywords,omitempty"`
	CustomSkill2Keywords []string                                `json:"customSkill2Keywords,omitempty"`
	CustomScrollKeywords []string                                `json:"customScrollKeywords,omitempty"`
	CustomSummonKeywords []string                                `json:"customSummonKeywords,omitempty"`
	CustomResetKeywords  []string                                `json:"customResetKeywords,omitempty"`
	CustomSummons        []string                                `json:"customSummons,omitempty"`
	StarredScrolls       []string                                `json:"starredScrolls,omitempty"`
	StarredScrollsInit   bool                                    `json:"starredScrollsInit,omitempty"`
	StarredSummons       []string                                `json:"starredSummons,omitempty"`
	StarredSummonsInit   bool                                    `json:"starredSummonsInit,omitempty"`
	StarredNinjas        []string                                `json:"starredNinjas,omitempty"`
	NinjaOverrides       map[string]config.NinjaCooldownOverride  `json:"ninjaOverrides,omitempty"`
	ScrollOverrides      map[string]config.ScrollCooldownOverride `json:"scrollOverrides,omitempty"`
	SummonOverrides      map[string]config.SummonAliasOverride    `json:"summonOverrides,omitempty"`
}

// PersonalBackup is the self-contained, cross-platform backup file format (.ntbackup.json).
type PersonalBackup struct {
	Format         string                   `json:"format"`
	Version        int                      `json:"version"`
	ExportedAt     string                   `json:"exportedAt"`
	Platform       string                   `json:"platform"`
	VoiceTemplates []voice.AcousticTemplate `json:"voiceTemplates,omitempty"`
	SubTimer       BackupSubTimerData       `json:"subTimer"`
}

// BuildBackup creates a portable PersonalBackup snapshot from current sub-timer config and voiceprints.
func BuildBackup(st config.SubTimerConfig, templates *voice.TemplateStore) PersonalBackup {
	var tpls []voice.AcousticTemplate
	if templates != nil {
		raw := templates.List()
		tpls = make([]voice.AcousticTemplate, len(raw))
		for i, t := range raw {
			t.TargetKindName = t.TargetKind.Code()
			tpls[i] = t
		}
	}
	return PersonalBackup{
		Format:         BackupFormat,
		Version:        BackupVersion,
		ExportedAt:     time.Now().Format(time.RFC3339),
		Platform:       runtime.GOOS,
		VoiceTemplates: tpls,
		SubTimer: BackupSubTimerData{
			SelectedScroll:       st.SelectedScroll,
			LeadTimeEnabled:      st.LeadTimeEnabled,
			LeadTimeSeconds:      st.LeadTimeSeconds,
			SummonSec:            st.SummonSec,
			CustomSkill1Keywords: append([]string(nil), st.CustomSkill1Keywords...),
			CustomSkill2Keywords: append([]string(nil), st.CustomSkill2Keywords...),
			CustomScrollKeywords: append([]string(nil), st.CustomScrollKeywords...),
			CustomSummonKeywords: append([]string(nil), st.CustomSummonKeywords...),
			CustomResetKeywords:  append([]string(nil), st.CustomResetKeywords...),
			CustomSummons:        append([]string(nil), st.CustomSummons...),
			StarredScrolls:       append([]string(nil), st.StarredScrolls...),
			StarredScrollsInit:   st.StarredScrollsInit,
			StarredSummons:       append([]string(nil), st.StarredSummons...),
			StarredSummonsInit:   st.StarredSummonsInit,
			StarredNinjas:        append([]string(nil), st.StarredNinjas...),
			NinjaOverrides:       st.NinjaOverrides,
			ScrollOverrides:      st.ScrollOverrides,
			SummonOverrides:      st.SummonOverrides,
		},
	}
}

// MarshalBackup serializes a PersonalBackup as indented UTF-8 JSON.
func MarshalBackup(b PersonalBackup) ([]byte, error) {
	return json.MarshalIndent(b, "", "  ")
}

// ParseBackup parses and validates a cross-platform .ntbackup.json payload (or raw voice_templates.json).
func ParseBackup(raw []byte) (PersonalBackup, error) {
	var b PersonalBackup
	if err := json.Unmarshal(raw, &b); err == nil && b.Format == BackupFormat {
		return b, nil
	}
	// Also gracefully accept importing a bare voice_templates.json directly!
	if tpls, err := voice.ParseTemplatesJSON(raw); err == nil && len(tpls) > 0 {
		return PersonalBackup{
			Format:         BackupFormat,
			Version:        BackupVersion,
			VoiceTemplates: tpls,
		}, nil
	}
	return PersonalBackup{}, fmt.Errorf("无效的备份文件格式（请选择 .ntbackup.json 或 voice_templates.json）")
}

// MergeBackupIntoSubTimer merges portable backup settings into cur without disturbing
// machine-specific fields (window position, hotkeys, mic device, voice engine).
func MergeBackupIntoSubTimer(cur config.SubTimerConfig, b PersonalBackup) config.SubTimerConfig {
	next := cur
	s := b.SubTimer
	if s.SelectedScroll != "" {
		next.SelectedScroll = s.SelectedScroll
	}
	if s.SummonSec >= 1 && s.SummonSec <= 120 {
		next.SummonSec = s.SummonSec
	}
	if s.LeadTimeSeconds > 0 && s.LeadTimeSeconds <= 10 {
		next.LeadTimeEnabled = s.LeadTimeEnabled
		next.LeadTimeSeconds = s.LeadTimeSeconds
	}
	next.CustomSkill1Keywords = mergeUniqueStrings(next.CustomSkill1Keywords, s.CustomSkill1Keywords)
	next.CustomSkill2Keywords = mergeUniqueStrings(next.CustomSkill2Keywords, s.CustomSkill2Keywords)
	next.CustomScrollKeywords = mergeUniqueStrings(next.CustomScrollKeywords, s.CustomScrollKeywords)
	next.CustomSummonKeywords = mergeUniqueStrings(next.CustomSummonKeywords, s.CustomSummonKeywords)
	next.CustomResetKeywords = mergeUniqueStrings(next.CustomResetKeywords, s.CustomResetKeywords)
	next.CustomSummons = mergeUniqueStrings(next.CustomSummons, s.CustomSummons)
	if s.StarredScrollsInit || len(s.StarredScrolls) > 0 {
		next.StarredScrolls = mergeUniqueStrings(next.StarredScrolls, s.StarredScrolls)
		next.StarredScrollsInit = true
	}
	if s.StarredSummonsInit || len(s.StarredSummons) > 0 {
		next.StarredSummons = mergeUniqueStrings(next.StarredSummons, s.StarredSummons)
		next.StarredSummonsInit = true
	}
	if len(s.StarredNinjas) > 0 {
		next.StarredNinjas = mergeUniqueStrings(next.StarredNinjas, s.StarredNinjas)
	}
	if len(s.NinjaOverrides) > 0 {
		if next.NinjaOverrides == nil {
			next.NinjaOverrides = make(map[string]config.NinjaCooldownOverride, len(s.NinjaOverrides))
		}
		for k, v := range s.NinjaOverrides {
			next.NinjaOverrides[k] = v
		}
	}
	if len(s.ScrollOverrides) > 0 {
		if next.ScrollOverrides == nil {
			next.ScrollOverrides = make(map[string]config.ScrollCooldownOverride, len(s.ScrollOverrides))
		}
		for k, v := range s.ScrollOverrides {
			next.ScrollOverrides[k] = v
		}
	}
	if len(s.SummonOverrides) > 0 {
		if next.SummonOverrides == nil {
			next.SummonOverrides = make(map[string]config.SummonAliasOverride, len(s.SummonOverrides))
		}
		for k, v := range s.SummonOverrides {
			next.SummonOverrides[k] = v
		}
	}
	return next
}

func mergeUniqueStrings(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, item := range list {
			t := strings.TrimSpace(item)
			if t == "" {
				continue
			}
			key := strings.ToLower(t)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, t)
		}
	}
	return out
}
