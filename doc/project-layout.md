# Project Layout

Module `github.com/pulseaiclub/xui` — Go 1.26.3, standard library only (no external dependencies).

The root package is the engine; everything under a subdirectory is a peer package it coordinates.

```
xui/
├── xui.go                        # XUI engine struct + Options (Mouse, BracketedPaste,
│                                 #   KittyPasteEvents mode 5522, EscDelay)
├── loop.go                       # Loop: background TTY reader, parser feed, ESC-delay
│                                 #   timer, event channel (NextEvent / TryEvent)
├── caps.go                       # color-level detection from env (FORCE_COLOR > NO_COLOR
│                                 #   > TERM=dumb > WT_SESSION > COLORTERM > TERM)
├── alias.go                      # package doc + core type aliases (single-import API)
├── graphics.go                   # engine image API: NewImage picks kitty > sixel > half-block
├── clipboard.go                  # CopyToClipboard: OSC 52 first, platform tools as fallback
├── clipboard5522.go              # kitty paste-events (private mode 5522) clip client
├── clipboard_nonwindows.go       # clipboard via pbcopy / wl-copy / xclip
├── clipboard_windows.go          # clipboard via the native UTF-16 API
├── winch_unix.go                 # SIGWINCH → resize plumbing
├── winch_windows.go              # console resize event plumbing
├── sync_capability_integration_test.go   # cross-package capability probe test
├── cmd/hello/                    # minimal runnable example (go run ./cmd/hello)
│
├── cell/                         # Cell, Style, Color/ColorLevel, grapheme segmentation,
│                                 #   Unicode width, hyperlink, CJK trail flag
├── term/                         # TTY abstraction: Read / Write / Size / raw mode,
│                                 #   per-platform (linux, bsd, unix, windows)
├── input/                        # byte-stream parser → Key / Mouse / Paste / Focus /
│                                 #   Resize / Cap events (CSI, OSC, X10, SGR mouse, …)
├── screen/                       # double-buffered cell grid, Diff → DirtyCell,
│                                 #   cursor state, Window view API (Print/Clear/Fill/Child)
├── render/                       # DirtyCell → ANSI: SGR, cursor motion, alt screen,
│                                 #   synchronized output, Caps state
├── graphics/                     # image protocols: kitty graphics (APC), sixel (DCS),
│                                 #   half-block cells + per-frame placement diff
└── doc/                          # long-form docs (this file)
```

## Layering

Dependencies point downward: `xui` (root) coordinates `screen` + `render` + `input` + `term`;
`screen`/`render` build on `cell`; `graphics` is a peer package — applications hold `Image`
values and draw them into a window, while the engine implements `graphics.Engine` and reconciles
image placements on every `Render` (control writes go straight to `term.TTY`).

## Platform files

Files with `_windows` / `_unix` / `_bsd` / `_linux` suffixes are build-tagged variants of the same
behavior (raw mode, clipboard, resize). When editing one variant, check the others for parity.

## Related docs

- `README.md` — overview, install, quick start, architecture (mermaid), data flow
- `AGENTS.md` — repo conventions and invariants for AI agents
