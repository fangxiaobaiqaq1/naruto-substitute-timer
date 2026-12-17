package neural

import "strings"

// Supported AI inference execution device modes.
const (
	DeviceGPU    = "gpu"    // Pure discrete GPU inference via DirectML (M0 + M1 + M3 on GPU)
	DeviceHybrid = "hybrid" // Mixed GPU + CPU inference (M1 + M3 on discrete GPU, tiny M0 on CPU)
	DeviceCPU    = "cpu"    // Pure CPU inference (M0 + M1 + M3 on CPU)

	DefaultDeviceMode = DeviceHybrid
)

// NormalizeDeviceMode canonicalizes a config/env device mode into gpu/hybrid/cpu.
func NormalizeDeviceMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case DeviceGPU, "directml", "dml":
		return DeviceGPU
	case DeviceHybrid, "mixed":
		return DeviceHybrid
	case DeviceCPU:
		return DeviceCPU
	default:
		return DefaultDeviceMode
	}
}

// DeviceModeLabel returns the user-facing Chinese option label for Settings.
func DeviceModeLabel(mode string) string {
	switch NormalizeDeviceMode(mode) {
	case DeviceGPU:
		return "纯独显推理（DirectML）"
	case DeviceCPU:
		return "纯 CPU 推理"
	default:
		return "GPU + CPU 混合（推荐）"
	}
}

// ParseDeviceModeLabel converts a Settings UI label back to a canonical device mode.
func ParseDeviceModeLabel(label string) string {
	switch strings.TrimSpace(label) {
	case "纯独显推理（DirectML）", DeviceGPU:
		return DeviceGPU
	case "纯 CPU 推理", DeviceCPU:
		return DeviceCPU
	default:
		return DeviceHybrid
	}
}

// DeviceModeLabels lists all selectable execution options in display order.
func DeviceModeLabels() []string {
	return []string{
		DeviceModeLabel(DeviceHybrid),
		DeviceModeLabel(DeviceGPU),
		DeviceModeLabel(DeviceCPU),
	}
}
