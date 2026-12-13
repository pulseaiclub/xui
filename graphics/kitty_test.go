package graphics

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/render"
	"github.com/pulseaiclub/xui/screen"
)

const placeholder = "\U0010eeee"

// marks returns the diacritics of one placeholder cell, after the placeholder.
func marks(t *testing.T, s *screen.Screen, x, y int) []rune {
	t.Helper()
	ch := s.GetCell(x, y).Char
	if !strings.HasPrefix(ch, placeholder) {
		t.Fatalf("cell %d,%d is %q, not a placeholder", x, y, ch)
	}
	return []rune(strings.TrimPrefix(ch, placeholder))
}

func TestKittyPlaceholdersEncodePositionAndID(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(10, 10)
	img := NewKittyImage(e, windowImage())
	img.Resize(10, 10) // 100×50 px → 10×3 cells at 8×16, clipped to the 8×8 window
	img.Draw(screen.NewWindow(s).Child(1, 2, 8, 8))

	for y := 0; y < 3; y++ {
		// Only the first cell of a row states a position; the rest inherit
		// the row and increment the column, which kitty allows because every
		// cell carries the same foreground color.
		want := []rune{kittyDiacritics[y], kittyDiacritics[0], kittyDiacritics[0]}
		if got := marks(t, s, 1, 2+y); !reflect.DeepEqual(got, want) {
			t.Fatalf("row %d: marks %U, want %U", y, got, want)
		}
		for x := 2; x < 9; x++ {
			if got := marks(t, s, x, 2+y); len(got) != 0 {
				t.Fatalf("cell %d,%d repeats a position: %U", x, 2+y, got)
			}
		}
	}
	// The id rides in the foreground color.
	want := cell.RGBColor(0, 0, 1)
	for x := 1; x < 9; x++ {
		if got := s.GetCell(x, 2).Style.Fg; got != want || !s.GetCell(x, 2).Placeholder {
			t.Fatalf("cell %d fg %v placeholder %t", x, got, s.GetCell(x, 2).Placeholder)
		}
	}
	// Clipped to the window: the ninth and tenth columns and nothing below.
	if s.GetCell(9, 2).Placeholder || s.GetCell(1, 5).Placeholder {
		t.Fatal("placeholders drawn outside the window")
	}
}

func TestKittyAlternateIDsComeFromTheEngine(t *testing.T) {
	// Two images with alternate ids must never share one: kitty would
	// replace the first image's data with the second's upload.
	e := newFakeEngine()
	e.kitty.AlternateIDs = true
	a := NewKittyImage(e, windowImage())
	b := NewKittyImage(e, windowImage())
	if a.id == b.id || a.altID == b.id || a.id == b.altID || a.altID == b.altID || a.id == a.altID {
		t.Fatalf("ids overlap: a=%d/%d b=%d/%d", a.id, a.altID, b.id, b.altID)
	}
	e.kitty.AlternateIDs = false
	c := NewKittyImage(e, windowImage()) // without the option, no second id is taken
	if c.altID != 0 || c.id != b.altID+1 {
		t.Fatalf("c=%d/%d, b=%d/%d", c.id, c.altID, b.id, b.altID)
	}
	if id, _ := ID(a); uint64(id) != uint64(a.id) {
		t.Fatalf("ID() %d, image %d", id, a.id)
	}
}

func TestKittyIDHighByteRidesInTheThirdDiacritic(t *testing.T) {
	cells := kittyPlaceholders(0x01020304, 2, 1)
	want := []rune{kittyDiacritics[0], kittyDiacritics[0], kittyDiacritics[1]}
	if got := []rune(strings.TrimPrefix(cells[0].Char, placeholder)); !reflect.DeepEqual(got, want) {
		t.Fatalf("marks %U, want %U", got, want)
	}
	if fg := cells[0].Style.Fg; fg != cell.RGBColor(0x02, 0x03, 0x04) {
		t.Fatalf("fg %v", fg)
	}
}

func TestKittyPlaceholdersAreCappedByTheDiacriticTable(t *testing.T) {
	cells := kittyPlaceholders(1, maxKittyCells+4, 3)
	if len(cells) != maxKittyCells*3 {
		t.Fatalf("%d cells, want %d (columns capped)", len(cells), maxKittyCells)
	}
	// Rows are capped at ResizeTo, the same limit.
	e := newFakeEngine()
	e.fontW, e.fontH = 1, 1
	img := NewKittyImage(e, image.NewNRGBA(image.Rect(0, 0, maxKittyCells+4, maxKittyCells+4)))
	img.Resize(maxKittyCells+4, maxKittyCells+4)
	if w, h := img.CellSize(); w != maxKittyCells || h != maxKittyCells || len(img.cells) != maxKittyCells*maxKittyCells {
		t.Fatalf("%dx%d cells, %d placeholders", w, h, len(img.cells))
	}
}

// reassemble splits a transmission into its first command's parameters and
// every chunk's payload concatenated, the way a terminal reassembles it.
func reassemble(t *testing.T, chunks []string) (params string, payload []byte) {
	t.Helper()
	var b64 strings.Builder
	for i, chunk := range chunks {
		cmd, ok := strings.CutPrefix(chunk, "\x1b_G")
		if !ok {
			t.Fatalf("chunk %d does not start with an APC: %q", i, chunk)
		}
		cmd, ok = strings.CutSuffix(cmd, "\x1b\\")
		if !ok {
			t.Fatalf("chunk %d is not terminated: %q", i, chunk)
		}
		p, data, _ := strings.Cut(cmd, ";")
		if i == 0 {
			params = p
		} else {
			for _, kv := range strings.Split(p, ",") {
				if !strings.HasPrefix(kv, "m=") && !strings.HasPrefix(kv, "q=") {
					t.Fatalf("a continuation chunk may carry only m and q, got %q", p)
				}
			}
		}
		b64.WriteString(data)
	}
	var err error
	if payload, err = base64.StdEncoding.DecodeString(b64.String()); err != nil {
		t.Fatalf("payload is not base64: %v", err)
	}
	return params, payload
}

func TestKittyTransmitShape(t *testing.T) {
	// Noise: a PNG large enough for several chunks.
	pngData, err := encodePNG(noiseImage(96, 96))
	if err != nil {
		t.Fatal(err)
	}
	chunks := kittyTransmit(7, pngData, 8, 4)
	params, payload := reassemble(t, chunks)
	for _, want := range []string{"q=2", "i=7", "a=T", "U=1", "f=100", "c=8", "r=4"} {
		if !strings.Contains(params, want+",") {
			t.Errorf("first chunk lacks %q: %q", want, params)
		}
	}
	if !bytes.Equal(payload, pngData) {
		t.Fatal("payload is not the PNG")
	}
	if len(chunks) < 3 {
		t.Fatalf("expected a multi-chunk upload, got %d", len(chunks))
	}
	if !strings.Contains(chunks[0], ",m=1;") || !strings.Contains(chunks[len(chunks)-1], "m=0;") {
		t.Fatalf("chunk flags: first %q… last %q", chunks[0][:40], chunks[len(chunks)-1][:20])
	}
	for _, c := range chunks {
		if body := strings.TrimSuffix(strings.TrimPrefix(c, "\x1b_G"), "\x1b\\"); len(body) > 4096+40 {
			t.Fatalf("chunk too long: %d", len(body))
		}
	}
	// A small image is a single chunk with m=0.
	if one := kittyTransmit(1, []byte("x"), 1, 1); len(one) != 1 || !strings.Contains(one[0], "m=0;eA==") {
		t.Fatalf("single chunk: %q", one)
	}
}

func TestKittyDrawTransmitsOnceThenOnlyCells(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(20, 10)
	img := NewKittyImage(e, windowImage())
	img.Resize(10, 10)
	if w, h := img.CellSize(); w != 10 || h != 3 {
		t.Fatalf("cell size %dx%d, want 10x3", w, h)
	}
	last, out := renderFrame(t, e, s, nil, img, 0, 0, 20, 10)
	if len(last) != 1 || last[0].ID != 1 || last[0].DeleteFn != nil {
		t.Fatalf("placement %+v", last)
	}
	if !strings.HasPrefix(out, "\x1b[1;1H\x1b_Gq=2,i=1,a=T,U=1,f=100,c=10,r=3,m=0;") {
		t.Fatalf("transmission: %q", out)
	}
	// Same frame: nothing is written, the terminal keeps the image.
	if _, out := renderFrame(t, e, s, last, img, 0, 0, 20, 10); out != "" {
		t.Fatalf("identical frame re-transmitted: %q", out)
	}
	// Full refresh (resize, alt screen): the placeholders are redrawn as
	// cells, the image is not sent again.
	var buf bytes.Buffer
	e.placements = nil
	img.Draw(screen.NewWindow(s))
	ReconcilePlacements(&buf, last, e.placements, true)
	if rest := strings.TrimPrefix(buf.String(), "\x1b[1;1H"); rest != "" {
		t.Fatalf("full refresh re-transmitted: %q", rest)
	}
	// The placeholders are ordinary cells to the diff and render as
	// truecolor regardless of the color level.
	renderer := render.NewRenderer()
	renderer.UpdateCaps(render.Caps{ColorLevel: cell.ColorBasic})
	buf.Reset()
	renderer.RenderDiff(&buf, s.Diff(), 0, 0, false, 0)
	frame := buf.String()
	if !strings.Contains(frame, "\x1b[38;2;0;0;1m"+placeholder) {
		t.Fatalf("placeholder not rendered with its exact id color: %q", frame)
	}
}

func TestKittyStopsDrawingWithoutControlWrites(t *testing.T) {
	// The placement is made of cells: when the app clears them and stops
	// drawing the image, kitty drops the placement by itself. Nothing is
	// written for it, and the image data stays for the next Draw.
	e := newFakeEngine()
	s := screen.NewScreen(20, 10)
	img := NewKittyImage(e, windowImage())
	img.Resize(10, 10)
	last, _ := renderFrame(t, e, s, nil, img, 0, 0, 20, 10)
	screen.NewWindow(s).Clear()
	var buf bytes.Buffer
	if next := ReconcilePlacements(&buf, last, nil, false); len(next) != 0 || buf.Len() != 0 {
		t.Fatalf("vanishing image wrote %q", buf.String())
	}
	if len(e.control) != 0 || !img.uploaded {
		t.Fatalf("control %q, uploaded %t", e.control, img.uploaded)
	}
	if s.GetCell(0, 0).Placeholder {
		t.Fatal("clearing the window left placeholders behind")
	}
	// Drawn again later: the cells come back, the image is not resent.
	e.placements = nil
	if _, out := renderFrame(t, e, s, nil, img, 0, 0, 20, 10); strings.TrimPrefix(out, "\x1b[1;1H") != "" {
		t.Fatalf("uploaded image re-transmitted: %q", out)
	}
}

func TestKittyDrawClipsToTheWindow(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(20, 10)
	img := NewKittyImage(e, windowImage())
	img.Resize(10, 10) // 10×3 cells
	img.Draw(screen.NewWindow(s).Child(15, 8, 5, 2))
	_ = img
	for y := 8; y < 10; y++ {
		for x := 15; x < 20; x++ {
			if c := s.GetCell(x, y); !c.Placeholder {
				t.Fatalf("cell %d,%d not drawn: %+v", x, y, c)
			}
		}
	}
	if c := s.GetCell(14, 8); c.Placeholder || s.GetCell(15, 7).Placeholder {
		t.Fatal("placeholder outside the window")
	}
}

func TestKittyTmuxWrapsEveryChunk(t *testing.T) {
	e := newFakeEngine()
	e.tmux = true
	s := screen.NewScreen(20, 10)
	img := NewKittyImage(e, noiseImage(200, 200))
	img.Resize(20, 10)
	_, out := renderFrame(t, e, s, nil, img, 0, 0, 20, 10)
	if !strings.HasPrefix(out, "\x1b[1;1H\x1bPtmux;\x1b\x1b_Gq=2,i=1,a=T,U=1,") {
		t.Fatalf("tmux transmission: %q", out[:60])
	}
	if strings.Count(out, "\x1bPtmux;") != strings.Count(out, "\x1b_G") || strings.Count(out, "\x1bPtmux;") < 2 {
		t.Fatalf("every chunk must be wrapped separately: %d wrappers, %d chunks", strings.Count(out, "\x1bPtmux;"), strings.Count(out, "\x1b_G"))
	}
	if strings.Contains(out, "\x1b_G") && strings.Contains(out, "\x1bPtmux;\x1b_G") {
		t.Fatal("a chunk was wrapped without doubling its ESC")
	}
}

func TestKittyResizeKeepsTheIDByDefault(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(20, 10)
	img := NewKittyImage(e, windowImage())
	var ids []uint32
	for gen := 0; gen < 3; gen++ {
		img.Resize(20-gen*4, 10)
		e.placements = nil
		img.Draw(screen.NewWindow(s))
		ids = append(ids, uploadID(t, e))
		if id, _ := ID(img); uint64(ids[gen]) != id {
			t.Fatalf("ID() %d but uploading %d", id, ids[gen])
		}
	}
	if ids[0] != 1 || ids[1] != 1 || ids[2] != 1 {
		t.Fatalf("ids %v, never alternated", ids)
	}
	if len(e.control) != 0 {
		t.Fatalf("unexpected control writes %q", e.control)
	}
}

func uploadID(t *testing.T, e *fakeEngine) uint32 {
	t.Helper()
	for _, p := range e.placements {
		var buf bytes.Buffer
		p.WriteTo(&buf)
		_, rest, ok := strings.Cut(buf.String(), "i=")
		if !ok {
			continue
		}
		id, _, _ := strings.Cut(rest, ",")
		v, err := strconv.ParseUint(id, 10, 32)
		if err != nil {
			t.Fatalf("id %q: %v", id, err)
		}
		return uint32(v)
	}
	t.Fatal("no transmission queued")
	return 0
}

func TestKittyAlternateIDsNeverUploadToTheVisibleID(t *testing.T) {
	e := newFakeEngine()
	e.kitty.AlternateIDs = true
	s := screen.NewScreen(20, 10)
	img := NewKittyImage(e, windowImage())
	var ids []uint32
	for gen := 0; gen < 4; gen++ {
		img.Resize(20-gen*4, 10) // a new size every generation
		e.placements = nil
		img.Draw(screen.NewWindow(s))
		id := uploadID(t, e)
		if gen > 0 && id == ids[len(ids)-1] {
			t.Fatalf("generation %d re-uploaded to the visible id %d", gen, id)
		}
		if len(ids) >= 2 && id != ids[len(ids)-2] {
			t.Fatalf("ids %v do not reuse a bounded pair", ids)
		}
		// The placeholders name the id that was just uploaded.
		if fg := s.GetCell(0, 0).Style.Fg; fg != cell.RGBColor(uint8(id>>16), uint8(id>>8), uint8(id)) {
			t.Fatalf("placeholder fg %v, upload id %d", fg, id)
		}
		ids = append(ids, id)
	}
	if ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("ids %v: the pair is the first two engine ids", ids)
	}
	// A stale image is deleted when the next re-encode switches away from
	// the image that replaced it, so the terminal holds at most two.
	if len(e.control) != 2 {
		t.Fatalf("control writes %q for ids %v", e.control, ids)
	}
	for i, want := range []uint32{ids[0], ids[1]} {
		if e.control[i] != kittyDelete(want) {
			t.Fatalf("control write %d = %q, want %q", i, e.control[i], kittyDelete(want))
		}
	}
	e.control = nil
	img.Destroy()
	// Stale first: it is certainly unreferenced; then the visible one.
	if len(e.control) != 2 || e.control[0] != kittyDelete(ids[2]) || e.control[1] != kittyDelete(ids[3]) {
		t.Fatalf("Destroy must delete the stale and the visible image: %q", e.control)
	}
}

func TestKittyDestroyDeletesTheImage(t *testing.T) {
	e := newFakeEngine()
	s := screen.NewScreen(20, 10)
	img := NewKittyImage(e, windowImage())
	img.Resize(10, 10)
	renderFrame(t, e, s, nil, img, 0, 0, 20, 10) // uploaded
	e.control = nil
	img.Destroy()
	if len(e.control) != 1 || e.control[0] != "\x1b_Ga=d,d=I,i=1\x1b\\" {
		t.Fatalf("control writes %q", e.control)
	}
	if img.uploaded || img.cells != nil || len(img.transmit) != 0 {
		t.Fatal("Destroy left state behind")
	}
	// Destroying again is harmless (nothing left to delete).
	e.control = nil
	img.Destroy()
	if len(e.control) != 0 {
		t.Fatalf("second Destroy wrote %q", e.control)
	}
}

func TestKittyImagePngMatchesTheCells(t *testing.T) {
	e := newFakeEngine()
	img := NewKittyImage(e, windowImage())
	img.Resize(10, 10)
	_, payload := reassemble(t, img.transmit)
	decoded, err := png.Decode(bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	if b := decoded.Bounds(); b.Dx() != 80 || b.Dy() != 48 {
		t.Fatalf("png %dx%d px, want 10×3 cells at 8×16 = 80x48", b.Dx(), b.Dy())
	}
	if w, h := img.NaturalCellSize(); w != 13 || h != 4 {
		t.Fatalf("natural %dx%d", w, h)
	}
}

func TestKittyDiacriticsTable(t *testing.T) {
	if len(kittyDiacritics) != 297 || kittyDiacritics[0] != 0x305 || kittyDiacritics[296] != 0x1d244 {
		t.Fatalf("table %d entries, first %U last %U", len(kittyDiacritics), kittyDiacritics[0], kittyDiacritics[296])
	}
	if kittyDiacritic(-1) != kittyDiacritics[0] || kittyDiacritic(297) != kittyDiacritics[0] {
		t.Fatal("out of range must fall back to the first mark")
	}
}
