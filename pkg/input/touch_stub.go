//go:build !linux

package input

import "fmt"

type TouchReader struct{}

func OpenTouch(_ string, _, _ int) (*TouchReader, error) {
	return nil, fmt.Errorf("linux evdev touch input is only supported on Linux")
}

func (tr *TouchReader) Events() <-chan Event { return nil }
func (tr *TouchReader) Close() error         { return nil }

func WatchPowerKey() (<-chan struct{}, func()) {
	return make(chan struct{}), func() {}
}
