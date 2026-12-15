//go:build !linux

package epd

import (
	"fmt"
	"image"
)

// FBDisplay is unavailable on non-Linux hosts; use PNGPreview for desktop rendering.
type FBDisplay struct{}

func Open(_ string) (*FBDisplay, error) {
	return nil, fmt.Errorf("linux framebuffer /dev/fb0 is only supported on Linux")
}

func (d *FBDisplay) Width() int  { return 1072 }
func (d *FBDisplay) Height() int { return 1448 }
func (d *FBDisplay) Blit(_ *image.Gray, _ image.Rectangle, _ RefreshMode) error {
	return fmt.Errorf("not supported on non-linux")
}
func (d *FBDisplay) Close() error { return nil }
