package canvas

import (
	"image"

	"github.com/odevine/impasto/gradient"
	"github.com/odevine/impasto/internal/parallel"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
)

// luminance is the weighted sum of straight linear RGB that selects a gradient
// parameter. The weights are ISO 32000-2's, the same ones the non-separable
// blend modes use, so an adjustment and a Luminosity blend judge a color alike
func luminance(r, g, b float32) float32 {
	return 0.3*r + 0.59*g + 0.11*b
}

// clamp01 constrains a value to [0,1]
func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// Adjustment maps the luminance of the pixels composited beneath it through a
// gradient, Photoshop's Gradient Map. It is a Node and takes a place in a layer
// stack like a layer or a group, but it draws nothing of its own: it reads the
// backdrop that has already been composited beneath it and replaces the color of
// every visible pixel with the color its luminance selects from Gradient.
//
// A pixel's key is the luminance of its straight (un-premultiplied) linear color,
// with the ISO 32000-2 coefficients and no alpha term. The key selects a
// parameter in [0,1] along the gradient, and the gradient's color there replaces
// the pixel's color. A hard stop in Gradient is a hard edge in the result, because
// the key is exact and crossing the stop moves the whole color.
//
// The alpha of every pixel is kept exactly as it was, so a transparent backdrop
// stays transparent and a partly transparent one stays equally transparent. The
// gradient's per-stop opacity still applies: it scales how much of the mapped
// color lands, so a stop with Opacity 0 leaves that luminance unmapped. Opacity
// scales the whole adjustment, and Mask gates it in document coordinates; both
// behave as they do on a layer, and a nil or non-positive Opacity is fully
// opaque. An adjustment composites Normal over the backdrop by construction,
// because it has no source color of its own to blend another way.
//
// An adjustment reads the backdrop and never writes a layer's content, so put it
// above the layers whose colors it maps. A layer above it is composited after it
// and is not changed by it. Inside an isolated group it maps the group's own
// composite, which begins transparent, so it has nothing to map until the group
// has drawn something. A zero-value Adjustment has no Gradient, is not enabled,
// and touches nothing
type Adjustment struct {
	Gradient *gradient.Gradient
	Opacity  float32
	Mask     mask.Mask
}

func (*Adjustment) isNode() {}

// enabled reports whether the node has a gradient to map through. No gradient
// means no color to select, so the node is skipped
func (a *Adjustment) enabled() bool {
	return a != nil && a.Gradient != nil
}

// applyAdjustment maps the visible pixels of the backdrop inside rect in place.
// rect is intersected with the backdrop, so a node placed outside the document
// touches nothing. The backdrop is always the render output, never a caller's
// layer content, so writing to it cannot disturb a Content buffer
func applyAdjustment(backdrop *raster.Buffer, a *Adjustment, rect image.Rectangle) {
	r := rect.Intersect(image.Rect(0, 0, backdrop.Width, backdrop.Height))
	if r.Empty() {
		return
	}
	g := a.Gradient
	strength := opacityOr(a.Opacity)
	// Grade the luminance in the sRGB encoding, which is the space gradient
	// stop positions are given in. Doing it in linear light would crush the
	// middle of the ramp toward the dark end, so a mid-gray key would select a
	// stop far darker than its position says, unlike Photoshop
	parallel.Rows(r.Dy(), func(lo, hi int) {
		for y := r.Min.Y + lo; y < r.Min.Y+hi; y++ {
			i := (y*backdrop.Width + r.Min.X) * 4
			for x := r.Min.X; x < r.Max.X; x++ {
				alpha := backdrop.Pix[i+3]
				if alpha > 0 {
					// The key is the luminance of the straight color, so the
					// premultiplied pixel is divided out first. A pixel with no
					// alpha has no color to map and is left byte for byte
					inv := 1 / alpha
					key := clamp01(luminance(
						raster.LinearToSRGB(backdrop.Pix[i]*inv),
						raster.LinearToSRGB(backdrop.Pix[i+1]*inv),
						raster.LinearToSRGB(backdrop.Pix[i+2]*inv)))
					w := strength
					if m := a.Mask; m != nil {
						w *= m.Coverage(x, y)
					}
					mr, mg, mb, mop := g.Sample(key)
					w = clamp01(w * mop)
					// Mix the mapped color into the pixel's straight color, then
					// premultiply at the original alpha. The alpha channel itself
					// is not written, so coverage and transparency are preserved
					backdrop.Pix[i] = alpha * (backdrop.Pix[i]*inv*(1-w) + mr*w)
					backdrop.Pix[i+1] = alpha * (backdrop.Pix[i+1]*inv*(1-w) + mg*w)
					backdrop.Pix[i+2] = alpha * (backdrop.Pix[i+2]*inv*(1-w) + mb*w)
				}
				i += 4
			}
		}
	})
}
