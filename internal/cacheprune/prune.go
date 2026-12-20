package cacheprune

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	mu         sync.RWMutex
	activeDirs = map[string]string{} // category -> active absolute dir
)

// RegisterActiveDir records the currently used runtime directory for a cache category
// ("ocr", "neural", "voice-asr") so cleanup routines never delete live DLLs/models.
func RegisterActiveDir(category, dir string) {
	category = strings.TrimSpace(category)
	dir = filepath.Clean(strings.TrimSpace(dir))
	if category == "" || dir == "" || dir == "." {
		return
	}
	mu.Lock()
	activeDirs[category] = dir
	mu.Unlock()
}

// ActiveDir returns the registered active directory for category, if any.
func ActiveDir(category string) string {
	mu.RLock()
	defer mu.RUnlock()
	return activeDirs[category]
}

// RegisterAndPruneAsync registers activeDir as the live cache dir for category and
// asynchronously prunes older sibling versioned hash directories (> 24h old).
func RegisterAndPruneAsync(category, activeDir string) {
	RegisterActiveDir(category, activeDir)
	parent := filepath.Dir(activeDir)
	keep := filepath.Base(activeDir)
	if parent == "" || keep == "" || keep == "." {
		return
	}
	go PruneStaleHashDirs(parent, keep, 24*time.Hour)
}

// LooksLikeHashDir reports whether a directory name looks like a content-addressed hex/version cache key.
func LooksLikeHashDir(name string) bool {
	s := strings.TrimPrefix(name, "gitee-")
	s = strings.TrimPrefix(s, "v")
	if len(s) < 8 || len(s) > 80 {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// EqualName compares directory names case-insensitively on Windows.
func EqualName(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// PruneStaleHashDirs removes obsolete hash subdirectories under parentDir while keeping keepName
// (or the most recently modified directory when keepName is empty).
func PruneStaleHashDirs(parentDir, keepName string, minAge time.Duration) (int, int64) {
	parentDir = strings.TrimSpace(parentDir)
	if parentDir == "" {
		return 0, 0
	}
	entries, err := os.ReadDir(parentDir)
	if err != nil {
		return 0, 0
	}
	now := time.Now()
	type dirCand struct {
		name    string
		path    string
		modTime time.Time
	}
	var cands []dirCand
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := e.Name()
		if !LooksLikeHashDir(name) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		cands = append(cands, dirCand{
			name:    name,
			path:    filepath.Join(parentDir, name),
			modTime: info.ModTime(),
		})
	}
	if len(cands) <= 1 && keepName == "" {
		return 0, 0
	}
	if keepName == "" && len(cands) > 0 {
		sort.Slice(cands, func(i, j int) bool { return cands[i].modTime.After(cands[j].modTime) })
		keepName = cands[0].name
	}
	removed := 0
	var freed int64
	for _, c := range cands {
		if EqualName(c.name, keepName) {
			continue
		}
		if minAge > 0 && now.Sub(c.modTime) < minAge {
			continue
		}
		sz := DirSizeBytes(c.path)
		if err := os.RemoveAll(c.path); err == nil {
			removed++
			freed += sz
		}
	}
	return removed, freed
}

// DirSizeBytes returns the total size of regular files inside root.
func DirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
