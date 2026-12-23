// Package graphics implements terminal image protocols — kitty graphics
// (APC), sixel (DCS), and half-block cells — plus the placement diff that
// keeps protocol images on screen across frames. The engine's XUI implements
// [Engine]; applications hold [Image] values and draw them into a window.
package graphics

import (
	"fmt"
	"io"
)

// Engine is the subset of the xui engine the protocol implementations need:
// the cell pixel size for sizing, protocol ids for terminal-side image
// handles, placement queueing, and direct control writes for teardown.
// *xui.XUI implements it; keeping it an interface lets this package stay
// independent of the engine.
type Engine interface {
	CellPixelSize() (w, h int)
	NextGraphicID() uint64
	AddPlacement(p *Placement)
	WriteControl(s string)
}

// Placement is a graphics-protocol image drawn outside the cell grid (kitty
// graphics or sixel). ReconcilePlacements runs every frame: a placement that
// disappeared since the last frame is deleted, a new one is written, and an
// identical one (same image, size, and origin) is left untouched so the
// terminal keeps rendering the previously uploaded image.
type Placement struct {
	ID       uint64
	Col, Row int
	W, H     int
	WriteTo  func(w io.Writer)
	DeleteFn func(w io.Writer)
}

func samePlacement(p1, p2 *Placement) bool {
	return keyOf(p1) == keyOf(p2)
}

type placementKey struct {
	id       uint64
	col, row int
	w, h     int
}

func keyOf(p *Placement) placementKey {
	return placementKey{p.ID, p.Col, p.Row, p.W, p.H}
}

// ReconcilePlacements deletes stale placements and writes new ones. With
// fullRefresh every previous placement is deleted (the screen was cleared)
// and every current one is written. It returns the list to remember as the
// next frame's baseline.
func ReconcilePlacements(w io.Writer, last, next []*Placement, fullRefresh bool) []*Placement {
	if fullRefresh {
		for _, p := range last {
			p.DeleteFn(w)
		}
		last = nil
	}
	lastKeys := make(map[placementKey]struct{}, len(last))
	for _, p := range last {
		lastKeys[keyOf(p)] = struct{}{}
	}
	nextKeys := make(map[placementKey]struct{}, len(next))
	for _, p := range next {
		nextKeys[keyOf(p)] = struct{}{}
	}
	for _, p := range last {
		if _, keep := nextKeys[keyOf(p)]; !keep {
			p.DeleteFn(w)
		}
	}
	for _, p := range next {
		if _, keep := lastKeys[keyOf(p)]; keep {
			continue
		}
		// Graphics protocols place images at the cursor, so move first. The
		// cell renderer repositions itself afterwards, so no desync.
		fmt.Fprintf(w, "\x1b[%d;%dH", p.Row+1, p.Col+1)
		p.WriteTo(w)
	}
	return next
}
