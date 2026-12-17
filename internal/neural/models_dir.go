package neural

import (
	"os"
	"path/filepath"
	"strings"
)

// ModelPaths describes the resolved INT8/FP32 ONNX model, gallery, and optional DirectML runtime files on disk.
type ModelPaths struct {
	Root              string
	M0SceneONNX       string
	M0SceneFP32       string
	M1BeadsONNX       string
	M1BeadsFP32       string
	M3Avatar          string
	M3AvatarFP32      string
	M3GalMeta         string
	M3GalBin          string
	M2Battle          string
	ScrollIconsDir    string
	DirectMLDir       string
	DirectMLDLL       string
	DirectMLORTDLL    string
	DirectMLSharedDLL string
}

func (p ModelPaths) HasM0() bool { return fileExists(p.M0SceneONNX) || fileExists(p.M0SceneFP32) }
func (p ModelPaths) HasM1() bool { return fileExists(p.M1BeadsONNX) || fileExists(p.M1BeadsFP32) }
func (p ModelPaths) HasM3() bool {
	return (fileExists(p.M3Avatar) || fileExists(p.M3AvatarFP32)) && fileExists(p.M3GalMeta) && fileExists(p.M3GalBin)
}
func (p ModelPaths) HasM2() bool          { return fileExists(p.M2Battle) }
func (p ModelPaths) HasScrollIcons() bool { return dirExists(p.ScrollIconsDir) }
func (p ModelPaths) HasDirectML() bool {
	return fileExists(p.DirectMLDLL) && fileExists(p.DirectMLORTDLL)
}
func (p ModelPaths) HasAny() bool { return p.HasM0() || p.HasM1() || p.HasM3() || p.HasM2() }

// SelectModelPath returns the FP32 model when running on DirectML GPU (if shipped) or INT8 for CPU.
func (p ModelPaths) SelectM0(onGPU bool) string {
	if onGPU && fileExists(p.M0SceneFP32) {
		return p.M0SceneFP32
	}
	if fileExists(p.M0SceneONNX) {
		return p.M0SceneONNX
	}
	return p.M0SceneFP32
}

func (p ModelPaths) SelectM1(onGPU bool) string {
	if onGPU && fileExists(p.M1BeadsFP32) {
		return p.M1BeadsFP32
	}
	if fileExists(p.M1BeadsONNX) {
		return p.M1BeadsONNX
	}
	return p.M1BeadsFP32
}

func (p ModelPaths) SelectM3(onGPU bool) string {
	if onGPU && fileExists(p.M3AvatarFP32) {
		return p.M3AvatarFP32
	}
	if fileExists(p.M3Avatar) {
		return p.M3Avatar
	}
	return p.M3AvatarFP32
}

// FindModelsDir searches standard local locations for the trained INT8 models:
//  1. NARUTO_MODELS_DIR environment variable
//  2. <exeDir>/models
//  3. <cwd>/models
//  4. <exeDir>/../models (when launched from bin/timer-app.exe)
//  5. /hdd/naruto-ai/train/exports (Linux development workspace)
func FindModelsDir(executablePath string) ModelPaths {
	var candidates []string
	if env := strings.TrimSpace(os.Getenv("NARUTO_MODELS_DIR")); env != "" {
		candidates = append(candidates, env)
	}
	if executablePath != "" {
		dir := filepath.Dir(executablePath)
		candidates = append(candidates, filepath.Join(dir, "models"))
		candidates = append(candidates, filepath.Join(filepath.Dir(dir), "models"))
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		candidates = append(candidates, filepath.Join(cwd, "models"))
	}
	candidates = append(candidates, "/hdd/naruto-ai/train/exports")

	seen := make(map[string]bool)
	var diskBest ModelPaths
	for _, root := range candidates {
		clean := filepath.Clean(root)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		p := resolvePaths(clean)
		if p.HasAny() {
			if p.HasDirectML() {
				return p
			}
			if !diskBest.HasAny() {
				diskBest = p
			}
		}
	}
	if emb := ensureEmbeddedModelsDir(); emb != "" {
		ep := resolvePaths(emb)
		if !diskBest.HasAny() {
			if ep.HasAny() {
				return ep
			}
		} else if ep.HasDirectML() {
			diskBest.DirectMLDir = ep.DirectMLDir
			diskBest.DirectMLDLL = ep.DirectMLDLL
			diskBest.DirectMLORTDLL = ep.DirectMLORTDLL
			diskBest.DirectMLSharedDLL = ep.DirectMLSharedDLL
			if !fileExists(diskBest.M0SceneFP32) && fileExists(ep.M0SceneFP32) {
				diskBest.M0SceneFP32 = ep.M0SceneFP32
			}
			if !fileExists(diskBest.M1BeadsFP32) && fileExists(ep.M1BeadsFP32) {
				diskBest.M1BeadsFP32 = ep.M1BeadsFP32
			}
		}
	}
	return diskBest
}

func resolvePaths(root string) ModelPaths {
	dmlDir := filepath.Join(root, "directml")
	return ModelPaths{
		Root:              root,
		M0SceneONNX:       filepath.Join(root, "m0_scene", "hud_scene_int8.onnx"),
		M0SceneFP32:       filepath.Join(root, "m0_scene", "hud_scene_fp32.onnx"),
		M1BeadsONNX:       filepath.Join(root, "m1_beads", "hud_beads_int8.onnx"),
		M1BeadsFP32:       filepath.Join(root, "m1_beads", "hud_beads_fp32.onnx"),
		M3Avatar:          filepath.Join(root, "m3_avatar", "avatar_emb_int8.onnx"),
		M3AvatarFP32:      filepath.Join(root, "m3_avatar", "avatar_emb_fp32.onnx"),
		M3GalMeta:         filepath.Join(root, "m3_avatar", "avatar_gallery_128d.json"),
		M3GalBin:          filepath.Join(root, "m3_avatar", "avatar_gallery_128d.bin"),
		M2Battle:          filepath.Join(root, "m2_battle", "battle_events_int8.onnx"),
		ScrollIconsDir:    filepath.Join(root, "scroll_icons"),
		DirectMLDir:       dmlDir,
		DirectMLDLL:       filepath.Join(dmlDir, "DirectML.dll"),
		DirectMLORTDLL:    filepath.Join(dmlDir, "onnxruntime.dll"),
		DirectMLSharedDLL: filepath.Join(dmlDir, "onnxruntime_providers_shared.dll"),
	}
}

func dirExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}
