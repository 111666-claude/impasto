package path

import (
	"math"
	"testing"
)

// smoothRef is an independent transcription of the documented smoothstep band,
// so the tests check the geometry against hand arithmetic rather than reusing
// featherProfile itself
func smoothRef(d, r float32) float32 {
	t := 0.5 - d/(2*r)
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}

func TestFeatherProfileEndpoints(t *testing.T) {
	const r = float32(2)
	cases := map[string]float32{
		"on boundary":  featherProfile(0, r),
		"at outer end": featherProfile(r, r),
		"at inner end": featherProfile(-r, r),
		"far outside":  featherProfile(10*r, r),
		"deep inside":  featherProfile(-10*r, r),
	}
	want := map[string]float32{
		"on boundary":  0.5,
		"at outer end": 0,
		"at inner end": 1,
		"far outside":  0,
		"deep inside":  1,
	}
	for name, got := range cases {
		if got != want[name] {
			t.Errorf("%s: got %v want %v", name, got, want[name])
		}
	}
}

// TestFeatherRectHandSamples walks a fixed rectangle's feather band by hand.
// Rect (10,10)-(20,20), radius 2: pixel (x,y) is sampled at (x+0.5,y+0.5), so
// every sample below has a distance that is a simple multiple of 0.5.
func TestFeatherRectHandSamples(t *testing.T) {
	p := New().Rect(10, 10, 20, 20)
	const r = float32(2)
	cov := p.FeatherCoverage(30, 30, NonZero, r, DefaultTolerance)
	at := func(x, y int) float32 { return cov[y*30+x] }

	// Distances from the left edge x=10 along the row y=15, where pixel x is
	// sampled at x+0.5:
	hand := []struct {
		x       int
		dist    float32 // signed distance, negative inside
		wantVal float32
	}{
		{7, 2.5, 0},                    // 2.5px outside, past the band
		{8, 1.5, smoothRef(1.5, r)},    // 0.04296875
		{9, 0.5, smoothRef(0.5, r)},    // 0.31640625
		{10, -0.5, smoothRef(-0.5, r)}, // 0.68359375
		{11, -1.5, smoothRef(-1.5, r)}, // 0.95703125
		{15, -5.5, 1},                  // deep inside
	}
	for _, c := range hand {
		got := at(c.x, 15)
		if math.Abs(float64(got-c.wantVal)) > 1e-6 {
			t.Errorf("x=%d coverage = %.7f want %.7f (d=%v)", c.x, got, c.wantVal, c.dist)
		}
	}

	// Explicit hand arithmetic for the two half-pixel samples
	if got := at(9, 15); math.Abs(float64(got-0.31640625)) > 1e-6 {
		t.Errorf("outside half-pixel = %v want 0.31640625", got)
	}
	if got := at(10, 15); math.Abs(float64(got-0.68359375)) > 1e-6 {
		t.Errorf("inside half-pixel = %v want 0.68359375", got)
	}
}

// TestFeatherBoundaryIsHalf places an edge exactly through a column of pixel
// centers: rect starting at x=10.5 makes pixel (10,*) sit on the outline.
func TestFeatherBoundaryIsHalf(t *testing.T) {
	p := New().Rect(10.5, 10.5, 20.5, 20.5)
	cov := p.FeatherCoverage(30, 30, NonZero, 3, DefaultTolerance)
	for y := 11; y < 20; y++ {
		if got := cov[y*30+10]; got != 0.5 {
			t.Fatalf("boundary pixel (10,%d) = %v want exactly 0.5", y, got)
		}
	}
	// And the band runs 0 outside through 0.5 to 1 inside along that row
	y := 15 * 30
	if cov[y+7] != 0 || cov[y+13] != 1 {
		t.Errorf("band does not reach flat 0/1: outer=%v inner=%v", cov[y+7], cov[y+13])
	}
	prev := float32(-1)
	for x := 7; x <= 14; x++ {
		if cov[y+x] < prev {
			t.Errorf("coverage not monotone across feather at x=%d: %v < %v", x, cov[y+x], prev)
		}
		prev = cov[y+x]
	}
}

// TestFeatherHoleStaysZero checks the inner boundary feathers too: a ring built
// from an outer square and a reverse-wound hole must stay 0 in the hole's deep
// interior and ramp around the hole's own edge.
func TestFeatherHoleStaysZero(t *testing.T) {
	p := New().Rect(5, 5, 25, 25)
	p.MoveTo(10, 10).LineTo(10, 20).LineTo(20, 20).LineTo(20, 10).Close()
	const r = float32(2)
	cov := p.FeatherCoverage(30, 30, NonZero, r, DefaultTolerance)
	at := func(x, y int) float32 { return cov[y*30+x] }

	if got := at(15, 15); got != 0 {
		t.Errorf("hole center coverage = %v want 0", got)
	}
	if got := at(12, 15); got != 0 {
		t.Errorf("deep hole coverage = %v want 0", got)
	}
	// 1.5px outside the fill (inside the hole), 0.5px outside it
	if got, want := at(11, 15), smoothRef(1.5, r); math.Abs(float64(got-want)) > 1e-6 {
		t.Errorf("hole edge outer side = %v want %v", got, want)
	}
	if got, want := at(9, 15), smoothRef(-0.5, r); math.Abs(float64(got-want)) > 1e-6 {
		t.Errorf("hole edge ring side = %v want %v", got, want)
	}
	// Ring interior far from every edge is fully revealed
	if got := at(7, 15); got < 0.99 {
		t.Errorf("ring interior coverage = %v want ~1", got)
	}
}

// TestFeatherEvenOdd uses two overlapping rects: under even-odd the overlap is
// outside the fill, so its deep interior is 0 while the single-rect lobes are 1.
func TestFeatherEvenOdd(t *testing.T) {
	p := New().Rect(5, 8, 20, 22).Rect(10, 8, 25, 22)
	const r = float32(1.5)
	cov := p.FeatherCoverage(30, 30, EvenOdd, r, DefaultTolerance)
	at := func(x, y int) float32 { return cov[y*30+x] }

	if got := at(15, 15); got != 0 {
		t.Errorf("even-odd overlap = %v want 0", got)
	}
	if got := at(7, 15); got != 1 {
		t.Errorf("left lobe interior = %v want 1", got)
	}
	if got := at(22, 15); got != 1 {
		t.Errorf("right lobe interior = %v want 1", got)
	}
	// Crossing the overlap's left boundary feathers through 0.5: the edge is
	// x=10, so pixel centers at 9.5 and 10.5 sit 0.5px either side
	if got := at(9, 15); got <= 0.5 || at(10, 15) >= 0.5 {
		t.Errorf("overlap boundary ramp wrong: outer=%v inner=%v", at(9, 15), at(10, 15))
	}
}

// TestFeatherSharpCorner measures an exterior corner where the nearest boundary
// point is the vertex itself, not a segment interior. The distance must be the
// true Euclidean one, sqrt(0.5) here, rather than a Manhattan-ish approximation.
func TestFeatherSharpCorner(t *testing.T) {
	p := New().MoveTo(10, 10).LineTo(20, 10).LineTo(15, 20).Close()
	const r = float32(2)
	cov := p.FeatherCoverage(30, 30, NonZero, r, DefaultTolerance)
	// Pixel (9,9) center (9.5,9.5) is diagonally outside the (10,10) vertex
	d := float32(math.Hypot(0.5, 0.5))
	want := smoothRef(d, r)
	if got := cov[9*30+9]; math.Abs(float64(got-want)) > 1e-6 {
		t.Errorf("corner coverage = %.7f want %.7f (dist %v)", got, want, d)
	}
}

// bruteSDF re-derives signed distance without any bounding-box culling and with
// an independently written winding count, to cross-check the production path's
// classification and nearest-edge search.
func bruteSDF(px, py float32, segs []seg, rule FillRule) (bool, float32) {
	winding := 0
	best := float32(math.Inf(1))
	for _, s := range segs {
		// Standard ray-to-infinity crossing test, written independently
		if (s.ay > py) != (s.by > py) {
			xCross := s.ax + (py-s.ay)*(s.bx-s.ax)/(s.by-s.ay)
			if px < xCross {
				if s.by > s.ay {
					winding++
				} else {
					winding--
				}
			}
		}
		dx, dy := s.bx-s.ax, s.by-s.ay
		t := float32(0)
		if l2 := dx*dx + dy*dy; l2 > 0 {
			t = ((px-s.ax)*dx + (py-s.ay)*dy) / l2
			t = fmax(0, fmin(1, t))
		}
		if d := hypot(px-(s.ax+t*dx), py-(s.ay+t*dy)); d < best {
			best = d
		}
	}
	inside := winding != 0
	if rule == EvenOdd {
		inside = winding%2 != 0
	}
	return inside, best
}

func TestFeatherMatchesBruteSDF(t *testing.T) {
	p := New().
		MoveTo(6, 4).LineTo(24, 7).LineTo(19, 18).LineTo(10, 21).Close().
		MoveTo(13, 11).LineTo(17, 11).LineTo(17, 15).LineTo(13, 15).Close()
	for _, rule := range []FillRule{NonZero, EvenOdd} {
		flattened := p.flatten(DefaultTolerance)
		var segs []seg
		for _, pl := range flattened {
			for i := 1; i < len(pl.pts); i++ {
				segs = append(segs, newSeg(pl.pts[i-1], pl.pts[i]))
			}
			if pl.pts[len(pl.pts)-1] != pl.pts[0] {
				segs = append(segs, newSeg(pl.pts[len(pl.pts)-1], pl.pts[0]))
			}
		}

		const r = float32(1.5)
		cov := p.FeatherCoverage(28, 26, rule, r, DefaultTolerance)
		for y := 0; y < 26; y++ {
			for x := 0; x < 28; x++ {
				px, py := float32(x)+0.5, float32(y)+0.5
				inside, dist := bruteSDF(px, py, segs, rule)
				d := dist
				if inside {
					d = -dist
				}
				want := smoothRef(d, r)
				if got := cov[y*28+x]; math.Abs(float64(got-want)) > 1e-6 {
					t.Fatalf("rule %v (%d,%d): got %v want %v (inside=%v dist=%v)",
						rule, x, y, got, want, inside, dist)
				}
			}
		}
	}
}

// TestFeatherHardFallbackIsExactCoverage requires zero, negative and non-finite
// radii to reproduce the analytic rasterizer buffer exactly, including its
// anti-aliased partial pixels.
func TestFeatherHardFallbackIsExactCoverage(t *testing.T) {
	paths := []*Path{
		New().Rect(2.25, 1.75, 17.5, 14.25),
		New().Ellipse(12, 12, 9, 7),
		New().MoveTo(3, 3).LineTo(20, 6).CubicTo(22, 12, 8, 18, 14, 22).Close(),
		New(),
	}
	radii := []float32{0, -1, float32(math.NaN()), float32(math.Inf(1))}
	for _, p := range paths {
		hard := p.Coverage(24, 24, NonZero, DefaultTolerance)
		for _, r := range radii {
			got := p.FeatherCoverage(24, 24, NonZero, r, DefaultTolerance)
			if len(got) != len(hard) {
				t.Fatalf("radius %v: length %d want %d", r, len(got), len(hard))
			}
			for i := range hard {
				if got[i] != hard[i] {
					t.Fatalf("radius %v: pixel %d = %v want hard %v", r, i, got[i], hard[i])
				}
			}
		}
	}
}

func TestFeatherEmptyPathAndZeroSize(t *testing.T) {
	// Empty path: stable all-zero field of the requested size
	cov := New().FeatherCoverage(8, 6, NonZero, 2, DefaultTolerance)
	if len(cov) != 48 {
		t.Fatalf("empty path length = %d want 48", len(cov))
	}
	for i, c := range cov {
		if c != 0 {
			t.Fatalf("empty path pixel %d = %v want 0", i, c)
		}
	}

	// Zero and negative dimensions return a nil buffer rather than panicking
	if got := New().Rect(0, 0, 4, 4).FeatherCoverage(0, 8, NonZero, 2, DefaultTolerance); got != nil {
		t.Errorf("zero width = %v want nil", got)
	}
	if got := New().Rect(0, 0, 4, 4).FeatherCoverage(8, 0, NonZero, 2, DefaultTolerance); got != nil {
		t.Errorf("zero height = %v want nil", got)
	}
	if got := New().Rect(0, 0, 4, 4).FeatherCoverage(-1, -1, NonZero, 2, DefaultTolerance); got != nil {
		t.Errorf("negative size = %v want nil", got)
	}
}

// TestFeatherClippedAtDocumentEdge puts geometry straddling and beyond the
// raster border. Coverage must stay in range and the off-document fill must
// reveal the border columns, with the feather ramping against the visible edge.
func TestFeatherClippedAtDocumentEdge(t *testing.T) {
	// Filled region extends past the left border; its only visible edge is x=4
	p := New().Rect(-10, -10, 4, 30)
	cov := p.FeatherCoverage(20, 20, NonZero, 2, DefaultTolerance)
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			c := cov[y*20+x]
			if c < 0 || c > 1 {
				t.Fatalf("(%d,%d) out-of-range coverage %v", x, y, c)
			}
		}
		// Pixel 0 center is 3.5px inside the region, beyond the 2px band
		if cov[y*20] != 1 {
			t.Errorf("border pixel at y=%d = %v want 1", y, cov[y*20])
		}
	}
	// Edge at x=4: pixel 3 center is 0.5 inside, pixel 4 is 0.5 outside
	if got := cov[10*20+3]; math.Abs(float64(got-0.68359375)) > 1e-6 {
		t.Errorf("inside edge pixel = %v want 0.68359375", got)
	}
	if got := cov[10*20+4]; math.Abs(float64(got-0.31640625)) > 1e-6 {
		t.Errorf("outside edge pixel = %v want 0.31640625", got)
	}

	// Entirely off-document geometry reveals nothing, deterministically
	off := New().Rect(40, 40, 60, 60).FeatherCoverage(20, 20, NonZero, 2, DefaultTolerance)
	for i, c := range off {
		if c != 0 {
			t.Fatalf("off-document pixel %d = %v want 0", i, c)
		}
	}
}

// TestFeatherMatchesHardClassification requires the feather's inside/outside
// decisions to agree with the analytic rasterizer's: pixels fully covered by
// the hard fill must be inside the feather (coverage 0.5..1) and fully
// uncovered pixels outside it, away from the anti-aliased edge
func TestFeatherMatchesHardClassification(t *testing.T) {
	p := New().
		MoveTo(4, 3).LineTo(27, 6).LineTo(22, 19).QuadTo(12, 24, 9, 16).Close().
		MoveTo(12, 10).LineTo(18, 10).LineTo(18, 15).LineTo(12, 15).Close()
	for _, rule := range []FillRule{NonZero, EvenOdd} {
		hard := p.Coverage(30, 28, rule, DefaultTolerance)
		soft := p.FeatherCoverage(30, 28, rule, 0.5, DefaultTolerance)
		for i := range hard {
			switch {
			case hard[i] == 1 && soft[i] < 0.5:
				t.Fatalf("rule %v pixel %d: hard-filled but feather outside (%v)", rule, i, soft[i])
			case hard[i] == 0 && soft[i] > 0.5:
				t.Fatalf("rule %v pixel %d: hard-empty but feather inside (%v)", rule, i, soft[i])
			}
		}
	}
}

// TestFeatherStaysInRange exercises a large radius and curved geometry to make
// sure nothing ever leaves [0,1], including corners and raster borders.
func TestFeatherStaysInRange(t *testing.T) {
	p := New().Ellipse(10, 10, 7, 5)
	cov := p.FeatherCoverage(24, 24, NonZero, 1e6, DefaultTolerance)
	for i, c := range cov {
		if c < 0 || c > 1 || c != c {
			t.Fatalf("pixel %d out of range: %v", i, c)
		}
	}
}

// TestFeatherDeterministic pins identical output across runs: the row bands
// execute on different goroutine schedules, so any shared-state mistake would
// show up as a differing buffer
func TestFeatherDeterministic(t *testing.T) {
	p := New().
		MoveTo(4, 3).LineTo(27, 6).LineTo(22, 19).QuadTo(12, 24, 9, 16).Close().
		MoveTo(12, 10).LineTo(18, 10).LineTo(18, 15).LineTo(12, 15).Close()
	first := p.FeatherCoverage(30, 28, EvenOdd, 2.5, DefaultTolerance)
	for n := 0; n < 8; n++ {
		got := p.FeatherCoverage(30, 28, EvenOdd, 2.5, DefaultTolerance)
		for i := range first {
			if got[i] != first[i] {
				t.Fatalf("run %d pixel %d: %v != %v", n, i, got[i], first[i])
			}
		}
	}
}

// BenchmarkFeatherCoverage measures the distance-field path against the hard
// analytic one. The per-pixel work grows with segment count, which is why edges
// carry bounding boxes
func BenchmarkFeatherCoverage(b *testing.B) {
	p := New()
	for i := 0; i < 16; i++ {
		cx := float32(32 + (i%4)*120)
		cy := float32(32 + (i/4)*120)
		p.Ellipse(cx, cy, 28, 22)
	}
	const w, h = 512, 512
	b.Run("hard", func(b *testing.B) {
		b.SetBytes(w * h * 4)
		for i := 0; i < b.N; i++ {
			sink = p.Coverage(w, h, NonZero, DefaultTolerance)
		}
	})
	b.Run("feather", func(b *testing.B) {
		b.SetBytes(w * h * 4)
		for i := 0; i < b.N; i++ {
			sink = p.FeatherCoverage(w, h, NonZero, 4, DefaultTolerance)
		}
	})
}

var sink []float32
