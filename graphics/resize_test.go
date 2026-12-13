package graphics

import (
	"image"
	"image/color"
	"testing"
)

func solid(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestPlanResize(t *testing.T) {
	font := FontSize{Width: 8, Height: 16}
	tests := []struct {
		name       string
		imgW, imgH int
		cols, rows int
		opts       ResizeOptions
		scaled     image.Point // resampled pixel size
		cells      image.Point // extent in cells
		size       image.Point // final pixels: whole cells
		cropMin    image.Point
	}{
		// Fits already: untouched, rounded up to the cells it covers.
		{"fit small image stays", 16, 16, 10, 10, DefaultResizeOptions, image.Pt(16, 16), image.Pt(2, 1), image.Pt(16, 16), image.Pt(0, 0)},
		{"fit odd size rounds up to whole cells", 17, 17, 10, 10, DefaultResizeOptions, image.Pt(17, 17), image.Pt(3, 2), image.Pt(24, 32), image.Pt(0, 0)},
		// 100×50 px → 13×4 cells; into 10×10 cells it shrinks by 0.8.
		{"fit shrinks by the smaller ratio", 100, 50, 10, 10, DefaultResizeOptions, image.Pt(80, 40), image.Pt(10, 3), image.Pt(80, 48), image.Pt(0, 0)},
		{"fit limited by height", 50, 200, 10, 10, DefaultResizeOptions, image.Pt(40, 160), image.Pt(5, 10), image.Pt(40, 160), image.Pt(0, 0)},
		{"fit into 4×4 cells", 100, 50, 4, 4, DefaultResizeOptions, image.Pt(32, 16), image.Pt(4, 1), image.Pt(32, 16), image.Pt(0, 0)},
		{"fit into 4×4 cells tall", 50, 100, 4, 4, DefaultResizeOptions, image.Pt(32, 64), image.Pt(4, 4), image.Pt(32, 64), image.Pt(0, 0)},
		// Scale fills the area, upscaling included.
		{"scale upscales a small image", 16, 16, 10, 10, ResizeOptions{Mode: ResizeScale}, image.Pt(80, 80), image.Pt(10, 5), image.Pt(80, 80), image.Pt(0, 0)},
		{"scale keeps aspect", 100, 50, 10, 10, ResizeOptions{Mode: ResizeScale}, image.Pt(80, 40), image.Pt(10, 3), image.Pt(80, 48), image.Pt(0, 0)},
		// Crop cuts without scaling.
		{"crop clips bottom right", 100, 50, 4, 2, ResizeOptions{Mode: ResizeCrop}, image.Pt(32, 32), image.Pt(4, 2), image.Pt(32, 32), image.Pt(0, 0)},
		{"crop clips top left", 100, 50, 4, 2, ResizeOptions{Mode: ResizeCrop, Crop: CropOptions{ClipTop: true, ClipLeft: true}}, image.Pt(32, 32), image.Pt(4, 2), image.Pt(32, 32), image.Pt(68, 18)},
		{"crop keeps a small image", 16, 8, 4, 2, ResizeOptions{Mode: ResizeCrop}, image.Pt(16, 8), image.Pt(2, 1), image.Pt(16, 16), image.Pt(0, 0)},
		{"crop left only", 20, 8, 2, 1, ResizeOptions{Mode: ResizeCrop, Crop: CropOptions{ClipLeft: true}}, image.Pt(16, 8), image.Pt(2, 1), image.Pt(16, 16), image.Pt(4, 0)},
	}
	for _, tt := range tests {
		got := planResize(tt.imgW, tt.imgH, tt.cols, tt.rows, font, tt.opts)
		if !tt.cropMin.Eq(got.crop.Min) || !tt.scaled.Eq(got.scaled) || !tt.cells.Eq(got.cells) || !tt.size.Eq(got.size) {
			t.Errorf("%s: planResize() = crop%v scaled%v cells%v size%v, want crop%v scaled%v cells%v size%v",
				tt.name, got.crop, got.scaled, got.cells, got.size, image.Rect(tt.cropMin.X, tt.cropMin.Y, tt.cropMin.X+tt.scaled.X, tt.cropMin.Y+tt.scaled.Y), tt.scaled, tt.cells, tt.size)
		}
	}
}

func TestResizeForCellsPadsToWholeCellsWithBackground(t *testing.T) {
	// 17×17 px red at 8×16 px cells → 3×2 cells = 24×32 px: red on top, bg below and right.
	src := solid(17, 17, color.NRGBA{R: 255, A: 255})
	bg := color.NRGBA{G: 255, A: 255}
	out, cells := resizeForCells(src, 10, 10, FontSize{Width: 8, Height: 16}, DefaultResizeOptions, bg)
	if cells != (image.Point{X: 3, Y: 2}) || out.Bounds().Size() != (image.Point{X: 24, Y: 32}) {
		t.Fatalf("cells %v size %v", cells, out.Bounds().Size())
	}
	if c := out.NRGBAAt(0, 0); c != (color.NRGBA{R: 255, A: 255}) {
		t.Fatalf("pixel (0,0) = %v, want red", c)
	}
	for _, p := range []image.Point{{17, 0}, {0, 17}, {23, 31}} {
		if c := out.NRGBAAt(p.X, p.Y); c != bg {
			t.Fatalf("pixel %v = %v, want the background %v", p, c, bg)
		}
	}
}

func TestResizeForCellsCompositesTransparencyOntoBackground(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 16))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 0})   // hidden red
	src.SetNRGBA(1, 0, color.NRGBA{R: 255, A: 128}) // half red
	bg := color.NRGBA{B: 255, A: 255}
	out, _ := resizeForCells(src, 1, 1, FontSize{Width: 8, Height: 16}, DefaultResizeOptions, bg)
	if c := out.NRGBAAt(0, 0); c != bg {
		t.Fatalf("transparent pixel = %v, want the background", c)
	}
	if c := out.NRGBAAt(1, 0); c.R < 127 || c.R > 129 || c.B < 126 || c.B > 129 || c.A != 255 {
		t.Fatalf("half-transparent pixel = %v, want red/blue blend", c)
	}
	// Without a background the alpha is kept as is.
	out, _ = resizeForCells(src, 1, 1, FontSize{Width: 8, Height: 16}, DefaultResizeOptions, color.NRGBA{})
	if c := out.NRGBAAt(0, 0); c.A != 0 {
		t.Fatalf("transparent pixel = %v, want kept transparent", c)
	}
	if c := out.NRGBAAt(1, 0); c.A != 128 {
		t.Fatalf("half-transparent pixel = %v, want alpha kept", c)
	}
}

func TestResizeForCellsSubImageBounds(t *testing.T) {
	// The right half of a 2×1 image is blue; cropping a sub-image must not
	// read the left half.
	src := solid(2, 1, color.NRGBA{R: 255, A: 255})
	src.SetNRGBA(1, 0, color.NRGBA{B: 255, A: 255})
	sub := image.Image(src.SubImage(image.Rect(1, 0, 2, 1)).(*image.NRGBA))
	out, cells := resizeForCells(sub, 1, 1, FontSize{Width: 1, Height: 1}, DefaultResizeOptions, color.NRGBA{})
	if cells != (image.Point{X: 1, Y: 1}) {
		t.Fatalf("cells %v", cells)
	}
	if c := out.NRGBAAt(0, 0); c != (color.NRGBA{B: 255, A: 255}) {
		t.Fatalf("pixel = %v, want blue from the sub-image", c)
	}
}

func TestResampleNearest(t *testing.T) {
	src := solid(2, 1, color.NRGBA{A: 255})
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	src.SetNRGBA(1, 0, color.NRGBA{B: 255, A: 255})
	out := resample(src, src.Bounds(), 4, 2, FilterNearest)
	// Center mapping: x∈{0,1}→source 0, x∈{2,3}→source 1; both rows → row 0.
	for x, want := range []color.NRGBA{{R: 255, A: 255}, {R: 255, A: 255}, {B: 255, A: 255}, {B: 255, A: 255}} {
		for y := range 2 {
			if c := out.NRGBAAt(x, y); c != want {
				t.Fatalf("(%d,%d) = %v, want %v", x, y, c, want)
			}
		}
	}
}

func TestResampleTriangleAveragesWhenDownscaling(t *testing.T) {
	// 2×2 → 1×1: black, red, green, blue average to a dark gray with full alpha.
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{A: 255})
	src.SetNRGBA(1, 0, color.NRGBA{R: 255, A: 255})
	src.SetNRGBA(0, 1, color.NRGBA{G: 255, A: 255})
	src.SetNRGBA(1, 1, color.NRGBA{B: 255, A: 255})
	out := resample(src, src.Bounds(), 1, 1, FilterTriangle)
	if c := out.NRGBAAt(0, 0); c.R < 63 || c.R > 64 || c.G < 63 || c.G > 64 || c.B < 63 || c.B > 64 || c.A != 255 {
		t.Fatalf("average = %v, want (64,64,64,255)", c)
	}
}

func TestResampleTriangleUpscaleInterpolates(t *testing.T) {
	// 2×1 black→white to 4×1: a tent filter gives 0, ¼, ¾, 1 of the range.
	src := solid(2, 1, color.NRGBA{A: 255})
	src.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	out := resample(src, src.Bounds(), 4, 1, FilterTriangle)
	var prev uint8
	for x := 0; x < 4; x++ {
		v := out.NRGBAAt(x, 0).R
		if v < prev || out.NRGBAAt(x, 0).A != 255 {
			t.Fatalf("x=%d: %v not monotonic from %v", x, out.NRGBAAt(x, 0), prev)
		}
		prev = v
	}
	if first, last := out.NRGBAAt(0, 0).R, out.NRGBAAt(3, 0).R; first > 20 || last < 235 {
		t.Fatalf("edges = %d..%d, want close to 0..255", first, last)
	}
}

func TestResampleTriangleDoesNotBleedTransparentColors(t *testing.T) {
	// A fully transparent red next to opaque green: the red must not tint
	// the blend, which premultiplied weights guarantee.
	src := solid(2, 1, color.NRGBA{R: 255, A: 0})
	src.SetNRGBA(1, 0, color.NRGBA{G: 255, A: 255})
	out := resample(src, src.Bounds(), 1, 1, FilterTriangle)
	if c := out.NRGBAAt(0, 0); c.R != 0 || c.G != 255 || c.A != 128 {
		t.Fatalf("blend = %v, want pure green at half alpha", c)
	}
}

func TestContributorsWeightsSumToOne(t *testing.T) {
	for _, c := range [][2]int{{100, 10}, {1, 5}, {5, 1}, {3, 3}, {7, 2}, {2, 7}, {1, 1}} {
		for x, list := range contributors(c[0], c[1]) {
			var sum float64
			for _, k := range list {
				sum += k.w
				if k.i < 0 || k.i >= c[0] {
					t.Fatalf("in=%d out=%d x=%d: source index %d out of range", c[0], c[1], x, k.i)
				}
			}
			if sum < 0.999 || sum > 1.001 {
				t.Fatalf("in=%d out=%d x=%d: weights sum to %v", c[0], c[1], x, sum)
			}
		}
	}
}

func TestResampleDegenerate(t *testing.T) {
	src := solid(4, 4, color.NRGBA{A: 255})
	for _, f := range []Filter{FilterNearest, FilterTriangle} {
		if out := resample(src, src.Bounds(), 0, 0, f); out.Bounds() != image.Rect(0, 0, 1, 1) {
			t.Fatalf("filter %d: %v", f, out.Bounds())
		}
	}
}

func TestNaturalCells(t *testing.T) {
	font := FontSize{Width: 8, Height: 16}
	if got := naturalCells(100, 50, font); got != (image.Point{X: 13, Y: 4}) {
		t.Fatalf("naturalCells(100,50) = %v", got)
	}
	if got := naturalCells(16, 16, font); got != (image.Point{X: 2, Y: 1}) {
		t.Fatalf("naturalCells(16,16) = %v", got)
	}
}
