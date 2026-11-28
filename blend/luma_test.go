package blend

import (
	"image"
	"math"
	"runtime"
	"testing"

	"github.com/odevine/impasto/raster"
)

// lumaDst is an opaque backdrop of distinct gray levels per pixel, so coverage
// varies across the rect and any skipped or mis-scaled pixel is visible
func lumaDst(w, h int) *raster.Buffer {
	b := raster.MustNewBuffer(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := float32((x*7+y*13)%11) / 10
			b.Set(x, y, v, v, v, 1)
		}
	}
	return b
}

func TestLumaRampCoverageDark(t *testing.T) {
	ramp := LumaRamp{Lo: 0.2, Hi: 0.6, Feather: 0.1, Select: LumaDark, Weights: ISOLuma}
	cases := []struct {
		name string
		cb   [4]float32
		want float32
	}{
		{"transparent reads luma zero", [4]float32{0, 0, 0, 0}, 1},
		{"below lower end fully shown", [4]float32{0.05, 0.05, 0.05, 1}, 1},
		{"at lower end fully shown", [4]float32{0.1, 0.1, 0.1, 1}, 1},
		{"midpoint half", [4]float32{0.4, 0.4, 0.4, 1}, 0.5},
		{"at upper end fully hidden", [4]float32{0.7, 0.7, 0.7, 1}, 0},
		{"above upper end hidden", [4]float32{0.9, 0.9, 0.9, 1}, 0},
	}
	for _, tc := range cases {
		if got := ramp.Coverage(tc.cb); math.Abs(float64(got-tc.want)) > 1e-6 {
			t.Errorf("%s: coverage %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestLumaRampCoverageLight(t *testing.T) {
	ramp := LumaRamp{Lo: 0.2, Hi: 0.6, Feather: 0.1, Select: LumaLight, Weights: ISOLuma}
	// Light is the mirror of dark at the same backdrop pixel
	dark := LumaRamp{Lo: 0.2, Hi: 0.6, Feather: 0.1, Select: LumaDark, Weights: ISOLuma}
	for _, v := range []float32{0, 0.1, 0.3, 0.4, 0.55, 0.75, 1} {
		cb := [4]float32{v, v, v, 1}
		if got, d := ramp.Coverage(cb), dark.Coverage(cb); math.Abs(float64(got-(1-d))) > 1e-6 {
			t.Errorf("light coverage %v want 1-dark %v at luma %v", got, 1-d, v)
		}
	}
}

// TestLumaRampUsesStraightColor pins that a partial alpha is judged by its
// straight color, not the premultiplied storage
func TestLumaRampUsesStraightColor(t *testing.T) {
	ramp := LumaRamp{Lo: 0.4, Hi: 0.8, Select: LumaDark, Weights: ISOLuma}
	// Straight gray 0.6 at alpha 0.25: premultiplied 0.15
	cb := [4]float32{0.15, 0.15, 0.15, 0.25}
	// At straight luma 0.6 with no feather, dark coverage = 1-(0.6-0.4)/0.4 = 0.5
	if got := ramp.Coverage(cb); math.Abs(float64(got-0.5)) > 1e-6 {
		t.Errorf("straight-luma coverage = %v want 0.5", got)
	}
}

func TestLumaRampValid(t *testing.T) {
	good := []LumaRamp{
		{Lo: 0.2, Hi: 0.6, Weights: ISOLuma},
		{Lo: -1, Hi: 2, Feather: 0.1, Weights: ISOLuma}, // out of range clamps, feather gives width
		{Lo: 0, Hi: 0, Feather: 0.01, Weights: ISOLuma},
	}
	for i, r := range good {
		if !r.Valid() {
			t.Errorf("ramp %d should be valid: %+v", i, r)
		}
	}
	bad := []LumaRamp{
		{Lo: 0.5, Hi: 0.5, Weights: ISOLuma},                 // zero width
		{Lo: 0.9, Hi: 0.1, Weights: ISOLuma},                 // inverted
		{Lo: float32(math.NaN()), Hi: 0.5, Weights: ISOLuma}, // NaN
		{Lo: 1, Hi: 1, Weights: ISOLuma},                     // clamped width zero
		{Lo: 0.2, Hi: 0.6, Feather: float32(math.NaN()), Weights: ISOLuma},
	}
	for i, r := range bad {
		if r.Valid() {
			t.Errorf("ramp %d should be invalid: %+v", i, r)
		}
	}
}

// TestCompositeLumaMatchesManual composites through the function and through a
// pixel loop that scales the source by the ramp coverage and calls BlendPixel,
// for every mode and several origins
func TestCompositeLumaMatchesManual(t *testing.T) {
	dst := lumaDst(40, 30)
	src := rectTestBuffer(12, 9, 0.2)
	ramp := LumaRamp{Lo: 0.15, Hi: 0.7, Feather: 0.08, Select: LumaDark, Weights: ISOLuma}
	for _, m := range []Mode{Normal, Multiply, Overlay, Hue} {
		for _, origin := range []image.Point{{0, 0}, {10, 8}, {-5, -4}, {35, 25}} {
			got := dst.Clone()
			CompositeLumaRect(got, src, origin, m, 0.8, ramp)

			want := dst.Clone()
			r := image.Rect(origin.X, origin.Y, origin.X+src.Width, origin.Y+src.Height).
				Intersect(image.Rect(0, 0, want.Width, want.Height))
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					di := (y*want.Width + x) * 4
					si := ((y-origin.Y)*src.Width + x - origin.X) * 4
					if src.Pix[si+3] == 0 {
						continue
					}
					cb := [4]float32{want.Pix[di], want.Pix[di+1], want.Pix[di+2], want.Pix[di+3]}
					c := ramp.Coverage(cb) * 0.8
					if c == 0 {
						continue
					}
					cs := [4]float32{
						src.Pix[si] * c, src.Pix[si+1] * c, src.Pix[si+2] * c, src.Pix[si+3] * c,
					}
					var o [4]float32
					if m == Normal {
						// Source-over without straight recovery, as compositeNormal does
						inv := 1 - cs[3]
						o[0] = cs[0] + cb[0]*inv
						o[1] = cs[1] + cb[1]*inv
						o[2] = cs[2] + cb[2]*inv
						o[3] = cs[3] + cb[3]*inv
					} else {
						o = BlendPixel(cb, cs, m)
					}
					want.Pix[di], want.Pix[di+1], want.Pix[di+2], want.Pix[di+3] = o[0], o[1], o[2], o[3]
				}
			}
			for i := range want.Pix {
				if math.Float32bits(got.Pix[i]) != math.Float32bits(want.Pix[i]) {
					t.Fatalf("%v at %v pixel %d: got %v want %v", m, origin, i, got.Pix[i], want.Pix[i])
				}
			}
		}
	}
}

// TestCompositeLumaInvalidFallsBack checks an invalid ramp gives the plain
// CompositeRect result, bit for bit
func TestCompositeLumaInvalidFallsBack(t *testing.T) {
	dst := lumaDst(20, 16)
	src := rectTestBuffer(10, 8, 0.1)
	bad := LumaRamp{Lo: 0.5, Hi: 0.5, Select: LumaDark, Weights: ISOLuma}
	got, want := dst.Clone(), dst.Clone()
	CompositeLumaRect(got, src, image.Pt(3, 2), Overlay, 0.9, bad)
	CompositeRect(want, src, image.Pt(3, 2), Overlay, 0.9)
	for i := range want.Pix {
		if math.Float32bits(got.Pix[i]) != math.Float32bits(want.Pix[i]) {
			t.Fatalf("invalid ramp differs at %d", i)
		}
	}
}

// TestCompositeLumaTouchesOnlyItsRect mirrors the CompositeRect guarantee
func TestCompositeLumaTouchesOnlyItsRect(t *testing.T) {
	dst := lumaDst(40, 30)
	src := rectTestBuffer(12, 9, 0)
	o := image.Pt(10, 8)
	ramp := LumaRamp{Lo: 0.2, Hi: 0.6, Select: LumaDark, Weights: ISOLuma}
	got := dst.Clone()
	CompositeLumaRect(got, src, o, Normal, 1, ramp)
	changed := 0
	for y := 0; y < dst.Height; y++ {
		for x := 0; x < dst.Width; x++ {
			same := true
			for k := 0; k < 4; k++ {
				if got.Pix[(y*dst.Width+x)*4+k] != dst.Pix[(y*dst.Width+x)*4+k] {
					same = false
				}
			}
			if same {
				continue
			}
			changed++
			if !image.Pt(x, y).In(image.Rect(o.X, o.Y, o.X+src.Width, o.Y+src.Height)) {
				t.Fatalf("pixel (%d,%d) outside the rect changed", x, y)
			}
		}
	}
	if changed == 0 {
		t.Fatal("nothing was composited")
	}
}

// TestCompositeLumaIndependentOfParallelism requires fixed row bands to give
// identical output whatever GOMAXPROCS is
func TestCompositeLumaIndependentOfParallelism(t *testing.T) {
	render := func(procs int) *raster.Buffer {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(procs))
		dst := lumaDst(200, 400)
		src := rectTestBuffer(120, 300, 0.3)
		ramp := LumaRamp{Lo: 0.1, Hi: 0.8, Feather: 0.12, Select: LumaDark, Weights: ISOLuma}
		CompositeLumaRect(dst, src, image.Pt(20, 30), Overlay, 0.75, ramp)
		return dst
	}
	one := render(1)
	for _, p := range []int{2, 7, 16} {
		got := render(p)
		for i := range one.Pix {
			if math.Float32bits(got.Pix[i]) != math.Float32bits(one.Pix[i]) {
				t.Fatalf("GOMAXPROCS %d differs at %d", p, i)
			}
		}
	}
}
