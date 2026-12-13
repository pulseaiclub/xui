package render

// Exported control sequences for engine / capability setup.
const (
	CSI = "\x1b["
	OSC = "\x1b]"
	ST  = "\x1b\\"

	SeqSGRReset    = CSI + "m"
	SeqHideCursor  = CSI + "?25l"
	SeqShowCursor  = CSI + "?25h"
	SeqClearScreen = CSI + "2J"
	SeqHome        = CSI + "H"
	// SeqEraseDown is ED 0 (erase from cursor to end of display). Prefer
	// SeqHome + SeqEraseDown over CSI 2J: Windows Terminal and VS Code push
	// the viewport into scrollback on 2J, leaving stale frames behind.
	SeqEraseDown = CSI + "J"

	SeqSyncSet   = CSI + "?2026h"
	SeqSyncReset = CSI + "?2026l"

	SeqAltEnter = CSI + "?1049h"
	SeqAltExit  = CSI + "?1049l"

	SeqMouseSet   = CSI + "?1002;1003;1004;1006h"
	SeqMouseReset = CSI + "?1002;1003;1004;1006;1016l"

	SeqBracketedPasteSet   = CSI + "?2004h"
	SeqBracketedPasteReset = CSI + "?2004l"

	// Paste events (kitty clipboard ancillary spec, private mode 5522).
	// When set, the terminal answers every user paste action with an
	// unsolicited OSC 5522 MIME-type listing (plus a one-time pw token)
	// instead of a bracketed paste, so images can be pulled via OSC 5522
	// read requests. Terminals that support 5522 MUST NOT send both it and
	// 2004 for the same paste; 5522 wins. Requires kitty >= 0.44.1.
	SeqKittyPasteEventsSet   = CSI + "?5522h"
	SeqKittyPasteEventsReset = CSI + "?5522l"

	SeqUnicodeSet   = CSI + "?2027h"
	SeqUnicodeReset = CSI + "?2027l"

	SeqInBandResizeSet   = CSI + "?2048h"
	SeqInBandResizeReset = CSI + "?2048l"

	SeqKittyKBPop = CSI + "<u"
	// default with reportEventTypes: disambiguate|events|alternates = 7.
	SeqKittyKBPush = CSI + ">7u"

	// xterm modifyOtherKeys mode 2 — fallback when Kitty keyboard is unavailable (tmux).
	SeqModifyOtherKeysSet   = CSI + ">4;2m"
	SeqModifyOtherKeysReset = CSI + ">4;0m"

	SeqPrimaryDA   = CSI + "c"
	SeqSecondaryDA = CSI + ">c"
	// XTVERSION: the terminal answers with DCS > | name version ST.
	SeqXTVersion = CSI + ">0q"
	// Cell size in pixels: the terminal answers CSI 6 ; height ; width t.
	SeqCellSize = CSI + "16t"
	// iTerm2 ReportCellSize: answered with OSC 1337 ; ReportCellSize=h;w[;s].
	SeqIterm2CellSize = OSC + "1337;ReportCellSize\x07"
	// Default background color query (OSC 11), answered with rgb:r/g/b.
	SeqBackgroundColor = OSC + "11;?\x07"
	// Device Status Report (CSI 5 n → CSI 0 n). Implemented by every
	// terminal, so it ends a probe round: its reply means all earlier
	// queries have been answered or dropped.
	SeqDSR = CSI + "5n"

	SeqKittyKBQuery  = CSI + "?u"
	SeqDECRQMSync    = CSI + "?2026$p"
	SeqDECRQMUnicode = CSI + "?2027$p"
	// DECRQM probe for paste events (mode 5522). A terminal that implements
	// the protocol replies CSI ? 5522 ; Ps $ y — Ps 0 or 4 mean unsupported,
	// 1/2/3 mean supported (2 = set-able but currently reset).
	SeqDECRQMKittyPasteEvents = CSI + "?5522$p"

	// Kitty graphics protocol query (APC). The query carries one RGB pixel
	// (f=24, s=1, v=1, base64 of three zero bytes) so it is a well-formed
	// transmission even for a=T; a terminal that understands the protocol
	// replies ESC _ G i=31;OK ESC \, detected as CapKittyGraphics. The id
	// (31) matches the reply the input parser and the engine expect.
	SeqKittyGraphicsQuery = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\"
	// XTSMGRAPHICS sixel query: CSI ? 2 ; 1 ; 0 S (item=2, action=request).
	// Support is reported with status 0: CSI ? 2 ; 0 ; 0 S.
	SeqSixelQuery = CSI + "?2;1;0S"

	SeqFGReset = CSI + "39m"
	SeqBGReset = CSI + "49m"

	// OSC 52 clipboard write: \x1b]52;c;<base64>\x1b\
	SeqOSC52ClipboardPrefix = OSC + "52;c;"
	SeqOSC52ClipboardSuffix = ST
)

// Internal aliases used by render.go
const (
	csi = CSI
	osc = OSC
	st  = ST

	seqSGRReset    = SeqSGRReset
	seqHideCursor  = SeqHideCursor
	seqShowCursor  = SeqShowCursor
	seqClearScreen = SeqClearScreen
	seqHome        = SeqHome
	seqEraseDown   = SeqEraseDown
	seqSyncSet     = SeqSyncSet
	seqSyncReset   = SeqSyncReset
	seqAltEnter    = SeqAltEnter
	seqAltExit     = SeqAltExit
	seqFGReset     = SeqFGReset
	seqBGReset     = SeqBGReset
)
