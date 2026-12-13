package xui

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pulseaiclub/xui/cell"
	"github.com/pulseaiclub/xui/render"
	"github.com/pulseaiclub/xui/screen"
)

// stubTmuxPassthrough keeps the tests off any real tmux session and reports
// whether the engine asked for passthrough.
func stubTmuxPassthrough(t *testing.T) *bool {
	t.Helper()
	called := new(bool)
	orig := enableTmuxPassthrough
	enableTmuxPassthrough = func() { *called = true }
	t.Cleanup(func() { enableTmuxPassthrough = orig })
	return called
}

// probeTTY records what the engine writes so tests can read the queries back.
type probeTTY struct {
	*fakeTTY
	mu     sync.Mutex
	output bytes.Buffer
}

func (t *probeTTY) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.output.Write(p)
}

func (t *probeTTY) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.output.String()
}

func newProbeXUI(t *testing.T) (*XUI, *probeTTY, *Loop) {
	t.Helper()
	tty := &probeTTY{fakeTTY: newFakeTTY()}
	vx := &XUI{
		tty:       tty,
		screen:    screen.NewScreen(10, 5),
		renderer:  render.NewRenderer(),
		queryDone: make(chan struct{}),
	}
	loop := NewLoop(vx)
	loop.Start()
	t.Cleanup(loop.Stop)
	t.Cleanup(tty.unblock)
	return vx, tty, loop
}

// queryAsync runs QueryTerminal in the background and returns a wait handle.
func queryAsync(vx *XUI, timeout time.Duration) func(t *testing.T) {
	done := make(chan struct{})
	go func() {
		vx.QueryTerminal(timeout)
		close(done)
	}()
	return func(t *testing.T) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("QueryTerminal did not return")
		}
	}
}

// waitWritten blocks until the TTY output contains want.
func waitWritten(t *testing.T, tty *probeTTY, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(tty.String(), want) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("engine never wrote %q; output: %q", want, tty.String())
}

// The replies of a WezTerm-like terminal, in query order, ending with DSR.
const weztermReplies = "\x1b_Gi=31;OK\x1b\\" +
	"\x1b[?62;1;2;4;6;9;15;22;28;29;31c" +
	"\x1b[>1;4000;28c" +
	"\x1bP>|WezTerm 20240203-110809-5046fc22\x1b\\" +
	"\x1b[6;20;10t" +
	"\x1b]1337;ReportCellSize=15.0;7.5;1.3\x07" +
	"\x1b]11;rgb:1c1c/1c1c/1c1c\x07" +
	"\x1b[0n"

func TestQueryTerminalParsesGraphicsReplies(t *testing.T) {
	vx, tty, _ := newProbeXUI(t)
	wait := queryAsync(vx, 3*time.Second)
	waitWritten(t, tty, render.SeqDSR)

	tty.Send(weztermReplies)
	wait(t)

	caps := vx.Caps()
	if !caps.KittyGraphics || !caps.Sixel || !caps.RectangularOps {
		t.Errorf("protocol capabilities = kitty:%t sixel:%t rect:%t, want all true",
			caps.KittyGraphics, caps.Sixel, caps.RectangularOps)
	}
	if caps.Tmux || caps.Iterm2 {
		t.Errorf("tmux/iterm2 wrongly detected: %+v", caps)
	}
	if caps.CellWidth != 10 || caps.CellHeight != 20 {
		t.Errorf("cell size = %dx%d, want 10x20", caps.CellWidth, caps.CellHeight)
	}
	if !caps.Iterm2CellSize || caps.Iterm2CellWidth != 7.5 || caps.Iterm2CellHeight != 15 || caps.Iterm2Scale != 1.3 || !caps.Iterm2HasScale {
		t.Errorf("iterm2 cell size = %+v", caps)
	}
	if caps.XTVersion != "WezTerm 20240203-110809-5046fc22" {
		t.Errorf("XTVERSION = %q", caps.XTVersion)
	}
	want := cell.RGBColor(0x1c, 0x1c, 0x1c)
	if !caps.HasBackground || !caps.Background.Equal(want) {
		t.Errorf("background = %+v (known %t), want %+v", caps.Background, caps.HasBackground, want)
	}
	if caps.ColorLevel != cell.ColorTrue {
		t.Errorf("XTVERSION did not upgrade color level: %v", caps.ColorLevel)
	}
}

// A refusal is not support: the kitty APC answered with an error code, and
// DA1 without feature 4.
func TestQueryTerminalRefusalsAreNotCapabilities(t *testing.T) {
	vx, tty, _ := newProbeXUI(t)
	wait := queryAsync(vx, 3*time.Second)
	waitWritten(t, tty, render.SeqDSR)

	tty.Send("\x1b_Gi=31;EINVAL:nope\x1b\\\x1b[?62;22c\x1b[0n")
	wait(t)

	caps := vx.Caps()
	if caps.KittyGraphics || caps.Sixel || caps.Iterm2 {
		t.Fatalf("refusals enabled capabilities: %+v", caps)
	}
}

// A terminal that answers nothing makes the round last the full timeout, and
// nothing is detected.
func TestQueryTerminalTimeout(t *testing.T) {
	vx, tty, _ := newProbeXUI(t)
	started := time.Now()
	wait := queryAsync(vx, 40*time.Millisecond)
	waitWritten(t, tty, render.SeqDSR)
	wait(t)
	if elapsed := time.Since(started); elapsed < 40*time.Millisecond {
		t.Fatalf("round ended after %s without a reply", elapsed)
	}
	if caps := vx.Caps(); caps.KittyGraphics || caps.Sixel || caps.Tmux {
		t.Fatalf("capabilities invented without replies: %+v", caps)
	}
}

// Inside tmux, DA2 names tmux in the plain round; the graphics queries are
// then repeated wrapped in the passthrough escape, and the replies of that
// round come from the terminal underneath.
func TestQueryTerminalRepeatsWrappedInsideTmux(t *testing.T) {
	enabled := stubTmuxPassthrough(t)
	vx, tty, _ := newProbeXUI(t)
	wait := queryAsync(vx, 3*time.Second)
	waitWritten(t, tty, render.SeqDSR)
	if *enabled {
		t.Fatal("passthrough enabled before tmux was detected")
	}

	// tmux answers the plain round itself: DA1 as a VT220, DA2 with type 84,
	// its own XTVERSION. No kitty, no cell size.
	tty.Send("\x1b[?62;0c\x1b[>84;0;0c\x1bP>|tmux 3.5a\x1b\\\x1b[0n")
	waitWritten(t, tty, "\x1bPtmux;\x1b\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\x1b\\\x1b\\")
	if !*enabled {
		t.Fatal("passthrough was not enabled for the tmux pane")
	}

	// The terminal underneath is kitty: it answers the wrapped round.
	tty.Send("\x1b_Gi=31;OK\x1b\\\x1b[?62;4c\x1bP>|kitty(0.35.2)\x1b\\\x1b[6;17;10t\x1b[0n")
	wait(t)

	caps := vx.Caps()
	if !caps.Tmux || !vx.Tmux() {
		t.Fatalf("tmux not detected: %+v", caps)
	}
	if !caps.KittyGraphics || !caps.Sixel || caps.CellWidth != 10 || caps.CellHeight != 17 {
		t.Fatalf("wrapped round ignored: %+v", caps)
	}
	if caps.XTVersion != "kitty(0.35.2)" {
		t.Fatalf("XTVERSION = %q, want the terminal underneath", caps.XTVersion)
	}

	// The plain round must not be wrapped, and the wrapped round must not
	// repeat DA2, the keyboard query or the DECRQM probes.
	out := tty.String()
	first, rest, ok := strings.Cut(out, "\x1bPtmux;")
	if !ok {
		t.Fatalf("no passthrough round written: %q", out)
	}
	if strings.Contains(first, "\x1bPtmux;") {
		t.Fatalf("plain round wrapped: %q", first)
	}
	if strings.Contains(rest, "[>c") || strings.Contains(rest, "[?u") || strings.Contains(rest, "$p") {
		t.Fatalf("wrapped round repeats non-graphics queries: %q", rest)
	}
	if !strings.Contains(rest, "\x1b\x1b_Gi=31") || !strings.Contains(rest, "\x1b\x1b[16t") ||
		!strings.Contains(rest, "\x1b\x1b[>0q") || !strings.Contains(rest, "\x1b\x1b]1337;ReportCellSize\x07") {
		t.Fatalf("wrapped round lost a graphics query: %q", rest)
	}
	// The round ends with the wrapped DSR; what follows (the keyboard enable
	// writes of enableDetectedFeatures) is plain again.
	round, _, ok := strings.Cut(rest, "\x1bPtmux;\x1b\x1b[5n\x1b\\")
	if !ok {
		t.Fatalf("wrapped round lacks the DSR terminator: %q", rest)
	}
	// Outside the wrapper's own introducer (ESC P) and terminator (ESC \),
	// every ESC is doubled.
	for i := 0; i+1 < len(round); i++ {
		if round[i] != 0x1b {
			continue
		}
		switch round[i+1] {
		case 0x1b, 'P', '\\':
		default:
			t.Fatalf("undoubled ESC at %d in passthrough: %q", i, round)
		}
		i++ // the partner of a doubled ESC
	}
}

func TestQueryTerminalInsideTmuxFromEnvSkipsNothing(t *testing.T) {
	stubTmuxPassthrough(t)
	t.Setenv("TMUX", "/tmp/tmux-1000/default,123,0")
	vx, tty, _ := newProbeXUI(t)
	vx.caps.Tmux = tmuxFromEnv()
	if !vx.Tmux() {
		t.Fatal("$TMUX must report tmux")
	}
	wait := queryAsync(vx, 300*time.Millisecond)
	waitWritten(t, tty, render.SeqDSR)
	// Even with tmux known from the environment, the plain round still asks
	// the keyboard/mode probes (tmux answers those itself) before the wrapped
	// graphics round.
	out := tty.String()
	if !strings.Contains(out, render.SeqKittyKBQuery) || !strings.Contains(out, render.SeqDECRQMSync) {
		t.Fatalf("plain round skipped the mode probes: %q", out)
	}
	if strings.Contains(out, "\x1bPtmux;") {
		t.Fatalf("tmux from the environment skipped the plain round: %q", out)
	}
	tty.Send("\x1b[0n")
	waitWritten(t, tty, "\x1bPtmux;")
	tty.Send("\x1b[0n")
	wait(t)
}

func TestTmuxPassthroughOptOut(t *testing.T) {
	vx, _, _ := newProbeXUI(t)
	vx.opts.DisableTmuxPassthrough = true
	vx.caps.Tmux = true
	if vx.Tmux() {
		t.Fatal("opted out of passthrough but images would still be wrapped")
	}
}

func TestProbeQueriesEndsWithDA1AndDSR(t *testing.T) {
	plain := probeQueries(false)
	if !strings.HasSuffix(plain, render.SeqPrimaryDA+render.SeqDSR) {
		t.Fatalf("probe must end with DA1 then DSR: %q", plain)
	}
	for _, seq := range []string{
		render.SeqKittyGraphicsQuery, render.SeqSixelQuery, render.SeqSecondaryDA,
		render.SeqXTVersion, render.SeqCellSize, render.SeqIterm2CellSize, render.SeqBackgroundColor,
	} {
		if !strings.Contains(plain, seq) {
			t.Fatalf("probe lacks %q: %q", seq, plain)
		}
		// The reply-ordering contract: every graphics query precedes DA1.
		if strings.Index(plain, seq) > strings.Index(plain, render.SeqPrimaryDA) {
			t.Fatalf("%q sent after DA1", seq)
		}
	}
}

func TestCSIParams(t *testing.T) {
	tests := []struct {
		raw  string
		want []int
	}{
		{"\x1b[?62;4;28c", []int{62, 4, 28}},
		{"\x1b[>84;0;0c", []int{84, 0, 0}},
		{"6;17;10", []int{6, 17, 10}},
		{"\x1b[?1;2c", []int{1, 2}},
		{"\x1b[?62c", []int{62}},
	}
	for _, tt := range tests {
		got := csiParams(tt.raw)
		if len(got) != len(tt.want) {
			t.Fatalf("%q = %v, want %v", tt.raw, got, tt.want)
		}
		for i := range got {
			if got[i] != tt.want[i] {
				t.Fatalf("%q = %v, want %v", tt.raw, got, tt.want)
			}
		}
	}
}

func TestParseIterm2CellSize(t *testing.T) {
	cases := []struct {
		data         string
		w, h, scale  float64
		hasScale, ok bool
	}{
		{"17;8;2", 8, 17, 2, true, true},
		{"17.5;8.25", 8.25, 17.5, 0, false, true},
		{"17;8;x", 8, 17, 0, false, true}, // garbage scale counts as absent
		{"0;x;2", 0, 0, 0, false, false},
		{"17", 0, 0, 0, false, false},
		{"17;8;2;9", 0, 0, 0, false, false},
		{"-1;8", 0, 0, 0, false, false},
	}
	for _, c := range cases {
		w, h, scale, hasScale, ok := parseIterm2CellSize(c.data)
		if ok != c.ok || w != c.w || h != c.h || scale != c.scale || hasScale != c.hasScale {
			t.Errorf("%q = (%v,%v,%v,%t,%t), want (%v,%v,%v,%t,%t)",
				c.data, w, h, scale, hasScale, ok, c.w, c.h, c.scale, c.hasScale, c.ok)
		}
	}
}

func TestParseRGBSpec(t *testing.T) {
	for _, rgb := range []string{"f/f/f", "ff/ff/ff", "fff/fff/fff", "ffff/ffff/ffff"} {
		c, ok := parseRGBSpec("rgb:" + rgb)
		if !ok || c != cell.RGBColor(255, 255, 255) {
			t.Errorf("rgb:%s = %+v %t", rgb, c, ok)
		}
	}
	if c, ok := parseRGBSpec("rgb:00/80/00"); !ok || c != cell.RGBColor(0, 128, 0) {
		t.Errorf("rgb:00/80/00 = %+v %t", c, ok)
	}
	if c, ok := parseRGBSpec("rgb:1818/2020/ffff"); !ok || c != cell.RGBColor(0x18, 0x20, 0xff) {
		t.Errorf("rgb:1818/2020/ffff = %+v %t", c, ok)
	}
	for _, bad := range []string{"rgb:ff/ff", "rgb:ff/ff/ff/ff", "rgb:fffff/00/00", "rgb:zz/00/00", "rgb://00/00", "#ffffff", "rgb:ff/ff/ff garbage", ""} {
		if _, ok := parseRGBSpec(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}
