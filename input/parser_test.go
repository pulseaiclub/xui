package input

import (
	"encoding/base64"
	"testing"
)

func TestParserSimpleKey(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("a"))
	if len(evs) != 1 {
		t.Fatalf("got %d events", len(evs))
	}
	k, ok := evs[0].(KeyEvent)
	if !ok || k.Rune != 'a' {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserCtrlC(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte{0x03})
	k := evs[0].(KeyEvent)
	if !k.CtrlC() {
		t.Fatalf("expected ctrl+c, got %#v", k)
	}
}

func TestParserArrowCSI(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[A"))
	if len(evs) != 1 {
		t.Fatalf("got %d", len(evs))
	}
	k := evs[0].(KeyEvent)
	if k.Code != KeyUp {
		t.Fatalf("got %#v", k)
	}
}

func TestParserIncomplete(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte{0x1b, '['})
	if len(evs) != 0 {
		t.Fatalf("expected buffer, got %#v", evs)
	}
	evs = p.Feed([]byte{'B'})
	if len(evs) != 1 {
		t.Fatalf("got %d", len(evs))
	}
	if evs[0].(KeyEvent).Code != KeyDown {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserSGRMouse(t *testing.T) {
	p := NewParser()
	// ESC [ < 0 ; 5 ; 10 M  => left press at (4,9)
	evs := p.Feed([]byte("\x1b[<0;5;10M"))
	if len(evs) != 1 {
		t.Fatalf("got %d %#v", len(evs), evs)
	}
	m := evs[0].(MouseEvent)
	if m.Button != MouseLeft || m.X != 4 || m.Y != 9 || m.Action != MousePress {
		t.Fatalf("got %#v", m)
	}
}

func TestParserX10MouseWheelNotKeyRunes(t *testing.T) {
	p := NewParser()
	// Wheel up at (26,22): Cb=64+32='`', Cx=27+32=';', Cy=23+32='7'
	// Without X10 handling this leaked as KeyRunes '`', ';', '7' into the composer.
	evs := p.Feed([]byte{0x1b, '[', 'M', '`', ';', '7'})
	if len(evs) != 1 {
		t.Fatalf("got %d %#v", len(evs), evs)
	}
	m, ok := evs[0].(MouseEvent)
	if !ok || m.Button != MouseWheelUp || m.X != 26 || m.Y != 22 || m.Wheel != 1 {
		t.Fatalf("got %#v", evs[0])
	}

	p = NewParser()
	// Wheel down: Cb=65+32='a'
	evs = p.Feed([]byte{0x1b, '[', 'M', 'a', ';', '7'})
	if len(evs) != 1 {
		t.Fatalf("got %d %#v", len(evs), evs)
	}
	m, ok = evs[0].(MouseEvent)
	if !ok || m.Button != MouseWheelDown || m.X != 26 || m.Y != 22 {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserX10MouseChunked(t *testing.T) {
	p := NewParser()
	if evs := p.Feed([]byte{0x1b, '[', 'M'}); len(evs) != 0 {
		t.Fatalf("partial should wait, got %#v", evs)
	}
	evs := p.Feed([]byte{'`', ';', '7'})
	if len(evs) != 1 {
		t.Fatalf("got %d %#v", len(evs), evs)
	}
	if _, ok := evs[0].(MouseEvent); !ok {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserDA1(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[?62;c"))
	if len(evs) != 1 {
		t.Fatalf("got %d", len(evs))
	}
	if _, ok := evs[0].(CapEvent); !ok {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserKittyKBQueryReply(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[?0u"))
	if len(evs) != 1 {
		t.Fatalf("got %d %#v", len(evs), evs)
	}
	c, ok := evs[0].(CapEvent)
	if !ok || c.Kind != CapKittyKB {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserCSIu(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[97;5u")) // 'a' with ctrl (mods=5 → ctrl)
	k := evs[0].(KeyEvent)
	if k.Rune != 'a' || !k.Mods.Has(ModCtrl) {
		t.Fatalf("got %#v", k)
	}
}

func TestParserShiftEnterCSIu(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[13;2u")) // tmux Shift+Enter
	if len(evs) != 1 {
		t.Fatalf("got %d", len(evs))
	}
	k := evs[0].(KeyEvent)
	if k.Code != KeyEnter || !k.Mods.Has(ModShift) || !k.Press {
		t.Fatalf("got %#v", k)
	}
}

func TestParserShiftEnterModifyOtherKeys(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[27;2;13~"))
	if len(evs) != 1 {
		t.Fatalf("got %d", len(evs))
	}
	k := evs[0].(KeyEvent)
	if k.Code != KeyEnter || !k.Mods.Has(ModShift) {
		t.Fatalf("got %#v", k)
	}
}

func TestParserAltEnterCSIu(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[13;3u")) // Alt+Enter (mods=3 → alt)
	k := evs[0].(KeyEvent)
	if k.Code != KeyEnter || !k.Mods.Has(ModAlt) {
		t.Fatalf("got %#v", k)
	}
}

func TestParserKittyRelease(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[13;2:3u"))
	k := evs[0].(KeyEvent)
	if k.Code != KeyEnter || k.Press {
		t.Fatalf("expected release, got %#v", k)
	}
}

func TestParserKittyArrowPressRelease(t *testing.T) {
	p := NewParser()
	// Kitty reportEventTypes: CSI 1 ; mods : event_type B
	press := p.Feed([]byte("\x1b[1;1:1B"))
	if len(press) != 1 {
		t.Fatalf("press events=%d %#v", len(press), press)
	}
	k := press[0].(KeyEvent)
	if k.Code != KeyDown || !k.Press || k.Mods != 0 {
		t.Fatalf("press got %#v", k)
	}
	rel := p.Feed([]byte("\x1b[1;1:3B"))
	if len(rel) != 1 {
		t.Fatalf("release events=%d %#v", len(rel), rel)
	}
	k = rel[0].(KeyEvent)
	if k.Code != KeyDown || k.Press {
		t.Fatalf("release got %#v", k)
	}
}

func TestParserKittyArrowShift(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[1;2:1A"))
	k := evs[0].(KeyEvent)
	if k.Code != KeyUp || !k.Press || !k.Mods.Has(ModShift) {
		t.Fatalf("got %#v", k)
	}
}

func TestParserKittyPageUpRelease(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b[5;1:3~"))
	k := evs[0].(KeyEvent)
	if k.Code != KeyPageUp || k.Press {
		t.Fatalf("expected PageUp release, got %#v", k)
	}
}

func TestParserBracketedPasteMultiline(t *testing.T) {
	p := NewParser()
	// Mid-paste newlines must not become KeyEnter / submit.
	raw := "\x1b[200~line1\r\nline2\nline3\x1b[201~"
	evs := p.Feed([]byte(raw))
	if len(evs) != 1 {
		t.Fatalf("got %d events: %#v", len(evs), evs)
	}
	pe, ok := evs[0].(PasteEvent)
	if !ok {
		t.Fatalf("got %#v", evs[0])
	}
	if pe.Text != "line1\nline2\nline3" {
		t.Fatalf("text=%q", pe.Text)
	}
}

func TestParserBracketedPasteChunked(t *testing.T) {
	p := NewParser()
	var all []Event
	all = append(all, p.Feed([]byte("\x1b[200~hello"))...)
	all = append(all, p.Feed([]byte("\nworld\x1b[20"))...) // partial end
	all = append(all, p.Feed([]byte("1~"))...)
	if len(all) != 1 {
		t.Fatalf("got %d events: %#v", len(all), all)
	}
	pe := all[0].(PasteEvent)
	if pe.Text != "hello\nworld" {
		t.Fatalf("text=%q", pe.Text)
	}
}

func TestParserKittyGraphicsReply(t *testing.T) {
	p := NewParser()
	// kitty answers the graphics query with ESC _ G i=1;OK ESC \.
	evs := p.Feed([]byte("\x1b_Gi=1;OK\x1b\\"))
	if len(evs) != 1 {
		t.Fatalf("got %d %#v", len(evs), evs)
	}
	c, ok := evs[0].(CapEvent)
	if !ok || c.Kind != CapKittyGraphics {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserKittyGraphicsReplyBEL(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1b_Gi=1;OK\x07"))
	if len(evs) != 1 {
		t.Fatalf("got %d %#v", len(evs), evs)
	}
	if c, ok := evs[0].(CapEvent); !ok || c.Kind != CapKittyGraphics {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserNonGraphicsAPCSkipped(t *testing.T) {
	p := NewParser()
	if evs := p.Feed([]byte("\x1b_other payload\x1b\\")); len(evs) != 0 {
		t.Fatalf("got %#v", evs)
	}
}

func TestParserSixelReply(t *testing.T) {
	p := NewParser()
	// XTSMGRAPHICS response: status 0 means sixel supported.
	evs := p.Feed([]byte("\x1b[?2;0;0S"))
	if len(evs) != 1 {
		t.Fatalf("got %d %#v", len(evs), evs)
	}
	c, ok := evs[0].(CapEvent)
	if !ok || c.Kind != CapSixel {
		t.Fatalf("got %#v", evs[0])
	}
}

func TestParserSixelReplyNotSupported(t *testing.T) {
	p := NewParser()
	// Status 4 (unsupported) must not report sixel.
	if evs := p.Feed([]byte("\x1b[?2;4;0S")); len(evs) != 0 {
		t.Fatalf("got %#v", evs)
	}
}

func TestParserPendingEscIsLoneEsc(t *testing.T) {
	p := NewParser()
	if evs := p.Feed([]byte{0x1b}); len(evs) != 0 {
		t.Fatalf("a lone ESC must wait for the next byte, got %#v", evs)
	}
	if !p.PendingEsc() {
		t.Fatal("expected a pending ESC")
	}
}

func TestParserFlushEsc(t *testing.T) {
	p := NewParser()
	p.Feed([]byte{0x1b})
	evs := p.FlushEsc()
	if len(evs) != 1 {
		t.Fatalf("got %d events", len(evs))
	}
	if k, ok := evs[0].(KeyEvent); !ok || k.Code != KeyEscape || !k.Press {
		t.Fatalf("got %#v", evs[0])
	}
	if p.PendingEsc() {
		t.Fatal("the byte must be consumed")
	}
	if evs = p.FlushEsc(); len(evs) != 0 {
		t.Fatalf("flushing again must do nothing, got %#v", evs)
	}
}

// A sequence split across two reads is one key, not an Esc followed by the
// rest: only a lone ESC may be flushed.
func TestParserFlushEscLeavesPartialSequencesAlone(t *testing.T) {
	cases := []struct {
		name      string
		prefix    string
		completes string
	}{
		{"CSI", "\x1b[", "A"},
		{"SS3", "\x1bO", "A"},
		{"OSC", "\x1b]", "\x07"},
		{"SGR mouse", "\x1b[<0;1;1", "m"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := NewParser()
			if evs := p.Feed([]byte(c.prefix)); len(evs) != 0 {
				t.Fatalf("%q produced %#v", c.prefix, evs)
			}
			if p.PendingEsc() {
				t.Fatalf("%q is a sequence in progress, not a lone ESC", c.prefix)
			}
			if evs := p.FlushEsc(); len(evs) != 0 {
				t.Fatalf("%q must not flush, got %#v", c.prefix, evs)
			}
			// A flush attempt must not have eaten the bytes: the sequence still
			// parses as itself once the rest arrives.
			for _, ev := range p.Feed([]byte(c.completes)) {
				if k, ok := ev.(KeyEvent); ok && k.Code == KeyEscape {
					t.Fatalf("a split sequence leaked an Escape: %#v", ev)
				}
			}
		})
	}
}

func TestParserPendingEscNotInsidePaste(t *testing.T) {
	p := NewParser()
	p.Feed([]byte("\x1b[200~"))
	p.Feed([]byte{0x1b, 0x1b})
	if p.PendingEsc() {
		t.Fatal("paste bytes are text, not a pending escape")
	}
	if evs := p.FlushEsc(); len(evs) != 0 {
		t.Fatalf("got %#v", evs)
	}
}

// Esc followed at once by a key is Alt+key and must not be flushed as Esc.
func TestParserPendingEscFalseForAltKey(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte("\x1bj"))
	if len(evs) != 1 {
		t.Fatalf("got %d events", len(evs))
	}
	k, ok := evs[0].(KeyEvent)
	if !ok || k.Rune != 'j' || !k.Mods.Has(ModAlt) {
		t.Fatalf("got %#v", evs[0])
	}
	if p.PendingEsc() {
		t.Fatal("Alt+j is complete, nothing is pending")
	}
}

// Two ESC in one read consume the first as Esc and leave the second pending,
// which is what a double-tap looks like: two Escapes a delay apart.
func TestParserDoubleEscLeavesOnePending(t *testing.T) {
	p := NewParser()
	evs := p.Feed([]byte{0x1b, 0x1b})
	if len(evs) != 1 || evs[0].(KeyEvent).Code != KeyEscape {
		t.Fatalf("got %#v", evs)
	}
	if !p.PendingEsc() {
		t.Fatal("the second ESC must still be pending")
	}
	evs = p.FlushEsc()
	if len(evs) != 1 || evs[0].(KeyEvent).Code != KeyEscape {
		t.Fatalf("got %#v", evs)
	}
}

// A kitty paste event is the unsolicited listing chain: OK with a pw token,
// DATA whose mime field is "." carrying the b64 MIME list, DONE.
func TestParserClipPasteListing(t *testing.T) {
	chain := "\x1b]5522;type=read:status=OK:pw=c2VjcmV0MTIz\x1b\\" +
		"\x1b]5522;type=read:status=DATA:mime=Lg==;dGV4dC9wbGFpbiBpbWFnZS9wbmc=\x1b\\" +
		"\x1b]5522;type=read:status=DONE:pw=c2VjcmV0MTIz\x1b\\"
	evs := NewParser().Feed([]byte(chain))
	if len(evs) != 3 {
		t.Fatalf("got %d events: %#v", len(evs), evs)
	}
	ok := evs[0].(ClipEvent)
	if ok.Kind != ClipOK || ok.PW != "secret123" || ok.MIME != "" || ok.Data != nil {
		t.Fatalf("OK packet: %#v", ok)
	}
	list := evs[1].(ClipEvent)
	// pw is only mandatory on OK; DATA/DONE MAY repeat it.
	if list.Kind != ClipData || list.MIME != "." ||
		string(list.Data) != "text/plain image/png" || list.PW != "" {
		t.Fatalf("DATA packet: %#v", list)
	}
	done := evs[2].(ClipEvent)
	if done.Kind != ClipDone || done.PW != "secret123" {
		t.Fatalf("DONE packet: %#v", done)
	}
}

// BEL terminates OSC too; primary selection and id echoes ride the metadata.
func TestParserClipBELTerminatorPrimaryID(t *testing.T) {
	evs := NewParser().Feed([]byte(
		"\x1b]5522;type=read:status=OK:loc=primary:id=win7-a_1+b\x07"))
	if len(evs) != 1 {
		t.Fatalf("got %#v", evs)
	}
	ev := evs[0].(ClipEvent)
	if ev.Kind != ClipOK || !ev.Primary || ev.ID != "win7-a_1+b" {
		t.Fatalf("got %#v", ev)
	}
}

// Read replies carry the requested bytes as DATA chunks.
func TestParserClipDataChunk(t *testing.T) {
	evs := NewParser().Feed([]byte(
		"\x1b]5522;type=read:status=OK\x1b\\" +
			"\x1b]5522;type=read:status=DATA:mime=aW1hZ2UvcG5n;aGVsbG8=\x1b\\" +
			"\x1b]5522;type=read:status=DONE\x1b\\"))
	if len(evs) != 3 {
		t.Fatalf("got %d events: %#v", len(evs), evs)
	}
	chunk := evs[1].(ClipEvent)
	if chunk.Kind != ClipData || chunk.MIME != "image/png" || string(chunk.Data) != "hello" {
		t.Fatalf("chunk: %#v", chunk)
	}
}

// A refused read surfaces as ClipErr instead of hanging the client.
func TestParserClipErrorStatus(t *testing.T) {
	for _, code := range []string{"ENOSYS", "EPERM", "EBUSY"} {
		seq := "\x1b]5522;type=read:status=" + code + "\x1b\\"
		evs := NewParser().Feed([]byte(seq))
		if len(evs) != 1 {
			t.Fatalf("%s: got %#v", code, evs)
		}
		ev := evs[0].(ClipEvent)
		if ev.Kind != ClipErr || ev.Status != code {
			t.Fatalf("%s: got %#v", code, ev)
		}
	}
}

// Everything that is not OSC 5522 stays swallowed: window title, OSC 52.
func TestParserNonClipOSCSwallowed(t *testing.T) {
	for _, seq := range []string{
		"\x1b]0;window title\x07",
		"\x1b]52;c;Y2xpY2s=\x1b\\",
		"\x1b]5522;type=write\x1b\\",
	} {
		if evs := NewParser().Feed([]byte(seq)); len(evs) != 0 {
			t.Fatalf("%q: got %#v", seq, evs)
		}
	}
}

// Strict base64: whitespace, control bytes or bad padding invalidate the
// packet; an empty DATA payload stays legal (a zero-length chunk).
func TestParserClipInvalidBase64Ignored(t *testing.T) {
	for _, seq := range []string{
		"\x1b]5522;type=read:status=DATA:mime=Lg==;aGV\x01sbG8=\x1b\\",
		"\x1b]5522;type=read:status=DATA:mime=!!;aGVsbG8=\x1b\\",
	} {
		if evs := NewParser().Feed([]byte(seq)); len(evs) != 0 {
			t.Fatalf("%q: got %#v", seq, evs)
		}
	}
}

// One DATA chunk of 4096 bytes encodes past the 4096-byte garbage bound;
// assembling across Feed calls must not trim it (it starts with the 5522
// prefix, which is exempt) and must decode losslessly.
func TestParserClipLargeChunkAcrossFeeds(t *testing.T) {
	raw := make([]byte, 4096)
	for i := range raw {
		raw[i] = byte(i % 251)
	}
	enc := base64.StdEncoding.EncodeToString(raw)
	packet := []byte("\x1b]5522;type=read:status=DATA:mime=aW1hZ2UvcG5n;" + enc + "\x1b\\")
	p := NewParser()
	if evs := p.Feed(packet[:len(packet)/2]); len(evs) != 0 {
		t.Fatalf("half: got %#v", evs)
	}
	if evs := p.Feed(packet[len(packet)/2:]); len(evs) != 1 {
		t.Fatalf("tail: got %#v", evs)
	} else if ev := evs[0].(ClipEvent); string(ev.Data) != string(raw) {
		t.Fatalf("payload corrupted: %d bytes", len(ev.Data))
	}
}
