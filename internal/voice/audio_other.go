//go:build !windows

package voice

import (
	"errors"
	"time"
)

// ListMicrophones returns the default placeholder entry on non-Windows hosts.
func ListMicrophones() []MicDevice {
	return []MicDevice{{ID: "", Name: DefaultMicLabel, IsDefault: true}}
}

// PlayPCM16k is only implemented on Windows desktop builds.
func PlayPCM16k(samples []float32) error {
	return errors.New("桌面端音频试听仅支持 Windows 系统")
}

// RecordAuditionClip is only implemented on Windows desktop builds.
func RecordAuditionClip(preferredMic string, gain float64, dur time.Duration, onLevel func(float32)) ([]float32, error) {
	return nil, errors.New("桌面端录音试听仅支持 Windows 系统")
}
