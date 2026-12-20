//go:build windows && amd64 && cgo

package neural

import (
	_ "embed"
	"os"
	"sync"

	"narutotimer/internal/cacheprune"
)

//go:embed embedded/models.tar.gz
var embeddedModelsTarGz []byte

//go:embed embedded/directml.tar.gz
var embeddedDirectMLTarGz []byte

var (
	embeddedOnce sync.Once
	embeddedRoot string
)

// ensureEmbeddedModelsDir lazily unpacks the self-contained AI models (and
// optional DirectML runtime when packaged by CI) into %LOCALAPPDATA%\naruto-timer\neural\<hash>
// so standalone portable EXE downloads and in-app auto-updates work out of the box.
func ensureEmbeddedModelsDir() string {
	embeddedOnce.Do(func() {
		if len(embeddedModelsTarGz) == 0 {
			return
		}
		cache, err := os.UserCacheDir()
		if err != nil || cache == "" {
			return
		}
		dir, err := ensureEmbeddedBundleInto(cache, embeddedModelsTarGz, embeddedDirectMLTarGz)
		if err == nil {
			embeddedRoot = dir
			cacheprune.RegisterAndPruneAsync("neural", dir)
		}
	})
	return embeddedRoot
}
