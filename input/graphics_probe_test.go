package input

import (
	"fmt"
	"reflect"
	"testing"
)

// feedAll parses raw with every possible two-chunk boundary, so a reply split
// by the tty read must parse identically to one delivered whole.
func feedAll(t *testing.T, raw string) []Event {
	t.Helper()
	var got []Event
	for split := 0; split <= len(raw); split++ {
		p := NewParser()
		events := append(p.Feed([]byte(raw[:split])), p.Feed([]byte(raw[split:]))...)
		if split == 0 {
			got = events
			continue
		}
		if !reflect.DeepEqual(events, got) {
			t.Fatalf("split at %d changed the events:\n %#v\nwant %#v", split, events, got)
		}
	}
	return got
}

func TestParserGraphicsProbeReplies(t *testing.T) {
	// One round as a kitty-class terminal answers it: kitty probe, DA1 with
	// sixel and rectangular ops, DA2, XTVERSION, cell size, DSR.
	raw := "\x1b_Gi=31;OK\x1b\\\x1b[?62;4;28c\x1b[>1;4000;28c\x1bP>|kitty(0.35.2)\x1b\\\x1b[6;17;10t\x1b[0n"
	want := []Event{
		CapEvent{Kind: CapKittyGraphics, Data: "Gi=31;OK"},
		CapEvent{Kind: CapDA1, Data: "\x1b[?62;4;28c"},
		CapEvent{Kind: CapDA2, Data: "\x1b[>1;4000;28c"},
		CapEvent{Kind: CapXTVersion, Data: "kitty(0.35.2)"},
		CapEvent{Kind: CapCellSize, Data: "6;17;10"},
		CapEvent{Kind: CapDSR},
	}
	if got := feedAll(t, raw); !reflect.DeepEqual(got, want) {
		t.Fatalf("events =\n %#v\nwant\n %#v", got, want)
	}
}

func TestParserXTVERSIONBetweenOtherReplies(t *testing.T) {
	got := feedAll(t, "\x1b[6;7;14t\x1bP>|WezTerm 20240203\x1b\\\x1b[?62;4c\x1b[0n")
	want := []Event{
		CapEvent{Kind: CapCellSize, Data: "6;7;14"},
		CapEvent{Kind: CapXTVersion, Data: "WezTerm 20240203"},
		CapEvent{Kind: CapDA1, Data: "\x1b[?62;4c"},
		CapEvent{Kind: CapDSR},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events =\n %#v\nwant\n %#v", got, want)
	}
}

func TestParserXTVERSIONEmptyAndOtherDCSIgnored(t *testing.T) {
	for _, raw := range []string{"\x1bP>|\x1b\\", "\x1bP1$r0m\x1b\\", "\x1bP$q\"p\x1b\\"} {
		if got := feedAll(t, raw); len(got) != 0 {
			t.Fatalf("%q emitted %#v", raw, got)
		}
	}
	// The next reply must still parse: nothing was swallowed.
	got := feedAll(t, "\x1bP>|\x1b\\\x1b[0n")
	if !reflect.DeepEqual(got, []Event{CapEvent{Kind: CapDSR}}) {
		t.Fatalf("events = %#v", got)
	}
}

// DA2 from tmux carries type 84 ("T"); every other DA2 is just a reply with
// no meaning for the probes and must not swallow what follows.
func TestParserDA2(t *testing.T) {
	for _, da2 := range []string{"\x1b[>84;0;0c", "\x1b[>1;4000;44c", "\x1b[>65;7600;1c"} {
		got := feedAll(t, da2+"\x1b[6;7;14t\x1b[0n")
		want := []Event{
			CapEvent{Kind: CapDA2, Data: da2},
			CapEvent{Kind: CapCellSize, Data: "6;7;14"},
			CapEvent{Kind: CapDSR},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: events =\n %#v\nwant\n %#v", da2, got, want)
		}
	}
}

// Only "6 ; height ; width" is a cell size. Window pixels (4), text area (8)
// and reports with extra or missing fields are not.
func TestParserIgnoresOtherWindowReports(t *testing.T) {
	for _, raw := range []string{
		"\x1b[4;700;1400t",
		"\x1b[8;24;80t",
		"\x1b[6;7;14;3t",
		"\x1b[6;7t",
		"\x1b[6;0;14t",
		"\x1b[6;7;0t",
	} {
		if got := feedAll(t, raw); len(got) != 0 {
			t.Fatalf("%q emitted %#v", raw, got)
		}
	}
}

func TestParserDSR(t *testing.T) {
	got := feedAll(t, "\x1b[3n\x1b[0n")
	want := []Event{CapEvent{Kind: CapDSR}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %#v, want %#v", got, want)
	}
}

func TestParserIterm2ReportCellSize(t *testing.T) {
	for _, raw := range []string{
		"\x1b[6;17;8t\x1b]1337;ReportCellSize=17;8;2\x1b\\\x1b[0n",
		"\x1b[6;17;8t\x1b]1337;ReportCellSize=17;8;2\x07\x1b[0n",
	} {
		got := feedAll(t, raw)
		want := []Event{
			CapEvent{Kind: CapCellSize, Data: "6;17;8"},
			CapEvent{Kind: CapIterm2CellSize, Data: "17;8;2"},
			CapEvent{Kind: CapDSR},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: events =\n %#v\nwant\n %#v", raw, got, want)
		}
	}
	// Without the optional scale.
	got := feedAll(t, "\x1b]1337;ReportCellSize=17.5;8.25\x07\x1b[0n")
	want := []Event{
		CapEvent{Kind: CapIterm2CellSize, Data: "17.5;8.25"},
		CapEvent{Kind: CapDSR},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %#v, want %#v", got, want)
	}
}

func TestParserBackground(t *testing.T) {
	for _, raw := range []string{"\x1b]11;rgb:1818/2020/ffff\x07", "\x1b]11;rgb:1818/2020/ffff\x1b\\"} {
		got := feedAll(t, raw)
		want := []Event{CapEvent{Kind: CapBackground, Data: "rgb:1818/2020/ffff"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: events = %#v, want %#v", raw, got, want)
		}
	}
	// OSC 10 is the foreground: not ours, and not a kitty clipboard packet.
	if got := feedAll(t, "\x1b]10;rgb:ffff/ffff/ffff\x07\x1b[0n"); !reflect.DeepEqual(got, []Event{CapEvent{Kind: CapDSR}}) {
		t.Fatalf("events = %#v", got)
	}
}

// A truncated string reply must not swallow the reply after it: the ESC that
// is not an ST belongs to the next sequence.
func TestParserTruncatedStringDoesNotSwallowNextReply(t *testing.T) {
	for _, truncated := range []string{
		"\x1b_Gi=31;OK",
		"\x1bP>|kitty",
		"\x1b]11;rgb:ffff/0000/0000",
		"\x1b]5522;type=read:status=OK;id=abc",
	} {
		got := feedAll(t, truncated+"\x1b[6;7;14t\x1b[0n")
		want := []Event{
			CapEvent{Kind: CapCellSize, Data: "6;7;14"},
			CapEvent{Kind: CapDSR},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q: events =\n %#v\nwant\n %#v", truncated, got, want)
		}
	}
}

func TestParserKittyGraphicsRefusedIsStillReported(t *testing.T) {
	// The payload is passed through; the engine decides whether "OK" is in it.
	got := feedAll(t, "\x1b_Gi=31;EINVAL:bad\x1b\\")
	want := []Event{CapEvent{Kind: CapKittyGraphics, Data: "Gi=31;EINVAL:bad"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %#v, want %#v", got, want)
	}
}

func TestParserInBandResizeKeepsWorking(t *testing.T) {
	got := feedAll(t, "\x1b[48;24;80;480;640t")
	want := []Event{ResizeEvent{Rows: 24, Cols: 80, XPixel: 640, YPixel: 480}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("events = %#v, want %#v", got, want)
	}
	if got := feedAll(t, "\x1b[48;24;80t"); !reflect.DeepEqual(got, []Event{ResizeEvent{Rows: 24, Cols: 80}}) {
		t.Fatalf("events = %#v", got)
	}
}

func TestParserGarbageAroundProbeReplies(t *testing.T) {
	for _, raw := range []string{
		"\x1bgarbage...\x1b[?64;5c\x1b[0n",
		"\x1b[6;7;14t\x1bgarbage...\x1b[?64;5c\x1b[0n",
	} {
		// ESC + printable is Alt+key by design; the replies must still parse.
		got := feedAll(t, raw)
		if len(got) == 0 || got[len(got)-1] != (Event)(CapEvent{Kind: CapDSR}) {
			t.Fatalf("%q: events = %#v", raw, got)
		}
		var da1 int
		for _, ev := range got {
			if c, ok := ev.(CapEvent); ok && c.Kind == CapDA1 {
				da1++
			}
		}
		if da1 != 1 {
			t.Fatalf("%q: DA1 parsed %d times", raw, da1)
		}
	}
	// An incomplete sequence at the end waits for more bytes.
	if fmt.Sprint(feedAll(t, "\x1b[")) != "[]" {
		t.Fatal("an incomplete CSI emitted events")
	}
}
