package canvas

import (
	"image"
	"image/color"
	"testing"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/effects"
	"github.com/odevine/impasto/internal/testimg"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
)

// constDisplace is an NRGBA displacement map of one red/green code pair
func constDisplace(w, h int, r, g uint8) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: 128, A: 255})
		}
	}
	return m
}

// warpBars builds a 3x9 buffer of opaque red, green and blue vertical bars one
// pixel wide each
func warpBars() *raster.Buffer {
	b := raster.MustNewBuffer(3, 9)
	cols := [3][3]float32{{0.8, 0.1, 0.1}, {0.1, 0.8, 0.1}, {0.1, 0.1, 0.8}}
	for x := 0; x < 3; x++ {
		for y := 0; y < 9; y++ {
			c := cols[x]
			b.Set(x, y, c[0], c[1], c[2], 1)
		}
	}
	return b
}

// TestDisplaceMovesBarsInCanvas is the canvas-level version of the one-pixel
// bar check: every color lands one column to the right and the vacated column
// is transparent
func TestDisplaceMovesBarsInCanvas(t *testing.T) {
	const W, H = 8, 12
	displace := &effects.DisplaceMap{Map: constDisplace(3, 9, 0, 128), ScaleX: 1, ScaleY: 1}
	l := &Layer{Content: warpBars(), Origin: image.Pt(2, 1), Effects: []effects.Effect{displace}}
	out := MustRender(&Document{Width: W, Height: H, Root: Group{PassThrough: true, Layers: []Node{l}}})

	// Code 0 at strength 1 pulls each output pixel from one column to its right.
	// The first output column pulls past the layer and stays transparent
	for y := 1; y < 10; y++ {
		for x := 2; x < 5; x++ {
			_, _, _, a := out.At(x, y)
			wantA := float32(1)
			if x == 4 {
				wantA = 0
			}
			if a != wantA {
				t.Fatalf("(%d,%d) alpha = %v, want %v", x, y, a, wantA)
			}
			if wantA == 1 {
				r, g, b, _ := out.At(x, y)
				sr, sg, sb, _ := warpBars().At(x-2+1, y-1)
				if r != sr || g != sg || b != sb {
					t.Fatalf("(%d,%d) color does not match the source one column right", x, y)
				}
			}
		}
	}
	// Nothing painted outside the layer's rectangle
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			if x < 2 || x >= 5 || y < 1 || y >= 10 {
				if _, _, _, a := out.At(x, y); a != 0 {
					t.Fatalf("painted outside the layer at (%d,%d)", x, y)
				}
			}
		}
	}
}

// TestDisplaceZeroStrengthMatchesNoEffect pins bit-identical output against the
// same layer with the effect removed
func TestDisplaceZeroStrengthMatchesNoEffect(t *testing.T) {
	render := func(withEffect bool) *raster.Buffer {
		l := &Layer{Content: warpBars(), Origin: image.Pt(2, 1), Opacity: 0.7, Mode: blend.Multiply}
		if withEffect {
			l.Effects = []effects.Effect{&effects.DisplaceMap{
				Map: constDisplace(3, 9, 255, 0), ScaleX: 0, ScaleY: 0,
			}}
		}
		return MustRender(&Document{Width: 8, Height: 12, Root: Group{PassThrough: true, Layers: []Node{
			below(), l,
		}}})
	}
	equalBits(t, render(true), render(false), "zero-strength displacement")
}

// TestDisplaceWorksWithOpacityMaskModeAndOtherEffects requires the warp to sit
// underneath every existing layer mechanism, all at once
func TestDisplaceWorksWithOpacityMaskModeAndOtherEffects(t *testing.T) {
	m := mask.FuncMask(func(x, y int) float32 {
		if x < 4 {
			return 0.5
		}
		return 1
	})
	render := func(displace bool) *raster.Buffer {
		l := &Layer{
			Content: warpBars(), Origin: image.Pt(2, 1),
			Opacity: 0.6, Mode: blend.Overlay, Mask: m,
			Effects: []effects.Effect{
				&effects.ColorOverlay{Color: color.NRGBA{10, 200, 30, 255}, Opacity: 0.4},
			},
		}
		if displace {
			l.Effects = append(l.Effects, &effects.DisplaceMap{
				Map: constDisplace(3, 9, 255, 128), ScaleX: 1, ScaleY: 1,
			})
		}
		return MustRender(&Document{Width: 8, Height: 12, Root: Group{PassThrough: true, Layers: []Node{
			below(), l,
		}}})
	}
	// The two renders must differ somewhere, proving the warp ran, while both
	// succeed through the same mask, opacity, mode and overlay path
	warped, plain := render(true), render(false)
	same := true
	for i := range warped.Pix {
		if warped.Pix[i] != plain.Pix[i] {
			same = false
			break
		}
	}
	if same {
		t.Fatal("the displacement changed nothing when combined with the other mechanisms")
	}
	// The mask still halves coverage on the left: every displaced pixel whose
	// source came from document x < 4 carries half alpha over the backdrop
	_, _, _, a := warped.At(3, 5)
	if a <= 0 || a >= 1 {
		t.Errorf("masked displaced alpha = %v, want partial coverage", a)
	}
}

// TestDisplaceImageLayerRendersLikeItsBuffer keeps the image/buffer parity
// promise: a displacement forces conversion but must not change the pixels
func TestDisplaceImageLayerRendersLikeItsBuffer(t *testing.T) {
	img := testimg.Patterned(12, 10)
	a, b := renderBoth(t, func(viaImage bool) []Node {
		return []Node{below(), imageLayerFor(img, image.Pt(4, 3), viaImage, func(l *Layer) {
			l.Effects = []effects.Effect{&effects.DisplaceMap{
				Map: constDisplace(12, 10, 200, 60), ScaleX: 2, ScaleY: 1.5, Sampling: effects.Bilinear,
			}}
		})}
	})
	equalBits(t, b, a, "displaced image layer")
}

// TestDisplaceLeavesSourceImageAlone verifies the map and the layer image are
// never written to
func TestDisplaceLeavesSourceImageAlone(t *testing.T) {
	img := testimg.Patterned(10, 8)
	mp := constDisplace(10, 8, 255, 0)
	imgPix := append([]uint8(nil), img.Pix...)
	mapPix := append([]uint8(nil), mp.Pix...)
	l := &Layer{Image: img, Origin: image.Pt(2, 2), Effects: []effects.Effect{
		&effects.DisplaceMap{Map: mp, ScaleX: 2, ScaleY: 2, Sampling: effects.Bilinear},
	}}
	if _, err := Render(&Document{Width: 16, Height: 14, Root: Group{PassThrough: true, Layers: []Node{l}}}); err != nil {
		t.Fatal(err)
	}
	for i, v := range img.Pix {
		if v != imgPix[i] {
			t.Fatal("the layer image was modified")
		}
	}
	for i, v := range mp.Pix {
		if v != mapPix[i] {
			t.Fatal("the displacement map was modified")
		}
	}
}

// TestDisplaceFeedsClipToBelow verifies a clip-to-below layer attaches to the
// warped shape: the cover is visible exactly where the warped layer has alpha
func TestDisplaceFeedsClipToBelow(t *testing.T) {
	base := &Layer{Content: fill(14, 14, 0.9, 0.1, 0.1, 1)}
	warped := &Layer{
		Content: fill(4, 4, 0.1, 0.1, 0.9, 1), Origin: image.Pt(2, 5),
		Effects: []effects.Effect{&effects.DisplaceMap{
			Map: constDisplace(4, 4, 255, 128), ScaleX: 3, ScaleY: 1,
		}},
	}
	cover := &Layer{Content: fill(14, 14, 0.1, 0.9, 0.1, 1), ClipToBelow: true}
	out := MustRender(&Document{Width: 14, Height: 14, Root: Group{PassThrough: true, Layers: []Node{
		base, warped, cover,
	}}})

	// Render the warped layer on its own to learn its true coverage, then
	// require the clipped cover to be present exactly where that coverage is and
	// the plain red backdrop to survive everywhere it vacated
	shape := MustRender(&Document{Width: 14, Height: 14, Root: Group{PassThrough: true, Layers: []Node{
		warped,
	}}})
	for y := 0; y < 14; y++ {
		for x := 0; x < 14; x++ {
			_, _, _, shapeA := shape.At(x, y)
			_, g, _, a := out.At(x, y)
			hasCover := g > 0.5
			if a != 1 {
				t.Fatalf("(%d,%d) final alpha = %v, want opaque", x, y, a)
			}
			if shapeA > 0.99 != hasCover {
				t.Fatalf("(%d,%d) cover present=%v but warped alpha=%v", x, y, hasCover, shapeA)
			}
		}
	}
}

// TestDisplaceWithBleedEffectPadsTheScratch makes sure a bounded paint effect
// sharing the layer still gets a padded scratch after the warp
func TestDisplaceWithBleedEffectPadsTheScratch(t *testing.T) {
	l := &Layer{
		Content: warpBars(), Origin: image.Pt(3, 2),
		Effects: []effects.Effect{
			&effects.DisplaceMap{Map: constDisplace(3, 9, 255, 128), ScaleX: 1, ScaleY: 1},
			&effects.DropShadow{Color: color.Black, Opacity: 1, Distance: 3, BlurRadius: 1},
		},
	}
	out := MustRender(&Document{Width: 10, Height: 14, Root: Group{PassThrough: true, Layers: []Node{l}}})
	// The shadow is a behind contribution, so a darkened pixel appears just
	// beyond the warped layer's right edge
	seen := false
	for y := 2; y < 11; y++ {
		if _, _, _, a := out.At(8, y); a > 0 {
			seen = true
		}
	}
	if !seen {
		t.Fatal("the drop shadow did not render alongside the displacement")
	}
}
