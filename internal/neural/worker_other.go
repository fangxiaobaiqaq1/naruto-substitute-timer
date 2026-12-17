//go:build !windows || !amd64 || !cgo

package neural

import "errors"

type stubBackend struct {
	info BackendInfo
}

// NewLocalBackend returns a non-executing status backend on non-Windows hosts
// so tests and cross-platform builds stay completely free of native ORT deps.
func NewLocalBackend(executablePath string, deviceMode string) ShadowBackend {
	paths := FindModelsDir(executablePath)
	return &stubBackend{
		info: BackendInfo{
			Available:   false,
			Provider:    "unavailable",
			DeviceMode:  NormalizeDeviceMode(deviceMode),
			ModelsDir:    paths.Root,
			ModelVersion: paths.ModelVersion,
			ModelBuiltin: paths.IsBuiltin,
			HasDirectML:  paths.HasDirectML(),
			HasM0:       paths.HasM0(),
			HasM1:       paths.HasM1(),
			HasM3:       paths.HasM3(),
			HasM2:       paths.HasM2(),
			Error:       "本机实时 ONNX AI 推理仅在 Windows x64 构建中启用",
		},
	}
}

func (s *stubBackend) Info() BackendInfo                    { return s.info }
func (s *stubBackend) Infer(InferRequest) (InferResponse, error) { return InferResponse{}, errors.New(s.info.Error) }
func (s *stubBackend) Close() error                         { return nil }
