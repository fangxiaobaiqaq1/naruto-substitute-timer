package voice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	SenseVoiceVersionID = "sensevoice-2025-09-09"
	senseVoiceModelSHA  = "12ca1a2ae7ecf3e0019ef2822307ee0b5cadc9196569e379b4c4026f8205276d"
	senseVoiceTokensSHA = "f449eb28dc567533d7fa59be34e2abca8784f771850c78a47fb731a31429a1dc"
	senseVoiceModelSize = 237115547 // exact bytes of model.int8.onnx (~226.1 MiB)
)

type senseVoiceFileSpec struct {
	Name   string
	SHA256 string
	URLs   []string
}

var senseVoiceFiles = []senseVoiceFileSpec{
	{
		Name:   "tokens.txt",
		SHA256: senseVoiceTokensSHA,
		URLs: []string{
			"https://hf-mirror.com/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/resolve/main/tokens.txt",
			"https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/resolve/main/tokens.txt",
		},
	},
	{
		Name:   "model.int8.onnx",
		SHA256: senseVoiceModelSHA,
		URLs: []string{
			"https://hf-mirror.com/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/resolve/main/model.int8.onnx",
			"https://huggingface.co/csukuangfj/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/resolve/main/model.int8.onnx",
		},
	},
}

// SenseVoiceInstallDir returns the persistent per-user directory where the
// optional 400,000-hour SenseVoiceSmall INT8 dialect voice pack is stored.
func SenseVoiceInstallDir() string {
	cacheRoot, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(cacheRoot) == "" {
		cacheRoot = os.TempDir()
	}
	return filepath.Join(cacheRoot, "naruto-timer", "voice-models", SenseVoiceVersionID)
}

// FindSenseVoiceDir locates an installed SenseVoiceSmall INT8 voice pack (checking
// NARUTO_SENSEVOICE_DIR, portable <exe>/models/sensevoice, and user cache dir).
func FindSenseVoiceDir(executablePath string) (string, bool) {
	candidates := make([]string, 0, 3)
	if env := strings.TrimSpace(os.Getenv("NARUTO_SENSEVOICE_DIR")); env != "" {
		candidates = append(candidates, env)
	}
	if strings.TrimSpace(executablePath) != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(executablePath), "models", "sensevoice"))
	}
	candidates = append(candidates, SenseVoiceInstallDir())

	for _, dir := range candidates {
		if senseVoiceDirReady(dir) {
			return dir, true
		}
	}
	return "", false
}

func senseVoiceDirReady(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	mInfo, err := os.Stat(filepath.Join(dir, "model.int8.onnx"))
	if err != nil || mInfo.IsDir() || mInfo.Size() < 100_000_000 {
		return false
	}
	tInfo, err := os.Stat(filepath.Join(dir, "tokens.txt"))
	if err != nil || tInfo.IsDir() || tInfo.Size() < 1000 {
		return false
	}
	return true
}

// DownloadSenseVoice downloads and SHA-256 verifies SenseVoiceSmall INT8
// (40万小时方言/粤语高精度模型) from China mirror (hf-mirror.com) with HuggingFace fallback.
func DownloadSenseVoice(ctx context.Context, onProgress func(doneBytes, totalBytes int64, stage string)) (string, error) {
	dstDir := SenseVoiceInstallDir()
	if senseVoiceDirReady(dstDir) {
		if onProgress != nil {
			onProgress(senseVoiceModelSize, senseVoiceModelSize, "SenseVoice 方言高精度模型已就绪")
		}
		return dstDir, nil
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", fmt.Errorf("创建模型目录失败：%w", err)
	}

	client := &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ResponseHeaderTimeout: 30 * time.Second,
		},
	}

	for _, spec := range senseVoiceFiles {
		target := filepath.Join(dstDir, spec.Name)
		if info, err := os.Stat(target); err == nil && info.Size() > 0 {
			if got, herr := sha256FileHex(target); herr == nil && got == spec.SHA256 {
				continue
			}
		}

		var lastErr error
		downloaded := false
		for idx, url := range spec.URLs {
			mirrorName := "国内高速镜像 (hf-mirror)"
			if idx > 0 {
				mirrorName = "备用源 (HuggingFace)"
			}
			if onProgress != nil {
				onProgress(0, senseVoiceModelSize, fmt.Sprintf("正在通过%s下载 %s…", mirrorName, spec.Name))
			}
			err := downloadOneFileVerified(ctx, client, url, target, spec.SHA256, func(done, total int64) {
				if onProgress != nil && spec.Name == "model.int8.onnx" {
					if total <= 0 {
						total = senseVoiceModelSize
					}
					pct := float64(done) * 100.0 / float64(total)
					onProgress(done, total, fmt.Sprintf("下载 SenseVoice 方言模型：%.1f / %.1f MB (%.0f%%)",
						float64(done)/1048576.0, float64(total)/1048576.0, pct))
				}
			})
			if err == nil {
				downloaded = true
				break
			}
			lastErr = err
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
		}
		if !downloaded {
			return "", fmt.Errorf("下载 %s 失败：%w", spec.Name, lastErr)
		}
	}

	_ = os.WriteFile(filepath.Join(dstDir, ".ready"), []byte("ok\n"), 0o600)
	if onProgress != nil {
		onProgress(senseVoiceModelSize, senseVoiceModelSize, "SenseVoice 方言高精度模型下载并校验完成！")
	}
	return dstDir, nil
}

func downloadOneFileVerified(
	ctx context.Context,
	client *http.Client,
	url, targetPath, wantSHA string,
	onProg func(done, total int64),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "NarutoTimer/0.4.1")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	tmpPath := targetPath + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		return err
	}
	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var done int64
	total := resp.ContentLength
	lastTick := time.Now()

	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				_ = os.Remove(tmpPath)
				return werr
			}
			_, _ = hasher.Write(buf[:n])
			done += int64(n)
			if onProg != nil && time.Since(lastTick) >= 180*time.Millisecond {
				lastTick = time.Now()
				onProg(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if wantSHA != "" && gotSHA != wantSHA {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("SHA-256 校验失败（文件可能损坏）")
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(targetPath)
		if err2 := os.Rename(tmpPath, targetPath); err2 != nil {
			_ = os.Remove(tmpPath)
			return err2
		}
	}
	if onProg != nil {
		onProg(done, done)
	}
	return nil
}

func sha256FileHex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
