package canvas

import (
	"image"
	"math"
	"testing"

	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
)

// approx compares a rendered pixel against expected premultiplied values
func approx(t *testing.T, name string, buf *raster.Buffer, x, y int, want [4]float32) {
	t.Helper()
	got := [4]float32{}
	got[0], got[1], got[2], got[3] = buf.At(x, y)
	for c := range want {
		if math.Abs(float64(got[c]-want[c])) > 1e-5 {
			t.Errorf("%s at (%d,%d) channel %d = %v want %v (pixel %v)", name, x, y, c, got[c], want[c], got)
		}
	}
}

// knockoutDoc stacks an opaque blue backdrop under one knockout group holding a
// red square at a fixed origin, so the shape has an inside and an outside
func knockoutDoc(w, h int, g Group) *Document {
	return &Document{
		Width: w, Height: h,
		Root: Group{PassThrough: true, Opacity: 1, Layers: []Node{
			&Layer{Content: fill(w, h, 0, 0, 1, 1), Opacity: 1},
			&g,
		}},
	}
}

func redGroup(opacity float32, knockout bool) Group {
	return Group{
		Opacity:  opacity,
		Knockout: knockout,
		Layers: []Node{
			&Layer{Content: fill(8, 8, 1, 0, 0, 1), Origin: image.Pt(4, 4), Opacity: 1},
		},
	}
}

// TestKnockoutClearsBackdrop is the headline case: an opaque blue backdrop and a
// coverage-one red group at half group opacity. The knockout must leave no blue
// under the group while the backdrop outside the shape stays blue
func TestKnockoutClearsBackdrop(t *testing.T) {
	const w, h = 16, 16
	d := knockoutDoc(w, h, redGroup(0.5, true))
	out := MustRender(d)

	// Inside the shape: half-strength red over a punched-through hole, so no
	// blue survives and alpha is the group opacity
	approx(t, "inside", out, 8, 8, [4]float32{0.5, 0, 0, 0.5})
	// Outside the shape: the blue backdrop is untouched
	approx(t, "outside", out, 1, 1, [4]float32{0, 0, 1, 1})
	approx(t, "outside", out, 14, 14, [4]float32{0, 0, 1, 1})
}

// TestKnockoutOffKeepsNormalMix pins the old behavior: without Knockout the
// isolated group blends over the backdrop, so half-opacity red mixes with blue
func TestKnockoutOffKeepsNormalMix(t *testing.T) {
	const w, h = 16, 16
	d := knockoutDoc(w, h, redGroup(0.5, false))
	out := MustRender(d)

	// Source-over of red at 0.5 over opaque blue: r 0.5, b 0.5, alpha 1
	approx(t, "normal mix", out, 8, 8, [4]float32{0.5, 0, 0.5, 1})
	approx(t, "outside", out, 1, 1, [4]float32{0, 0, 1, 1})
}

// TestKnockoutPassThroughImpliesIsolated checks that Knockout forces isolation
// even on a pass-through group, giving the same punched result
func TestKnockoutPassThroughImpliesIsolated(t *testing.T) {
	const w, h = 16, 16
	g := redGroup(0.5, true)
	g.PassThrough = true
	d := knockoutDoc(w, h, g)
	out := MustRender(d)

	approx(t, "knockout pass-through inside", out, 8, 8, [4]float32{0.5, 0, 0, 0.5})
	approx(t, "outside", out, 1, 1, [4]float32{0, 0, 1, 1})
}

// TestKnockoutTranslucentShape: coverage below one punches proportionally. The
// backdrop keeps the (1-a) share, then the translucent group result lands on it
func TestKnockoutTranslucentShape(t *testing.T) {
	const w, h = 16, 16
	g := Group{
		Opacity: 1, Knockout: true,
		Layers: []Node{
			&Layer{Content: fill(w, h, 0.4, 0, 0, 0.4), Opacity: 1},
		},
	}
	out := MustRender(knockoutDoc(w, h, g))

	// Blue scaled to 0.6, then red (0.4, a 0.4) source-over:
	// r 0.4, b 0.6*0.6 = 0.36, a 0.4 + 0.6*0.6 = 0.76
	approx(t, "translucent", out, 8, 8, [4]float32{0.4, 0, 0.36, 0.76})
}

// TestKnockoutMask: the group mask shapes both the punch and the composited
// result because it is applied before the shape coverage is read
func TestKnockoutMask(t *testing.T) {
	const w, h = 16, 16
	g := Group{
		Opacity: 1, Knockout: true,
		Mask: mask.FuncMask(func(x, y int) float32 { return 0.5 }),
		Layers: []Node{
			&Layer{Content: fill(w, h, 1, 0, 0, 1), Opacity: 1},
		},
	}
	out := MustRender(knockoutDoc(w, h, g))

	// Inner after mask: (0.5, 0, 0, 0.5). Blue keeps half, then source-over:
	// r 0.5, b 0.5*0.5 = 0.25, a 0.5 + 0.5*0.5 = 0.75
	approx(t, "masked knockout", out, 8, 8, [4]float32{0.5, 0, 0.25, 0.75})
}

// TestKnockoutEmptyGroup: a group with no children has zero shape coverage, so
// it punches nothing and the backdrop is unchanged
func TestKnockoutEmptyGroup(t *testing.T) {
	const w, h = 16, 16
	d := knockoutDoc(w, h, Group{Knockout: true})
	out := MustRender(d)
	approx(t, "empty knockout", out, 8, 8, [4]float32{0, 0, 1, 1})
}

// TestKnockoutFullyOpaque: coverage one and group opacity one replaces the
// backdrop outright inside the shape and leaves it intact outside
func TestKnockoutFullyOpaque(t *testing.T) {
	const w, h = 16, 16
	d := knockoutDoc(w, h, redGroup(1, true))
	out := MustRender(d)
	approx(t, "opaque inside", out, 8, 8, [4]float32{1, 0, 0, 1})
	approx(t, "outside", out, 1, 1, [4]float32{0, 0, 1, 1})
}

// TestKnockoutNested: an inner knockout group punches through its containing
// group's pixels, and the outer knockout punches the whole shape through the
// backdrop, so no blue or intermediate white survives under the inner shape
func TestKnockoutNested(t *testing.T) {
	const w, h = 16, 16
	outer := Group{
		Opacity: 1, Knockout: true,
		Layers: []Node{
			&Layer{Content: fill(w, h, 1, 1, 1, 1), Opacity: 1},
			&Group{
				Opacity: 1, Knockout: true,
				Layers: []Node{
					&Layer{Content: fill(8, 8, 1, 0, 0, 1), Origin: image.Pt(4, 4), Opacity: 1},
				},
			},
		},
	}
	d := knockoutDoc(w, h, outer)
	out := MustRender(d)

	// Inner shape: red, with every layer beneath it, white and blue, knocked out
	approx(t, "nested inside", out, 8, 8, [4]float32{1, 0, 0, 1})
	// The outer group's white covers the rest, itself punched through the blue
	approx(t, "outer shape", out, 1, 1, [4]float32{1, 1, 1, 1})
}

// TestKnockoutLeavesContentUntouched verifies the inputs stay immutable: only
// canvas-owned buffers are cleared and composited
func TestKnockoutLeavesContentUntouched(t *testing.T) {
	const w, h = 16, 16
	blue := fill(w, h, 0, 0, 1, 1)
	red := fill(8, 8, 1, 0, 0, 1)
	blueBefore, redBefore := blue.Clone(), red.Clone()
	d := &Document{
		Width: w, Height: h,
		Root: Group{PassThrough: true, Opacity: 1, Layers: []Node{
			&Layer{Content: blue, Opacity: 1},
			&Group{
				Opacity: 0.5, Knockout: true,
				Layers: []Node{
					&Layer{Content: red, Origin: image.Pt(4, 4), Opacity: 1},
				},
			},
		}},
	}
	MustRender(d)
	for i := range blue.Pix {
		if blue.Pix[i] != blueBefore.Pix[i] {
			t.Fatalf("backdrop content mutated at %d", i)
		}
	}
	for i := range red.Pix {
		if red.Pix[i] != redBefore.Pix[i] {
			t.Fatalf("group content mutated at %d", i)
		}
	}
}
