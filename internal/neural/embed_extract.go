package neural

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// extractTarGzInto safely unpacks a gzipped tar archive into dstDir, rejecting
// absolute paths, parent-directory traversal, and non-regular entries.
func extractTarGzInto(dstDir string, raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("open embedded gzip: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	cleanRoot := filepath.Clean(dstDir)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read embedded tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		rel := filepath.Clean(filepath.FromSlash(hdr.Name))
		if rel == "." || rel == "" || filepath.IsAbs(rel) || strings.HasPrefix(rel, "..") {
			return fmt.Errorf("unsafe embedded archive path: %q", hdr.Name)
		}
		target := filepath.Join(cleanRoot, rel)
		if !strings.HasPrefix(target, cleanRoot+string(os.PathSeparator)) {
			return fmt.Errorf("embedded archive path escapes root: %q", hdr.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := writeEmbeddedFileAtomic(target, tr); err != nil {
			return err
		}
	}
	return nil
}

func writeEmbeddedFileAtomic(target string, r io.Reader) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".nt-neural-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		// Another concurrent process may have raced and extracted the exact same file.
		if info, statErr := os.Stat(target); statErr == nil && info.Size() > 0 {
			return nil
		}
		return err
	}
	return nil
}

// ensureEmbeddedBundleInto extracts modelsGz and optional dmlGz into a content-addressed
// subdirectory under cacheRoot, reusing any previously completed extraction.
func ensureEmbeddedBundleInto(cacheRoot string, modelsGz, dmlGz []byte) (string, error) {
	if len(modelsGz) == 0 {
		return "", nil
	}
	h := sha256.New()
	h.Write(modelsGz)
	h.Write([]byte{0})
	h.Write(dmlGz)
	key := hex.EncodeToString(h.Sum(nil))[:24]

	dir := filepath.Join(cacheRoot, "naruto-timer", "neural", key)
	marker := filepath.Join(dir, ".ready")
	if fileExists(marker) {
		p := resolvePaths(dir)
		if p.HasAny() {
			return dir, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := extractTarGzInto(dir, modelsGz); err != nil {
		return "", err
	}
	if len(dmlGz) > 0 {
		if err := extractTarGzInto(dir, dmlGz); err != nil {
			return "", err
		}
	}
	_ = os.WriteFile(marker, []byte(key+"\n"), 0o600)
	return dir, nil
}
