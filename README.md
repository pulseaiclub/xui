# XUI

A high-performance, differential terminal UI (TUI) toolkit for Go 

XUI focuses on minimal output and correctness in real-world terminals: CJK-width-aware rendering, mouse/paste/focus/kitty-keyboard capability probing, terminal image protocols (kitty, iTerm2, sixel, half-blocks, with tmux passthrough), and a dirty-cell diff engine so only changed glyphs are written to the TTY.

## Architecture

The engine is split into five layers:

```
+-----------------------------------------------------+
|  Application                                        |
|  (event loop → set cells → Render)                  |
+-----------------------------------------------------+
         |                        |
         v                        v
+-------------------+   +-----------------------------+
| xui (engine)      |   | screen                      |
|  - XUI struct     |   |  - double-buffered cell grid|
|  - Loop            |   |  - Diff → DirtyCell         |
|  - caps management |   |  - CJK trail tracking       |
+-------------------+   +-----------------------------+
         |                        |
         v                        v
+-------------------+   +-----------------------------+
| render            |   | input                       |
|  - ANSI encoder   |   |  - byte stream parser       |
|  - SGR / cursor   |   |  - Key / Mouse / Paste      |
|  - Sync / alt      |   |  - CapEvent decoder         |
+-------------------+   +-----------------------------+
         |                        |
         v                        v
+-----------------------------------------------------+
| term (TTY abstraction)                              |
|  - Read / Write / Size / Raw mode                   |
|  - Unix / BSD / Linux / Windows                     |
+-----------------------------------------------------+
```

| Package | Responsibility |
|---------|---------------|
| `cell` | Primitive cell data: glyph, width, style, hyperlink, trail flag. |
| `term` | Low-level terminal I/O abstraction and platform raw-mode handling. |
| `input` | Byte-stream → structured `Event` (key, mouse, paste, focus, resize, capability probe). |
| `screen` | Double-buffered grid, diff engine, and cursor state. |
| `render` | Dirty cells → ANSI escape sequences (SGR, cursor motion, alt-screen, sync). |
| `xui` | Engine coordination: open TTY, probe capabilities, run the event loop, render frames. |

## Data Flow

```
┌──────────────────────────────────────────────────────────────┐
│                        Terminal (TTY)                        │
│  raw bytes from keyboard, mouse, resize, capability replies  │
└──────────────────────────┬───────────────────────────────────┘
                           │ term.TTY.Read()
                           ▼
┌──────────────────────────────────────────────────────────────┐
│  input.Parser.Feed(buf)                                      │
│  - Decodes CSI / OSC / X10 / SGR mouse / bracketed paste     │
│  - Emits Event values (KeyEvent, MouseEvent, PasteEvent, …)  │
└──────────────────────────┬───────────────────────────────────┘
                           │ Loop.handle(ev)
                           ▼
┌──────────────────────────────────────────────────────────────┐
│  Loop                                                        │
│  - Reads on a background goroutine                           │
│  - CapEvent → vx.applyCap (updates terminal capabilities)    │
│  - Other events → events channel (NextEvent / TryEvent)      │
└──────────────────────────┬───────────────────────────────────┘
                           │ application calls:
                           ▼
┌──────────────────────────────────────────────────────────────┐
│  screen.SetCell(x, y, cell)                                  │
│  - Writes into the back buffer                               │
│  - Fills CJK continuation columns as trail cells             │
└──────────────────────────┬───────────────────────────────────┘
                           │ application calls:
                           ▼
┌──────────────────────────────────────────────────────────────┐
│  XUI.Render()                                                │
│    screen.Diff()  ──►  []cell.DirtyCell                      │
│    renderer.RenderDiff(w, dirty, cursor, …)                  │
│      - Encodes changed cells as ANSI sequences               │
│      - Skips trail pads to avoid CJK erasure bugs            │
│      - Writes synchronized frame to term.TTY                 │
└──────────────────────────────────────────────────────────────┘
```

### Step-by-step walkthrough

1. **Probe.** `XUI.QueryTerminal()` sends a burst of capability sequences (Kitty keyboard, DECRQM, DA1, XTVersion) and waits for the terminal to reply.
2. **Read.** `Loop.readLoop` continuously reads from the TTY and feeds bytes into `input.Parser`.
3. **Parse.** The parser recognizes escape sequences and converts them into typed events. `CapEvent` responses update `render.Caps` in place; everything else is posted to the application channel.
4. **Draw.** The application calls `screen.SetCell()` to stage content into the back buffer.
5. **Diff.** `screen.Diff()` compares the back buffer against the front buffer and emits only the rows or cells that actually changed.
6. **Render.** `renderer.RenderDiff()` encodes the dirty cells into ANSI, moves the cursor, applies style deltas, and writes the complete frame to the TTY.
7. **Present.** After a successful write, `screen.Present()` swaps the front and back buffers so the next diff starts from the new ground truth.


## Images

`XUI.NewImage` picks the best protocol the terminal reported, in this order:

| Protocol | Terminals | How the image is drawn |
|----------|-----------|------------------------|
| **kitty graphics** | kitty ≥ 0.28, Ghostty, wayst | Transmitted once as a PNG virtual placement; placed with unicode placeholders, so the image is made of cells: it scrolls, clips and moves with the window without re-transmitting. |
| **iTerm2 inline images** | iTerm2, WezTerm, mintty, VS Code, Konsole, Bobcat | One PNG (`OSC 1337 File`) sized in pixels to the cells it reserves. |
| **sixel** | xterm (`-ti 340`), foot, mlterm, mintty, Windows Terminal ≥ 1.22 | One sixel bitmap (`DCS`) over the cells it reserves. |
| **half-blocks** | every terminal | `▀`/`▄` cells with truecolor foreground and background; transparent pixels fall back to the terminal background. |

WezTerm, Konsole, contour and iTerm2 answer the kitty query but do not implement its unicode placeholders, so they get iTerm2 or sixel instead; Konsole also erases unrelated content with sixel and iTerm2, so it falls back to half-blocks.

```go
loop.Start()
vx.QueryTerminal(500 * time.Millisecond) // must run before NewImage

f, _ := os.Open("logo.png")
src, _ := xui.DecodeImage(f)
pic, _ := vx.NewImage(src) // graphics.Image: kitty, iTerm2, sixel or half-blocks
pic.Resize(40, 20)         // fit into 40×20 cells, aspect kept, never upscaled

win := vx.Window()
pic.Draw(win.Child(2, 1, 40, 20)) // every frame the image is visible
vx.Render()
```

- **Detection.** The probe asks for the kitty graphics protocol (`ESC _ G a=q`), sixel (DA1 attribute `4` and XTSMGRAPHICS), iTerm2 (DA1 `1337`, or its `ReportCellSize` reply), XTVERSION (terminal quirks), and the cell size in pixels (`CSI 16 t`; iTerm2 reports points and a display scale instead). It ends with the Device Status Report, which every terminal implements, so the round finishes as soon as the replies are in. `Caps()` exposes everything that was learned, `ImageProtocol()` what was picked, and `SetImageProtocol` / `SetCellPixelSize` override it.
- **Cell size.** Pixel-addressed protocols scale images to whole cells. The size comes from `CSI 16 t`, then iTerm2's report, then the TTY ioctl (which macOS terminals and tmux panes leave at zero). Without a cell size only half-blocks render.
- **tmux.** Inside tmux (DA2 type 84 or `$TMUX`), `QueryTerminal` switches on the pane's `allow-passthrough` and repeats the graphics probes wrapped in `ESC Ptmux;`, so the answers come from the terminal underneath; every image sequence is wrapped the same way. `Options.DisableTmuxPassthrough` opts out.
- **Resizing.** `ResizeTo(ResizeOptions{Mode, Filter, Crop}, w, h)` fits (default), scales or crops into a cell area, resamples with a nearest or triangle filter, composites transparency onto `SetImageBackground` when set, and pads to whole cells. Re-encoding happens only when the area, the cell size or the options change, so calling it every frame is free.
- **Clipping.** Kitty and half-block images are cells and clip to the window they are drawn into. Sixel and iTerm2 images are single bitmaps and are skipped when they do not fit the window.
- **Kitty ids.** A re-encode uploads to the same id, which blanks the image until the upload completes. `SetKittyAlternateIDs(true)` uploads the replacement under a second id, so the old image stays visible meanwhile.

`go run ./cmd/image picture.png` shows the detected protocol and cell size, and cycles through the protocols with `p`.

## License

Apache License 2.0 — see [LICENSE](LICENSE).
