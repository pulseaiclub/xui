package xui

import (
	"image"
	"image/color"

	"github.com/pulseaiclub/xui/graphics"
)

// imageCapabilities maps the probed capabilities onto the graphics picker's
// view of the terminal. The caller holds mu.
func (vx *XUI) imageCapabilities() graphics.Capabilities {
	caps := vx.caps
	c := graphics.Capabilities{
		Kitty:             caps.KittyGraphics,
		Sixel:             caps.Sixel,
		Iterm2:            caps.Iterm2,
		RectangularOps:    caps.RectangularOps,
		Tmux:              vx.caps.Tmux && !vx.opts.DisableTmuxPassthrough,
		XTVersion:         caps.XTVersion,
		HasCellSize:       caps.CellWidth > 0 && caps.CellHeight > 0,
		HasIterm2CellSize: caps.Iterm2CellSize,
		Iterm2CellSize: graphics.Iterm2CellSize{
			Width:    caps.Iterm2CellWidth,
			Height:   caps.Iterm2CellHeight,
			Scale:    caps.Iterm2Scale,
			HasScale: caps.Iterm2HasScale,
		},
		HasBackground: caps.HasBackground,
		Background:    color.NRGBA{R: caps.Background.R, G: caps.Background.G, B: caps.Background.B, A: 0xff},
	}
	if c.HasCellSize {
		c.CellSize = graphics.FontSize{Width: caps.CellWidth, Height: caps.CellHeight}
	}
	return c
}

// ImageProtocol returns the protocol NewImage picks for this terminal, or
// the one forced with SetImageProtocol.
func (vx *XUI) ImageProtocol() graphics.ProtocolType {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	return vx.imageProtocolLocked()
}

func (vx *XUI) imageProtocolLocked() graphics.ProtocolType {
	if vx.imageProtocolForced {
		return vx.imageProtocol
	}
	proto, _ := vx.imageCapabilities().SelectProtocol()
	return proto
}

// SetImageProtocol forces the protocol NewImage renders with, instead of the
// one picked from the terminal's capabilities. Pixel-addressed protocols
// (kitty, iTerm2, sixel) still need a cell size; without one, NewImage falls
// back to halfblocks. Passing the zero value ProtocolHalfblocks forces
// halfblocks.
func (vx *XUI) SetImageProtocol(p graphics.ProtocolType) {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	vx.imageProtocol, vx.imageProtocolForced = p, true
}

// SetCellPixelSize forces the cell size in pixels that images are scaled
// for, instead of the one reported by the terminal. (0, 0) returns to
// detection: CSI 16 t, iTerm2 ReportCellSize, then the TTY pixel size.
func (vx *XUI) SetCellPixelSize(w, h int) {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	vx.cellW, vx.cellH = w, h
}

// SetImageBackground sets the color transparent pixels are composited onto
// when an image is resized, and that pads an image to whole cells. With
// none, images keep their alpha; sixel only has binary transparency, so
// there a background matching the app's is what makes PNG alpha look right.
func (vx *XUI) SetImageBackground(c color.NRGBA) {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	vx.imageBackground, vx.hasImageBackground = c, true
}

// SetKittyAlternateIDs makes kitty images that NewImage creates upload a
// re-encoded image under an alternate id, so the displayed one is not
// dropped while the replacement is transmitted. See graphics.KittyOptions.
func (vx *XUI) SetKittyAlternateIDs(alternate bool) {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	vx.kittyOpts.AlternateIDs = alternate
}

// KittyOptions implements graphics.Engine.
func (vx *XUI) KittyOptions() graphics.KittyOptions {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	return vx.kittyOpts
}

// ImageBackground implements graphics.Engine.
func (vx *XUI) ImageBackground() color.NRGBA {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	if !vx.hasImageBackground {
		return color.NRGBA{}
	}
	return vx.imageBackground
}

// Tmux implements graphics.Engine: whether image escapes must be wrapped in
// tmux's passthrough.
func (vx *XUI) Tmux() bool {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	return vx.caps.Tmux && !vx.opts.DisableTmuxPassthrough
}

// NewImage creates an image using the best renderer the terminal supports
// (see ImageProtocol): kitty graphics, iTerm2, sixel, or half-block cells.
// The half-block fallback works everywhere; the pixel-addressed protocols
// require a known cell size and fall back to halfblocks without one.
func (vx *XUI) NewImage(img image.Image) (graphics.Image, error) {
	switch vx.ImageProtocol() {
	case graphics.ProtocolKitty:
		if w, h := vx.CellPixelSize(); w > 0 && h > 0 {
			return graphics.NewKittyImage(vx, img), nil
		}
	case graphics.ProtocolIterm2:
		if w, h := vx.CellPixelSize(); w > 0 && h > 0 {
			return graphics.NewIterm2Image(vx, img), nil
		}
	case graphics.ProtocolSixel:
		if w, h := vx.CellPixelSize(); w > 0 && h > 0 {
			return graphics.NewSixel(vx, img), nil
		}
	}
	return graphics.NewHalfBlockImage(img), nil
}

// NewKittyGraphic forces the kitty graphics protocol renderer.
func (vx *XUI) NewKittyGraphic(img image.Image) *graphics.KittyImage {
	return graphics.NewKittyImage(vx, img)
}

// NewIterm2Image forces the iTerm2 inline-image protocol renderer.
func (vx *XUI) NewIterm2Image(img image.Image) *graphics.Iterm2Image {
	return graphics.NewIterm2Image(vx, img)
}

// NewSixel forces the sixel renderer.
func (vx *XUI) NewSixel(img image.Image) *graphics.Sixel {
	return graphics.NewSixel(vx, img)
}

// NewHalfBlockImage forces the half-block cell renderer.
func (vx *XUI) NewHalfBlockImage(img image.Image) *graphics.HalfBlockImage {
	return graphics.NewHalfBlockImage(img)
}

// RemoveImage drops all queued placements for img so it vanishes on the next
// Render without another Draw call (the image stays uploaded until Destroy).
// It applies to the bitmap protocols (sixel, iTerm2); kitty and half-block
// images are cells, so they vanish when the app stops drawing them.
func (vx *XUI) RemoveImage(img graphics.Image) {
	id, ok := graphics.ID(img)
	if !ok {
		return
	}
	next := vx.graphicsNext[:0]
	for _, p := range vx.graphicsNext {
		if p.ID != id {
			next = append(next, p)
		}
	}
	vx.graphicsNext = next
}

// NextGraphicID hands out image ids. Locked: NewImage may be called from a
// non-UI goroutine (e.g. after an async decode), and a duplicate kitty id
// would silently replace a previously uploaded image in the terminal store.
func (vx *XUI) NextGraphicID() uint64 {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	vx.graphicsID++
	return vx.graphicsID
}

// AddPlacement queues an image placement for the next Render.
func (vx *XUI) AddPlacement(p *graphics.Placement) {
	vx.graphicsNext = append(vx.graphicsNext, p)
}

// WriteControl writes a control sequence straight to the TTY.
func (vx *XUI) WriteControl(s string) {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	_, _ = vx.tty.Write([]byte(s))
}
