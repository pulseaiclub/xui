package xui

import (
	"fmt"
	"image/color"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/graphics"
	"github.com/pulseaiclub/xui/render"
	"github.com/pulseaiclub/xui/screen"
	"github.com/pulseaiclub/xui/term"
)

// Options configures XUI.
type Options struct {
	Mouse          bool
	BracketedPaste bool
	// KittyPasteEvents opts in to the kitty paste-events mode (private mode
	// 5522). When the terminal supports it, user paste actions arrive as
	// OSC 5522 MIME listings and the clipboard content is fetched
	// automatically, surfacing as KittyPasteEvent (images and text alike).
	// Terminals without 5522 fall back to BracketedPaste. Requires
	// kitty >= 0.44.1.
	KittyPasteEvents bool

	// EscDelay is how long a lone ESC waits for the rest of an escape sequence
	// before it is delivered as the Escape key. Zero uses DefaultEscDelay;
	// negative disables the timeout, leaving a bare Esc buffered until the next
	// key arrives and merges with it as Alt+key. Raise it on a slow link, where
	// the bytes of one sequence can arrive far apart.
	EscDelay time.Duration

	// DisableTmuxPassthrough opts out of tmux support for images. By default,
	// inside tmux, QueryTerminal switches on the pane's allow-passthrough and
	// graphics sequences are wrapped in tmux's passthrough escape so they
	// reach the terminal. Set it when the app must not touch tmux options.
	DisableTmuxPassthrough bool
}

// XUI is the core TUI engine: screen, capabilities, and render.
type XUI struct {
	tty      term.TTY
	screen   *screen.Screen
	renderer *render.Renderer
	caps     render.Caps
	opts     Options

	altScreen   bool
	kittyPushed bool
	// kittyPasteEvents is true while mode 5522 is on; Close resets it.
	kittyPasteEvents bool

	// clip assembles kitty clipboard packets and runs read requests.
	clip *clipClient

	mu sync.Mutex

	// colorForced is true when the user set a hard color ceiling
	// (FORCE_COLOR numeric / NO_COLOR / TERM=dumb / SetColorLevel).
	// In-band probes must not raise ColorLevel past that intent.
	colorForced bool

	// graphicsNext accumulates image placements drawn since the last Render;
	// graphicsLast remembers what was written. Both are owned by the UI
	// goroutine (Draw + Render), the same one that touches screen.
	graphicsNext []*graphics.Placement
	graphicsLast []*graphics.Placement
	graphicsID   uint64
	refresh      bool

	// imageProtocol is the protocol NewImage renders with when forced by
	// SetImageProtocol; otherwise it is picked from caps on demand.
	imageProtocol       graphics.ProtocolType
	imageProtocolForced bool
	// cellW/cellH override the detected cell size when non-zero
	// (SetCellPixelSize).
	cellW, cellH       int
	imageBackground    color.NRGBA
	hasImageBackground bool
	kittyOpts          graphics.KittyOptions

	queryDone chan struct{}
	winchCh   chan os.Signal
	stopWinch chan struct{}
}

// New opens the TTY and creates a XUI instance.
func New(opts Options) (*XUI, error) {
	tty, err := term.OpenTTY()
	if err != nil {
		return nil, err
	}
	if err := tty.MakeRaw(); err != nil {
		_ = tty.Close()
		return nil, fmt.Errorf("xui: make raw: %w", err)
	}
	cols, rows, _ := tty.Size()
	vx := &XUI{
		tty:       tty,
		screen:    screen.NewScreen(cols, rows),
		renderer:  render.NewRenderer(),
		opts:      opts,
		queryDone: make(chan struct{}),
		stopWinch: make(chan struct{}),
	}
	vx.caps.ColorLevel, vx.colorForced = detectColorLevel()
	vx.caps.Tmux = tmuxFromEnv()
	vx.clip = newClipClient(vx)
	vx.clip.start()
	vx.renderer.UpdateCaps(vx.caps)
	return vx, nil
}

// Close restores the terminal and releases resources.
func (vx *XUI) Close() error {
	vx.stopWinchSignals()
	vx.mu.Lock()
	defer vx.mu.Unlock()
	var b strings.Builder
	if vx.opts.Mouse {
		b.WriteString(render.SeqMouseReset)
	}
	if vx.kittyPasteEvents {
		b.WriteString(render.SeqKittyPasteEventsReset)
		vx.kittyPasteEvents = false
	}

	if vx.opts.BracketedPaste {
		b.WriteString(render.SeqBracketedPasteReset)
	}
	if vx.kittyPushed {
		b.WriteString(render.SeqKittyKBPop)
		vx.kittyPushed = false
	}
	b.WriteString(render.SeqModifyOtherKeysReset)
	if vx.caps.Unicode {
		b.WriteString(render.SeqUnicodeReset)
	}
	if vx.caps.InBandResize {
		b.WriteString(render.SeqInBandResizeReset)
	}
	if vx.altScreen {
		b.WriteString(render.ExitAltScreenSeq())
		vx.altScreen = false
	} else {
		b.WriteString(render.SeqSGRReset)
		b.WriteString(render.SeqShowCursor)
	}
	_, _ = vx.tty.Write([]byte(b.String()))
	return vx.tty.Close()
}

// Caps returns the current capability set.
func (vx *XUI) Caps() render.Caps {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	return vx.caps
}

// Screen returns the underlying screen.
func (vx *XUI) Screen() *screen.Screen { return vx.screen }

// Window returns a full-screen Window for drawing.
func (vx *XUI) Window() screen.Window { return screen.NewWindow(vx.screen) }

// EnterAltScreen switches to the alternate screen buffer.
func (vx *XUI) EnterAltScreen() error {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	if vx.altScreen {
		return nil
	}
	_, err := vx.tty.Write([]byte(render.EnterAltScreenSeq()))
	if err != nil {
		return err
	}
	vx.altScreen = true
	vx.renderer.ResetState()
	vx.screen.MarkRefresh()
	vx.refresh = true // alt screen starts empty: every placement must be re-emitted
	return nil
}

// ExitAltScreen leaves the alternate screen buffer.
func (vx *XUI) ExitAltScreen() error {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	if !vx.altScreen {
		return nil
	}
	_, err := vx.tty.Write([]byte(render.ExitAltScreenSeq()))
	vx.altScreen = false
	vx.renderer.ResetState()
	return err
}

// EnableMouse turns on mouse tracking.
func (vx *XUI) EnableMouse() error {
	vx.opts.Mouse = true
	_, err := vx.tty.Write([]byte(render.SeqMouseSet))
	return err
}

// EnableBracketedPaste turns on bracketed paste.
func (vx *XUI) EnableBracketedPaste() error {
	vx.opts.BracketedPaste = true
	_, err := vx.tty.Write([]byte(render.SeqBracketedPasteSet))
	return err
}

// EnableKittyPasteEvents turns on the kitty paste-events mode (5522), which
// replaces bracketed paste for user paste actions: the terminal then sends
// OSC 5522 MIME listings the engine turns into KittyPasteEvent.
func (vx *XUI) EnableKittyPasteEvents() error {
	vx.mu.Lock()
	vx.kittyPasteEvents = true
	vx.mu.Unlock()
	_, err := vx.tty.Write([]byte(render.SeqKittyPasteEventsSet))
	return err
}

// SetColorLevel overrides the color capability (tests or unusual terminals).
// The level becomes a hard ceiling: subsequent probes will not raise it.
func (vx *XUI) SetColorLevel(level cell.ColorLevel) {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	vx.caps.ColorLevel = level
	vx.colorForced = true
	vx.renderer.UpdateCaps(vx.caps)
}

// ColorLevel returns the effective color capability.
func (vx *XUI) ColorLevel() cell.ColorLevel {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	return vx.caps.ColorLevel
}

// Resize updates the screen. Must be called on the main goroutine.
// Always clears the TTY and marks a full refresh: duplicate SIGWINCH with the
// same cols/rows is common (e.g. Ghostty drag end), and clearing without
// MarkRefresh leaves Diff empty → blank screen until the next forced paint.
func (vx *XUI) Resize(cols, rows int) {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	vx.screen.Resize(cols, rows)
	vx.renderer.ResetState()
	// Home + ED 0 instead of CSI 2J: 2J pushes the viewport into scrollback
	// on Windows Terminal / VS Code, leaving a stale snapshot behind.
	_, _ = vx.tty.Write([]byte(render.SeqHome + render.SeqEraseDown))
	vx.screen.MarkRefresh()
	vx.refresh = true // the clear wiped placements; re-emit all on the next frame
}

// ResizeToTTY queries the TTY size and resizes.
func (vx *XUI) ResizeToTTY() {
	cols, rows, err := vx.tty.Size()
	if err != nil {
		return
	}
	vx.Resize(cols, rows)
}

// cellPixelSize returns the pixel size of one cell that images are scaled
// for. Pixel-addressed graphics (kitty, iTerm2, sixel) need it; (0, 0) means
// it is unknown and block cells are used. The caller holds mu.
//
// Sources, most precise first: the SetCellPixelSize override; the cell size
// the terminal reported (CSI 16 t, or iTerm2's ReportCellSize); and the TTY
// ioctl's window pixel size divided by the cell count, which Linux terminals
// fill in but macOS ones and tmux panes leave at zero.
func (vx *XUI) cellPixelSize() (int, int) {
	if vx.cellW > 0 && vx.cellH > 0 {
		return vx.cellW, vx.cellH
	}
	if font, ok := vx.imageCapabilities().FontSize(); ok {
		return font.Width, font.Height
	}
	xpix, ypix, err := vx.tty.PixelSize()
	if err != nil {
		return 0, 0
	}
	cols, rows := vx.screen.Size()
	if cols == 0 || rows == 0 || xpix == 0 || ypix == 0 {
		return 0, 0
	}
	return xpix / cols, ypix / rows
}

// CellPixelSize returns the pixel size of one cell; (0, 0) when unknown.
func (vx *XUI) CellPixelSize() (int, int) {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	return vx.cellPixelSize()
}

// Render diffs the screen, reconciles graphics placements, and writes ANSI
// to the TTY. Placements (kitty/sixel images) live outside the cell grid, so
// they are reconciled before the cell diff: stale placements are deleted,
// new ones written, identical ones left alone.
func (vx *XUI) Render() error {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	dirty := vx.screen.Diff()
	vx.graphicsLast = graphics.ReconcilePlacements(vx.tty, vx.graphicsLast, vx.graphicsNext, vx.refresh)
	vx.graphicsNext = nil
	vx.refresh = false
	cx, cy, vis, shape := vx.screen.Cursor()
	_, err := vx.renderer.RenderDiff(vx.tty, dirty, cx, cy, vis, shape)
	if err != nil {
		return err
	}
	vx.screen.Present()
	return nil
}

// QueueRefresh forces a full redraw on the next Render: the whole cell grid
// and every graphics placement are re-emitted. Placements are re-created but
// images are not re-uploaded: the terminal's graphics store survives
// clear-screen and alt-screen switches on kitty/wezterm/ghostty.
func (vx *XUI) QueueRefresh() {
	vx.refresh = true
	vx.screen.MarkRefresh()
}

// WriteRaw writes bytes directly to the TTY.
func (vx *XUI) WriteRaw(p []byte) (int, error) { return vx.tty.Write(p) }

// NotifyWinsize starts delivering ResizeEvents to loop on size changes
// (SIGWINCH on unix; console-size polling on Windows).
func (vx *XUI) NotifyWinsize(loop *Loop) { vx.startWinchSignals(loop) }
