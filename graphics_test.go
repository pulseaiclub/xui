package xui

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/graphics"
	"github.com/pulseaiclub/xui/render"
	"github.com/pulseaiclub/xui/screen"
)

// windowImage is a 100×50 gradient.
func windowImage() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 100; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 255 / 99), G: uint8(y * 255 / 49), B: 0x80, A: 255})
		}
	}
	return img
}

// pixelTTY is a fakeTTY with a configurable window pixel size (the ioctl).
type pixelTTY struct {
	*fakeTTY
	xpix, ypix int
}

func (t *pixelTTY) PixelSize() (int, int, error) { return t.xpix, t.ypix, nil }

func newGraphicsXUI(pixelW, pixelH int) *XUI {
	tty := &pixelTTY{fakeTTY: newFakeTTY(), xpix: pixelW, ypix: pixelH}
	return &XUI{
		tty:      tty,
		screen:   screen.NewScreen(80, 24),
		renderer: render.NewRenderer(),
	}
}

func TestNewImagePicksProtocolFromCapabilities(t *testing.T) {
	tests := []struct {
		name string
		caps render.Caps
		want graphics.ProtocolType
	}{
		{"nothing reported", render.Caps{}, graphics.ProtocolHalfblocks},
		{"sixel", render.Caps{Sixel: true}, graphics.ProtocolSixel},
		{"kitty beats sixel", render.Caps{Sixel: true, KittyGraphics: true}, graphics.ProtocolKitty},
		{"iterm2 beats sixel", render.Caps{Sixel: true, Iterm2CellSize: true, Iterm2CellWidth: 7.5, Iterm2CellHeight: 15, Iterm2Scale: 1.3, Iterm2HasScale: true}, graphics.ProtocolIterm2},
		{"WezTerm: no kitty placeholders, iterm2 wins", render.Caps{KittyGraphics: true, Sixel: true, Iterm2CellSize: true, Iterm2CellWidth: 7.5, Iterm2CellHeight: 15, Iterm2Scale: 1.3, Iterm2HasScale: true, XTVersion: "WezTerm 20240203-110809-5046fc22"}, graphics.ProtocolIterm2},
		{"Konsole falls back to halfblocks", render.Caps{KittyGraphics: true, Sixel: true, Iterm2CellSize: true, XTVersion: "Konsole 24.12.3"}, graphics.ProtocolHalfblocks},
	}
	src := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vx := newGraphicsXUI(640, 384) // 80×24 cells at 8×16 px
			vx.caps = tt.caps
			img, err := vx.NewImage(src)
			if err != nil {
				t.Fatal(err)
			}
			if got := img.Protocol(); got != tt.want || vx.ImageProtocol() != tt.want {
				t.Fatalf("protocol = %v (ImageProtocol %v), want %v", got, vx.ImageProtocol(), tt.want)
			}
			switch tt.want {
			case graphics.ProtocolHalfblocks:
				if _, ok := img.(*graphics.HalfBlockImage); !ok {
					t.Fatalf("got %T", img)
				}
			default:
				if _, ok := img.(*graphics.HalfBlockImage); ok {
					t.Fatalf("got %T, want a bitmap protocol", img)
				}
			}
		})
	}
}

func TestNewImageFallsBackToHalfblocksWithoutCellSize(t *testing.T) {
	for _, tty := range []*XUI{newGraphicsXUI(0, 0), newGraphicsXUI(80, 0)} {
		tty.caps = render.Caps{KittyGraphics: true, Sixel: true}
		img, _ := tty.NewImage(image.NewNRGBA(image.Rect(0, 0, 16, 16)))
		if img.Protocol() != graphics.ProtocolHalfblocks {
			t.Fatalf("pixel-addressed protocol without a cell size: %v", img.Protocol())
		}
		// With the terminal reporting the cell size, it is picked up.
		tty.caps.CellWidth, tty.caps.CellHeight = 10, 20
		img, _ = tty.NewImage(image.NewNRGBA(image.Rect(0, 0, 16, 16)))
		if img.Protocol() != graphics.ProtocolKitty {
			t.Fatalf("protocol with a reported cell size: %v", img.Protocol())
		}
	}
}

func TestSetImageProtocolOverridesDetection(t *testing.T) {
	vx := newGraphicsXUI(640, 384)
	vx.caps = render.Caps{KittyGraphics: true, Sixel: true}
	vx.SetImageProtocol(graphics.ProtocolSixel)
	img, _ := vx.NewImage(image.NewNRGBA(image.Rect(0, 0, 16, 16)))
	if img.Protocol() != graphics.ProtocolSixel || vx.ImageProtocol() != graphics.ProtocolSixel {
		t.Fatalf("forced protocol ignored: %v", img.Protocol())
	}
	// Forced halfblocks works without a cell size, as always.
	vx.SetImageProtocol(graphics.ProtocolHalfblocks)
	vx.caps.CellWidth, vx.caps.CellHeight = 0, 0
	if img, _ = vx.NewImage(image.NewNRGBA(image.Rect(0, 0, 16, 16))); img.Protocol() != graphics.ProtocolHalfblocks {
		t.Fatalf("forced halfblocks ignored: %v", img.Protocol())
	}
	// The constructors force a protocol regardless of the terminal.
	if img := vx.NewSixel(image.NewNRGBA(image.Rect(0, 0, 16, 16))); img.Protocol() != graphics.ProtocolSixel {
		t.Fatalf("NewSixel: %v", img.Protocol())
	}
	if img := vx.NewKittyGraphic(image.NewNRGBA(image.Rect(0, 0, 16, 16))); img.Protocol() != graphics.ProtocolKitty {
		t.Fatalf("NewKittyGraphic: %v", img.Protocol())
	}
	if img := vx.NewIterm2Image(image.NewNRGBA(image.Rect(0, 0, 16, 16))); img.Protocol() != graphics.ProtocolIterm2 {
		t.Fatalf("NewIterm2Image: %v", img.Protocol())
	}
	if img := vx.NewHalfBlockImage(image.NewNRGBA(image.Rect(0, 0, 16, 16))); img.Protocol() != graphics.ProtocolHalfblocks {
		t.Fatalf("NewHalfBlockImage: %v", img.Protocol())
	}
}

func TestCellPixelSizeSourcesInOrder(t *testing.T) {
	vx := newGraphicsXUI(640, 384)
	if w, h := vx.CellPixelSize(); w != 8 || h != 16 {
		t.Fatalf("ioctl size: %dx%d, want 8x16", w, h)
	}
	// The terminal's report wins over the ioctl.
	vx.caps.CellWidth, vx.caps.CellHeight = 10, 21
	if w, h := vx.CellPixelSize(); w != 10 || h != 21 {
		t.Fatalf("CSI 16 t size: %dx%d, want 10x21", w, h)
	}
	// iTerm2 settles its size from ReportCellSize.
	vx.caps = render.Caps{Iterm2CellSize: true, Iterm2CellWidth: 8, Iterm2CellHeight: 17, Iterm2Scale: 2, Iterm2HasScale: true}
	if w, h := vx.CellPixelSize(); w != 16 || h != 34 {
		t.Fatalf("iTerm2 size: %dx%d, want 16x34", w, h)
	}
	// The override wins over everything.
	vx.SetCellPixelSize(12, 24)
	if w, h := vx.CellPixelSize(); w != 12 || h != 24 {
		t.Fatalf("override: %dx%d, want 12x24", w, h)
	}
	vx.SetCellPixelSize(0, 0)
	if w, _ := vx.CellPixelSize(); w != 16 {
		t.Fatalf("override not cleared: %d", w)
	}
	// Nothing known: zero, and the engine then renders halfblocks.
	vx.caps = render.Caps{}
	vx.tty = &pixelTTY{fakeTTY: newFakeTTY()}
	if w, h := vx.CellPixelSize(); w != 0 || h != 0 {
		t.Fatalf("unknown size: %dx%d", w, h)
	}
}

func TestImageBackgroundReachesTheEngine(t *testing.T) {
	vx := newGraphicsXUI(640, 384)
	if bg := vx.ImageBackground(); bg.A != 0 {
		t.Fatalf("default background %v, want transparent", bg)
	}
	vx.SetImageBackground(color.NRGBA{R: 0x1c, G: 0x1c, B: 0x1c, A: 0xff})
	if bg := vx.ImageBackground(); bg != (color.NRGBA{R: 0x1c, G: 0x1c, B: 0x1c, A: 0xff}) {
		t.Fatalf("background %v", bg)
	}
}

// End to end through the engine: a kitty image is transmitted ahead of the
// frame and its placeholders are painted as cells with their exact id color,
// whatever the color level; the next frame sends nothing.
func TestRenderKittyImageThroughTheEngine(t *testing.T) {
	tty := &syncCapabilityTTY{fakeTTY: newFakeTTY()}
	vx := &XUI{
		tty:      tty,
		screen:   screen.NewScreen(40, 10),
		renderer: render.NewRenderer(),
		caps:     render.Caps{ColorLevel: cell.ColorBasic},
	}
	vx.renderer.UpdateCaps(vx.caps)
	vx.SetCellPixelSize(8, 16)
	img := vx.NewKittyGraphic(windowImage())
	img.Resize(10, 5)
	if w, h := img.CellSize(); w != 10 || h != 3 {
		t.Fatalf("cell size %dx%d", w, h)
	}
	draw := func() {
		win := vx.Window()
		win.Clear()
		win.Print(0, 6, "below", cell.Style{})
		img.Draw(win.Child(2, 1, 30, 4))
		if err := vx.Render(); err != nil {
			t.Fatal(err)
		}
	}
	draw()
	frame := tty.output.String()
	if !strings.Contains(frame, "\x1b_Gq=2,i=1,a=T,U=1,f=100,c=10,r=3,m=0;") {
		t.Fatalf("no transmission before the frame: %q", frame[:min(len(frame), 200)])
	}
	// Sync output was not detected, so no wrapper; the frame resets SGR, hides the cursor, paints.
	if !strings.Contains(frame, "\x1b[38;2;0;0;1m\U0010eeee") {
		t.Fatalf("placeholder missing or downgraded: %q", frame)
	}
	if !strings.Contains(frame, "below") {
		t.Fatalf("text next to the image missing: %q", frame)
	}
	tty.output.Reset()
	draw()
	if out := tty.output.String(); out != "\x1b[m\x1b[?25l\x1b[?25l" {
		t.Fatalf("an unchanged frame must only send its wrapper, got %q", out)
	}
}
