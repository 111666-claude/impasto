package effects

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/odevine/impasto/raster"
)

// stripeColors are the three opaque colors of the horizontal-bar test image,
// red green blue from top to bottom
var stripeColors = [3][3]float32{
	{0.8, 0.1, 0.1},
	{0.1, 0.8, 0.1},
	{0.1, 0.1, 0.8},
}

// stripes builds a w by h image of three opaque horizontal color bars, each a
// whole number of rows tall, with a fully transparent one-pixel frame so edge
// sampling has somewhere transparent to pull in. Bars occupy rows 1..h-2.
func stripes(t *testing.T, w, h int) *raster.Buffer {
	t.Helper()
	b := raster.MustNewBuffer(w, h)
	inner := h - 2
	for y := 1; y < h-1; y++ {
		c := stripeColors[(y-1)*3/inner]
		for x := 1; x < w-1; x++ {
			b.Set(x, y, c[0], c[1], c[2], 1)
		}
	}
	return b
}

// constMap builds an NRGBA map whose red and green codes are constant
func constMap(w, h int, r, g uint8) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: 128, A: 255})
		}
	}
	return m
}

// TestDisplaceNearestMovesEveryBarOnePixel warps the three bars with a constant
// horizontal map of code 255 at strength 1, so every visible pixel must come
// from exactly one column to its left, and the rightmost column goes transparent
func TestDisplaceNearestMovesEveryBarOnePixel(t *testing.T) {
	const w, h = 9, 7
	layer := stripes(t, w, h)
	d := &DisplaceMap{Map: constMap(w, h, 255, 128), ScaleX: 1, ScaleY: 1}
	out := d.Apply(layer)
	if !out.SameSize(layer) {
		t.Fatalf("output size = %dx%d, want %dx%d", out.Width, out.Height, w, h)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := out.At(x, y)
			sr, sg, sb, sa := layer.At(x-1, y)
			if r != sr || g != sg || b != sb || a != sa {
				t.Fatalf("(%d,%d) = (%v,%v,%v,%v), want source (%d,%d) (%v,%v,%v,%v)",
					x, y, r, g, b, a, x-1, y, sr, sg, sb, sa)
			}
		}
	}
	// The left edge pulls from one column past the frame, so it is vacated and
	// transparent; every other pixel is an exact copy of its source
	if _, _, _, a := out.At(0, 3); a != 0 {
		t.Errorf("vacated left edge alpha = %v, want 0", a)
	}
}

// TestDisplaceVerticalAndNegativeStrength checks the green channel and that a
// negative strength reverses the direction, again by an exact pixel
func TestDisplaceVerticalAndNegativeStrength(t *testing.T) {
	const w, h = 7, 8
	layer := stripes(t, w, h)

	down := (&DisplaceMap{Map: constMap(w, h, 128, 255), ScaleX: 1, ScaleY: 1}).Apply(layer)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := down.At(x, y)
			sr, sg, sb, sa := layer.At(x, y-1)
			if r != sr || g != sg || b != sb || a != sa {
				t.Fatalf("down warp at (%d,%d) did not match source row %d", x, y, y-1)
			}
		}
	}

	// Code 0 at strength 1 pulls from one row below; an explicit negative
	// strength with code 255 must do the same
	up := (&DisplaceMap{Map: constMap(w, h, 128, 0), ScaleX: 1, ScaleY: 1}).Apply(layer)
	neg := (&DisplaceMap{Map: constMap(w, h, 128, 255), ScaleX: 1, ScaleY: -1}).Apply(layer)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ur, ug, ub, ua := up.At(x, y)
			nr, ng, nb, na := neg.At(x, y)
			if ur != nr || ug != ng || ub != nb || ua != na {
				t.Fatalf("code 0 and negative strength differ at (%d,%d)", x, y)
			}
		}
	}
}

// TestDisplaceZeroStrengthIsIdentity pins the bit-exact no-op promise, including
// when the map is nil, empty, or only one strength is live but neutral
func TestDisplaceZeroStrengthIsIdentity(t *testing.T) {
	layer := stripes(t, 10, 8)
	cases := map[string]*DisplaceMap{
		"zero strengths": {Map: constMap(10, 8, 0, 255), ScaleX: 0, ScaleY: 0},
		"nil map":        {ScaleX: 4, ScaleY: 4},
		"empty map":      {Map: image.NewNRGBA(image.Rect(0, 0, 0, 0)), ScaleX: 4, ScaleY: 4},
		"NaN strengths":  {Map: constMap(10, 8, 255, 0), ScaleX: float32(math.NaN()), ScaleY: float32(math.Inf(1))},
		"both non-finite": {
			Map: constMap(10, 8, 255, 255), ScaleX: float32(math.NaN()), ScaleY: float32(math.Inf(-1)),
		},
	}
	for name, d := range cases {
		t.Run(name, func(t *testing.T) {
			out := d.Apply(layer)
			if out != layer {
				t.Fatal("a no-op displacement must hand back the same buffer")
			}
			if &out.Pix[0] != &layer.Pix[0] {
				t.Fatal("the no-op path must not allocate a buffer")
			}
		})
	}
}

// TestDisplaceBilinearHalfPixel requires the half shift to be the exact average
// of the two neighbors, premultiplied alpha included
func TestDisplaceBilinearHalfPixel(t *testing.T) {
	const w, h = 8, 6
	layer := stripes(t, w, h)
	// Code 255 at strength 0.5 shifts by exactly half a pixel
	d := &DisplaceMap{Map: constMap(w, h, 255, 128), ScaleX: 0.5, ScaleY: 1, Sampling: Bilinear}
	out := d.Apply(layer)
	for y := 1; y < h-1; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := out.At(x, y)
			r0, g0, b0, a0 := layer.At(x, y)
			r1, g1, b1, a1 := layer.At(x-1, y)
			want := func(v0, v1 float32) float32 { return (v0 + v1) * 0.5 }
			if r != want(r0, r1) || g != want(g0, g1) || b != want(b0, b1) || a != want(a0, a1) {
				t.Fatalf("(%d,%d) = (%v,%v,%v,%v), want the half-pixel average", x, y, r, g, b, a)
			}
		}
	}
}

// TestDisplaceBilinearBlendsTransparentEdge checks the premultiplied fade where
// the half shift straddles the transparent frame
func TestDisplaceBilinearBlendsTransparentEdge(t *testing.T) {
	layer := stripes(t, 7, 5)
	d := &DisplaceMap{Map: constMap(7, 5, 255, 128), ScaleX: 0.5, ScaleY: 1, Sampling: Bilinear}
	out := d.Apply(layer)
	// Column 1 samples half the transparent frame at x=0 and half column 1
	if _, _, _, a := out.At(1, 2); math.Abs(float64(a-0.5)) > 1e-6 {
		t.Errorf("edge alpha = %v, want 0.5", a)
	}
}

// TestDisplaceMapBoundsDiffer covers a map smaller than the layer: covered
// pixels warp, uncovered pixels keep their source position
func TestDisplaceMapBoundsDiffer(t *testing.T) {
	const w, h = 10, 8
	layer := stripes(t, w, h)
	small := constMap(4, 3, 255, 128) // a constant +1 x shift over its own rect
	d := &DisplaceMap{Map: small, ScaleX: 1, ScaleY: 1}
	out := d.Apply(layer)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sx := x
			if image.Pt(x, y).In(small.Rect) {
				sx = x - 1
			}
			r, g, b, a := out.At(x, y)
			sr, sg, sb, sa := layer.At(sx, y)
			if r != sr || g != sg || b != sb || a != sa {
				t.Fatalf("(%d,%d) mismatch: got (%v,%v,%v,%v) want source x=%d (%v,%v,%v,%v)",
					x, y, r, g, b, a, sx, sr, sg, sb, sa)
			}
		}
	}
}

// TestDisplaceMapLargerThanLayer only reads the region overlapping the layer
func TestDisplaceMapLargerThanLayer(t *testing.T) {
	layer := stripes(t, 6, 5)
	big := constMap(20, 20, 255, 128)
	out := (&DisplaceMap{Map: big, ScaleX: 1, ScaleY: 1}).Apply(layer)
	for y := 0; y < 5; y++ {
		for x := 0; x < 6; x++ {
			sr, sg, sb, sa := layer.At(x-1, y)
			r, g, b, a := out.At(x, y)
			if r != sr || g != sg || b != sb || a != sa {
				t.Fatalf("(%d,%d) did not take the overlapping map value", x, y)
			}
		}
	}
}

// TestDisplaceOutOfRangeIsTransparent checks samples past every edge under both
// samplers come out transparent black rather than clamped or wrapped
func TestDisplaceOutOfRangeIsTransparent(t *testing.T) {
	layer := stripes(t, 6, 5)
	// A positive pull vacates the left and top edges, a negative pull the right
	// and bottom ones; both must sample transparent black rather than wrap
	cases := map[string]*DisplaceMap{
		"positive pull": {Map: constMap(6, 5, 255, 255), ScaleX: 2, ScaleY: 2},
		"negative pull": {Map: constMap(6, 5, 0, 0), ScaleX: 2, ScaleY: 2},
	}
	wantClear := map[string][]image.Point{
		"positive pull": {{0, 0}, {0, 4}, {5, 0}},
		"negative pull": {{5, 4}, {0, 4}, {5, 0}},
	}
	for name, base := range cases {
		for _, s := range []Sampling{Nearest, Bilinear} {
			d := *base
			d.Sampling = s
			out := d.Apply(layer)
			for _, p := range wantClear[name] {
				r, g, b, a := out.At(p.X, p.Y)
				if r != 0 || g != 0 || b != 0 || a != 0 {
					t.Fatalf("%s/%v: corner %v = (%v,%v,%v,%v), want transparent black", name, s, p, r, g, b, a)
				}
			}
		}
	}
}

// TestDisplaceSemiTransparentPixelsResample verifies partial alpha is carried
// through unchanged by an integer nearest shift and blended by a bilinear one
func TestDisplaceSemiTransparentPixelsResample(t *testing.T) {
	layer := raster.MustNewBuffer(5, 3)
	layer.Set(2, 1, 0.4, 0.2, 0.1, 0.5) // premultiplied
	hard := (&DisplaceMap{Map: constMap(5, 3, 255, 128), ScaleX: 1, ScaleY: 1}).Apply(layer)
	if r, g, b, a := hard.At(3, 1); r != 0.4 || g != 0.2 || b != 0.1 || a != 0.5 {
		t.Fatalf("nearest moved pixel = (%v,%v,%v,%v), want the original", r, g, b, a)
	}
	soft := (&DisplaceMap{Map: constMap(5, 3, 255, 128), ScaleX: 0.5, ScaleY: 1, Sampling: Bilinear}).Apply(layer)
	if r, g, b, a := soft.At(2, 1); r != 0.2 || g != 0.1 || b != 0.05 || a != 0.25 {
		t.Fatalf("bilinear half of premultiplied pixel = (%v,%v,%v,%v), want half values", r, g, b, a)
	}
}

// TestDisplaceDoesNotMutateInputs pins that neither the layer nor the map is
// written to
func TestDisplaceDoesNotMutateInputs(t *testing.T) {
	layer := stripes(t, 8, 6)
	m := constMap(8, 6, 255, 0)
	layerBefore := append([]float32(nil), layer.Pix...)
	mapBefore := append([]uint8(nil), m.Pix...)
	_ = (&DisplaceMap{Map: m, ScaleX: 2, ScaleY: 2, Sampling: Bilinear}).Apply(layer)
	for i, v := range layer.Pix {
		if v != layerBefore[i] {
			t.Fatalf("layer mutated at %d", i)
		}
	}
	for i, v := range m.Pix {
		if v != mapBefore[i] {
			t.Fatalf("map mutated at %d", i)
		}
	}
}

// TestDisplaceNonFiniteAxisIsNeutral warps only the x axis while the y strength
// is NaN, so no row may shift even though columns do
func TestDisplaceNonFiniteAxisIsNeutral(t *testing.T) {
	layer := stripes(t, 8, 6)
	d := &DisplaceMap{Map: constMap(8, 6, 255, 0), ScaleX: 1, ScaleY: float32(math.NaN())}
	out := d.Apply(layer)
	for y := 0; y < 6; y++ {
		for x := 0; x < 8; x++ {
			sr, sg, sb, sa := layer.At(x-1, y)
			r, g, b, a := out.At(x, y)
			if r != sr || g != sg || b != sb || a != sa {
				t.Fatalf("(%d,%d) shifted on the NaN y axis or mismatched x", x, y)
			}
		}
	}
}

// TestDisplaceRendersNoContribution keeps it usable inside an ordinary
// []Effect list: Render contributes nothing, Apply does the work
func TestDisplaceRendersNoContribution(t *testing.T) {
	d := &DisplaceMap{Map: constMap(4, 4, 255, 128), ScaleX: 1, ScaleY: 1}
	if rs := d.Render(stripes(t, 4, 4)); rs != nil {
		t.Fatalf("Render = %v, want nil", rs)
	}
	if d.Bleed() != 0 {
		t.Fatalf("Bleed = %d, want 0", d.Bleed())
	}
	if _, ok := AsContentEffect(d); !ok {
		t.Fatal("DisplaceMap must be a ContentEffect")
	}
}

// TestDisplaceSortsFirst pins the content transform ahead of every paint effect
func TestDisplaceSortsFirst(t *testing.T) {
	list := []Effect{
		&DropShadow{},
		&DisplaceMap{},
		&ColorOverlay{},
	}
	got := Sort(list)
	if _, ok := got[0].(*DisplaceMap); !ok {
		t.Fatalf("first = %T, want *DisplaceMap", got[0])
	}
}

// TestDisplaceGrayMapDrivesBothAxes makes sure a single-channel Gray image feeds
// both the red and green displacement channels
func TestDisplaceGrayMapDrivesBothAxes(t *testing.T) {
	layer := stripes(t, 6, 6)
	gray := image.NewGray(image.Rect(0, 0, 6, 6))
	for i := range gray.Pix {
		gray.Pix[i] = 255
	}
	out := (&DisplaceMap{Map: gray, ScaleX: 1, ScaleY: 1}).Apply(layer)
	for y := 0; y < 6; y++ {
		for x := 0; x < 6; x++ {
			sr, sg, sb, sa := layer.At(x-1, y-1)
			r, g, b, a := out.At(x, y)
			if r != sr || g != sg || b != sb || a != sa {
				t.Fatalf("gray map at (%d,%d) did not shift both axes", x, y)
			}
		}
	}
}
