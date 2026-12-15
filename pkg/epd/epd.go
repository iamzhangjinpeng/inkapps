package epd

import "image"

// RefreshMode controls how the e-ink controller updates the panel.
type RefreshMode int

const (
	// RefreshPartial uses fast non-flashing grayscale update (ideal for menus / quick UI).
	RefreshPartial RefreshMode = iota
	// RefreshFull uses flashing GC16 full refresh to eliminate ghosting (ideal for card flips).
	RefreshFull
)

// Display abstracts an e-ink framebuffer (or a desktop preview target).
type Display interface {
	Width() int
	Height() int
	// Blit copies img (within rect; if rect.Empty(), full screen) to the display and refreshes it.
	Blit(img *image.Gray, rect image.Rectangle, mode RefreshMode) error
	Close() error
}
