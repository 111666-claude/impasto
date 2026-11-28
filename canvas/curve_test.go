package canvas

import (
	"math"
	"slices"
	"testing"

	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
)

// midtoneCurve lifts the midpoint to 0.75 while pinning black and white, the
// curve used throughout these tests
var midtoneCurve = Curve{{0, 0}, {0.5, 0.75}, {1, 1}}

// TestCurveMidtone maps the three canonical inputs through the documented curve.
// The input is linear light, so 0.5 is 0.5 and not an sRGB code
func TestCurveMidtone(t *testing.T) {
	cases := []struct{ in, want float32 }{
		{0, 0},
		{0.5, 0.75},
		{1, 1},
	}
	for _, c := range cases {
		if got := midtoneCurve.At(c.in); math.Abs(float64(got-c.want)) > 1e-6 {
			t.Errorf("At(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

// TestCurvePiecewise checks the segments either side of the midpoint and that the
// curve is flat outside its endpoints
func TestCurvePiecewise(t *testing.T) {
	cases := []struct{ in, want float32 }{
		{-1, 0},       // clamped below the first point
		{0.25, 0.375}, // first segment, halfway up to the midpoint
		{0.75, 0.875}, // second segment, halfway back to white
		{2, 1},        // clamped above the last point
	}
	for _, c := range cases {
		if got := midtoneCurve.At(c.in); math.Abs(float64(got-c.want)) > 1e-6 {
			t.Errorf("At(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

// TestCurveUnsortedAndDuplicate pins the documented handling: points are ordered
// by input, and the last of several at the same input wins
func TestCurveUnsortedAndDuplicate(t *testing.T) {
	unsorted := Curve{{1, 1}, {0.5, 0.75}, {0, 0}}
	if got := unsorted.At(0.5); math.Abs(float64(got-0.75)) > 1e-6 {
		t.Errorf("unsorted At(0.5) = %v, want 0.75", got)
	}
	dup := Curve{{0.5, 0.1}, {0, 0}, {0.5, 0.9}, {1, 1}}
	if got := dup.At(0.5); math.Abs(float64(got-0.9)) > 1e-6 {
		t.Errorf("duplicate At(0.5) = %v, want the later point 0.9", got)
	}
}

// TestCurveNonFiniteAndOutOfRange pins that non-finite points are ignored and
// finite out-of-range coordinates are clamped rather than producing an invalid
// color
func TestCurveNonFiniteAndOutOfRange(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	// Out-of-range Out values clamp to the nearest end, so the midpoint is
	// pulled all the way to black and the endpoints stay put
	c := Curve{{0, 0}, {0.5, -1}, {1, 2}}
	if got := c.At(0.5); math.Abs(float64(got-0)) > 1e-6 {
		t.Errorf("At(0.5) = %v, want the clamped 0", got)
	}
	if got := c.At(1); math.Abs(float64(got-1)) > 1e-6 {
		t.Errorf("At(1) = %v, want the clamped 1", got)
	}

	// A point with a non-finite coordinate is ignored. Here the NaN-In and
	// Inf-Out points drop out, and In=2 clamps to 1 where the later (1,1) then
	// wins the collapse, leaving the diagonal, so the result is the input
	bad := Curve{{0, 0}, {nan, 0.5}, {0.5, inf}, {2, 0.75}, {1, 1}}
	for _, x := range []float32{0, 0.3, 0.5, 0.9, 1} {
		if got := bad.At(x); math.Abs(float64(got-x)) > 1e-6 {
			t.Errorf("At(%v) = %v, want %v after dropping non-finite points", x, got, x)
		}
	}

	// An all-bad curve is the identity
	if got := (Curve{{nan, nan}}).At(0.3); math.Abs(float64(got-0.3)) > 1e-6 {
		t.Errorf("bad curve At(0.3) = %v, want 0.3", got)
	}
	// A single usable point is constant
	if got := (Curve{{0.5, 0.2}}).At(0); math.Abs(float64(got-0.2)) > 1e-6 {
		t.Errorf("single point At(0) = %v, want 0.2", got)
	}
}

// TestCurveAdjustmentMidtones renders a fixed grayscale strip through the
// adjustment and checks the three canonical inputs come out as documented
func TestCurveAdjustmentMidtones(t *testing.T) {
	content := raster.MustNewBuffer(3, 1)
	content.Set(0, 0, 0, 0, 0, 1)
	content.Set(1, 0, 0.5, 0.5, 0.5, 1)
	content.Set(2, 0, 1, 1, 1, 1)

	out := MustRender(&Document{Width: 3, Height: 1, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: content},
			&CurveAdjustment{Curve: midtoneCurve},
		},
	}})

	want := []float32{0, 0.75, 1}
	for x, w := range want {
		r, g, b, a := out.At(x, 0)
		if math.Abs(float64(r-w)) > 1e-6 || math.Abs(float64(g-w)) > 1e-6 || math.Abs(float64(b-w)) > 1e-6 {
			t.Errorf("pixel %d = (%v,%v,%v), want %v", x, r, g, b, w)
		}
		if a != 1 {
			t.Errorf("pixel %d alpha = %v, want 1", x, a)
		}
	}
}

// TestCurveAdjustmentPositionInStack pins that a layer below the node is
// adjusted and one composited above it is not, whichever channels it uses
func TestCurveAdjustmentPositionInStack(t *testing.T) {
	const w, h = 4, 4
	out := MustRender(&Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: fill(w, h, 0.5, 0.5, 0.5, 1)},
			&CurveAdjustment{Curve: midtoneCurve},
			// Opaque and drawn above the adjustment, so it survives untouched
			&Layer{Content: fill(w, h, 0.5, 0.5, 0.5, 1)},
		},
	}})
	if r, _, _, _ := out.At(2, 2); math.Abs(float64(r-0.5)) > 1e-6 {
		t.Errorf("layer above the adjustment = %v, want the unadjusted 0.5", r)
	}
}

// TestCurveAdjustmentOnlyChannelsBelow checks a partly covered backdrop: the
// part the top layer covers keeps the top color, the rest shows the adjusted
// backdrop
func TestCurveAdjustmentOnlyChannelsBelow(t *testing.T) {
	const w, h = 4, 1
	// The bottom layer spans the document, the top layer covers only the left
	// half, and both are the same mid-gray
	bottom := fill(w, h, 0.5, 0.5, 0.5, 1)
	top := raster.MustNewBuffer(2, 1)
	for x := 0; x < 2; x++ {
		top.Set(x, 0, 0.5, 0.5, 0.5, 1)
	}
	out := MustRender(&Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: bottom},
			&CurveAdjustment{Curve: midtoneCurve},
			&Layer{Content: top},
		},
	}})
	if r, _, _, _ := out.At(0, 0); math.Abs(float64(r-0.5)) > 1e-6 {
		t.Errorf("covered pixel = %v, want the top layer's unadjusted 0.5", r)
	}
	if r, _, _, _ := out.At(3, 0); math.Abs(float64(r-0.75)) > 1e-6 {
		t.Errorf("uncovered pixel = %v, want adjusted 0.75", r)
	}
}

// TestCurveAdjustmentPreservesAlphaAndPremultiplication drives a partly
// transparent pixel through the curve and requires alpha to survive unchanged and
// color to stay at or below it
func TestCurveAdjustmentPreservesAlphaAndPremultiplication(t *testing.T) {
	// Straight gray 0.5 at half alpha, stored premultiplied
	content := raster.MustNewBuffer(1, 1)
	content.Set(0, 0, 0.25, 0.25, 0.25, 0.5)

	out := MustRender(&Document{Width: 1, Height: 1, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: content},
			&CurveAdjustment{Curve: midtoneCurve},
		},
	}})
	r, g, b, a := out.At(0, 0)
	if a != 0.5 {
		t.Fatalf("alpha = %v, want 0.5", a)
	}
	// 0.5 straight curves to 0.75, premultiplied by 0.5 is 0.375
	if math.Abs(float64(r-0.375)) > 1e-6 || math.Abs(float64(g-0.375)) > 1e-6 || math.Abs(float64(b-0.375)) > 1e-6 {
		t.Errorf("color = (%v,%v,%v), want 0.375", r, g, b)
	}
	if r > a || g > a || b > a {
		t.Errorf("color above alpha breaks premultiplication: (%v,%v,%v) a%v", r, g, b, a)
	}
}

// TestCurveAdjustmentLeavesTransparentPixels pins that a fully transparent pixel
// is skipped by the node, so it never divides by zero or turns stray color into
// visible pixels
func TestCurveAdjustmentLeavesTransparentPixels(t *testing.T) {
	const w = 2
	// A zero-alpha pixel that still carries color next to an opaque mid-gray
	dst := raster.MustNewBuffer(w, 1)
	dst.Pix[0], dst.Pix[1], dst.Pix[2] = 0.3, 0.2, 0.1
	dst.Set(1, 0, 0.5, 0.5, 0.5, 1)
	want := slices.Clone(dst.Pix)

	applyCurveAdjustment(&CurveAdjustment{Curve: midtoneCurve}, dst)

	// The transparent pixel is untouched, exactly as it was
	for ch := 0; ch < 4; ch++ {
		if dst.Pix[ch] != want[ch] {
			t.Errorf("transparent pixel channel %d = %v, want the untouched %v", ch, dst.Pix[ch], want[ch])
		}
	}
	// The opaque neighbor is curved as usual
	if r := dst.Pix[4]; math.Abs(float64(r-0.75)) > 1e-6 {
		t.Errorf("opaque neighbor = %v, want 0.75", r)
	}
}

// TestCurveAdjustmentMaskAndStrength checks that a mask confines the change to
// document coordinates and that strength blends toward the original
func TestCurveAdjustmentMaskAndStrength(t *testing.T) {
	const w = 4
	halves := mask.FuncMask(func(x, y int) float32 {
		if x < 2 {
			return 1
		}
		return 0
	})
	out := MustRender(&Document{Width: w, Height: 1, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: fill(w, 1, 0.5, 0.5, 0.5, 1)},
			&CurveAdjustment{Curve: midtoneCurve, Mask: halves},
		},
	}})
	if r, _, _, _ := out.At(0, 0); math.Abs(float64(r-0.75)) > 1e-6 {
		t.Errorf("masked-in pixel = %v, want 0.75", r)
	}
	if r, _, _, _ := out.At(3, 0); math.Abs(float64(r-0.5)) > 1e-6 {
		t.Errorf("masked-out pixel = %v, want 0.5", r)
	}

	half := MustRender(&Document{Width: 1, Height: 1, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: fill(1, 1, 0.5, 0.5, 0.5, 1)},
			&CurveAdjustment{Curve: midtoneCurve, Strength: 0.5},
		},
	}})
	// Halfway between 0.5 and 0.75
	if r, _, _, _ := half.At(0, 0); math.Abs(float64(r-0.625)) > 1e-6 {
		t.Errorf("half strength = %v, want 0.625", r)
	}
	// A non-positive strength is full strength, like opacity
	full := MustRender(&Document{Width: 1, Height: 1, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: fill(1, 1, 0.5, 0.5, 0.5, 1)},
			&CurveAdjustment{Curve: midtoneCurve, Strength: 0},
		},
	}})
	if r, _, _, _ := full.At(0, 0); math.Abs(float64(r-0.75)) > 1e-6 {
		t.Errorf("zero strength = %v, want full strength 0.75", r)
	}
}

// TestCurveAdjustmentInIsolatedGroup pins that inside an isolated group the node
// sees only the group's own children, never the backdrop outside it
func TestCurveAdjustmentInIsolatedGroup(t *testing.T) {
	const w, h = 4, 4
	doc := &Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers: []Node{
			// 0.5 backdrop outside the group
			&Layer{Content: fill(w, h, 0.5, 0.5, 0.5, 1)},
			&Group{
				PassThrough: false,
				Opacity:     1,
				Layers: []Node{
					// Fully transparent child, so the group composite is empty
					// and the adjustment has nothing to curve
					&Layer{Content: raster.MustNewBuffer(w, h)},
					&CurveAdjustment{Curve: midtoneCurve},
				},
			},
		},
	}}
	out := MustRender(doc)
	if r, _, _, _ := out.At(2, 2); math.Abs(float64(r-0.5)) > 1e-6 {
		t.Errorf("backdrop seen through the isolated group = %v, want unadjusted 0.5", r)
	}

	// With an opaque child the adjustment reaches it, and the group lands on the
	// backdrop after being curved
	doc.Root.Layers[1].(*Group).Layers[0] = &Layer{Content: fill(w, h, 0.5, 0.5, 0.5, 1)}
	out = MustRender(doc)
	if r, _, _, _ := out.At(2, 2); math.Abs(float64(r-0.75)) > 1e-6 {
		t.Errorf("isolated group child = %v, want 0.75", r)
	}
}

// TestCurveAdjustmentNestedGroups checks the node works at depth and that a
// pass-through group's adjustment reaches the backdrop shared with its parent
func TestCurveAdjustmentNestedGroups(t *testing.T) {
	const w, h = 4, 4
	out := MustRender(&Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: fill(w, h, 0.5, 0.5, 0.5, 1)},
			&Group{
				PassThrough: true,
				Layers: []Node{
					&Group{
						PassThrough: true,
						Layers:      []Node{&CurveAdjustment{Curve: midtoneCurve}},
					},
				},
			},
		},
	}})
	if r, _, _, _ := out.At(2, 2); math.Abs(float64(r-0.75)) > 1e-6 {
		t.Errorf("nested pass-through adjustment = %v, want 0.75", r)
	}
}

// TestCurveAdjustmentDoesNotBreakClipBase pins that a node between a base and a
// clipped layer leaves the base in place, so the clipped layer still attaches
func TestCurveAdjustmentDoesNotBreakClipBase(t *testing.T) {
	const w, h = 4, 4
	base := raster.MustNewBuffer(w, h)
	for x := 0; x < 2; x++ {
		for y := 0; y < h; y++ {
			base.Set(x, y, 0.5, 0.5, 0.5, 1)
		}
	}
	top := fill(w, h, 1, 0, 0, 1)
	out := MustRender(&Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: base},
			&CurveAdjustment{Curve: midtoneCurve},
			&Layer{Content: top, ClipToBelow: true},
		},
	}})
	// Left half: the red clip shows over the base
	if r, g, _, a := out.At(0, 0); r < 0.99 || g > 0.01 || a < 0.99 {
		t.Errorf("clipped area = (%v,%v) a%v, want red over the base", r, g, a)
	}
	// Right half: base absent, so the clipped layer is empty
	if _, _, _, a := out.At(3, 0); a > 0.01 {
		t.Errorf("clip past the base alpha = %v, want 0", a)
	}
}

// TestCurveAdjustmentLeavesContentUntouched pins that the node changes only the
// composite, never a caller's content buffer
func TestCurveAdjustmentLeavesContentUntouched(t *testing.T) {
	content := fill(8, 8, 0.5, 0.5, 0.5, 1)
	before := slices.Clone(content.Pix)
	MustRender(&Document{Width: 8, Height: 8, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: content},
			&CurveAdjustment{Curve: midtoneCurve},
		},
	}})
	if !slices.Equal(before, content.Pix) {
		t.Error("curve adjustment modified the layer content")
	}
}

// TestCurveAdjustmentIdentityIsInert pins that a curve equal to the diagonal, or
// one with no usable points, changes nothing even on partly transparent pixels
func TestCurveAdjustmentIdentityIsInert(t *testing.T) {
	content := raster.MustNewBuffer(2, 1)
	content.Set(0, 0, 0.25, 0.2, 0.1, 0.5)
	content.Set(1, 0, 0.1, 0.3, 0.2, 0.7)
	want := MustRender(&Document{Width: 2, Height: 1, Root: Group{
		PassThrough: true, Layers: []Node{&Layer{Content: content}},
	}})

	for name, c := range map[string]Curve{
		"diagonal": {{0, 0}, {1, 1}},
		"empty":    nil,
		"all bad":  {{float32(math.NaN()), 0.5}},
	} {
		t.Run(name, func(t *testing.T) {
			got := MustRender(&Document{Width: 2, Height: 1, Root: Group{
				PassThrough: true, Layers: []Node{
					&Layer{Content: content},
					&CurveAdjustment{Curve: c},
				},
			}})
			if !slices.Equal(got.Pix, want.Pix) {
				t.Errorf("identity curve changed the render: %v want %v", got.Pix, want.Pix)
			}
		})
	}
}

// TestCurveAdjustmentMatchesCurveOutput cross-checks the per-pixel render against
// Curve.At at a spread of inputs, so the node and the curve cannot drift apart
func TestCurveAdjustmentMatchesCurveOutput(t *testing.T) {
	const w = 16
	content := raster.MustNewBuffer(w, 1)
	for x := 0; x < w; x++ {
		v := float32(x) / (w - 1)
		content.Set(x, 0, v, v, v, 1)
	}
	out := MustRender(&Document{Width: w, Height: 1, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: content},
			&CurveAdjustment{Curve: midtoneCurve},
		},
	}})
	for x := 0; x < w; x++ {
		in := float32(x) / (w - 1)
		want := midtoneCurve.At(in)
		if r, _, _, _ := out.At(x, 0); math.Abs(float64(r-want)) > 1e-6 {
			t.Errorf("x=%d in=%v: render %v, Curve.At %v", x, in, r, want)
		}
	}
}

// TestCurveAdjustmentDeterministic pins that the node does not introduce any
// scheduling-dependent output
func TestCurveAdjustmentDeterministic(t *testing.T) {
	build := func() *Document {
		return &Document{Width: 64, Height: 64, Root: Group{
			PassThrough: true,
			Layers: []Node{
				&Layer{Content: blob(64, 64, 0)},
				&CurveAdjustment{Curve: Curve{{0, 0}, {0.3, 0.5}, {0.7, 0.8}, {1, 1}}},
			},
		}}
	}
	a, b := MustRender(build()), MustRender(build())
	if !slices.Equal(a.Pix, b.Pix) {
		t.Fatal("curve adjustment render is not deterministic")
	}
}

// TestCurveAdjustmentFixedImage renders a fixed multi-layer scene and pins the
// raw floats, so the whole path is checked against numbers rather than only
// internal consistency
func TestCurveAdjustmentFixedImage(t *testing.T) {
	const w, h = 2, 1
	under := raster.MustNewBuffer(w, h)
	// Straight values (0.4, 0.8, 1.0) at half alpha, stored premultiplied
	under.Set(0, 0, 0.2, 0.4, 0.5, 0.5)
	under.Set(1, 0, 0.1, 0.1, 0.1, 0.25)

	out := MustRender(&Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: under},
			&CurveAdjustment{Curve: Curve{{0, 0}, {0.5, 0.75}, {1, 1}}},
		},
	}})

	// Curve(0.4)=0.6, Curve(0.8)=0.9, Curve(1)=1, premultiplied by 0.5
	if r, g, b, a := out.At(0, 0); !approx(r, 0.3) || !approx(g, 0.45) || !approx(b, 0.5) || a != 0.5 {
		t.Errorf("pixel (0,0) = (%v,%v,%v) a%v, want (0.3,0.45,0.5) a0.5", r, g, b, a)
	}
	// Straight 0.4 curves to 0.6, premultiplied by 0.25
	if r, _, _, a := out.At(1, 0); !approx(r, 0.15) || a != 0.25 {
		t.Errorf("pixel (1,0) = r%v a%v, want 0.15 a0.25", r, a)
	}
}

// approx is a 1e-6 equality for the fixed-image expectations
func approx(a, b float32) bool {
	d := float64(a - b)
	return d < 1e-6 && d > -1e-6
}

// TestCurveAdjustmentClampsAboveAlpha pins that an input whose color exceeds its
// alpha, which is not validly premultiplied, is clamped rather than pushed
// further out of range, so the output stays at or below alpha
func TestCurveAdjustmentClampsAboveAlpha(t *testing.T) {
	dst := raster.MustNewBuffer(1, 1)
	// Straight would read as 1.6, above alpha's ceiling of 1
	dst.Set(0, 0, 0.8, 0.8, 0.8, 0.5)
	applyCurveAdjustment(&CurveAdjustment{Curve: midtoneCurve}, dst)
	r, g, b, a := dst.At(0, 0)
	if r > a || g > a || b > a {
		t.Errorf("clamp failed: color (%v,%v,%v) above alpha %v", r, g, b, a)
	}
	if a != 0.5 {
		t.Errorf("alpha = %v, want 0.5", a)
	}
	// Straight 1.0 clamps to 1.0, curves to 1.0, premultiplied by 0.5
	if !approx(r, 0.5) {
		t.Errorf("clamped color = %v, want 0.5", r)
	}
}

// TestCurveAdjustmentDoesNotEmitPixels pins that the node is not a layer: a
// document holding only an adjustment over a transparent backdrop stays empty
func TestCurveAdjustmentDoesNotEmitPixels(t *testing.T) {
	out := MustRender(&Document{Width: 4, Height: 4, Root: Group{
		PassThrough: true,
		Layers:      []Node{&CurveAdjustment{Curve: midtoneCurve}},
	}})
	for i, v := range out.Pix {
		if v != 0 {
			t.Fatalf("adjustment emitted pixel channel %d = %v", i, v)
		}
	}
}

// ensure the node satisfies the closed interface
var _ Node = (*CurveAdjustment)(nil)
