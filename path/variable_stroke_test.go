package path

import (
	"math"
	"testing"
)

// columnCoverage sums coverage down a column, which for a horizontal line is
// its rendered thickness at that x
func columnCoverage(cov []float32, w, x, h int) float64 {
	var s float64
	for y := 0; y < h; y++ {
		s += float64(cov[y*w+x])
	}
	return s
}

func TestStrokeWidthsHorizontalTaper(t *testing.T) {
	// Three collinear points with widths 2, 4, 6: the half-widths are 1, 2, 3
	p := New().MoveTo(10, 20).LineTo(20, 20).LineTo(30, 20)
	out := StrokeWidths(p, []float32{2, 4, 6}, StrokeStyle{Cap: CapButt})
	cov := out.Coverage(40, 40, NonZero, DefaultTolerance)

	// The three vertices have half-widths 1, 2, and 3. The column sum at each
	// vertex is the rendered thickness there, so half of it is the half-width
	half := []struct {
		x    int
		want float64
	}{
		{10, 1.0}, // first vertex, width 2
		{20, 2.0}, // middle vertex, width 4
		{29, 3.0}, // last vertex, width 6 (sampled just inside the butt cap)
	}
	for _, c := range half {
		got := columnCoverage(cov, 40, c.x, 40) / 2
		if math.Abs(got-c.want) > 0.12 {
			t.Errorf("half-width at x=%d = %.3f want ~%.1f", c.x, got, c.want)
		}
	}

	// Between vertices the width interpolates linearly, not stepwise, so the
	// midpoint of each segment meets in the middle of its endpoints' widths
	cases := []struct {
		x    int
		want float64
	}{
		{15, 3.0},            // halfway from width 2 to 4
		{25, 5.0},            // halfway from width 4 to 6
		{11, 2.0 + 2.0*1/10}, // 10% into the first segment
		{29, 6.0 - 2.0/10},   // 90% into the second segment
	}
	for _, c := range cases {
		got := columnCoverage(cov, 40, c.x, 40)
		if math.Abs(got-c.want) > 0.15 {
			t.Errorf("column x=%d thickness = %.3f want ~%.3f", c.x, got, c.want)
		}
	}

	// The butt caps make the stroke start and end on the vertices exactly
	if got := columnCoverage(cov, 40, 9, 40); got > 0.01 {
		t.Errorf("coverage left of the start = %v want 0", got)
	}
	if got := columnCoverage(cov, 40, 30, 40); got > 0.01 {
		t.Errorf("coverage right of the end = %v want 0", got)
	}
}

func TestStrokeWidthsEndpointHalfWidths(t *testing.T) {
	// A single horizontal segment from x=10 to x=30 with widths 2 and 6. Its
	// left edge should sit half a width above and below the centerline at
	// x=10, its right edge three above and below at x=30
	p := New().MoveTo(10, 20).LineTo(30, 20)
	out := StrokeWidths(p, []float32{2, 6}, StrokeStyle{Cap: CapButt})

	minX, minY, maxX, maxY := out.Bounds()
	// The outline is the trapezoid: left half-width 1, right half-width 3
	if math.Abs(float64(minX)-10) > 0.01 || math.Abs(float64(maxX)-30) > 0.01 {
		t.Errorf("x bounds = [%v,%v] want [10,30]", minX, maxX)
	}
	if math.Abs(float64(minY)-17) > 0.01 || math.Abs(float64(maxY)-23) > 0.01 {
		t.Errorf("y bounds = [%v,%v] want [17,23]", minY, maxY)
	}

	cov := out.Coverage(40, 40, NonZero, DefaultTolerance)
	// Just inside the left end the thickness is close to 2
	if got := columnCoverage(cov, 40, 10, 40); math.Abs(got-2.0) > 0.15 {
		t.Errorf("left thickness = %.3f want ~2", got)
	}
	// Just inside the right end it is close to 6
	if got := columnCoverage(cov, 40, 29, 40); math.Abs(got-6.0) > 0.2 {
		t.Errorf("right thickness = %.3f want ~6", got)
	}
}

func TestStrokeWidthsSingleValueMatchesStroke(t *testing.T) {
	paths := []*Path{
		New().MoveTo(10, 20).LineTo(30, 20),
		New().Rect(10, 10, 30, 30),
		New().MoveTo(10, 10).LineTo(30, 10).LineTo(30, 30),
		New().MoveTo(15, 15).CubicTo(20, 5, 30, 5, 35, 15).QuadTo(40, 25, 30, 35).Close(),
		New().Ellipse(20, 20, 12, 8),
	}
	styles := []StrokeStyle{
		{Width: 4, Cap: CapButt, Join: JoinMiter},
		{Width: 6, Cap: CapRound, Join: JoinRound},
		{Width: 6, Cap: CapSquare, Join: JoinBevel},
		{Width: 3, Cap: CapButt, Join: JoinMiter, MiterLimit: 1.2},
	}
	for _, p := range paths {
		for _, style := range styles {
			want := Stroke(p, style).Coverage(50, 50, NonZero, DefaultTolerance)
			got := StrokeWidths(p, []float32{style.Width}, style).Coverage(50, 50, NonZero, DefaultTolerance)
			for i := range want {
				if want[i] != got[i] {
					t.Fatalf("constant width differs from Stroke at pixel %d: %v vs %v", i, want[i], got[i])
				}
			}
		}
	}
}

func TestStrokeWidthsStyleMatchesStroke(t *testing.T) {
	// Setting style.Widths routes Stroke through the variable-width stroker
	p := New().MoveTo(10, 10).LineTo(30, 10).LineTo(30, 30)
	style := StrokeStyle{Widths: []float32{2, 4, 8}, Cap: CapRound, Join: JoinMiter}
	want := StrokeWidths(p, style.Widths, style)
	got := Stroke(p, style)
	if len(got.verbs) != len(want.verbs) || len(got.pts) != len(want.pts) {
		t.Fatalf("Stroke with Widths produced %d verbs/%d pts, want %d/%d",
			len(got.verbs), len(got.pts), len(want.verbs), len(want.pts))
	}
	for i := range want.pts {
		if got.pts[i] != want.pts[i] {
			t.Fatalf("point %d differs: %v vs %v", i, got.pts[i], want.pts[i])
		}
	}
}

func TestStrokeWidthsRepeatedPoints(t *testing.T) {
	// A duplicate point in the middle must not consume an extra join or break
	// the width interpolation, and must not produce NaN coordinates
	p := New().MoveTo(10, 20).LineTo(20, 20).LineTo(20, 20).LineTo(30, 20)
	out := StrokeWidths(p, []float32{2, 4, 4, 6}, StrokeStyle{Cap: CapButt})
	assertFinite(t, out)

	cov := out.Coverage(40, 40, NonZero, DefaultTolerance)
	if got := columnCoverage(cov, 40, 15, 40); math.Abs(got-3.0) > 0.2 {
		t.Errorf("thickness at x=15 = %.3f want ~3", got)
	}
	if got := columnCoverage(cov, 40, 25, 40); math.Abs(got-5.0) > 0.2 {
		t.Errorf("thickness at x=25 = %.3f want ~5", got)
	}
}

func TestStrokeWidthsZeroWidth(t *testing.T) {
	// Widths tapering to zero in the middle still produce a valid outline: the
	// two ends stay separate and no coordinates go non-finite
	p := New().MoveTo(10, 20).LineTo(30, 20)
	out := StrokeWidths(p, []float32{4, 0}, StrokeStyle{Cap: CapButt})
	assertFinite(t, out)

	cov := out.Coverage(40, 40, NonZero, DefaultTolerance)
	// Near the start the stroke has thickness, at the zero end it has none
	if got := columnCoverage(cov, 40, 10, 40); got < 1.5 {
		t.Errorf("start thickness = %.3f want ~2", got)
	}
	if got := columnCoverage(cov, 40, 29, 40); got > 0.4 {
		t.Errorf("zero-width end thickness = %.3f want ~0", got)
	}
}

func TestStrokeWidthsZeroSeamOpensClosedPath(t *testing.T) {
	// A closed square whose seam width is zero must still render, with the
	// rest of the frame intact and no inverted or hole geometry
	p := New().Rect(10, 10, 30, 30)
	widths := []float32{0, 6, 6, 6}
	out := StrokeWidths(p, widths, StrokeStyle{Join: JoinMiter})
	assertFinite(t, out)
	// Nonzero fill must never produce a wound-back region below zero coverage
	cov := out.Coverage(40, 40, NonZero, DefaultTolerance)
	for i, c := range cov {
		if c < 0 || c > 1 {
			t.Fatalf("coverage out of range at %d: %v", i, c)
		}
	}
	// The far edges are still painted; the seam corner is thin or absent
	if covAt(cov, 40, 30, 30) < 0.5 {
		t.Errorf("far corner not painted: %v", covAt(cov, 40, 30, 30))
	}
}

func TestStrokeWidthsClosedSeam(t *testing.T) {
	// A closed square traversed from (10,10) with widths that taper along the
	// perimeter. The seam is the closing edge back to (10,10), where the last
	// width and the first width meet
	p := New().Rect(10, 10, 30, 30)
	widths := []float32{2, 4, 6, 8}
	out := StrokeWidths(p, widths, StrokeStyle{Join: JoinMiter})
	assertFinite(t, out)

	cov := out.Coverage(40, 40, NonZero, DefaultTolerance)
	// The left edge runs from the seam vertex at (10,10), width 2, down to
	// (10,30), width 8. It is traversed bottom to top, so at y=14 the width is
	// 8 + (2-8)*0.8 = 3.2 and at y=24 it is 8 + (2-8)*0.3 = 6.2. Summing the
	// row left of the right edge isolates that one band
	leftBand := func(y int) float64 {
		var s float64
		for x := 0; x < 25; x++ {
			s += float64(cov[y*40+x])
		}
		return s
	}
	if got := leftBand(14); math.Abs(got-3.2) > 0.4 {
		t.Errorf("left edge thickness at y=14 = %.3f want ~3.2", got)
	}
	if got := leftBand(24); math.Abs(got-6.2) > 0.4 {
		t.Errorf("left edge thickness at y=24 = %.3f want ~6.2", got)
	}
	// The top edge just right of the seam reflects the first width, ~2
	topBand := func(x int) float64 {
		var s float64
		for y := 8; y < 16; y++ {
			s += float64(cov[y*40+x])
		}
		return s
	}
	if got := topBand(14); math.Abs(got-2.4) > 0.5 {
		t.Errorf("top edge thickness near the first seam vertex = %.3f want ~2", got)
	}
	// The right edge is traversed from (30,10), width 4, to (30,30), width 6.
	// Its midpoint at y=20 must be exactly 5, away from any seam or corner
	var right float64
	for x := 25; x < 40; x++ {
		right += float64(cov[20*40+x])
	}
	if math.Abs(right-5.0) > 0.4 {
		t.Errorf("right edge midpoint thickness = %.3f want ~5", right)
	}
}

func TestStrokeWidthsSelfIntersection(t *testing.T) {
	// A figure-eight crossing has overlapping pieces; NonZero must union them
	// without producing a hole or a non-finite coordinate
	p := New().MoveTo(10, 10).LineTo(30, 30).LineTo(30, 10).LineTo(10, 30).Close()
	out := StrokeWidths(p, []float32{2, 6, 2, 6}, StrokeStyle{Join: JoinMiter})
	assertFinite(t, out)

	cov := out.Coverage(40, 40, NonZero, DefaultTolerance)
	for i, c := range cov {
		if c < 0 || c > 1 {
			t.Fatalf("coverage out of range at %d: %v", i, c)
		}
	}
	// The crossing point is painted by both strokes
	if covAt(cov, 40, 20, 20) < 0.5 {
		t.Errorf("crossing not painted: %v", covAt(cov, 40, 20, 20))
	}
}

func TestStrokeWidthsSharpCorner(t *testing.T) {
	// A near-reversal stresses the miter; with the default limit it falls back
	// to a bevel rather than shooting a spike off to infinity
	p := New().MoveTo(10, 20).LineTo(30, 20).LineTo(10, 20.01)
	for _, j := range []Join{JoinMiter, JoinRound, JoinBevel} {
		out := StrokeWidths(p, []float32{4, 8, 2}, StrokeStyle{Join: j})
		assertFinite(t, out)
		minX, minY, maxX, maxY := out.Bounds()
		if minX < -1000 || minY < -1000 || maxX > 1000 || maxY > 1000 {
			t.Errorf("join %v produced runaway bounds (%v,%v)-(%v,%v)", j, minX, minY, maxX, maxY)
		}
	}
}

func TestStrokeWidthsInvalidValues(t *testing.T) {
	p := New().MoveTo(10, 20).LineTo(20, 20).LineTo(30, 20)
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	widths := []float32{nan, inf, -4}
	out := StrokeWidths(p, widths, StrokeStyle{Cap: CapRound})
	assertFinite(t, out)
	// Every width sanitizes to zero half-width, so nothing is painted
	if got := coverageSum(out, 40, 40); got > 0.01 {
		t.Errorf("all-invalid widths painted %v coverage, want 0", got)
	}

	// A mix keeps the valid widths
	mixed := []float32{4, nan, 4}
	out = StrokeWidths(p, mixed, StrokeStyle{Cap: CapButt})
	assertFinite(t, out)
	if got := coverageSum(out, 40, 40); got <= 0 {
		t.Error("valid widths around an invalid one painted nothing")
	}
}

func TestStrokeWidthsShortAndEmpty(t *testing.T) {
	p := New().MoveTo(10, 20).LineTo(30, 20)
	// A short list repeats its last width
	short := StrokeWidths(p, []float32{4}, StrokeStyle{Cap: CapButt})
	want := coverageSum(Stroke(p, StrokeStyle{Width: 4, Cap: CapButt}), 40, 40)
	if got := coverageSum(short, 40, 40); math.Abs(got-want) > 0.01 {
		t.Errorf("single width area = %v want %v", got, want)
	}
	// Zero points means zero width everywhere because the first width is
	// clamped; too many widths does not panic
	out := StrokeWidths(p, []float32{4, 4, 4, 4, 4, 4}, StrokeStyle{Cap: CapButt})
	assertFinite(t, out)

	// No widths is an empty path
	if empty := StrokeWidths(p, nil, StrokeStyle{}); !empty.Empty() {
		t.Error("nil widths should produce an empty path")
	}
}

func TestStrokeWidthsCurveInterpolates(t *testing.T) {
	// A curve with differing end widths must vary continuously rather than
	// jumping at a control point; its outline stays finite and its area grows
	// with width
	thin := New().MoveTo(10, 20).CubicTo(20, 5, 30, 5, 40, 20)
	narrow := StrokeWidths(thin, []float32{2, 2}, StrokeStyle{Cap: CapButt})
	wide := StrokeWidths(thin, []float32{8, 8}, StrokeStyle{Cap: CapButt})
	if coverageSum(narrow, 50, 40) >= coverageSum(wide, 50, 40) {
		t.Error("wider curve should cover more area")
	}
	taper := StrokeWidths(thin, []float32{2, 8}, StrokeStyle{Cap: CapButt})
	assertFinite(t, taper)
	minX, _, maxX, _ := taper.Bounds()
	if minX < 0 || maxX > 50 {
		t.Errorf("taper bounds x = [%v,%v] want inside the raster", minX, maxX)
	}
}

// assertFinite fails if any control point is NaN or infinite
func assertFinite(t *testing.T, p *Path) {
	t.Helper()
	for _, pt := range p.pts {
		if math.IsNaN(float64(pt.X)) || math.IsNaN(float64(pt.Y)) ||
			math.IsInf(float64(pt.X), 0) || math.IsInf(float64(pt.Y), 0) {
			t.Fatalf("non-finite point in outline: %v", pt)
		}
	}
}
