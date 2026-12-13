package graphics

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/pulseaiclub/xui/screen"
)

// KittyImage renders via the kitty graphics protocol (APC).
type KittyImage struct {
	bitmapBase
}

func (k *KittyImage) Protocol() ProtocolType { return ProtocolKitty }

func (k *KittyImage) Draw(win screen.Window) {
	if seq := k.sequence(); seq != nil && k.fits(win) {
		k.reserve(win)
		k.placeBitmap(win, seq)
	}
}

func (k *KittyImage) Destroy() { k.setSequence(nil) }

func (k *KittyImage) ResizeTo(opts ResizeOptions, w, h int) {
	pix, changed := k.fit(opts, w, h)
	if pix == nil || !changed {
		return
	}
	png, err := encodePNG(pix)
	if err != nil {
		k.setSequence(nil)
		return
	}
	k.setSequence(kittyPNGSequence(k.id, png, k.w, k.h))
}

func kittyPNGSequence(id uint64, png []byte, cols, rows int) []byte {
	var b strings.Builder
	b64 := base64.StdEncoding.EncodeToString(png)
	for len(b64) > 4096 {
		fmt.Fprintf(&b, "\x1b_Gf=100,i=%d,a=T,c=%d,r=%d,m=1;%s\x1b\\", id, cols, rows, b64[:4096])
		b64 = b64[4096:]
	}
	fmt.Fprintf(&b, "\x1b_Gf=100,i=%d,a=T,c=%d,r=%d,m=0;%s\x1b\\", id, cols, rows, b64)
	return []byte(b.String())
}

// Resize fits the image into the w×h cell area with DefaultResizeOptions.
func (k *KittyImage) Resize(w, h int) { k.ResizeTo(DefaultResizeOptions, w, h) }
