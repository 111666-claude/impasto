package transform

import (
	"errors"
	"image"
	"math"
	"testing"

	"github.com/odevine/impasto/raster"
)

func approx(got, want, eps float32) bool {
	return math.Abs(float64(got-want)) <= float64(eps)
}

// TestApplyConstructors checks the six-float mapping of every constructor by
// hand on one point
func TestApplyConstructors(t *testing.T) {
	cases := []struct {
		name string
		m    Affine
		x, y float32
		want [2]float32
	}{
		{"identity", Identity(), 3, -7, [2]float32{3, -7}},
		{"translate", Translate(4, -2), 1, 1, [2]float32{5, -1}},
		{"scale", Scale(2, 3), 2, -1, [2]float32{4, -3}},
		{"shear", Shear(0.5, 2), 2, 4, [2]float32{4, 8}},
	}
	for _, c := range cases {
		gx, gy := c.m.Apply(c.x, c.y)
		if !approx(gx, c.want[0], 1e-6) || !approx(gy, c.want[1], 1e-6) {
			t.Errorf("%s: Apply(%v,%v) = (%v,%v), want %v", c.name, c.x, c.y, gx, gy, c.want)
		}
	}
	// Rotate(pi/2): (1,0) -> (0,1), (0,1) -> (-1,0)
	r := Rotate(math.Pi / 2)
	gx, gy := r.Apply(1, 0)
	if !approx(gx, 0, 1e-6) || !approx(gy, 1, 1e-6) {
		t.Errorf("rotate (1,0) = (%v,%v), want (0,1)", gx, gy)
	}
	gx, gy = r.Apply(0, 1)
	if !approx(gx, -1, 1e-6) || !approx(gy, 0, 1e-6) {
		t.Errorf("rotate (0,1) = (%v,%v), want (-1,0)", gx, gy)
	}
}

// TestMultiplyOrder pins that m.Multiply(n) applies n first, then m, the
// convention every composed transform in canvas relies on
func TestMultiplyOrder(t *testing.T) {
	s := Scale(2, 3)
	tr := Translate(10, 20)
	got := tr.Multiply(s) // scale, then translate
	gx, gy := got.Apply(1, 1)
	if !approx(gx, 12, 1e-6) || !approx(gy, 23, 1e-6) {
		t.Errorf("translate after scale = (%v,%v), want (12,23)", gx, gy)
	}
	got = s.Multiply(tr) // translate, then scale
	gx, gy = got.Apply(1, 1)
	if !approx(gx, 22, 1e-6) || !approx(gy, 63, 1e-6) {
		t.Errorf("scale after translate = (%v,%v), want (22,63)", gx, gy)
	}
}

// TestInvertRoundTrip inverts several maps and checks the composite is identity
// to float32 precision
func TestInvertRoundTrip(t *testing.T) {
	ms := []Affine{
		Translate(4, -8),
		Scale(2, -3),
		Rotate(0.7),
		Shear(0.25, 1.5),
		Translate(3, -2).Multiply(Rotate(0.9)).Multiply(Scale(1.5, 0.5)).Multiply(Shear(0.3, 0.1)),
	}
	for i, m := range ms {
		inv, err := m.Invert()
		if err != nil {
			t.Fatalf("case %d: invert: %v", i, err)
		}
		back := m.Multiply(inv)
		for _, p := range [][2]float32{{0, 0}, {1, 1}, {-7, 3}} {
			x, y := back.Apply(p[0], p[1])
			if !approx(x, p[0], 1e-5) || !approx(y, p[1], 1e-5) {
				t.Errorf("case %d: round trip on %v = (%v,%v)", i, p, x, y)
			}
		}
	}
}

func TestInvertErrors(t *testing.T) {
	if _, err := (Affine{A: 1, B: 2, D: 2, E: 4}).Invert(); !errors.Is(err, ErrSingular) {
		t.Errorf("singular invert error = %v, want ErrSingular", err)
	}
	bad := Affine{A: 1, E: 1, C: float32(math.NaN())}
	if _, err := bad.Invert(); !errors.Is(err, ErrNonFinite) {
		t.Errorf("non-finite invert error = %v, want ErrNonFinite", err)
	}
}

// fourColors builds the hand-checkable 2x2 block:
//
//	| red   green |
//	| blue  white |
func fourColors() *raster.Buffer {
	b := raster.MustNewBuffer(2, 2)
	put := func(x, y int, r, g, bl, a float32) {
		i := (y*b.Width + x) * 4
		b.Pix[i], b.Pix[i+1], b.Pix[i+2], b.Pix[i+3] = r, g, bl, a
	}
	put(0, 0, 1, 0, 0, 1)
	put(1, 0, 0, 1, 0, 1)
	put(0, 1, 0, 0, 1, 1)
	put(1, 1, 1, 1, 1, 1)
	return b
}

// TestWarpIdentityUntouched verifies the default mapping produces the same
// buffer, same position, with neither sampling method touching the source
func TestWarpIdentityUntouched(t *testing.T) {
	src := fourColors()
	before := src.Clone()
	for _, s := range []Sampling{NearestNeighbor, Bilinear} {
		out, at, err := Warp(src, Identity(), s)
		if err != nil {
			t.Fatalf("sampling %v: %v", s, err)
		}
		if at != (image.Point{}) {
			t.Errorf("sampling %v: origin = %v, want (0,0)", s, at)
		}
		if !out.SameSize(src) {
			t.Fatalf("sampling %v: size = %dx%d, want 2x2", s, out.Width, out.Height)
		}
		for i := range src.Pix {
			if out.Pix[i] != src.Pix[i] {
				t.Fatalf("sampling %v: identity changed pixel channel %d", s, i)
			}
		}
	}
	for i := range src.Pix {
		if src.Pix[i] != before.Pix[i] {
			t.Fatalf("Warp wrote to the source at channel %d", i)
		}
	}
}

// TestWarpRotateQuarter is the hand-checked headline case. A 90-degree turn
// maps centers
//
//	red   (0.5,0.5) -> (-0.5, 0.5)
//	green (1.5,0.5) -> (-0.5, 1.5)
//	blue  (0.5,1.5) -> (-1.5, 0.5)
//	white (1.5,1.5) -> (-1.5, 1.5)
//
// so the tight bounds are x in [-2,0), y in [0,2), and the 2x2 output reads
//
//	| blue  red   |
//	| white green |
func TestWarpRotateQuarter(t *testing.T) {
	src := fourColors()
	out, at, err := Warp(src, Rotate(math.Pi/2), NearestNeighbor)
	if err != nil {
		t.Fatal(err)
	}
	if at != image.Pt(-2, 0) {
		t.Errorf("origin = %v, want (-2,0)", at)
	}
	if out.Width != 2 || out.Height != 2 {
		t.Fatalf("size = %dx%d, want tight 2x2", out.Width, out.Height)
	}
	want := [4][3]float32{
		{0, 0, 1}, // blue, top-left
		{1, 0, 0}, // red, top-right
		{1, 1, 1}, // white, bottom-left
		{0, 1, 0}, // green, bottom-right
	}
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			i := (y*2 + x) * 4
			r, g, b, a := out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3]
			w := want[y*2+x]
			if r != w[0] || g != w[1] || b != w[2] || a != 1 {
				t.Errorf("(%d,%d) = (%v,%v,%v,%v), want (%v,%v,%v,1)", x, y, r, g, b, a, w[0], w[1], w[2])
			}
		}
	}
}

// TestWarpTranslate verifies integer translations move the bounds and keep the
// pixels. Integer shifts land every output center back on a source center, so
// the output stays the same tight size, repositioned
func TestWarpTranslate(t *testing.T) {
	src := fourColors()
	out, at, err := Warp(src, Translate(5, 7), NearestNeighbor)
	if err != nil {
		t.Fatal(err)
	}
	if at != image.Pt(5, 7) {
		t.Errorf("origin = %v, want (5,7)", at)
	}
	if !out.SameSize(src) {
		t.Fatalf("size = %dx%d, want 2x2", out.Width, out.Height)
	}
	r, _, _, a := out.At(0, 0)
	if r != 1 || a != 1 {
		t.Errorf("translated top-left = (%v,...,%v), want red opaque", r, a)
	}
}

// TestWarpNearestOffEdge rotates a single pixel. The conservative box reaches
// cells whose sample points fall outside the source; those must stay
// transparent rather than clamp the edge, and trimming leaves just the one
// cell that sampled the source. Thirty degrees avoids the half-pixel tie a
// 45-degree turn creates on the nearest/neighbor boundary
func TestWarpNearestOffEdge(t *testing.T) {
	src := raster.MustNewBuffer(1, 1)
	src.Pix[0], src.Pix[1], src.Pix[2], src.Pix[3] = 0.6, 0.3, 0.1, 0.8
	out, at, err := Warp(src, Rotate(math.Pi/6), NearestNeighbor)
	if err != nil {
		t.Fatal(err)
	}
	if out.Width != 1 || out.Height != 1 {
		t.Fatalf("trimmed size = %dx%d, want 1x1", out.Width, out.Height)
	}
	if at != (image.Point{}) {
		t.Errorf("origin = %v, want (0,0)", at)
	}
	r, g, b, a := out.At(0, 0)
	if r != 0.6 || g != 0.3 || b != 0.1 || a != 0.8 {
		t.Errorf("pixel = (%v,%v,%v,%v), want the source unchanged", r, g, b, a)
	}
}

// TestWarpNearestOffEdgeTransparent checks sampling before trimming: rotating a
// fully opaque block makes the conservative box include cells whose sample
// points lie outside the source. Trimming only removes all-clear border rows
// and columns, so interior off-source cells survive as transparent, never a
// clamped edge color
func TestWarpNearestOffEdgeTransparent(t *testing.T) {
	out, _, err := Warp(fourColors(), Rotate(math.Pi/6), NearestNeighbor)
	if err != nil {
		t.Fatal(err)
	}
	foundClear := false
	for k := 0; k < out.Width*out.Height; k++ {
		if out.Pix[k*4+3] == 0 {
			foundClear = true
			if out.Pix[k*4] != 0 || out.Pix[k*4+1] != 0 || out.Pix[k*4+2] != 0 {
				t.Fatalf("off-edge cell %d carries color", k)
			}
		}
	}
	if !foundClear {
		t.Errorf("expected at least one transparent cell inside the trimmed box")
	}
}

// TestWarpNearestScale checks a 2x nearest upscaling lands each source pixel on
// a 2x2 block, and a downscale picks the nearest center
func TestWarpNearestScale(t *testing.T) {
	src := fourColors()
	out, at, err := Warp(src, Scale(2, 2), NearestNeighbor)
	if err != nil {
		t.Fatal(err)
	}
	if at != (image.Point{}) || out.Width != 4 || out.Height != 4 {
		t.Fatalf("got origin %v size %dx%d, want (0,0) 4x4", at, out.Width, out.Height)
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			sx, sy := x/2, y/2
			si := (sy*2 + sx) * 4
			di := (y*4 + x) * 4
			for k := 0; k < 4; k++ {
				if out.Pix[di+k] != src.Pix[si+k] {
					t.Fatalf("(%d,%d) channel %d does not match source (%d,%d)", x, y, k, sx, sy)
				}
			}
		}
	}
}

// TestWarpBilinearEdgeNoBlack is the fringe test. One semi-transparent colored
// pixel sits in a transparent 3x3 source, and a quarter-pixel shift makes
// every output center fall between source pixel centers, so every value is an
// actual blend. Blending in premultiplied space keeps each colored channel in
// proportion to its alpha: the straight color recovered from every partial
// pixel is the source's straight color, so no black is invented. Output whose
// taps all fall outside the source is transparent black
func TestWarpBilinearEdgeNoBlack(t *testing.T) {
	const cr, cg, cb, ca = 0.8, 0.4, 0.2, 0.5
	src := raster.MustNewBuffer(3, 3)
	// Colored center pixel (1,1), premultiplied
	i := (1*3 + 1) * 4
	src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = cr*ca, cg*ca, cb*ca, ca

	out, at, err := Warp(src, Translate(0.25, 0.25), Bilinear)
	if err != nil {
		t.Fatal(err)
	}
	// The shifted region covers [0.25,3.25); trimming leaves the 2x2 box of
	// cells around the colored pixel, at document (1,1)
	if at != image.Pt(1, 1) || out.Width != 2 || out.Height != 2 {
		t.Fatalf("got origin %v size %dx%d, want (1,1) 2x2", at, out.Width, out.Height)
	}
	for y := 0; y < out.Height; y++ {
		for x := 0; x < out.Width; x++ {
			di := (y*out.Width + x) * 4
			r, g, b, a := out.Pix[di], out.Pix[di+1], out.Pix[di+2], out.Pix[di+3]
			if a < 0 || a > ca+1e-6 {
				t.Errorf("(%d,%d) alpha %v outside [0,%v]", x, y, a, ca)
			}
			if a == 0 {
				if r != 0 || g != 0 || b != 0 {
					t.Errorf("(%d,%d) transparent pixel carries color (%v,%v,%v)", x, y, r, g, b)
				}
				continue
			}
			// Straight color recovered from the premultiplied pixel must match
			// the source straight color, proving the edge fades without black
			eps := float32(1e-6)
			if !approx(r/a, cr, eps) || !approx(g/a, cg, eps) || !approx(b/a, cb, eps) {
				t.Errorf("(%d,%d) straight color = (%v,%v,%v), want (%v,%v,%v)", x, y, r/a, g/a, b/a, cr, cg, cb)
			}
		}
	}
	// Hand values for output (0,0): its center maps back to source (0.75,
	// 0.75), whose four tap weights are 9/16, 3/16, 3/16, 1/16 and only the
	// 9/16 tap hits the colored pixel (1,1). The other three lit cells take
	// the 3/16 and 1/16 weights; every one keeps color and alpha in step
	wantAlpha := [4]float32{ca * 9 / 16, ca * 3 / 16, ca * 3 / 16, ca * 1 / 16}
	for k, wa := range wantAlpha {
		if a := out.Pix[k*4+3]; !approx(a, wa, 1e-6) {
			t.Errorf("cell %d alpha = %v, want %v", k, a, wa)
		}
		if r := out.Pix[k*4]; !approx(r, cr*wa, 1e-6) {
			t.Errorf("cell %d red = %v, want %v", k, r, cr*wa)
		}
	}
}

// TestWarpBilinearExactCenter checks that a center landing exactly on a source
// center returns that pixel untouched, the identity Warp relies on
func TestWarpBilinearExactCenter(t *testing.T) {
	src := fourColors()
	out, _, err := Warp(src, Translate(3, -2), Bilinear)
	if err != nil {
		t.Fatal(err)
	}
	for i := range src.Pix {
		if out.Pix[i] != src.Pix[i] {
			t.Fatalf("exact-center bilinear changed channel %d: %v vs %v", i, out.Pix[i], src.Pix[i])
		}
	}
}

// TestWarpBilinearInterior checks interpolation between two opaque pixels on a
// 2x stretch: output centers land on source 0.25 and 0.75, the quarter and
// three-quarter points of the span between the two source values
func TestWarpBilinearInterior(t *testing.T) {
	src := raster.MustNewBuffer(2, 1)
	src.Pix[0], src.Pix[1], src.Pix[2], src.Pix[3] = 0.2, 0, 0, 1
	src.Pix[4], src.Pix[5], src.Pix[6], src.Pix[7] = 0.8, 0, 0, 1
	out, _, err := Warp(src, Scale(2, 1), Bilinear)
	if err != nil {
		t.Fatal(err)
	}
	if r := out.Pix[(0*out.Width+1)*4]; !approx(r, 0.35, 1e-6) {
		t.Errorf("first interpolated center r = %v, want 0.35", r)
	}
	if r := out.Pix[(0*out.Width+2)*4]; !approx(r, 0.65, 1e-6) {
		t.Errorf("second interpolated center r = %v, want 0.65", r)
	}
}

func TestWarpErrors(t *testing.T) {
	src := fourColors()
	if _, _, err := Warp(src, Affine{A: 1, B: 2, D: 2, E: 4}, NearestNeighbor); !errors.Is(err, ErrSingular) {
		t.Errorf("singular warp error = %v, want ErrSingular", err)
	}
	bad := Affine{A: 1, E: 1, F: float32(math.Inf(1))}
	if _, _, err := Warp(src, bad, NearestNeighbor); !errors.Is(err, ErrNonFinite) {
		t.Errorf("non-finite warp error = %v, want ErrNonFinite", err)
	}
	if _, _, err := Warp(src, Identity(), Sampling(99)); !errors.Is(err, ErrSampling) {
		t.Errorf("bad sampling error = %v, want ErrSampling", err)
	}
}

// TestWarpOffDocument stays valid when every transformed center lands at large
// negative coordinates: the caller still gets a correctly positioned buffer and
// places it itself, with Warp never guessing at a document
func TestWarpOffDocument(t *testing.T) {
	src := fourColors()
	out, at, err := Warp(src, Translate(-100, -100), Bilinear)
	if err != nil {
		t.Fatal(err)
	}
	if at != image.Pt(-100, -100) || !out.SameSize(src) {
		t.Errorf("got origin %v size %dx%d", at, out.Width, out.Height)
	}
}
