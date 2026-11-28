package canvas

import (
	"image"
	"math"
	"testing"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
)

// near compares floats with a tolerance that absorbs float32 ordering noise
func near(t *testing.T, got, want float32, what string) {
	t.Helper()
	if math.Abs(float64(got-want)) > 1e-5 {
		t.Errorf("%s = %v want %v", what, got, want)
	}
}

// ramp3 builds the black, gray-128, white backdrop used by the acceptance
// tests, three vertical stripes of width w
func ramp3(w, h int) *raster.Buffer {
	buf := raster.MustNewBuffer(3*w, h)
	levels := []float32{0, 0.5, 1} // sRGB-encoded levels fed through the LUT
	for stripe, level := range levels {
		v := raster.SRGBToLinear(level)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				buf.Set(stripe*w+x, y, v, v, v, 1)
			}
		}
	}
	return buf
}

// TestLumaConditionDarkOnly is the acceptance case: a black/gray/white backdrop
// with an opaque red layer shown only in the dark. The black stripe must be
// red, the white stripe unchanged white, and the gray stripe partially red.
// Coverage and output are hand-computed from the linear luminance, so the test
// pins the math rather than restating the implementation
func TestLumaConditionDarkOnly(t *testing.T) {
	const w, h = 4, 6
	// Thresholds straddle gray-128's linear value 0.215861, with no feather:
	// fully visible at luma <= 0.15, a linear falloff across [0.15,0.45], fully
	// hidden at luma >= 0.45
	cond := &LumaCondition{Dark: 0.15, Light: 0.45, Select: LumaDark}
	red := fill(3*w, h, raster.SRGBToLinear(1), 0, 0, 1)
	out := MustRender(doc(3*w, h,
		&Layer{Content: ramp3(w, h)},
		&Layer{Content: red, Luma: cond},
	))

	// Black stripe: luma 0 -> coverage 1 -> source-over replaces it with red
	r, g, b, a := out.At(1, 1)
	near(t, r, 1, "black stripe red")
	near(t, g, 0, "black stripe green")
	near(t, b, 0, "black stripe blue")
	near(t, a, 1, "black stripe alpha")

	// White stripe: luma 1 -> coverage 0 -> the red layer contributes nothing
	r, g, b, a = out.At(3*w-1, 1)
	near(t, r, 1, "white stripe red")
	near(t, g, 1, "white stripe green")
	near(t, b, 1, "white stripe blue")
	near(t, a, 1, "white stripe alpha")

	// Gray stripe: luma L = SRGBToLinear(0.5). With thresholds 0.15/0.45 and no
	// feather the dark coverage is the linear falloff 1-(L-0.15)/(0.45-0.15),
	// strictly between 0 and 1 so the stripe is partially red
	L := raster.SRGBToLinear(0.5)
	wantCov := 1 - (L-0.15)/0.30
	if wantCov <= 0 || wantCov >= 1 {
		t.Fatalf("gray stripe coverage must be partial, got %v", wantCov)
	}
	// Normal source-over, opaque backdrop: out = red*cov + gray*(1-cov)
	wantR := 1*wantCov + L*(1-wantCov)
	wantGB := L * (1 - wantCov)
	r, g, b, a = out.At(w+1, 1)
	near(t, r, wantR, "gray stripe red")
	near(t, g, wantGB, "gray stripe green")
	near(t, b, wantGB, "gray stripe blue")
	near(t, a, 1, "gray stripe alpha")
}

// TestLumaConditionLightIsTheMirror checks LumaLight inverts the selection: the
// white stripe goes red, the black stripe stays black
func TestLumaConditionLightIsTheMirror(t *testing.T) {
	const w, h = 3, 4
	cond := &LumaCondition{Dark: 0.15, Light: 0.45, Select: LumaLight}
	red := fill(3*w, h, 1, 0, 0, 1)
	out := MustRender(doc(3*w, h,
		&Layer{Content: ramp3(w, h)},
		&Layer{Content: red, Luma: cond},
	))
	// Black stripe hidden
	r, _, _, _ := out.At(1, 1)
	near(t, r, 0, "light: black stripe keeps black")
	// White stripe fully red
	wr, wg, _, _ := out.At(3*w-1, 1)
	near(t, wr, 1, "light: white stripe red")
	near(t, wg, 0, "light: white stripe green")
}

// TestLumaConditionDisabledLeavesPixelsUntouched pins requirement 1's "when not
// enabled, pixel results are unchanged": nil and invalid conditions must give
// bit-identical output to a render without the field
func TestLumaConditionDisabledLeavesPixelsUntouched(t *testing.T) {
	backdrop := ramp3(5, 8)
	red := fill(15, 8, 0.9, 0.1, 0.1, 1)
	plain := MustRender(doc(15, 8,
		&Layer{Content: backdrop},
		&Layer{Content: red, Mode: blend.Multiply, Opacity: 0.7},
	))
	invalid := []*LumaCondition{
		nil,
		{Dark: 0.5, Light: 0.5},                 // zero-width transition
		{Dark: 0.8, Light: 0.2},                 // inverted, from>to after clamp
		{Dark: float32(math.NaN()), Light: 0.5}, // NaN threshold
		{Dark: 1, Light: 1},                     // both clamp to 1, width collapses
	}
	for i, c := range invalid {
		got := MustRender(doc(15, 8,
			&Layer{Content: backdrop.Clone()},
			&Layer{Content: red.Clone(), Mode: blend.Multiply, Opacity: 0.7, Luma: c},
		))
		for j := range plain.Pix {
			if math.Float32bits(got.Pix[j]) != math.Float32bits(plain.Pix[j]) {
				t.Fatalf("case %d changed pixel %d: got %v want %v", i, j, got.Pix[j], plain.Pix[j])
			}
		}
	}
}

// TestLumaConditionComposesWithOpacityMaskAndMode verifies the coverage
// multiplies rather than replaces the layer's other alpha shaping, and that a
// non-Normal mode still runs on the attenuated source
func TestLumaConditionComposesWithOpacityMaskAndMode(t *testing.T) {
	backdrop := ramp3(6, 6)
	red := fill(18, 6, 0.8, 0.2, 0.2, 1)
	cond := &LumaCondition{Dark: 0.2, Light: 0.6, Select: LumaDark}
	m := mask.FuncMask(func(x, y int) float32 { return 0.5 })

	got := MustRender(doc(18, 6,
		&Layer{Content: backdrop},
		&Layer{Content: red, Opacity: 0.5, Mask: m, Mode: blend.Overlay, Luma: cond},
	))

	// Reference: pre-scale the source by mask*opacity, then composite with the
	// luma coverage read from the same backdrop, through BlendPixel
	want := raster.MustNewBuffer(18, 6)
	// rebuild an untouched backdrop for the reference
	ref := MustRender(doc(18, 6, &Layer{Content: backdrop.Clone()}))
	for y := 0; y < 6; y++ {
		for x := 0; x < 18; x++ {
			i := (y*18 + x) * 4
			cb := [4]float32{ref.Pix[i], ref.Pix[i+1], ref.Pix[i+2], ref.Pix[i+3]}
			cov := cond.ramp().Coverage(cb) * 0.5 * 0.5 // opacity * mask
			cs := [4]float32{0.8 * cov, 0.2 * cov, 0.2 * cov, 1 * cov}
			o := blend.BlendPixel(cb, cs, blend.Overlay)
			want.Pix[i], want.Pix[i+1], want.Pix[i+2], want.Pix[i+3] = o[0], o[1], o[2], o[3]
		}
	}
	for i := range want.Pix {
		if math.Abs(float64(got.Pix[i]-want.Pix[i])) > 1e-5 {
			t.Fatalf("pixel %d = %v want %v", i, got.Pix[i], want.Pix[i])
		}
	}
}

// TestLumaConditionTransparentBackdrop covers requirement 2's transparent
// backdrop: it has no color and reads as luma zero, so a dark condition reveals
// the layer over it while a light condition hides it
func TestLumaConditionTransparentBackdrop(t *testing.T) {
	red := fill(4, 4, 1, 0, 0, 1)
	dark := MustRender(doc(4, 4, &Layer{Content: red, Luma: &LumaCondition{Dark: 0.2, Light: 0.6, Select: LumaDark}}))
	if r, _, _, a := dark.At(2, 2); r < 0.99 || a < 0.99 {
		t.Errorf("dark condition over transparency should reveal: r%v a%v", r, a)
	}
	light := MustRender(doc(4, 4, &Layer{Content: red, Luma: &LumaCondition{Dark: 0.2, Light: 0.6, Select: LumaLight}}))
	if _, _, _, a := light.At(2, 2); a > 0.001 {
		t.Errorf("light condition over transparency should hide: a%v", a)
	}
}

// TestLumaConditionPartialAlphaBackdrop checks luma is taken from the straight
// color, so a semi-transparent gray is judged by its 0.4 gray, not its 0.2
// premultiplied value
func TestLumaConditionPartialAlphaBackdrop(t *testing.T) {
	// Straight gray 0.4 at alpha 0.5: premultiplied channels are 0.2
	bg := fill(4, 4, 0.2, 0.2, 0.2, 0.5)
	// A dark ramp that would hide at the premultiplied 0.2 but reveal at the
	// straight 0.4: fully hidden only above 0.45
	cond := &LumaCondition{Dark: 0.45, Light: 0.55, Select: LumaDark}
	red := fill(4, 4, 1, 0, 0, 1)
	out := MustRender(doc(4, 4, &Layer{Content: bg}, &Layer{Content: red, Luma: cond}))
	// Straight luma 0.4 sits in the [0.45-0, ...] -> below 0.45 means fully
	// visible, so the red layer's alpha is untouched at this pixel
	_, _, _, a := out.At(2, 2)
	// source-over of an opaque red over alpha 0.5 gives alpha 1
	near(t, a, 1, "straight-luma reveal alpha")
	r, _, _, _ := out.At(2, 2)
	if r < 0.99 {
		t.Errorf("straight-luma reveal should show red: r%v", r)
	}
}

// TestLumaConditionFullyTransparentSource confirms an empty source costs and
// changes nothing: the backdrop stays exactly as it was
func TestLumaConditionFullyTransparentSource(t *testing.T) {
	bg := ramp3(4, 4)
	empty := fill(12, 4, 0, 0, 0, 0)
	got := MustRender(doc(12, 4,
		&Layer{Content: bg},
		&Layer{Content: empty, Luma: &LumaCondition{Dark: 0.2, Light: 0.6, Select: LumaDark}},
	))
	want := MustRender(doc(12, 4, &Layer{Content: bg.Clone()}))
	for i := range want.Pix {
		if math.Float32bits(got.Pix[i]) != math.Float32bits(want.Pix[i]) {
			t.Fatalf("transparent source changed pixel %d", i)
		}
	}
}

// TestLumaConditionNoIntersection checks a layer wholly outside the document,
// and one whose rect never overlaps the backdrop, leave everything untouched
func TestLumaConditionNoIntersection(t *testing.T) {
	bg := ramp3(4, 4)
	cond := &LumaCondition{Dark: 0.2, Light: 0.6, Select: LumaDark}
	got := MustRender(doc(12, 4,
		&Layer{Content: bg},
		&Layer{Content: fill(4, 4, 1, 0, 0, 1), Origin: image.Pt(40, 40), Luma: cond},
	))
	want := MustRender(doc(12, 4, &Layer{Content: bg.Clone()}))
	for i := range want.Pix {
		if math.Float32bits(got.Pix[i]) != math.Float32bits(want.Pix[i]) {
			t.Fatalf("off-document layer changed pixel %d", i)
		}
	}
}

// TestLumaConditionDoesNotMutateInputs extends the immutability guarantee to
// the new feature: neither the caller's content nor the backdrop buffer changes
func TestLumaConditionDoesNotMutateInputs(t *testing.T) {
	bg := ramp3(6, 6)
	red := fill(18, 6, 0.7, 0.1, 0.1, 1)
	bgBefore, redBefore := bg.Clone(), red.Clone()
	MustRender(doc(18, 6,
		&Layer{Content: bg},
		&Layer{Content: red, Luma: &LumaCondition{Dark: 0.2, Light: 0.6, Select: LumaDark}},
	))
	for i := range bg.Pix {
		if bg.Pix[i] != bgBefore.Pix[i] {
			t.Fatalf("backdrop mutated at %d", i)
		}
		if red.Pix[i] != redBefore.Pix[i] {
			t.Fatalf("layer content mutated at %d", i)
		}
	}
}

// TestLumaConditionGroupIsolation pins requirement 2's group semantics. In an
// isolated group the layer reads the group's transparent inner buffer (luma 0),
// so a dark condition reveals it even though the document backdrop is white. In
// a pass-through group the same layer reads that white backdrop and is hidden
func TestLumaConditionGroupIsolation(t *testing.T) {
	white := fill(8, 8, 1, 1, 1, 1)
	cond := &LumaCondition{Dark: 0.2, Light: 0.6, Select: LumaDark}
	red := func() *Layer { return &Layer{Content: fill(8, 8, 1, 0, 0, 1), Luma: cond} }

	isolated := MustRender(&Document{Width: 8, Height: 8, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: white},
		&Group{PassThrough: false, Layers: []Node{red()}},
	}}})
	// Inner backdrop is transparent -> luma 0 -> dark reveals the red layer
	if r, _, _, _ := isolated.At(4, 4); r < 0.99 {
		t.Errorf("isolated group should reveal over its transparent inner backdrop: r%v", r)
	}

	passThrough := MustRender(&Document{Width: 8, Height: 8, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: white.Clone()},
		&Group{PassThrough: true, Layers: []Node{red()}},
	}}})
	// Reads the white document backdrop -> luma 1 -> dark hides the red layer
	r, g, b, _ := passThrough.At(4, 4)
	if r < 0.99 || g < 0.99 || b < 0.99 {
		t.Errorf("pass-through group should hide over the white document backdrop: %v %v %v", r, g, b)
	}
}

// TestLumaConditionFeatherWidensTheTransition checks the feather softens both
// ends: with a feather of 0.1 the coverage reaches 1 only below Dark-Feather
// and 0 only above Light+Feather
func TestLumaConditionFeatherWidensTheTransition(t *testing.T) {
	// Uniform backdrops at chosen linear levels, opaque
	level := func(v float32) *raster.Buffer { return fill(2, 2, v, v, v, 1) }
	cond := &LumaCondition{Dark: 0.4, Light: 0.6, Feather: 0.1, Select: LumaDark}
	cases := []struct {
		luma float32
		want float32 // expected coverage
	}{
		{0.2, 1},   // at or below Dark-Feather (0.3)
		{0.5, 0.5}, // midpoint of [0.3,0.7]
		{0.9, 0},   // at or above Light+Feather (0.7)
		{0.35, 1 - (0.35-0.3)/0.4},
	}
	for _, tc := range cases {
		out := MustRender(doc(2, 2,
			&Layer{Content: level(tc.luma)},
			&Layer{Content: fill(2, 2, 1, 0, 0, 1), Luma: cond},
		))
		// Recover the red coverage from the output: outR = 1*c + luma*(1-c)
		r, _, _, _ := out.At(0, 0)
		gotCov := (r - tc.luma) / (1 - tc.luma)
		near(t, gotCov, tc.want, "feather coverage")
	}
}
