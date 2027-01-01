package huddle

import (
	"errors"
	"image"
	"time"
)

var errNoClipEncoder = errors.New("nothing here encodes video")

func (r *boothRec) end() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ended = true
	if r.enc != nil {
		r.enc.Close()
		r.enc = nil
	}
}

// draw makes the picture there is now, shows it and, in a recording, encodes it.
func (b *Booth) draw() {
	b.mu.Lock()
	cam, r, screen := b.camPic, b.rec, b.hasScreen
	waits := b.screenSt.State == ShareStarting && !screen
	b.mu.Unlock()
	f := b.compose(cam, screen, r)
	if f == nil {
		if r == nil {
			b.preview.forget()
		}
		return
	}
	b.preview.plain = screen // you alone are seen as in a mirror
	b.preview.offer(f, b.changed)
	if r == nil || waits && !r.sized() {
		return // the screen decides the size, and is about to come
	}
	if err := r.take(f); err != nil {
		b.mu.Lock()
		if b.rec == r {
			b.rec = nil
		}
		b.mu.Unlock()
		r.end()
		b.o.Logf("clip: recording: %v", err)
		if r.Failed != nil {
			r.Failed(err)
		}
	}
}

// compose puts the picture together. What it returns is cam itself where that is the
// whole of it, else the loop's own.
func (b *Booth) compose(cam *CameraFrame, screen bool, r *boothRec) *CameraFrame {
	w, h, hd := 0, 0, true
	if r != nil {
		w, h, hd = r.size()
	}
	switch {
	case screen:
		b.picMu.Lock()
		defer b.picMu.Unlock()
		s := &b.screenPic
		if w == 0 {
			w, h, hd = s.W, s.H, s.HD
		}
		if w == s.W && h == s.H && hd == s.HD && !s.FullRange {
			copyNV12(&b.out, s)
		} else {
			b.blank(w, h, hd)
			drawNV12(&b.out, fitted(s.W, s.H, w, h), s, image.Rect(0, 0, s.W, s.H), 0)
		}
		if cam != nil {
			// a fifth of the height, and 20px off a 1080-line picture's corner
			d := (h / 5) &^ 1
			m := max(2, (20*h/1080)&^1)
			x, y := (w-d-m)&^1, (h-d-m)&^1
			side := min(cam.W, cam.H) &^ 1
			cx, cy := (cam.W-side)/2&^1, (cam.H-side)/2&^1
			drawNV12(&b.out, image.Rect(x, y, x+d, y+d), cam, image.Rect(cx, cy, cx+side, cy+side), max(2, 8*h/1080))
		}
	case cam != nil:
		if (w == 0 || w == cam.W && h == cam.H && hd == cam.HD) && !cam.FullRange {
			return cam
		}
		if w == 0 {
			w, h, hd = cam.W, cam.H, cam.HD
		}
		b.blank(w, h, hd)
		drawNV12(&b.out, fitted(cam.W, cam.H, w, h), cam, image.Rect(0, 0, cam.W, cam.H), 0)
	default:
		return nil
	}
	b.out.At = time.Now()
	return &b.out
}

// blank makes the loop's picture a black one.
func (b *Booth) blank(w, h int, hd bool) {
	ensureNV12(&b.out, w, h)
	b.out.HD = hd
	for i := range b.out.Y {
		b.out.Y[i] = 16
	}
	for i := range b.out.UV {
		b.out.UV[i] = 128
	}
}

func (r *boothRec) size() (w, h int, hd bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.w == 0 {
		return 0, 0, true
	}
	return r.w, r.h, r.hd
}

func (r *boothRec) sized() bool { w, _, _ := r.size(); return w != 0 }

// take encodes f, if its time has come.
func (r *boothRec) take(f *CameraFrame) error {
	at, on := r.Clock()
	if !on {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || r.begun && at-r.last < time.Second/boothFPS*3/4 {
		return nil
	}
	if r.enc == nil {
		screen := f.W*f.H > 1280*720
		bps := boothCamBps
		if screen {
			bps = boothScreenBps
		}
		o := encOpts{W: f.W, H: f.H, FPS: boothFPS, Bps: bps, Screen: screen, HD: f.HD, Keep: true}
		enc, err := newVideoEncoder(o, func(string, ...any) {})
		if err != nil {
			return errors.Join(errNoClipEncoder, err)
		}
		r.enc, r.w, r.h, r.hd = enc, f.W, f.H, f.HD
		if r.Size != nil {
			first := image.NewRGBA(image.Rect(0, 0, f.W, f.H))
			nv12ToRGBA(first, f, 1)
			r.Size(f.W, f.H, f.HD, first)
		}
	}
	key := !r.begun || at-r.lastKey >= boothKeyEvery
	// the encoder's clock is the recording's: a pause is no time at all to it
	g := *f
	g.At = r.epoch.Add(at)
	au, err := r.enc.Encode(&g, key)
	if err != nil {
		return err
	}
	if len(au) == 0 || !r.begun && !hasIDR(au) {
		return nil
	}
	isKey := hasIDR(au)
	if isKey {
		r.lastKey = at
	}
	r.begun, r.last = true, at
	r.Picture(au, isKey, at)
	return nil
}

// forget takes the picture away until another comes.
func (p *selfPreview) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.frame.Img != nil {
		p.frame = VideoFrame{Seq: p.frame.Seq + 1}
		p.lastShown = time.Time{}
	}
}

// ---- drawing ----

func copyNV12(dst, src *CameraFrame) {
	full, hd, at := src.FullRange, src.HD, src.At
	ensureNV12(dst, src.W, src.H)
	dst.FullRange, dst.HD, dst.At = full, hd, at
	for y := range dst.H {
		copy(dst.Y[y*dst.YStride:(y+1)*dst.YStride], src.Y[y*src.YStride:])
	}
	for y := range dst.H / 2 {
		copy(dst.UV[y*dst.UVStride:(y+1)*dst.UVStride], src.UV[y*src.UVStride:])
	}
}

// fitted is where a w×h picture goes, whole and centred, in an outW×outH one.
func fitted(w, h, outW, outH int) image.Rectangle {
	dw, dh := outW, outW*h/w
	if dh > outH {
		dw, dh = outH*w/h, outH
	}
	dw, dh = max(2, dw&^1), max(2, dh&^1)
	x, y := (outW-dw)/2&^1, (outH-dh)/2&^1
	return image.Rect(x, y, x+dw, y+dh)
}

// span is what one pixel of a scaled line is made of: n source pixels from at, weighing
// w (out of 256) each.
type span struct {
	at int
	w  []uint16
}

// spans scales src pixels to dst: each takes what it covers, by how much of it. Going
// up, that is between the two nearest.
func spans(src, dst int) []span {
	out := make([]span, dst)
	all := make([]uint16, 0, src+3*dst) // the weights, in one piece
	take := func(n int) []uint16 {
		all = all[:len(all)+n]
		return all[len(all)-n : len(all) : len(all)]
	}
	if src <= dst {
		for i := range out {
			c := (float64(i)+.5)*float64(src)/float64(dst) - .5
			at := min(max(0, int(c)), src-1)
			if c <= float64(at) || at == src-1 {
				out[i] = span{at, append(take(1)[:0], 256)}
				continue
			}
			f := uint16((c-float64(at))*256 + .5)
			out[i] = span{at, append(take(2)[:0], 256-f, f)}
		}
		return out
	}
	r := float64(src) / float64(dst)
	for i := range out {
		a, z := float64(i)*r, float64(i+1)*r
		at, end := int(a), min(src, int(z+.999999))
		w := take(max(1, end-at))
		left := 256
		for j := range w {
			lo, hi := max(a, float64(at+j)), min(z, float64(at+j+1))
			v := min(left, int(max(0, hi-lo)/r*256+.5))
			w[j] = uint16(v)
			left -= v
		}
		w[len(w)/2] += uint16(left)
		out[i] = span{at, w}
	}
	return out
}

// plane scales one plane's rectangle, of n interleaved channels, into another's.
func plane(dst []byte, dstStride int, src []byte, srcStride, sw, sh, dw, dh, n int) {
	xs, ys := spans(sw, dw), spans(sh, dh)
	line := make([]uint32, dw*n)
	sum := make([]uint32, dw*n)
	have := -1 // the source line in line
	for y, v := range ys {
		clear(sum)
		for j, wy := range v.w {
			if wy == 0 {
				continue
			}
			if row := v.at + j; row != have {
				have = row
				from := src[row*srcStride:]
				for x, h := range xs {
					for c := range n {
						var t uint32
						i := h.at*n + c
						for _, wx := range h.w {
							t += uint32(from[i]) * uint32(wx)
							i += n
						}
						line[x*n+c] = t
					}
				}
			}
			for i, t := range line {
				sum[i] += t >> 4 * uint32(wy)
			}
		}
		to := dst[y*dstStride:]
		for i, t := range sum {
			to[i] = uint8(min(255, (t+1<<11)>>12))
		}
	}
}

// drawNV12 draws src's part sr over dst's r, both on even pixels, in dst's colours and
// with corners of radius rad.
func drawNV12(dst *CameraFrame, r image.Rectangle, src *CameraFrame, sr image.Rectangle, rad int) {
	r = r.Intersect(image.Rect(0, 0, dst.W, dst.H))
	w, h := r.Dx(), r.Dy()
	if w < 2 || h < 2 || sr.Dx() < 2 || sr.Dy() < 2 {
		return
	}
	// drawn apart where its edges or its colours have work left
	y, uv, ys, uvs := dst.Y[r.Min.Y*dst.YStride+r.Min.X:], dst.UV[r.Min.Y/2*dst.UVStride+r.Min.X:], dst.YStride, dst.UVStride
	apart := rad > 0 || src.FullRange || src.HD != dst.HD
	if apart {
		y, uv, ys, uvs = make([]byte, w*h), make([]byte, w*h/2), w, w
	}
	plane(y, ys, src.Y[sr.Min.Y*src.YStride+sr.Min.X:], src.YStride, sr.Dx(), sr.Dy(), w, h, 1)
	plane(uv, uvs, src.UV[sr.Min.Y/2*src.UVStride+sr.Min.X:], src.UVStride, sr.Dx()/2, sr.Dy()/2, w/2, h/2, 2)
	if !apart {
		return
	}
	recolour(y, uv, w, h, src, dst.HD)
	for row := range h {
		to, from := dst.Y[(r.Min.Y+row)*dst.YStride+r.Min.X:], y[row*w:(row+1)*w]
		if row >= rad && row < h-rad {
			copy(to, from)
			continue
		}
		for x, v := range from {
			to[x] = mix(to[x], v, inCorner(x, row, w, h, rad))
		}
	}
	for row := range h / 2 {
		to, from := dst.UV[(r.Min.Y/2+row)*dst.UVStride+r.Min.X:], uv[row*w:(row+1)*w]
		for x := 0; x < w; x += 2 {
			a := inCorner(x/2, row, w/2, h/2, rad/2)
			to[x], to[x+1] = mix(to[x], from[x], a), mix(to[x+1], from[x+1], a)
		}
	}
}

// mix is a out of 256 of over on under.
func mix(under, over uint8, a int) uint8 {
	return uint8((int(under)*(256-a) + int(over)*a + 128) >> 8)
}

// inCorner is how much of the pixel (out of 256) is inside a w×h box with corners of
// radius rad.
func inCorner(x, y, w, h, rad int) int {
	cx, cy := 0, 0 // twice how far the pixel's middle is into the corner
	switch {
	case x < rad:
		cx = 2*rad - 2*x - 1
	case x >= w-rad:
		cx = 2*(x-(w-rad)) + 1
	}
	switch {
	case y < rad:
		cy = 2*rad - 2*y - 1
	case y >= h-rad:
		cy = 2*(y-(h-rad)) + 1
	}
	if cx == 0 || cy == 0 {
		return 256
	}
	// the distance to the arc, about, without a square root: d² - r² over 2r
	over := cx*cx + cy*cy - 4*rad*rad // in quarter pixels squared
	return min(256, max(0, 128-over*256/(8*rad)))
}

// recolour turns src's levels and matrix into video levels of BT.709 (hd) or BT.601.
func recolour(y, uv []byte, w, h int, src *CameraFrame, hd bool) {
	if src.FullRange {
		for i, v := range y {
			y[i] = uint8(16 + (int(v)*219+127)/255)
		}
		for i, v := range uv {
			uv[i] = uint8(128 + (int(v)-128)*224/255)
		}
	}
	if src.HD == hd {
		return
	}
	// from R'G'B' by one matrix and back by the other, in 1/65536
	yb, yr, bb, br, rb, rr := -7573, -13627, 66758, 7512, 4918, 67196 // 601 to 709
	if src.HD {
		yb, yr, bb, br, rb, rr = 6657, 12850, 64871, -7252, -4748, 64448
	}
	for row := range h {
		line := y[row*w : (row+1)*w]
		c := uv[row/2*w:]
		for x := range line {
			b, r := int(c[x&^1])-128, int(c[x|1])-128
			line[x] = uint8(min(235, max(16, int(line[x])+(yb*b+yr*r)>>16)))
		}
	}
	for i := 0; i+1 < len(uv); i += 2 {
		b, r := int(uv[i])-128, int(uv[i+1])-128
		uv[i] = uint8(min(240, max(16, 128+(bb*b+br*r)>>16)))
		uv[i+1] = uint8(min(240, max(16, 128+(rb*b+rr*r)>>16)))
	}
}
