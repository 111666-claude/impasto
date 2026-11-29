package path

import "math"

// StrokeWidths converts a path into a fillable outline whose width varies from
// vertex to vertex. widths[i] is the full stroke width at the path's i-th
// vertex, counted in path order across all subpaths: the move point of each
// subpath, then the endpoint of every line, quadratic, and cubic. Between two
// consecutive vertices the width is interpolated linearly, so a segment tapers
// smoothly and a curve keeps varying width through its flattening. Close adds
// no vertex.
//
// Fill the result with NonZero, exactly like Stroke. The outline uses style's
// Cap, Join, and MiterLimit; style.Width and the dash fields are ignored.
//
// A single width repeats for every vertex, which makes the result geometrically
// identical to Stroke(p, StrokeStyle{Width: widths[0], ...}). If widths is
// shorter than the vertex count the last width repeats; extra entries are
// ignored. A width that is negative, NaN, or infinite is treated as zero at
// that vertex, and a closed subpath whose seam vertex has zero width opens
// there rather than producing a malformed outline. An empty widths slice
// produces an empty path.
func StrokeWidths(p *Path, widths []float32, style StrokeStyle) *Path {
	if len(widths) == 0 {
		return New()
	}
	miter := style.MiterLimit
	if miter <= 0 {
		miter = DefaultMiterLimit
	}
	out := New()
	for _, pl := range p.flattenWidths(widths) {
		widthRun(out, pl.pts, pl.half, pl.closed, style, miter)
	}
	return out
}

// widthPolyline is a flattened subpath with one half-width per point
type widthPolyline struct {
	pts    []Point
	half   []float32
	closed bool
}

// flattenWidths flattens the path like flatten, but also carries a width for
// every emitted point. Widths are indexed by the path's own vertices, not by
// flattened points, so a curve contributes many points that interpolate
// between the widths of its two endpoints rather than consuming many widths.
func (p *Path) flattenWidths(widths []float32) []widthPolyline {
	at := func(i int) float32 {
		if i >= len(widths) {
			i = len(widths) - 1
		}
		if i < 0 {
			i = 0
		}
		return widths[i]
	}

	var out []widthPolyline
	var curPts []Point
	var curHalf []float32
	var start Point
	var startHalf float32
	pi, wi := 0, 0

	flush := func(closed bool) {
		if len(curPts) > 0 {
			out = append(out, widthPolyline{pts: curPts, half: curHalf, closed: closed})
			curPts, curHalf = nil, nil
		}
	}
	// appendFlattened adds subdivided curve points, interpolating the
	// half-width from the segment's start to its end in proportion to arc
	// length, so the width changes steadily along the curve rather than
	// stepping at the flattening's unevenly spaced points
	appendFlattened := func(pts []Point, from Point, hFrom, hTo float32) {
		if len(pts) == 0 {
			return
		}
		total := hypot(pts[0].X-from.X, pts[0].Y-from.Y)
		for j := 1; j < len(pts); j++ {
			total += hypot(pts[j].X-pts[j-1].X, pts[j].Y-pts[j-1].Y)
		}
		prev := from
		var done float32
		for _, pt := range pts {
			done += hypot(pt.X-prev.X, pt.Y-prev.Y)
			prev = pt
			t := float32(0)
			if total > 0 {
				t = done / total
			}
			curPts = append(curPts, pt)
			curHalf = append(curHalf, hFrom+(hTo-hFrom)*t)
		}
	}

	for _, v := range p.verbs {
		switch v {
		case verbMove:
			flush(false)
			start = p.pts[pi]
			pi++
			startHalf = sanitizeHalf(at(wi))
			wi++
			curPts = []Point{start}
			curHalf = []float32{startHalf}
		case verbLine:
			h := sanitizeHalf(at(wi))
			wi++
			curPts = append(curPts, p.pts[pi])
			curHalf = append(curHalf, h)
			pi++
		case verbQuad:
			c := p.pts[pi]
			end := p.pts[pi+1]
			pi += 2
			hTo := sanitizeHalf(at(wi))
			wi++
			from := curPts[len(curPts)-1]
			hFrom := curHalf[len(curHalf)-1]
			appendFlattened(flattenQuad(nil, from, c, end, DefaultTolerance), from, hFrom, hTo)
		case verbCubic:
			c1 := p.pts[pi]
			c2 := p.pts[pi+1]
			end := p.pts[pi+2]
			pi += 3
			hTo := sanitizeHalf(at(wi))
			wi++
			from := curPts[len(curPts)-1]
			hFrom := curHalf[len(curHalf)-1]
			appendFlattened(flattenCubic(nil, from, c1, c2, end, DefaultTolerance), from, hFrom, hTo)
		case verbClose:
			flush(true)
			curPts = []Point{start}
			curHalf = []float32{startHalf}
		}
	}
	flush(false)

	filtered := out[:0]
	for _, pl := range out {
		if len(pl.pts) >= 2 {
			filtered = append(filtered, pl)
		}
	}
	return filtered
}

// sanitizeHalf converts a full width into a half-width, mapping every invalid
// value to zero so it cannot leak non-finite coordinates into the outline
func sanitizeHalf(w float32) float32 {
	if math.IsNaN(float64(w)) || math.IsInf(float64(w), 0) || w <= 0 {
		return 0
	}
	return w * 0.5
}

// widthRun emits the outline for one run whose half-width varies per vertex.
// Its structure mirrors strokeRun exactly, so equal widths give the same
// pieces the constant-width stroker produces.
func widthRun(out *Path, pts []Point, half []float32, closed bool, style StrokeStyle, miter float32) {
	pts, half = dedupWidths(pts, half)
	n := len(pts)
	if n == 0 {
		return
	}
	// A closed subpath's seam must use the start vertex's width on both sides
	// so the loop stays watertight even if the caller repeated the start point
	// in the width list
	if closed && pts[n-1] == pts[0] {
		half[n-1] = half[0]
	}
	if n < 2 {
		if n == 1 && style.Cap == CapRound {
			emitDisc(out, pts[0], half[0])
		}
		return
	}

	for i := 0; i < n-1; i++ {
		emitTaperedQuad(out, pts[i], pts[i+1], half[i], half[i+1])
	}
	for i := 1; i < n-1; i++ {
		emitTaperedJoin(out, pts[i-1], pts[i], pts[i+1], half[i], style.Join, miter)
	}
	if closed {
		// Mirror strokeRun's order exactly so constant widths give the same
		// geometry: join at the seam, then the closing segment, then its joins
		emitTaperedJoin(out, pts[n-2], pts[0], pts[1], half[0], style.Join, miter)
		if pts[n-1] != pts[0] {
			emitTaperedQuad(out, pts[n-1], pts[0], half[n-1], half[0])
			emitTaperedJoin(out, pts[n-2], pts[n-1], pts[0], half[n-1], style.Join, miter)
			emitTaperedJoin(out, pts[n-1], pts[0], pts[1], half[0], style.Join, miter)
		}
		return
	}
	emitTaperedCap(out, pts[1], pts[0], half[0], style.Cap)
	emitTaperedCap(out, pts[n-2], pts[n-1], half[n-1], style.Cap)
}

// dedupWidths removes consecutive duplicate points along with their widths,
// keeping the first occurrence of each
func dedupWidths(pts []Point, half []float32) ([]Point, []float32) {
	if len(pts) == 0 {
		return pts, half
	}
	op := pts[:1]
	oh := half[:1]
	for i := 1; i < len(pts); i++ {
		if pts[i] != op[len(op)-1] {
			op = append(op, pts[i])
			oh = append(oh, half[i])
		}
	}
	return op, oh
}

// emitTaperedQuad stamps the trapezoid covering one segment whose ends carry
// different half-widths. Equal widths reproduce emitSegmentQuad's rectangle
func emitTaperedQuad(out *Path, a, b Point, ha, hb float32) {
	if ha <= 0 && hb <= 0 {
		return
	}
	nx, ny, ok := segNormal(a, b)
	if !ok {
		return
	}
	emitConvex(out, []Point{
		{a.X + nx*ha, a.Y + ny*ha},
		{b.X + nx*hb, b.Y + ny*hb},
		{b.X - nx*hb, b.Y - ny*hb},
		{a.X - nx*ha, a.Y - ny*ha},
	})
}

// emitTaperedJoin fills the wedge left open on the outer side of a corner. Both
// segments meet at the shared vertex with the same half-width, so this is the
// constant-width join with h standing in for the style's half-width
func emitTaperedJoin(out *Path, prev, v, next Point, h float32, join Join, miter float32) {
	if h <= 0 {
		return
	}
	n0x, n0y, ok0 := segNormal(prev, v)
	n1x, n1y, ok1 := segNormal(v, next)
	if !ok0 || !ok1 {
		return
	}
	if join == JoinRound {
		emitDisc(out, v, h)
		return
	}
	p0a := Point{v.X + n0x*h, v.Y + n0y*h}
	p1a := Point{v.X + n1x*h, v.Y + n1y*h}
	p0b := Point{v.X - n0x*h, v.Y - n0y*h}
	p1b := Point{v.X - n1x*h, v.Y - n1y*h}
	emitConvex(out, []Point{v, p0a, p1a})
	emitConvex(out, []Point{v, p0b, p1b})

	if join == JoinMiter {
		emitMiterTip(out, v, p0a, p1a, n0x, n0y, n1x, n1y, h, miter)
		emitMiterTip(out, v, p0b, p1b, -n0x, -n0y, -n1x, -n1y, h, miter)
	}
}

// emitTaperedCap terminates an open end whose half-width is h. from is the
// neighbor point, end is the tip
func emitTaperedCap(out *Path, from, end Point, h float32, cap Cap) {
	switch cap {
	case CapRound:
		emitDisc(out, end, h)
	case CapSquare:
		if h <= 0 {
			return
		}
		dx := end.X - from.X
		dy := end.Y - from.Y
		l := hypot(dx, dy)
		if l == 0 {
			return
		}
		ex, ey := dx/l*h, dy/l*h
		nx, ny := -ey, ex
		emitConvex(out, []Point{
			{end.X + nx, end.Y + ny},
			{end.X + nx + ex, end.Y + ny + ey},
			{end.X - nx + ex, end.Y - ny + ey},
			{end.X - nx, end.Y - ny},
		})
	}
}
