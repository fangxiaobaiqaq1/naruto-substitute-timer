package voice

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	acousticSampleRate      = 16000
	acousticFrameLen        = 400 // 25 ms
	acousticHopLen          = 160 // 10 ms
	acousticFFTSize         = 512
	acousticMelBins         = 26
	acousticMFCCDim         = 13  // c1..c13 (drop c0 volume)
	acousticFeatDim         = 26  // 13 MFCC + 13 delta-MFCC
	acousticMinFrames       = 8   // 80 ms
	acousticMaxFrames       = 220 // 2.2 s
	CurrentTemplateSchema   = 3   // v3 envelope: raw PCM16-gzip audio master + regenerable features + cross-platform kind name
	CurrentFeatureVersion   = 2   // v2 features: GTCRN + 42 dB dynamic-range clamped 26D MFCC+Delta
	maxRawMasterAudioSample = acousticSampleRate * 3
)

// CommandKindCode returns the cross-platform string identifier shared by Windows Go
// and Android Kotlin backups/templates (e.g. "SKILL1", "SCROLL_NAMED", "SUMMON").
func (k CommandKind) Code() string {
	switch k {
	case CommandSkill1:
		return "SKILL1"
	case CommandSkill2:
		return "SKILL2"
	case CommandScroll:
		return "SCROLL"
	case CommandScrollNamed:
		return "SCROLL_NAMED"
	case CommandSummon:
		return "SUMMON"
	case CommandReset:
		return "RESET"
	default:
		return "NONE"
	}
}

// ParseCommandKindCode parses either Android string codes ("SUMMON") or Go numeric strings ("5").
func ParseCommandKindCode(code string) CommandKind {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "SKILL1", "1":
		return CommandSkill1
	case "SKILL2", "2":
		return CommandSkill2
	case "SCROLL", "3":
		return CommandScroll
	case "SCROLL_NAMED", "4":
		return CommandScrollNamed
	case "SUMMON", "5":
		return CommandSummon
	case "RESET", "6":
		return CommandReset
	default:
		return CommandNone
	}
}

// AcousticTemplate stores one user-recorded personal word-voiceprint:
//   - Immutable source master: RawPcm16Gz (trimmed 16 kHz mono int16 PCM, gzip+base64, ~15-22 KB)
//     so future denoiser or feature-extractor upgrades silently re-extract features with ZERO re-recording.
//   - Regenerable feature cache: Features (GTCRN-denoised, 42 dB dynamic-range clamped, utterance-CMVN
//     13-MFCC + 13-delta-MFCC frames, L2-normalized per frame) for < 2 ms Sakoe-Chiba Cosine-DTW.
//   - ScrollName doubles as the per-item sub-key: scroll shortName for CommandScrollNamed (e.g. "霸体"),
//     or summon name for CommandSummon (e.g. "螃蟹", "熊猫", "" for generic "通灵").
type AcousticTemplate struct {
	ID             string      `json:"id"`
	Version        int         `json:"version,omitempty"`        // feature version (CurrentFeatureVersion = 2)
	TargetKind     CommandKind `json:"targetKind"`               // numeric Go enum
	TargetKindName string      `json:"targetKindName,omitempty"` // cross-platform string enum for Windows<->Android
	ScrollName     string      `json:"scrollName,omitempty"`     // item sub-key (scroll shortName or summon name)
	Label          string      `json:"label"`
	HeardText      string      `json:"heardText,omitempty"`
	NumFrames      int         `json:"numFrames"`
	Dim            int         `json:"dim"`
	Features       []float32   `json:"features"`
	RawPcm16Gz     string      `json:"rawPcm16Gz,omitempty"`    // base64(gzip(int16 LE 16kHz mono)) raw pre-denoiser audio
	RawSampleRate  int         `json:"rawSampleRate,omitempty"` // 16000
	CreatedAt      string      `json:"createdAt"`
}

// TemplateFileEnvelope is the schema v3 on-disk wrapper (also used inside cross-platform backups).
type TemplateFileEnvelope struct {
	SchemaVersion  int                `json:"schemaVersion"`
	FeatureVersion int                `json:"featureVersion"`
	UpdatedAt      string             `json:"updatedAt"`
	Templates      []AcousticTemplate `json:"templates"`
}

// UnmarshalJSON accepts both Go numeric targetKind and Android string targetKind seamlessly.
func (t *AcousticTemplate) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID             string          `json:"id"`
		Version        int             `json:"version"`
		TargetKind     json.RawMessage `json:"targetKind"`
		TargetKindName string          `json:"targetKindName"`
		ScrollName     string          `json:"scrollName"`
		Label          string          `json:"label"`
		HeardText      string          `json:"heardText"`
		NumFrames      int             `json:"numFrames"`
		Dim            int             `json:"dim"`
		Features       []float32       `json:"features"`
		RawPcm16Gz     string          `json:"rawPcm16Gz"`
		RawSampleRate  int             `json:"rawSampleRate"`
		CreatedAt      string          `json:"createdAt"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	kind := CommandNone
	if raw.TargetKindName != "" {
		kind = ParseCommandKindCode(raw.TargetKindName)
	}
	if kind == CommandNone && len(raw.TargetKind) > 0 {
		var num int
		if err := json.Unmarshal(raw.TargetKind, &num); err == nil && num > 0 {
			kind = CommandKind(num)
		} else {
			var str string
			if err := json.Unmarshal(raw.TargetKind, &str); err == nil {
				kind = ParseCommandKindCode(str)
			}
		}
	}
	*t = AcousticTemplate{
		ID:             raw.ID,
		Version:        raw.Version,
		TargetKind:     kind,
		TargetKindName: kind.Code(),
		ScrollName:     raw.ScrollName,
		Label:          raw.Label,
		HeardText:      raw.HeardText,
		NumFrames:      raw.NumFrames,
		Dim:            raw.Dim,
		Features:       raw.Features,
		RawPcm16Gz:     raw.RawPcm16Gz,
		RawSampleRate:  raw.RawSampleRate,
		CreatedAt:      raw.CreatedAt,
	}
	return nil
}

// AcousticMatch is the winning result of matching a spoken VAD clip against
// user-recorded personal word-voiceprint templates.
type AcousticMatch struct {
	Template   AcousticTemplate
	Command    Command
	Similarity float64 // effective normalized cosine similarity in [-1, 1]
	RawBestSim float64 // best single-sample cosine similarity
	SampleHits int     // how many recorded samples for this target confirmed the match
	Margin     float64 // gap over best competing action (1.0 if no competing action)
}

// AcousticScoreReport exposes both accepted hits and near-miss scores for live
// calibration testing ("现场测分").
type AcousticScoreReport struct {
	Matched     bool
	Match       AcousticMatch
	TopLabel    string
	TopSim      float64
	RunnerUpSim float64
}

// TemplateStore holds thread-safe personal acoustic voiceprints persisted atomically
// with .bak rolling disaster recovery and optional roaming shadow mirror (for portable Windows updates).
type TemplateStore struct {
	mu            sync.RWMutex
	path          string
	mirrorPath    string
	recoveredFrom string
	templates     []AcousticTemplate
}

// DefaultRoamingMirrorPath returns the per-user roaming shadow backup path used on Windows
// portable installs so extracting a new portable ZIP into a new folder automatically inherits voiceprints.
func DefaultRoamingMirrorPath() string {
	cfgRoot, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(cfgRoot) == "" {
		return ""
	}
	return filepath.Join(cfgRoot, "NarutoTimer", "voice_templates.mirror.json")
}

// NewTemplateStore creates or loads a TemplateStore from path (if non-empty).
// On Windows portable installs (where path is outside %APPDATA%\NarutoTimer), it also
// enables a roaming shadow mirror for automatic cross-folder recovery.
func NewTemplateStore(path string) *TemplateStore {
	s := &TemplateStore{path: path}
	if strings.TrimSpace(path) != "" {
		if runtime.GOOS == "windows" {
			mirror := DefaultRoamingMirrorPath()
			if mirror != "" && !sameCleanPath(filepath.Dir(path), filepath.Dir(mirror)) {
				s.mirrorPath = mirror
			}
		}
		_ = s.Load()
	}
	return s
}

// NewTemplateStoreWithMirror creates a TemplateStore with an explicit shadow mirror path (useful for tests).
func NewTemplateStoreWithMirror(path, mirrorPath string) *TemplateStore {
	s := &TemplateStore{path: path, mirrorPath: mirrorPath}
	if strings.TrimSpace(path) != "" {
		_ = s.Load()
	}
	return s
}

func sameCleanPath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func (s *TemplateStore) Path() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.path
}

func (s *TemplateStore) MirrorPath() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mirrorPath
}

// RecoveredFrom reports non-empty ("bak" or "mirror") when Load() automatically recovered
// templates from a backup or portable roaming mirror.
func (s *TemplateStore) RecoveredFrom() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.recoveredFrom
}

func (s *TemplateStore) Count() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.templates)
}

// RawMasterCount returns how many templates carry an embedded pre-denoiser raw audio master
// that can be silently re-extracted across future algorithm updates.
func (s *TemplateStore) RawMasterCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, t := range s.templates {
		if strings.TrimSpace(t.RawPcm16Gz) != "" {
			n++
		}
	}
	return n
}

// CountForTarget returns how many samples are recorded for one specific (kind, itemKey) target.
func (s *TemplateStore) CountForTarget(kind CommandKind, itemKey string) int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, t := range s.templates {
		if t.TargetKind == kind && t.ScrollName == itemKey {
			n++
		}
	}
	return n
}

func (s *TemplateStore) List() []AcousticTemplate {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AcousticTemplate, len(s.templates))
	copy(out, s.templates)
	return out
}

// ParseTemplatesJSON decodes both v3 envelope JSON and legacy v1/v2 flat array JSON.
func ParseTemplatesJSON(raw []byte) ([]AcousticTemplate, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty voice_templates file")
	}
	var list []AcousticTemplate
	if trimmed[0] == '{' {
		var env TemplateFileEnvelope
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return nil, err
		}
		list = env.Templates
	} else {
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, err
		}
	}
	valid := make([]AcousticTemplate, 0, len(list))
	for _, t := range list {
		if t.TargetKind == CommandNone {
			continue
		}
		t.TargetKindName = t.TargetKind.Code()
		hasFeatures := t.NumFrames >= acousticMinFrames && t.Dim == acousticFeatDim && len(t.Features) == t.NumFrames*t.Dim
		hasRaw := strings.TrimSpace(t.RawPcm16Gz) != ""
		if hasFeatures || hasRaw {
			if t.ID == "" {
				t.ID = fmt.Sprintf("tpl_%d", time.Now().UnixNano())
			}
			valid = append(valid, t)
		}
	}
	return valid, nil
}

// MarshalEnvelopeJSON serializes templates in the cross-platform schema v3 envelope format.
func MarshalEnvelopeJSON(templates []AcousticTemplate) ([]byte, error) {
	normalized := make([]AcousticTemplate, len(templates))
	for i, t := range templates {
		t.TargetKindName = t.TargetKind.Code()
		normalized[i] = t
	}
	env := TemplateFileEnvelope{
		SchemaVersion:  CurrentTemplateSchema,
		FeatureVersion: CurrentFeatureVersion,
		UpdatedAt:      time.Now().Format(time.RFC3339),
		Templates:      normalized,
	}
	return json.Marshal(env)
}

func (s *TemplateStore) Load() error {
	if s == nil || strings.TrimSpace(s.path) == "" {
		return nil
	}
	tryRead := func(p string) ([]AcousticTemplate, bool, error) {
		raw, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, false, nil
			}
			return nil, true, err
		}
		list, err := ParseTemplatesJSON(raw)
		if err != nil {
			return nil, true, err
		}
		return list, true, nil
	}

	// 1. Try primary path.
	list, existed, err := tryRead(s.path)
	if err == nil && existed {
		s.mu.Lock()
		s.templates = list
		s.recoveredFrom = ""
		s.mu.Unlock()
		return nil
	}

	// If primary file existed but was corrupted/truncated, quarantine it rather than overwriting it!
	if existed && err != nil {
		quarantine := fmt.Sprintf("%s.corrupt-%d", s.path, time.Now().Unix())
		_ = os.Rename(s.path, quarantine)
	}

	// 2. Fallback to rolling .bak and portable roaming mirror, preferring whichever valid backup
	// holds the fresher snapshot (more templates / newer timestamp) so zero recent recordings are lost.
	bakList, bakExisted, bakErr := tryRead(s.path + ".bak")
	bakValid := bakErr == nil && bakExisted && len(bakList) > 0
	var mirList []AcousticTemplate
	mirValid := false
	if s.mirrorPath != "" {
		if ml, me, merr := tryRead(s.mirrorPath); merr == nil && me && len(ml) > 0 {
			mirList = ml
			mirValid = true
		}
	}
	if bakValid || mirValid {
		chosen := bakList
		source := "bak"
		if mirValid && (!bakValid || len(mirList) > len(bakList)) {
			chosen = mirList
			source = "mirror"
		}
		s.mu.Lock()
		s.templates = chosen
		s.recoveredFrom = source
		s.mu.Unlock()
		_ = s.Save()
		return nil
	}

	if err != nil {
		return err
	}
	return nil
}

func atomicWriteFileSafe(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp-%d", path, time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	var lastErr error
	for attempt := 0; attempt < 6; attempt++ {
		if err := os.Rename(tmp, path); err == nil {
			return nil
		} else {
			lastErr = err
		}
		time.Sleep(time.Duration(25*(attempt+1)) * time.Millisecond)
	}
	_ = os.Remove(tmp)
	return lastErr
}

func (s *TemplateStore) Save() error {
	if s == nil || strings.TrimSpace(s.path) == "" {
		return nil
	}
	s.mu.RLock()
	snap := make([]AcousticTemplate, len(s.templates))
	copy(snap, s.templates)
	path := s.path
	mirror := s.mirrorPath
	s.mu.RUnlock()

	data, err := MarshalEnvelopeJSON(snap)
	if err != nil {
		return err
	}

	// 1. Atomically replace primary file (old primary remains intact if tmp write crashes).
	if err := atomicWriteFileSafe(path, data); err != nil {
		return err
	}
	// 2. Immediately sync rolling .bak to the latest verified snapshot (zero one-save lag!).
	_ = atomicWriteFileSafe(path+".bak", data)
	// 3. Sync portable roaming mirror when configured.
	if mirror != "" && !sameCleanPath(mirror, path) {
		_ = atomicWriteFileSafe(mirror, data)
	}
	return nil
}

// EncodeRawAudioPCM16Gz trims excess outer silence from a 16 kHz speech clip and
// encodes it as base64(gzip(int16 LE)) (~15-22 KB per 1s spoken word).
func EncodeRawAudioPCM16Gz(samples []float32) string {
	if len(samples) < acousticFrameLen {
		return ""
	}
	trimmed := trimAudioMaster(samples)
	if len(trimmed) < acousticFrameLen {
		return ""
	}
	if len(trimmed) > maxRawMasterAudioSample {
		trimmed = trimmed[:maxRawMasterAudioSample]
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return ""
	}
	pcm := make([]byte, len(trimmed)*2)
	for i, v := range trimmed {
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		s16 := int16(math.Round(float64(v) * 32767.0))
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(s16))
	}
	if _, err := gz.Write(pcm); err != nil {
		_ = gz.Close()
		return ""
	}
	if err := gz.Close(); err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// DecodeRawAudioPCM16Gz decodes a stored raw audio master back into 16 kHz float32 PCM.
func DecodeRawAudioPCM16Gz(encoded string) ([]float32, error) {
	encoded = strings.TrimSpace(encoded)
	if encoded == "" {
		return nil, fmt.Errorf("empty raw audio master")
	}
	gzBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	pcm, err := io.ReadAll(io.LimitReader(gz, int64(maxRawMasterAudioSample*2+1024)))
	if err != nil {
		return nil, err
	}
	n := len(pcm) / 2
	if n < acousticFrameLen {
		return nil, fmt.Errorf("decoded audio too short (%d samples)", n)
	}
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		s16 := int16(binary.LittleEndian.Uint16(pcm[i*2:]))
		out[i] = float32(s16) / 32768.0
	}
	return out, nil
}

func trimAudioMaster(samples []float32) []float32 {
	const win = 160 // 10 ms
	n := len(samples)
	if n <= win*4 {
		return samples
	}
	peak := float32(0)
	for _, s := range samples {
		if a := float32(math.Abs(float64(s))); a > peak {
			peak = a
		}
	}
	if peak < 1e-4 {
		return samples
	}
	thr := peak * 0.04
	if thr < 0.0025 {
		thr = 0.0025
	}
	start := 0
	for i := 0; i < n; i += win {
		end := i + win
		if end > n {
			end = n
		}
		wPeak := float32(0)
		for _, s := range samples[i:end] {
			if a := float32(math.Abs(float64(s))); a > wPeak {
				wPeak = a
			}
		}
		if wPeak >= thr {
			start = i
			break
		}
	}
	endPos := n
	for i := n; i > start; i -= win {
		lo := i - win
		if lo < start {
			lo = start
		}
		wPeak := float32(0)
		for _, s := range samples[lo:i] {
			if a := float32(math.Abs(float64(s))); a > wPeak {
				wPeak = a
			}
		}
		if wPeak >= thr {
			endPos = i
			break
		}
	}
	// Preserve 120 ms natural onset/tail padding for future denoisers.
	pad := 1920
	start -= pad
	if start < 0 {
		start = 0
	}
	endPos += pad
	if endPos > n {
		endPos = n
	}
	if endPos-start < acousticFrameLen {
		return samples
	}
	return samples[start:endPos]
}

// AddFromSamples extracts MFCC+delta CMVN features from a 16 kHz speech clip and
// appends it as a personal voiceprint template for (kind, itemKey, label).
func (s *TemplateStore) AddFromSamples(samples []float32, kind CommandKind, scrollName, label, heardText string) (AcousticTemplate, error) {
	return s.AddFromSamplesWithRaw(samples, samples, kind, scrollName, label, heardText)
}

// AddFromSamplesWithRaw saves the pre-denoiser rawSamples as an immutable audio master
// (for zero-re-record future upgrades) while extracting current v2 features from denoisedSamples.
func (s *TemplateStore) AddFromSamplesWithRaw(rawSamples, denoisedSamples []float32, kind CommandKind, itemKey, label, heardText string) (AcousticTemplate, error) {
	if len(denoisedSamples) == 0 {
		denoisedSamples = rawSamples
	}
	feats, nFrames, err := ExtractAcousticFeatures(denoisedSamples)
	if err != nil {
		return AcousticTemplate{}, err
	}
	if label == "" {
		if itemKey != "" {
			label = itemKey
		} else {
			label = kind.String()
		}
	}
	rawEnc := ""
	rawSR := 0
	if len(rawSamples) >= acousticFrameLen {
		rawEnc = EncodeRawAudioPCM16Gz(rawSamples)
		if rawEnc != "" {
			rawSR = acousticSampleRate
		}
	}
	tpl := AcousticTemplate{
		ID:             fmt.Sprintf("tpl_%d", time.Now().UnixNano()),
		Version:        CurrentFeatureVersion,
		TargetKind:     kind,
		TargetKindName: kind.Code(),
		ScrollName:     itemKey,
		Label:          label,
		HeardText:      strings.TrimSpace(heardText),
		NumFrames:      nFrames,
		Dim:            acousticFeatDim,
		Features:       feats,
		RawPcm16Gz:     rawEnc,
		RawSampleRate:  rawSR,
		CreatedAt:      time.Now().Format("2006-01-02 15:04:05"),
	}
	s.mu.Lock()
	// Keep up to 5 most-recent multi-speed/multi-tone recordings per (kind, itemKey).
	sameCount := 0
	for _, existing := range s.templates {
		if existing.TargetKind == kind && existing.ScrollName == itemKey {
			sameCount++
		}
	}
	if sameCount >= 5 {
		for i, existing := range s.templates {
			if existing.TargetKind == kind && existing.ScrollName == itemKey {
				s.templates = append(s.templates[:i], s.templates[i+1:]...)
				break
			}
		}
	}
	s.templates = append(s.templates, tpl)
	s.mu.Unlock()
	_ = s.Save()
	return tpl, nil
}

// MigrateFeatures silently re-extracts features from stored raw audio masters whenever a
// template's Version < CurrentFeatureVersion or its feature vector is missing.
func (s *TemplateStore) MigrateFeatures(enhance func([]float32) []float32) int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	snap := make([]AcousticTemplate, len(s.templates))
	copy(snap, s.templates)
	s.mu.RUnlock()

	type updated struct {
		id      string
		feats   []float32
		nFrames int
	}
	var fixes []updated
	for _, t := range snap {
		needs := t.Version < CurrentFeatureVersion || t.NumFrames < acousticMinFrames || t.Dim != acousticFeatDim || len(t.Features) != t.NumFrames*t.Dim
		if !needs || strings.TrimSpace(t.RawPcm16Gz) == "" {
			continue
		}
		raw, err := DecodeRawAudioPCM16Gz(t.RawPcm16Gz)
		if err != nil {
			continue
		}
		proc := raw
		if enhance != nil {
			proc = enhance(raw)
		}
		feats, nf, err := ExtractAcousticFeatures(proc)
		if err != nil {
			continue
		}
		fixes = append(fixes, updated{id: t.ID, feats: feats, nFrames: nf})
	}
	if len(fixes) == 0 {
		return 0
	}
	fixMap := make(map[string]updated, len(fixes))
	for _, fx := range fixes {
		fixMap[fx.id] = fx
	}
	s.mu.Lock()
	migrated := 0
	for i := range s.templates {
		if fx, ok := fixMap[s.templates[i].ID]; ok {
			s.templates[i].Features = fx.feats
			s.templates[i].NumFrames = fx.nFrames
			s.templates[i].Dim = acousticFeatDim
			s.templates[i].Version = CurrentFeatureVersion
			s.templates[i].TargetKindName = s.templates[i].TargetKind.Code()
			migrated++
		}
	}
	s.mu.Unlock()
	if migrated > 0 {
		_ = s.Save()
	}
	return migrated
}

// MergeTemplates imports templates from a cross-platform backup without losing existing ones,
// deduplicating by ID and capping each (kind, itemKey) target at 5 samples.
func (s *TemplateStore) MergeTemplates(incoming []AcousticTemplate, enhance func([]float32) []float32) int {
	if s == nil || len(incoming) == 0 {
		return 0
	}
	s.mu.Lock()
	existingID := make(map[string]bool, len(s.templates))
	for _, t := range s.templates {
		if t.ID != "" {
			existingID[t.ID] = true
		}
	}
	added := 0
	for _, t := range incoming {
		if t.TargetKind == CommandNone {
			continue
		}
		t.TargetKindName = t.TargetKind.Code()
		if t.ID != "" && existingID[t.ID] {
			continue
		}
		hasFeats := t.NumFrames >= acousticMinFrames && t.Dim == acousticFeatDim && len(t.Features) == t.NumFrames*t.Dim
		if (!hasFeats || t.Version < CurrentFeatureVersion) && strings.TrimSpace(t.RawPcm16Gz) != "" {
			if raw, err := DecodeRawAudioPCM16Gz(t.RawPcm16Gz); err == nil {
				proc := raw
				if enhance != nil {
					proc = enhance(raw)
				}
				if feats, nf, err := ExtractAcousticFeatures(proc); err == nil {
					t.Features = feats
					t.NumFrames = nf
					t.Dim = acousticFeatDim
					t.Version = CurrentFeatureVersion
					hasFeats = true
				}
			}
		}
		if !hasFeats {
			continue
		}
		if t.ID == "" {
			t.ID = fmt.Sprintf("tpl_%d", time.Now().UnixNano())
		}
		sameCount := 0
		for _, cur := range s.templates {
			if cur.TargetKind == t.TargetKind && cur.ScrollName == t.ScrollName {
				sameCount++
			}
		}
		if sameCount >= 5 {
			for i, cur := range s.templates {
				if cur.TargetKind == t.TargetKind && cur.ScrollName == t.ScrollName {
					s.templates = append(s.templates[:i], s.templates[i+1:]...)
					break
				}
			}
		}
		s.templates = append(s.templates, t)
		existingID[t.ID] = true
		added++
	}
	s.mu.Unlock()
	if added > 0 {
		_ = s.Save()
	}
	return added
}

// RemoveTarget deletes all recorded voiceprint samples for one specific target (kind, scrollName).
func (s *TemplateStore) RemoveTarget(kind CommandKind, scrollName string) int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	kept := s.templates[:0]
	removed := 0
	for _, t := range s.templates {
		if t.TargetKind == kind && t.ScrollName == scrollName {
			removed++
			continue
		}
		kept = append(kept, t)
	}
	s.templates = kept
	s.mu.Unlock()
	if removed > 0 {
		_ = s.Save()
	}
	return removed
}

func (s *TemplateStore) Remove(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	found := false
	for i, t := range s.templates {
		if t.ID == id {
			s.templates = append(s.templates[:i], s.templates[i+1:]...)
			found = true
			break
		}
	}
	s.mu.Unlock()
	if found {
		_ = s.Save()
	}
	return found
}

func (s *TemplateStore) ClearAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.templates = nil
	s.mu.Unlock()
	_ = s.Save()
}

// Match compares a 16 kHz VAD speech segment against all stored personal voiceprint
// templates using Sakoe-Chiba Cosine-DTW with multi-sample consensus confirmation.
func (s *TemplateStore) Match(samples []float32, minSim float64) (AcousticMatch, bool) {
	rep := s.MatchDetailed(samples, minSim)
	return rep.Match, rep.Matched
}

// MatchDetailed runs multi-sample Sakoe-Chiba Cosine-DTW and returns full top-1/runner-up
// diagnostics for both live triggering and interactive calibration testing.
func (s *TemplateStore) MatchDetailed(samples []float32, minSim float64) AcousticScoreReport {
	if s == nil {
		return AcousticScoreReport{}
	}
	s.mu.RLock()
	if len(s.templates) == 0 {
		s.mu.RUnlock()
		return AcousticScoreReport{}
	}
	tpls := make([]AcousticTemplate, len(s.templates))
	copy(tpls, s.templates)
	s.mu.RUnlock()

	if minSim <= 0 {
		minSim = 0.66
	}
	qFeats, qFrames, err := ExtractAcousticFeatures(samples)
	if err != nil {
		return AcousticScoreReport{}
	}

	type targetKey struct {
		kind   CommandKind
		scroll string
	}
	type targetAgg struct {
		bestTpl   AcousticTemplate
		bestSim   float64
		secondSim float64
		nearHits  int
	}
	aggByTarget := make(map[targetKey]*targetAgg, len(tpls))

	for _, t := range tpls {
		if t.NumFrames < acousticMinFrames || t.Dim != acousticFeatDim {
			continue
		}
		ratio := float64(qFrames) / float64(t.NumFrames)
		if ratio < 0.48 || ratio > 2.10 {
			continue
		}
		sim := cosineDTWSimilarity(qFeats, qFrames, t.Features, t.NumFrames, acousticFeatDim)
		key := targetKey{kind: t.TargetKind, scroll: t.ScrollName}
		ag, ok := aggByTarget[key]
		if !ok {
			ag = &targetAgg{bestSim: -2, secondSim: -2}
			aggByTarget[key] = ag
		}
		if sim >= minSim-0.08 {
			ag.nearHits++
		}
		if sim > ag.bestSim {
			ag.secondSim = ag.bestSim
			ag.bestSim = sim
			ag.bestTpl = t
		} else if sim > ag.secondSim {
			ag.secondSim = sim
		}
	}

	if len(aggByTarget) == 0 {
		return AcousticScoreReport{}
	}

	// Group competing runner-up margin by effective action:
	// all summons ("通灵", "螃蟹", "熊猫", "猿魔", ...) share the exact same fixed 20s summon action,
	// so similar summon voiceprints never suppress each other's margin!
	effectiveActionKey := func(kind CommandKind, itemKey string) targetKey {
		if kind == CommandScrollNamed {
			return targetKey{kind: kind, scroll: itemKey}
		}
		return targetKey{kind: kind}
	}

	bestByAction := make(map[targetKey]AcousticMatch, len(aggByTarget))
	for _, ag := range aggByTarget {
		effSim := ag.bestSim
		// Multi-sample cluster confirmation bonus: when >= 2 recorded variations of the same
		// word agree, reward consistency slightly (+0.025, capped at 0.995) without penalizing
		// speed/pitch spread across samples.
		if ag.nearHits >= 2 && ag.secondSim >= minSim-0.08 {
			effSim = math.Min(0.995, ag.bestSim+0.025)
		}
		cmdScroll := ""
		if ag.bestTpl.TargetKind == CommandScrollNamed {
			cmdScroll = ag.bestTpl.ScrollName
		}
		cand := AcousticMatch{
			Template: ag.bestTpl,
			Command: Command{
				Kind:          ag.bestTpl.TargetKind,
				ScrollName:    cmdScroll,
				MatchedPhrase: ag.bestTpl.Label + "(词声纹)",
			},
			Similarity: effSim,
			RawBestSim: ag.bestSim,
			SampleHits: ag.nearHits,
		}
		actKey := effectiveActionKey(ag.bestTpl.TargetKind, ag.bestTpl.ScrollName)
		if prev, exists := bestByAction[actKey]; !exists || cand.Similarity > prev.Similarity {
			bestByAction[actKey] = cand
		}
	}

	var best, second AcousticMatch
	best.Similarity = -2
	second.Similarity = -2
	for _, cand := range bestByAction {
		if cand.Similarity > best.Similarity {
			second = best
			best = cand
		} else if cand.Similarity > second.Similarity {
			second = cand
		}
	}

	report := AcousticScoreReport{
		TopLabel:    best.Template.Label,
		TopSim:      best.Similarity,
		RunnerUpSim: second.Similarity,
	}

	// Short 1-syllable templates (< 22 frames, e.g. "散") require a stricter floor (0.72)
	// while multi-syllable words ("霸体"/"一技能"/"通灵") accept 0.66 (empirically 0.68..0.995
	// even at SNR 6 dB vs max negative 0.542).
	reqSim := minSim
	if best.Template.NumFrames < 22 && reqSim < 0.72 {
		reqSim = 0.72
	}
	if best.Similarity < reqSim {
		return report
	}

	margin := 1.0
	if second.Similarity > -1.5 {
		margin = best.Similarity - second.Similarity
		if margin < 0.05 {
			return report
		}
	}
	best.Margin = margin
	report.Matched = true
	report.Match = best
	return report
}

// ---- Pure-Go DSP: Pre-emphasis -> Hann -> Radix-2 FFT -> 26-Mel -> 13-MFCC + 13-Delta -> CMVN ----

var (
	dspInitOnce sync.Once
	hannWin     [acousticFrameLen]float64
	melFilters  [acousticMelBins][]melWeight
	dctMatrix   [acousticMFCCDim][acousticMelBins]float64
)

type melWeight struct {
	bin int
	w   float64
}

func initDSP() {
	dspInitOnce.Do(func() {
		for i := 0; i < acousticFrameLen; i++ {
			hannWin[i] = 0.5 - 0.5*math.Cos(2.0*math.Pi*float64(i)/float64(acousticFrameLen-1))
		}
		hzToMel := func(hz float64) float64 { return 2595.0 * math.Log10(1.0+hz/700.0) }
		melToHz := func(m float64) float64 { return 700.0 * (math.Pow(10.0, m/2595.0) - 1.0) }

		lowMel := hzToMel(80.0)
		highMel := hzToMel(7600.0)
		var binPts [acousticMelBins + 2]int
		for i := 0; i < acousticMelBins+2; i++ {
			mel := lowMel + (highMel-lowMel)*float64(i)/float64(acousticMelBins+1)
			hz := melToHz(mel)
			b := int(math.Floor(float64(acousticFFTSize+1) * hz / float64(acousticSampleRate)))
			if b < 0 {
				b = 0
			}
			if b > acousticFFTSize/2 {
				b = acousticFFTSize / 2
			}
			binPts[i] = b
		}
		for m := 0; m < acousticMelBins; m++ {
			left, center, right := binPts[m], binPts[m+1], binPts[m+2]
			if center <= left {
				center = left + 1
			}
			if right <= center {
				right = center + 1
			}
			var ws []melWeight
			for k := left; k <= right && k <= acousticFFTSize/2; k++ {
				var w float64
				if k < center {
					w = float64(k-left) / float64(center-left)
				} else {
					w = float64(right-k) / float64(right-center)
				}
				if w > 0 {
					ws = append(ws, melWeight{bin: k, w: w})
				}
			}
			melFilters[m] = ws
		}
		scale := math.Sqrt(2.0 / float64(acousticMelBins))
		for c := 0; c < acousticMFCCDim; c++ {
			k := float64(c + 1) // skip c0 energy
			for m := 0; m < acousticMelBins; m++ {
				dctMatrix[c][m] = scale * math.Cos(math.Pi*k*(float64(m)+0.5)/float64(acousticMelBins))
			}
		}
	})
}

// ExtractAcousticFeatures trims leading/trailing silence from a 16 kHz clip and computes
// utterance-CMVN, frame-L2-normalized [numFrames * 26] features (13 MFCC + 13 delta-MFCC).
func ExtractAcousticFeatures(samples []float32) ([]float32, int, error) {
	initDSP()
	trimmed := trimSpeechEndpoints(samples)
	if len(trimmed) < acousticFrameLen+acousticHopLen*acousticMinFrames {
		return nil, 0, fmt.Errorf("语音过短（请清晰读出指令，约 0.2~1.5 秒）")
	}

	numFrames := 1 + (len(trimmed)-acousticFrameLen)/acousticHopLen
	if numFrames < acousticMinFrames {
		return nil, 0, fmt.Errorf("有效语音帧不足（%d 帧）", numFrames)
	}
	if numFrames > acousticMaxFrames {
		numFrames = acousticMaxFrames
	}

	logMelFrames := make([][acousticMelBins]float64, numFrames)
	peakLogMel := -1e9
	var re, im [acousticFFTSize]float64

	for f := 0; f < numFrames; f++ {
		start := f * acousticHopLen
		for i := 0; i < acousticFFTSize; i++ {
			re[i] = 0
			im[i] = 0
		}
		prev := float64(0)
		if start > 0 {
			prev = float64(trimmed[start-1])
		}
		for i := 0; i < acousticFrameLen; i++ {
			cur := float64(trimmed[start+i])
			re[i] = (cur - 0.97*prev) * hannWin[i]
			prev = cur
		}
		fft512(&re, &im)

		for m := 0; m < acousticMelBins; m++ {
			e := 1e-10
			for _, mw := range melFilters[m] {
				r, ii := re[mw.bin], im[mw.bin]
				e += (r*r + ii*ii) * mw.w
			}
			lm := math.Log(e)
			logMelFrames[f][m] = lm
			if lm > peakLogMel {
				peakLogMel = lm
			}
		}
	}

	// Whisper-style 42 dB dynamic-range floor clamping (ln(1e-4) ≈ -9.21):
	// prevents quiet stop-consonant closures (e.g. "霸 [stop] 体") from swinging between
	// -23 (quiet room) and -9 (noisy game BGM) and destabilizing utterance CMVN.
	floorLogMel := peakLogMel - 9.5
	static := make([][acousticMFCCDim]float64, numFrames)
	for f := 0; f < numFrames; f++ {
		for m := 0; m < acousticMelBins; m++ {
			if logMelFrames[f][m] < floorLogMel {
				logMelFrames[f][m] = floorLogMel
			}
		}
		for c := 0; c < acousticMFCCDim; c++ {
			sum := 0.0
			for m := 0; m < acousticMelBins; m++ {
				sum += dctMatrix[c][m] * logMelFrames[f][m]
			}
			static[f][c] = sum
		}
	}

	// Build 26-dim (13 static + 13 delta over +/-2 frames) and apply utterance CMVN.
	raw := make([]float64, numFrames*acousticFeatDim)
	var mean, sq [acousticFeatDim]float64
	for f := 0; f < numFrames; f++ {
		base := f * acousticFeatDim
		for c := 0; c < acousticMFCCDim; c++ {
			v := static[f][c]
			raw[base+c] = v
			mean[c] += v
			sq[c] += v * v

			// 5-point regression delta (N=2, denom=10)
			fM2 := maxInt(0, f-2)
			fM1 := maxInt(0, f-1)
			fP1 := minInt(numFrames-1, f+1)
			fP2 := minInt(numFrames-1, f+2)
			dv := (2.0*(static[fP2][c]-static[fM2][c]) + (static[fP1][c] - static[fM1][c])) / 10.0
			raw[base+acousticMFCCDim+c] = dv
			mean[acousticMFCCDim+c] += dv
			sq[acousticMFCCDim+c] += dv * dv
		}
	}

	var invStd [acousticFeatDim]float64
	invN := 1.0 / float64(numFrames)
	for d := 0; d < acousticFeatDim; d++ {
		mean[d] *= invN
		variance := sq[d]*invN - mean[d]*mean[d]
		if variance < 1e-6 {
			invStd[d] = 1.0
		} else {
			invStd[d] = 1.0 / math.Sqrt(variance)
		}
	}

	// CMVN + per-frame L2 normalization so Cosine distance is a single dot product.
	out := make([]float32, numFrames*acousticFeatDim)
	for f := 0; f < numFrames; f++ {
		base := f * acousticFeatDim
		normSq := 0.0
		for d := 0; d < acousticFeatDim; d++ {
			v := (raw[base+d] - mean[d]) * invStd[d]
			// Mild weight 0.7 on delta dims so static timbre & dynamic trajectory balance cleanly.
			if d >= acousticMFCCDim {
				v *= 0.75
			}
			raw[base+d] = v
			normSq += v * v
		}
		invNorm := 1.0 / math.Sqrt(normSq+1e-12)
		for d := 0; d < acousticFeatDim; d++ {
			out[base+d] = float32(math.Round(raw[base+d]*invNorm*10000) / 10000)
		}
	}
	return out, numFrames, nil
}

// TrimForDenoiser strips excess outer dead silence while preserving 140 ms context on both
// sides so GTCRN runs ~2x faster (~35 ms vs ~87 ms) without clipping speech onset or tail.
func TrimForDenoiser(samples []float32) []float32 {
	if len(samples) < acousticSampleRate/2 {
		return samples
	}
	nHops := len(samples) / acousticHopLen
	rms := make([]float64, nHops)
	sorted := make([]float64, nHops)
	peak := 0.0
	for h := 0; h < nHops; h++ {
		s0 := h * acousticHopLen
		sum := 0.0
		for i := s0; i < s0+acousticHopLen; i++ {
			v := float64(samples[i])
			sum += v * v
		}
		r := math.Sqrt(sum / float64(acousticHopLen))
		rms[h] = r
		sorted[h] = r
		if r > peak {
			peak = r
		}
	}
	if peak < 0.004 {
		return samples
	}
	sort.Float64s(sorted)
	floor := sorted[nHops*5/100]
	if floor > peak*0.25 {
		floor = 0
	}
	thresh := math.Max(0.005, floor+(peak-floor)*0.10)
	first, last := 0, nHops-1
	for first < nHops && rms[first] < thresh {
		first++
	}
	for last > first && rms[last] < thresh {
		last--
	}
	if first >= last {
		return samples
	}
	// Preserve 140 ms (14 hops) on each side for GTCRN recurrent state warmup & tail decay.
	first = maxInt(0, first-14)
	last = minInt(nHops-1, last+14)
	end := minInt(len(samples), (last+1)*acousticHopLen)
	return samples[first*acousticHopLen : end]
}

// trimSpeechEndpoints strips leading & trailing silence or steady background noise
// using an adaptive noise-floor short-time RMS threshold.
func trimSpeechEndpoints(samples []float32) []float32 {
	if len(samples) < acousticHopLen*4 {
		return samples
	}
	nHops := len(samples) / acousticHopLen
	rms := make([]float64, nHops)
	sorted := make([]float64, nHops)
	peak := 0.0
	for h := 0; h < nHops; h++ {
		s0 := h * acousticHopLen
		sum := 0.0
		for i := s0; i < s0+acousticHopLen; i++ {
			v := float64(samples[i])
			sum += v * v
		}
		r := math.Sqrt(sum / float64(acousticHopLen))
		rms[h] = r
		sorted[h] = r
		if r > peak {
			peak = r
		}
	}
	if peak < 0.004 {
		return nil
	}
	sort.Float64s(sorted)
	noiseFloor := sorted[nHops*5/100]
	if noiseFloor > peak*0.25 {
		noiseFloor = 0
	}
	if peak-noiseFloor < 0.005 {
		return nil
	}
	thresh := math.Max(0.006, noiseFloor+(peak-noiseFloor)*0.12)
	first, last := 0, nHops-1
	for first < nHops && rms[first] < thresh {
		first++
	}
	for last > first && rms[last] < thresh {
		last--
	}
	if first >= last {
		return nil
	}
	// Keep 30 ms padding on each edge so initial stop/fricative consonants stay intact.
	first = maxInt(0, first-3)
	last = minInt(nHops-1, last+3)
	end := minInt(len(samples), (last+1)*acousticHopLen)
	return samples[first*acousticHopLen : end]
}

// cosineDTWSimilarity computes symmetric length-normalized Sakoe-Chiba band Cosine-DTW
// similarity in [-1, 1] between two L2-normalized feature sequences.
func cosineDTWSimilarity(a []float32, n int, b []float32, m int, dim int) float64 {
	if n <= 0 || m <= 0 {
		return -1
	}
	diff := n - m
	if diff < 0 {
		diff = -diff
	}
	band := maxInt(6, int(0.28*float64(maxInt(n, m))))
	if band < diff+2 {
		band = diff + 2
	}

	const inf = 1e9
	prev := make([]float64, m+1)
	curr := make([]float64, m+1)
	for j := 0; j <= m; j++ {
		prev[j] = inf
	}
	prev[0] = 0

	for i := 1; i <= n; i++ {
		for j := 0; j <= m; j++ {
			curr[j] = inf
		}
		// Center j along the proportional diagonal i * m / n
		center := (i * m) / n
		jStart := maxInt(1, center-band)
		jEnd := minInt(m, center+band)
		aOff := (i - 1) * dim
		for j := jStart; j <= jEnd; j++ {
			bOff := (j - 1) * dim
			dot := 0.0
			for d := 0; d < dim; d++ {
				dot += float64(a[aOff+d]) * float64(b[bOff+d])
			}
			dist := 1.0 - dot
			if dist < 0 {
				dist = 0
			}
			cDiag := prev[j-1] + 2.0*dist
			cUp := prev[j] + dist
			cLeft := curr[j-1] + dist
			best := cDiag
			if cUp < best {
				best = cUp
			}
			if cLeft < best {
				best = cLeft
			}
			curr[j] = best
		}
		prev, curr = curr, prev
	}

	if prev[m] >= inf*0.5 {
		return -1
	}
	return 1.0 - prev[m]/float64(n+m)
}

// In-place radix-2 Cooley-Tukey FFT for N = 512.
func fft512(re, im *[acousticFFTSize]float64) {
	const n = acousticFFTSize
	// Bit-reversal permutation
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for length := 2; length <= n; length <<= 1 {
		ang := -2.0 * math.Pi / float64(length)
		wLenRe := math.Cos(ang)
		wLenIm := math.Sin(ang)
		half := length >> 1
		for i := 0; i < n; i += length {
			wRe, wIm := 1.0, 0.0
			for j := 0; j < half; j++ {
				uRe, uIm := re[i+j], im[i+j]
				vRe := re[i+j+half]*wRe - im[i+j+half]*wIm
				vIm := re[i+j+half]*wIm + im[i+j+half]*wRe
				re[i+j] = uRe + vRe
				im[i+j] = uIm + vIm
				re[i+j+half] = uRe - vRe
				im[i+j+half] = uIm - vIm
				nextRe := wRe*wLenRe - wIm*wLenIm
				wIm = wRe*wLenIm + wIm*wLenRe
				wRe = nextRe
			}
		}
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
