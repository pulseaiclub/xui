package xui

import (
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pulseaiclub/xui/input"
	"github.com/pulseaiclub/xui/render"
)

// clipPasteName is the base64-encoded human-readable name the spec requires
// alongside a paste-event pw token ("Paste event"), so the terminal can skip
// its permission prompt for the paste the user just made.
const clipPasteName = "UGFzdGUgZXZlbnQ="

// clipReadTimeout bounds one OSC 5522 read request. A conforming terminal
// always answers (data or error status); anything past this is a broken or
// unresponsive terminal and the read is given up.
const clipReadTimeout = 5 * time.Second

// clipClient reassembles kitty clipboard (OSC 5522) packet chains and runs
// read requests. It is the consumer of input.ClipEvent (routed by Loop.handle
// like input.CapEvent): paste notifications become KittyPasteEvent on the
// loop channel, app code never sees packets.
//
// Not safe for concurrent handle/start; the mutex is for the timeout timer
// and supersede paths only.
type clipClient struct {
	vx *XUI

	// write sends raw bytes to the TTY; bound to vx.WriteRaw in New so tests
	// can record requests instead of touching a terminal.
	write func([]byte) (int, error)

	// timeout bounds one read; a field so tests can shorten it.
	timeout time.Duration

	mu      sync.Mutex
	seq     uint64       // id counter for read requests
	listing *clipListing // paste-event MIME listing being assembled
	read    *clipRead    // in-flight read request (nil when idle)
	timer   *time.Timer  // read timeout guard
}

// clipListing collects one unsolicited paste notification: OK (pw, loc)
// → DATA (mime ".", the b64 MIME list) → DONE.
type clipListing struct {
	buf     []byte
	pw      string
	primary bool
}

// clipRead is one issued type=read request and its reassembled answer.
type clipRead struct {
	id   string
	mime string
	res  chan clipResult // buffered 1: exactly one completion per read
	buf  []byte
}

type clipResult struct {
	data []byte
	mime string
	err  error
}

func newClipClient(vx *XUI) *clipClient {
	return &clipClient{
		vx:      vx,
		timeout: clipReadTimeout,
	}
}

// start binds the TTY write path (called from XUI.New once the tty exists).
func (c *clipClient) start() {
	c.write = func(p []byte) (int, error) { return c.vx.WriteRaw(p) }
}

// handleClip consumes one decoded OSC 5522 packet.
func (c *clipClient) handleClip(ev input.ClipEvent, post func(input.Event)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch ev.Kind {
	case input.ClipOK:
		if ev.ID == "" {
			// Unsolicited paste notification: a fresh listing starts the
			// chain, replacing any stale half-assembled one.
			c.listing = &clipListing{pw: ev.PW, primary: ev.Primary}
		}
	case input.ClipData:
		if ev.MIME == "." && ev.ID == "" {
			// The listing payload: mime field "." carries the MIME list.
			if c.listing == nil {
				c.listing = &clipListing{pw: ev.PW, primary: ev.Primary}
			}
			c.listing.buf = append(c.listing.buf, ev.Data...)
			return
		}
		if c.read != nil && (ev.ID == "" || ev.ID == c.read.id) {
			c.read.buf = append(c.read.buf, ev.Data...)
		}
	case input.ClipDone:
		if ev.ID == "" {
			if l := c.listing; l != nil {
				c.listing = nil
				c.finishListing(l, post)
			}
			return
		}
		if c.read != nil && ev.ID == c.read.id {
			c.stopTimerLocked()
			c.completeLocked(c.read, c.read.buf, nil)
		}
	case input.ClipErr:
		code := ev.Status
		if code == "" {
			code = "EIO"
		}
		switch {
		case c.read != nil && (ev.ID == "" || ev.ID == c.read.id):
			c.stopTimerLocked()
			c.completeLocked(c.read, nil, fmt.Errorf("xui: clipboard read refused (%s)", code))
		default:
			c.listing = nil // a listing chain died mid-flight; drop it
		}
	}
}

// pickClipMime chooses what to fetch from a paste listing: an image when the
// clipboard holds one (png preferred), otherwise plain text. Returns "" when
// nothing useful is offered.
func pickClipMime(mimes []string) string {
	for _, m := range mimes {
		if m == "image/png" {
			return m
		}
	}
	for _, m := range mimes {
		if strings.HasPrefix(m, "image/") {
			return m
		}
	}
	for _, m := range mimes {
		if m == "text/plain" || strings.HasPrefix(m, "text/plain;") {
			return m
		}
	}
	return ""
}

// finishListing turns a completed paste notification into a read request for
// the best MIME on offer. Called with c.mu held.
func (c *clipClient) finishListing(l *clipListing, post func(input.Event)) {
	mimes := strings.Fields(string(l.buf))
	mime := pickClipMime(mimes)
	if mime == "" {
		return // e.g. text/html only: nothing we can turn into an event
	}
	r := c.startReadLocked(mime, l.pw, l.primary)
	go func() {
		res := <-r.res // timer or DONE both complete exactly once
		if res.err != nil {
			return // refused or timed out: stay quiet, like a dead key
		}
		if strings.HasPrefix(res.mime, "image/") {
			post(input.KittyPasteEvent{MIME: res.mime, Data: res.data})
			return
		}
		post(input.KittyPasteEvent{MIME: res.mime, Text: normalizeClipText(res.data)})
	}()
}

// startReadLocked issues a type=read request, superseding any in-flight one.
// Called with c.mu held.
func (c *clipClient) startReadLocked(mime, pw string, primary bool) *clipRead {
	if c.read != nil {
		c.stopTimerLocked()
		c.read.res <- clipResult{mime: c.read.mime, err: fmt.Errorf("xui: clipboard read superseded")}
		c.read = nil
	}
	c.seq++
	id := fmt.Sprintf("xui%d", c.seq)
	r := &clipRead{
		id:   id,
		mime: mime,
		res:  make(chan clipResult, 1),
	}
	c.read = r
	if c.write != nil {
		_, _ = c.write([]byte(clipReadRequest(id, mime, pw, primary)))
	}
	c.timer = time.AfterFunc(c.timeout, func() { c.readTimeout(id) })
	return r
}

// readTimeout fails a read whose terminal never answered.
func (c *clipClient) readTimeout(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.read == nil || c.read.id != id {
		return
	}
	c.completeLocked(c.read, nil, fmt.Errorf("xui: clipboard read timed out"))
}

// stopTimerLocked disarms the read timeout. Called with c.mu held.
func (c *clipClient) stopTimerLocked() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

// completeLocked delivers exactly one result to the waiting fetch goroutine.
// Called with c.mu held.
func (c *clipClient) completeLocked(r *clipRead, data []byte, err error) {
	if c.read == r {
		c.read = nil
	}
	r.res <- clipResult{data: data, mime: r.mime, err: err}
}

// clipReadRequest builds the read-request escape sequence:
//
//	OSC 5522;type=read[:loc=primary][:id=…][:pw=…:name=…];<b64 mime list>ST
//
// pw is sent with the spec's "Paste event" name so the terminal grants the
// read without prompting (the token belongs to the paste just made).
func clipReadRequest(id, mime, pw string, primary bool) string {
	var meta strings.Builder
	meta.WriteString("type=read")
	if primary {
		meta.WriteString(":loc=primary")
	}
	if id != "" {
		meta.WriteString(":id=")
		meta.WriteString(id)
	}
	if pw != "" {
		meta.WriteString(":pw=")
		meta.WriteString(base64.StdEncoding.EncodeToString([]byte(pw)))
		meta.WriteString(":name=")
		meta.WriteString(clipPasteName)
	}
	meta.WriteString(";")
	meta.WriteString(base64.StdEncoding.EncodeToString([]byte(mime)))
	return render.OSC + "5522;" + meta.String() + render.ST
}

// normalizeClipText mirrors the bracketed-paste normalization: CRLF and CR
// become LF so a text paste reads the same from either path.
func normalizeClipText(b []byte) string {
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}
