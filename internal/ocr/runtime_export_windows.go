//go:build windows && amd64 && cgo

package ocr

// PrepareRuntimeLibrary extracts (if needed) and preloads the embedded VC++
// runtime and onnxruntime.dll into the user cache directory, returning the
// verified path to onnxruntime.dll and a cleanup callback.
//
// Used by the isolated neural shadow worker subprocess so it shares the exact
// same audited ONNX Runtime binary already embedded in the executable.
func PrepareRuntimeLibrary() (dllPath string, closeFn func(), err error) {
	dll, loaded, err := prepareLocalRuntime()
	if err != nil {
		return "", nil, err
	}
	return dll, loaded.close, nil
}

// PrepareVCRuntimeOnly extracts and preloads only the audited VC++ 14 runtime
// DLLs (without loading the embedded CPU onnxruntime.dll), allowing the neural
// worker subprocess to cleanly load the DirectML onnxruntime.dll side-by-side.
func PrepareVCRuntimeOnly() (closeFn func(), err error) {
	loaded, err := prepareLocalVCRuntimeOnly()
	if err != nil {
		return nil, err
	}
	return loaded.close, nil
}
