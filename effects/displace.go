package effects

import (
	"image"
	"math"

	"github.com/odevine/impasto/internal/parallel"
	"github.com/odevine/impasto/raster"
)

// Sampling selects how a DisplaceMap reads the layer it warps.
type Sampling int

const (
	// Nearest reads the single pixel nearest to the sampled position, so an
	// integer displacement moves whole pixels with no new color values.
	Nearest Sampling = iota
	// Bilinear blends the four pixels around the sampled position, so fractional
	// displacements stay smooth. Samples past the layer edge are transparent.
	Bilinear
)

// DisplaceMap warps the layer's content by resampling it at coordinates shifted
// by a grayscale displacement map. The map's red channel drives the horizontal
// shift and its green channel the vertical shift, each scaled by the matching
// strength in pixels. Code 128 is neutral, codes below it pull samples one way
// and codes above it pull them the other, following Photoshop's displacement
// convention: a code of 0 shifts by minus the strength and 255 by plus it.
//
// Unlike the paint effects, a displacement rewrites where the layer's own
// pixels land rather than adding a contribution, so canvas applies it to the
// content before compositing the layer and its other effects. The layer's
// opacity, mask, clip and blend mode then act on the warped result exactly as
// they would on the unwarped one. Neither the layer nor the map is modified.
type DisplaceMap struct {
	// Map supplies the two displacement channels. Its top-left aligns with the
	// layer's top-left; pixels the map does not cover are treated as neutral.
	Map image.Image
	// ScaleX and ScaleY are the shift strengths in pixels for the red and green
	// channels. Negative strengths reverse the direction. A non-finite value is
	// treated as zero on that axis.
	ScaleX, ScaleY float32
	// Sampling picks nearest-neighbor or bilinear resampling of the layer. The
	// zero value, Nearest, is the hard-edged default.
	Sampling Sampling
}

// Render is present so DisplaceMap satisfies [Effect] and can be listed with the
// other layer styles. It produces no separate contribution: the displacement is
// a content transform that [ContentEffect].Apply performs instead.
func (d *DisplaceMap) Render(layer *raster.Buffer) []Rendered { return nil }

// Bleed is zero because every output pixel is written inside the layer's own
// rectangle; pixels that pull from outside the rectangle come in transparent.
func (d *DisplaceMap) Bleed() int { return 0 }

// Apply returns a buffer the same size as layer whose pixels are sampled from
// layer at the map-shifted coordinates. It never writes to layer, and a map that
// is nil or empty, or two non-finite or zero strengths, returns layer untouched
// so a no-op displacement is bit-identical to rendering without it.
func (d *DisplaceMap) Apply(layer *raster.Buffer) *raster.Buffer {
	sx, sy := d.scales()
	if d.Map == nil || d.Map.Bounds().Empty() || sx == 0 && sy == 0 {
		return layer
	}
	w, h := layer.Width, layer.Height
	out := raster.MustNewBuffer(w, h)
	parallel.Rows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			for x := 0; x < w; x++ {
				dx, dy := d.offsetAt(x, y, sx, sy)
				fx, fy := float32(x)-dx, float32(y)-dy
				si := (y*w + x) * 4
				if d.Sampling == Bilinear {
					r, g, b, a := sampleBufferBilinear(layer, fx, fy)
					out.Pix[si], out.Pix[si+1], out.Pix[si+2], out.Pix[si+3] = r, g, b, a
				} else {
					r, g, b, a := sampleBufferNearest(layer, fx, fy)
					out.Pix[si], out.Pix[si+1], out.Pix[si+2], out.Pix[si+3] = r, g, b, a
				}
			}
		}
	})
	return out
}

// scales reports the usable strengths, turning a non-finite value into zero so a
// NaN or Inf in the configuration can never poison the coordinates
func (d *DisplaceMap) scales() (sx, sy float32) {
	if math.IsInf(float64(d.ScaleX), 0) || math.IsNaN(float64(d.ScaleX)) {
		sx = 0
	} else {
		sx = d.ScaleX
	}
	if math.IsInf(float64(d.ScaleY), 0) || math.IsNaN(float64(d.ScaleY)) {
		sy = 0
	} else {
		sy = d.ScaleY
	}
	return sx, sy
}

// offsetAt returns the source shift for output pixel (x,y). Positions the map
// does not cover are neutral, so they leave the coordinates alone
func (d *DisplaceMap) offsetAt(x, y int, sx, sy float32) (dx, dy float32) {
	b := d.Map.Bounds()
	if !image.Pt(x, y).In(b) {
		return 0, 0
	}
	rc, gc := mapChannels(d.Map, x, y)
	return displace(rc, sx), displace(gc, sy)
}

// displace converts an 8-bit map channel to a signed shift. Code 128 maps to
// zero, 0 to -scale, 255 to +scale, with a piecewise-linear scale that keeps the
// three reference codes exact rather than scaling the 256-code midpoint
func displace(code uint8, scale float32) float32 {
	if code < 128 {
		return -scale * float32(128-code) / 128
	}
	return scale * float32(code-128) / 127
}

// mapChannels reads the red and green channels of an image as 8-bit codes. The
// common in-memory types take a direct read so no color.Model allocation happens
// per pixel; everything else goes through the generic color interface
func mapChannels(img image.Image, x, y int) (r, g uint8) {
	switch m := img.(type) {
	case *image.NRGBA:
		i := m.PixOffset(x, y)
		return m.Pix[i], m.Pix[i+1]
	case *image.RGBA:
		i := m.PixOffset(x, y)
		return m.Pix[i], m.Pix[i+1]
	case *image.Gray:
		v := m.GrayAt(x, y).Y
		return v, v
	case *image.Gray16:
		v := m.Gray16At(x, y).Y >> 8
		return uint8(v), uint8(v)
	default:
		cr, cg, _, _ := img.At(x, y).RGBA()
		return uint8(cr >> 8), uint8(cg >> 8)
	}
}

// sampleBufferNearest returns the premultiplied pixel nearest to (fx,fy), or
// transparent black when the position is outside the layer
func sampleBufferNearest(b *raster.Buffer, fx, fy float32) (r, g, bl, a float32) {
	x := int(math.Round(float64(fx)))
	y := int(math.Round(float64(fy)))
	return b.At(x, y)
}

// sampleBufferBilinear blends the four premultiplied pixels around (fx,fy),
// treating every sample outside the layer as transparent black
func sampleBufferBilinear(b *raster.Buffer, fx, fy float32) (r, g, bl, a float32) {
	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	lerp := func(v00, v10, v01, v11 float32) float32 {
		top := v00 + (v10-v00)*tx
		bot := v01 + (v11-v01)*tx
		return top + (bot-top)*ty
	}
	r00, g00, b00, a00 := b.At(x0, y0)
	r10, g10, b10, a10 := b.At(x0+1, y0)
	r01, g01, b01, a01 := b.At(x0, y0+1)
	r11, g11, b11, a11 := b.At(x0+1, y0+1)
	return lerp(r00, r10, r01, r11),
		lerp(g00, g10, g01, g11),
		lerp(b00, b10, b01, b11),
		lerp(a00, a10, a01, a11)
}
