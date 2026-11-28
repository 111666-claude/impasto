package canvas

import (
	"image"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/internal/parallel"
	"github.com/odevine/impasto/raster"
)

// LumaSelect chooses which end of the backdrop's luminance range reveals the
// layer
type LumaSelect = blend.LumaSelect

const (
	// LumaDark reveals the layer where the already-composited backdrop is dark
	LumaDark = blend.LumaDark
	// LumaLight reveals it where the backdrop is bright
	LumaLight = blend.LumaLight
)

// LumaCondition makes a layer's visibility depend on the linear luminance of
// the backdrop beneath it, the pixels composited before the layer. It replaces
// a hand-painted luminance mask with one derived from the backdrop at render
// time, so the condition stays correct when the backdrop changes.
//
// Dark and Light are the linear-light luminance endpoints of the transition,
// in [0,1]; Feather widens the transition by that much on each side. With
// Select LumaDark the layer is fully visible at luminance Dark-Feather and
// below, fades linearly across [Dark-Feather, Light+Feather], and is fully
// hidden at Light+Feather and above. LumaLight mirrors it. The endpoints are
// clamped to [0,1].
//
// The visibility is a coverage in [0,1] that multiplies the layer's alpha
// before compositing, so it acts together with Opacity, Mask, ClipToBelow and
// Mode rather than replacing any of them. Luminance is read from the
// backdrop's straight (un-premultiplied) linear color with the ISO 32000-2
// coefficients, so a partially transparent backdrop is judged by the color it
// has; a fully transparent one has no color and reads as luminance zero.
//
// A zero-value LumaCondition is not itself enabled; a layer opts in with a
// non-nil pointer. An enabled condition whose thresholds are NaN or whose
// widened transition has no positive width is invalid, and is ignored so the
// layer renders exactly as without one. Neither the layer's content nor the
// backdrop is ever modified
type LumaCondition struct {
	Dark    float32
	Light   float32
	Feather float32
	Select  LumaSelect
}

// ramp translates the public condition into a blend.LumaRamp, filling the
// package-default luminance weights
func (c *LumaCondition) ramp() blend.LumaRamp {
	return blend.LumaRamp{
		Lo:      c.Dark,
		Hi:      c.Light,
		Feather: c.Feather,
		Select:  c.Select,
		Weights: blend.ISOLuma,
	}
}

// enabled reports whether the condition is present and describes a usable
// transition. An invalid one is treated as absent, with a defined result rather
// than an error, because every document is otherwise renderable by construction
func (c *LumaCondition) enabled() bool {
	if c == nil {
		return false
	}
	return c.ramp().Valid()
}

// lumaCoverage reads the backdrop over rect and returns the condition's
// coverage at every pixel of rect, one value per pixel in row order. It reads
// the backdrop only; neither the backdrop nor any layer content is written to
func (c *LumaCondition) lumaCoverage(backdrop *raster.Buffer, rect image.Rectangle) []float32 {
	ramp := c.ramp()
	out := make([]float32, rect.Dx()*rect.Dy())
	parallel.Rows(rect.Dy(), func(lo, hi int) {
		for y := lo; y < hi; y++ {
			di := y * rect.Dx()
			for x := 0; x < rect.Dx(); x++ {
				i := ((rect.Min.Y+y)*backdrop.Width + rect.Min.X + x) * 4
				cb := [4]float32{
					backdrop.Pix[i], backdrop.Pix[i+1], backdrop.Pix[i+2], backdrop.Pix[i+3],
				}
				out[di+x] = ramp.Coverage(cb)
			}
		}
	})
	return out
}

// applyLumaCoverage multiplies a premultiplied buffer by the coverage field,
// one value per pixel in the buffer's row order, the same in-place scaling
// mask.Apply uses. It is how a luma condition attenuates a layer that carries
// effects, where one coverage field serves the layer and every effect so they
// fade together, as opacity does
func applyLumaCoverage(b *raster.Buffer, cov []float32) {
	parallel.Rows(b.Height, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			row := y * b.Width
			for x := 0; x < b.Width; x++ {
				c := cov[row+x]
				j := (row + x) * 4
				b.Pix[j] *= c
				b.Pix[j+1] *= c
				b.Pix[j+2] *= c
				b.Pix[j+3] *= c
			}
		}
	})
}
