// Package transform defines 2D affine mappings and the resampling that applies
// them to raster buffers. An Affine maps a point (x,y) to
//
//	x' = A*x + B*y + C
//	y' = D*x + E*y + F
//
// the six-float form of the 3x3 matrix with a fixed last row (0,0,1). The
// constructors build the common mappings, Multiply composes them, and Invert
// reverses one. Warp resamples a buffer through a mapping by inverting it and
// walking the output pixel centers, so every output pixel knows exactly where
// to read its source: no forward mapping, no holes.
//
// Coordinates follow the image convention: pixel k spans [k,k+1) and its
// center sits at k+0.5, so a w by h buffer covers [0,w] by [0,h].
package transform

import (
	"errors"
	"image"
	"math"

	"github.com/odevine/impasto/internal/parallel"
	"github.com/odevine/impasto/raster"
)

// Affine is a 2D affine map x' = M*x + t, the six non-trivial entries of the
// 3x3 matrix
//
//	| A B C |
//	| D E F |
//	| 0 0 1 |
//
// The zero value is not a usable map; build one with Identity or one of the
// other constructors.
type Affine struct {
	A, B, C float32
	D, E, F float32
}

// Sampling selects how Warp reads source pixels between their centers.
type Sampling int

const (
	// NearestNeighbor picks the source pixel whose center is closest. It keeps
	// hard edges hard and is the zero value, so a layer that leaves Sampling
	// unset gets it.
	NearestNeighbor Sampling = iota
	// Bilinear blends the four pixels around the sample point, weighted by
	// distance. Sampling off the source edge takes transparent taps, so an edge
	// fades out instead of picking up a fringe.
	Bilinear
)

// Errors Warp and Invert return. They are wrapped, never replaced, so errors.Is
// keeps working.
var (
	// ErrNonFinite reports a matrix holding NaN or +/-Inf, or a mapped extent
	// that overflows the finite plane.
	ErrNonFinite = errors.New("transform: non-finite affine matrix or extent")
	// ErrSingular reports a matrix whose linear part has zero determinant, so
	// it collapses area and cannot be inverted or sampled through.
	ErrSingular = errors.New("transform: singular affine matrix")
	// ErrSampling reports a Sampling value that is neither NearestNeighbor nor
	// Bilinear.
	ErrSampling = errors.New("transform: unknown sampling method")
)

// Identity returns the map that leaves every point in place
func Identity() Affine {
	return Affine{A: 1, E: 1}
}

// Translate returns the map (x,y) -> (x+tx, y+ty)
func Translate(tx, ty float32) Affine {
	return Affine{A: 1, E: 1, C: tx, F: ty}
}

// Scale returns the map (x,y) -> (sx*x, sy*y). The two factors are
// independent, so non-uniform scaling is the ordinary case
func Scale(sx, sy float32) Affine {
	return Affine{A: sx, E: sy}
}

// Rotate returns a rotation by theta radians about the origin, using the
// standard matrix
//
//	x' = cos(theta)*x - sin(theta)*y
//	y' = sin(theta)*x + cos(theta)*y
//
// In image coordinates, where y grows downward, a positive theta turns
// clockwise on screen.
func Rotate(theta float32) Affine {
	c := float32(math.Cos(float64(theta)))
	s := float32(math.Sin(float64(theta)))
	return Affine{A: c, B: -s, D: s, E: c}
}

// Shear returns the map (x,y) -> (x+shx*y, y+shy*x), skewing the axes by the
// two tangent factors
func Shear(shx, shy float32) Affine {
	return Affine{A: 1, B: shx, D: shy, E: 1}
}

// Apply maps the point (x,y) through m
func (m Affine) Apply(x, y float32) (float32, float32) {
	return m.A*x + m.B*y + m.C, m.D*x + m.E*y + m.F
}

// IsFinite reports whether all six entries are ordinary finite numbers
func (m Affine) IsFinite() bool {
	for _, v := range [6]float32{m.A, m.B, m.C, m.D, m.E, m.F} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return false
		}
	}
	return true
}

// Multiply returns the map m applied after n: (m.Multiply(n)).Apply(p) equals
// m.Apply(n.Apply(p)). Compose constructors with it to build one map out of
// translate, scale, rotate and shear pieces
func (m Affine) Multiply(n Affine) Affine {
	return Affine{
		A: m.A*n.A + m.B*n.D,
		B: m.A*n.B + m.B*n.E,
		C: m.A*n.C + m.B*n.F + m.C,
		D: m.D*n.A + m.E*n.D,
		E: m.D*n.B + m.E*n.E,
		F: m.D*n.C + m.E*n.F + m.F,
	}
}

// Invert returns the map undoing m. A singular m, whose linear part collapses
// area, has no inverse and returns ErrSingular. Arithmetic runs in float64 so
// the determinant of two float32 columns is judged exactly zero rather than
// rounding there
func (m Affine) Invert() (Affine, error) {
	if !m.IsFinite() {
		return Affine{}, ErrNonFinite
	}
	a, b, c := float64(m.A), float64(m.B), float64(m.C)
	d, e, f := float64(m.D), float64(m.E), float64(m.F)
	det := a*e - b*d
	if det == 0 {
		return Affine{}, ErrSingular
	}
	inv := 1 / det
	ia, ib := e*inv, -b*inv
	id, ie := -d*inv, a*inv
	ic := -(ia*c + ib*f)
	iF := -(id*c + ie*f)
	out := Affine{
		A: float32(ia), B: float32(ib), C: float32(ic),
		D: float32(id), E: float32(ie), F: float32(iF),
	}
	if !out.IsFinite() {
		return Affine{}, ErrNonFinite
	}
	return out, nil
}

// snapEpsilon is the distance at which a computed extent is treated as lying
// on an integer. Bounds math runs in float64 on float32 inputs, whose rounding
// error stays orders of magnitude below this, while a genuinely fractional
// float32 coordinate never lands this close.
const snapEpsilon = 1e-9

// bounds returns a conservative integer rectangle, in m's output coordinates,
// that contains every output pixel the warp can write. Pixel k covers
// [k,k+1), so the source region is [0,w) by [0,h); its four mapped corners
// define a box that is rounded out to whole output pixels. Bilinear taps past
// an edge carry zero weight, so both samplings share this box. Trim then
// drops the all-transparent border a conservative box can include. Values
// landing within snapEpsilon of an integer snap to them, keeping exact
// mappings off the rounding-error fence
func bounds(src *raster.Buffer, m Affine) (image.Rectangle, error) {
	corners := [4][2]float64{
		{0, 0}, {float64(src.Width), 0},
		{float64(src.Width), float64(src.Height)}, {0, float64(src.Height)},
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range corners {
		x := float64(m.A)*p[0] + float64(m.B)*p[1] + float64(m.C)
		y := float64(m.D)*p[0] + float64(m.E)*p[1] + float64(m.F)
		if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
			return image.Rectangle{}, ErrNonFinite
		}
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	snap := func(v float64) float64 {
		if r := math.Round(v); math.Abs(v-r) < snapEpsilon {
			return r
		}
		return v
	}
	// Output pixel X covers [X,X+1); round the box outward to whole pixels
	x0 := int(math.Floor(snap(minX)))
	y0 := int(math.Floor(snap(minY)))
	x1 := int(math.Ceil(snap(maxX)))
	y1 := int(math.Ceil(snap(maxY)))
	return image.Rect(x0, y0, x1, y1), nil
}

// trim returns the smallest sub-rectangle holding every pixel with nonzero
// alpha, or ok=false when the whole buffer is transparent
func trim(b *raster.Buffer) (r image.Rectangle, ok bool) {
	minX, minY := b.Width, b.Height
	maxX, maxY := -1, -1
	for y := 0; y < b.Height; y++ {
		for x := 0; x < b.Width; x++ {
			if b.Pix[(y*b.Width+x)*4+3] != 0 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
				ok = true
			}
		}
	}
	if !ok {
		return image.Rectangle{}, false
	}
	return image.Rect(minX, minY, maxX+1, maxY+1), true
}

// compact copies the sub-rectangle r of src into a tightly sized buffer
func compact(src *raster.Buffer, r image.Rectangle) *raster.Buffer {
	dst := raster.MustNewBuffer(r.Dx(), r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		si := (y*src.Width + r.Min.X) * 4
		di := (y - r.Min.Y) * dst.Width * 4
		copy(dst.Pix[di:di+r.Dx()*4], src.Pix[si:si+r.Dx()*4])
	}
	return dst
}

// Warp resamples src through m and returns the result together with the
// document-space point its top-left sits at. The output is the tight integer
// rectangle around the transformed content, transparent where the inverse map
// points outside the source, so callers place it as they would an unwarped
// buffer. A fully transparent source is returned untrimmed at its mapped
// position.
//
// Each output center q is mapped back through m^-1 to its source point; nearest
// sampling takes the enclosing pixel, bilinear blends the four surrounding
// pixels in premultiplied space, so partially covered edges keep their color
// and alpha in proportion and never show a black fringe. A non-finite m returns
// ErrNonFinite, a singular one ErrSingular, and an unknown Sampling
// ErrSampling. src is only read.
func Warp(src *raster.Buffer, m Affine, s Sampling) (*raster.Buffer, image.Point, error) {
	if !m.IsFinite() {
		return nil, image.Point{}, ErrNonFinite
	}
	inv, err := m.Invert()
	if err != nil {
		return nil, image.Point{}, err
	}
	if s != NearestNeighbor && s != Bilinear {
		return nil, image.Point{}, ErrSampling
	}
	// An integer translation maps pixel centers onto pixel centers, so both
	// samplings copy the source verbatim; the identity in particular must be
	// bit-for-bit. Guard the int64 range first so a huge translation falls
	// through to the general path instead of converting out from under itself
	if m.A == 1 && m.B == 0 && m.D == 0 && m.E == 1 &&
		m.C >= -1<<30 && m.C <= 1<<30 && m.F >= -1<<30 && m.F <= 1<<30 &&
		m.C == float32(int64(m.C)) && m.F == float32(int64(m.F)) {
		return src.Clone(), image.Pt(int(m.C), int(m.F)), nil
	}
	rect, err := bounds(src, m)
	if err != nil {
		return nil, image.Point{}, err
	}
	dst, err := raster.NewBuffer(rect.Dx(), rect.Dy())
	if err != nil {
		return nil, image.Point{}, err
	}
	offX, offY := float32(rect.Min.X), float32(rect.Min.Y)
	w, h := src.Width, src.Height
	parallel.Rows(dst.Height, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			qy := offY + float32(y) + 0.5
			di := y * dst.Width * 4
			for x := 0; x < dst.Width; x++ {
				qx := offX + float32(x) + 0.5
				px := inv.A*qx + inv.B*qy + inv.C
				py := inv.D*qx + inv.E*qy + inv.F
				switch s {
				case NearestNeighbor:
					// Pixel k covers [k,k+1), so the pixel enclosing the
					// sample point is floor(point); px=0.5 lands on pixel 0
					ix := int(math.Floor(float64(px)))
					iy := int(math.Floor(float64(py)))
					if uint(ix) < uint(w) && uint(iy) < uint(h) {
						si := (iy*w + ix) * 4
						copy(dst.Pix[di:di+4], src.Pix[si:si+4])
					}
				case Bilinear:
					r0, g0, b0, a0 := bilinear(src, px, py, w, h)
					dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3] = r0, g0, b0, a0
				}
				di += 4
			}
		}
	})
	// Drop the all-transparent border the conservative bounds can include, so
	// exact integer-aligned maps come out the same tight size as their source
	if r, ok := trim(dst); ok && r != image.Rect(0, 0, dst.Width, dst.Height) {
		dst = compact(dst, r)
		rect = image.Rect(rect.Min.X+r.Min.X, rect.Min.Y+r.Min.Y,
			rect.Min.X+r.Max.X, rect.Min.Y+r.Max.Y)
	}
	return dst, rect.Min, nil
}

// bilinear returns the premultiplied color at source point (px,py), blending
// the four surrounding pixels. Pixel k covers [k,k+1) with center k+0.5, so
// the lower-left pixel index is floor(px-0.5). Taps outside the source are
// transparent, so a sample half off an edge weighs the edge pixel at half and
// invents no color
func bilinear(src *raster.Buffer, px, py float32, w, h int) (r, g, b, a float32) {
	gx, gy := px-0.5, py-0.5
	x0f := math.Floor(float64(gx))
	y0f := math.Floor(float64(gy))
	x0, y0 := int(x0f), int(y0f)
	wx := gx - float32(x0f)
	wy := gy - float32(y0f)

	tap := func(tx, ty int) (float32, float32, float32, float32) {
		if uint(tx) < uint(w) && uint(ty) < uint(h) {
			i := (ty*w + tx) * 4
			return src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3]
		}
		return 0, 0, 0, 0
	}
	// First interpolate each row in x, then the two row results in y
	blend := func(c00, c10, c01, c11 float32) float32 {
		top := c00 + (c10-c00)*wx
		bot := c01 + (c11-c01)*wx
		return top + (bot-top)*wy
	}
	r00, g00, b00, a00 := tap(x0, y0)
	r10, g10, b10, a10 := tap(x0+1, y0)
	r01, g01, b01, a01 := tap(x0, y0+1)
	r11, g11, b11, a11 := tap(x0+1, y0+1)
	return blend(r00, r10, r01, r11),
		blend(g00, g10, g01, g11),
		blend(b00, b10, b01, b11),
		blend(a00, a10, a01, a11)
}
