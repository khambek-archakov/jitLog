package share

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg" // kept for robustness — not needed by any asset currently embedded, all genuine PNGs.
	_ "image/png"

	shareassets "github.com/khambek-archakov/jitLog/assets/share"
)

var (
	logoImage           = mustDecodeImage(shareassets.LogoPNG, "logo.png")
	sealImage           = mustDecodeImage(shareassets.SealPNG, "seal.png")
	seigaihaBottomImage = mustDecodeImage(shareassets.SeigaihaBottomPNG, "seigaiha_bottom.png")
)

// mustDecodeImage panics on an image that doesn't decode: the files are
// embedded at build time, so that can only be a broken build.
func mustDecodeImage(data []byte, name string) image.Image {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		panic(fmt.Errorf("decode embedded image %s: %w", name, err))
	}

	return img
}
