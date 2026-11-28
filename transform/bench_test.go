package transform

import (
	"testing"

	"github.com/odevine/impasto/raster"
)

func benchWarp(b *testing.B, s Sampling) {
	src := raster.MustNewBuffer(512, 512)
	for i := range src.Pix {
		src.Pix[i] = 0.5
	}
	m := Translate(20, 14).Multiply(Rotate(0.21)).Multiply(Scale(1.25, 0.9))
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if _, _, err := Warp(src, m, s); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWarpNearest(b *testing.B)  { benchWarp(b, NearestNeighbor) }
func BenchmarkWarpBilinear(b *testing.B) { benchWarp(b, Bilinear) }
