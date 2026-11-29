package canvas

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/gradient"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/path"
	"github.com/odevine/impasto/raster"
)

// mapGradient is the black, mid gray, white ramp the basic tests use. Its stops
// sit where black, half gray and white select, so the three cells of the test
// backdrop map to black, gray and white
func mapGradient() *gradient.Gradient {
	return gradient.New(gradient.Linear, gradient.Pad, path.Point{}, path.Point{X: 1}, []gradient.Stop{
		{Pos: 0, Color: color.Black, Opacity: 1},
		{Pos: 0.5, Color: color.NRGBA{R: 128, G: 128, B: 128, A: 255}, Opacity: 1},
		{Pos: 1, Color: color.White, Opacity: 1},
	})
}

// blueToRed is the hard-stop ribbon: blue through the dark half, a jump to red
// at the midpoint, red through the bright half
func blueToRed() *gradient.Gradient {
	return gradient.New(gradient.Linear, gradient.Pad, path.Point{}, path.Point{X: 1}, []gradient.Stop{
		{Pos: 0, Color: color.NRGBA{B: 255, A: 255}, Opacity: 1},
		{Pos: 0.5, Color: color.NRGBA{B: 255, A: 255}, Opacity: 1},
		{Pos: 0.5, Color: color.NRGBA{R: 255, A: 255}, Opacity: 1},
		{Pos: 1, Color: color.NRGBA{R: 255, A: 255}, Opacity: 1},
	})
}

// mapReference returns the straight linear color the ramp selects for a pixel
// whose straight linear color is the given gray level, which is what an enabled
// adjustment at full strength must produce when the alpha is one
func mapReference(g *gradient.Gradient, v float32) [3]float32 {
	lin := raster.SRGBToLinear(v)
	key := 0.3*raster.LinearToSRGB(lin) + 0.59*raster.LinearToSRGB(lin) + 0.11*raster.LinearToSRGB(lin)
	r, gg, b, _ := g.Sample(key)
	return [3]float32{r, gg, b}
}

// TestAdjustmentMapsThreeKeys is the direct check: a backdrop of black, half
// gray and white columns, run through a black/gray/white ramp and a blue to red
// hard-stop ribbon, must read out each ramp's own color at those three keys. The
// two ramps have different shape at the midpoint, so a key that is even slightly
// wrong shows up on one of them
func TestAdjustmentMapsThreeKeys(t *testing.T) {
	const w, h = 3, 1
	backdrop := raster.MustNewBuffer(w, h)
	for x, v := range []float32{0, 0.5, 1} {
		lin := raster.SRGBToLinear(v)
		backdrop.Set(x, 0, lin, lin, lin, 1)
	}
	for name, g := range map[string]*gradient.Gradient{"black-grey-white": mapGradient(), "blue-to-red": blueToRed()} {
		out := MustRender(doc(w, h,
			&Layer{Content: backdrop.Clone()},
			&Adjustment{Gradient: g},
		))
		for x, v := range []float32{0, 0.5, 1} {
			want := mapReference(g, v)
			r, gg, b, _ := out.At(x, 0)
			if math.Abs(float64(r-want[0])) > 1e-5 ||
				math.Abs(float64(gg-want[1])) > 1e-5 ||
				math.Abs(float64(b-want[2])) > 1e-5 {
				t.Errorf("%s key %v: got (%v,%v,%v) want (%v,%v,%v)", name, v, r, gg, b, want[0], want[1], want[2])
			}
		}
	}
}

// TestAdjustmentHardStopIsSharp checks that a hard stop in the ramp is an exact
// edge in the output: two backdrops whose keys sit either side of a shared stop
// position take clearly different colors
func TestAdjustmentHardStopIsSharp(t *testing.T) {
	const w, h = 2, 1
	// Left key just under 0.5, right key just over, in sRGB gray terms
	backdrop := raster.MustNewBuffer(w, h)
	for x, v := range []float32{0.49, 0.51} {
		lin := raster.SRGBToLinear(v)
		backdrop.Set(x, 0, lin, lin, lin, 1)
	}
	out := MustRender(doc(w, h,
		&Layer{Content: backdrop},
		&Adjustment{Gradient: blueToRed()},
	))
	_, _, bl, _ := out.At(0, 0)
	r, _, _, _ := out.At(1, 0)
	if bl < 0.9 {
		t.Errorf("key below the hard stop should be blue, got %v", bl)
	}
	if r < 0.9 {
		t.Errorf("key above the hard stop should be red, got %v", r)
	}
}

// TestAdjustmentHalfStrength checks that an opacity of 0.5 lands halfway between
// the backdrop's own color and the mapped color, the same as a half-visible
// layer, and that alpha is untouched
func TestAdjustmentHalfStrength(t *testing.T) {
	const w, h = 2, 1
	backdrop := raster.MustNewBuffer(w, h)
	backdrop.Set(0, 0, 0, 0, 0, 0.5) // half-transparent transparent black
	backdrop.Set(1, 0, 0.2, 0.2, 0.2, 1)

	white := gradient.New(gradient.Linear, gradient.Pad, path.Point{}, path.Point{X: 1}, []gradient.Stop{
		{Pos: 0, Color: color.White, Opacity: 1},
		{Pos: 1, Color: color.White, Opacity: 1},
	})
	out := MustRender(doc(w, h,
		&Layer{Content: backdrop},
		&Adjustment{Gradient: white, Opacity: 0.5},
	))
	r, g, b, a := out.At(1, 0)
	// Linear 0.2 mixes half way to linear 1, giving 0.6 on every channel
	if math.Abs(float64(r)-0.6) > 1e-5 || math.Abs(float64(g)-0.6) > 1e-5 || math.Abs(float64(b)-0.6) > 1e-5 {
		t.Errorf("half-strength mix = (%v,%v,%v), want 0.6 each", r, g, b)
	}
	if a != 1 {
		t.Errorf("opaque alpha changed to %v", a)
	}
	r2, _, _, a2 := out.At(0, 0)
	if a2 != 0.5 {
		t.Errorf("half-transparent alpha changed to %v", a2)
	}
	if r2 > a2+1e-6 {
		t.Errorf("premultiplication violated: %v color over %v alpha", r2, a2)
	}
}

// TestAdjustmentLeavesAlphaAndContentAlone checks that every pixel keeps the
// alpha the backdrop had, and that the layer's content is not written to
func TestAdjustmentLeavesAlphaAndContentAlone(t *testing.T) {
	const w, h = 8, 4
	backdrop := raster.MustNewBuffer(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := float32(x) / float32(w)
			backdrop.Set(x, y, 0.3*a, 0.3*a, 0.3*a, a)
		}
	}
	before := append([]float32(nil), backdrop.Pix...)
	out := MustRender(doc(w, h,
		&Layer{Content: backdrop},
		&Adjustment{Gradient: mapGradient()},
	))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if _, _, _, a := out.At(x, y); a != before[(y*w+x)*4+3] {
				t.Fatalf("(%d,%d): alpha %v, want %v", x, y, a, before[(y*w+x)*4+3])
			}
		}
	}
	for i := range backdrop.Pix {
		if backdrop.Pix[i] != before[i] {
			t.Fatalf("layer content was written to at %d", i)
		}
	}
}

// TestAdjustmentMaskGatesInDocumentSpace checks that a mask reads in document
// coordinates, so it gates the same pixels whichever way the node is placed
func TestAdjustmentMaskGatesInDocumentSpace(t *testing.T) {
	const w, h = 16, 8
	backdrop := fill(w, h, 0.4, 0.4, 0.4, 1)
	m := mask.FuncMask(func(x, y int) float32 {
		if x < w/2 {
			return 1
		}
		return 0
	})
	masked := MustRender(doc(w, h,
		&Layer{Content: backdrop},
		&Adjustment{Gradient: mapGradient(), Mask: m},
	))
	unmasked := MustRender(doc(w, h,
		&Layer{Content: backdrop},
		&Adjustment{Gradient: mapGradient()},
	))
	plain := MustRender(doc(w, h, &Layer{Content: backdrop}))
	// Masked in: matches the unmasked mapping. Masked out: matches no node
	rMapped, _, _, _ := unmasked.At(1, 4)
	rIn, _, _, _ := masked.At(1, 4)
	if math.Abs(float64(rIn-rMapped)) > 1e-5 {
		t.Errorf("masked-in pixel %v, want mapped %v", rIn, rMapped)
	}
	rPlain, _, _, _ := plain.At(w-1, 4)
	rOut, _, _, _ := masked.At(w-1, 4)
	if math.Abs(float64(rOut-rPlain)) > 1e-5 {
		t.Errorf("masked-out pixel %v, want untouched %v", rOut, rPlain)
	}
}

// TestAdjustmentCompositesBeforeItself pins the reading order: a layer under the
// node is mapped, and a layer over it is not
func TestAdjustmentCompositesBeforeItself(t *testing.T) {
	const w, h = 4, 4
	under := fill(w, h, 0.1, 0.1, 0.1, 1)
	// Opaque red, which the black/gray/white ramp would map to a dark gray, so
	// leaving it red proves the node did not reach it
	over := fill(w, h, 1, 0, 0, 1)
	adj := &Adjustment{Gradient: mapGradient()}

	out := MustRender(doc(w, h, &Layer{Content: under}, adj, &Layer{Content: over}))
	r, g, b, _ := out.At(2, 2)
	if math.Abs(float64(r-1)) > 1e-5 || g > 1e-5 || b > 1e-5 {
		t.Errorf("layer above the adjustment was changed: (%v,%v,%v)", r, g, b)
	}

	// Moved above the over layer, both composite first. Red's key is 0.3, its
	// luminance in the sRGB space, so the ramp selects its own color at 0.3: a
	// neutral gray below the midpoint, not red and not the ramp's mid gray
	out2 := MustRender(doc(w, h, &Layer{Content: under}, &Layer{Content: over}, adj))
	r2, g2, b2, _ := out2.At(2, 2)
	wr, wg, wb, _ := mapGradient().Sample(0.3)
	if math.Abs(float64(r2-wr)) > 1e-5 || math.Abs(float64(g2-wg)) > 1e-5 ||
		math.Abs(float64(b2-wb)) > 1e-5 || g2 != r2 || b2 != r2 {
		t.Errorf("red mapped at key 0.3 = (%v,%v,%v), want the ramp's 0.3 gray (%v,%v,%v)", r2, g2, b2, wr, wg, wb)
	}
}

// TestAdjustmentTransparencyAndDisabled checks the two cases that must leave the
// render exactly as it was: a fully transparent backdrop, which has no color to
// map, and a node with no gradient, which is not enabled
func TestAdjustmentTransparencyAndDisabled(t *testing.T) {
	const w, h = 5, 3
	bg := fill(w, h, 0.2, 0.3, 0.4, 1)
	want := MustRender(doc(w, h, &Layer{Content: bg.Clone()}))
	for name, adj := range map[string]*Adjustment{
		"zero value": {},
		"empty ramp": {Gradient: gradient.New(gradient.Linear, gradient.Pad, path.Point{}, path.Point{X: 1}, nil)},
	} {
		t.Run(name, func(t *testing.T) {
			got := MustRender(doc(w, h, &Layer{Content: bg.Clone()}, adj))
			requireSame(t, 0, want, got)
		})
	}

	// A transparent backdrop maps to transparent, not to the ramp's first color
	out := MustRender(doc(w, h, &Adjustment{Gradient: mapGradient()}))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if _, _, _, a := out.At(x, y); a != 0 {
				t.Fatalf("(%d,%d) has alpha %v over an empty backdrop", x, y, a)
			}
		}
	}
}

// TestAdjustmentInIsolatedGroupMapsGroupContent checks that the node maps the
// composite of its own group, which is what an isolated group starts from, and
// that the group stays empty when nothing beneath the node drew
func TestAdjustmentInIsolatedGroupMapsGroupContent(t *testing.T) {
	const w, h = 6, 6
	// Opaque white takes the full key, which the ramp maps to white, so the
	// mapped result is visibly different from the input
	child := fill(w, h, 1, 1, 1, 1)
	g := &Group{PassThrough: false, Layers: []Node{
		&Layer{Content: child.Clone()},
		&Adjustment{Gradient: gradient.New(gradient.Linear, gradient.Pad, path.Point{}, path.Point{X: 1}, []gradient.Stop{
			{Pos: 0, Color: color.Black, Opacity: 1},
			{Pos: 1, Color: color.Black, Opacity: 1},
		})},
	}}
	out := MustRender(&Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{g}}})
	if r, g2, b, _ := out.At(3, 3); r > 1e-5 || g2 > 1e-5 || b > 1e-5 {
		t.Errorf("isolated group child was not mapped: (%v,%v,%v)", r, g2, b)
	}
	// A node in an isolated group with nothing under it stays empty
	emptyGroup := &Group{PassThrough: false, Layers: []Node{&Adjustment{Gradient: mapGradient()}}}
	out2 := MustRender(&Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{emptyGroup}}})
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if _, _, _, a := out2.At(x, y); a != 0 {
				t.Fatalf("empty isolated group drew alpha %v at (%d,%d)", a, x, y)
			}
		}
	}
}

// TestDisabledAdjustmentIsByteIdenticalToNoAdjustment pins backward
// compatibility: an omitted node and a zero-value one must give the very same
// floats, not merely a close result, so a document that never uses the feature
// renders exactly as it did before it existed
func TestDisabledAdjustmentIsByteIdenticalToNoAdjustment(t *testing.T) {
	const w, h = 13, 7
	build := func(nodes ...Node) *Document {
		return doc(w, h, append([]Node{
			&Layer{Content: fill(w, h, 0.3, 0.4, 0.5, 1)},
			&Layer{Content: blob(9, 5, 0), Origin: image.Pt(2, 1), Mode: blend.Overlay},
		}, nodes...)...)
	}
	without := MustRender(build())
	for name, adj := range map[string]*Adjustment{
		"zero value": {},
		"nil gradient": {
			Gradient: nil,
		},
	} {
		with := MustRender(build(adj))
		for i := range without.Pix {
			if without.Pix[i] != with.Pix[i] {
				t.Fatalf("%s: float %d is %v, want exactly %v", name, i, with.Pix[i], without.Pix[i])
			}
		}
	}
}

// TestAdjustmentUnderMaskAndClipKeepsClipBase pins the clip-base rule: an
// adjustment changes no layer's shape, so a clip-to-below layer above it still
// attaches to the last layer and is confined to that layer's alpha
func TestAdjustmentUnderMaskAndClipKeepsClipBase(t *testing.T) {
	const w, h = 20, 10
	base := &Layer{Content: leftHalf(w, h, 0.3, 0.3, 0.3), Opacity: 1}
	clip := &Layer{Content: fill(w, h, 0.9, 0.9, 0.9, 1), ClipToBelow: true}
	adj := &Adjustment{Gradient: mapGradient()}
	out := MustRender(doc(w, h, base, adj, clip))
	// The clip layer covers the left half, which is opaque there
	if _, _, _, a := out.At(5, 5); a < 0.99 {
		t.Errorf("clip layer was cut off where the base is: alpha %v", a)
	}
	// And nothing on the right, where the base is absent, whatever the node did
	if _, _, _, a := out.At(15, 5); a > 0.01 {
		t.Errorf("clip layer drew past its base: alpha %v", a)
	}
}
