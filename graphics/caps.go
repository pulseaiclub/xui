package graphics

import (
	"image/color"
	"math"
	"slices"
	"strings"
)

// ProtocolType enumerates the image rendering backends.
type ProtocolType int

const (
	// ProtocolHalfblocks renders with half-block cells and foreground and
	// background colors. It works on every terminal and needs no font size.
	ProtocolHalfblocks ProtocolType = iota
	// ProtocolSixel renders with the sixel graphics protocol (DCS): xterm,
	// foot, mlterm, mintty, Windows Terminal.
	ProtocolSixel
	// ProtocolKitty renders with the kitty graphics protocol (APC) through
	// unicode placeholders: kitty, Ghostty, wayst.
	ProtocolKitty
	// ProtocolIterm2 renders with the iTerm2 inline-image protocol
	// (OSC 1337): iTerm2, WezTerm, mintty, VS Code.
	ProtocolIterm2
)

func (p ProtocolType) String() string {
	switch p {
	case ProtocolSixel:
		return "sixel"
	case ProtocolKitty:
		return "kitty"
	case ProtocolIterm2:
		return "iterm2"
	default:
		return "halfblocks"
	}
}

// Next cycles through the protocols in the picker's order of priority,
// wrapping around to halfblocks.
func (p ProtocolType) Next() ProtocolType {
	switch p {
	case ProtocolHalfblocks:
		return ProtocolSixel
	case ProtocolSixel:
		return ProtocolKitty
	case ProtocolKitty:
		return ProtocolIterm2
	default:
		return ProtocolHalfblocks
	}
}

// FontSize is the size of one character cell in pixels.
type FontSize struct {
	Width, Height int
}

// Iterm2CellSize is iTerm2's answer to ReportCellSize: the cell size in
// points, with the display scale that turns it into device pixels.
type Iterm2CellSize struct {
	Width, Height float64
	Scale         float64
	HasScale      bool
}

// Capabilities is what a terminal reported about image rendering. The zero
// value is a terminal that supports nothing: halfblocks, no font size.
type Capabilities struct {
	// Kitty: the terminal answered the kitty graphics query with OK.
	Kitty bool
	// Sixel: DA1 attribute 4, or XTSMGRAPHICS status 0.
	Sixel bool
	// Iterm2: DA1 attribute 1337 (Bobcat).
	Iterm2 bool
	// RectangularOps: DA1 attribute 28.
	RectangularOps bool
	// Tmux: the probes are answered by tmux, which answers for the terminal.
	Tmux bool
	// XTVersion is the terminal name and version, which some protocol
	// decisions are made on.
	XTVersion string

	// CellSize is the CSI 16 t report, in pixels.
	CellSize    FontSize
	HasCellSize bool

	// Iterm2CellSize is the ReportCellSize answer; only iTerm2-family
	// terminals give one, which makes it the iTerm2 protocol signal.
	Iterm2CellSize    Iterm2CellSize
	HasIterm2CellSize bool

	// Background is the terminal's default background color (OSC 11).
	Background    color.NRGBA
	HasBackground bool
}

// SelectProtocol returns the protocol to render with, and whether the
// terminal supports one at all. The order of priority is kitty, iTerm2,
// sixel; halfblocks is the fallback for a terminal that reports none, or
// only protocols on blacklist.
//
// Protocols known to be broken in the terminal that XTVERSION named are left
// out as well, see [Capabilities.Blacklisted].
func (c Capabilities) SelectProtocol(blacklist ...ProtocolType) (ProtocolType, bool) {
	proto, _ := c.pick(blacklist)
	return proto, proto != ProtocolHalfblocks
}

// pick also reports whether the iTerm2 cell size applies, which is only
// the case when the iTerm2 protocol is the one selected.
func (c Capabilities) pick(blacklist []ProtocolType) (proto ProtocolType, iterm2Size bool) {
	blacklisted := c.Blacklisted(blacklist)
	blocked := func(p ProtocolType) bool { return slices.Contains(blacklisted, p) }

	// Sixel only when kitty is not supported, or blacklisted: the terminals
	// that answer the kitty query implement it in addition to sixel.
	if c.Kitty && !blocked(ProtocolKitty) {
		proto = ProtocolKitty
	} else if c.Sixel && !blocked(ProtocolSixel) {
		proto = ProtocolSixel
	}
	// iTerm2 outranks sixel whatever the reply order, but never kitty.
	if proto != ProtocolKitty && (c.Iterm2 || c.HasIterm2CellSize) && !blocked(ProtocolIterm2) {
		proto = ProtocolIterm2
		iterm2Size = c.HasIterm2CellSize
	}
	return proto, iterm2Size
}

// Blacklisted returns blacklist plus the protocols that are known to be
// broken in the terminal XTVERSION named:
//
//   - WezTerm, Konsole, contour and iTerm2 implement the kitty graphics
//     protocol without its unicode placeholders, which is how images are
//     placed here; their native iTerm2 or sixel support is used instead.
//   - Konsole erases unrelated images to the right and clears one extra
//     cell with sixel and iTerm2, so it falls back to halfblocks.
//
// Inside tmux the name is the terminal underneath, when that answered the
// wrapped XTVERSION query.
func (c Capabilities) Blacklisted(blacklist []ProtocolType) []ProtocolType {
	out := slices.Clone(blacklist)
	name := c.XTVersion
	switch {
	case strings.HasPrefix(name, "Konsole "):
		out = append(out, ProtocolSixel, ProtocolIterm2, ProtocolKitty)
	case strings.HasPrefix(name, "WezTerm "),
		strings.HasPrefix(name, "contour "),
		strings.HasPrefix(name, "iTerm2 "):
		out = append(out, ProtocolKitty)
	}
	return out
}

// FontSize returns the size of one cell in pixels, and false when the
// terminal gave no usable size. It comes from the CSI 16 t report, except in
// iTerm2, which is settled from its ReportCellSize answer instead:
//
//   - before 3.7.5 iTerm2 does not answer CSI 16 t, but reports the cell
//     size in points with the display scale;
//   - newer versions answer CSI 16 t with the points rounded to integers,
//     which is recognized by the rounded points matching that report, and
//     the exact device pixels are points × 2.
//
// Every other terminal answers CSI 16 t in device pixels and keeps it.
func (c Capabilities) FontSize() (FontSize, bool) {
	font, hasFont := c.CellSize, c.HasCellSize
	if _, iterm2Size := c.pick(nil); iterm2Size {
		size := c.Iterm2CellSize
		switch {
		case !hasFont && size.HasScale:
			if fromPoints, ok := fontSizeFromPoints(size.Width, size.Height, size.Scale); ok {
				font, hasFont = fromPoints, true
			}
		case hasFont && size.HasScale && size.Scale == 2 &&
			int(math.Round(size.Width)) == c.CellSize.Width && int(math.Round(size.Height)) == c.CellSize.Height:
			if fromPoints, ok := fontSizeFromPoints(size.Width, size.Height, 2); ok {
				font = fromPoints
			}
		}
	}
	return font, hasFont
}

// fontSizeFromPoints converts a cell size in points to device pixels,
// rounding down so that images never overflow the cell. False when either
// side is not a usable size: zero, negative, NaN, or too large.
func fontSizeFromPoints(width, height, scale float64) (FontSize, bool) {
	toPixels := func(points float64) (int, bool) {
		pixels := int(math.Floor(points * scale))
		if pixels <= 0 || pixels >= 1<<16 {
			return 0, false
		}
		return pixels, true
	}
	w, ok := toPixels(width)
	if !ok {
		return FontSize{}, false
	}
	h, ok := toPixels(height)
	if !ok {
		return FontSize{}, false
	}
	return FontSize{Width: w, Height: h}, true
}
