package graphics

import (
	"image"
	"image/color"
	"image/draw"
	"math"
)

// ResizeMode selects how an image is fitted into a cell area.
type ResizeMode int

const (
	// ResizeFit scales the image down to fit the area, keeping its aspect
	// ratio. An image that already fits keeps its pixel size: no upscaling.
	ResizeFit ResizeMode = iota
	// ResizeScale is ResizeFit with upscaling: the image fills the area on
	// its larger axis, keeping its aspect ratio.
	ResizeScale
	// ResizeCrop cuts the image down to the area without scaling. Pixels
	// beyond the area are clipped from the bottom and right, or from the top
	// and left with CropOptions.
	ResizeCrop
)

// Filter is the resampling filter used when an image is scaled.
type Filter int

const (
	// FilterNearest picks the closest source pixel. Fastest, and keeps
	// pixel art crisp; downscaling aliases.
	FilterNearest Filter = iota
	// FilterTriangle is a bilinear (tent) filter whose kernel widens with
	// the scale factor, so downscaling averages the pixels it skips instead
	// of dropping them.
	FilterTriangle
)

// CropOptions selects which sides are clipped by ResizeCrop.
type CropOptions struct {
	ClipTop  bool
	ClipLeft bool
}

// ResizeOptions controls how an image is fitted into a cell area.
type ResizeOptions struct {
	Mode   ResizeMode
	Filter Filter
	Crop   CropOptions
}

// DefaultResizeOptions is what Resize uses: fit without upscaling, nearest.
var DefaultResizeOptions = ResizeOptions{Mode: ResizeFit, Filter: FilterNearest}

// resizePlan is what planResize decided for one resize.
type resizePlan struct {
	// crop is the part of the source that is used.
	crop image.Rectangle
	// scaled is the pixel size the crop is resampled to.
	scaled image.Point
	// size is the final pixel size: whole cells, with the scaled image at
	// the top-left and the rest padded.
	size image.Point
	// cells is the image's extent in cells, size / font.
	cells image.Point
}

// planResize decides how img fits into a cols×rows cell area at font.
//
// The result is always an exact multiple of the cell size: the image is
// padded to whole cells (with the background) rather than left at a
// fractional cell size. Kitty scales an image to the cells its placeholders
// cover, sixel and iTerm2 reserve whole cells, so a fractional size would
// distort the image or spill into the next cell.
func planResize(imgW, imgH, cols, rows int, font FontSize, opts ResizeOptions) resizePlan {
	areaW, areaH := cols*font.Width, rows*font.Height
	w, h, x0, y0 := imgW, imgH, 0, 0
	switch opts.Mode {
	case ResizeCrop:
		w, h = min(imgW, areaW), min(imgH, areaH)
		if opts.Crop.ClipLeft {
			x0 = imgW - w
		}
		if opts.Crop.ClipTop {
			y0 = imgH - h
		}
	case ResizeScale:
		w, h = fitProportionally(imgW, imgH, areaW, areaH)
	default:
		w, h = fitProportionally(imgW, imgH, min(areaW, imgW), min(areaH, imgH))
	}
	cells := image.Point{X: ceilDiv(w, font.Width), Y: ceilDiv(h, font.Height)}
	return resizePlan{
		crop:   image.Rect(x0, y0, x0+w, y0+h),
		scaled: image.Pt(w, h),
		size:   image.Pt(cells.X*font.Width, cells.Y*font.Height),
		cells:  cells,
	}
}

// fitProportionally scales width×height to fit inside nwidth×nheight,
// keeping the aspect ratio: the smaller ratio wins, so the result touches
// the bound on one axis and leaves room on the other.
func fitProportionally(width, height, nwidth, nheight int) (int, int) {
	ratio := math.Min(float64(nwidth)/float64(width), float64(nheight)/float64(height))
	return max(int(math.Round(float64(width)*ratio)), 1), max(int(math.Round(float64(height)*ratio)), 1)
}

// naturalCells is the extent of a width×height pixel image in cells at font,
// without any resizing.
func naturalCells(width, height int, font FontSize) image.Point {
	return image.Point{X: ceilDiv(width, font.Width), Y: ceilDiv(height, font.Height)}
}

func ceilDiv(a, b int) int {
	return (a + b - 1) / b
}

// resizeForCells scales img into a cols×rows cell area at font as planResize
// decides, composites it onto bg and pads it to whole cells. It returns the
// pixels and the image's size in cells.
func resizeForCells(img image.Image, cols, rows int, font FontSize, opts ResizeOptions, bg color.NRGBA) (*image.NRGBA, image.Point) {
	sb := img.Bounds()
	plan := planResize(sb.Dx(), sb.Dy(), cols, rows, font, opts)
	// The crop is relative to the image's top-left; sub-images (a cropped
	// view of a larger picture) have a non-zero bounds minimum.
	scaled := resample(img, plan.crop.Add(sb.Min), plan.scaled.X, plan.scaled.Y, opts.Filter)
	out := image.NewNRGBA(image.Rect(0, 0, plan.size.X, plan.size.Y))
	fillNRGBA(out, bg)
	draw.Draw(out, scaled.Bounds(), scaled, image.Pt(0, 0), draw.Over)
	return out, plan.cells
}

func fillNRGBA(dst *image.NRGBA, c color.NRGBA) {
	if c.A == 0 {
		return // a fresh NRGBA image is already transparent
	}
	draw.Draw(dst, dst.Bounds(), image.NewUniform(c), image.Pt(0, 0), draw.Src)
}

// resample scales the region of src to exactly w×h pixels.
func resample(src image.Image, region image.Rectangle, w, h int, f Filter) *image.NRGBA {
	if w < 1 || h < 1 || region.Empty() {
		return image.NewNRGBA(image.Rect(0, 0, max(w, 1), max(h, 1)))
	}
	if f == FilterNearest {
		return resampleNearest(src, region, w, h)
	}
	return resampleTriangle(src, region, w, h)
}

func resampleNearest(src image.Image, region image.Rectangle, w, h int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	sw, sh := region.Dx(), region.Dy()
	for y := 0; y < h; y++ {
		sy := region.Min.Y + (2*y+1)*sh/(2*h)
		for x := 0; x < w; x++ {
			sx := region.Min.X + (2*x+1)*sw/(2*w)
			out.SetNRGBA(x, y, color.NRGBAModel.Convert(src.At(sx, sy)).(color.NRGBA))
		}
	}
	return out
}

// contributor is one source sample of a destination sample, with its weight.
type contributor struct {
	i int
	w float64
}

// contributors precomputes, for every destination index along an axis with
// "in" source samples, the source samples that contribute and their weights.
//
// The tent kernel has support 1 in source units; when downscaling it is
// widened by the scale factor so every source pixel contributes to some
// destination pixel (a box average, smoothed), instead of being skipped.
func contributors(in, out int) [][]contributor {
	scale := float64(in) / float64(out)
	kernel := math.Max(scale, 1)
	lists := make([][]contributor, out)
	for x := 0; x < out; x++ {
		center := (float64(x) + 0.5) * scale
		start := int(math.Ceil(center - kernel - 0.5))
		end := int(math.Floor(center + kernel - 0.5))
		list := make([]contributor, 0, end-start+1)
		var sum float64
		for i := start; i <= end; i++ {
			t := math.Abs((float64(i) + 0.5 - center) / kernel)
			if t >= 1 {
				continue
			}
			weight := 1 - t
			sum += weight
			// Clamp instead of clipping: the edge pixel stands in for the
			// samples beyond it, which keeps the weights normalized and the
			// edges from darkening.
			list = append(list, contributor{i: min(max(i, 0), in-1), w: weight})
		}
		if sum == 0 {
			list = append(list, contributor{i: min(x*in/out, in-1), w: 1})
			sum = 1
		}
		for j := range list {
			list[j].w /= sum
		}
		lists[x] = list
	}
	return lists
}

// resampleTriangle scales region to w×h with a separable tent filter: a
// horizontal pass into a premultiplied float buffer, then a vertical pass.
// Weights apply to premultiplied alpha, so transparent pixels do not bleed
// their hidden color into the edges.
func resampleTriangle(src image.Image, region image.Rectangle, w, h int) *image.NRGBA {
	sw, sh := region.Dx(), region.Dy()
	xk := contributors(sw, w)
	yk := contributors(sh, h)

	// Horizontal pass: one row of w premultiplied samples per source row.
	tmp := make([]float64, sh*w*4)
	for sy := 0; sy < sh; sy++ {
		row := tmp[sy*w*4:]
		for x := 0; x < w; x++ {
			var r, g, b, a float64
			for _, c := range xk[x] {
				pr, pg, pb, pa := src.At(region.Min.X+c.i, region.Min.Y+sy).RGBA()
				r += float64(pr) * c.w
				g += float64(pg) * c.w
				b += float64(pb) * c.w
				a += float64(pa) * c.w
			}
			row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = r, g, b, a
		}
	}

	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	const max16 = float64(0xffff)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var r, g, b, a float64
			for _, c := range yk[y] {
				sample := tmp[(c.i*w+x)*4:]
				r += sample[0] * c.w
				g += sample[1] * c.w
				b += sample[2] * c.w
				a += sample[3] * c.w
			}
			pix := color.NRGBA{A: uint8(clamp01(a/max16)*255 + 0.5)}
			if a > 0 {
				// Un-premultiply.
				pix.R = uint8(clamp01(r/a)*255 + 0.5)
				pix.G = uint8(clamp01(g/a)*255 + 0.5)
				pix.B = uint8(clamp01(b/a)*255 + 0.5)
			}
			out.SetNRGBA(x, y, pix)
		}
	}
	return out
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
