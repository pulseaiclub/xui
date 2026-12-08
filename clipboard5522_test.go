package xui

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/pulseaiclub/xui/input"
)

// newTestClient builds a clipClient recording every request it writes.
func newTestClient() (*clipClient, *bytes.Buffer) {
	var buf bytes.Buffer
	c := &clipClient{timeout: clipReadTimeout}
	c.write = func(p []byte) (int, error) { return buf.Write(p) }
	return c, &buf
}

// clipReadReply feeds a read response for the given request id.
func clipReadReply(c *clipClient, id, mime string, chunks ...[]byte) {
	post := func(input.Event) {}
	c.handleClip(input.ClipEvent{Kind: input.ClipOK, ID: id}, post)
	for _, ch := range chunks {
		c.handleClip(input.ClipEvent{Kind: input.ClipData, ID: id, MIME: mime, Data: ch}, post)
	}
	c.handleClip(input.ClipEvent{Kind: input.ClipDone, ID: id}, post)
}

func TestClipReadRequest(t *testing.T) {
	// pw rides with the spec's "Paste event" name; id echoes back; primary
	// selection marks loc; the payload is the b64 mime list.
	got := clipReadRequest("xui1", "image/png", "secret", true)
	want := "\x1b]5522;type=read:loc=primary:id=xui1" +
		":pw=c2VjcmV0:name=UGFzdGUgZXZlbnQ=;aW1hZ2UvcG5n\x1b\\"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// No pw: no name either (a name without a token is meaningless).
	if s := clipReadRequest("", "text/plain", "", false); strings.Contains(s, "name=") {
		t.Fatalf("unexpected name without pw: %q", s)
	}
}

func TestClipImagePasteEndToEnd(t *testing.T) {
	c, buf := newTestClient()
	posted := make(chan input.Event, 1)
	rec := func(ev input.Event) { posted <- ev }
	png := bytes.Repeat([]byte{0x89, 0x50, 0x4e, 0x47}, 1024) // 4096 bytes

	feedListingRec(c, rec, "secret123", "text/plain image/png\n")
	// The listing must trigger a read carrying pw + name and png preference.
	req := buf.String()
	if !strings.Contains(req, "pw=c2VjcmV0MTIz") || !strings.Contains(req, "name=UGFzdGUgZXZlbnQ=") {
		t.Fatalf("request missing pw/name: %q", req)
	}
	if !strings.Contains(req, ";aW1hZ2UvcG5n") { // b64("image/png")
		t.Fatalf("request did not ask for image/png: %q", req)
	}
	id := "xui1"
	if !strings.Contains(req, "id="+id) {
		t.Fatalf("request missing id: %q", req)
	}

	// Reply in two chunks plus DONE; the event must carry the joined bytes.
	clipReadReply(c, id, "image/png", png[:1000], png[1000:])
	select {
	case ev := <-posted:
		img, ok := ev.(input.KittyPasteEvent)
		if !ok || !img.IsImage() {
			t.Fatalf("got %#v", ev)
		}
		if !bytes.Equal(img.Data, png) || img.MIME != "image/png" {
			t.Fatalf("payload mismatch: %d bytes, mime %q", len(img.Data), img.MIME)
		}
	case <-time.After(time.Second):
		t.Fatal("no event posted")
	}
}

func TestClipTextPasteFallback(t *testing.T) {
	c, buf := newTestClient()
	posted := make(chan input.Event, 1)
	rec := func(ev input.Event) { posted <- ev }
	feedListingRec(c, rec, "tk", "text/plain")
	if !strings.Contains(buf.String(), ";dGV4dC9wbGFpbg==") { // b64("text/plain")
		t.Fatalf("did not request text/plain: %q", buf.String())
	}
	clipReadReply(c, "xui1", "text/plain", []byte("hello\r\nworld\r"))
	select {
	case ev := <-posted:
		p, ok := ev.(input.KittyPasteEvent)
		if !ok || p.IsImage() || p.Text != "hello\nworld\n" || p.MIME != "text/plain" {
			t.Fatalf("got %#v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no event posted")
	}
}

func TestClipListingWithoutUsableMime(t *testing.T) {
	c, buf := newTestClient()
	feedListingRec(c, func(input.Event) {}, "tk", "text/html application/x-plt")
	if buf.Len() != 0 {
		t.Fatalf("unexpected read request: %q", buf.String())
	}
}

func TestClipRefusedReadStaysQuiet(t *testing.T) {
	c, _ := newTestClient()
	posted := make(chan input.Event, 1)
	rec := func(ev input.Event) { posted <- ev }
	feedListingRec(c, rec, "tk", "image/png")
	c.handleClip(input.ClipEvent{Kind: input.ClipErr, ID: "xui1", Status: "EPERM"}, rec)
	select {
	case ev := <-posted:
		t.Fatalf("refused read must not post: %#v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

// A new paste while a read is in flight supersedes it: the old waiter gets an
// error and only the new paste can post.
func TestClipSupersede(t *testing.T) {
	c, _ := newTestClient()
	posted := make(chan input.Event, 4)
	rec := func(ev input.Event) { posted <- ev }
	feedListingRec(c, rec, "tk1", "image/png")                // starts read xui1
	feedListingRec(c, rec, "tk2", "text/plain;charset=utf-8") // starts read xui2
	clipReadReply(c, "xui2", "text/plain;charset=utf-8", []byte("second"))
	deadline := time.After(time.Second)
	seen := 0
	for seen < 1 {
		select {
		case ev := <-posted:
			if _, ok := ev.(input.KittyPasteEvent); !ok {
				t.Fatalf("got %#v", ev)
			}
			seen++
		case <-deadline:
			t.Fatal("no event posted")
		}
	}
	// Finishing the stale xui1 must not post anything.
	clipReadReply(c, "xui1", "image/png", []byte("stale"))
	select {
	case ev := <-posted:
		t.Fatalf("stale read posted: %#v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestClipReadTimeout(t *testing.T) {
	c, _ := newTestClient()
	c.timeout = 10 * time.Millisecond
	posted := make(chan input.Event, 1)
	rec := func(ev input.Event) { posted <- ev }
	feedListingRec(c, rec, "tk", "image/png")
	select {
	case ev := <-posted:
		t.Fatalf("timed-out read must not post: %#v", ev)
	case <-time.After(200 * time.Millisecond):
	}
	// After the timeout the client is idle again: a fresh listing works.
	c.timeout = time.Second
	feedListingRec(c, rec, "tk2", "text/plain")
	clipReadReply(c, "xui2", "text/plain", []byte("ok"))
	select {
	case ev := <-posted:
		if p, ok := ev.(input.KittyPasteEvent); !ok || p.Text != "ok" {
			t.Fatalf("got %#v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("second read did not complete")
	}
}

func TestPickClipMime(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"text/plain", "image/png"}, "image/png"},
		{[]string{"image/jpeg"}, "image/jpeg"},
		{[]string{"text/plain", "text/html"}, "text/plain"},
		{[]string{"text/plain;charset=utf-8"}, "text/plain;charset=utf-8"},
		{[]string{"text/html"}, ""},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := pickClipMime(tc.in); got != tc.want {
			t.Fatalf("pickClipMime(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// feedListingRec is feedListing with a recording post func.
func feedListingRec(c *clipClient, post func(input.Event), pw, mimes string) {
	c.handleClip(input.ClipEvent{Kind: input.ClipOK, PW: pw}, post)
	c.handleClip(input.ClipEvent{Kind: input.ClipData, MIME: ".", PW: pw, Data: []byte(mimes)}, post)
	c.handleClip(input.ClipEvent{Kind: input.ClipDone, PW: pw}, post)
}
