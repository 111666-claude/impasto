package path

import (
	"math"
	"sort"

	"github.com/odevine/impasto/internal/parallel"
)

// seg is one flattened polygon edge with a precomputed bounding box. The box
// lets a pixel reject the edge without the full point-segment distance test.
type seg struct {
	ax, ay, bx, by float32
	minX, minY     float32
	maxX, maxY     float32
}

func newSeg(a, b Point) seg {
	s := seg{ax: a.X, ay: a.Y, bx: b.X, by: b.Y}
	s.minX, s.maxX = fmin(a.X, b.X), fmax(a.X, b.X)
	s.minY, s.maxY = fmin(a.Y, b.Y), fmax(a.Y, b.Y)
	return s
}

// crossing is one edge's intersection with a scanline, sorted by x. Rows store
// a prefix sum in winding, so one binary search yields both the even-odd parity
// (from the entry index) and the nonzero winding (from the prefix value).
type crossing struct {
	x       float32
	winding int // signed crossing count up to and including this entry
}

// featherGrid bins edges into uniform cells for bounded nearest-edge searches
type featherGrid struct {
	cells   [][]int // segment indices, one bin per cell
	cs      int     // cell side in pixels
	gw, gh  int
	offGrid int // edges entirely outside the raster, never binned
}

// FeatherCoverage rasterizes p into a soft coverage field of size w*h. Where
// Coverage assigns each pixel the analytic area of the filled region,
// FeatherCoverage measures the Euclidean distance from each pixel center to the
// filled region's boundary and turns that signed distance into a smooth
// coverage band:
//
//   - deeper than radius inside the region: coverage 1,
//   - farther than radius outside it: coverage 0,
//   - across the 2*radius band straddling the boundary: a smoothstep ramp,
//     with coverage exactly 0.5 on the boundary itself.
//
// The feather is two-sided, so it softens both outer silhouettes and inner
// holes. The fill rule decides which side of every edge is inside, so nonzero,
// even-odd, self-intersections and holes all feather exactly as they fill.
//
// A radius that is zero, negative or non-finite rasterizes through Coverage, so
// the default is pixel-for-pixel identical to the hard mask (analytic
// anti-aliasing included). The flattening tolerance matches Coverage's.
func (p *Path) FeatherCoverage(w, h int, rule FillRule, radius, tol float32) []float32 {
	if w <= 0 || h <= 0 {
		return nil
	}
	// The hard path also covers every non-positive or non-finite radius, which
	// keeps illegal inputs on the well-tested rasterizer instead of inventing
	// semantics for them
	if radius <= 0 || radius != radius || math.IsInf(float64(radius), 1) {
		return p.Coverage(w, h, rule, tol)
	}

	var segs []seg
	for _, pl := range p.flatten(tol) {
		pts := pl.pts
		n := len(pts)
		for i := 1; i < n; i++ {
			segs = append(segs, newSeg(pts[i-1], pts[i]))
		}
		// Filling closes every subpath, so the closing edge counts as a boundary
		if pts[n-1] != pts[0] {
			segs = append(segs, newSeg(pts[n-1], pts[0]))
		}
	}

	out := make([]float32, w*h)
	if len(segs) == 0 {
		// An empty path fills nothing; the zero buffer is the stable answer
		return out
	}

	rows := buildCrossings(segs, h)
	grid := buildGrid(segs, w, h, radius)

	parallel.Rows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			py := float32(y) + 0.5
			obase := y * w
			row := rows[y]
			for x := 0; x < w; x++ {
				px := float32(x) + 0.5
				inside := classify(px, row, rule)
				dist, complete := grid.nearest(px, py, segs, radius)
				if !complete {
					// Geometry lives outside the binned area; the rare border
					// pixel takes the exact exhaustive answer instead
					dist = nearestExhaustive(px, py, segs)
				}
				d := dist
				if inside {
					d = -dist
				}
				out[obase+x] = featherProfile(d, radius)
			}
		}
	})
	return out
}

// buildCrossings produces, per pixel row, the sorted intersections of every
// non-horizontal edge with the row's center scanline, with the signed crossing
// count prefix-summed. A pixel then needs one binary search to resolve either
// fill rule: crossings strictly to its right carry the winding by subtraction,
// and their raw count gives the parity.
func buildCrossings(segs []seg, h int) [][]crossing {
	rows := make([][]crossing, h)
	for i := range segs {
		s := &segs[i]
		if s.ay == s.by {
			continue
		}
		lo, hi := s.minY, s.maxY
		sign := 1
		if s.by < s.ay {
			sign = -1
		}
		// Rows whose center py=y+0.5 falls in the half-open span [lo,hi)
		yLo := int(math.Ceil(float64(lo) - 0.5))
		yHi := int(math.Ceil(float64(hi) - 0.5))
		if yLo < 0 {
			yLo = 0
		}
		if yHi > h {
			yHi = h
		}
		for y := yLo; y < yHi; y++ {
			py := float32(y) + 0.5
			xc := s.ax + (py-s.ay)*(s.bx-s.ax)/(s.by-s.ay)
			rows[y] = append(rows[y], crossing{x: xc, winding: sign})
		}
	}
	for y := range rows {
		row := rows[y]
		sort.Slice(row, func(i, j int) bool { return row[i].x < row[j].x })
		// Fold the per-edge signs into a running prefix
		running := 0
		for i := range row {
			running += row[i].winding
			row[i].winding = running
		}
	}
	return rows
}

// classify resolves inside/outside at px from the row's sorted, prefix-summed
// crossings. idx is the first crossing strictly right of px; the winding to
// the right is total minus prefix before idx, and the crossing count itself
// settles the parity rule.
func classify(px float32, row []crossing, rule FillRule) bool {
	idx := sort.Search(len(row), func(i int) bool { return row[i].x > px })
	if rule == EvenOdd {
		return (len(row)-idx)%2 != 0
	}
	total := 0
	if len(row) > 0 {
		total = row[len(row)-1].winding
	}
	left := 0
	if idx > 0 {
		left = row[idx-1].winding
	}
	return total-left != 0
}

// buildGrid bins every edge into the cells its bounding box overlaps. The cell
// side tracks the feather radius so a band pixel usually finds its answer in
// the home cell and its first neighbor ring.
func buildGrid(segs []seg, w, h int, radius float32) featherGrid {
	cs := int(radius)
	if cs < 4 {
		cs = 4
	} else if cs > 32 {
		cs = 32
	}
	gw := (w + cs - 1) / cs
	gh := (h + cs - 1) / cs
	g := featherGrid{cells: make([][]int, gw*gh), cs: cs, gw: gw, gh: gh}
	for i := range segs {
		s := &segs[i]
		// The box spans every cell its closed extent overlaps, so the minima
		// floor inward and the maxima outward; truncation toward zero would
		// drop the cell past a boundary such as maxX=6 with cs=4
		x0 := int(math.Floor(float64(s.minX) / float64(cs)))
		y0 := int(math.Floor(float64(s.minY) / float64(cs)))
		x1 := int(math.Floor(float64(s.maxX) / float64(cs)))
		y1 := int(math.Floor(float64(s.maxY) / float64(cs)))
		if x0 < 0 {
			x0 = 0
		}
		if y0 < 0 {
			y0 = 0
		}
		if x1 >= gw {
			x1 = gw - 1
		}
		if y1 >= gh {
			y1 = gh - 1
		}
		if x1 < 0 || y1 < 0 || x0 >= gw || y0 >= gh {
			g.offGrid++
			continue // edge fully outside the raster
		}
		for cy := y0; cy <= y1; cy++ {
			for cx := x0; cx <= x1; cx++ {
				g.cells[cy*gw+cx] = append(g.cells[cy*gw+cx], i)
			}
		}
	}
	return g
}

// nearest returns the distance to the nearest edge and whether the result is
// provably exact. It expands cell rings around the pixel's home cell. A ring r
// leaves only cells whose every point is strictly farther than r*cs, so the
// search stops once best is inside that bound; it also stops once the bound
// reaches the feather radius, because coverage is flat past the band and the
// exact sign comes from classify. A false result means an edge binned outside
// the grid could be closer, so the caller rechecks exhaustively.
func (g *featherGrid) nearest(px, py float32, segs []seg, radius float32) (float32, bool) {
	cx := int(px) / g.cs
	cy := int(py) / g.cs
	best := float32(math.Inf(1))
	for r := 0; ; r++ {
		clipped := cx-r < 0 || cy-r < 0 || cx+r >= g.gw || cy+r >= g.gh
		x0, x1 := cx-r, cx+r
		y0, y1 := cy-r, cy+r
		if x0 < 0 {
			x0 = 0
		}
		if y0 < 0 {
			y0 = 0
		}
		if x1 >= g.gw {
			x1 = g.gw - 1
		}
		if y1 >= g.gh {
			y1 = g.gh - 1
		}
		for gy := y0; gy <= y1; gy++ {
			for gx := x0; gx <= x1; gx++ {
				// A cell belongs to this ring only on its perimeter; interior
				// cells were visited by an earlier ring. r==0 is a one-cell ring
				if r > 0 && gx > x0 && gx < x1 && gy > y0 && gy < y1 {
					continue
				}
				for _, si := range g.cells[gy*g.gw+gx] {
					if d := distToSeg(px, py, &segs[si]); d < best {
						best = d
					}
				}
			}
		}
		if clipped {
			// Every grid cell has now been ring-visited, so an infinite best
			// really means no binned edge exists; only unbinned edges can
			// still change it
			return best, g.offGrid == 0
		}
		bound := float32(r * g.cs)
		// After ring r, every unexamined cell is beyond ring r+1, whose
		// closest points are r*cs away. A finite best strictly inside that
		// bound is final. Once the bound reaches the feather radius the band
		// is fully covered: a finite best settles it, an infinite one means no
		// edge reaches the band and the crossing table alone sets coverage.
		// In either case the exact distance past the band never matters.
		if r > 0 && (best < bound || bound >= radius) {
			return best, true
		}
	}
}

// nearestExhaustive is the exact fallback used when the grid cannot see all
// candidate edges (geometry straddling or sitting outside the raster)
func nearestExhaustive(px, py float32, segs []seg) float32 {
	best := float32(math.Inf(1))
	for i := range segs {
		if d := distToSeg(px, py, &segs[i]); d < best {
			best = d
		}
	}
	return best
}

// distToSeg returns the Euclidean distance from (px,py) to segment s: the
// perpendicular distance to its interior, or to an endpoint past it. This is
// what makes sharp corners round off on a true radius rather than a diamond.
// A plain square root suffices because document-scale pixel coordinates cannot
// overflow a float32, so math.Hypot's scaling would be pure overhead here.
func distToSeg(px, py float32, s *seg) float32 {
	dx := s.bx - s.ax
	dy := s.by - s.ay
	t := float32(0)
	if l2 := dx*dx + dy*dy; l2 > 0 {
		t = ((px-s.ax)*dx + (py-s.ay)*dy) / l2
		if t > 1 {
			t = 1
		} else if t < 0 {
			t = 0
		}
	}
	dx = px - (s.ax + t*dx)
	dy = py - (s.ay + t*dy)
	return float32(math.Sqrt(float64(dx*dx + dy*dy)))
}

// featherProfile maps signed distance d (negative inside, positive outside) to
// coverage. smoothstep has zero slope at both ends, so the ramp meets the flat
// 1 and 0 regions without a derivative seam; d == 0 lands on t == 0.5.
func featherProfile(d, radius float32) float32 {
	t := 0.5 - d/(2*radius)
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}
