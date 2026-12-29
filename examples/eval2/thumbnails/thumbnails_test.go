package thumbnails

import (
	"image"
	"image/color"
	"testing"
)

func TestShrink(t *testing.T) {
	picture := image.NewNRGBA(image.Rect(10, 10, 14, 12))
	for y := 10; y < 12; y++ {
		for x := 10; x < 14; x++ {
			c := color.NRGBA{R: 200, A: 255}
			if x >= 12 {
				c = color.NRGBA{G: uint8(100 * (y - 10)), B: 40, A: 255}
			}
			picture.SetNRGBA(x, y, c)
		}
	}
	small := Shrink(picture, 2, 1)
	if got, want := small.Bounds(), image.Rect(0, 0, 2, 1); got != want {
		t.Fatalf("size = %v, want %v", got, want)
	}
	for x, want := range []color.RGBA{{R: 200, A: 255}, {G: 50, B: 40, A: 255}} {
		if got := small.RGBAAt(x, 0); got != want {
			t.Errorf("pixel %d = %v, want %v", x, got, want)
		}
	}
}

func BenchmarkShrink(b *testing.B) {
	picture := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	for i := range picture.Pix {
		picture.Pix[i] = uint8(i)
	}
	b.ReportAllocs()
	for b.Loop() {
		if Shrink(picture, 10, 10) == nil {
			b.Fatal("no picture")
		}
	}
}
