//go:build !linux

package screensaver

import (
	"fmt"
	"image"
)

// RenderFunc produces a portrait grayscale screensaver image sized (w x h).
type RenderFunc func(w, h int) (*image.Gray, error)

func QueryStatus() Status {
	return Status{}
}

func Enable(_, _, _ string, _ ...string) error {
	return fmt.Errorf("screensaver daemon is only supported on Linux/Kindle")
}

func Disable(_ string) error {
	return nil
}

func RunDaemon(_, _ string, _ RenderFunc) error {
	return fmt.Errorf("screensaver daemon is only supported on Linux/Kindle")
}
