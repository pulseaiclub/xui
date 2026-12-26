# AGENTS.md

Guidance for AI agents working in this repository.

## Project

XUI is a high-performance, differential terminal UI (TUI) toolkit for Go.
Module: `github.com/pulseaiclub/xui` (Go 1.26.3, **zero external dependencies** — stdlib only).
See `README.md` for the user-facing overview and `doc/project-layout.md` for the file map.

## Commands

- `go build ./...` — build all packages
- `go test ./...` — run all tests (run the whole tree; CJK/renderer bugs surface across packages)
- `go run ./cmd/hello` — minimal example app
- `gofmt -l .` / `go vet ./...` — hygiene checks

## Layout (summary)

Root package `xui` is the engine (XUI struct, Loop, caps, Window API, clipboard, image API).
Subpackages: `cell` (cell/style/color/width), `term` (TTY I/O per platform), `input` (byte-stream
parser → events), `screen` (double-buffered grid, diff, Window views), `render` (dirty cells → ANSI),
`graphics` (kitty/sixel/half-block image protocols + placement diff).

## Conventions

- Commits use conventional style with a lowercase subject: `feat:`, `fix:`, `docs:`, …
- Platform code comes in suffix sets (`_windows`, `_unix`, `_bsd`, `_linux`). When changing one
  variant, check the others for parity (e.g. clipboard, winch, tty raw mode).
- Tests sit next to the code (`*_test.go`); repo-root `*_test.go` files are cross-package
  integration tests (e.g. `sync_capability_integration_test.go`).

## Invariants (do not break)

- **CJK trail cells.** Wide glyphs fill their continuation columns with trail cells. The diff
  engine and renderer must account for them; the renderer skips trail pads — dropping that
  reintroduces the classic wide-glyph erasure bug (regression tests: `cell/`, `screen/`,
  `render/` `cjk_*_test.go`).
- **Double buffering.** `screen.SetCell` writes the back buffer; `screen.Diff` emits only changed
  cells; `screen.Present` swaps buffers only after a successful `Render`.
- **Capability replies.** `CapEvent` responses are applied to `render.Caps` in place on the read
  goroutine; every other event is posted to the application channel (`Loop.NextEvent`/`TryEvent`).
- **Color level.** Env detection precedence is `FORCE_COLOR` > `NO_COLOR` > `TERM=dumb` >
  `WT_SESSION` > `COLORTERM` > `TERM`. A forced ceiling (`colorForced`) must never be exceeded by
  in-band probes.
- **Esc ambiguity.** A lone ESC byte is ambiguous; `Loop` waits `EscDelay` (default 50ms) for the
  rest of a sequence before delivering Escape. Negative delay disables the timeout.
