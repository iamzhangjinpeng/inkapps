package input

// EventKind categorizes a parsed touch gesture.
type EventKind int

const (
	EventNone EventKind = iota
	EventTap
	EventSwipeLeft
	EventSwipeRight
	EventSwipeUp
	EventSwipeDown
)

// Event represents a single screen-space gesture event.
type Event struct {
	Kind   EventKind
	X, Y   int // release (or tap) position in screen pixels
	StartX int
	StartY int
}

// Reader yields touch events until closed.
type Reader interface {
	Events() <-chan Event
	Close() error
}
