package neural

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// BuiltinModelVersion is the baseline HUD AI model version bundled with the app binary.
const (
	BuiltinModelVersion = "m2026.12.18"
	BuiltinModelLabel   = "builtin"
)

// ModelManifest mirrors model-manifest.json shipped inside independent model packages.
type ModelManifest struct {
	SchemaVersion int    `json:"schema_version"`
	ModelVersion  string `json:"model_version"`
	PublishedAt   string `json:"published_at,omitempty"`
	MinAppVersion string `json:"min_app_version,omitempty"`
	DesktopFormat string `json:"desktop_format,omitempty"`
	MobileFormat  string `json:"mobile_format,omitempty"`
	Summary       string `json:"summary,omitempty"`
}

// ActiveModelState records which independent model version is currently active.
// An empty ActiveVersion (or "builtin") means the app uses its built-in baseline model.
type ActiveModelState struct {
	ActiveVersion string    `json:"active_version"`
	UpdatedAt     time.Time `json:"updated_at,omitempty"`
}

// InstalledModelVersion describes one locally preserved model version on disk.
type InstalledModelVersion struct {
	Version     string
	Dir         string
	Manifest    ModelManifest
	InstalledAt time.Time
	Active      bool
}

// ParseModelVersion parses date-based model tags: mYYYY.MM.DD or mYYYY.MM.DD.N.
func ParseModelVersion(tag string) ([4]uint64, bool) {
	var out [4]uint64
	s := strings.TrimSpace(tag)
	if !strings.HasPrefix(s, "m") {
		return out, false
	}
	parts := strings.Split(strings.TrimPrefix(s, "m"), ".")
	if len(parts) < 3 || len(parts) > 4 {
		return out, false
	}
	if len(parts[0]) != 4 || len(parts[1]) != 2 || len(parts[2]) != 2 {
		return out, false
	}
	for i, p := range parts {
		if p == "" {
			return out, false
		}
		for _, ch := range p {
			if ch < '0' || ch > '9' {
				return out, false
			}
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	if out[1] < 1 || out[1] > 12 || out[2] < 1 || out[2] > 31 {
		return out, false
	}
	if len(parts) == 4 && out[3] == 0 {
		return out, false
	}
	return out, true
}

// IsValidModelVersion reports whether tag is a valid independent model release tag.
func IsValidModelVersion(tag string) bool {
	_, ok := ParseModelVersion(tag)
	return ok
}

// CompareModelVersion compares two date-based model tags (e.g. m2026.12.20 > m2026.12.18).
func CompareModelVersion(a, b string) (int, error) {
	va, ok := ParseModelVersion(a)
	if !ok {
		return 0, fmt.Errorf("无效模型版本号: %q", a)
	}
	vb, ok := ParseModelVersion(b)
	if !ok {
		return 0, fmt.Errorf("无效模型版本号: %q", b)
	}
	for i := range va {
		if va[i] > vb[i] {
			return 1, nil
		}
		if va[i] < vb[i] {
			return -1, nil
		}
	}
	return 0, nil
}

// ModelsStoreDir returns the local directory storing independent model versions
// and the active version pointer (%LOCALAPPDATA%\naruto-timer\models on Windows).
func ModelsStoreDir() string {
	if d := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); d != "" {
		return filepath.Join(d, "naruto-timer", "models")
	}
	d, err := os.UserCacheDir()
	if err != nil || d == "" {
		return ""
	}
	return filepath.Join(d, "naruto-timer", "models")
}

// ModelsVersionsDir returns the directory holding all locally preserved historical model versions.
func ModelsVersionsDir() string {
	root := ModelsStoreDir()
	if root == "" {
		return ""
	}
	return filepath.Join(root, "versions")
}

func activeStatePath() string {
	root := ModelsStoreDir()
	if root == "" {
		return ""
	}
	return filepath.Join(root, "active.json")
}

// ReadModelManifest reads model-manifest.json inside dir when present.
func ReadModelManifest(dir string) (ModelManifest, bool) {
	if dir == "" {
		return ModelManifest{}, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "model-manifest.json"))
	if err != nil {
		return ModelManifest{}, false
	}
	var m ModelManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return ModelManifest{}, false
	}
	return m, true
}

func isValidInstalledModelDir(dir string) bool {
	if !fileExists(filepath.Join(dir, ".ready")) {
		return false
	}
	p := resolvePaths(dir)
	return p.HasM0() && p.HasM1() && p.HasM3()
}

// ActiveModelDir returns the active external OTA model directory and version tag,
// or ("", "") when the built-in baseline model is active.
func ActiveModelDir() (string, string) {
	p := activeStatePath()
	if p == "" {
		return "", ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", ""
	}
	var st ActiveModelState
	if err := json.Unmarshal(raw, &st); err != nil {
		return "", ""
	}
	ver := strings.TrimSpace(st.ActiveVersion)
	if ver == "" || ver == BuiltinModelLabel || !IsValidModelVersion(ver) {
		return "", ""
	}
	dir := filepath.Join(ModelsVersionsDir(), ver)
	if !isValidInstalledModelDir(dir) {
		return "", ""
	}
	return dir, ver
}

// ActiveModelVersion returns the currently active model version and whether it is the built-in baseline.
func ActiveModelVersion() (version string, isBuiltin bool) {
	if _, ver := ActiveModelDir(); ver != "" {
		return ver, false
	}
	return BuiltinModelVersion, true
}

// InstalledModelVersions lists all locally cached historical model versions (newest first).
func InstalledModelVersions() []InstalledModelVersion {
	vdir := ModelsVersionsDir()
	if vdir == "" {
		return nil
	}
	entries, err := os.ReadDir(vdir)
	if err != nil {
		return nil
	}
	_, activeVer := ActiveModelDir()
	var out []InstalledModelVersion
	for _, ent := range entries {
		if !ent.IsDir() || !IsValidModelVersion(ent.Name()) {
			continue
		}
		dir := filepath.Join(vdir, ent.Name())
		if !isValidInstalledModelDir(dir) {
			continue
		}
		manifest, _ := ReadModelManifest(dir)
		var modTime time.Time
		if info, err := os.Stat(filepath.Join(dir, ".ready")); err == nil {
			modTime = info.ModTime()
		}
		out = append(out, InstalledModelVersion{
			Version:     ent.Name(),
			Dir:         dir,
			Manifest:    manifest,
			InstalledAt: modTime,
			Active:      ent.Name() == activeVer,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		c, _ := CompareModelVersion(out[i].Version, out[j].Version)
		return c > 0
	})
	return out
}

// InstallModelArchive safely extracts a verified desktop model tar.gz archive into
// versions/<version>/ without deleting any existing historical model versions.
func InstallModelArchive(version string, tarGz []byte) (string, error) {
	if !IsValidModelVersion(version) {
		return "", fmt.Errorf("无效模型版本号: %q", version)
	}
	if len(tarGz) == 0 {
		return "", errors.New("模型压缩包为空")
	}
	vdir := ModelsVersionsDir()
	if vdir == "" {
		return "", errors.New("无法获取本地模型目录")
	}
	if err := os.MkdirAll(vdir, 0o700); err != nil {
		return "", err
	}
	target := filepath.Join(vdir, version)
	if isValidInstalledModelDir(target) {
		return target, nil
	}

	stage, err := os.MkdirTemp(vdir, ".stage-"+version+"-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)

	if err := extractTarGzInto(stage, tarGz); err != nil {
		return "", fmt.Errorf("解压模型包失败: %w", err)
	}
	p := resolvePaths(stage)
	if !p.HasM0() || !p.HasM1() || !p.HasM3() {
		return "", errors.New("模型包不完整：缺少 M0/M1/M3 必要权重文件")
	}
	if m, ok := ReadModelManifest(stage); ok {
		if m.SchemaVersion != 0 && m.SchemaVersion != 1 {
			return "", fmt.Errorf("不支持的模型清单协议版本: %d", m.SchemaVersion)
		}
		if m.DesktopFormat != "" && m.DesktopFormat != "onnx-v1" {
			return "", fmt.Errorf("不支持的桌面端模型格式: %s", m.DesktopFormat)
		}
		if m.ModelVersion != "" && m.ModelVersion != version {
			return "", fmt.Errorf("模型清单版本(%s)与目标版本(%s)不符", m.ModelVersion, version)
		}
	}
	if err := os.WriteFile(filepath.Join(stage, ".ready"), []byte(version+"\n"), 0o600); err != nil {
		return "", err
	}

	// Replace any incomplete partial target directory, never touching other versions.
	_ = os.RemoveAll(target)
	if err := os.Rename(stage, target); err != nil {
		return "", fmt.Errorf("保存模型目录失败: %w", err)
	}
	return target, nil
}

// ActivateModelVersion atomically switches active.json to a locally installed version
// or back to BuiltinModelLabel ("builtin" / "").
func ActivateModelVersion(version string) error {
	ver := strings.TrimSpace(version)
	if ver == BuiltinModelLabel {
		ver = ""
	}
	if ver != "" {
		if !IsValidModelVersion(ver) {
			return fmt.Errorf("无效模型版本号: %q", ver)
		}
		dir := filepath.Join(ModelsVersionsDir(), ver)
		if !isValidInstalledModelDir(dir) {
			return fmt.Errorf("本地尚未安装模型版本 %s", ver)
		}
	}
	statePath := activeStatePath()
	if statePath == "" {
		return errors.New("无法获取本地模型状态路径")
	}
	if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(ActiveModelState{
		ActiveVersion: ver,
		UpdatedAt:     time.Now().UTC(),
	}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(statePath), ".active-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, statePath)
}
