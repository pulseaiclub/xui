package input

import (
	"bytes"
	"encoding/base64"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	bracketedPasteStart = []byte("\x1b[200~")
	bracketedPasteEnd   = []byte("\x1b[201~")
	// osc5522Prefix heads a kitty clipboard protocol packet.
	osc5522Prefix = []byte("\x1b]5522;")
)

// maxClipPacket bounds one assembling OSC 5522 packet. A legal DATA packet
// carries at most 4096 bytes before base64 (~5.5 KiB encoded) plus metadata;
// 64 KiB leaves room and still drops unterminated garbage.
const maxClipPacket = 64 << 10

// Parser converts raw TTY bytes into Events.
type Parser struct {
	buf      []byte
	inPaste  bool
	pasteBuf []byte
}

// NewParser creates an empty parser.
func NewParser() *Parser {
	return &Parser{}
}

// Reset clears incomplete sequence state.
func (p *Parser) Reset() {
	p.buf = p.buf[:0]
	p.inPaste = false
	p.pasteBuf = p.pasteBuf[:0]
}

// Feed appends bytes and returns complete events. Incomplete sequences remain buffered.
func (p *Parser) Feed(data []byte) []Event {
	p.buf = append(p.buf, data...)
	var events []Event
	for len(p.buf) > 0 {
		var n int
		var ev Event
		var ok bool
		if p.inPaste {
			n, ev, ok = p.consumePaste(p.buf)
		} else {
			n, ev, ok = p.parseOne(p.buf)
		}
		if !ok {
			break
		}
		p.buf = p.buf[n:]
		if ev != nil {
			events = append(events, ev)
		}
	}
	// Cap buffer growth on garbage (not while assembling a paste or a
	// kitty clipboard packet: one DATA chunk is 4096 bytes before base64,
	// so a single legal packet exceeds the garbage bound).
	if !p.inPaste && len(p.buf) > 4096 {
		if bytes.HasPrefix(p.buf, osc5522Prefix) {
			// Let real 5522 packets assemble; anything past a legal
			// packet size is a stream that lost its terminator — drop it.
			if len(p.buf) > maxClipPacket {
				p.buf = p.buf[:0]
			}
		} else {
			p.buf = p.buf[len(p.buf)-1024:]
		}
	}
	if p.inPaste && len(p.pasteBuf) > 1<<20 {
		// Bound paste size; force-end to avoid unbounded growth.
		text := normalizePaste(string(p.pasteBuf))
		p.pasteBuf = p.pasteBuf[:0]
		p.inPaste = false
		events = append(events, PasteEvent{Text: text})
	}
	return events
}

// PendingEsc reports whether a lone ESC is buffered, waiting to find out
// whether it is the Escape key or the first byte of an escape sequence.
//
// The byte is ambiguous by nature: terminals send Esc, arrows, function keys,
// Alt+key and mouse reports as byte sequences that all start with ESC, so
// nothing in the stream says whether more bytes follow. The parser holds the
// byte until one does; a caller with a clock resolves the wait with FlushEsc
// once the input goes quiet.
func (p *Parser) PendingEsc() bool {
	return !p.inPaste && len(p.buf) == 1 && p.buf[0] == 0x1b
}

// FlushEsc reads a lone pending ESC as the Escape key.
//
// It is deliberately narrow: any other pending state means the parser is
// assembling a real sequence (ESC [ A arriving in two reads, say), and those
// bytes must still parse as the one key they are. Callers that time out a
// sequence in progress should leave it alone rather than guess.
func (p *Parser) FlushEsc() []Event {
	if !p.PendingEsc() {
		return nil
	}
	p.buf = p.buf[:0]
	return []Event{KeyEvent{Code: KeyEscape, Press: true}}
}

func (p *Parser) parseOne(b []byte) (consumed int, ev Event, ok bool) {
	if len(b) == 0 {
		return 0, nil, false
	}
	// Bracketed paste start: ESC [ 200 ~ (must win over generic CSI).
	if isBracketedPasteStart(b) {
		if len(b) < len(bracketedPasteStart) {
			return 0, nil, false
		}
		p.inPaste = true
		p.pasteBuf = p.pasteBuf[:0]
		return len(bracketedPasteStart), nil, true
	}
	// ESC sequences
	if b[0] == 0x1b {
		return parseESC(b)
	}
	// C0 controls
	switch b[0] {
	case 0x03: // Ctrl+C
		return 1, KeyEvent{Code: KeyRune, Rune: 'c', Mods: ModCtrl, Press: true}, true
	case 0x0d, 0x0a:
		return 1, KeyEvent{Code: KeyEnter, Press: true}, true
	case 0x09:
		return 1, KeyEvent{Code: KeyTab, Press: true}, true
	case 0x7f, 0x08:
		return 1, KeyEvent{Code: KeyBackspace, Press: true}, true
	case 0x00:
		return 1, nil, true
	}
	if b[0] < 0x20 {
		// Other Ctrl+letter
		r := rune(b[0] + 0x60)
		return 1, KeyEvent{Code: KeyRune, Rune: r, Mods: ModCtrl, Press: true}, true
	}
	r, size := utf8.DecodeRune(b)
	if r == utf8.RuneError && size == 1 {
		return 1, nil, true
	}
	return size, KeyEvent{Code: KeyRune, Rune: r, Text: string(b[:size]), Press: true}, true
}

// consumePaste buffers raw paste bytes until ESC [ 201 ~ (main.js handleBracketedPaste).
func (p *Parser) consumePaste(b []byte) (consumed int, ev Event, ok bool) {
	if idx := bytes.Index(b, bracketedPasteEnd); idx >= 0 {
		p.pasteBuf = append(p.pasteBuf, b[:idx]...)
		text := normalizePaste(string(p.pasteBuf))
		p.pasteBuf = p.pasteBuf[:0]
		p.inPaste = false
		return idx + len(bracketedPasteEnd), PasteEvent{Text: text}, true
	}
	// Hold back a suffix that might be a partial end sequence.
	hold := partialSuffixLen(b, bracketedPasteEnd)
	if hold == len(b) {
		return 0, nil, false
	}
	if hold > 0 {
		p.pasteBuf = append(p.pasteBuf, b[:len(b)-hold]...)
		return len(b) - hold, nil, true
	}
	p.pasteBuf = append(p.pasteBuf, b...)
	return len(b), nil, true
}

func isBracketedPasteStart(b []byte) bool {
	if len(b) == 0 || b[0] != 0x1b {
		return false
	}
	if len(b) >= len(bracketedPasteStart) {
		return bytes.HasPrefix(b, bracketedPasteStart)
	}
	return bytes.HasPrefix(bracketedPasteStart, b)
}

func partialSuffixLen(b, seq []byte) int {
	max := len(seq) - 1
	if max > len(b) {
		max = len(b)
	}
	for n := max; n >= 1; n-- {
		if bytes.Equal(b[len(b)-n:], seq[:n]) {
			return n
		}
	}
	return 0
}

func normalizePaste(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

func parseESC(b []byte) (int, Event, bool) {
	if len(b) < 2 {
		return 0, nil, false
	}
	switch b[1] {
	case '[':
		// X10 mouse (1000/1002 without SGR 1006): ESC [ M Cb Cx Cy.
		// CSI would treat the 'M' as a final byte with empty params, consume
		// only ESC [ M, and leak Cb/Cx/Cy as KeyRunes into the focused field
		// (wheel up → '`' / wheel down → 'a', then ';' and digits for coords).
		if len(b) >= 3 && b[2] == 'M' {
			if len(b) < 6 {
				return 0, nil, false
			}
			return 6, parseX10Mouse(b[3], b[4], b[5]), true
		}
		return parseCSI(b)
	case 'O':
		if len(b) < 3 {
			return 0, nil, false
		}
		return parseSS3(b)
	case 'P': // DCS
		return parseDCS(b)
	case '_': // APC
		return parseAPC(b)
	case ']': // OSC
		return parseOSC(b)
	case 0x1b:
		return 1, KeyEvent{Code: KeyEscape, Press: true}, true
	default:
		// Alt+key
		if b[1] >= 0x20 {
			r, size := utf8.DecodeRune(b[1:])
			if r == utf8.RuneError && size == 1 {
				return 2, KeyEvent{Code: KeyEscape, Press: true}, true
			}
			return 1 + size, KeyEvent{Code: KeyRune, Rune: r, Text: string(b[1 : 1+size]), Mods: ModAlt, Press: true}, true
		}
		return 1, KeyEvent{Code: KeyEscape, Press: true}, true
	}
}

// stringState is the outcome of scanString.
type stringState int

const (
	stringIncomplete stringState = iota // still waiting for the terminator
	stringDone                          // terminated by ST (or BEL)
	stringAborted                       // cut off by an ESC that is not ST
)

// scanString finds the end of an ESC-introduced string (DCS, OSC, APC) that
// starts at b[0]. It returns the payload between the introducer and the
// terminator and the total length of the sequence. Strings end with ST
// (ESC \), or with BEL where the protocol tolerates it.
//
// An ESC that is not followed by '\' cuts the string off instead of being
// swallowed: a truncated reply followed by another one must not make the
// parser wait for a terminator that never comes, and the ESC is the start of
// that next sequence, which the following parseOne round reads.
func scanString(b []byte) (body []byte, consumed int, state stringState) {
	for i := 2; i < len(b); i++ {
		switch b[i] {
		case 0x07:
			return b[2:i], i + 1, stringDone
		case 0x1b:
			if i+1 >= len(b) {
				return nil, 0, stringIncomplete
			}
			if b[i+1] == '\\' {
				return b[2:i], i + 2, stringDone
			}
			return b[2:i], i, stringAborted
		}
	}
	return nil, 0, stringIncomplete
}

// parseDCS handles ESC P ... ST. The only DCS reply the probes ask for is
// XTVERSION (DCS > | name version ST), which becomes CapXTVersion carrying the
// name; every other DCS is skipped.
func parseDCS(b []byte) (int, Event, bool) {
	body, n, state := scanString(b)
	if state == stringIncomplete {
		return 0, nil, false
	}
	if state == stringAborted || !bytes.HasPrefix(body, []byte(">|")) || len(body) <= 2 {
		return n, nil, true
	}
	return n, CapEvent{Kind: CapXTVersion, Data: string(body[2:])}, true
}

func parseAPC(b []byte) (int, Event, bool) {
	// ESC _ payload ESC \  (or BEL). The kitty graphics protocol answers our
	// query with an APC whose payload starts with 'G'; anything else is
	// skipped like DCS.
	body, n, state := scanString(b)
	if state == stringIncomplete {
		return 0, nil, false
	}
	if state == stringAborted || len(body) == 0 || body[0] != 'G' {
		return n, nil, true
	}
	return n, CapEvent{Kind: CapKittyGraphics, Data: string(body)}, true
}

func parseOSC(b []byte) (int, Event, bool) {
	body, n, state := scanString(b)
	if state == stringIncomplete {
		return 0, nil, false
	}
	if state == stringAborted {
		return n, nil, true
	}
	return n, dispatchOSC(body), true
}

// dispatchOSC decodes the body of a complete OSC. Only kitty clipboard
// packets (OSC 5522) become events; every other OSC is swallowed. Metadata
// is a colon-separated key=value list, payload a strict-base64 value —
// malformed packets are ignored, per the read-reply rules of the spec.
func dispatchOSC(body []byte) Event {
	// iTerm2 ReportCellSize reply: OSC 1337 ; ReportCellSize=height;width[;scale]
	if rest, ok := bytes.CutPrefix(body, []byte("1337;ReportCellSize=")); ok {
		return CapEvent{Kind: CapIterm2CellSize, Data: string(rest)}
	}
	// Default background color reply: OSC 11 ; rgb:rrrr/gggg/bbbb
	if rest, ok := bytes.CutPrefix(body, []byte("11;")); ok {
		return CapEvent{Kind: CapBackground, Data: string(rest)}
	}
	const head = "5522;"
	if !bytes.HasPrefix(body, []byte(head)) {
		return nil
	}
	meta := body[len(head):]
	var payload []byte
	if i := bytes.IndexByte(meta, ';'); i >= 0 {
		payload = meta[i+1:]
		meta = meta[:i]
	}
	var ev ClipEvent
	typ, status := "", ""
	for _, field := range strings.Split(string(meta), ":") {
		key, val := field, ""
		if i := strings.IndexByte(field, '='); i >= 0 {
			key, val = field[:i], field[i+1:]
		}
		switch key {
		case "type":
			typ = val
		case "status":
			status = val
		case "mime":
			s, ok := decodeClipB64(val)
			if !ok {
				return nil
			}
			ev.MIME = s
		case "pw":
			s, ok := decodeClipB64(val)
			if !ok {
				return nil
			}
			ev.PW = s
		case "id":
			ev.ID = sanitizeClipID(val)
		case "loc":
			ev.Primary = val == "primary"
		}
	}
	// Write packets are terminal-bound; only read replies concern us.
	if typ != "read" {
		return nil
	}
	switch status {
	case "OK":
		ev.Kind = ClipOK
	case "DATA":
		ev.Kind = ClipData
		data, ok := decodeClipB64Bytes(string(payload))
		if !ok {
			return nil
		}
		ev.Data = data
	case "DONE":
		ev.Kind = ClipDone
	case "":
		return nil
	default:
		// ENOSYS / EPERM / EBUSY, or a status this parser does not know —
		// surface it so a read can fail instead of hanging.
		ev.Kind = ClipErr
		ev.Status = status
	}
	return ev
}

// decodeClipB64 decodes a base64 metadata value (mime, pw).
func decodeClipB64(s string) (string, bool) {
	b, ok := decodeClipB64Bytes(s)
	return string(b), ok
}

// decodeClipB64Bytes uses strict decoding: the spec forbids whitespace and
// requires canonical padding, so corrupted data must not silently pass.
func decodeClipB64Bytes(s string) ([]byte, bool) {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil {
		return nil, false
	}
	return b, true
}

// sanitizeClipID filters an id echo to the characters the spec allows on
// the wire ([a-zA-Z0-9-_+.]).
func sanitizeClipID(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '+', r == '.':
			return r
		}
		return -1
	}, s)
}

func parseSS3(b []byte) (int, Event, bool) {
	// ESC O A/B/C/D etc
	var code KeyCode
	switch b[2] {
	case 'A':
		code = KeyUp
	case 'B':
		code = KeyDown
	case 'C':
		code = KeyRight
	case 'D':
		code = KeyLeft
	case 'H':
		code = KeyHome
	case 'F':
		code = KeyEnd
	case 'P':
		code = KeyF1
	case 'Q':
		code = KeyF2
	case 'R':
		code = KeyF3
	case 'S':
		code = KeyF4
	default:
		return 3, nil, true
	}
	return 3, KeyEvent{Code: code, Press: true}, true
}

func parseCSI(b []byte) (int, Event, bool) {
	// Find final byte (0x40-0x7E) after optional intermediates.
	i := 2
	for i < len(b) {
		c := b[i]
		if c >= 0x40 && c <= 0x7e {
			seq := b[2:i]
			final := c
			consumed := i + 1
			ev := dispatchCSI(seq, final, b[:consumed])
			return consumed, ev, true
		}
		i++
	}
	return 0, nil, false
}

func dispatchCSI(params []byte, final byte, raw []byte) Event {
	switch final {
	case 'A', 'B', 'C', 'D', 'H', 'F':
		mods, press := parseModsAndPress(params)
		var code KeyCode
		switch final {
		case 'A':
			code = KeyUp
		case 'B':
			code = KeyDown
		case 'C':
			code = KeyRight
		case 'D':
			code = KeyLeft
		case 'H':
			code = KeyHome
		case 'F':
			code = KeyEnd
		}
		return KeyEvent{Code: code, Mods: mods, Press: press}
	case '~':
		return parseTildeKey(params)
	case 'u':
		// Kitty keyboard query reply: CSI ? <flags> u (kitty protocol).
		if len(raw) > 2 && raw[2] == '?' {
			return CapEvent{Kind: CapKittyKB, Data: string(raw)}
		}
		// Kitty keyboard / CSI-u: ESC [ code ; mods u
		return parseCSIu(params)
	case 'c':
		// Device Attributes: DA1 is ESC [ ? ... c (or ESC [ ... c), DA2 is
		// ESC [ > type ; version ; rom c.
		if len(params) > 0 && params[0] == '>' {
			return CapEvent{Kind: CapDA2, Data: string(raw)}
		}
		return CapEvent{Kind: CapDA1, Data: string(raw)}
	case 'm', 'M':
		// SGR mouse: ESC [ < btn ; x ; y M/m
		return parseSGRMouse(params, final)
	case 'I':
		return FocusEvent{Focused: true}
	case 'O':
		// Could be focus out ESC [ O — but also SS3. Here inside CSI.
		return FocusEvent{Focused: false}
	case 't':
		// Window reports: ESC [ 48 ; ... t (in-band resize) and
		// ESC [ 6 ; height ; width t (cell size in pixels).
		return parseWindowReport(params)
	case 'n':
		// Device Status Report reply, ESC [ 0 n. It answers the last query of
		// a probe round and marks its end; other DSR forms are ignored.
		if string(params) == "0" {
			return CapEvent{Kind: CapDSR}
		}
		return nil
	case 'y':
		// DECRPM reply to DECRQM: CSI [ ? ] mode ; status $ y.
		if bytes.HasSuffix(params, []byte{'$'}) {
			return CapEvent{Kind: CapDECRQM, Data: string(raw)}
		}
	case 'q':
		if bytes.Contains(raw, []byte{'>'}) {
			return CapEvent{Kind: CapXTVersion, Data: string(raw)}
		}
		return CapEvent{Kind: CapKittyKB, Data: string(raw)}
	case 'Z':
		return KeyEvent{Code: KeyTab, Mods: ModShift, Press: true}
	case 'S':
		// XTSMGRAPHICS response: CSI ? 2 ; <status> ; <mode> S. The terminal
		// answers our sixel query (CSI ? 2 ; 1 ; 0 S) with status 0 when
		// sixel graphics are supported.
		parts := splitParams(params)
		if len(parts) >= 2 && parts[0] == 2 && parts[1] == 0 {
			return CapEvent{Kind: CapSixel, Data: string(raw)}
		}
		return nil
	}
	return nil
}

// parseModsAndPress reads CSI params of the form [code ;] mods [: event_type]
// used by cursor keys (CSI A/B/…) and ~-keys. A lone numeric parameter is the
// leading cursor code (e.g. CSI 1 A), not modifiers.
// Kitty reportEventTypes uses event_type 3 for release (Press=false); 1=press, 2=repeat.
func parseModsAndPress(params []byte) (mods Modifiers, press bool) {
	press = true
	if len(params) == 0 {
		return 0, true
	}
	fields := bytes.Split(params, []byte{';'})
	if len(fields) == 1 && !bytes.Contains(fields[0], []byte{':'}) {
		return 0, true
	}
	return parseModField(fields[len(fields)-1])
}

// parseModField parses "mods" or "mods:event_type".
func parseModField(modField []byte) (mods Modifiers, press bool) {
	press = true
	sub := bytes.Split(modField, []byte{':'})
	n, _ := strconv.Atoi(string(sub[0]))
	mods = modsFromCSI(n)
	if len(sub) >= 2 {
		et, _ := strconv.Atoi(string(sub[1]))
		if et == 3 {
			press = false
		}
	}
	return mods, press
}

func modsFromCSI(n int) Modifiers {
	if n <= 1 {
		return 0
	}
	n-- // CSI mods are 1-based mask+1
	var m Modifiers
	if n&1 != 0 {
		m |= ModShift
	}
	if n&2 != 0 {
		m |= ModAlt
	}
	if n&4 != 0 {
		m |= ModCtrl
	}
	if n&8 != 0 {
		m |= ModSuper
	}
	return m
}

func parseTildeKey(params []byte) Event {
	parts := splitParams(params)
	if len(parts) == 0 {
		return nil
	}
	// xterm modifyOtherKeys mode 2: CSI 27 ; mods ; keycode ~
	// e.g. Shift+Enter → ESC [ 27 ; 2 ; 13 ~
	if parts[0] == 27 && len(parts) >= 3 {
		mods := modsFromCSI(parts[1])
		ev := keyFromCodepoint(parts[2], mods)
		ev.Press = true
		return ev
	}
	code := tildeKeyCode(parts[0])
	if code == KeyNone {
		return nil
	}
	mods, press := parseModsAndPress(params)
	return KeyEvent{Code: code, Mods: mods, Press: press}
}

func tildeKeyCode(n int) KeyCode {
	switch n {
	case 1, 7:
		return KeyHome
	case 2:
		return KeyInsert
	case 3:
		return KeyDelete
	case 4, 8:
		return KeyEnd
	case 5:
		return KeyPageUp
	case 6:
		return KeyPageDown
	case 11:
		return KeyF1
	case 12:
		return KeyF2
	case 13:
		return KeyF3
	case 14:
		return KeyF4
	case 15:
		return KeyF5
	case 17:
		return KeyF6
	case 18:
		return KeyF7
	case 19:
		return KeyF8
	case 20:
		return KeyF9
	case 21:
		return KeyF10
	case 23:
		return KeyF11
	case 24:
		return KeyF12
	case 200:
		// bracketed paste start — handled specially if we buffered; treat as none
		return KeyNone
	case 201:
		return KeyNone
	default:
		return KeyNone
	}
}

func parseCSIu(params []byte) Event {
	fields := bytes.Split(params, []byte{';'})
	if len(fields) == 0 || len(fields[0]) == 0 {
		return nil
	}
	codepoint, _ := strconv.Atoi(string(fields[0]))
	var mods Modifiers
	press := true
	if len(fields) >= 2 {
		mods, press = parseModField(fields[1])
	}
	ev := keyFromCodepoint(codepoint, mods)
	ev.Press = press
	return ev
}

func keyFromCodepoint(codepoint int, mods Modifiers) KeyEvent {
	switch codepoint {
	case 27:
		return KeyEvent{Code: KeyEscape, Mods: mods}
	case 13:
		return KeyEvent{Code: KeyEnter, Mods: mods}
	case 9:
		return KeyEvent{Code: KeyTab, Mods: mods}
	case 127:
		return KeyEvent{Code: KeyBackspace, Mods: mods}
	default:
		r := rune(codepoint)
		return KeyEvent{Code: KeyRune, Rune: r, Text: string(r), Mods: mods}
	}
}

func parseSGRMouse(params []byte, final byte) Event {
	// ESC [ < b ; x ; y M/m  (also urxvt 1015 without '<')
	p := params
	if len(p) > 0 && p[0] == '<' {
		p = p[1:]
	}
	parts := splitParams(p)
	if len(parts) < 3 {
		return nil
	}
	ev := mouseFromButton(parts[0], parts[1]-1, parts[2]-1)
	// Wheel reports always use Press (same as prior SGR path).
	if final == 'm' && ev.Button != MouseWheelUp && ev.Button != MouseWheelDown {
		ev.Action = MouseRelease
	}
	return ev
}

// parseX10Mouse decodes legacy mouse bytes (each is value+32; x/y are 1-based).
func parseX10Mouse(cb, cx, cy byte) Event {
	return mouseFromButton(int(cb)-32, int(cx)-33, int(cy)-33)
}

func mouseFromButton(btn, x, y int) MouseEvent {
	ev := MouseEvent{X: x, Y: y, Action: MousePress}
	motion := btn&32 != 0
	if motion {
		ev.Action = MouseMotion
	}
	if btn&4 != 0 {
		ev.Mods |= ModShift
	}
	if btn&8 != 0 {
		ev.Mods |= ModAlt
	}
	if btn&16 != 0 {
		ev.Mods |= ModCtrl
	}
	b := btn & 0b11000011
	switch b {
	case 0:
		ev.Button = MouseLeft
	case 1:
		ev.Button = MouseMiddle
	case 2:
		ev.Button = MouseRight
	case 64:
		ev.Button = MouseWheelUp
		ev.Action = MousePress
		ev.Wheel = 1
	case 65:
		ev.Button = MouseWheelDown
		ev.Action = MousePress
		ev.Wheel = 1
	default:
		if motion {
			ev.Button = MouseNone
		}
	}
	if motion && ev.Button != MouseNone && ev.Button != MouseWheelUp && ev.Button != MouseWheelDown {
		ev.Action = MouseDrag
	}
	return ev
}

// parseWindowReport decodes CSI Ps ; ... t window reports:
//
//	48 ; rows ; cols [; height_px ; width_px]   in-band resize (mode 2048)
//	 6 ; height ; width                         character cell size in pixels
//
// Only the cell size report (the reply to "CSI 16 t") is a capability; other
// "t" reports (window size in pixels, text area in cells, color count) are not
// cell sizes and are ignored.
func parseWindowReport(params []byte) Event {
	parts := splitParams(params)
	if len(parts) < 3 {
		return nil
	}
	switch parts[0] {
	case 48:
		ev := ResizeEvent{Rows: parts[1], Cols: parts[2]}
		if len(parts) >= 5 {
			ev.YPixel, ev.XPixel = parts[3], parts[4]
		}
		return ev
	case 6:
		if len(parts) == 3 && parts[1] > 0 && parts[2] > 0 {
			return CapEvent{Kind: CapCellSize, Data: string(params)}
		}
	}
	return nil
}

func splitParams(params []byte) []int {
	if len(params) == 0 {
		return nil
	}
	// Strip leading '<' or '?' or '>'
	for len(params) > 0 && (params[0] == '<' || params[0] == '?' || params[0] == '>') {
		params = params[1:]
	}
	var out []int
	start := 0
	for i := 0; i <= len(params); i++ {
		if i == len(params) || params[i] == ';' || params[i] == ':' {
			if i > start {
				n, _ := strconv.Atoi(string(params[start:i]))
				out = append(out, n)
			} else {
				out = append(out, 0)
			}
			start = i + 1
		}
	}
	return out
}
