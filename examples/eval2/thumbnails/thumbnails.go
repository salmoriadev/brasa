// Package thumbnails makes small versions of pictures.
package thumbnails

import (
	"fmt"
	"image"
	"image/color"
	"net/http"
	"strconv"
)

// Shrink returns the picture with the given width and height. Each pixel is the
// average of the ones it replaces. The picture must be at least that big.
func Shrink(picture image.Image, width, height int) *image.RGBA {
	small := image.NewRGBA(image.Rect(0, 0, width, height))
	size := picture.Bounds()
	for y := range height {
		for x := range width {
			small.SetRGBA(x, y, average(picture, image.Rect(
				size.Min.X+x*size.Dx()/width, size.Min.Y+y*size.Dy()/height,
				size.Min.X+(x+1)*size.Dx()/width, size.Min.Y+(y+1)*size.Dy()/height)))
		}
	}
	return small
}

func average(picture image.Image, area image.Rectangle) color.RGBA {
	var red, green, blue, alpha uint32
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			r, g, b, a := picture.At(x, y).RGBA()
			red, green, blue, alpha = red+r>>8, green+g>>8, blue+b>>8, alpha+a>>8
		}
	}
	n := uint32(area.Dx() * area.Dy())                                                                 //nolint:gosec // never negative
	return color.RGBA{R: uint8(red / n), G: uint8(green / n), B: uint8(blue / n), A: uint8(alpha / n)} //nolint:gosec // averages of bytes
}

// New returns the service with some pictures.
func New() http.Handler {
	pictures := make([]image.Image, 4)
	for p := range pictures {
		picture := image.NewNRGBA(image.Rect(0, 0, 320, 240))
		for i := range picture.Pix {
			picture.Pix[i] = uint8((i*(p+3) + i/320) % 256)
			if i%4 == 3 {
				picture.Pix[i] = 255
			}
		}
		pictures[p] = picture
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pictures/{picture}/small", func(w http.ResponseWriter, r *http.Request) {
		picture, err := strconv.Atoi(r.PathValue("picture"))
		if err != nil || picture < 0 || picture >= len(pictures) {
			http.Error(w, "picture not found", http.StatusNotFound)
			return
		}
		small := Shrink(pictures[picture], 64, 48)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = fmt.Fprintf(w, "RGBA %d %d\n", small.Rect.Dx(), small.Rect.Dy())
		_, _ = w.Write(small.Pix)
	})
	return mux
}
