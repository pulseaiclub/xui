package xui

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/graphics"
	"github.com/pulseaiclub/xui/input"
	"github.com/pulseaiclub/xui/render"
)

// QueryTerminal sends the capability probes and waits up to timeout per round.
// It returns once the terminal has answered or dropped every query of a round.
//
// One round asks for everything at once (see probeQueries) and ends with the
// Device Status Report, which every terminal implements, so the wait ends as
// soon as the replies are in rather than always lasting the full timeout.
// The Loop must be running: the replies arrive as input.
//
// Inside tmux the first round is answered by tmux itself. Secondary Device
// Attributes then names tmux (type 84), tmux's allow-passthrough is switched
// on, and the graphics queries are repeated wrapped in tmux's passthrough so
// the terminal underneath answers them: the kitty graphics protocol, sixel,
// XTVERSION, the cell size in pixels and the background color all come from
// the terminal, not from tmux.
func (vx *XUI) QueryTerminal(timeout time.Duration) {
	vx.queryRound(timeout, false)

	vx.mu.Lock()
	tmux := vx.caps.Tmux && !vx.opts.DisableTmuxPassthrough
	vx.mu.Unlock()
	if tmux {
		enableTmuxPassthrough()
		vx.queryRound(timeout, true)
	}

	vx.mu.Lock()
	vx.renderer.UpdateCaps(vx.caps)
	vx.mu.Unlock()

	vx.enableDetectedFeatures()
}

// queryRound writes one set of probes and waits for its terminator reply.
func (vx *XUI) queryRound(timeout time.Duration, tmux bool) {
	_, _ = vx.tty.Write([]byte(probeQueries(tmux)))

	vx.mu.Lock()
	vx.queryDone = make(chan struct{})
	done := vx.queryDone
	vx.mu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// probeQueries builds one round of probes.
//
// Graphics queries come first, then the keyboard and mode probes, and Primary
// Device Attributes last: terminals answer in order, so by the time DA1 (or
// the final DSR, implemented by every terminal) arrives, everything before it
// has been answered or dropped and the round is complete.
//
// With tmux set, the round is the graphics subset only, each query wrapped in
// tmux's passthrough escape, and without the Secondary Device Attributes query
// that already identified tmux in the plain round.
func probeQueries(tmux bool) string {
	var b strings.Builder
	write := func(seq string) {
		if tmux {
			seq = graphics.TmuxPassthrough(seq)
		}
		b.WriteString(seq)
	}
	write(render.SeqKittyGraphicsQuery)
	write(render.SeqSixelQuery)
	if !tmux {
		write(render.SeqSecondaryDA)
	}
	write(render.SeqXTVersion)
	write(render.SeqCellSize)
	write(render.SeqIterm2CellSize)
	write(render.SeqBackgroundColor)
	if !tmux {
		b.WriteString(render.SeqKittyKBQuery)
		b.WriteString(render.SeqDECRQMSync)
		b.WriteString(render.SeqDECRQMUnicode)
		b.WriteString(render.SeqDECRQMKittyPasteEvents)
	}
	write(render.SeqPrimaryDA)
	write(render.SeqDSR)
	return b.String()
}

// enableTmuxPassthrough turns on allow-passthrough for the tmux pane. It is
// off by default, and without it tmux drops every wrapped graphics sequence,
// so no image would reach the terminal. Best effort: an older tmux or a
// read-only session just leaves images unrendered. A variable so tests do not
// touch a real tmux session.
var enableTmuxPassthrough = func() {
	cmd := exec.Command("tmux", "set", "-p", "allow-passthrough", "on")
	_ = cmd.Run()
}

// enableDetectedFeatures turns on Kitty keyboard / unicode / mouse / paste
// based on caps (and always enables modifyOtherKeys as a Shift+Enter fallback).
func (vx *XUI) enableDetectedFeatures() {
	vx.mu.Lock()
	caps := vx.caps
	pushKitty := caps.KittyKeyboard && !vx.kittyPushed
	if pushKitty {
		vx.kittyPushed = true
	}
	vx.mu.Unlock()

	var enable strings.Builder
	if caps.Unicode {
		enable.WriteString(render.SeqUnicodeSet)
	}
	if pushKitty {
		enable.WriteString(render.SeqKittyKBPush)
	}
	// Enables modifyOtherKeys mode 2 so Shift+Enter arrives as CSI 27;2;13~
	// when Kitty keyboard is unavailable (e.g. some tmux setups).
	enable.WriteString(render.SeqModifyOtherKeysSet)
	if s := enable.String(); s != "" {
		_, _ = vx.tty.Write([]byte(s))
	}
	if vx.opts.Mouse {
		_ = vx.EnableMouse()
	}
	// Mode 5522 replaces bracketed paste: a 5522-capable terminal must not
	// send both for one paste, and the app-level text path is served by the
	// clipboard read instead. Only 2004 stays for terminals without 5522.
	if vx.opts.KittyPasteEvents && vx.caps.KittyPasteEvents {
		_ = vx.EnableKittyPasteEvents()

	} else if vx.opts.BracketedPaste {
		_ = vx.EnableBracketedPaste()
	}
}

func (vx *XUI) applyCap(e input.CapEvent) {
	var pushKitty bool
	vx.mu.Lock()
	switch e.Kind {
	case input.CapDA1:
		// DA1 only proves the terminal answers queries, not color depth
		// (Linux console replies ESC[?6c but is 16-color). Beyond that it
		// advertises optional features: 4 = sixel, 28 = rectangular area
		// operations, 1337 = iTerm2 inline images (Bobcat).
		vx.finishQuery()
		if params := csiParams(e.Data); len(params) > 1 {
			for _, feature := range params[1:] {
				switch feature {
				case 4:
					vx.caps.Sixel = true
				case 28:
					vx.caps.RectangularOps = true
				case 1337:
					vx.caps.Iterm2 = true
				}
			}
		}
	case input.CapDA2:
		// Secondary Device Attributes: type 84 ("T") is tmux answering in
		// the terminal's place.
		if params := csiParams(e.Data); len(params) > 0 && params[0] == 84 {
			vx.caps.Tmux = true
		}
	case input.CapDSR:
		vx.finishQuery()
	case input.CapKittyKB:
		vx.caps.KittyKeyboard = true
		// Late reply after QueryTerminal finished: push now (once).
		if vx.queryDone != nil {
			select {
			case <-vx.queryDone:
				if !vx.kittyPushed {
					vx.kittyPushed = true
					pushKitty = true
				}
			default:
				// Still querying; enableDetectedFeatures will push.
			}
		}
	case input.CapDECRQM:
		switch e.Data {
		case "\x1b[?2026;1$y", "\x1b[?2026;2$y":
			vx.caps.SyncOutput = true
		case "\x1b[?2027;1$y", "\x1b[?2027;2$y":
			vx.caps.Unicode = true
		case "\x1b[?5522;1$y", "\x1b[?5522;2$y", "\x1b[?5522;3$y":
			vx.caps.KittyPasteEvents = true

		}
	case input.CapKittyGraphics:
		// Only an explicit OK counts: terminals that recognize the APC but
		// refuse it answer with an error code (EINVAL, ENOTSUPPORTED), which
		// must not be read as support.
		if strings.HasSuffix(e.Data, ";OK") {
			vx.caps.KittyGraphics = true
		}
	case input.CapSixel:
		vx.caps.Sixel = true
	case input.CapXTVersion:
		// XTVERSION responders (xterm/kitty/wezterm/ghostty/…) are
		// truecolor-era terminals; upgrade unless the user hard-capped.
		if !vx.colorForced && vx.caps.ColorLevel < cell.ColorTrue {
			vx.caps.ColorLevel = cell.ColorTrue
		}
		if e.Data != "" {
			vx.caps.XTVersion = e.Data
		}
	case input.CapCellSize:
		// CSI 6 ; height ; width t
		if params := csiParams(e.Data); len(params) == 3 {
			vx.caps.CellHeight, vx.caps.CellWidth = params[1], params[2]
		}
	case input.CapIterm2CellSize:
		if w, h, scale, hasScale, ok := parseIterm2CellSize(e.Data); ok {
			vx.caps.Iterm2CellSize = true
			vx.caps.Iterm2CellWidth, vx.caps.Iterm2CellHeight = w, h
			vx.caps.Iterm2Scale, vx.caps.Iterm2HasScale = scale, hasScale
		}
	case input.CapBackground:
		if c, ok := parseRGBSpec(e.Data); ok {
			vx.caps.Background, vx.caps.HasBackground = c, true
		}
	}
	vx.renderer.UpdateCaps(vx.caps)
	vx.mu.Unlock()

	if pushKitty {
		_, _ = vx.tty.Write([]byte(render.SeqKittyKBPush))
	}
}

// finishQuery marks the current probe round as answered. The caller holds mu.
func (vx *XUI) finishQuery() {
	if vx.queryDone == nil {
		return
	}
	select {
	case <-vx.queryDone:
	default:
		close(vx.queryDone)
	}
}

// Tmux reports whether graphics sequences are wrapped for tmux passthrough,
// which is the case when the probes were answered by tmux or $TMUX is set.
func (vx *XUI) Tmux() bool {
	vx.mu.Lock()
	defer vx.mu.Unlock()
	return vx.caps.Tmux && !vx.opts.DisableTmuxPassthrough
}

// csiParams returns the numeric parameters of a CSI reply such as
// "\x1b[?62;4;28c", without the introducer marker and the final byte. A
// parameter that is not a plain number reads as 0, as in the terminal.
func csiParams(raw string) []int {
	raw = strings.TrimPrefix(raw, "\x1b[")
	raw = strings.TrimLeft(raw, "<=>?")
	end := 0
	for end < len(raw) && raw[end] < 0x40 {
		end++
	}
	var out []int
	for _, field := range strings.Split(raw[:end], ";") {
		n, _ := strconv.Atoi(field)
		out = append(out, n)
	}
	return out
}

// parseIterm2CellSize decodes iTerm2's ReportCellSize reply
// "height;width[;scale]". The size is in points and the scale turns it into
// device pixels; the scale is optional, and an unparsable one counts as
// absent. Zero, negative or non-finite sizes are not a usable answer.
func parseIterm2CellSize(data string) (width, height, scale float64, hasScale, ok bool) {
	parts := strings.Split(data, ";")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, false, false
	}
	var err error
	if height, err = strconv.ParseFloat(parts[0], 64); err != nil {
		return 0, 0, 0, false, false
	}
	if width, err = strconv.ParseFloat(parts[1], 64); err != nil {
		return 0, 0, 0, false, false
	}
	if width <= 0 || height <= 0 || width > 1e4 || height > 1e4 {
		return 0, 0, 0, false, false
	}
	if len(parts) == 3 {
		if scale, err = strconv.ParseFloat(parts[2], 64); err != nil || scale <= 0 || scale > 1e3 {
			scale = 0
		} else {
			hasScale = true
		}
	}
	return width, height, scale, hasScale, true
}

// parseRGBSpec decodes an X11 color reply "rgb:rrrr/gggg/bbbb" with one to
// four hex digits per channel, scaled to 8 bits per channel.
func parseRGBSpec(spec string) (cell.Color, bool) {
	rest, ok := strings.CutPrefix(spec, "rgb:")
	if !ok {
		return cell.Color{}, false
	}
	channels := strings.Split(rest, "/")
	if len(channels) != 3 {
		return cell.Color{}, false
	}
	var rgb [3]uint8
	for i, hex := range channels {
		if len(hex) < 1 || len(hex) > 4 {
			return cell.Color{}, false
		}
		v, err := strconv.ParseUint(hex, 16, 32)
		if err != nil {
			return cell.Color{}, false
		}
		max := uint64(1)<<(4*len(hex)) - 1
		rgb[i] = uint8((v*255 + max/2) / max)
	}
	return cell.RGBColor(rgb[0], rgb[1], rgb[2]), true
}

// tmuxFromEnv reports whether the process runs inside tmux ($TMUX). The
// probes confirm it, but this already tells New() to wrap graphics sequences
// when QueryTerminal is never called.
func tmuxFromEnv() bool { return os.Getenv("TMUX") != "" }
