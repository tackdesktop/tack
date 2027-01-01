package huddle

import (
	"image"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

// VideoFrame is the newest decoded picture of one remote video. Img is
// owned by the session; treat it as read-only. Seq grows with each frame
// (a new Img pointer every time, so Gio re-uploads it).
type VideoFrame struct {
	Img *image.RGBA
	Seq uint64
	At  time.Time
}

// videoSink decodes one remote H.264 track into RGBA frames off the UI
// goroutine. Pictures are converted only while someone looks at them
// (Session.Frame marks the stream wanted) and at most maxFPS times a second.
type videoSink struct {
	key    string // attendee id, with "#content" for a screen share
	ssrc   uint32
	pc     *webrtc.PeerConnection
	notify func()
	logf   func(string, ...any)
	nudged bool // show asked for a redraw since the stream was last wanted (run's goroutine)

	mu     sync.Mutex
	frame  VideoFrame
	pool   [3]*image.RGBA
	next   int
	wanted atomic.Int64 // unix nanos of the last Frame() call

	idle  atomic.Bool // a seat nobody is on: what comes is thrown away
	again atomic.Bool // someone new is on it: start over

	keyframe  atomic.Bool
	decoded   atomic.Int64
	packets   atomic.Int64
	lost      atomic.Int64 // times something never came
	lastPLI   time.Time
	lastShown time.Time
}

const maxFPS = 30

// brokenFor is how long the last good picture stands for the ones that came
// after a loss. Longer, and one that is smeared says more.
const brokenFor = 2 * time.Second

// begin starts over for someone else on the same line.
func (v *videoSink) begin() {
	v.mu.Lock()
	v.frame.Img = nil
	v.mu.Unlock()
	v.again.Store(true)
	v.idle.Store(false)
}

func (v *videoSink) pli() {
	if v.pc == nil || time.Since(v.lastPLI) < time.Second {
		return
	}
	v.lastPLI = time.Now()
	_ = v.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: v.ssrc}})
}

// The end of a picture that nothing comes after, as what a shared screen shows
// last, is asked for after endAfter, then twice more, each after twice as long,
// and then a whole picture is. What wasn't sent yet is nothing to who is asked.
const (
	endAfter = 60 * time.Millisecond
	endTries = 3
)

func (v *videoSink) askEnd(next uint16) {
	if v.pc != nil {
		_ = v.pc.WriteRTCP([]rtcp.Packet{&rtcp.TransportLayerNack{MediaSSRC: v.ssrc, Nacks: []rtcp.NackPair{{PacketID: next, LostPackets: 7}}}})
	}
}

func (v *videoSink) run(track *webrtc.TrackRemote, done <-chan struct{}) {
	in := &pictures{}
	dec := newDecoder(v.logf)
	defer func() { dec.close() }()
	var broken time.Time // since something is missing in what comes, zero when whole
	if !v.idle.Load() {
		v.pli()
	}
	// give decodes and shows what is whole
	give := func() {
		for {
			now := time.Now()
			picture, lost := in.pop(now)
			if lost {
				v.lost.Add(1)
				if broken.IsZero() {
					broken = now
				}
			}
			if picture == nil {
				if lost {
					v.pli()
				}
				break
			}
			frames, err := dec.decode(picture)
			if err != nil && broken.IsZero() {
				broken = now
			}
			for _, f := range frames {
				v.decoded.Add(1)
				if f.whole() {
					v.keyframe.Store(true)
					broken = time.Time{}
				}
				// what builds on a picture that never came is smeared: the
				// last good one stays instead, for as long as a whole one
				// may take to come
				if v.idle.Load() || v.again.Load() || !broken.IsZero() && now.Sub(broken) < brokenFor {
					continue
				}
				v.show(f)
			}
			if !broken.IsZero() {
				v.pli()
			}
		}
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	asked := 0 // for the end of the newest picture
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			if (!v.keyframe.Load() || !broken.IsZero()) && !v.idle.Load() { // ask until a whole picture is there
				v.lastPLI = time.Time{}
				v.pli()
			}
		default:
		}
		wait := 2 * time.Second
		if in.waiting() || !broken.IsZero() { // nothing more may come to tell that a piece is missing
			wait = pictureWait * 3 / 4
		}
		next, open := in.open()
		if open && asked < endTries && !v.idle.Load() {
			wait = endAfter << asked
		}
		_ = track.SetReadDeadline(time.Now().Add(wait))
		pkt, _, err := track.ReadRTP()
		if err != nil {
			select {
			case <-done:
				return
			default:
			}
			if isTimeout(err) {
				if v.idle.Load() {
					continue
				}
				if open {
					if asked++; asked <= endTries {
						v.askEnd(next)
					} else if broken.IsZero() { // from here on it is asked for until it comes
						broken = time.Now()
						v.pli()
					}
				}
				give()
				continue
			}
			return
		}
		v.packets.Add(1)
		if v.idle.Load() {
			continue
		}
		if v.again.Swap(false) {
			in = &pictures{}
			dec.close()
			dec = newDecoder(v.logf)
			broken = time.Time{}
			v.keyframe.Store(false)
			v.lastPLI = time.Time{}
			v.pli()
		}
		asked = 0
		in.push(pkt, time.Now())
		give()
	}
}

func isTimeout(err error) bool {
	type timeout interface{ Timeout() bool }
	t, ok := err.(timeout)
	return ok && t.Timeout()
}

func (v *videoSink) show(f decoded) {
	now := time.Now()
	if now.UnixNano()-v.wanted.Load() > int64(2*time.Second) && !v.lastShown.IsZero() {
		// Nobody drew it for 2 s: decode (for references) but don't
		// convert. The window draws only when something changes, so a
		// stream that paused that long while on screen would stay
		// frozen: ask for one redraw, which marks it wanted again
		// (latest) if a tile still shows it.
		if !v.nudged {
			v.nudged = true
			if v.notify != nil {
				v.notify()
			}
		}
		return
	}
	v.nudged = false
	if now.Sub(v.lastShown) < time.Second/maxFPS {
		return
	}
	w, h := f.size()
	if w == 0 || h == 0 {
		return
	}
	v.lastShown = now
	img := v.pool[v.next]
	if img == nil || img.Rect.Dx() != w || img.Rect.Dy() != h {
		img = image.NewRGBA(image.Rect(0, 0, w, h))
		v.pool[v.next] = img
	}
	if !f.draw(img) {
		return
	}
	v.next = (v.next + 1) % len(v.pool)
	// A fresh header over the pooled pixels: Gio keys textures by image.
	out := &image.RGBA{Pix: img.Pix, Stride: img.Stride, Rect: img.Rect}
	v.mu.Lock()
	v.frame = VideoFrame{Img: out, Seq: v.frame.Seq + 1, At: now}
	v.mu.Unlock()
	if v.notify != nil {
		v.notify()
	}
}

func (v *videoSink) latest() VideoFrame {
	v.wanted.Store(time.Now().UnixNano())
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.frame
}

func (v *videoSink) size() (w, h int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.frame.Img == nil {
		return 0, 0
	}
	return v.frame.Img.Rect.Dx(), v.frame.Img.Rect.Dy()
}

func clamp8(x int32) uint8 {
	if x < 0 {
		return 0
	}
	if x > 255 {
		return 255
	}
	return uint8(x)
}

// systemYUV does yuv420ToRGBA's work where the system has something quicker. It
// reports whether it did.
var systemYUV func(dst *image.RGBA, Y, Cb, Cr []byte, ys, cs, cropX, cropY int, full, hd bool) bool

// colours are what a picture's numbers mean, times 65536.
type colours struct{ off, y, rv, gu, gv, bu int32 }

// coloursOf gives them for the levels (0 to 255, or video's 16 to 235) and the
// standard, BT.601 or HD's BT.709.
func coloursOf(full, hd bool) colours {
	switch {
	case full && hd:
		return colours{0, 65536, 103206, 12276, 30679, 121609}
	case full:
		return colours{0, 65536, 91881, 22554, 46802, 116130}
	case hd:
		return colours{16, 76309, 117489, 13975, 34925, 138438}
	}
	return colours{16, 76309, 104597, 25675, 53279, 132201}
}

// yuv420ToRGBA converts 4:2:0 planes.
func yuv420ToRGBA(dst *image.RGBA, Y, Cb, Cr []byte, ys, cs, cropX, cropY int, full, hd bool) {
	if systemYUV == nil || !systemYUV(dst, Y, Cb, Cr, ys, cs, cropX, cropY, full, hd) {
		plainYUV(dst, Y, Cb, Cr, ys, cs, cropX, cropY, full, hd)
	}
}

func plainYUV(dst *image.RGBA, Y, Cb, Cr []byte, ys, cs, cropX, cropY int, full, hd bool) {
	w, h, c := dst.Rect.Dx(), dst.Rect.Dy(), coloursOf(full, hd)
	for y := 0; y < h; y++ {
		sy := y + cropY
		yrow := Y[sy*ys+cropX:]
		crow := (sy / 2) * cs
		pix := dst.Pix[y*dst.Stride:]
		for x := 0; x < w; x++ {
			sx := x + cropX
			yy := int32(yrow[x])
			cb := int32(Cb[crow+sx/2]) - 128
			cr := int32(Cr[crow+sx/2]) - 128
			yy = (yy - c.off) * c.y
			i := x * 4
			pix[i] = clamp8((yy + c.rv*cr) >> 16)
			pix[i+1] = clamp8((yy - c.gu*cb - c.gv*cr) >> 16)
			pix[i+2] = clamp8((yy + c.bu*cb) >> 16)
			pix[i+3] = 0xff
		}
	}
}
