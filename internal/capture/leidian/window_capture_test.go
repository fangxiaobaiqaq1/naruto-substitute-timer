package leidian

import (
	"context"
	"errors"
	"image"
	"sync"
	"testing"
	"time"
)

func TestBlockedWindowCaptureAllowsFallbackAndDiscardsLateFrame(t *testing.T) {
	slot := make(chan struct{}, 1)
	started := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	returned := make(chan error, 1)
	go func() {
		_, err := captureWindowWithin(ctx, slot, func() (*image.RGBA, error) {
			close(started)
			<-release
			return image.NewRGBA(image.Rect(0, 0, 1, 1)), nil
		})
		returned <- err
	}()
	<-started
	cancel()
	select {
	case err := <-returned:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled capture: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("capture still waiting for PrintWindow")
	}
	img, err := captureWindowWithin(t.Context(), slot, func() (*image.RGBA, error) {
		t.Error("started another native capture while a timed-out one was pending")
		return nil, nil
	})
	if err == nil || img != nil {
		t.Fatal("expected busy window to allow immediate ADB fallback")
	}
	unblock()
	// Join the native call by taking its slot before starting a new request.
	slot <- struct{}{}
	<-slot
	want := image.NewRGBA(image.Rect(0, 0, 2, 2))
	got, err := captureWindowWithin(t.Context(), slot, func() (*image.RGBA, error) { return want, nil })
	if err != nil || got != want {
		t.Fatalf("expected only the new frame, got %p, %v", got, err)
	}
}
