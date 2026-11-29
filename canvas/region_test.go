package canvas

import (
	"fmt"
	"image"
	"image/color"
	"runtime"
	"testing"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/effects"
	"github.com/odevine/impasto/gradient"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/path"
	"github.com/odevine/impasto/raster"
)

// crop returns the pixels of full that rect covers, as a buffer of the region's
// size, or nil when the intersection is empty. It is the reference RenderRegion
// is measured against
func crop(full *raster.Buffer, rect image.Rectangle) *raster.Buffer {
	doc := image.Rect(0, 0, full.Width, full.Height)
	r := rect.Intersect(doc)
	if r.Empty() {
		return nil
	}
	out := raster.MustNewBuffer(r.Dx(), r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		si := (y*full.Width + r.Min.X) * 4
		di := ((y - r.Min.Y) * out.Width) * 4
		copy(out.Pix[di:di+r.Dx()*4], full.Pix[si:si+r.Dx()*4])
	}
	return out
}

// requireRegionMatches renders doc whole, renders rect as a region, and requires
// them to agree exactly where they overlap. Region rendering keeps every buffer
// an effect or group reads at the size a whole-document render gives it and only
// clips the final composite, so the two are bit-identical, not merely close
func requireRegionMatches(t *testing.T, doc *Document, rect image.Rectangle) {
	t.Helper()
	full := MustRender(doc)
	want := crop(full, rect)
	got, err := RenderRegion(doc, rect)
	if err != nil {
		t.Fatalf("RenderRegion(%v): %v", rect, err)
	}
	if want == nil {
		t.Fatalf("region %v is empty inside the document but RenderRegion succeeded", rect)
	}
	requireSame(t, 0, want, got)
}

// regionScene is a fixed document that exercises every path the region renderer
// has to keep identical to a whole-document render: layers of several sizes at
// document-sized and offset origins, content past each edge, a raster mask and a
// vector mask, a drop shadow, an inner shadow, a bounded stroke, an unbounded
// gradient overlay, a clipped run, a pass-through group and a nested isolated
// group with its own shadow and a group mask
func regionScene() *Document {
	const w, h = 96, 80

	grad := gradient.New(gradient.Linear, gradient.Pad, path.Point{}, path.Point{X: w, Y: h},
		[]gradient.Stop{{Pos: 0, Color: color.Black, Opacity: 1}, {Pos: 1, Color: color.White, Opacity: 1}})
	vec := path.New().Ellipse(58, 40, 20, 14)
	rasterMask := mask.FuncMask(func(x, y int) float32 {
		return float32((x*3+y*5)%23) / 22 * 0.9
	})
	groupMask := mask.FuncMask(func(x, y int) float32 {
		return float32((x*7+y*11)%19) / 18
	})

	bg := &Layer{Content: fill(w, h, 0.08, 0.12, 0.2, 1)}
	offset := &Layer{Content: blob(30, 22, 0.05), Origin: image.Pt(18, 12), Opacity: 0.9, Mode: blend.Overlay}
	shadowed := &Layer{
		Content: blob(26, 18, 0.1),
		Origin:  image.Pt(52, 46),
		Opacity: 0.95,
		Effects: []effects.Effect{&effects.DropShadow{Color: color.Black, Opacity: 0.7, Angle: 2.4, Distance: 5, BlurRadius: 4}},
	}
	// A layer whose content hangs off every side of the document
	oversized := &Layer{Content: blob(w+40, h+30, 0.2), Origin: image.Pt(-18, -14), Opacity: 0.5, Mode: blend.Screen}
	// Raster mask, then a vector-masked layer with a bounded stroke and an
	// unbounded gradient overlay, so its effects fall back to a document buffer
	masked := &Layer{Content: blob(40, 32, 0.0), Origin: image.Pt(10, 30), Mask: rasterMask, Opacity: 0.8}
	vectored := &Layer{
		Content: fill(w, h, 0.7, 0.35, 0.1, 1),
		Mask:    mask.NewVectorMask(vec, w, h, path.NonZero),
		Opacity: 0.85,
		Effects: []effects.Effect{
			&effects.Stroke{Width: 3, Color: color.White, Alignment: effects.StrokeCenter, Opacity: 0.9},
			&effects.GradientOverlay{Gradient: grad, Opacity: 0.4},
		},
	}
	// A clip run: base with a mask, a clipped layer with an inner shadow and a
	// second clipped layer on top, then a fully-outside layer to test skipping
	clipBase := &Layer{Content: blob(34, 26, 0.15), Origin: image.Pt(40, 8), Mask: rasterMask, Opacity: 0.95}
	clipA := &Layer{Content: blob(30, 30, 0.3), Origin: image.Pt(36, 12), ClipToBelow: true, Mode: blend.Multiply, Opacity: 0.8,
		Effects: []effects.Effect{&effects.InnerShadow{Color: color.Black, Opacity: 0.5, Angle: 1, Distance: 2, BlurRadius: 2}}}
	clipB := &Layer{Content: blob(20, 20, 0.4), Origin: image.Pt(48, 18), ClipToBelow: true, Mode: blend.Overlay, Opacity: 0.7}
	outside := &Layer{Content: blob(16, 16, 0.6), Origin: image.Pt(w+30, h+30), Opacity: 1}

	// A nested isolated group with a shadow on one child and a mask on the group
	nested := &Group{
		PassThrough: false,
		Opacity:     0.7,
		Mask:        groupMask,
		Layers: []Node{
			&Layer{Content: blob(24, 20, 0.25), Origin: image.Pt(8, 52), Opacity: 0.9},
			&Layer{
				Content: blob(18, 16, 0.35),
				Origin:  image.Pt(22, 58),
				Opacity: 0.8,
				Mode:    blend.Screen,
				Effects: []effects.Effect{&effects.DropShadow{Color: color.Black, Opacity: 0.6, Angle: 1.1, Distance: 4, BlurRadius: 3}},
			},
		},
	}
	// A nested pass-through group whose child sits at the far edge
	pass := &Group{PassThrough: true, Layers: []Node{
		&Layer{Content: blob(22, 18, 0.45), Origin: image.Pt(w-6, 4), Opacity: 0.85},
	}}

	return &Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers:      []Node{bg, offset, shadowed, oversized, masked, vectored, clipBase, clipA, clipB, outside, nested, pass},
	}}
}

// regionRects is a spread of valid requests: the whole document, each
// quadrant, an interior window, single-pixel and one-row strips, and rectangles
// that run past each edge and each corner while still covering some pixels
func regionRects(w, h int) []image.Rectangle {
	return []image.Rectangle{
		image.Rect(0, 0, w, h),
		image.Rect(0, 0, w/2, h/2),
		image.Rect(w/2, 0, w, h/2),
		image.Rect(0, h/2, w/2, h),
		image.Rect(w/2, h/2, w, h),
		image.Rect(20, 16, 60, 52),
		image.Rect(37, 29, 38, 30),
		image.Rect(5, 40, 90, 41),
		image.Rect(40, 5, 41, 70),
		image.Rect(-20, -15, 30, 25),
		image.Rect(w-20, h-25, w+40, h+40),
		image.Rect(-30, -30, 1, 1),
		image.Rect(w-1, h-1, w+50, h+50),
	}
}

// countingSpy records how many times an effect rendered and the buffer size it
// saw, so a test can tell whether a layer was skipped and what it was given
type countingSpy struct {
	calls int
	w, h  int
}

func (s *countingSpy) Render(layer *raster.Buffer) []effects.Rendered {
	s.calls++
	s.w, s.h = layer.Width, layer.Height
	return nil
}

func TestRegionMatchesFullCrop(t *testing.T) {
	doc := regionScene()
	for _, r := range regionRects(doc.Width, doc.Height) {
		t.Run(fmt.Sprintf("%v", r), func(t *testing.T) {
			requireRegionMatches(t, doc, r)
		})
	}
}

// TestRegionMatchesExactNoShadows runs a second scene with no blur-noise effect,
// so the exactness does not depend on the scene above happening to keep its
// effects whole
func TestRegionMatchesExactNoShadows(t *testing.T) {
	const w, h = 70, 56
	grad := gradient.New(gradient.Radial, gradient.Pad, path.Point{X: 30, Y: 25}, path.Point{X: 65, Y: 25},
		[]gradient.Stop{{Pos: 0, Color: color.White, Opacity: 1}, {Pos: 1, Color: color.Black, Opacity: 0.2}})
	doc := &Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Layer{Content: fill(w, h, 0.1, 0.2, 0.3, 1)},
			&Layer{Content: blob(28, 22, 0.1), Origin: image.Pt(12, 10), Mask: mask.FuncMask(func(x, y int) float32 {
				return float32((x+y)%9) / 8
			}), Opacity: 0.9},
			&Layer{Content: blob(24, 20, 0.2), Origin: image.Pt(40, 28), Mode: blend.Hue, Opacity: 0.8},
			&Layer{Content: fill(w, h, 0.4, 0.6, 0.1, 1), Mask: mask.NewVectorMask(path.New().Ellipse(35, 28, 20, 16), w, h, path.EvenOdd),
				Effects: []effects.Effect{&effects.ColorOverlay{Color: color.RGBA{G: 255, A: 255}, Opacity: 0.4}}},
			&Group{PassThrough: false, Opacity: 0.6, Layers: []Node{
				&Layer{Content: blob(30, 24, 0.3), Origin: image.Pt(8, 20), Opacity: 0.7, Mode: blend.HardLight},
				&Layer{Content: blob(26, 20, 0.4), Origin: image.Pt(30, 24), Opacity: 0.8},
			}},
			&Layer{Content: fill(w, h, 0, 0, 0, 0), Effects: []effects.Effect{&effects.GradientOverlay{Gradient: grad, Opacity: 0.5}}},
		},
	}}
	for _, r := range regionRects(w, h) {
		t.Run(fmt.Sprintf("%v", r), func(t *testing.T) {
			requireRegionMatches(t, doc, r)
		})
	}
}

// TestRegionClipChainKeepsBase pins the clip-to-below chain across the region
// boundary: a clipped layer sees its base's alpha even when the base is only
// partly inside the region, and a base wholly outside leaves its clipped layers
// empty inside the region
func TestRegionClipChainKeepsBase(t *testing.T) {
	const w, h = 80, 64
	build := func(baseX int) *Document {
		base := &Layer{Content: blob(40, 30, 0), Origin: image.Pt(baseX, 14), Opacity: 0.9}
		a := &Layer{Content: blob(36, 28, 0.2), Origin: image.Pt(24, 18), ClipToBelow: true, Mode: blend.Multiply, Opacity: 0.8}
		b := &Layer{Content: blob(50, 40, 0.3), Origin: image.Pt(18, 10), ClipToBelow: true, Mode: blend.Overlay, Opacity: 0.7}
		return &Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{
			&Layer{Content: fill(w, h, 0.2, 0.3, 0.4, 1)}, base, a, b,
		}}}
	}
	for _, bx := range []int{-20, 4, 30, 60, w + 20} {
		t.Run(fmt.Sprintf("base@%d", bx), func(t *testing.T) {
			doc := build(bx)
			for _, r := range []image.Rectangle{image.Rect(20, 10, 60, 50), image.Rect(0, 0, 30, 64), image.Rect(50, 0, 80, 64)} {
				requireRegionMatches(t, doc, r)
			}
		})
	}
}

// boundedCountingSpy is a bounded effect that records its calls and the size it
// saw, so a test can tell whether a layer was skipped
type boundedCountingSpy struct {
	countingSpy
}

func (s *boundedCountingSpy) Bleed() int { return 2 }

// TestRegionSkipsOffscreenLayer checks that a layer whose content and effect
// reach cannot touch the region is skipped: its effect never runs, while the
// result still matches a whole-document render
func TestRegionSkipsOffscreenLayer(t *testing.T) {
	const w, h = 120, 90
	spy := &boundedCountingSpy{}
	far := &Layer{
		Content: blob(20, 16, 0.5),
		Origin:  image.Pt(90, 60),
		Effects: []effects.Effect{spy},
	}
	doc := &Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: fill(w, h, 0.1, 0.2, 0.3, 1)}, far,
	}}}
	// A region in the opposite corner cannot be reached by far
	full := MustRender(doc)
	spy.calls = 0 // the reference render above ran it; the region must not
	got := MustRenderRegion(doc, image.Rect(0, 0, 30, 24))
	requireSame(t, 0, crop(full, image.Rect(0, 0, 30, 24)), got)
	if spy.calls != 0 {
		t.Fatalf("effect ran %d times for a layer outside the region", spy.calls)
	}
	// A region that does reach it runs the effect, on the same buffer a full
	// render gives it: the content plus its bleed
	spy.calls = 0
	MustRenderRegion(doc, image.Rect(80, 50, 120, 90))
	if spy.calls != 1 || spy.w != 24 || spy.h != 20 {
		t.Fatalf("effect saw %dx%d on %d calls, want 24x20 (content plus bleed) once", spy.w, spy.h, spy.calls)
	}
}

// TestRegionKeepsUnboundedEffect pins that an effect without Bleed is not
// skipped when its layer is outside the region, because such an effect may write
// anywhere or depend on the content's document position. The region must still
// equal the crop
func TestRegionKeepsUnboundedEffect(t *testing.T) {
	const w, h = 100, 80
	spy := &countingSpy{}
	far := &Layer{
		Content: blob(20, 16, 0.5),
		Origin:  image.Pt(70, 50),
		Effects: []effects.Effect{spy},
	}
	doc := &Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: fill(w, h, 0.1, 0.2, 0.3, 1)}, far,
	}}}
	full := MustRender(doc)
	spy.calls = 0
	got := MustRenderRegion(doc, image.Rect(0, 0, 20, 16))
	requireSame(t, 0, crop(full, image.Rect(0, 0, 20, 16)), got)
	// It runs on a document-sized buffer, as the fallback always has
	if spy.calls != 1 || spy.w != w || spy.h != h {
		t.Fatalf("unbounded effect saw %dx%d on %d calls, want the %dx%d document once", spy.w, spy.h, spy.calls, w, h)
	}
}

// TestRegionClipBaseOffFrameFeedsClippedEffect pins the subtlest seam: a clip
// base may lie wholly outside the region while the layer clipped to it, grown by
// its own effect bleed, reaches back into the region. The base's alpha has to be
// there for the clipped layer to take its coverage from, so the base cannot be
// skipped just because it draws nothing in the region
func TestRegionClipBaseOffFrameFeedsClippedEffect(t *testing.T) {
	const w, h = 160, 120
	// The base sits entirely left of x=20, the region. Its shape has a soft,
	// spatially varying alpha so a missing base changes the clipped result
	base := &Layer{Content: blob(30, 40, 0), Origin: image.Pt(-8, 30), Opacity: 1}
	// The clipped layer overlaps the base near x=20 and carries an inner shadow
	// whose bleed pulls the base's alpha into the region
	clipped := &Layer{
		Content:     blob(60, 50, 0.2),
		Origin:      image.Pt(-4, 26),
		ClipToBelow: true,
		Mode:        blend.Multiply,
		Opacity:     0.9,
		Effects:     []effects.Effect{&effects.DropShadow{Color: color.Black, Opacity: 0.5, Angle: 0, Distance: 3, BlurRadius: 3}},
	}
	doc := &Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: fill(w, h, 0.15, 0.25, 0.35, 1)}, base, clipped,
	}}}
	for _, r := range []image.Rectangle{
		image.Rect(20, 0, 120, 120),
		image.Rect(31, 20, 60, 90),
		image.Rect(18, 28, 45, 75),
	} {
		t.Run(fmt.Sprintf("%v", r), func(t *testing.T) {
			requireRegionMatches(t, doc, r)
		})
	}
}

// TestRegionDocumentSizedLayersExact covers the expensive path: content the size
// of the whole document, masked, clipped and carrying effects that fall back to
// the document buffer, all combined. It must still match a whole-document crop
// pixel for pixel, so the memory saving never comes at the cost of correctness
func TestRegionDocumentSizedLayersExact(t *testing.T) {
	const w, h = 72, 60
	grad := gradient.New(gradient.Linear, gradient.Reflect, path.Point{}, path.Point{X: w, Y: h},
		[]gradient.Stop{{Pos: 0, Color: color.RGBA{R: 200, A: 255}, Opacity: 1}, {Pos: 0.6, Color: color.RGBA{B: 255, A: 255}, Opacity: 0.5}})
	doc := &Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: fill(w, h, 0.1, 0.15, 0.25, 1)},
		// Document-sized, masked, with a shadow that reaches past its own edges
		&Layer{Content: fill(w, h, 0.6, 0.4, 0.2, 1), Mask: mask.FuncMask(func(x, y int) float32 {
			return float32((x*5+y*3)%11) / 10
		}), Opacity: 0.85, Effects: []effects.Effect{
			&effects.DropShadow{Color: color.Black, Opacity: 0.6, Angle: 0.9, Distance: 4, BlurRadius: 3},
		}},
		// Document-sized and unbounded (gradient overlay falls back to the doc)
		&Layer{Content: fill(w, h, 0.9, 0.9, 0.2, 1), Mask: mask.NewVectorMask(path.New().Ellipse(36, 30, 22, 18), w, h, path.NonZero),
			Opacity: 0.7, Effects: []effects.Effect{&effects.GradientOverlay{Gradient: grad, Opacity: 0.6}}},
		// Document-sized clipped run over the first
		&Layer{Content: fill(w, h, 0.3, 0.7, 0.5, 1), ClipToBelow: true, Mode: blend.Overlay, Opacity: 0.6},
	}}}
	for _, r := range regionRects(w, h) {
		t.Run(fmt.Sprintf("%v", r), func(t *testing.T) {
			requireRegionMatches(t, doc, r)
		})
	}
}

// TestRegionEmptyAndOutside covers the error paths: a rectangle with no pixels
// in the document, and an invalid document dimension
func TestRegionEmptyAndOutside(t *testing.T) {
	doc := &Document{Width: 40, Height: 30, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: fill(40, 30, 1, 1, 1, 1)},
	}}}
	for _, r := range []image.Rectangle{
		image.Rect(40, 0, 60, 30),
		image.Rect(0, 30, 40, 50),
		image.Rect(-50, -20, -10, -1),
		image.Rect(50, 50, 50, 50),
	} {
		if _, err := RenderRegion(doc, r); err == nil {
			t.Errorf("RenderRegion(%v) returned no error for a region outside the document", r)
		}
	}
	// A region that only touches the document by an edge still matches the crop
	requireRegionMatches(t, doc, image.Rect(-10, -10, 12, 9))
	requireRegionMatches(t, doc, image.Rect(35, 25, 80, 80))

	if _, err := RenderRegion(&Document{Width: 0, Height: 10}, image.Rect(0, 0, 1, 1)); err == nil {
		t.Error("RenderRegion accepted an invalid document size")
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("MustRenderRegion did not panic on an empty region")
			}
		}()
		MustRenderRegion(doc, image.Rect(100, 100, 110, 110))
	}()
}

// TestRegionMatchesFullOnGolden runs the committed golden scene through a set of
// regions and 8-bit compared pixels, tying the region path to the same fixed
// image the whole-document path is tested against
func TestRegionMatchesFullOnGolden(t *testing.T) {
	doc := goldenScene()
	for _, r := range regionRects(doc.Width, doc.Height) {
		t.Run(fmt.Sprintf("%v", r), func(t *testing.T) {
			got := crop(MustRender(doc), r).ToImage(8).(*image.NRGBA)
			region := MustRenderRegion(doc, r).ToImage(8).(*image.NRGBA)
			if got.Bounds() != region.Bounds() {
				t.Fatalf("region image %v, crop %v", region.Bounds(), got.Bounds())
			}
			for i := range got.Pix {
				if d := int(region.Pix[i]) - int(got.Pix[i]); d < -1 || d > 1 {
					px := i / 4
					t.Fatalf("byte %d at (%d,%d) channel %d: region %d, full %d",
						i, px%got.Rect.Dx(), px/got.Rect.Dx(), i%4, region.Pix[i], got.Pix[i])
				}
			}
		})
	}
}

// TestRegionWorkMemoryScalesWithViewport checks the point of the entry point:
// rendering a small viewport of a large document must allocate in proportion to
// the viewport, not the document. It measures the bytes allocated while a render
// runs, which is the working memory at issue, since layer content is supplied by
// the caller and only counted when a render copies it
func TestRegionWorkMemoryScalesWithViewport(t *testing.T) {
	// A large document with document-sized layers, the case a preview exists for.
	// A whole-document output buffer alone would be w*h*16 bytes
	const w, h = 2400, 1800
	build := func() *Document {
		layers := []Node{&Layer{Content: fill(w, h, 0.1, 0.2, 0.3, 1)}}
		for i := 0; i < 4; i++ {
			layers = append(layers, &Layer{
				Content: blob(300, 200, 0.05*float32(i)),
				Origin:  image.Pt(200+i*350, 300+i*250),
				Opacity: 0.8,
				Effects: []effects.Effect{&effects.DropShadow{Color: color.Black, Opacity: 0.6, Angle: 0.8, Distance: 6, BlurRadius: 5}},
			})
		}
		return &Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: layers}}
	}
	doc := build()
	fullBytes := int64(w) * int64(h) * 4 * 4 // one document-sized float32 RGBA buffer

	small := image.Rect(600, 500, 728, 596) // a 128x96 viewport
	alloc := allocatedBy(t, doc, small)
	// A copy of the document-sized background layer alone would cost the whole
	// document; the region must stay far below that
	if alloc >= fullBytes/8 {
		t.Fatalf("a %dx%d region allocated %d bytes, a whole-document-sized buffer is %d",
			small.Dx(), small.Dy(), alloc, fullBytes)
	}

	// Growing the viewport tracks its area, not the document
	q1 := allocatedBy(t, doc, image.Rect(400, 400, 528, 496))
	q2 := allocatedBy(t, doc, image.Rect(400, 400, 656, 592))
	if q2 <= q1 {
		t.Fatalf("a larger viewport allocated %d, not more than the smaller one's %d", q2, q1)
	}
	if ratio := float64(q2) / float64(q1); ratio > 8 {
		t.Fatalf("allocation grew %.1fx for a 2x-wider viewport; it is tracking the document", ratio)
	}

	// And the whole-document render really does allocate the whole document, so
	// the comparison above is meaningful
	if whole := allocatedBy(t, doc, image.Rect(0, 0, w, h)); whole <= alloc*4 {
		t.Fatalf("whole-document render allocated %d, a small region %d; the difference is too small to show the saving", whole, alloc)
	}

	// A masked document-sized layer, a clip run on top of it and an isolated
	// group all still stay viewport-sized: masking does not copy the whole layer
	heavy := &Document{Width: w, Height: h, Root: Group{PassThrough: true, Layers: []Node{
		&Layer{Content: fill(w, h, 0.1, 0.2, 0.3, 1)},
		&Layer{Content: fill(w, h, 0.4, 0.3, 0.2, 1), Mask: mask.FuncMask(func(x, y int) float32 {
			return float32((x*13+y*7)%29) / 28
		}), Opacity: 0.7},
		&Layer{Content: fill(w, h, 0.6, 0.5, 0.1, 1), ClipToBelow: true, Mode: blend.Multiply, Opacity: 0.6},
		&Group{PassThrough: false, Opacity: 0.5, Layers: []Node{
			&Layer{Content: fill(w, h, 0.2, 0.7, 0.3, 1)},
			&Layer{Content: fill(w, h, 0.9, 0.1, 0.4, 1), Mode: blend.Screen, Opacity: 0.5},
		}},
	}}}
	if got := allocatedBy(t, heavy, small); got >= fullBytes/8 {
		t.Fatalf("a %dx%d region of a masked and clipped document-sized stack allocated %d, near one %d-byte document buffer",
			small.Dx(), small.Dy(), got, fullBytes)
	}
}

// allocatedBy reports the bytes allocated during one RenderRegion call, after a
// collection so the figure reflects the render rather than leftovers
func allocatedBy(t *testing.T, doc *Document, rect image.Rectangle) int64 {
	t.Helper()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	MustRenderRegion(doc, rect)
	runtime.ReadMemStats(&after)
	return int64(after.TotalAlloc - before.TotalAlloc)
}
