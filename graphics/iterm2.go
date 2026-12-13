package graphics

import (
	"encoding/base64"
	"strconv"

	"github.com/pulseaiclub/xui/screen"
)

// Iterm2Image renders via the iTerm2 inline-image protocol (OSC 1337 File),
// which iTerm2, WezTerm, mintty, Konsole, VS Code and others implement.
//
// The image is a PNG placed at the cursor as one bitmap. Its width and
// height are given in pixels, so the terminal draws it over exactly the
// cells the image reserved, whatever its own cell size is.
type Iterm2Image struct {
	bitmapBase
}

func (i *Iterm2Image) Protocol() ProtocolType { return ProtocolIterm2 }

// Draw places the image at the window origin, when it fits the window: a
// bitmap cannot be clipped, so at the screen edge it is skipped.
func (i *Iterm2Image) Draw(win screen.Window) {
	if seq := i.sequence(); seq != nil && i.fits(win) {
		i.reserve(win)
		i.placeBitmap(win, seq)
	}
}

// Destroy frees the encoded bitmap.
func (i *Iterm2Image) Destroy() { i.setSequence(nil) }

// ResizeTo scales and re-encodes the image to fit the w×h cell area.
func (i *Iterm2Image) ResizeTo(opts ResizeOptions, w, h int) {
	pix, changed := i.fit(opts, w, h)
	if pix == nil || !changed {
		return
	}
	png, err := encodePNG(pix)
	if err != nil {
		i.setSequence(nil)
		return
	}
	i.setSequence(iterm2Sequence(png, i.w*i.font.Width, i.h*i.font.Height))
}

// iterm2Sequence builds the inline-image escape: File with inline=1 so the
// image is placed at the cursor instead of a file being saved, the byte
// size, width and height in pixels, and doNotMoveCursor=1 so the frame's
// cursor tracking stays valid.
func iterm2Sequence(png []byte, widthPx, heightPx int) []byte {
	var b []byte
	b = append(b, "\x1b]1337;File=inline=1;size="...)
	b = strconv.AppendInt(b, int64(len(png)), 10)
	b = append(b, ";width="...)
	b = strconv.AppendInt(b, int64(widthPx), 10)
	b = append(b, "px;height="...)
	b = strconv.AppendInt(b, int64(heightPx), 10)
	b = append(b, "px;doNotMoveCursor=1:"...)
	enc := base64.StdEncoding
	n := enc.EncodedLen(len(png))
	b = append(b, make([]byte, n)...)
	enc.Encode(b[len(b)-n:], png)
	return append(b, '\x07')
}

var _ Image = (*Iterm2Image)(nil)

// Resize fits the image into the w×h cell area with DefaultResizeOptions.
func (i *Iterm2Image) Resize(w, h int) { i.ResizeTo(DefaultResizeOptions, w, h) }
