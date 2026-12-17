package neural

import "sync"

// ShadowStats summarizes Classic Engine vs Neural Model agreement in shadow-mode validation.
type ShadowStats struct {
	BeadFrames         uint64
	BeadBothValid      uint64
	BeadExactAgree     uint64
	BeadNeuralVetoed   uint64 // neural safely returned unknown while classic emitted a count
	BeadClassicUnknown uint64 // classic returned unknown while neural emitted a safe count

	AvatarFrames        uint64
	AvatarBothValid     uint64
	AvatarExactAgree    uint64
	AvatarNeuralUnknown uint64
	AvatarClassicEmpty  uint64
}

// BeadAgreementRate returns exact match ratio on frames where both classic and neural produced a count.
func (s ShadowStats) BeadAgreementRate() float64 {
	if s.BeadBothValid == 0 {
		return 1.0
	}
	return float64(s.BeadExactAgree) / float64(s.BeadBothValid)
}

// AvatarAgreementRate returns exact match ratio when both classic and neural matched a ninja.
func (s ShadowStats) AvatarAgreementRate() float64 {
	if s.AvatarBothValid == 0 {
		return 1.0
	}
	return float64(s.AvatarExactAgree) / float64(s.AvatarBothValid)
}

// ShadowComparator runs passively alongside the production rule-based engine
// to measure agreement and catch regressions before switching any production path.
type ShadowComparator struct {
	mu    sync.Mutex
	stats ShadowStats
}

// RecordBead compares classicLit (<0 means unknown) against neural BeadPrediction.
// Returns true iff both produced valid counts that disagree (useful for capturing hard-case dumps).
func (c *ShadowComparator) RecordBead(classicLit int, neuralPred BeadPrediction) (disagreed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.BeadFrames++
	classicOK := classicLit >= 0
	neuralOK := neuralPred.Safe && neuralPred.LitCount >= 0
	switch {
	case classicOK && neuralOK:
		c.stats.BeadBothValid++
		if classicLit == neuralPred.LitCount {
			c.stats.BeadExactAgree++
		} else {
			disagreed = true
		}
	case classicOK && !neuralOK:
		c.stats.BeadNeuralVetoed++
	case !classicOK && neuralOK:
		c.stats.BeadClassicUnknown++
	}
	return disagreed
}

// RecordAvatar compares classic canonical name ("" means unknown) against neural AvatarMatch.
func (c *ShadowComparator) RecordAvatar(classicName string, neuralMatch AvatarMatch) (disagreed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stats.AvatarFrames++
	classicOK := classicName != ""
	neuralOK := neuralMatch.Matched
	switch {
	case classicOK && neuralOK:
		c.stats.AvatarBothValid++
		if classicName == neuralMatch.Entry.Name {
			c.stats.AvatarExactAgree++
		} else {
			disagreed = true
		}
	case classicOK && !neuralOK:
		c.stats.AvatarNeuralUnknown++
	case !classicOK && neuralOK:
		c.stats.AvatarClassicEmpty++
	}
	return disagreed
}

// Snapshot returns a thread-safe copy of current ShadowStats.
func (c *ShadowComparator) Snapshot() ShadowStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}
