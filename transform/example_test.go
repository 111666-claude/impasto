package transform_test

import (
	"fmt"
	"math"

	"github.com/odevine/impasto/raster"
	"github.com/odevine/impasto/transform"
)

// Compose the four primitive maps into one, reading the chain bottom to top:
// shear, then scale, then rotate, then translate the result
func ExampleAffine_Multiply() {
	m := transform.Translate(40, 20).
		Multiply(transform.Rotate(math.Pi / 8)).
		Multiply(transform.Scale(2, 1)).
		Multiply(transform.Shear(0.1, 0))
	x, y := m.Apply(1, 0)
	fmt.Printf("(1,0) maps to (%.3f, %.3f)\n", x, y)
	// Output:
	// (1,0) maps to (41.848, 20.765)
}

// Invert undoes a map, so applying both in either order returns the input
func ExampleAffine_Invert() {
	m := transform.Translate(3, -2).Multiply(transform.Rotate(0.6))
	inv, err := m.Invert()
	if err != nil {
		panic(err)
	}
	x, y := inv.Multiply(m).Apply(7, -4)
	fmt.Printf("round trip: (%.2f, %.2f)\n", x, y)
	// Output:
	// round trip: (7.00, -4.00)
}

// Warp walks each output pixel center back through the inverse map. Rotating a
// 2x2 block a quarter turn swaps its corners
func ExampleWarp() {
	src := raster.MustNewBuffer(2, 2)
	// red top-left, green top-right, blue bottom-left, white bottom-right
	colors := [][4]float32{
		{1, 0, 0, 1}, {0, 1, 0, 1},
		{0, 0, 1, 1}, {1, 1, 1, 1},
	}
	for i, c := range colors {
		j := i * 4
		src.Pix[j], src.Pix[j+1], src.Pix[j+2], src.Pix[j+3] = c[0], c[1], c[2], c[3]
	}
	out, at, err := transform.Warp(src, transform.Rotate(math.Pi/2), transform.NearestNeighbor)
	if err != nil {
		panic(err)
	}
	fmt.Printf("placed at %v, size %dx%d\n", at, out.Width, out.Height)
	// After the turn the block reads blue,red / white,green
	name := func(x, y int) string {
		r, g, b, _ := out.At(x, y)
		switch {
		case r == 1 && g == 1 && b == 1:
			return "white"
		case b == 1 && r == 0:
			return "blue"
		case r == 1 && g == 0:
			return "red"
		default:
			return "green"
		}
	}
	fmt.Printf("%s %s\n%s %s\n", name(0, 0), name(1, 0), name(0, 1), name(1, 1))
	// Output:
	// placed at (-2,0), size 2x2
	// blue red
	// white green
}

// A singular matrix cannot be inverted, so Warp refuses it instead of sampling
// through undefined coordinates
func ExampleWarp_singular() {
	src := raster.MustNewBuffer(2, 2)
	flat := transform.Affine{A: 1, B: 2, D: 2, E: 4} // determinant zero
	if _, _, err := transform.Warp(src, flat, transform.NearestNeighbor); err != nil {
		fmt.Println(err)
	}
	// Output:
	// transform: singular affine matrix
}
