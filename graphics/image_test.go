package graphics

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/screen"
)

// fakeEngine is a graphics.Engine over an in-memory screen.
type fakeEngine struct {
	fontW, fontH int
	tmux         bool
	bg           color.NRGBA
	kitty        KittyOptions
	ids          uint64
	placements   []*Placement
	control      []string
}

func newFakeEngine() *fakeEngine { return &fakeEngine{fontW: 8, fontH: 16} }

func (e *fakeEngine) CellPixelSize() (int, int)    { return e.fontW, e.fontH }
func (e *fakeEngine) NextGraphicID() uint64        { e.ids++; return e.ids }
func (e *fakeEngine) AddPlacement(p *Placement)    { e.placements = append(e.placements, p) }
func (e *fakeEngine) WriteControl(s string)        { e.control = append(e.control, s) }
func (e *fakeEngine) Tmux() bool                   { return e.tmux }
func (e *fakeEngine) ImageBackground() color.NRGBA { return e.bg }
func (e *fakeEngine) KittyOptions() KittyOptions   { return e.kitty }

var _ Engine = (*fakeEngine)(nil)

// renderFrame draws img into a fresh window of the screen, then runs the
// placement reconcile the way the engine does, returning what was written.
func renderFrame(t *testing.T, e *fakeEngine, s *screen.Screen, last []*Placement, img Image, x, y, w, h int) ([]*Placement, string) {
	t.Helper()
	e.placements = nil
	img.Draw(screen.NewWindow(s).Child(x, y, w, h))
	var buf bytes.Buffer
	next := ReconcilePlacements(&buf, last, e.placements, false)
	return next, buf.String()
}

// noiseImage is incompressible noise, for payloads large enough to chunk.
func noiseImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	seed := uint32(0x9e3779b9)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(seed >> 24), G: uint8(seed >> 16), B: uint8(seed >> 8), A: 255})
		}
	}
	return img
}

// windowImage is a 100×50 gradient: red grows to the right, green down.
func windowImage() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 100; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 255 / 99), G: uint8(y * 255 / 49), B: 0x80, A: 255})
		}
	}
	return img
}

func TestIterm2Sequence(t *testing.T) {
	png := []byte("fake-png-bytes")
	seq := string(iterm2Sequence(png, 80, 48))
	if !strings.HasPrefix(seq, "\x1b]1337;File=inline=1;size=14;width=80px;height=48px;doNotMoveCursor=1:") {
		t.Fatalf("header: %q", seq)
	}
	if !strings.HasSuffix(seq, "\x07") {
		t.Fatalf("terminator: %q", seq)
	}
	payload := seq[len("\x1b]1337;File=inline=1;size=14;width=80px;height=48px;doNotMoveCursor=1:") : len(seq)-1]
	if got, err := base64.StdEncoding.DecodeString(payload); err != nil || !bytes.Equal(got, png) {
		t.Fatalf("payload %q decodes to %q, %v", payload, got, err)
	}
}

func TestIterm2DrawPlacesOnceAndReservesCells(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(40, 10)
	img := NewIterm2Image(e, windowImage())
	img.Resize(10, 10) // 100×50 px → 10×3 cells at 8×16
	if w, h := img.CellSize(); w != 10 || h != 3 {
		t.Fatalf("cell size %dx%d, want 10x3", w, h)
	}
	if w, h := img.NaturalCellSize(); w != 13 || h != 4 {
		t.Fatalf("natural %dx%d, want 13x4", w, h)
	}

	last, out := renderFrame(t, e, s, nil, img, 2, 1, 20, 8)
	if len(last) != 1 || last[0].Col != 2 || last[0].Row != 1 || last[0].W != 10 || last[0].H != 3 {
		t.Fatalf("placement %+v", last)
	}
	// Cursor to the origin, erase the reserved cells, then draw.
	if !strings.HasPrefix(out, "\x1b[2;3H\x1b[m\x1b[2;3H\x1b[10X\x1b[3;3H\x1b[10X\x1b[4;3H\x1b[10X") {
		t.Fatalf("missing erase before the image: %q", out)
	}
	if !strings.Contains(out, "\x1b]1337;File=inline=1;") {
		t.Fatalf("missing inline image: %q", out)
	}
	if !strings.Contains(out, "size=") || !strings.Contains(out, "width=80px;height=48px;") {
		t.Fatalf("image not sized to its cells: %q", out)
	}
	// The cells are reserved, so the diff never paints over the bitmap.
	for y := 1; y <= 3; y++ {
		for x := 2; x < 12; x++ {
			if c := s.GetCell(x, y); !c.Sixel {
				t.Fatalf("cell (%d,%d) not reserved: %+v", x, y, c)
			}
		}
	}
	if c := s.GetCell(1, 1); c.Sixel {
		t.Fatalf("cell outside the image reserved: %+v", c)
	}

	// Same frame again: nothing is written, the terminal keeps the image.
	if _, out := renderFrame(t, e, s, last, img, 2, 1, 20, 8); out != "" {
		t.Fatalf("identical frame rewrote the image: %q", out)
	}

	// Moved: the old area is erased and the image redrawn.
	_, out = renderFrame(t, e, s, last, img, 4, 1, 20, 8)
	if !strings.HasPrefix(out, "\x1b[m\x1b[2;3H\x1b[10X") || !strings.Contains(out, "\x1b[2;5H\x1b[10X") {
		t.Fatalf("move must erase the old area and the new one: %q", out)
	}
	if strings.Count(out, "\x1b]1337;") != 1 {
		t.Fatalf("move must draw the image once: %q", out)
	}
}

func TestIterm2SkipsWhenItDoesNotFit(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(40, 10)
	img := NewIterm2Image(e, windowImage())
	img.Resize(10, 10)
	if last, out := renderFrame(t, e, s, nil, img, 31, 0, 9, 10); len(last) != 0 || out != "" {
		t.Fatalf("image wider than the window was placed: %q", out)
	}
	if last, out := renderFrame(t, e, s, nil, img, 0, 8, 40, 2); len(last) != 0 || out != "" {
		t.Fatalf("image taller than the window was placed: %q", out)
	}
}

func TestIterm2DestroyErasesOnNextFrame(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(40, 10)
	img := NewIterm2Image(e, windowImage())
	img.Resize(10, 10)
	last, _ := renderFrame(t, e, s, nil, img, 0, 0, 40, 10)
	img.Destroy()
	var buf bytes.Buffer
	next := ReconcilePlacements(&buf, last, nil, false)
	if len(next) != 0 || !strings.HasPrefix(buf.String(), "\x1b[m\x1b[1;1H\x1b[10X") {
		t.Fatalf("stale placement not erased: %q", buf.String())
	}
}

func TestIterm2TmuxPassthrough(t *testing.T) {
	e := newFakeEngine()
	e.tmux = true
	s := screen.NewScreen(40, 10)
	img := NewIterm2Image(e, windowImage())
	img.Resize(10, 10)
	_, out := renderFrame(t, e, s, nil, img, 0, 0, 40, 10)
	// The erase stays plain (tmux understands ECH); the image is wrapped.
	if !strings.HasPrefix(out, "\x1b[1;1H\x1b[m") || !strings.Contains(out, "\x1bPtmux;\x1b\x1b]1337;File=") || !strings.HasSuffix(out, "\x07\x1b\\") {
		t.Fatalf("tmux round: %q", out)
	}
}

func TestIterm2EncodesPNGOfSizeCellsTimesFont(t *testing.T) {
	e := newFakeEngine()
	img := NewIterm2Image(e, windowImage())
	img.Resize(10, 10)
	seq := string(img.sequence())
	i := strings.Index(seq, ":")
	payload, _ := strings.CutSuffix(seq[i+1:], "\x07")
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("payload is not a PNG: %v", err)
	}
	if b := decoded.Bounds(); b.Dx() != 80 || b.Dy() != 48 {
		t.Fatalf("png is %dx%d px, want 10×3 cells at 8×16 = 80x48", b.Dx(), b.Dy())
	}
}

func TestBitmapResizeIsCachedUntilSomethingChanges(t *testing.T) {
	e := newFakeEngine()
	img := NewIterm2Image(e, windowImage())
	// 20×5 cells are 160×80 px: the 100×50 image fits as is, 13×4 cells.
	img.Resize(20, 5)
	if seq := string(img.sequence()); !strings.Contains(seq, "width=104px;height=64px") {
		t.Fatalf("fit sequence: %q", seq)
	}
	first := img.sequence()
	img.ResizeTo(DefaultResizeOptions, 20, 5)
	if got := img.sequence(); !bytes.Equal(first, got) || &first[0] != &got[0] {
		t.Fatal("an identical ResizeTo re-encoded the image")
	}
	// Scale fills the area: 160×80 px, the whole 20×5 cells.
	img.ResizeTo(ResizeOptions{Mode: ResizeScale}, 20, 5)
	if seq := string(img.sequence()); !strings.Contains(seq, "width=160px;height=80px") {
		t.Fatalf("scale sequence: %q", seq)
	}
	// A changed cell size re-encodes too: 20×5 cells at 6×16 are 120×80 px,
	// so the image is scaled to 120×60 px in 20×4 cells.
	e.fontW = 6
	img.ResizeTo(ResizeOptions{Mode: ResizeScale}, 20, 5)
	if seq := string(img.sequence()); !strings.Contains(seq, "width=120px;height=64px") {
		t.Fatalf("cell size change ignored: %q", seq)
	}
}

func TestBitmapWithoutCellSizeStaysUnsized(t *testing.T) {
	e := newFakeEngine()
	e.fontW, e.fontH = 0, 0
	img := NewIterm2Image(e, windowImage())
	img.Resize(10, 10)
	if w, h := img.CellSize(); w != 0 || h != 0 {
		t.Fatalf("sized without a cell size: %dx%d", w, h)
	}
	if w, h := img.NaturalCellSize(); w != 0 || h != 0 {
		t.Fatalf("natural size without a cell size: %dx%d", w, h)
	}
	s := screen.NewScreen(40, 10)
	if last, out := renderFrame(t, e, s, nil, img, 0, 0, 40, 10); len(last) != 0 || out != "" {
		t.Fatalf("unsized image placed: %q", out)
	}
	e.fontW, e.fontH = 8, 16
	img.Resize(10, 10)
	if w, h := img.CellSize(); w != 10 || h != 3 {
		t.Fatalf("sized once the cell size is known: %dx%d", w, h)
	}
}

func TestSixelImagePlacement(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(40, 10)
	img := NewSixel(e, windowImage())
	if img.Protocol() != ProtocolSixel {
		t.Fatal("protocol")
	}
	img.Resize(10, 10)
	last, out := renderFrame(t, e, s, nil, img, 0, 0, 40, 10)
	if len(last) != 1 || !strings.Contains(out, "\x1bP0;0;8q\"1;1;80;48") {
		t.Fatalf("sixel not sized to its cells: %q", out)
	}
	e.tmux = true
	img.Resize(10, 10) // the cached pixels stay; the sequence is re-wrapped on demand
	_, out = renderFrame(t, e, s, last, img, 1, 0, 40, 10)
	if !strings.Contains(out, "\x1bPtmux;\x1b\x1bP0;0;8q") || !strings.HasSuffix(out, "\x1b\x1b\\\x1b\\") {
		t.Fatalf("sixel not wrapped for tmux: %q", out)
	}
	if id, ok := ID(img); !ok || id != 1 {
		t.Fatalf("ID = %d %t", id, ok)
	}
}

func TestSixelCellsAreInertForTheDiff(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(20, 5)
	img := NewSixel(e, windowImage())
	img.Resize(5, 2)
	img.Draw(screen.NewWindow(s).Child(0, 0, 20, 5))
	// Every reserved cell is skipped by the diff, text around it is not.
	s.SetCell(7, 0, cell.Cell{Char: "x", Width: 1})
	for _, d := range s.Diff() {
		if d.Cell.Sixel {
			t.Fatalf("reserved cell emitted: %+v", d)
		}
	}
	if !strings.Contains(cellsOf(t, s.Diff()), "x") {
		t.Fatal("text next to the image not emitted")
	}
}

func cellsOf(t *testing.T, dirty []cell.DirtyCell) string {
	t.Helper()
	var b strings.Builder
	for _, d := range dirty {
		b.WriteString(d.Cell.Char)
	}
	return b.String()
}

func TestBackgroundIsUsedForPadding(t *testing.T) {
	e := newFakeEngine()
	e.bg = color.NRGBA{G: 255, A: 255}
	img := NewIterm2Image(e, windowImage())
	img.Resize(10, 10) // 100×50 → 80×40 px in a 80×48 px image: 8 px of padding
	seq := string(img.sequence())
	payload, _ := strings.CutSuffix(seq[strings.Index(seq, ":")+1:], "\x07")
	raw, _ := base64.StdEncoding.DecodeString(payload)
	decoded, _ := png.Decode(bytes.NewReader(raw))
	// Top-left is the image (red→), bottom row is padding: the background.
	if _, g, b, _ := decoded.At(0, 0).RGBA(); g != 0 || b == 0 {
		t.Fatalf("pixel (0,0) is not the image: %v", decoded.At(0, 0))
	}
	if r, g, b, _ := decoded.At(0, 47).RGBA(); r != 0 || g != 0xffff || b != 0 {
		t.Fatalf("padding pixel is %v, want the green background", decoded.At(0, 47))
	}
}

func TestDecode(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	img, err := Decode(&buf)
	if err != nil || img.Bounds() != image.Rect(0, 0, 3, 2) {
		t.Fatalf("Decode = %v, %v", img, err)
	}
	if _, err := Decode(strings.NewReader("not an image")); err == nil {
		t.Fatal("garbage decoded")
	}
}
