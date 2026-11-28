package canvas

import (
	"errors"
	"image"
	"math"
	"slices"
	"testing"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
	"github.com/odevine/impasto/transform"
)

// fourColors is the hand-checkable 2x2 block
//
//	| red   green |
//	| blue  white |
func fourColors() *raster.Buffer {
	b := raster.MustNewBuffer(2, 2)
	put := func(x, y int, r, g, bl, a float32) {
		i := (y*b.Width + x) * 4
		b.Pix[i], b.Pix[i+1], b.Pix[i+2], b.Pix[i+3] = r, g, bl, a
	}
	put(0, 0, 1, 0, 0, 1)
	put(1, 0, 0, 1, 0, 1)
	put(0, 1, 0, 0, 1, 1)
	put(1, 1, 1, 1, 1, 1)
	return b
}

// rotateLayer is the headline setup: a 2x2 four-color block rotated a quarter
// turn. The hand-checked corner rearrangement lives in the transform package;
// here it is enough to know where each color lands in document coordinates
func rotateLayer() *Layer {
	return &Layer{
		Content:   fourColors(),
		Transform: ptr(transform.Rotate(math.Pi / 2)),
		Sampling:  transform.NearestNeighbor,
	}
}

func ptr[T any](v T) *T { return &v }

// TestLayerTransformRotatePlacesColors checks the rotated block lands in the
// document at the hand-computed positions, rather than only that some pixels
// moved. Rotate(pi/2) takes the 2x2 block whose origin is (ox,oy) to
//
//	| blue  red   |
//	| white green |
//
// with the block's document rect shifted left by its width
func TestLayerTransformRotatePlacesColors(t *testing.T) {
	const ox, oy = 4, 3
	l := rotateLayer()
	l.Origin = image.Pt(ox, oy)
	out := MustRender(doc(12, 10, l))

	want := []struct {
		x, y    int
		r, g, b float32
	}{
		{ox - 2, oy, 0, 0, 1},     // blue, top-left
		{ox - 1, oy, 1, 0, 0},     // red, top-right
		{ox - 2, oy + 1, 1, 1, 1}, // white, bottom-left
		{ox - 1, oy + 1, 0, 1, 0}, // green, bottom-right
	}
	for _, w := range want {
		r, g, b, a := out.At(w.x, w.y)
		if r != w.r || g != w.g || b != w.b || a != 1 {
			t.Errorf("(%d,%d) = (%v,%v,%v,%v), want (%v,%v,%v,1)", w.x, w.y, r, g, b, a, w.r, w.g, w.b)
		}
	}
	// A cell just outside the rotated block is untouched document
	if _, _, _, a := out.At(ox, oy); a != 0 {
		t.Errorf("cell outside the rotated block has alpha %v, want 0", a)
	}
}

// TestLayerTransformNilIsUnchanged pins the default: a nil Transform skips
// resampling entirely and the document matches the untransformed render
// bit-for-bit
func TestLayerTransformNilIsUnchanged(t *testing.T) {
	content := fill(6, 5, 0.7, 0.2, 0.4, 0.8)
	plain := MustRender(doc(8, 7, &Layer{Content: content, Origin: image.Pt(1, 1)}))
	withField := MustRender(doc(8, 7, &Layer{Content: content, Origin: image.Pt(1, 1), Sampling: transform.Bilinear}))
	for i := range plain.Pix {
		if plain.Pix[i] != withField.Pix[i] {
			t.Fatalf("Sampling set without Transform changed channel %d", i)
		}
	}
}

// TestLayerTransformImmutable pins that warping never writes to the caller's
// Content, whether or not a mask or effect would otherwise need a clone
func TestLayerTransformImmutable(t *testing.T) {
	content := fill(4, 4, 0.6, 0.3, 0.1, 0.9)
	before := slices.Clone(content.Pix)
	l := &Layer{
		Content:   content,
		Transform: ptr(transform.Rotate(0.4).Multiply(transform.Scale(1.2, 0.8))),
		Sampling:  transform.Bilinear,
		Mask:      mask.FuncMask(func(x, y int) float32 { return 0.5 }),
	}
	MustRender(doc(12, 12, l))
	if !slices.Equal(before, content.Pix) {
		t.Fatal("Render with a transform wrote to the layer Content")
	}
}

// TestLayerTransformOpacityAndBlend verifies the warped layer still passes
// through Opacity and a non-Normal blend mode. Opacity scales the premultiplied
// source, Multiply darkens the backdrop
func TestLayerTransformOpacityAndBlend(t *testing.T) {
	backdrop := fill(8, 8, 0.8, 0.8, 0.8, 1)
	l := &Layer{
		Content:   fill(2, 2, 0.5, 0.5, 0.5, 1),
		Transform: ptr(transform.Translate(2, 2)),
		Opacity:   0.5,
		Mode:      blend.Multiply,
	}
	out := MustRender(doc(8, 8, &Layer{Content: backdrop}, l))
	// Under Multiply a gray 0.5 layer over gray 0.8 at 0.5 opacity: blend term
	// 0.4, source-over between that and the 0.8 backdrop
	r, _, _, a := out.At(3, 3)
	if a < 0.99 {
		t.Fatalf("alpha = %v, want opaque", a)
	}
	if r >= 0.8 || r <= 0.4 {
		t.Errorf("multiply+opacity result = %v, want strictly between 0.4 and 0.8", r)
	}
	// Untouched backdrop stays 0.8
	if r0, _, _, _ := out.At(0, 0); r0 < 0.79 {
		t.Errorf("backdrop outside the layer changed to %v", r0)
	}
}

// TestLayerTransformMaskDocumentCoords checks the mask is evaluated in document
// coordinates against the warped placement, not the source's local coordinates
func TestLayerTransformMaskDocumentCoords(t *testing.T) {
	// Mask reveals only document x < 5
	revealLeft := mask.FuncMask(func(x, y int) float32 {
		if x < 5 {
			return 1
		}
		return 0
	})
	l := &Layer{
		Content:   fill(2, 2, 0.2, 0.7, 0.9, 1),
		Origin:    image.Pt(4, 4),
		Transform: ptr(transform.Translate(0, 0)),
		Mask:      revealLeft,
	}
	out := MustRender(doc(10, 10, l))
	// Document cell (4,4) is masked in; (5,4) is masked out
	if _, _, _, a := out.At(4, 4); a != 1 {
		t.Errorf("masked-in cell alpha = %v, want 1", a)
	}
	if _, _, _, a := out.At(5, 4); a != 0 {
		t.Errorf("masked-out cell alpha = %v, want 0", a)
	}
}

// TestLayerTransformClipToBelow checks a transformed layer still clips to the
// coverage of the layer beneath it
func TestLayerTransformClipToBelow(t *testing.T) {
	base := &Layer{Content: fill(3, 1, 0.9, 0.1, 0.1, 1), Origin: image.Pt(2, 4)}
	clip := &Layer{
		Content:     fill(6, 3, 0.1, 0.1, 0.9, 1),
		Transform:   ptr(transform.Translate(0, 3)),
		ClipToBelow: true,
	}
	out := MustRender(doc(10, 10, base, clip))
	// Overlap in document space is the base's rect; outside it nothing shows
	if _, _, _, a := out.At(2, 4); a == 0 {
		t.Error("clipped layer missing where the base covers")
	}
	if _, _, _, a := out.At(8, 5); a != 0 {
		t.Errorf("clipped layer visible outside the base: alpha %v", a)
	}
}

// TestLayerTransformOffDocumentIsTransparent checks content rotated or scaled
// outside the document contributes nothing and never reads or writes past it
func TestLayerTransformOffDocumentIsTransparent(t *testing.T) {
	l := &Layer{
		Content:   fill(3, 3, 0.5, 0.5, 0.5, 1),
		Transform: ptr(transform.Translate(40, 40)),
	}
	out := MustRender(doc(8, 8, l))
	for i := range out.Pix {
		if out.Pix[i] != 0 {
			t.Fatalf("fully off-document layer wrote channel %d", i)
		}
	}
}

// TestLayerTransformErrors checks singular and non-finite matrices fail the
// render with the typed errors rather than drawing undefined pixels
func TestLayerTransformErrors(t *testing.T) {
	cases := []struct {
		name string
		t    transform.Affine
		want error
	}{
		{"singular", transform.Affine{A: 1, B: 2, D: 2, E: 4}, transform.ErrSingular},
		{"nan", transform.Affine{A: 1, E: 1, C: float32(math.NaN())}, transform.ErrNonFinite},
		{"inf", transform.Affine{A: 1, E: 1, F: float32(math.Inf(1))}, transform.ErrNonFinite},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := doc(8, 8, &Layer{Content: fill(2, 2, 1, 1, 1, 1), Transform: &c.t})
			if _, err := Render(doc); !errors.Is(err, c.want) {
				t.Errorf("Render error = %v, want %v", err, c.want)
			}
		})
	}
}

// TestLayerTransformBadSampling checks an out-of-range Sampling is reported
func TestLayerTransformBadSampling(t *testing.T) {
	l := &Layer{
		Content:   fill(2, 2, 1, 1, 1, 1),
		Transform: ptr(transform.Identity()),
		Sampling:  transform.Sampling(42),
	}
	if _, err := Render(doc(8, 8, l)); !errors.Is(err, transform.ErrSampling) {
		t.Errorf("Render error = %v, want ErrSampling", err)
	}
}

// TestLayerTransformImageContent checks an image-backed layer warps through the
// same path as a buffer-backed one, and the image is never written to
func TestLayerTransformImageContent(t *testing.T) {
	img := imagePattern(4, 4)
	before := slices.Clone(img.Pix)
	l := &Layer{
		Image:     img,
		Transform: ptr(transform.Rotate(math.Pi / 2)),
		Sampling:  transform.NearestNeighbor,
	}
	if _, err := Render(doc(12, 12, l)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, img.Pix) {
		t.Fatal("warping an image-backed layer wrote to the image")
	}
}

// TestLayerTransformCombined exercises translate + non-uniform scale + rotate
// + shear in one matrix, confirming composition and bilinear sampling run end
// to end without error and keep the result inside the document
func TestLayerTransformCombined(t *testing.T) {
	m := transform.Translate(3, 2).
		Multiply(transform.Rotate(0.3)).
		Multiply(transform.Scale(1.5, 0.75)).
		Multiply(transform.Shear(0.2, 0.1))
	l := &Layer{
		Content:   fill(4, 4, 0.6, 0.2, 0.8, 0.9),
		Transform: &m,
		Sampling:  transform.Bilinear,
	}
	out := MustRender(doc(16, 16, l))
	lit := 0
	for i := 0; i < out.Width*out.Height; i++ {
		if out.Pix[i*4+3] != 0 {
			lit++
		}
	}
	if lit == 0 {
		t.Error("combined transform produced no visible pixels")
	}
}
