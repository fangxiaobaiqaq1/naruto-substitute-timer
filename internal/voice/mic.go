package voice

// MicDevice represents one audio capture (microphone) input endpoint.
type MicDevice struct {
	ID        string // "" means system default device
	Name      string
	IsDefault bool
}

// DefaultMicLabel is the display label for the system default microphone.
const DefaultMicLabel = "系统默认麦克风"
