package blend

import (
	"image"

	"github.com/odevine/impasto/internal/parallel"
	"github.com/odevine/impasto/raster"
)

// LumaSelect chooses which end of the backdrop's luminance range reveals a
// layer. LumaDark reveals it where the backdrop is dark, LumaLight where it is
// bright
type LumaSelect int

const (
	// LumaDark keeps the source visible on dark backdrops and hides it on
	// bright ones, the "glaze the shadows" case
	LumaDark LumaSelect = iota
	// LumaLight keeps the source visible on bright backdrops and hides it on
	// dark ones, the inverse of LumaDark
	LumaLight
)

// LumaWeights are the coefficients of the linear luminance function, ordered R,
// G, B. The zero value is not a valid weight set; use [ISOLuma]
type LumaWeights [3]float32

// ISOLuma are the luminance coefficients ISO 32000-2 fixes for the blend
// formulas, the same ones lum() uses for the non-separable modes
var ISOLuma = LumaWeights{0.3, 0.59, 0.11}

// LumaRamp is one coverage ramp against backdrop luminance. Lo and Hi are the
// linear-light luminance endpoints of the transition in [0,1], Feather widens
// it by that much on each side. Select says which side of the ramp keeps the
// source. A ramp whose widened transition has no positive width is invalid and
// CompositeLumaRect treats the whole condition as absent.
//
// For LumaDark the source is fully covered at and below Lo-Feather and fully
// hidden at and above Hi+Feather, with a linear falloff between. LumaLight is
// the mirror. Luminance is taken from the backdrop's straight color, so a
// partially transparent backdrop is judged by the color it has rather than by
// its alpha; a fully transparent backdrop has no color and reads as luminance
// zero
type LumaRamp struct {
	Lo, Hi  float32
	Feather float32
	Select  LumaSelect
	Weights LumaWeights
}

// clamp01 constrains a threshold to [0,1]; NaN passes through so valid() can
// catch it with the NaN != NaN test
func clamp01(c float32) float32 {
	if c < 0 {
		return 0
	}
	if c > 1 {
		return 1
	}
	return c
}

// Valid reports whether the ramp names real thresholds and a positive
// transition. Values are clamped first, so out-of-range endpoints simply pin
// against 0 or 1 rather than failing; only a NaN or a non-positive width is
// invalid. CompositeLumaRect ignores an invalid ramp
func (r LumaRamp) Valid() bool {
	lo, hi, f := clamp01(r.Lo), clamp01(r.Hi), clamp01(r.Feather)
	if lo != lo || hi != hi || f != f { // NaN: NaN != NaN
		return false
	}
	return hi+f > lo-f
}

// Coverage maps one backdrop pixel to the source coverage in [0,1]. cb is
// premultiplied linear, so its straight color is recovered before weighting. A
// fully transparent backdrop has no color and reads as luminance zero. The
// returned value is a pure function of the backdrop pixel and the ramp
func (r LumaRamp) Coverage(cb [4]float32) float32 {
	ab := cb[3]
	var l float32
	if ab > 0 {
		inv := 1 / ab
		l = r.Weights[0]*cb[0]*inv + r.Weights[1]*cb[1]*inv + r.Weights[2]*cb[2]*inv
	}
	lo, hi, f := clamp01(r.Lo), clamp01(r.Hi), clamp01(r.Feather)
	from, to := lo-f, hi+f
	var t float32
	if l <= from {
		t = 0
	} else if l >= to {
		t = 1
	} else {
		t = (l - from) / (to - from)
	}
	if r.Select == LumaDark {
		t = 1 - t
	}
	return t
}

// CompositeLumaRect blends src over the part of dst that src covers, scaling
// each source pixel by a coverage read from the backdrop's luminance. It is
// [CompositeRect] with a per-pixel opacity: opacity multiplies the luma
// coverage, so the condition composes with the layer's own opacity, and a
// source pixel scaled to zero leaves the backdrop untouched. An invalid ramp is
// ignored, giving the plain CompositeRect result. The origin, clipping and row
// banding follow CompositeRect
func CompositeLumaRect(dst, src *raster.Buffer, origin image.Point, m Mode, opacity float32, ramp LumaRamp) {
	if opacity <= 0 {
		return
	}
	if opacity > 1 {
		opacity = 1
	}
	if !ramp.Valid() {
		CompositeRect(dst, src, origin, m, opacity)
		return
	}
	r := image.Rect(origin.X, origin.Y, origin.X+src.Width, origin.Y+src.Height).
		Intersect(image.Rect(0, 0, dst.Width, dst.Height))
	if r.Empty() {
		return
	}
	parallel.Rows(r.Dy(), func(lo, hi int) {
		for y := r.Min.Y + lo; y < r.Min.Y+hi; y++ {
			di := (y*dst.Width + r.Min.X) * 4
			si := ((y-origin.Y)*src.Width + r.Min.X - origin.X) * 4
			for x := r.Min.X; x < r.Max.X; x++ {
				if src.Pix[si+3] == 0 {
					di += 4
					si += 4
					continue
				}
				cb := [4]float32{dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3]}
				c := ramp.Coverage(cb) * opacity
				cs := [4]float32{
					src.Pix[si] * c,
					src.Pix[si+1] * c,
					src.Pix[si+2] * c,
					src.Pix[si+3] * c,
				}
				if c == 0 {
					di += 4
					si += 4
					continue
				}
				var out [4]float32
				if m == Normal {
					// Source-over without the straight-color recovery of BlendPixel
					inv := 1 - cs[3]
					out[0] = cs[0] + cb[0]*inv
					out[1] = cs[1] + cb[1]*inv
					out[2] = cs[2] + cb[2]*inv
					out[3] = cs[3] + cb[3]*inv
				} else {
					out = BlendPixel(cb, cs, m)
				}
				dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3] = out[0], out[1], out[2], out[3]
				di += 4
				si += 4
			}
		}
	})
}
