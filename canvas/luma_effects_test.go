package canvas

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/effects"
	"github.com/odevine/impasto/raster"
)

// TestLumaImageLayerMatchesBuffer extends the image/buffer parity guarantee to
// a luma-conditioned layer: an NRGBA image must give the same pixels as its
// converted buffer, even though the condition forces the 8-bit fast path off
func TestLumaImageLayerMatchesBuffer(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 12, 9))
	for y := 0; y < 9; y++ {
		for x := 0; x < 12; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 30, B: 40, A: 200})
		}
	}
	cond := &LumaCondition{Dark: 0.2, Light: 0.7, Feather: 0.05, Select: LumaDark}
	viaImage, err := Render(&Document{Width: 30, Height: 24, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: ramp3(10, 24)},
		&Layer{Image: img, Origin: image.Pt(2, 3), Luma: cond},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	buf, err := raster.FromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	viaBuffer := MustRender(&Document{Width: 30, Height: 24, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: ramp3(10, 24)},
		&Layer{Content: buf, Origin: image.Pt(2, 3), Luma: cond},
	}}})
	for i := range viaImage.Pix {
		if math.Abs(float64(viaImage.Pix[i]-viaBuffer.Pix[i])) > 1e-6 {
			t.Fatalf("image and buffer luma renders differ at %d: %v vs %v", i, viaImage.Pix[i], viaBuffer.Pix[i])
		}
	}
}

// TestLumaConditionAppliesToEffects verifies the condition attenuates the layer
// and its effects together, matching an explicit per-pixel coverage multiply
func TestLumaConditionAppliesToEffects(t *testing.T) {
	const w, h = 24, 20
	bg := ramp3(8, h)
	cond := &LumaCondition{Dark: 0.15, Light: 0.55, Feather: 0.05, Select: LumaDark}
	fx := []effects.Effect{
		&effects.DropShadow{Color: color.Black, Opacity: 0.7, Angle: 0.8, Distance: 3},
		&effects.ColorOverlay{Color: color.RGBA{R: 255, A: 255}, Opacity: 0.4},
	}
	got := MustRender(&Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: bg},
		&Layer{Content: blob(14, 12, 0.1), Origin: image.Pt(5, 4), Effects: fx, Opacity: 0.9, Luma: cond},
	}}})

	// Reference: the same scene without the condition, then multiply every
	// composited contribution by the backdrop coverage is not expressible as a
	// post-step, so instead assert the defining property: a fully-hidden region
	// equals the plain backdrop and a fully-revealed dark region differs from it
	plain := MustRender(&Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: bg.Clone()},
	}}})

	// The left stripe (black, luma 0) is fully revealed: the layer changes it
	changed := false
	for y := 0; y < h; y++ {
		for x := 1; x < 7; x++ {
			i := (y*w + x) * 4
			if math.Float32bits(got.Pix[i]) != math.Float32bits(plain.Pix[i]) {
				changed = true
			}
		}
	}
	if !changed {
		t.Error("dark stripe was not modified by the revealed layer")
	}

	// The right stripe (white, luma 1) is fully hidden: it stays the backdrop
	for y := 0; y < h; y++ {
		for x := 17; x < w; x++ {
			i := (y*w + x) * 4
			for k := 0; k < 4; k++ {
				if math.Float32bits(got.Pix[i+k]) != math.Float32bits(plain.Pix[i+k]) {
					t.Fatalf("white stripe changed at (%d,%d) ch %d: %v vs %v", x, y, k, got.Pix[i+k], plain.Pix[i+k])
				}
			}
		}
	}
}

// TestLumaConditionEffectsDoNotMutateContent ensures the effects-path clone
// keeps the caller's content buffer pristine
func TestLumaConditionEffectsDoNotMutateContent(t *testing.T) {
	content := blob(12, 10, 0.2)
	before := content.Clone()
	cond := &LumaCondition{Dark: 0.2, Light: 0.6, Select: LumaDark}
	MustRender(&Document{Width: 30, Height: 24, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: ramp3(10, 24)},
		&Layer{
			Content: content, Origin: image.Pt(4, 5),
			Effects: []effects.Effect{&effects.ColorOverlay{Color: color.RGBA{R: 255, A: 255}, Opacity: 0.5}},
			Luma:    cond,
		},
	}}})
	for i := range content.Pix {
		if content.Pix[i] != before.Pix[i] {
			t.Fatalf("content mutated at %d", i)
		}
	}
}

// TestLumaBoundedMatchesPlaced requires a luma-conditioned layer to render the
// same whether its content is placed into a document-sized buffer or kept
// bounded at an origin, across inside, edge and partly-offscreen positions. It
// exercises the per-pixel backdrop indexing in the luma composite
func TestLumaBoundedMatchesPlaced(t *testing.T) {
	cond := &LumaCondition{Dark: 0.15, Light: 0.55, Feather: 0.06, Select: LumaDark}
	for _, p := range []image.Point{{20, 15}, {0, 0}, {docW - 24, docH - 20}, {-10, 20}, {30, -8}} {
		renderPair(t, docW, docH, func(c func(*raster.Buffer, int, int) *Layer) []Node {
			l := c(blob(24, 20, 0.1), p.X, p.Y)
			l.Luma = cond
			l.Mode = blend.Overlay
			l.Opacity = 0.8
			return []Node{l}
		})
	}
}
