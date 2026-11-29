// Package canvas is the orchestration layer most callers import. It assembles
// layers and groups into a document and flattens the whole stack to a single
// buffer, or just the part of it a rectangle covers. Layers carry content,
// opacity, a blend mode, an optional mask, and a list of non-destructive
// effects, groups nest layers with pass-through or isolated blending.
// Everything below this package is usable on its own for callers who only need,
// say, the blend math.
//
// A layer's content may be smaller than the document. Origin says where its
// top-left sits, and a zero Origin with document-sized content is the simplest
// case. Content that extends past the document is clipped to it.
//
// A layer can also supply its content at the moment it is composited, with Load.
// Only one loaded buffer is alive at a time, so a document of many large layers
// no longer holds all of them for the whole render. Render returns the first
// error a Load reports.
//
// RenderRegion flattens just a rectangle of the document, for a viewport that
// shows part of a large document. It produces exactly the pixels Render would
// there, while allocating work buffers in proportion to the region
package canvas

import (
	"errors"
	"fmt"
	"image"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/effects"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
)

// Node is a layer or a group. The interface is closed to this package's two
// implementations
type Node interface {
	isNode()
}

// Layer is a single composited element. Content is premultiplied linear and
// sits at Origin in the document, it may be smaller than the document. Masks and
// clip-to-below act in document coordinates. Opacity in (0,1] scales the layer
// and its effects together, a non-positive Opacity is treated as fully opaque.
// Effects are applied in a fixed order regardless of slice order.
//
// Load supplies the content, and where it sits, when Content is nil. Canvas calls
// it just before compositing the layer and drops the buffer once the layer is
// done. The buffer belongs to canvas from then on, so Load must return one that
// nothing else uses, and masks and clipping write to it in place. Origin is not
// used for a layer with a Load. A Load that returns a nil buffer contributes
// nothing, and one that returns an error stops the render. Content, when set,
// is used instead and Load is not called
type Layer struct {
	Content     *raster.Buffer
	Origin      image.Point
	Load        func() (*raster.Buffer, image.Point, error)
	Opacity     float32
	Mode        blend.Mode
	Mask        mask.Mask
	Effects     []effects.Effect
	ClipToBelow bool
}

func (*Layer) isNode() {}

// Group nests nodes. A pass-through group lets its children blend with whatever
// is beneath the group, an isolated group first composites its children on a
// transparent buffer and then blends that as a unit. A group with opacity below
// one, a mask, or a non-Normal mode is treated as isolated so those apply to the
// group as a whole
type Group struct {
	Layers      []Node
	PassThrough bool
	Opacity     float32
	Mode        blend.Mode
	Mask        mask.Mask
}

func (*Group) isNode() {}

// Document is a root group with a fixed output size
type Document struct {
	Root          Group
	Width, Height int
}

// Render flattens the document to a single premultiplied linear buffer. It
// returns an error if the document dimensions are invalid, or the first error
// returned by a layer's Load, wrapped with the layer's position in the stack. A
// failed render returns no buffer
func Render(doc *Document) (*raster.Buffer, error) {
	out, err := raster.NewBuffer(doc.Width, doc.Height)
	if err != nil {
		return nil, err
	}
	docRect := image.Rect(0, 0, doc.Width, doc.Height)
	if err := renderGroup(&doc.Root, out, frame{doc: docRect, rect: docRect}); err != nil {
		return nil, fmt.Errorf("canvas: %w", err)
	}
	return out, nil
}

// MustRender is Render for trusted documents, panicking on an invalid dimension
// or a Load error
func MustRender(doc *Document) *raster.Buffer {
	out, err := Render(doc)
	if err != nil {
		panic(err)
	}
	return out
}

// RenderRegion flattens only the part of the document that rect covers. The
// rectangle is in document coordinates and may extend past any edge of the
// document, it is clipped to it first. The result is exactly the pixels Render
// would produce there: RenderRegion(doc, r) equals Render(doc) cropped to r.
//
// Only what the region needs is allocated. Layer content keeps its own size, and
// effect and group work buffers grow with the content and the effects' reach,
// not with the document, so a small viewport of a large document costs memory in
// proportion to the viewport. A layer whose content and effects cannot reach the
// region allocates nothing and calls no effect.
//
// An invalid document dimension is an error, as it is for Render. A region with
// no pixels inside the document is an error too, rather than an empty buffer,
// because raster cannot represent a zero-sized buffer
func RenderRegion(doc *Document, rect image.Rectangle) (*raster.Buffer, error) {
	if err := raster.ValidateDimensions(doc.Width, doc.Height); err != nil {
		return nil, err
	}
	docRect := image.Rect(0, 0, doc.Width, doc.Height)
	region := rect.Intersect(docRect)
	if region.Empty() {
		return nil, fmt.Errorf("canvas: region %v has no pixels inside the %dx%d document",
			rect, doc.Width, doc.Height)
	}
	out := raster.MustNewBuffer(region.Dx(), region.Dy())
	if err := renderGroup(&doc.Root, out, frame{doc: docRect, rect: region}); err != nil {
		return nil, fmt.Errorf("canvas: %w", err)
	}
	return out, nil
}

// MustRenderRegion is RenderRegion for trusted documents and regions, panicking
// on an invalid dimension, a region that misses the document, or a Load error
func MustRenderRegion(doc *Document, rect image.Rectangle) *raster.Buffer {
	out, err := RenderRegion(doc, rect)
	if err != nil {
		panic(err)
	}
	return out
}

// frame is the document area a render is producing. doc is the document's own
// rectangle, which bounds content and effects exactly as a whole-document render
// does. rect is the part being produced: the two are equal for Render and rect
// is the region for RenderRegion. A backdrop holds rect's pixels one for one, so
// document point p is backdrop pixel p-rect.Min.
//
// Every decision that affects a pixel's value uses doc, never rect. Only the
// final composites are confined to rect. That is what makes a region render
// bit-identical to the corresponding crop of a whole-document render: the crop
// changes how much is written, never how a pixel is computed
type frame struct {
	doc  image.Rectangle
	rect image.Rectangle
}

// min is the document position of the backdrop's top-left pixel
func (f frame) min() image.Point { return f.rect.Min }

// covers reports whether a document rectangle has any pixel in the frame
func (f frame) covers(r image.Rectangle) bool {
	return !r.Intersect(f.rect).Empty()
}

// renderGroup composites a group's children onto backdrop, which holds fr.rect's
// pixels
func renderGroup(g *Group, backdrop *raster.Buffer, fr frame) error {
	isolated := !g.PassThrough || g.Opacity > 0 && g.Opacity < 1 || g.Mask != nil || g.Mode != blend.Normal
	if !isolated {
		return renderChildren(g.Layers, backdrop, fr)
	}
	// The children blend among themselves before the group blends as a unit, so
	// they need a transparent buffer over the frame. Nothing outside the frame can
	// reach into it through the group, so it is no larger than the backdrop
	inner := raster.MustNewBuffer(backdrop.Width, backdrop.Height)
	if err := renderChildren(g.Layers, inner, fr); err != nil {
		return err
	}
	if g.Mask != nil {
		mask.ApplyAt(inner, g.Mask, fr.min())
	}
	blend.Composite(backdrop, inner, g.Mode, opacityOr(g.Opacity))
	return nil
}

// renderChildren composites a sequence of nodes onto backdrop, tracking the clip
// base so clip-to-below layers attach to the layer beneath them. It stops at the
// first error and reports where in the stack it happened
func renderChildren(nodes []Node, backdrop *raster.Buffer, fr frame) error {
	var clipBase *coverage
	for i, n := range nodes {
		switch node := n.(type) {
		case *Layer:
			var err error
			clipBase, err = renderLayer(node, backdrop, fr, clipBase, nextClips(nodes, i))
			if err != nil {
				return fmt.Errorf("layer %d: %w", i, err)
			}
		case *Group:
			if err := renderGroup(node, backdrop, fr); err != nil {
				return fmt.Errorf("group %d: %w", i, err)
			}
			// A nested group does not serve as a clip base
			clipBase = nil
		}
	}
	return nil
}

// nextClips reports whether the node after index i is a clip-to-below layer
func nextClips(nodes []Node, i int) bool {
	if i+1 >= len(nodes) {
		return false
	}
	next, ok := nodes[i+1].(*Layer)
	return ok && next.ClipToBelow
}

// coverage is what a clip-to-below layer multiplies its content by: a base's
// alpha, in the base's own pixels, along with the base's mask (the mask is
// applied before clipping, so it is part of the coverage). It references the
// base's buffer and mask rather than copying the alpha out, so a document-sized
// base adds no document-sized working allocation. A zero coverage multiplies
// everything to nothing
type coverage struct {
	pix    *raster.Buffer
	origin image.Point
	mask   mask.Mask
}

// renderLayer composites one layer with its effects onto backdrop, which holds
// fr.rect's pixels, and returns the coverage a following clip-to-below layer
// should clip against. That coverage is built only when needBase is set
func renderLayer(l *Layer, backdrop *raster.Buffer, fr frame, base *coverage, needBase bool) (*coverage, error) {
	content, origin := l.Content, l.Origin
	// A buffer from Load belongs to canvas, so masks and clipping write to it in
	// place rather than copying it
	own := false
	if content == nil && l.Load != nil {
		var err error
		if content, origin, err = l.Load(); err != nil {
			return nil, fmt.Errorf("load: %w", err)
		}
		if content != nil && !wellFormed(content) {
			return nil, errors.New("load: returned a buffer whose pixels do not match its size")
		}
		own = true
	}
	if content == nil {
		return base, nil
	}
	if rect := bufferRect(content, origin); !rect.In(fr.doc) {
		// Only the part inside the document takes part, as if it were placed there
		rect = rect.Intersect(fr.doc)
		if rect.Empty() {
			return layerBase(nil, nil, origin, base, l.ClipToBelow && base != nil, needBase), nil
		}
		content, origin = window(content, origin, rect), rect.Min
	}

	clipped := l.ClipToBelow && base != nil
	op := opacityOr(l.Opacity)
	sorted := effects.Sort(l.Effects)

	// Where this layer can put a pixel: its content plus what its effects reach.
	// A bounded effect reaches at most Bleed past the content, and the document
	// clips that. One that is not Bounded may write anywhere, so its reach is the
	// whole document. This is computed from doc, not the frame, so it is the same
	// reach a whole-document render would use
	bleed, bounded := effects.MaxBleed(sorted)
	contentRect := bufferRect(content, origin)
	reach := contentRect
	if len(sorted) > 0 {
		if bounded {
			reach = contentRect.Inset(-bleed).Intersect(fr.doc)
		} else {
			reach = fr.doc
		}
	}
	// A layer that cannot reach the frame would write transparent pixels there.
	// Skipping it leaves the same image and saves its mask, effects and buffers.
	// The clip chain still has to be maintained: a skipped base has zero coverage
	// over the frame, which is an empty coverage field
	//
	// A layer whose next sibling clips to it is never skipped, even when it is
	// off the frame. Its alpha outside the frame can feed a clipped layer whose
	// own effect bleed reaches into the frame, so the coverage has to exist
	if !needBase && !fr.covers(reach) {
		return layerBase(nil, nil, origin, base, clipped, needBase), nil
	}

	// The clip base after this layer is its alpha with the layer's mask folded in.
	// Rather than materialize a masked copy just to read its alpha, the coverage
	// carries the content and its mask, and multiplies them at the pixels a
	// clipped layer writes. A buffer from Load is canvas's and is masked in place,
	// so in that case the mask is already in the pixels and is not carried
	baseMask := l.Mask
	var next *coverage
	if l.Mask != nil && own {
		baseMask = nil
	}
	if clipped {
		next = base
	} else if !needBase {
		next = nil
	} else if content == nil {
		next = &coverage{}
	} else {
		next = extractCoverage(content, origin, baseMask)
	}

	// Masking and clipping write to the content. A buffer from Load is canvas's,
	// so it is masked in place. Otherwise the mask is applied only to the pixels a
	// composite or an effect is about to read, and always on a copy: a
	// document-sized layer costs the region it shows through, not a whole-buffer
	// copy. The mask and clip are read in document coordinates either way, so the
	// value is bit-identical to masking the whole buffer
	maskPixels := func(b *raster.Buffer, at image.Point) {
		if l.Mask != nil {
			mask.ApplyAt(b, l.Mask, at)
		}
		if clipped {
			multiplyCoverage(b, at, base)
		}
	}
	if own {
		maskPixels(content, origin)
	}

	if len(sorted) == 0 {
		masked := l.Mask != nil || clipped
		switch {
		case own, !masked:
			blend.CompositeRect(backdrop, content, origin.Sub(fr.min()), l.Mode, op)
		default:
			// Only the part of the content the frame shows is needed to composite.
			// A base kept alive for its clipping sibling can be off the frame, in
			// which case it draws nothing here
			shownRect := contentRect.Intersect(fr.rect)
			if shownRect.Empty() {
				return next, nil
			}
			shown := window(content, origin, shownRect)
			maskPixels(shown, shownRect.Min)
			blend.CompositeRect(backdrop, shown, shownRect.Min.Sub(fr.min()), l.Mode, op)
		}
		return next, nil
	}

	// Effects run on a buffer that covers the content plus whatever they can
	// reach, clipped to the document. A bounded effect gets all the room it can
	// use, so a blur or morphology sees the same zero padding at the buffer edge
	// that a whole-document render gives it and the frame boundary introduces no
	// seam. One that is not Bounded gets the document-sized buffer it expects. In
	// both cases the size and position match a whole-document render exactly
	scratchRect := fr.doc
	if bounded {
		scratchRect = contentRect.Inset(-bleed).Intersect(fr.doc)
	}
	scratch := content
	switch {
	case scratchRect == contentRect && !own && (l.Mask != nil || clipped):
		// The buffer is the caller's and has to be masked, but its size is already
		// what the effects need. Copy so the mask never reaches the caller's pixels
		scratch = content.Clone()
	case scratchRect != contentRect:
		scratch = window(content, origin, scratchRect)
	}
	if !own {
		maskPixels(scratch, scratchRect.Min)
	}
	var all []effects.Rendered
	for _, e := range sorted {
		all = append(all, e.Render(scratch)...)
	}

	// Behind effects, then the layer, then front effects. Each is placed at the
	// scratch buffer's top-left, shifted into frame coordinates, and blending is
	// confined to the backdrop by CompositeRect
	at := scratchRect.Min.Sub(fr.min())
	region := image.Rect(0, 0, backdrop.Width, backdrop.Height)
	for _, r := range all {
		if r.Behind {
			compositeInside(backdrop, r.Pixels, at, region, r.Mode, r.Opacity*op)
		}
	}
	compositeInside(backdrop, scratch, at, region, l.Mode, op)
	for _, r := range all {
		if !r.Behind {
			compositeInside(backdrop, r.Pixels, at, region, r.Mode, r.Opacity*op)
		}
	}
	return next, nil
}

// compositeInside blends src over dst at the local origin at, skipping the work
// when src would miss clip entirely. src may be smaller or larger than the
// buffer the effect was given, so its placement is always clipped rather than
// assumed to line up
func compositeInside(dst, src *raster.Buffer, at image.Point, clip image.Rectangle, m blend.Mode, opacity float32) {
	r := image.Rect(at.X, at.Y, at.X+src.Width, at.Y+src.Height)
	if r.Intersect(clip).Empty() {
		return
	}
	blend.CompositeRect(dst, src, at, m, opacity)
}

// wellFormed reports whether a buffer has positive dimensions and the pixel
// count they imply, which a buffer from raster always does
func wellFormed(b *raster.Buffer) bool {
	return b.Width > 0 && b.Height > 0 && len(b.Pix) == b.Width*b.Height*4
}

// layerBase returns the coverage a clip-to-below layer after this one attaches
// to. A clipped layer keeps the base it was clipped to. Any other layer becomes
// the base itself, carrying its mask, and a layer with no visible content is an
// empty one
func layerBase(l *Layer, content *raster.Buffer, origin image.Point, base *coverage, clipped, needBase bool) *coverage {
	if clipped {
		return base
	}
	if !needBase {
		return nil
	}
	if content == nil {
		return &coverage{}
	}
	var m mask.Mask
	if l != nil {
		m = l.Mask
	}
	return extractCoverage(content, origin, m)
}

// bufferRect is the document rectangle a buffer covers when placed at origin
func bufferRect(b *raster.Buffer, origin image.Point) image.Rectangle {
	return image.Rect(origin.X, origin.Y, origin.X+b.Width, origin.Y+b.Height)
}

// window returns a new buffer covering rect, holding the pixels of src (placed
// at origin) that fall inside it and transparent elsewhere
func window(src *raster.Buffer, origin image.Point, rect image.Rectangle) *raster.Buffer {
	dst := raster.MustNewBuffer(rect.Dx(), rect.Dy())
	r := rect.Intersect(bufferRect(src, origin))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		si := ((y-origin.Y)*src.Width + r.Min.X - origin.X) * 4
		di := ((y-rect.Min.Y)*dst.Width + r.Min.X - rect.Min.X) * 4
		copy(dst.Pix[di:di+r.Dx()*4], src.Pix[si:si+r.Dx()*4])
	}
	return dst
}

// multiplyCoverage scales a premultiplied buffer placed at origin by a coverage
// field, the clip-to-below operation. Pixels outside the base, or under a base
// the base's own mask hides, become zero
func multiplyCoverage(b *raster.Buffer, origin image.Point, cov *coverage) {
	if cov.pix == nil {
		for i := range b.Pix {
			b.Pix[i] = 0
		}
		return
	}
	w := cov.pix.Width
	for y := 0; y < b.Height; y++ {
		cy := origin.Y + y - cov.origin.Y
		inRow := cy >= 0 && cy < cov.pix.Height
		row := cy * w
		for x := 0; x < b.Width; x++ {
			var c float32
			if cx := origin.X + x - cov.origin.X; inRow && cx >= 0 && cx < w {
				c = cov.pix.Pix[(row+cx)*4+3]
			}
			if c != 0 && cov.mask != nil {
				// The mask applies in document coordinates, the same way it did to
				// the base's alpha, so the clipped result is that alpha masked
				c *= cov.mask.Coverage(origin.X+x, origin.Y+y)
			}
			j := (y*b.Width + x) * 4
			b.Pix[j] *= c
			b.Pix[j+1] *= c
			b.Pix[j+2] *= c
			b.Pix[j+3] *= c
		}
	}
}

// extractCoverage records a buffer's alpha, where it sits, and the mask that was
// applied to it, for a clip base
func extractCoverage(b *raster.Buffer, origin image.Point, m mask.Mask) *coverage {
	return &coverage{pix: b, origin: origin, mask: m}
}

// opacityOr defaults a non-positive opacity to fully opaque and clamps above one
func opacityOr(o float32) float32 {
	if o <= 0 {
		return 1
	}
	if o > 1 {
		return 1
	}
	return o
}
