package canvas

import (
	"errors"
	"image"
	"image/color"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/odevine/impasto/blend"
	"github.com/odevine/impasto/effects"
	"github.com/odevine/impasto/mask"
	"github.com/odevine/impasto/raster"
)

// compactDoc wraps nodes in an isolated group on a fixed document, so the group
// buffer is the allocation under test
func compactDoc(w, h int, opacity float32, nodes ...Node) *Document {
	return &Document{Width: w, Height: h, Root: Group{
		PassThrough: true,
		Layers: []Node{
			&Group{PassThrough: false, Opacity: opacity, Layers: nodes},
		},
	}}
}

// docRect is the full document rectangle the analysis functions work in
func docRect(w, h int) image.Rectangle { return image.Rect(0, 0, w, h) }

// TestGroupRectUnion checks the static extent analysis: bounded layers union
// their content plus effect bleed, clipped to the document; masks never enlarge
// it; lazy layers and unbounded effects force a conservative fallback
func TestGroupRectAnalysis(t *testing.T) {
	doc := docRect(docW, docH)
	content := blob(10, 8, 0)
	shadow := []effects.Effect{&effects.DropShadow{Color: color.Black, Distance: 4, BlurRadius: 1}}
	bleed, _ := effects.MaxBleed(shadow)

	t.Run("plain layers union their rects", func(t *testing.T) {
		g := &Group{Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(20, 15)},
			&Layer{Content: content, Origin: image.Pt(40, 30)},
		}}
		got, ok := groupRect(g.Layers, doc)
		if !ok {
			t.Fatal("analyzable group reported as fallback")
		}
		want := image.Rect(20, 15, 50, 38)
		if got != want {
			t.Fatalf("rect %v, want %v", got, want)
		}
	})

	t.Run("bleed extends the rect", func(t *testing.T) {
		g := &Group{Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(20, 15), Effects: shadow},
		}}
		got, ok := groupRect(g.Layers, doc)
		if !ok {
			t.Fatal("bounded effects must not force a fallback")
		}
		want := image.Rect(20-bleed, 15-bleed, 30+bleed, 23+bleed)
		if got != want {
			t.Fatalf("rect %v, want %v", got, want)
		}
	})

	t.Run("the document clips the rect", func(t *testing.T) {
		g := &Group{Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(docW-4, docH-3), Effects: shadow},
		}}
		got, ok := groupRect(g.Layers, doc)
		if !ok {
			t.Fatal("analyzable group reported as fallback")
		}
		if !got.In(doc) {
			t.Fatalf("rect %v leaves the document %v", got, doc)
		}
		if got.Max.X != docW || got.Max.Y != docH {
			t.Fatalf("rect %v should reach the document corner", got)
		}
	})

	t.Run("a mask does not enlarge the rect", func(t *testing.T) {
		m := mask.FuncMask(func(x, y int) float32 { return 0.5 })
		g := &Group{Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(20, 15), Mask: m},
		}}
		got, ok := groupRect(g.Layers, doc)
		if !ok {
			t.Fatal("a mask must not force a fallback")
		}
		if want := image.Rect(20, 15, 30, 23); got != want {
			t.Fatalf("rect %v, want %v", got, want)
		}
	})

	t.Run("content fully outside is an empty rect", func(t *testing.T) {
		g := &Group{Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(docW+10, docH+10)},
		}}
		got, ok := groupRect(g.Layers, doc)
		if !ok {
			t.Fatal("an out-of-document layer is still analyzable")
		}
		if !got.Empty() {
			t.Fatalf("rect %v should be empty", got)
		}
	})

	t.Run("a lazy layer forces the fallback", func(t *testing.T) {
		g := &Group{Layers: []Node{
			&Layer{Load: func() (*raster.Buffer, image.Point, error) {
				return content, image.Pt(20, 15), nil
			}},
		}}
		if _, ok := groupRect(g.Layers, doc); ok {
			t.Fatal("a Load layer's extent is unknowable, want fallback")
		}
	})

	t.Run("an empty layer is skipped, not a fallback", func(t *testing.T) {
		g := &Group{Layers: []Node{
			&Layer{},
			&Layer{Content: content, Origin: image.Pt(20, 15)},
		}}
		got, ok := groupRect(g.Layers, doc)
		if !ok {
			t.Fatal("a layer with no content and no load must not force a fallback")
		}
		if want := image.Rect(20, 15, 30, 23); got != want {
			t.Fatalf("rect %v, want %v", got, want)
		}
	})

	t.Run("an unbounded effect forces the fallback", func(t *testing.T) {
		g := &Group{Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(20, 15), Effects: []effects.Effect{&effects.BevelEmboss{}}},
		}}
		if _, ok := groupRect(g.Layers, doc); ok {
			t.Fatal("a non-Bounded effect may write anywhere, want fallback")
		}
	})

	t.Run("nested groups union their children", func(t *testing.T) {
		inner := &Group{PassThrough: false, Opacity: 0.5, Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(40, 30)},
		}}
		g := &Group{Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(20, 15)},
			inner,
		}}
		got, ok := groupRect(g.Layers, doc)
		if !ok {
			t.Fatal("nested analyzable groups reported as fallback")
		}
		if want := image.Rect(20, 15, 50, 38); got != want {
			t.Fatalf("rect %v, want %v", got, want)
		}
	})

	t.Run("a lazy layer anywhere in the tree forces the fallback", func(t *testing.T) {
		inner := &Group{Layers: []Node{
			&Layer{Load: func() (*raster.Buffer, image.Point, error) {
				return content, image.Pt(40, 30), nil
			}},
		}}
		g := &Group{Layers: []Node{
			&Layer{Content: content, Origin: image.Pt(20, 15)},
			inner,
		}}
		if _, ok := groupRect(g.Layers, doc); ok {
			t.Fatal("want fallback for a lazy nested layer")
		}
	})
}

// TestCompactGroupMatchesPlaced renders the same isolated group with every
// layer placed into a document-sized buffer (the old allocation shape) and with
// the layers bounded at their own origins (the compact shape). The float output
// must match exactly: the compact path is a memory optimization, not a render
// change
func TestCompactGroupMatchesPlaced(t *testing.T) {
	cases := map[string]func(c func(*raster.Buffer, int, int) *Layer) []Node{
		"two small layers": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			return []Node{
				c(blob(24, 20, 0), 5, 4),
				c(blob(20, 16, 0.2), docW-18, docH-12),
			}
		},
		"opacity and blend mode": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			l := c(blob(26, 22, 0.1), 30, 20)
			l.Opacity, l.Mode = 0.6, blend.Overlay
			return []Node{l}
		},
		"masked group and layers": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			m := mask.FuncMask(func(x, y int) float32 { return float32((x*3+y*5)%17) / 16 })
			a := c(blob(24, 20, 0), 12, 10)
			a.Mask = m
			b := c(blob(18, 18, 0.3), 40, 30)
			return []Node{a, b}
		},
		"bounded shadow": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			l := c(blob(22, 18, 0), 45, 35)
			l.Effects = []effects.Effect{&effects.DropShadow{Color: color.Black, Opacity: 0.8, Angle: 0.8, Distance: 5, BlurRadius: 2}}
			return []Node{l}
		},
		"nested isolated groups": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			return []Node{
				c(blob(20, 16, 0), 8, 8),
				&Group{PassThrough: false, Opacity: 0.7, Layers: []Node{
					c(blob(16, 14, 0.2), 30, 22),
					&Group{PassThrough: false, Mode: blend.Multiply, Layers: []Node{
						c(blob(12, 10, 0.4), 44, 34),
					}},
				}},
			}
		},
		"nested pass-through group": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			return []Node{
				&Group{PassThrough: true, Layers: []Node{
					c(blob(16, 14, 0.2), 30, 22),
					c(blob(10, 10, 0.5), 48, 40),
				}},
			}
		},
		"clip to below": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			base := c(blob(30, 24, 0), 20, 15)
			clipped := c(blob(28, 22, 0.2), 26, 19)
			clipped.ClipToBelow = true
			clipped.Mode = blend.Overlay
			return []Node{base, clipped}
		},
		"layer straddling the document edge": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			return []Node{c(blob(24, 20, 0), docW-6, docH-5)}
		},
		"layer fully outside": func(c func(*raster.Buffer, int, int) *Layer) []Node {
			return []Node{c(blob(10, 10, 0), docW+8, 10)}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			render := func(placed bool) *raster.Buffer {
				content := func(b *raster.Buffer, x, y int) *Layer {
					if placed {
						return &Layer{Content: Place(docW, docH, b, x, y)}
					}
					return &Layer{Content: b, Origin: image.Pt(x, y)}
				}
				return MustRender(compactDoc(docW, docH, 0.8, build(content)...))
			}
			// Shadows round a few ulp differently on a re-originated buffer, like
			// the existing bounded-layer tolerance; everything else is exact
			tol := float32(0)
			if name == "bounded shadow" {
				tol = shadowNoise
			}
			requireSame(t, tol, render(true), render(false))
		})
	}
}

// TestCompactGroupModes sweeps group-level opacity, blend modes and masks,
// which is what makes a group isolated in the first place
func TestCompactGroupModes(t *testing.T) {
	m := mask.FuncMask(func(x, y int) float32 { return float32((x+y)%7) / 6 })
	for _, mode := range []blend.Mode{blend.Normal, blend.Multiply, blend.Screen, blend.Hue} {
		for _, opacity := range []float32{0.25, 0.8, 1} {
			t.Run("", func(t *testing.T) {
				build := func(placed bool) *Document {
					content := func(b *raster.Buffer, x, y int) *Layer {
						if placed {
							return &Layer{Content: Place(docW, docH, b, x, y)}
						}
						return &Layer{Content: b, Origin: image.Pt(x, y)}
					}
					d := compactDoc(docW, docH, opacity,
						content(blob(24, 20, 0), 25, 18),
						content(blob(18, 16, 0.3), 40, 30),
					)
					g := d.Root.Layers[0].(*Group)
					g.Mode, g.Mask = mode, m
					return d
				}
				requireSame(t, 0, MustRender(build(true)), MustRender(build(false)))
			})
		}
	}
}

// TestCompactGroupFallbackMatchesPlaced covers the conservative path: a lazy
// layer or an unbounded effect makes the group take a document-sized buffer,
// with identical output
func TestCompactGroupFallbackMatchesPlaced(t *testing.T) {
	t.Run("lazy layer", func(t *testing.T) {
		build := func(lazy bool) *Document {
			var l *Layer
			if lazy {
				l = &Layer{Load: func() (*raster.Buffer, image.Point, error) {
					return blob(20, 16, 0), image.Pt(30, 22), nil
				}}
			} else {
				l = &Layer{Content: Place(docW, docH, blob(20, 16, 0), 30, 22)}
			}
			return compactDoc(docW, docH, 0.8, l)
		}
		requireSame(t, 0, MustRender(build(false)), MustRender(build(true)))
	})
	t.Run("unbounded effect", func(t *testing.T) {
		build := func(placed bool) *Document {
			content := func(b *raster.Buffer, x, y int) *Layer {
				if placed {
					return &Layer{Content: Place(docW, docH, b, x, y)}
				}
				return &Layer{Content: b, Origin: image.Pt(x, y)}
			}
			l := content(blob(20, 16, 0), 30, 22)
			l.Effects = []effects.Effect{&effects.BevelEmboss{}}
			return compactDoc(docW, docH, 0.8, l)
		}
		requireSame(t, 0, MustRender(build(true)), MustRender(build(false)))
	})
}

// TestCompactGroupAllocationIsContentSized is the headline memory guarantee:
// a 2x2 logo in an isolated group on a 1024x1024 document must not pay for a
// document-sized group buffer. The compact render allocates the output plus a
// handful of content-sized buffers; the placed render adds a full 16 MiB group
// buffer on top
func TestCompactGroupAllocationIsContentSized(t *testing.T) {
	const size = 1024
	doc := compactDoc(size, size, 0.8, &Layer{
		Content: fill(2, 2, 0.7, 0.5, 0.3, 0.9),
		Origin:  image.Pt(size-2, size-2),
	})
	placed := &Document{Width: size, Height: size, Root: Group{PassThrough: true, Layers: []Node{
		&Group{PassThrough: false, Opacity: 0.8, Layers: []Node{
			&Layer{Content: Place(size, size, fill(2, 2, 0.7, 0.5, 0.3, 0.9), size-2, size-2)},
		}},
	}}}
	measure := func(d *Document) uint64 {
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		out := MustRender(d)
		runtime.ReadMemStats(&m1)
		runtime.KeepAlive(out)
		return m1.TotalAlloc - m0.TotalAlloc
	}
	compact, old := measure(doc), measure(placed)
	// The output buffer alone is 16 MiB. A compact group adds only a few KiB
	if compact > 17<<20 {
		t.Fatalf("compact render allocated %.2f MiB, want about the 16 MiB output only", float64(compact)/(1<<20))
	}
	// The old shape allocates output plus a document-sized group buffer
	if old < 31<<20 {
		t.Fatalf("placed render allocated %.2f MiB, want at least 31 MiB", float64(old)/(1<<20))
	}
	if old-compact < 15<<20 {
		t.Fatalf("compaction saved %.2f MiB, want at least 15 MiB", float64(old-compact)/(1<<20))
	}
}

// TestCompactGroupBoundedShadowSweep runs the established placed/bounded
// comparison machinery directly on isolated groups, including the shadow
// tolerance case, so effects inside a compacted group are checked the same way
// as top-level bounded layers. The compact buffer has yet another origin, so
// the float noise runs slightly past shadowNoise; the 8-bit comparison is the
// binding correctness check, as it is for the top-level cases
func TestCompactGroupBoundedShadowSweep(t *testing.T) {
	const tol = shadowNoise * 1.5
	for _, dist := range []float32{0, 1, 4.5, 9} {
		for _, blurR := range []float32{0, 0.5, 2.5, 6} {
			t.Run("", func(t *testing.T) {
				build := func(placed bool) *Document {
					content := func(b *raster.Buffer, x, y int) *Layer {
						if placed {
							return &Layer{Content: Place(docW, docH, b, x, y)}
						}
						return &Layer{Content: b, Origin: image.Pt(x, y)}
					}
					l := content(blob(22, 18, 0), 50, 40)
					l.Effects = []effects.Effect{&effects.DropShadow{Color: color.Black, Opacity: 0.9, Angle: 1.2, Distance: dist, BlurRadius: blurR}}
					return compactDoc(docW, docH, 0.9, l)
				}
				want, got := MustRender(build(true)), MustRender(build(false))
				requireSame(t, tol, want, got)
				requireClose8(t, want.ToImage(8).(*image.NRGBA).Pix, got.ToImage(8).(*image.NRGBA).Pix)
			})
		}
	}
}

// TestCompactGroupFallbackNestedInCompact pins the coordinate handling when a
// group that must use the conservative path sits inside one that compacts. The
// lazy inner group takes a full-cover buffer of its enclosing backdrop yet must
// still land at the right document position
func TestCompactGroupFallbackNestedInCompact(t *testing.T) {
	build := func(lazy bool) *Document {
		var inner Node
		if lazy {
			inner = &Group{PassThrough: false, Opacity: 0.6, Layers: []Node{
				&Layer{Load: func() (*raster.Buffer, image.Point, error) {
					return blob(8, 8, 0.1), image.Pt(20, 20), nil
				}},
			}}
		} else {
			inner = &Group{PassThrough: false, Opacity: 0.6, Layers: []Node{
				&Layer{Content: Place(docW, docH, blob(8, 8, 0.1), 20, 20)},
			}}
		}
		return compactDoc(docW, docH, 0.8,
			&Layer{Content: blob(10, 10, 0), Origin: image.Pt(5, 5)},
			inner,
		)
	}
	requireSame(t, 0, MustRender(build(false)), MustRender(build(true)))
}

// TestCompactGroupEmptyContributesNothing checks an analyzable group with no
// visible content (empty layers, or all layers outside the document) is skipped
// without allocating a group buffer, and leaves the backdrop untouched
func TestCompactGroupEmptyContributesNothing(t *testing.T) {
	bg := &Layer{Content: fill(docW, docH, 0.2, 0.3, 0.4, 1)}
	background := MustRender(&Document{Width: docW, Height: docH, Root: Group{PassThrough: true, Layers: []Node{bg}}})
	cases := map[string][]Node{
		"no layers": nil,
		"nil content": {
			&Layer{},
		},
		"all outside": {
			&Layer{Content: blob(10, 10, 0), Origin: image.Pt(docW+8, 10)},
			&Layer{Content: blob(10, 10, 0.2), Origin: image.Pt(10, docH+8)},
		},
	}
	for name, nodes := range cases {
		t.Run(name, func(t *testing.T) {
			d := &Document{Width: docW, Height: docH, Root: Group{PassThrough: true, Layers: []Node{
				bg,
				&Group{PassThrough: false, Opacity: 0.5, Mask: mask.FuncMask(func(x, y int) float32 { return 0.5 }), Layers: nodes},
			}}}
			requireSame(t, 0, background, MustRender(d))
		})
	}
}

// TestCompactGroupLoadErrorKeepsPosition checks the conservative path still
// surfaces a Load error wrapped with the group and layer position
func TestCompactGroupLoadErrorKeepsPosition(t *testing.T) {
	boom := errors.New("disk on fire")
	d := &Document{Width: docW, Height: docH, Root: Group{PassThrough: true, Layers: []Node{
		&Group{PassThrough: false, Opacity: 0.8, Layers: []Node{
			&Layer{Content: blob(6, 6, 0), Origin: image.Pt(2, 2)},
			&Group{PassThrough: false, Layers: []Node{
				&Layer{Load: func() (*raster.Buffer, image.Point, error) { return nil, image.Point{}, boom }},
			}},
		}},
	}}}
	out, err := Render(d)
	if out != nil {
		t.Fatal("a failed render must return no buffer")
	}
	if !errors.Is(err, boom) {
		t.Fatalf("error %v does not wrap the Load error", err)
	}
	for _, want := range []string{"group 0", "group 1", "layer 0", "load"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err, want)
		}
	}
}

// TestCompactGroupLeavesInputUntouched pins immutability on the compact path,
// including a layer that is masked: canvas must window or copy before any write
func TestCompactGroupLeavesInputUntouched(t *testing.T) {
	a, b := blob(10, 10, 0), blob(8, 8, 0.3)
	snapA, snapB := slices.Clone(a.Pix), slices.Clone(b.Pix)
	m := mask.FuncMask(func(x, y int) float32 { return 0.5 })
	d := &Document{Width: docW, Height: docH, Root: Group{PassThrough: true, Layers: []Node{
		&Group{PassThrough: false, Opacity: 0.7, Mask: m, Layers: []Node{
			&Layer{Content: a, Origin: image.Pt(10, 10), Mask: m},
			&Layer{Content: b, Origin: image.Pt(30, 30)},
		}},
	}}}
	MustRender(d)
	if !slices.Equal(snapA, a.Pix) || !slices.Equal(snapB, b.Pix) {
		t.Fatal("a caller layer buffer was mutated by the compact render")
	}
}
