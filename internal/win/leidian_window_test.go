//go:build windows

package win

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

func TestLeidianRenderStaysWithSelectedInstance(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Built-in STATIC windows let us use real HWNDs and root/visibility checks
	// without an installed emulator. Keep the test windows offscreen.
	create := user32.NewProc("CreateWindowExW")
	destroy := user32.NewProc("DestroyWindow")
	class, _ := syscall.UTF16PtrFromString("STATIC")
	newWindow := func(parent uintptr, width, height int) uintptr {
		t.Helper()
		const visible = 0x10000000
		const popup = 0x80000000
		const child = 0x40000000
		const whiteRect = 6 // SS_WHITERECT paints the client area white.
		const noActivate = 0x08000000
		const toolWindow = 0x80
		style := uintptr(visible | popup)
		x := -30000
		if parent != 0 {
			style, x = visible|child|whiteRect, 0
		}
		hwnd, _, err := create.Call(noActivate|toolWindow, uintptr(unsafe.Pointer(class)), 0, style,
			uintptr(x), 0, uintptr(width), uintptr(height), parent, 0, 0, 0)
		if hwnd == 0 {
			t.Fatalf("CreateWindowEx: %v", err)
		}
		return hwnd
	}
	top := newWindow(0, 800, 600)
	defer destroy.Call(top)
	other := newWindow(0, 800, 600)
	defer destroy.Call(other)
	render := newWindow(top, 800, 450)
	unrelated := newWindow(other, 800, 450)
	small := newWindow(top, 399, 300)
	pid := os.Getpid()
	if got, err := FindLeidianRender(top, render, 0, pid); got != render || err != nil {
		t.Fatalf("selected instance: got %#x, %v", got, err)
	}
	img, err := CaptureLeidianClient(render, top, pid)
	if err != nil {
		t.Fatalf("capture selected window: %v", err)
	}
	if img.Rect.Dx() != 800 || img.Rect.Dy() != 450 {
		t.Fatalf("window capture bounds = %v", img.Rect)
	}
	if pixel := img.RGBAAt(400, 225); pixel.R < 220 || pixel.G < 220 || pixel.B < 220 || pixel.A != 255 {
		t.Fatalf("white test window center = %v", pixel)
	}
	for _, tc := range []struct {
		name              string
		top, bind, cached uintptr
		pid               int
	}{
		{"unknown instance", 0, 0, unrelated, pid},
		{"reused PID mismatch", top, render, render, pid + 1},
		{"another instance in same process", top, unrelated, unrelated, pid},
		{"too small for analyzer", top, small, small, pid},
	} {
		if got, err := FindLeidianRender(tc.top, tc.bind, tc.cached, tc.pid); got != 0 || err == nil {
			t.Fatalf("%s: got %#x, %v", tc.name, got, err)
		}
	}
	const swMinimize = 6
	procShowWindow.Call(top, swMinimize)
	if got, err := FindLeidianRender(top, render, render, pid); got != 0 || !errors.Is(err, ErrLeidianWindowUnavailable) {
		t.Fatalf("minimized cached render: got %#x, %v", got, err)
	}
}
