package huddleui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/media"
)

// madeUpStills has a video be as red as it is late: all of it at the end.
func madeUpStills(t *testing.T, long time.Duration) (fail func(bool)) {
	t.Helper()
	was := media.Stills
	t.Cleanup(func() { media.Stills = was })
	var mu sync.Mutex
	broken := false
	media.Stills = func(_ []byte, _ string, at []time.Duration, most int, _ bool) ([]*image.RGBA, error) {
		mu.Lock()
		defer mu.Unlock()
		if broken {
			return nil, errors.New("no")
		}
		sz := image.Pt(1280, 720)
		if most > 0 {
			sz = image.Pt(most, most*9/16)
		}
		out := make([]*image.RGBA, len(at))
		for i, t := range at {
			out[i] = image.NewRGBA(image.Rectangle{Max: sz})
			draw.Draw(out[i], out[i].Rect, image.NewUniform(color.RGBA{R: redAt(t, long), B: 90, A: 0xff}), image.Point{}, draw.Src)
		}
		return out, nil
	}
	return func(on bool) { mu.Lock(); broken = on; mu.Unlock() }
}

func redAt(at, long time.Duration) uint8 { return uint8(255 * at.Seconds() / long.Seconds()) }

func (h *hand) point(kind pointer.Kind, at image.Point) {
	h.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(at.X), float32(at.Y))})
	h.frame()
	h.frame()
}

func (h *hand) key(name key.Name, mods key.Modifiers) {
	h.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press}, key.Event{Name: name, Modifiers: mods, State: key.Release})
	h.frame()
	h.frame()
}

// The picture a clip is shown with is the one of the moment that is chosen.
func TestClipThumbnail(t *testing.T) {
	var got *vclip.VideoFile
	h, w := studio(t, 900, 760, ClipOptions{Thumbs: true, Attach: func(f vclip.VideoFile) { got = &f }, Save: func(vclip.VideoFile) {}})
	const long = 10 * time.Second
	fail := madeUpStills(t, long)
	first := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	clip := vclip.VideoFile{Name: "Video.mp4", Mime: vclip.VideoMime, Subtype: vclip.VideoSubtype, Data: []byte("a clip with a thumbnail"), Duration: long, W: 1280, H: 720, First: first, Made: time.Now()}
	vclip.KeepPoster(clip.Data, first)
	w.rec.Put(clip)
	waitFor(t, "the clip", func() bool { h.frame(); return w.took != nil })
	h.says("the review", "Select Thumbnail", "Download", "Done")
	render(t, "clip-review-thumb", h.w, h.h, h.e.w.layout)

	open := func() *thumbPicker {
		t.Helper()
		p := w.pickThumb()
		waitFor(t, "its pictures", func() bool { h.frame(); return p.got == p.at && len(p.strip) > 0 })
		return p
	}
	p := open()
	h.says("the dialog", "Select thumbnail", "Cancel", "Select")
	if want := (p.width + p.frame(2*stripH) - 1) / p.frame(2*stripH); len(p.strip) != want {
		t.Errorf("%d pictures in %d px", len(p.strip), p.width)
	}

	// dragged to the middle: the time it is at shows, and then its picture
	r := p.m.Rect()
	strip := func(share float64) image.Point {
		x := r.Min.X + (r.Dx()-p.width)/2 + int(share*float64(p.width))
		return image.Pt(x, r.Min.Y+2*70+p.width*720/1280+2*(stripAbove+stripH/2))
	}
	h.point(pointer.Press, strip(.2))
	h.point(pointer.Move, strip(.5))
	if d := p.at - 5*time.Second; d < -50*time.Millisecond || d > 50*time.Millisecond || !p.drag.Dragging() {
		t.Fatalf("at the middle it is at %v", p.at)
	}
	h.says("dragging", "0:0")
	waitFor(t, "the middle's picture", func() bool { h.frame(); return p.got == p.at })
	render(t, "clip-thumb-drag", h.w, h.h, h.e.w.layout)
	h.point(pointer.Release, strip(.5))
	render(t, "clip-thumb", h.w, h.h, h.e.w.layout)

	// with the keys
	p.move(5 * time.Second)
	for _, k := range []struct {
		name key.Name
		mods key.Modifiers
		at   time.Duration
	}{{key.NameRightArrow, 0, 6 * time.Second}, {key.NameUpArrow, key.ModShift, 6100 * time.Millisecond}, {key.NamePageDown, 0, 5100 * time.Millisecond},
		{key.NameEnd, 0, long}, {key.NameRightArrow, 0, long}, {key.NameHome, 0, 0}, {key.NameLeftArrow, 0, 0}, {key.NamePageUp, 0, time.Second}} {
		if h.key(k.name, k.mods); p.at != k.at {
			t.Errorf("after %s: %v, not %v", k.name, p.at, k.at)
		}
	}

	// given up: nothing changes
	if !p.m.Press("Cancel") || w.took.First != first {
		t.Error("Cancel chose one")
	}

	// it can't be had: said, and the dialog stays
	p = open()
	p.move(8 * time.Second)
	fail(true)
	p.m.Press("Select")
	waitFor(t, "the failure", func() bool { h.frame(); return p.failed })
	h.says("failed", "Sorry! Something went wrong. Please try again.")
	render(t, "clip-thumb-failed", h.w, h.h, h.e.w.layout)
	fail(false)
	p.m.Press("Select")
	waitFor(t, "the dialog to close", func() bool { h.frame(); return p.m.Dismissed() })
	if c := w.took.First.RGBAAt(10, 10); c.R != redAt(8*time.Second, long) {
		t.Errorf("it is shown with %v", c)
	}
	img, err := jpeg.Decode(bytes.NewReader(vclip.Poster(clip.Data)))
	if err != nil {
		t.Fatal(err)
	}
	if c, _, _, _ := img.At(10, 10).RGBA(); max(int(c>>8)-int(redAt(8*time.Second, long)), int(redAt(8*time.Second, long))-int(c>>8)) > 8 {
		t.Errorf("what goes with it is %d", c>>8)
	}
	render(t, "clip-review-chosen", h.w, h.h, h.e.w.layout)

	// Cancel while the one of Select is taken out: the clip goes as it is shown
	p = open()
	p.move(2 * time.Second)
	shown, goes := w.took.First, vclip.Poster(clip.Data)
	gate, still := make(chan struct{}), media.Stills
	media.Stills = func(data []byte, mime string, at []time.Duration, most int, exact bool) ([]*image.RGBA, error) {
		<-gate
		return still(data, mime, at, most, exact)
	}
	p.m.Press("Select")
	p.m.Press("Cancel")
	close(gate)
	waitFor(t, "the picture", func() bool { h.frame(); return !p.choosing })
	if w.took.First != shown || !bytes.Equal(vclip.Poster(clip.Data), goes) {
		t.Error("the picture of a dialog that was left goes with the clip")
	}
	h.right(w)
	if got == nil || got.First != nil && got.First.RGBAAt(10, 10).R != redAt(8*time.Second, long) {
		t.Errorf("attached: %+v", got)
	}
}

// Only a clip has one to choose: a file from the computer goes as it is.
func TestClipThumbnailOffered(t *testing.T) {
	madeUpStills(t, time.Second)
	c := vclip.VideoFile{Subtype: vclip.VideoSubtype, Duration: time.Second}
	file := vclip.VideoFile{Duration: time.Second}
	for name, x := range map[string]struct {
		w    *clipWindow
		want bool
	}{
		"a clip": {&clipWindow{o: ClipOptions{Thumbs: true}, took: &c}, true}, "where it isn't taken": {&clipWindow{took: &c}, false},
		"a file": {&clipWindow{o: ClipOptions{Thumbs: true}, took: &file}, false}, "nothing": {&clipWindow{o: ClipOptions{Thumbs: true}}, false},
	} {
		if x.w.canPickThumb() != x.want {
			t.Errorf("%s: %v", name, !x.want)
		}
	}
}
