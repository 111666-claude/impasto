package canvas

import (
	"math"
	"sort"

	"github.com/odevine/impasto/internal/parallel"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
)

// CurvePoint is one control point of a [Curve]. In is the input channel value
// and Out the value it maps to, both in [0,1] of linear light
type CurvePoint struct {
	In, Out float32
}

// Curve is a piecewise-linear tone curve over a single channel in [0,1]. Each
// control point is joined to the next by a straight line, and the same curve is
// applied to the red, green, and blue channels independently
//
// Points need not be sorted or unique. A Curve is sanitized when it is used,
// never in place, so a Curve is safe to share between renders:
//
//   - Points are ordered by In, so the result does not depend on the order they
//     were listed in.
//   - A finite In or Out outside [0,1] is clamped to the nearest end, which keeps
//     the result a valid color.
//   - A point with a non-finite In or Out is ignored.
//   - Two or more points at the same In collapse: the last of them wins.
//   - A Curve with no usable point is the identity, and one with a single point
//     is constant at that point's Out.
//
// Outside the first and last control point the curve is flat: input below the
// first maps to the first point's Out, input above the last to the last point's
// Out
type Curve []CurvePoint

// At returns the curve's output for one channel value. x is clamped to [0,1],
// and a non-finite x is treated as zero. An empty or unusable curve returns x
// unchanged
func (c Curve) At(x float32) float32 {
	pts := prepareCurve(c)
	if len(pts) == 0 {
		return clampUnit(x)
	}
	return evalCurve(pts, clampUnit(x))
}

// CurveAdjustment is a non-destructive RGB curve node. At its position in the
// layer stack it applies Curve to the pixels already composited below it,
// without reading or writing any layer's content. Alpha is preserved exactly and
// the color stays validly premultiplied, so an adjustment changes tone but never
// transparency. Layers composited above it are untouched
//
// The pixels it adjusts are those in the buffer the surrounding group composites
// into. In a pass-through group that is the shared backdrop, so the adjustment
// also sees what was composited below the group. Inside an isolated group only
// the group's own children are present, so the adjustment cannot reach the
// backdrop outside the group. Nesting works the same way at any depth
//
// Mask, when set, is read in document coordinates and scales the adjustment per
// pixel, so a layer can brighten only part of the image. Strength blends between
// the original pixel and the curved one in (0,1]. A non-positive Strength means
// full strength, matching Layer.Opacity, and a value above one clamps. A fully
// transparent pixel is left exactly as it is
//
// An adjustment contributes no pixels, so it is not a clip base and does not
// break clip-to-below: a clipped layer above it still attaches to the nearest
// layer below
type CurveAdjustment struct {
	Curve    Curve
	Mask     mask.Mask
	Strength float32
}

func (*CurveAdjustment) isNode() {}

// curvePoint is a sanitized control point with finite coordinates in [0,1]
type curvePoint struct {
	in, out float32
}

// prepareCurve sanitizes a Curve into ordered, unique control points. It always
// builds a new slice, so the caller's data is never reordered or written
func prepareCurve(c Curve) []curvePoint {
	pts := make([]curvePoint, 0, len(c))
	for _, p := range c {
		// A coordinate that is not a finite number cannot place a point on the
		// curve, so it is ignored rather than poisoning the segments around it
		if !finite(p.In) || !finite(p.Out) {
			continue
		}
		pts = append(pts, curvePoint{clampUnit(p.In), clampUnit(p.Out)})
	}
	// Order by input so the evaluation is independent of the listed order. The
	// sort is stable, which keeps the input order within a run of equal In for
	// the collapse below
	sort.SliceStable(pts, func(i, j int) bool { return pts[i].in < pts[j].in })

	// Collapse coincident inputs. Keeping the last of a run makes the later of
	// two points at the same In win, which is the one a caller would expect to
	// take effect
	out := pts[:0]
	for _, p := range pts {
		if n := len(out); n > 0 && out[n-1].in == p.in {
			out[n-1] = p
		} else {
			out = append(out, p)
		}
	}
	return out
}

// evalCurve evaluates a prepared curve at a finite x in [0,1]. There is always
// at least one point and no duplicate inputs, so an interior segment has a
// positive width
func evalCurve(pts []curvePoint, x float32) float32 {
	first, last := pts[0], pts[len(pts)-1]
	if x <= first.in {
		return first.out
	}
	if x >= last.in {
		return last.out
	}
	// Find the first point above x; the segment is the point before it
	lo, hi := 0, len(pts)-1
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if pts[mid].in <= x {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	p0, p1 := pts[lo-1], pts[lo]
	t := (x - p0.in) / (p1.in - p0.in)
	return p0.out + (p1.out-p0.out)*t
}

// identityCurve reports whether a prepared curve maps every input to itself.
// Skipping such a node keeps an explicit identity adjustment bit-for-bit inert,
// including on partly transparent pixels where dividing out alpha and
// multiplying it back could round
func identityCurve(pts []curvePoint) bool {
	if pts[0].in != 0 || pts[len(pts)-1].in != 1 {
		return false
	}
	for _, p := range pts {
		if p.in != p.out {
			return false
		}
	}
	return true
}

// applyCurveAdjustment applies a curve node in place to the buffer the
// surrounding group composites into. That buffer is always document-sized and at
// the document origin, so a mask is read directly in document coordinates
func applyCurveAdjustment(c *CurveAdjustment, dst *raster.Buffer) {
	pts := prepareCurve(c.Curve)
	if len(pts) == 0 || identityCurve(pts) {
		return
	}
	strength := strengthOr(c.Strength)
	parallel.Rows(dst.Height, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := y * dst.Width * 4
			for x := 0; x < dst.Width; x++ {
				i := row + x*4
				a := dst.Pix[i+3]
				// A fully transparent pixel has no color to curve. Leaving it
				// alone also avoids dividing by zero and inventing color in a
				// pixel that should stay empty
				if !(a > 0) {
					continue
				}
				cov := strength
				if c.Mask != nil {
					cov *= clampUnit(c.Mask.Coverage(x, y))
				}
				if !(cov > 0) {
					continue
				}
				// Recover straight linear color, curve it, and premultiply
				// again. Clamping the straight value to [0,1] keeps the output
				// color at or below alpha even if a producer left the input
				// above its alpha, so the pixel stays validly premultiplied
				inv := 1 / a
				for ch := 0; ch < 3; ch++ {
					j := i + ch
					s := clampUnit(dst.Pix[j] * inv)
					out := evalCurve(pts, s)
					if cov < 1 {
						out = s + (out-s)*cov
					}
					dst.Pix[j] = out * a
				}
			}
		}
	})
}

// clampUnit constrains v to [0,1]. A non-finite value such as NaN becomes zero,
// so one bad pixel cannot spread through later operations
func clampUnit(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// finite reports whether v is neither NaN nor an infinity
func finite(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// strengthOr treats a non-positive strength as full strength, mirroring
// opacityOr, and clamps above one
func strengthOr(s float32) float32 {
	if !(s > 0) {
		return 1
	}
	if s > 1 {
		return 1
	}
	return s
}
