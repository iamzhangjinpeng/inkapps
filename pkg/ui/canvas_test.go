package ui

import (
	"reflect"
	"testing"
)

func TestCanvasDrawingPrimitives(t *testing.T) {
	c := NewCanvas(40, 40, 0xFF)
	if c.Width() != 40 || c.Height() != 40 {
		t.Fatalf("unexpected canvas size %dx%d", c.Width(), c.Height())
	}
	if got := c.Img.GrayAt(0, 0).Y; got != 0xFF {
		t.Fatalf("expected white background, got %d", got)
	}

	c.FillRect(5, 5, 10, 10, 0x20)
	if got := c.Img.GrayAt(10, 10).Y; got != 0x20 {
		t.Fatalf("FillRect interior expected 0x20, got %d", got)
	}
	if got := c.Img.GrayAt(4, 4).Y; got != 0xFF {
		t.Fatalf("FillRect exterior should remain white, got %d", got)
	}

	// Out-of-bounds SetGray / BlendGray should not panic
	c.SetGray(-1, -1, 0)
	c.SetGray(100, 100, 0)
	c.BlendGray(10, 10, 0xFF, 0.5)
	if got := c.Img.GrayAt(10, 10).Y; got < 130 || got > 150 {
		t.Fatalf("BlendGray(0x20, 0xFF, 0.5) expected ~144, got %d", got)
	}

	// Rounded rect corners stay outside fill while center is filled
	c2 := NewCanvas(40, 40, 0xFF)
	c2.FillRoundedRect(4, 4, 32, 32, 10, 0x00)
	if got := c2.Img.GrayAt(20, 20).Y; got != 0x00 {
		t.Fatalf("FillRoundedRect center expected 0, got %d", got)
	}
	if got := c2.Img.GrayAt(4, 4).Y; got != 0xFF {
		t.Fatalf("FillRoundedRect outer corner pixel expected white, got %d", got)
	}
}

func TestTokenizeForWrapCJKAndNoOrphanPunct(t *testing.T) {
	got := tokenizeForWrap("你好，世界！Hello world.")
	want := []string{"你", "好，", "世", "界！", "Hello", " ", "world."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokenizeForWrap() = %#v, want %#v", got, want)
	}
}

func TestTokenizeForWrapAttachesClosingBrackets(t *testing.T) {
	got := tokenizeForWrap("《答案之书》测试")
	want := []string{"《", "答", "案", "之", "书》", "测", "试"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokenizeForWrap() = %#v, want %#v", got, want)
	}
}
