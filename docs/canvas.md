# canvas

`canvas` assembles layers and groups into a document and flattens the stack to a
single buffer. It is the orchestration layer, and the only package most callers
import.

```go
import "github.com/odevine/impasto/canvas"
```

## The model

```go
type Document struct {
    Root          Group
    Width, Height int
}

type Group struct {
    Layers      []Node
    PassThrough bool
    Opacity     float32
    Mode        blend.Mode
    Mask        mask.Mask
}

type Layer struct {
    Content     *raster.Buffer
    Origin      image.Point
    Opacity     float32
    Mode        blend.Mode
    Mask        mask.Mask
    Effects     []effects.Effect
    ClipToBelow bool
}
```

`Node` is a closed interface: a node is a `*Layer`, a `*Group`, or an
`*Adjustment`, and nothing else. Layers composite bottom to top in slice order,
exactly as they read. An adjustment reads the backdrop beneath it and recolors
it, and never draws anything of its own; see [adjustments](#adjustments).

## Rendering

```go
out, err := canvas.Render(doc)   // error on invalid dimensions or a failed Load
out := canvas.MustRender(doc)    // panics instead
img := out.ToImage(8)
```

`Render` fails for two reasons. The first is invalid document dimensions:

```go
_, err := canvas.Render(&canvas.Document{Width: 0, Height: 10})
// raster: invalid buffer dimensions: 0x10 must be positive
```

The second is a [lazy layer](#lazy-layers) whose `Load` returns an error, which
stops the render and is returned wrapped with the layer's position in the stack.
Everything else about a document is renderable by construction. A layer with no
`Content` and no `Load` is skipped, an out-of-range blend mode falls back to
Normal, an empty group contributes nothing.

## Layer content and origin

A layer's `Content` can be any size. `Origin` is the document position of its
top-left pixel, and it defaults to zero, so a document-sized buffer with no
`Origin` is the simplest layer.

```go
logo, _ := raster.FromFile("logo.png")     // whatever size it happens to be
layer := &canvas.Layer{Content: logo, Origin: image.Pt(340, 120)}
```

Content that extends past the document is clipped to it, and a layer entirely
outside the document draws nothing. A layer only blends over the part of the
document its content covers, so a small layer costs memory and time in
proportion to its own size.

Masks and clip-to-below act in document coordinates. A mask is asked for
`Coverage(x+Origin.X, y+Origin.Y)` at the content pixel `(x, y)`, so the same
mask gives the same result wherever the layer sits. A clipped layer is confined
to the alpha of its base where the two overlap, and is empty everywhere else.

Effects see only the layer's content, grown by the largest [`Bleed`](effects.md#bounded-effects)
among them. When every effect on a layer is `Bounded` the effects run on that
smaller buffer. When any is not, the layer is expanded to the whole document
first, so such effects behave as they do for a document-sized layer.

A bounded layer renders the same as the same pixels placed into a document-sized
buffer. Layers with a drop shadow can differ by about 1e-6 in a float, because
the shadow is computed on a differently sized buffer and its offset and blur round
differently. In 8-bit output that shows as a byte that is one level apart, on a
very small share of pixels.

### Placing content

`Place` predates `Origin` and still works. It is useful when a buffer of the
document's size is wanted, for example as the base for `PlaceInto`.

```go
content := canvas.Place(docW, docH int, src *raster.Buffer, x, y int) *raster.Buffer
canvas.PlaceInto(dst, src *raster.Buffer, x, y int)
```

`Place` allocates a new document-sized buffer; `PlaceInto` writes into one you
already have. Both **overwrite** the destination region rather than compositing
into it, and both clip anything falling outside the document.

### Memory

Isolated groups still use a document-sized buffer, and a layer with an effect
that is not `Bounded` is expanded to the document for the render.

Document-sized layers cost memory. Fifty of them on a 4000x4000 document is fifty
256 MB buffers. A layer with a small `Content` and an `Origin` costs only its own
size, and for the rest, composite in stages and feed the flattened result back in
as a single layer.

## Lazy layers

A layer can supply its content at the moment it is composited instead of holding
it for the whole render.

```go
&canvas.Layer{
    Load: func() (*raster.Buffer, image.Point, error) {
        img, err := raster.FromFile("frame.png")   // decode here, not up front
        return img, image.Pt(340, 120), err        // the buffer and its origin
    },
}
```

`Load` is used when `Content` is nil. Canvas calls it just before compositing the
layer and drops its reference when the layer is done, so one loaded buffer is
alive at a time however many lazy layers the document has. The point it returns
is the layer's origin, and `Layer.Origin` is not used.

The buffer belongs to canvas once `Load` returns it. Masks and clip-to-below
write to it in place with no copy, so `Load` must return a buffer that nothing
else uses. A buffer you keep, such as a decoded image reused across renders,
should go in `Content` instead, where canvas copies it only if it must write to
it. A `Load` that returns a nil buffer contributes nothing, as a nil `Content`
does.

```go
out, err := canvas.Render(doc)
// canvas: group 1: layer 3: load: open frame.png: no such file or directory
```

The first `Load` error stops the render, and `Render` returns no buffer. The
error wraps the original, so `errors.Is` and `errors.As` see through it. The text
names the position as `layer N` inside `group M` for each level of nesting.
`MustRender` panics on it.

Lazy layers lower the peak because layers are composited in order. A pass-through
group composites each one onto the output straight away, so the peak is the
output plus the layer in flight. An isolated group still holds its own
document-sized buffer for its children.

## Image layers

A layer whose pixels already exist as an 8-bit `image.Image`, such as a decoded
PNG, can hand over the image itself.

```go
&canvas.Layer{Image: frame, Origin: image.Pt(340, 120)}

&canvas.Layer{
    LoadImage: func() (image.Image, image.Point, error) {
        return cache.Get("frame.png"), image.Pt(340, 120), nil // image and its origin
    },
}
```

`Image` and `LoadImage` are used when `Content` and `Load` are both nil, in that
order of preference: `Image` first, then `LoadImage`. `Image` sits at
`Layer.Origin`, and the point `LoadImage` returns is the origin of a lazy layer,
as it is for `Load`.

An `*image.NRGBA` layer with no mask, no effects, and no clip-to-below, whose
next layer is not clipped to it, is blended straight into the document by
[`blend.CompositeNRGBA`](blend.md#compositenrgba). That skips the document-sized
float buffer the same layer would otherwise cost, and a pixel with no alpha costs
almost nothing. The pixels are the same, bit for bit, as converting the image with
`raster.FromImage` and passing it as `Content`. Any other image type, and any
layer that has to write to its content, is converted first, and that is the only
difference.

An image wrapped by [`blend.Index`](blend.md#indexed-and-compositeindexed) is
blended through the same path and skips the transparent stretches its index
records, which is where a mostly transparent frame spends its time. Any
other use of an indexed image, such as under a mask, converts it as a plain
`*image.NRGBA`.

Canvas never writes to an image, so one decoded image can serve any number of
layers and any number of concurrent renders. That is the difference from a buffer
returned by `Load`, which canvas owns and writes to. A nil or empty image
contributes nothing, and a `LoadImage` error stops the render as a `Load` error
does.

## Opacity

`Opacity` is in `(0,1]`, and **a non-positive value is treated as fully opaque**,
not invisible. The zero value of a `Layer` is a visible layer, which makes
`&canvas.Layer{Content: buf}` do the obvious thing. Values above 1 clamp.

To hide a layer, omit it from the slice rather than setting opacity to zero.

A layer's opacity scales the layer **and its effects together**, so fading a
layer fades its shadow with it rather than leaving a disembodied shadow behind.

## Groups

A group nests nodes and can blend them as a unit.

**Pass-through** groups let their children blend with whatever is beneath the
group. They are a pure organizational construct: the children composite directly
onto the backdrop, as if the group were not there.

**Isolated** groups composite their children onto a transparent buffer first,
then blend that result as a unit. The children never see the backdrop.

A group is isolated whenever any of these hold:

- `PassThrough` is false
- `Opacity` is below 1
- `Mask` is non-nil
- `Mode` is not `Normal`

The last three force isolation because there is no other way to apply them to the
group as a whole.

The difference is invisible until a child uses a non-Normal mode:

```go
// backdrop: mid-gray. group child: mid-gray, Multiply.
// pass-through: 0.25   the child multiplies against the backdrop
// isolated:     0.50   the child multiplies against transparency, so it keeps
//                      its own value, and the group lands on the backdrop
```

This is the same rule as [a blend mode over transparency](blend.md#the-compositing-formula),
and it is the most common source of "why does my blend mode do nothing" in any
layered renderer.

The root group is usually pass-through:

```go
Root: canvas.Group{PassThrough: true, Opacity: 1, Layers: []canvas.Node{...}}
```

## Clipping

`ClipToBelow` confines a layer to the alpha of the layer beneath it, Photoshop's
clipping mask.

```go
Layers: []canvas.Node{
    &canvas.Layer{Content: badge},                        // the base
    &canvas.Layer{Content: texture, ClipToBelow: true},   // clipped to the badge
    &canvas.Layer{Content: shine, ClipToBelow: true},     // also clipped to the badge
}
```

The base is the most recent **non-clipped** layer, so a run of clipped layers all
attach to the same base rather than chaining. A nested group is never a clip
base, and clears the current one.

Clipping uses the base layer's alpha **after** its mask is applied but
**before** its effects render, so a clipped layer is confined to the base's
shape, not the base's shadow.

This lives in `canvas` rather than [`mask`](mask.md#what-is-not-here) because it
is a compositing-order rule: its coverage depends on the layer stack, which a
`Mask` has no access to.

An [adjustment](#adjustments) between a base and a clipped layer does not break
the clip. It changes no layer's alpha, so the clipped layer still attaches to
the last layer beneath both of them.

## Adjustments

An `Adjustment` recolors the pixels already composited beneath it by mapping
their luminance through a gradient. It is Photoshop's Gradient Map, and it is a
node so it sits anywhere in a stack.

```go
&canvas.Adjustment{
    Gradient: ramp,      // a *gradient.Gradient
    Opacity:  1,         // 0 or omitted means fully opaque
    Mask:     mask,      // optional, in document coordinates
}
```

A layer's `Content`, `Load`, `Image` and effects describe what it draws. An
adjustment draws nothing: it reads the backdrop the renderer has built so far,
replaces each pixel's color, and moves on. The layers above it are composited
afterwards and are not changed by it, so the stack reads exactly as it looks. Put
the adjustment above the layers whose colors it should map and below the layers
that should stay as they are.

The key is the pixel's **luminance**, the ISO 32000-2 weighted sum
`0.3 R + 0.59 G + 0.11 B` of its straight, non-premultiplied sRGB color. That key
is a position in `[0,1]` along the gradient, and the gradient's color there
replaces the pixel's color. Because the key is exact, a hard stop in the gradient
is a hard edge in the result: pixels either side of the stop take the two colors,
with no smear between them.

The alpha channel is copied through untouched. A transparent pixel stays
transparent, a half-transparent one stays half-transparent, and a mask or a clip
that shaped the backdrop is preserved. The gradient's per-stop opacity still
applies, scaling how much of the mapped color lands at each point on the ramp; a
stop with `Opacity` 0 leaves that luminance range as it was. The adjustment's own
`Opacity` scales the whole mapping, and `Mask` gates it, both the way they do on
a layer.

An adjustment composites `Normal` over the backdrop by construction. It has no
source color of its own, so there is no mode for it to blend with, and the field
is deliberately absent rather than present and ignored.

A nil `Gradient` means the node is not enabled and leaves every pixel byte for
byte as it was. A document that never adds an adjustment renders exactly as it
did before this node existed.

Inside an **isolated group** an adjustment maps the group's own composite, which
starts transparent, so it has nothing to map until the group has drawn
something beneath it. In a pass-through group, as at the root, it sees the
backdrop of everything below the group, as its children do.

```go
Layers: []canvas.Node{
    &canvas.Layer{Content: photo},             // the original
    &canvas.Adjustment{Gradient: brandRamp},   // brand colors by luminance
    &canvas.Layer{Content: caption},           // composited after, unchanged
}
```


## How a layer renders

Worth knowing in order, because it explains most ordering questions:

1. **Load** the content, for a lazy layer, then **crop** it to the document if it
   extends past it. An NRGBA [image layer](#image-layers) with nothing to write to
   skips the remaining steps except compositing and is blended directly.
2. **Copy** the content, only if it is about to be masked or clipped and it came
   from `Content`, so the caller's buffer is never mutated. A buffer from `Load`
   is already canvas's.
3. **Apply the mask**, if any, in document coordinates.
4. **Clip to below**, if set, or become the clip base for the layers above.
5. **Sort the effects** into [canonical order](effects.md#stacking-order).
6. **Render each effect** against the masked content, grown by the effects'
   [bleed](effects.md#bounded-effects) or expanded to the document.
7. **Composite behind-effects** (shadows, outer glow) onto the backdrop.
8. **Composite the layer** with its own mode and opacity.
9. **Composite front-effects** (everything else) on top.

An [adjustment](#adjustments) skips all of this. It has no content to load,
copy, mask or extend, so it maps the backdrop in one pass and returns.

Two consequences fall out of this. Effects see the layer's content *after*
masking, so a mask reshapes the shadow too. And effect opacity is multiplied by
layer opacity in step 7 and 9, which is what keeps a layer and its effects fading
together.

## Immutability

`Render` never mutates a caller's buffer. Masking and clipping are the only steps
that write to a layer's content, so the copy in step 2 is what guarantees it. A
layer can be re-composited with different settings, or shared between two
documents, without surprises:

```go
doc.Root.Layers[0].(*canvas.Layer).Opacity = 0.5
out2 := canvas.MustRender(doc)  // content is still pristine
```

A layer that is not masked or clipped is composited straight from the buffer you
gave it, so rendering it allocates nothing for the content.

## Determinism

The same input produces byte-identical output across runs, across machines, and
across `GOMAXPROCS` values. This is a guarantee, not a coincidence, and it is
what makes golden-image regression testing possible:

```
go test ./canvas            # compare against the golden image
go test ./canvas -update    # regenerate it
```

It holds because every parallel operation partitions work into **fixed row
bands** computed from the height and worker count, never by scheduling order or
work stealing. Each band writes a disjoint range of rows. Floating-point addition
is not associative, so a work-stealing scheduler that summed bands in a different
order each run would produce different low bits; partitioning by index sidesteps
that entirely.

The [dither pattern](raster.md#why-the-8-bit-path-dithers) is likewise a pure
function of `(x, y)` rather than anything stateful.

What breaks it: a `mask.FuncMask` whose output depends on time, randomness, or
map iteration order. Everything in the library itself is deterministic.

## Text

impasto does not shape text. Shaping is a deep problem in its own right (bidi,
ligatures, cluster boundaries, font fallback), and a package like
`go-text/typesetting` already does it very well.

So the recommendation is to rasterize glyph outlines yourself, feed them through
the [`path`](path.md) package, and hand the resulting buffer to `canvas` as an
ordinary layer.

Nothing below `canvas` needs to know a layer's pixels came from text, so
rasterized text gets shadows, strokes, bevels, and gradient overlays like any
other content.

## Gotchas

- **`Origin` is where the content's top-left sits.** A buffer that was already `Place`d at a position and also given that `Origin` is offset twice.
- **A buffer returned by `Load` is written to in place.** Do not return one that
  another layer, another render or the caller still uses.
- **A lazy layer's position comes from `Load`**, not from `Layer.Origin`. The same
  holds for `LoadImage`.
- **`Content` and `Load` win over `Image`.** A layer that sets both draws its buffer.
- **Opacity 0 means opaque**, not hidden. Omit the layer instead.
- **A blend mode inside an isolated group cannot see the backdrop.** See
  [groups](#groups).
- **`Place` overwrites**, it does not composite.
- **Effect slice order is ignored.** See [stacking order](effects.md#stacking-order).
- **The clip base is the last non-clipped layer**, and a group resets it. An
  adjustment between them does not.
- **An adjustment is not a layer.** It has no content, mode, or effects, and it
  maps what is below it. Put it where you want its effect, not where its "shape"
  would be.
