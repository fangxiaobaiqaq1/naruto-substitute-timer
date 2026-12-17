package neural

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
)

// AvatarEntry mirrors each entry in avatar_gallery_128d.json.
type AvatarEntry struct {
	Cls  int    `json:"cls"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type galleryMeta struct {
	Dim     int           `json:"dim"`
	Count   int           `json:"count"`
	Classes []AvatarEntry `json:"classes"`
}

// AvatarMatch is the result of matching a 128D L2-normalized avatar embedding against the gallery.
type AvatarMatch struct {
	Matched    bool
	Entry      AvatarEntry
	Top1Score  float32
	Top2Score  float32
	Margin     float32
	RejectWhy  string
}

// AvatarGallery stores precomputed unit-norm ninja avatar embeddings for zero-retraining matching.
type AvatarGallery struct {
	Dim     int
	Entries []AvatarEntry
	Vectors []float32 // flat [len(Entries) * Dim], L2-normalized rows
}

// LoadAvatarGallery loads avatar_gallery_128d.json and avatar_gallery_128d.bin (FP32 little-endian).
func LoadAvatarGallery(metaPath, binPath string) (*AvatarGallery, error) {
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, fmt.Errorf("read gallery meta: %w", err)
	}
	var meta galleryMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return nil, fmt.Errorf("parse gallery meta: %w", err)
	}
	if meta.Dim <= 0 || len(meta.Classes) == 0 {
		return nil, fmt.Errorf("invalid gallery meta: dim=%d classes=%d", meta.Dim, len(meta.Classes))
	}

	binBytes, err := os.ReadFile(binPath)
	if err != nil {
		return nil, fmt.Errorf("read gallery bin: %w", err)
	}
	wantBytes := len(meta.Classes) * meta.Dim * 4
	if len(binBytes) != wantBytes {
		return nil, fmt.Errorf("gallery bin size mismatch: got %d want %d", len(binBytes), wantBytes)
	}

	vecs := make([]float32, len(meta.Classes)*meta.Dim)
	for i := range vecs {
		vecs[i] = math.Float32frombits(binary.LittleEndian.Uint32(binBytes[i*4 : (i+1)*4]))
	}
	g := &AvatarGallery{Dim: meta.Dim, Entries: meta.Classes, Vectors: vecs}
	for i := range g.Entries {
		normalizeInPlace(g.Vectors[i*g.Dim : (i+1)*g.Dim])
	}
	return g, nil
}

// AppendNinja adds a new ninja embedding at runtime without retraining M3!
func (g *AvatarGallery) AppendNinja(entry AvatarEntry, emb []float32) error {
	if len(emb) != g.Dim {
		return fmt.Errorf("embedding dim mismatch: got %d want %d", len(emb), g.Dim)
	}
	v := make([]float32, g.Dim)
	copy(v, emb)
	normalizeInPlace(v)
	entry.Cls = len(g.Entries)
	g.Entries = append(g.Entries, entry)
	g.Vectors = append(g.Vectors, v...)
	return nil
}

// Match performs strict cosine similarity matching with Top-1 and Top-1-vs-Top-2 Margin OOD rejection.
// Recommended defaults from design_substitute_ai.md: minScore=0.72, minMargin=0.08.
func (g *AvatarGallery) Match(emb []float32, minScore, minMargin float32) AvatarMatch {
	if g == nil || len(g.Entries) == 0 || len(emb) != g.Dim {
		return AvatarMatch{RejectWhy: "invalid_gallery_or_dim"}
	}
	if minScore <= 0 {
		minScore = 0.72
	}
	if minMargin <= 0 {
		minMargin = 0.08
	}

	q := make([]float32, g.Dim)
	copy(q, emb)
	if !normalizeInPlace(q) {
		return AvatarMatch{RejectWhy: "zero_norm_query"}
	}

	bestIdx := -1
	bestScore := float32(-2.0)
	secondScore := float32(-2.0)

	for i := range g.Entries {
		row := g.Vectors[i*g.Dim : (i+1)*g.Dim]
		var dot float32
		for j := 0; j < g.Dim; j++ {
			dot += q[j] * row[j]
		}
		if dot > bestScore {
			secondScore = bestScore
			bestScore = dot
			bestIdx = i
		} else if dot > secondScore {
			secondScore = dot
		}
	}

	margin := bestScore - secondScore
	if len(g.Entries) == 1 {
		margin = bestScore
	}

	res := AvatarMatch{
		Entry:     g.Entries[bestIdx],
		Top1Score: bestScore,
		Top2Score: secondScore,
		Margin:    margin,
	}
	if bestScore < minScore {
		res.RejectWhy = "below_top1_threshold"
		return res
	}
	if margin < minMargin {
		res.RejectWhy = "ambiguous_margin"
		return res
	}
	res.Matched = true
	return res
}

func normalizeInPlace(v []float32) bool {
	var ss float64
	for _, x := range v {
		ss += float64(x) * float64(x)
	}
	if ss <= 1e-12 {
		return false
	}
	inv := float32(1.0 / math.Sqrt(ss))
	for i := range v {
		v[i] *= inv
	}
	return true
}
