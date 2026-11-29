package mask

import (
	"math"
	"testing"

	"github.com/odevine/impasto/path"
)

// TestVectorMaskDefaultIsHardCoverage requires zero-radius construction to be
// pixel-identical to the original path rasterization, preserving anti-aliasing
func TestVectorMaskDefaultIsHardCoverage(t *testing.T) {
	p := path.New().Rect(2.25, 3.5, 14.75, 16.25)
	hard := p.Coverage(20, 20, path.NonZero, path.DefaultTolerance)

	for _, opts := range [][]VectorMaskOption{
		nil,
		{},
		{WithFeather(0)},
		{WithFeather(-3)},
		{WithFeather(float32(math.NaN()))},
	} {
		m := NewVectorMask(p, 20, 20, path.NonZero, opts...)
		for i, want := range hard {
			if m.Cov[i] != want {
				t.Fatalf("opts %v pixel %d = %v want hard %v", opts, i, m.Cov[i], want)
			}
		}
	}
}

// TestVectorMaskFeatherShape checks the 1 -> 0.5 -> 0 progression on a fixed
// rectangle and the 0.5 crossing on the boundary
func TestVectorMaskFeatherShape(t *testing.T) {
	p := path.New().Rect(10, 10, 20, 20)
	m := NewVectorMask(p, 30, 30, path.NonZero, WithFeather(2))

	if got := m.Coverage(15, 15); got != 1 {
		t.Errorf("deep interior = %v want 1", got)
	}
	if got := m.Coverage(0, 0); got != 0 {
		t.Errorf("far exterior = %v want 0", got)
	}
	if got, want := m.Coverage(10, 15), float32(0.68359375); math.Abs(float64(got-want)) > 1e-6 {
		t.Errorf("inside band = %v want %v", got, want)
	}
	if got, want := m.Coverage(9, 15), float32(0.31640625); math.Abs(float64(got-want)) > 1e-6 {
		t.Errorf("outside band = %v want %v", got, want)
	}

	// Edge through pixel centers lands on exactly 0.5
	q := path.New().Rect(10.5, 10.5, 20.5, 20.5)
	mq := NewVectorMask(q, 30, 30, path.NonZero, WithFeather(3))
	if got := mq.Coverage(10, 15); got != 0.5 {
		t.Errorf("boundary coverage = %v want 0.5", got)
	}
}

// TestVectorMaskFeatherHole requires a hole to stay fully hidden in its depth
func TestVectorMaskFeatherHole(t *testing.T) {
	p := path.New().Rect(5, 5, 25, 25)
	p.MoveTo(10, 10).LineTo(10, 20).LineTo(20, 20).LineTo(20, 10).Close()
	m := NewVectorMask(p, 30, 30, path.NonZero, WithFeather(1.5))
	if got := m.Coverage(15, 15); got != 0 {
		t.Errorf("hole center = %v want 0", got)
	}
	if got := m.Coverage(7, 15); got != 1 {
		t.Errorf("ring interior = %v want 1", got)
	}
}

// TestFeatheredMaskMultiplies checks the documented mask-multiplication rule
// still holds: the feathered vector mask times another mask is their product
func TestFeatheredMaskMultiplies(t *testing.T) {
	p := path.New().Rect(10, 10, 20, 20)
	soft := NewVectorMask(p, 30, 30, path.NonZero, WithFeather(2))
	half := FuncMask(func(x, y int) float32 { return 0.5 })
	combo := Multi{soft, half}

	for y := 0; y < 30; y++ {
		for x := 0; x < 30; x++ {
			want := soft.Coverage(x, y) * 0.5
			if got := combo.Coverage(x, y); math.Abs(float64(got-want)) > 1e-6 {
				t.Fatalf("(%d,%d): product = %v want %v", x, y, got, want)
			}
		}
	}
	// Outside the vector mask extent the Multi reveals nothing either
	if got := combo.Coverage(100, 100); got != 0 {
		t.Errorf("out of extent = %v want 0", got)
	}
}

// TestFeatheredMaskEmptyAndZeroSize pins stable output for degenerate inputs
func TestFeatheredMaskEmptyAndZeroSize(t *testing.T) {
	m := NewVectorMask(path.New(), 6, 4, path.NonZero, WithFeather(2))
	for y := 0; y < 4; y++ {
		for x := 0; x < 6; x++ {
			if got := m.Coverage(x, y); got != 0 {
				t.Fatalf("empty mask (%d,%d) = %v want 0", x, y, got)
			}
		}
	}

	mz := NewVectorMask(path.New().Rect(0, 0, 2, 2), 0, 0, path.NonZero, WithFeather(2))
	if len(mz.Cov) != 0 {
		t.Errorf("zero-size mask holds %d values, want none", len(mz.Cov))
	}
	if got := mz.Coverage(0, 0); got != 0 {
		t.Errorf("zero-size coverage = %v want 0", got)
	}
}
