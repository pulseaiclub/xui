package graphics

import (
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"strconv"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/screen"
)

// KittyOptions configures a KittyImage.
type KittyOptions struct {
	// AlternateIDs uploads a re-encoded image under the other of a pair of
	// ids instead of under the id currently displayed. Kitty drops an image
	// and its placements as soon as a transmission to its id begins, so
	// replacing in place blanks the image until the upload has arrived,
	// which shows on a slow link. With two ids the old image stays visible
	// until the frame that switches to the new one, at the cost of the
	// terminal holding a second copy. Off by default.
	AlternateIDs bool
}

// KittyImage renders via the kitty graphics protocol (APC), as implemented
// by kitty, Ghostty and wayst.
//
// The image is transmitted once as PNG, as a "virtual placement": the
// terminal stores it and shows nothing yet. Every frame, the image's cells
// are written as unicode placeholders (U+10EEEE plus combining diacritics
// that name the image row and column), each carrying the image id in its
// foreground color. Because the placement is made of cells, it scrolls and
// clips with the window and moves without re-transmitting, and kitty removes
// it when the cells are overwritten.
//
// The transmission is queued as a placement that runs before the frame's
// cell diff, so the image exists by the time its placeholders are drawn.
// The terminal keeps the image across clear-screen and alt-screen switches;
// it is deleted by Destroy, or replaced by the next ResizeTo.
type KittyImage struct {
	base
	opts KittyOptions
	id   uint32 // the image the placeholders name
	// altID is the second id of the pair AlternateIDs uploads to. Both ids
	// come from the engine, so no other image can be using either of them.
	altID uint32
	// staleID is the id whose image is still in the terminal after a
	// re-encode, deleted once the next re-encode switches away from the
	// image that replaced it.
	staleID  uint32
	uploaded bool
	transmit []string    // APC chunks of the current image
	cells    []cell.Cell // placeholder grid, w×h
}

// NewKittyImageWithOptions is NewKittyImage with transmission options.
func NewKittyImageWithOptions(e Engine, img image.Image, opts KittyOptions) *KittyImage {
	k := &KittyImage{base: newBase(e, img), opts: opts}
	k.id = kittyImageID(k.base.id)
	if opts.AlternateIDs {
		k.altID = kittyImageID(e.NextGraphicID())
	}
	return k
}

// kittyImageID narrows an engine id to the 32 bits kitty addresses, and keeps
// it away from 0, which is "no image".
func kittyImageID(id uint64) uint32 {
	v := uint32(id) & 0xffffffff
	if v == 0 {
		v = 1
	}
	return v
}

func (k *KittyImage) Protocol() ProtocolType { return ProtocolKitty }

// Draw writes the image's placeholder cells at the window origin, clipped
// to the window, and queues the transmission for the coming frame.
func (k *KittyImage) Draw(win screen.Window) {
	if len(k.cells) == 0 {
		return
	}
	// Engine queries happen here, on the app's goroutine: the placement's
	// WriteTo runs inside the engine's Render, which holds its lock.
	tmux := k.e.Tmux()
	k.e.AddPlacement(&Placement{ID: uint64(k.id), WriteTo: func(w io.Writer) { k.transmitOnce(w, tmux) }})
	for i, c := range k.cells {
		y := i / k.w
		win.SetCell(i-y*k.w, y, c)
	}
}

// transmitOnce writes the image's chunks, the first frame it is queued in.
// Identical placements are skipped by the reconcile, and a full refresh
// calls this again: both must not re-send an image the terminal already
// holds.
func (k *KittyImage) transmitOnce(w io.Writer, tmux bool) {
	if k.uploaded {
		return
	}
	for _, chunk := range k.transmit {
		if tmux {
			chunk = TmuxPassthrough(chunk)
		}
		_, _ = io.WriteString(w, chunk)
	}
	k.uploaded = true
}

// Destroy deletes the image from the terminal, placeholders included. The
// cells it drew stay in the screen until the app clears them. An image that
// was never uploaded has nothing to delete.
func (k *KittyImage) Destroy() {
	ids := []uint32{k.staleID}
	if k.uploaded {
		ids = append(ids, k.id)
	}
	for _, id := range ids {
		if id != 0 {
			k.e.WriteControl(kittyDelete(id))
		}
	}
	k.staleID, k.uploaded = 0, false
	k.transmit, k.cells = nil, nil
}

// Resize fits the image into the w×h cell area with DefaultResizeOptions.
func (k *KittyImage) Resize(w, h int) { k.ResizeTo(DefaultResizeOptions, w, h) }

// ResizeTo scales and re-encodes the image to fit the w×h cell area.
func (k *KittyImage) ResizeTo(opts ResizeOptions, w, h int) {
	pix, changed := k.fit(opts, w, h)
	if !changed {
		return
	}
	k.transmit, k.cells = nil, nil
	if pix == nil {
		return
	}
	png, err := encodePNG(pix)
	if err != nil {
		return
	}
	if k.opts.AlternateIDs && k.uploaded {
		// Upload beside the displayed image instead of replacing it. The
		// image before that one is now unreferenced by any placeholder.
		if k.staleID != 0 {
			k.e.WriteControl(kittyDelete(k.staleID))
		}
		k.staleID, k.id, k.altID = k.id, k.altID, k.id
	}
	// Columns and rows past the diacritic table cannot be placed.
	k.w, k.h = min(k.w, maxKittyCells), min(k.h, maxKittyCells)
	k.uploaded = false
	k.transmit = kittyTransmit(k.id, png, k.w, k.h)
	k.cells = kittyPlaceholders(k.id, k.w, k.h)
}

func kittyDelete(id uint32) string {
	return "\x1b_Ga=d,d=I,i=" + strconv.FormatUint(uint64(id), 10) + "\x1b\\"
}

// kittyPlaceholders builds the cell grid that places the image: one
// placeholder per cell, the image id in the foreground color. The first
// cell of every row states its row and column with diacritics (and the id's
// high byte); the other cells inherit the row and continue the column.
func kittyPlaceholders(id uint32, cols, rows int) []cell.Cell {
	const placeholder = "\U0010eeee"
	cols, rows = min(cols, maxKittyCells), min(rows, maxKittyCells)
	fg := cell.RGBColor(uint8(id>>16), uint8(id>>8), uint8(id))
	idMark := string(kittyDiacritic(int(id >> 24)))
	cells := make([]cell.Cell, cols*rows)
	for y := 0; y < rows; y++ {
		rowMark := string(kittyDiacritic(y)) + string(kittyDiacritic(0)) + idMark
		for x := 0; x < cols; x++ {
			c := cell.Cell{Char: placeholder, Width: 1, Placeholder: true, Style: cell.Style{Fg: fg}}
			if x == 0 {
				c.Char += rowMark
			}
			cells[y*cols+x] = c
		}
	}
	return cells
}

// kittyChunk is the largest base64 payload per APC: 4096 characters, which
// is 3072 bytes before encoding.
const kittyChunk = 4096 / 4 * 3

// kittyTransmit splits the image into APC chunks of the graphics protocol:
//
//	ESC _ G q=2,i=<id>,a=T,U=1,f=100,c=<cols>,r=<rows>,m=1;<data> ESC \
//	ESC _ G q=2,m=1;<data> ESC \   ...   ESC _ G q=2,m=0;<data> ESC \
//
// a=T transmits and creates a placement, U=1 makes it virtual (shown only
// through placeholders), f=100 is PNG, and c/r give the placement's size in
// cells rather than leaving it to the terminal to infer from the pixels: a
// terminal whose cell size differs from the one the image was scaled for
// would otherwise draw it at the wrong size. q=2 suppresses the terminal's
// responses, which would otherwise arrive as input.
func kittyTransmit(id uint32, png []byte, cols, rows int) []string {
	enc := base64.StdEncoding.EncodeToString(png)
	chunks := (len(enc) + kittyChunk - 1) / kittyChunk
	header := fmt.Sprintf("q=2,i=%d,a=T,U=1,f=100,c=%d,r=%d,", id, cols, rows)
	out := make([]string, 0, chunks)
	for i := 0; i < chunks; i++ {
		end := min((i+1)*kittyChunk, len(enc))
		more := 0
		if i < chunks-1 {
			more = 1
		}
		if i == 0 {
			out = append(out, "\x1b_G"+header+"m="+strconv.Itoa(more)+";"+enc[:end]+"\x1b\\")
			continue
		}
		out = append(out, "\x1b_Gq=2,m="+strconv.Itoa(more)+";"+enc[i*kittyChunk:end]+"\x1b\\")
	}
	return out
}
