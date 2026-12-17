# XUI

A high-performance, differential terminal UI (TUI) toolkit for Go

XUI focuses on minimal output and correctness in real-world terminals: CJK-width-aware rendering, mouse/paste/focus/kitty-keyboard capability probing, and a dirty-cell diff engine so only changed glyphs are written to the TTY.

## Features

- **Differential rendering** — a dirty-cell diff engine emits only the cells that changed between frames.
- **CJK-width aware** — wide glyphs occupy trail columns that both the diff engine and the renderer treat correctly, so surrounding text is never erased or shifted.
- **Capability probing** — Kitty keyboard, DECRQM, DA1, and XTVersion replies drive mouse, paste, focus, and synchronized-output support.
- **Image protocols** — Kitty graphics (APC), sixel (DCS), and half-block cells with a per-frame placement diff.
- **Clipboard** — OSC 52 with platform-tool fallback.
- **High-level drawing API** — `Window.Print` / `Window.Clear` on top of the raw cell grid.
- **Cross-platform** — Linux, macOS/BSD, and Windows (raw mode, resize, clipboard).

## Installation

```sh
go get github.com/pulseaiclub/xui
```

```go
import "github.com/pulseaiclub/xui"
```

## Quick Start

```go
package main

import (
	"fmt"
	"time"

	"github.com/pulseaiclub/xui"
)

func main() {
	vx, err := xui.New(xui.Options{})
	if err != nil {
		panic(err)
	}
	defer vx.Close()

	if err := vx.EnterAltScreen(); err != nil {
		panic(err)
	}
	loop := xui.NewLoop(vx)
	loop.Start()
	defer loop.Stop()
	vx.NotifyWinsize(loop)
	vx.QueryTerminal(300 * time.Millisecond)

	style := xui.Style{Fg: xui.RGBColor(0x7a, 0xaa, 0xf7), Bold: true}
	dim := xui.Style{Fg: xui.IndexedColor(8)}

	for n := 0; ; n++ {
		win := vx.Window()
		win.Clear()
		win.Print(2, 1, "xui hello", style)
		win.Print(2, 3, fmt.Sprintf("frames: %d  (q / Ctrl+C to quit)", n), dim)
		if err := vx.Render(); err != nil {
			panic(err)
		}

		switch e := loop.NextEvent().(type) {
		case xui.KeyEvent:
			if e.CtrlC() || (e.Code == xui.KeyRune && (e.Rune == 'q' || e.Rune == 'Q')) {
				return
			}
		case xui.ResizeEvent:
			vx.Resize(e.Cols, e.Rows)
		}
	}
}
```

A runnable version lives in [`cmd/hello`](cmd/hello): `go run ./cmd/hello`.

## Architecture

The engine is split into five layers:

```
+-----------------------------------------------------+
||  Application                                        |
||  (event loop → set cells / draw images → Render)    |
+-----------------------------------------------------+
         |                        |
         v                        v
+-------------------+   +-----------------------------+
|| xui (engine)      |   | screen                      |
||  - XUI struct     |   |  - double-buffered cell grid|
||  - Loop            |   |  - Diff → DirtyCell         |
||  - caps management |   |  - CJK trail tracking       |
+-------------------+   +-----------------------------+
         |                        |
         v                        v
+-------------------+   +-----------------------------+
|| render            |   | input                       |
||  - ANSI encoder   |   |  - byte stream parser       |
||  - SGR / cursor   |   |  - Key / Mouse / Paste      |
||  - Sync / alt     |   |  - CapEvent decoder         |
+-------------------+   +-----------------------------+
         |                        |
         v                        v
+-----------------------------------------------------+
|| term (TTY abstraction)                              |
||  - Read / Write / Size / Raw mode                  |
||  - Unix / BSD / Linux / Windows                    |
+-----------------------------------------------------+
```

`graphics` is a peer package: applications hold `graphics.Image` values and draw them into a window, while the engine implements `graphics.Engine` and reconciles image placements on every `Render` (see [Graphics](#graphics)).

| Package | Responsibility |
|---------|---------------|
| `cell` | Primitive cell data: glyph, width, style, hyperlink, trail flag. |
| `term` | Low-level terminal I/O abstraction and platform raw-mode handling. |
| `input` | Byte-stream → structured `Event` (key, mouse, paste, focus, resize, capability probe). |
| `screen` | Double-buffered grid, diff engine, and cursor state. |
| `render` | Dirty cells → ANSI escape sequences (SGR, cursor motion, alt-screen, sync). |
| `xui` | Engine coordination: open TTY, probe capabilities, run the event loop, render frames. |
| `graphics` | Terminal image protocols — Kitty graphics, sixel, half-block cells — plus the placement diff applied every frame. |

## Drawing

Two paths write into the same double-buffered grid:

- **`Window` API** (typical) — `win := vx.Window()` returns the screen-sized window. `win.Print(x, y, text, style)` writes styled text (grapheme-segmented, Unicode-width aware), `win.Clear()` blanks the window, `win.Fill(ch, style)` fills it, and `win.Child(...)` carves out clipped sub-views.
- **Cell API** (fine-grained) — `screen.SetCell(x, y, cell)` stages a single cell; wide-glyph continuation columns are filled in as trail cells automatically.

Stage content, then call `vx.Render()` to diff, encode, and present the frame.

## Data Flow

```
┌──────────────────────────────────────────────────────┐
│                        Terminal (TTY)                │
│  raw bytes from keyboard, mouse, resize, capability replies │
└──────────────────────────┬───────────────────────────┘
                           │ term.TTY.Read()
                           ▼
┌──────────────────────────────────────────────────────┐
│  input.Parser.Feed(buf)                              │
│  - Decodes CSI / OSC / X10 / SGR mouse / bracketed paste │
│  - Emits Event values (KeyEvent, MouseEvent, PasteEvent, …) │
└──────────────────────────┬───────────────────────────┘
                           │ Loop.handle(ev)
                           ▼
┌──────────────────────────────────────────────────────┐
│  Loop                                                │
│  - Reads on a background goroutine                   │
│  - CapEvent → vx.applyCap (updates terminal capabilities) │
│  - Other events → events channel (NextEvent / TryEvent) │
└──────────────────────────┬───────────────────────────┘
                           │ application calls:
                           ▼
┌──────────────────────────────────────────────────────┐
│  screen.SetCell(x, y, cell)                          │
│  - Writes into the back buffer                       │
│  - Fills CJK continuation columns as trail cells     │
└──────────────────────────┬───────────────────────────┘
                           │ application calls:
                           ▼
┌──────────────────────────────────────────────────────┐
│  XUI.Render()                                        │
│    screen.Diff()  ──►  []cell.DirtyCell              │
│    renderer.RenderDiff(w, dirty, cursor, …)          │
│      - Encodes changed cells as ANSI sequences       │
│      - Skips trail pads to avoid CJK erasure bugs    │
│      - Writes synchronized frame to term.TTY         │
└──────────────────────────────────────────────────────┘
```

### Step-by-step walkthrough

1. **Probe.** `XUI.QueryTerminal()` sends a burst of capability sequences (Kitty keyboard, DECRQM, DA1, XTVersion) and waits for the terminal to reply.
2. **Read.** `Loop.readLoop` continuously reads from the TTY and feeds bytes into `input.Parser`.
3. **Parse.** The parser recognizes escape sequences and converts them into typed events. `CapEvent` responses update `render.Caps` in place; everything else is posted to the application channel.
4. **Draw.** The application stages content into the back buffer — via the `Window` helpers (`Print` / `Clear` / `Fill`) or directly with `screen.SetCell()`, which fills CJK continuation columns as trail cells.
5. **Diff.** `screen.Diff()` compares the back buffer against the front buffer and emits only the rows or cells that actually changed.
6. **Render.** `renderer.RenderDiff()` encodes the dirty cells into ANSI, moves the cursor, applies style deltas, skips CJK trail pads, and writes the frame to the TTY; image placements are reconciled in the same pass (new images uploaded, unchanged ones left to the terminal, removed ones deleted).
7. **Present.** After a successful write, `screen.Present()` swaps the front and back buffers so the next diff starts from the new ground truth.

## Graphics

The `graphics` package implements terminal image protocols — Kitty graphics (APC), sixel (DCS), and half-block cells. Applications draw an `Image` into a window; the engine sizes it against the terminal's cell pixel size, assigns protocol-side graphic IDs, and queues placements. Every `Render` reconciles the queue against the previous frame, so images that did not change are not re-uploaded.

## Clipboard

`vx.CopyToClipboard(text)` writes to the system clipboard. It prefers OSC 52 when writing to the TTY, then falls back to platform tools (`pbcopy`, `wl-copy`, `xclip`; Windows uses the native UTF-16 clipboard API).

## License

Apache License 2.0 — see [LICENSE](LICENSE).
