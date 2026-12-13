package input

import "time"

// Event is a tagged terminal input or system event.
type Event interface {
	isEvent()
}

// KeyEvent is a keyboard press or release.
type KeyEvent struct {
	Code  KeyCode
	Rune  rune
	Text  string
	Mods  Modifiers
	Press bool // true = press, false = release
}

func (KeyEvent) isEvent() {}

// Modifiers are key modifier flags.
type Modifiers uint8

const (
	ModShift Modifiers = 1 << iota
	ModAlt
	ModCtrl
	ModSuper
)

// Has reports whether m contains the given modifiers.
func (m Modifiers) Has(want Modifiers) bool {
	return m&want == want
}

// KeyCode identifies special keys.
type KeyCode uint16

const (
	KeyNone KeyCode = iota
	KeyRune         // printable; see KeyEvent.Rune
	KeyEnter
	KeyEscape
	KeyBackspace
	KeyTab
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyHome
	KeyEnd
	KeyInsert
	KeyDelete
	KeyPageUp
	KeyPageDown
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
)

// Matches reports a loose key match (code/rune + required mods).
func (k KeyEvent) Matches(code KeyCode, r rune, mods Modifiers) bool {
	if k.Mods&mods != mods {
		return false
	}
	if code == KeyRune {
		return k.Code == KeyRune && k.Rune == r
	}
	return k.Code == code
}

// CtrlC reports whether this is Ctrl+C.
func (k KeyEvent) CtrlC() bool {
	return (k.Code == KeyRune && k.Rune == 'c' && k.Mods.Has(ModCtrl)) ||
		(k.Code == KeyRune && k.Rune == 0x03)
}

// MouseEvent is a mouse report.
type MouseEvent struct {
	X, Y   int
	Button MouseButton
	Action MouseAction
	Mods   Modifiers
	// Wheel is the number of wheel notches for MouseWheelUp/Down. Zero means 1.
	// App event loops may coalesce rapid flicks into a single event with Wheel>1.
	Wheel int
}

func (MouseEvent) isEvent() {}

// MouseButton identifies a mouse button.
type MouseButton uint8

const (
	MouseNone MouseButton = iota
	MouseLeft
	MouseMiddle
	MouseRight
	MouseWheelUp
	MouseWheelDown
)

// MouseAction is press/release/move/drag.
type MouseAction uint8

const (
	MousePress MouseAction = iota
	MouseRelease
	MouseMotion
	MouseDrag
)

// ResizeEvent is a terminal size change.
type ResizeEvent struct {
	Cols, Rows     int
	XPixel, YPixel int
}

func (ResizeEvent) isEvent() {}

// PasteEvent is bracketed paste content.
type PasteEvent struct {
	Text string
}

func (PasteEvent) isEvent() {}

// FocusEvent reports terminal focus gain/loss.
type FocusEvent struct {
	Focused bool
}

func (FocusEvent) isEvent() {}

// CapEvent is an internal capability probe response (not delivered to apps).
type CapEvent struct {
	Kind CapKind
	Data string
}

func (CapEvent) isEvent() {}

// KittyPasteEvent is a paste fetched over the kitty clipboard protocol
// (paste-events mode 5522). It is deliberately distinct from PasteEvent so
// apps can tell protocol-delivered pastes — image-capable, read via a
// pw-authorized OSC 5522 request — from bracketed paste. Image pastes
// carry Data with an image MIME; text pastes carry Text.
type KittyPasteEvent struct {
	MIME string // e.g. "image/png" or "text/plain"
	Data []byte // raw image bytes; nil for text pastes
	Text string // decoded text; "" for image pastes
}

// IsImage reports whether the paste carries image bytes in Data.
func (e KittyPasteEvent) IsImage() bool { return len(e.Data) > 0 }

func (KittyPasteEvent) isEvent() {}

// ClipEvent is one decoded OSC 5522 clipboard packet (not delivered to apps).
//
// The kitty clipboard protocol talks in packet chains — a paste event is
// OK → DATA (MIME listing) → DONE, a read response is OK → DATA… → DONE —
// so packets are surfaced raw and the engine's clipboard client reassembles
// and correlates them (loop.go handle, like CapEvent).
type ClipEvent struct {
	Kind    ClipKind
	Status  string // error code on ClipErr (ENOSYS / EPERM / EBUSY)
	MIME    string // decoded mime field ("." marks the paste-event listing)
	Data    []byte // decoded payload of a DATA packet
	ID      string // multiplexer echo of our id field ("" when unsolicited)
	PW      string // decoded one-time paste token ("" when absent)
	Primary bool   // loc=primary: paste came from the primary selection
}

func (ClipEvent) isEvent() {}

// ClipKind classifies OSC 5522 packets.
type ClipKind int

const (
	ClipOK ClipKind = iota
	ClipData
	ClipDone
	// ClipErr carries a refused read: ENOSYS (type unavailable), EPERM
	// (permission denied) or EBUSY (multiplexer contention). Without it a
	// failed read would hang until timeout.
	ClipErr
)

// CapKind classifies capability responses.
type CapKind int

const (
	CapDA1 CapKind = iota
	CapKittyKB
	CapDECRQM
	CapXTVersion
	CapKittyGraphics
	CapSixel
	// CapDA2 is the Secondary Device Attributes reply (CSI > type ; ... c).
	// tmux answers it itself with type 84 ("T"), which is how tmux is detected.
	CapDA2
	// CapCellSize is the character-cell size report (CSI 6 ; height ; width t),
	// the reply to the XTWINOPS "16 t" query. Data holds the raw parameters.
	CapCellSize
	// CapIterm2CellSize is iTerm2's ReportCellSize reply
	// (OSC 1337 ; ReportCellSize=height;width[;scale]). Only iTerm2-family
	// terminals answer it, so it is also the signal for the iTerm2 protocol.
	CapIterm2CellSize
	// CapBackground is the terminal default background color reply
	// (OSC 11 ; rgb:rrrr/gggg/bbbb). Data holds the color spec.
	CapBackground
	// CapDSR is the Device Status Report reply (CSI 0 n). Every terminal
	// implements it, so it is sent last and marks the end of a probe round.
	CapDSR
)

// TickEvent is a timer tick used by the components runtime.
type TickEvent struct {
	At time.Time
}

func (TickEvent) isEvent() {}
