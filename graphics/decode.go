package graphics

import (
	"bytes"
	"image"
	"image/png"
	"io"

	_ "image/gif"  // GIF decoding for Decode.
	_ "image/jpeg" // JPEG decoding for Decode.
)

// Decode decodes an image from r: PNG, JPEG or GIF.
func Decode(r io.Reader) (image.Image, error) {
	img, _, err := image.Decode(r)
	return img, err
}

// encodePNG encodes img as PNG: iTerm2 requires it, and it is kitty's
// compressed format of choice. Best speed: the default level spends several
// times the CPU for a tenth of the bytes, and this runs on the UI thread.
func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
