// Command image renders a picture with the terminal's best graphics protocol
// and shows what was detected, to check image support across terminals.
//
//	xui/cmd/image [file.png|jpg|gif]
//
// Without a file it draws a generated test pattern. Keys:
//
//	p     cycle the protocol: halfblocks → sixel → kitty → iTerm2
//	m     cycle the resize mode: fit → scale → crop
//	f     toggle the resampling filter: nearest ↔ triangle
//	+ -   grow / shrink the picture by 4 columns
//	a     toggle kitty alternate ids (new pictures only)
//	q     quit
package main

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"time"

	"github.com/pulseaiclub/xui"
)

func main() {
	src, err := loadPicture(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "image:", err)
		os.Exit(1)
	}

	vx, err := xui.New(xui.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, "image:", err)
		os.Exit(1)
	}
	defer vx.Close()
	if err := vx.EnterAltScreen(); err != nil {
		panic(err)
	}
	loop := xui.NewLoop(vx)
	loop.Start()
	defer loop.Stop()
	vx.NotifyWinsize(loop)
	vx.QueryTerminal(time.Second)

	proto := vx.ImageProtocol()
	mode, filter, cols := xui.ResizeFit, xui.FilterNearest, 60
	alternate := false
	pic, _ := vx.NewImage(src)

	draw := func() {
		win := vx.Window()
		w, h := win.Size()
		win.Clear()
		cw, ch := w-4, h-4
		pw, ph := vx.CellPixelSize()
		win.Print(2, 1, fmt.Sprintf("protocol %v   cell %dx%d px   tmux %t   %s   mode %v filter %v cols %d",
			pic.Protocol(), pw, ph, vx.Tmux(), version(vx), modeName(mode), filterName(filter), cols), style(0x7a, 0xaa, 0xf7))
		win.Print(2, 2, "p protocol · m mode · f filter · +/- size · a alternate ids · q quit", style(0x88, 0x88, 0x88))
		cols = min(cols, cw)
		pic.ResizeTo(xui.ResizeOptions{Mode: mode, Filter: filter}, cols, ch)
		iw, ih := pic.CellSize()
		pic.Draw(win.Child(2+(cw-iw)/2, 3+(ch-ih)/2, iw, ih))
		if err := vx.Render(); err != nil {
			panic(err)
		}
	}
	draw()

	for {
		switch e := loop.NextEvent().(type) {
		case xui.KeyEvent:
			if e.CtrlC() || e.Matches(xui.KeyRune, 'q', 0) {
				return
			}
			switch {
			case e.Matches(xui.KeyRune, 'p', 0):
				vx.SetImageProtocol(proto.Next())
				pic.Destroy()
				pic, _ = vx.NewImage(src)
				proto = pic.Protocol()
			case e.Matches(xui.KeyRune, 'm', 0):
				mode = xui.ResizeMode((int(mode) + 1) % 3)
			case e.Matches(xui.KeyRune, 'f', 0):
				if filter == xui.FilterNearest {
					filter = xui.FilterTriangle
				} else {
					filter = xui.FilterNearest
				}
			case e.Matches(xui.KeyRune, '+', 0), e.Matches(xui.KeyRune, '=', 0):
				cols += 4
			case e.Matches(xui.KeyRune, '-', 0):
				cols = max(cols-4, 4)
			case e.Matches(xui.KeyRune, 'a', 0):
				alternate = !alternate
				vx.SetKittyAlternateIDs(alternate)
			default:
				continue
			}
			draw()
		case xui.ResizeEvent:
			vx.Resize(e.Cols, e.Rows)
			draw()
		}
	}
}

func style(r, g, b uint8) xui.Style {
	return xui.Style{Fg: xui.RGBColor(r, g, b)}
}

func version(vx *xui.XUI) string {
	if v := vx.Caps().XTVersion; v != "" {
		return v
	}
	return "XTVERSION unknown"
}

func modeName(m xui.ResizeMode) string {
	switch m {
	case xui.ResizeScale:
		return "scale"
	case xui.ResizeCrop:
		return "crop"
	default:
		return "fit"
	}
}

func filterName(f xui.Filter) string {
	if f == xui.FilterTriangle {
		return "triangle"
	}
	return "nearest"
}

func loadPicture(args []string) (image.Image, error) {
	if len(args) > 0 {
		f, err := os.Open(args[0])
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return xui.DecodeImage(f)
	}
	return pattern(), nil
}

// pattern is a 320×200 test picture: a color gradient, a circle, diagonal
// lines, transparency and a checkerboard, to judge scaling and color.
func pattern() image.Image {
	const w, h = 320, 200
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{
				R: uint8(x * 255 / (w - 1)),
				G: uint8(y * 255 / (h - 1)),
				B: uint8((x + y) * 255 / (w + h - 2)),
				A: 255,
			}
			dx, dy := x-w/2, y-h/2
			switch {
			case (x/16+y/16)%2 == 0 && y < 40:
				c = color.NRGBA{A: 255} // checkerboard, top
			case dx*dx+dy*dy < 40*40:
				c = color.NRGBA{A: 96} // translucent disc
			case x == y || x == y+1:
				c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}
