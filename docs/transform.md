# transform

`transform` defines 2D affine maps and the resampling that applies one to a
raster buffer. It is the layer under [`canvas`](canvas.md)'s optional
`Layer.Transform`, and it is usable on its own anywhere a buffer needs to be
moved, scaled, rotated or sheared.

```go
import "github.com/odevine/impasto/transform"
```

## The affine map

An `Affine` is the six non-trivial entries of the 3x3 matrix whose last row is
fixed:

```go
type Affine struct {
    A, B, C float32
    D, E, F float32
}
```

It maps `(x,y)` to `(A*x+B*y+C, D*x+E*y+F)`. Coordinates follow the image
convention: pixel `k` spans `[k,k+1)` and its center sits at `k+0.5`.

The constructors build the primitive maps:

```go
transform.Identity()
transform.Translate(tx, ty)
transform.Scale(sx, sy)     // non-uniform factors are the ordinary case
transform.Rotate(theta)     // radians, clockwise on screen where y grows down
transform.Shear(shx, shy)
```

Compose them with `Multiply`, which reads right-to-left like matrix
multiplication:

```go
// Shear, then scale, then rotate, then translate
m := transform.Translate(40, 20).
    Multiply(transform.Rotate(math.Pi / 8)).
    Multiply(transform.Scale(2, 1)).
    Multiply(transform.Shear(0.1, 0))
```

`Invert` reverses a map. The determinant is computed in float64, so a matrix
whose float32 columns are exactly collinear is reported singular rather than
rounding past zero:

```go
inv, err := m.Invert()   // transform.ErrSingular when the map collapses area
```

## Warping a buffer

`Warp` resamples a buffer through a map by inverting it and walking the output
pixel centers, so every output pixel knows exactly where to read its source.
There is no forward mapping and no holes:

```go
out, origin, err := transform.Warp(src, m, transform.Bilinear)
```

It returns a tightly sized buffer and the document-space point its top-left
sits at, which is exactly what a `canvas.Layer` needs to place it. Points whose
inverse location falls outside the source are transparent.

Two samplings are offered:

- `NearestNeighbor`, the zero value, takes the pixel enclosing each sample
  point and keeps hard edges hard.
- `Bilinear` blends the four surrounding pixels in premultiplied space. Taps
  past an edge are transparent, so a partially covered edge fades out with its
  color and alpha still in proportion, never a black fringe.

An integer translation maps centers onto centers, so `Warp` copies the source
verbatim under either sampling; an identity map is bit-for-bit identical.

## Failure modes

`Warp` fails explicitly rather than drawing undefined pixels:

| Error                | Cause                                                        |
| -------------------- | ------------------------------------------------------------ |
| `ErrNonFinite`       | a matrix entry, or a mapped extent, is NaN or +/-Inf        |
| `ErrSingular`        | the linear part has zero determinant, so no inverse exists |
| `ErrSampling`        | the `Sampling` value is neither known constant              |

The source buffer is only ever read, so one buffer can be warped by any number
of concurrent calls.

## On a layer

A `canvas.Layer` takes an optional transform and sampling. The transform maps
content-local pixel coordinates to offsets from `Origin`, and runs before
opacity, the blend mode, masks, clip-to-below and effects, all of which keep
working in document coordinates:

```go
layer := &canvas.Layer{
    Content:   sticker,
    Origin:    image.Pt(120, 80),
    Transform: &m,
    Sampling:  transform.Bilinear,
}
```

A nil `Transform` skips resampling entirely, so documents without transforms
render exactly as before. See [canvas](canvas.md#layer-transforms).
