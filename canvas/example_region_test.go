package canvas_test

import (
	"fmt"
	"image"

	"github.com/odevine/impasto/canvas"
	"github.com/odevine/impasto/raster"
)

// ExampleRenderRegion renders only the part of a large document a viewport
// shows. The result is exactly the pixels a whole-document render would produce
// there, but only the viewport and what its effects reach are ever allocated, so
// a preview of a big document stays cheap
func ExampleRenderRegion() {
	const docW, docH = 4000, 4000

	// A document far too large to flatten for a small on-screen preview
	background := raster.MustNewBuffer(docW, docH)
	for i := 0; i < len(background.Pix); i += 4 {
		background.Pix[i], background.Pix[i+1], background.Pix[i+2], background.Pix[i+3] = 0.2, 0.3, 0.4, 1
	}
	doc := &canvas.Document{
		Width: docW, Height: docH,
		Root: canvas.Group{PassThrough: true, Layers: []canvas.Node{
			&canvas.Layer{Content: background},
		}},
	}

	// The 320x240 window a viewer is scrolled to, in document coordinates. It
	// may extend past the document's edges; those parts are clipped away
	viewport := image.Rect(1800, 1200, 2120, 1440)
	preview, err := canvas.RenderRegion(doc, viewport)
	if err != nil {
		panic(err)
	}
	fmt.Printf("viewport %v rendered %dx%d\n", viewport, preview.Width, preview.Height)
	// Output: viewport (1800,1200)-(2120,1440) rendered 320x240
}
