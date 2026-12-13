package graphics

import (
	"image/color"
	"testing"
)

func iterm2(w, h, scale float64) Capabilities {
	return Capabilities{
		HasIterm2CellSize: true,
		Iterm2CellSize:    Iterm2CellSize{Width: w, Height: h, Scale: scale, HasScale: true},
	}
}

func cellSize(w, h int) Capabilities {
	return Capabilities{HasCellSize: true, CellSize: FontSize{Width: w, Height: h}}
}

func merge(cs ...Capabilities) Capabilities {
	var out Capabilities
	for _, c := range cs {
		if c.Kitty {
			out.Kitty = true
		}
		if c.Sixel {
			out.Sixel = true
		}
		if c.Iterm2 {
			out.Iterm2 = true
		}
		if c.HasCellSize {
			out.HasCellSize, out.CellSize = true, c.CellSize
		}
		if c.HasIterm2CellSize {
			out.HasIterm2CellSize, out.Iterm2CellSize = true, c.Iterm2CellSize
		}
		if c.XTVersion != "" {
			out.XTVersion = c.XTVersion
		}
	}
	return out
}

func withVersion(name string) Capabilities {
	return Capabilities{XTVersion: name}
}

func kitty() Capabilities     { return Capabilities{Kitty: true} }
func sixel() Capabilities     { return Capabilities{Sixel: true} }
func da1Iterm2() Capabilities { return Capabilities{Iterm2: true} }

func TestProtocolPriority(t *testing.T) {
	tests := []struct {
		name string
		caps Capabilities
		want ProtocolType
		ok   bool
	}{
		{"nothing reported", Capabilities{}, ProtocolHalfblocks, false},
		{"kitty alone", kitty(), ProtocolKitty, true},
		{"sixel alone", sixel(), ProtocolSixel, true},
		{"kitty beats sixel", merge(kitty(), sixel()), ProtocolKitty, true},
		// Bobcat: sixel (4) and iTerm2 (1337) in the same DA1 reply.
		{"iterm2 beats sixel", merge(sixel(), da1Iterm2()), ProtocolIterm2, true},
		{"kitty beats iterm2", merge(kitty(), da1Iterm2()), ProtocolKitty, true},
		{"kitty beats report cell size", merge(kitty(), iterm2(8, 17, 2)), ProtocolKitty, true},
		// Only iTerm2-family terminals answer ReportCellSize.
		{"report cell size alone means iterm2", iterm2(8, 17, 1), ProtocolIterm2, true},
		{"DA1 1337 alone", da1Iterm2(), ProtocolIterm2, true},
		{"rectangular ops alone is not a protocol", Capabilities{RectangularOps: true}, ProtocolHalfblocks, false},
		{"cell size alone is not a protocol", cellSize(10, 20), ProtocolHalfblocks, false},
	}
	for _, tt := range tests {
		got, ok := tt.caps.SelectProtocol()
		if got != tt.want || ok != tt.ok {
			t.Errorf("%s: SelectProtocol() = (%v, %t), want (%v, %t)", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestProtocolBlacklistByXTVersion(t *testing.T) {
	tests := []struct {
		name      string
		xtversion string
		caps      Capabilities
		want      ProtocolType
		ok        bool
	}{
		// WezTerm and contour answer the kitty query but have no unicode
		// placeholders: sixel is what works.
		{"WezTerm", "WezTerm 20240203-110809-5046fc22", merge(kitty(), sixel()), ProtocolSixel, true},
		{"contour", "contour 0.6.2.8008", merge(kitty(), sixel()), ProtocolSixel, true},
		// iTerm2 answers the kitty query since 3.6; its native protocol wins.
		{"iTerm2", "iTerm2 3.7.9", merge(kitty(), sixel(), iterm2(5.5, 12, 2)), ProtocolIterm2, true},
		// Konsole: sixel and iTerm2 erase unrelated content, kitty has no placeholders.
		{"Konsole", "Konsole 24.12.3", merge(kitty(), sixel(), cellSize(7, 14), iterm2(7, 14, 1)), ProtocolHalfblocks, false},
		{"kitty", "kitty(0.35.2)", merge(kitty(), sixel()), ProtocolKitty, true},
		{"ghostty", "ghostty 1.0.0", merge(kitty(), sixel()), ProtocolKitty, true},
		{"tmux itself", "tmux 3.5a", merge(kitty(), sixel()), ProtocolKitty, true},
		// A prefix match needs the whole word.
		{"WezTermish", "WezTermish", merge(kitty(), sixel()), ProtocolKitty, true},
	}
	for _, tt := range tests {
		got, ok := merge(tt.caps, withVersion(tt.xtversion)).SelectProtocol()
		if got != tt.want || ok != tt.ok {
			t.Errorf("%s (%s): SelectProtocol() = (%v, %t), want (%v, %t)", tt.name, tt.xtversion, got, ok, tt.want, tt.ok)
		}
	}
}

func TestProtocolBlacklistArgument(t *testing.T) {
	if p, ok := kitty().SelectProtocol(ProtocolKitty); ok || p != ProtocolHalfblocks {
		t.Fatalf("blacklisted kitty selected: (%v, %t)", p, ok)
	}
	if p, ok := sixel().SelectProtocol(ProtocolSixel); ok || p != ProtocolHalfblocks {
		t.Fatalf("blacklisted sixel selected: (%v, %t)", p, ok)
	}
	caps := merge(da1Iterm2(), iterm2(8, 17, 1))
	if p, ok := caps.SelectProtocol(ProtocolIterm2); ok || p != ProtocolHalfblocks {
		t.Fatalf("blacklisted iterm2 selected: (%v, %t)", p, ok)
	}
	if p, ok := merge(kitty(), sixel()).SelectProtocol(ProtocolKitty); !ok || p != ProtocolSixel {
		t.Fatalf("blacklisting kitty must fall through to sixel: (%v, %t)", p, ok)
	}
}

func TestFontSize(t *testing.T) {
	tests := []struct {
		name    string
		caps    Capabilities
		want    FontSize
		hasFont bool
	}{
		{"CSI 16 t alone", cellSize(10, 20), FontSize{10, 20}, true},
		{"nothing", Capabilities{}, FontSize{}, false},
		{"rectangular ops is not a size", Capabilities{RectangularOps: true}, FontSize{}, false},
		// iTerm2 retina: CSI 16 t is in points, ReportCellSize has scale 2 and the same points.
		{"iTerm2 retina uses device pixels", merge(cellSize(8, 17), iterm2(8, 17, 2)), FontSize{16, 34}, true},
		// 8.25pt × 2 = 16.5 device pixels: floor, so images never overflow the cells.
		{"iTerm2 fractional points floor", merge(cellSize(8, 18), iterm2(8.25, 17.5, 2)), FontSize{16, 35}, true},
		// WezTerm at 96 dpi: CSI 16 t is exact device pixels, ReportCellSize is lossy.
		{"WezTerm keeps CSI 16 t", merge(cellSize(10, 20), iterm2(7.5, 15, 1.3)), FontSize{10, 20}, true},
		// Scale 2 with CSI 16 t already in device pixels (twice the points).
		{"scale 2 with device pixels kept", merge(cellSize(16, 34), iterm2(8, 17, 2)), FontSize{16, 34}, true},
		{"no scale keeps CSI 16 t", merge(cellSize(9, 18), Capabilities{HasIterm2CellSize: true, Iterm2CellSize: Iterm2CellSize{Width: 9, Height: 18}}), FontSize{9, 18}, true},
		// iTerm2 before 3.7.5 does not answer CSI 16 t, only ReportCellSize.
		{"old iTerm2 without CSI 16 t", iterm2(8, 17, 2), FontSize{16, 34}, true},
		{"no CSI 16 t and no scale is unknown", Capabilities{HasIterm2CellSize: true, Iterm2CellSize: Iterm2CellSize{Width: 8, Height: 17}}, FontSize{}, false},
		// 8.5pt: iTerm2 answers CSI 16 t with round(8.5) = 9 and round(17.5) = 18.
		{"iTerm2 rounding boundary", merge(cellSize(9, 18), iterm2(8.5, 17.5, 2)), FontSize{17, 35}, true},
		// CSI 16 t of 8 is not round(8.5), so this is not iTerm2: keep CSI 16 t.
		{"rounding boundary mismatch keeps CSI 16 t", merge(cellSize(8, 18), iterm2(8.5, 17.5, 2)), FontSize{8, 18}, true},
		// kitty selected: the iTerm2 cell size does not rewrite CSI 16 t.
		{"kitty keeps CSI 16 t", merge(kitty(), cellSize(8, 17), iterm2(8, 17, 2)), FontSize{8, 17}, true},
		// Blacklisted iTerm2 (Konsole) is not treated as iTerm2.
		{"Konsole keeps CSI 16 t", merge(cellSize(8, 17), iterm2(8, 17, 2), withVersion("Konsole 24.12.3")), FontSize{8, 17}, true},
		{"Konsole without CSI 16 t", merge(iterm2(8, 17, 2), withVersion("Konsole 24.12.3")), FontSize{}, false},
	}
	for _, tt := range tests {
		got, ok := tt.caps.FontSize()
		if ok != tt.hasFont || got != tt.want {
			t.Errorf("%s: FontSize() = (%+v, %t), want (%+v, %t)", tt.name, got, ok, tt.want, tt.hasFont)
		}
	}
}

func TestFontSizeFromPointsRejectsUnusableSizes(t *testing.T) {
	for _, c := range [][3]float64{{0, 17, 2}, {8, 0, 2}, {-8, 17, 2}, {40000, 17, 2}, {8, 17, 0}, {8, 17, -1}} {
		if _, ok := fontSizeFromPoints(c[0], c[1], c[2]); ok {
			t.Errorf("fontSizeFromPoints(%v) accepted", c)
		}
	}
	if fs, ok := fontSizeFromPoints(8.999, 17, 1.25); !ok || fs != (FontSize{Width: 11, Height: 21}) {
		t.Errorf("fontSizeFromPoints(8.999, 17, 1.25) = (%+v, %t)", fs, ok)
	}
}

func TestProtocolTypeCycleAndString(t *testing.T) {
	p := ProtocolHalfblocks
	for _, want := range []ProtocolType{ProtocolSixel, ProtocolKitty, ProtocolIterm2, ProtocolHalfblocks} {
		if p = p.Next(); p != want {
			t.Fatalf("Next() = %v, want %v", p, want)
		}
	}
	for p, want := range map[ProtocolType]string{
		ProtocolHalfblocks: "halfblocks",
		ProtocolSixel:      "sixel",
		ProtocolKitty:      "kitty",
		ProtocolIterm2:     "iterm2",
	} {
		if p.String() != want {
			t.Errorf("%d.String() = %q, want %q", int(p), p.String(), want)
		}
	}
}

func TestCapabilitiesBackgroundIsCarried(t *testing.T) {
	c := Capabilities{HasBackground: true, Background: color.NRGBA{R: 0x1c, G: 0x1c, B: 0x1c, A: 0xff}}
	if c.Background.R != 0x1c {
		t.Fatal("background lost")
	}
}
