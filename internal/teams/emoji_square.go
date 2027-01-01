package teams

import (
	"image"

	"github.com/some-du6e/clack/internal/imgcache"
)

// squared is img within a transparent square no bigger than an emoji needs, what it
// takes charged to b.
func squared(img image.Image, b *imgcache.Budget) (image.Image, error) {
	in := img.Bounds()
	side := min(max(in.Dx(), in.Dy()), emojiSide)
	w, h := side, side
	if in.Dx() > in.Dy() {
		h = max(1, in.Dy()*side/in.Dx())
	} else {
		w = max(1, in.Dx()*side/in.Dy())
	}
	if err := imgcache.ChargeFunc(b)(4 * int64(side*side+w*h)); err != nil {
		return nil, err
	}
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	if err := imgcache.ScaleInto(small, img, in, b); err != nil {
		return nil, err
	}
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	at := image.Pt((side-w)/2, (side-h)/2)
	for y := range h {
		copy(out.Pix[out.PixOffset(at.X, at.Y+y):], small.Pix[small.PixOffset(0, y):small.PixOffset(0, y)+4*w])
	}
	return out, nil
}
