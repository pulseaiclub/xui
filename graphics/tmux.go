package graphics

import "strings"

// TmuxPassthrough wraps one ESC-introduced control sequence (a kitty APC, a
// sixel DCS, an iTerm2 OSC) in tmux's passthrough, so it reaches the terminal
// instead of being consumed by tmux itself:
//
//	ESC Ptmux ; <sequence with every ESC doubled> ESC \
//
// tmux only forwards these when allow-passthrough is on. Each image chunk is
// wrapped separately: tmux limits how much data one passthrough may carry,
// and the protocols already chunk their payloads.
func TmuxPassthrough(seq string) string {
	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}
