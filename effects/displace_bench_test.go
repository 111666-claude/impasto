package effects

import (
	"image"
	"image/color"
	"testing"

	"github.com/odevine/impasto/raster"
)

// benchLayer returns an opaque buffer with a transparent frame, matching the
// displacement tests' shape
func benchLayer(size int) *raster.Buffer {
	b := raster.MustNewBuffer(size, size)
	for y := 1; y < size-1; y++ {
		for x := 1; x < size-1; x++ {
			b.Set(x, y, 0.7, 0.3, 0.2, 1)
		}
	}
	return b
}

// benchMap returns a map whose codes sweep across both channels
func benchMap(size int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			m.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / size),
				G: uint8((y * 255) / size),
				B: 128, A: 255,
			})
		}
	}
	return m
}

func BenchmarkDisplaceNearest(b *testing.B) {
	const size = 512
	layer, m := benchLayer(size), benchMap(size)
	d := &DisplaceMap{Map: m, ScaleX: 4, ScaleY: 4}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := d.Apply(layer); out == nil {
			b.Fatal("nil output")
		}
	}
}

func BenchmarkDisplaceBilinear(b *testing.B) {
	const size = 512
	layer, m := benchLayer(size), benchMap(size)
	d := &DisplaceMap{Map: m, ScaleX: 4, ScaleY: 4, Sampling: Bilinear}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if out := d.Apply(layer); out == nil {
			b.Fatal("nil output")
		}
	}
}
