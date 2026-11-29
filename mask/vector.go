package mask

import "github.com/odevine/impasto/path"

// VectorMask is a path rasterized to coverage once and then used exactly like a
// raster mask. Rasterizing eagerly means a reused layer never re-rasterizes the
// same path on every composite.
type VectorMask struct {
	*RasterMask
}

// VectorMaskOption tunes how a path is rasterized into a VectorMask. The
// built-in options are composable functional options.
type VectorMaskOption func(*vectorMaskConfig)

type vectorMaskConfig struct {
	featherRadius float32
}

// WithFeather gives the mask a two-sided soft edge. Coverage is 1 deeper than
// radius pixels inside the filled region, 0 farther than radius outside it, and
// ramps smoothly across the boundary with coverage 0.5 exactly on the path
// outline. Both the outer silhouette and inner holes soften. A radius of 0, the
// default, rasterizes the path exactly like NewVectorMask without options,
// including its analytic anti-aliasing; negative or non-finite radii are treated
// the same way.
func WithFeather(radius float32) VectorMaskOption {
	return func(c *vectorMaskConfig) {
		c.featherRadius = radius
	}
}

// NewVectorMask rasterizes p into a coverage mask of the given size using the
// fill rule and path's default flattening tolerance. Without options the result
// is the hard, analytically anti-aliased path coverage; WithFeather adds an
// optional two-sided distance-based soft edge.
func NewVectorMask(p *path.Path, w, h int, rule path.FillRule, opts ...VectorMaskOption) *VectorMask {
	cfg := vectorMaskConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}

	var cov []float32
	if cfg.featherRadius > 0 {
		cov = p.FeatherCoverage(w, h, rule, cfg.featherRadius, path.DefaultTolerance)
	} else {
		cov = p.Coverage(w, h, rule, path.DefaultTolerance)
	}
	return &VectorMask{RasterMask: NewRasterMask(cov, w, h)}
}
