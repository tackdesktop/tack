package bgblur

import (
	"image"

	"golang.org/x/image/draw"
)

// picture is what an Effect puts behind the person, and that made ready for the
// size of the frames: BackgroundShader's "bg" effect, which shows the picture as
// object-fit: cover does and mixes it by the same mask the blur uses.
type picture struct {
	src  image.Image
	size image.Point
	full bool
	hd   bool
	y    []byte // size.X×size.Y
	uv   []byte // Cb,Cr at half of it
}

// Where the picture begins and is whole, in the mask. Nearer the person than the
// blur's (0.4 and 0.6): a rim of the room's own colour that the blur hides shows
// against a picture.
const (
	edgeIn  = 0.2
	edgeOut = 0.5
)

// SetPicture puts img behind the person instead of blurring what is there; nil
// blurs it again.
func (e *Effect) SetPicture(img image.Image) { e.picture = picture{src: img} }

// fit makes the planes for frames of w×h.
func (p *picture) fit(w, h int, full, hd bool) {
	if p.size == image.Pt(w, h) && p.full == full && p.hd == hd && p.y != nil {
		return
	}
	p.size, p.full, p.hd = image.Pt(w, h), full, hd
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(rgba, rgba.Bounds(), p.src, cover(p.src.Bounds(), w, h), draw.Src, nil)
	p.y, p.uv = make([]byte, w*h), make([]byte, (w/2)*(h/2)*2)
	for y := range h {
		for x := range w {
			c := rgba.Pix[y*rgba.Stride+x*4:]
			p.y[y*w+x], _, _ = toYUV(float32(c[0]), float32(c[1]), float32(c[2]), full, hd)
		}
	}
	for y := range h / 2 {
		for x := range w / 2 {
			var r, g, b float32
			for _, o := range [4]int{0, 4, rgba.Stride, rgba.Stride + 4} {
				c := rgba.Pix[2*y*rgba.Stride+8*x+o:]
				r, g, b = r+float32(c[0]), g+float32(c[1]), b+float32(c[2])
			}
			i := (y*(w/2) + x) * 2
			_, p.uv[i], p.uv[i+1] = toYUV(r/4, g/4, b/4, full, hd)
		}
	}
}

// cover is the part of r that fills w×h, in its middle.
func cover(r image.Rectangle, w, h int) image.Rectangle {
	cw, ch := r.Dx(), r.Dx()*h/max(w, 1)
	if ch > r.Dy() {
		cw, ch = r.Dy()*w/max(h, 1), r.Dy()
	}
	return image.Rectangle{Max: image.Pt(max(cw, 1), max(ch, 1))}.Add(r.Min.Add(image.Pt((r.Dx()-cw)/2, (r.Dy()-ch)/2)))
}

// toYUV is the colour's Y, Cb and Cr, from 0..255.
func toYUV(r, g, b float32, full, hd bool) (y, u, v byte) {
	kr, kb := float32(.299), float32(.114)
	if hd {
		kr, kb = .2126, .0722
	}
	l := kr*r + (1-kr-kb)*g + kb*b
	cb, cr := (b-l)/(2*(1-kb)), (r-l)/(2*(1-kr))
	if !full {
		l, cb, cr = 16+l*219/255, cb*224/255, cr*224/255
	}
	return to8(l), to8(128 + cb), to8(128 + cr)
}

// behind puts the picture in f where the mask has no person.
func (e *Effect) behind(f *Frame) {
	e.fit(f.W, f.H, f.FullRange, f.HD)
	w, h := f.W, f.H
	e.mix(f.Y, f.YStride, w, h, 1, e.y, w)
	e.mix(f.UV, f.UVStride, w/2, h/2, 2, e.uv, w/2*2)
}

// mix is one plane's: pw×ph samples of n bytes.
func (e *Effect) mix(plane []byte, stride, pw, ph, n int, bg []byte, bgStride int) {
	mw, mh := e.mw, e.mh
	xm := make([]tap, pw)
	for x := range xm {
		xm[x] = texTap((float32(x)+0.5)/float32(pw), mw)
	}
	e.par(ph, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			t := texTap((float32(y)+0.5)/float32(ph), mh)
			r0, r1 := e.mask[int(t.i0)*mw:][:mw], e.mask[int(t.i1)*mw:][:mw]
			row, back := plane[y*stride:][:pw*n], bg[y*bgStride:][:pw*n]
			for x, tx := range xm {
				a := r0[tx.i0] + (r0[tx.i1]-r0[tx.i0])*tx.f
				b := r1[tx.i0] + (r1[tx.i1]-r1[tx.i0])*tx.f
				switch m := a + (b-a)*t.f; {
				case m <= edgeIn: // the person
				case m >= edgeOut:
					copy(row[x*n:x*n+n], back[x*n:])
				default:
					c := smoothstep(edgeIn, edgeOut, m)
					for k := x * n; k < x*n+n; k++ {
						row[k] = to8(float32(row[k]) + (float32(back[k])-float32(row[k]))*c)
					}
				}
			}
		}
	})
}
