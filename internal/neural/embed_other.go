//go:build !(windows && amd64 && cgo)

package neural

func ensureEmbeddedModelsDir() string { return "" }
