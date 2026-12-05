package leidian

import (
	"context"
	"errors"
	"image"

	"narutotimer/internal/safego"
)

// PrintWindow is synchronous and Windows offers no way to cancel it. Share
// one slot across clients so even switching instances cannot pile up blocked
// native calls. Each request has its own reply and discards late images.
var windowCaptureSlot = make(chan struct{}, 1)

func captureWindowWithin(ctx context.Context, slot chan struct{}, capture func() (*image.RGBA, error)) (*image.RGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case slot <- struct{}{}:
	default:
		return nil, errors.New("雷电窗口仍在截图")
	}

	type result struct {
		img *image.RGBA
		err error
	}
	reply := make(chan result, 1)
	go func() {
		var frame result
		defer func() {
			if p := safego.Recovered(recover()); p != nil {
				safego.Report("雷电窗口截图", p)
				frame = result{err: p}
			}
			<-slot
			reply <- frame
		}()
		if frame.err = ctx.Err(); frame.err == nil {
			frame.img, frame.err = capture()
		}
	}()
	select {
	case frame := <-reply:
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return frame.img, frame.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
