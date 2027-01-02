package huddleui

import (
	"cmp"
	"image"
	"image/color"
	"log"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/huddle/avperm"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/openurl"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/richview"
	"github.com/some-du6e/clack/internal/ui/theme"
	"github.com/some-du6e/clack/internal/ui/videoplayer"
)

// Record video clip (VideoRecorderModal and VideoReviewModal, gantry-v2-async-video-
// recorder 1798548199), a dialog at most 600×640:
//
//   - the picture: 525×296, radius 8 (your picture of 115px with nothing on), or
//     600×338 and black with a screen in it. Over its bottom right, before the
//     recording, 36px buttons 8px apart: camera, microphone (with its level), effects
//     and settings;
//   - under it, 32px down, "Share your screen (optional)" over the screens and windows,
//     three in a row: 136×130 tiles with a 120×80 picture. A click on the one picked
//     unpicks it;
//   - the footer, 72px: "Upload Video" and "Record"; counting down, "Stop"; recording, the
//     bar of five minutes (red from 4:30), the time, "Share Screen" with the camera on,
//     "Pause" (Space) and "Stop".
//
// While a screen is recorded a panel of 574×66 floats over it (clip_panel.go), and the
// window gets out of the way if it is there. Then the clip is played back: "Start Over",
// "Download", "Done". Closing it asks first, once there is something to lose.

const (
	clipWide, clipTall = 600, 640
	clipBar            = 72 // the header's and the footer's height
	clipCamW, clipCamH = 525, 296
	clipScrW, clipScrH = 600, 338
	clipGap            = 32
	clipTileW          = 136
	clipTileH          = 130
)

var nsClips = i18n.NS("stories_av")

var (
	clipBlue   = color.NRGBA{R: 0x12, G: 0x64, B: 0xa3, A: 0xff}
	clipLate   = color.NRGBA{R: 0xe0, G: 0x1e, B: 0x5a, A: 0xff}
	clipOver   = color.NRGBA{R: 0x1d, G: 0x1c, B: 0x1d, A: 0xcc}
	clipShroud = color.NRGBA{A: 0xb3}
	clipBlack  = color.NRGBA{A: 0xff}
)

// ClipOptions is what a recorder is opened with.
type ClipOptions struct {
	// AGC is prefs.audio.enableAGC; PlayCount plays the countdown's sound.
	AGC       bool
	PlayCount func()
	// OpenMic replaces the microphone (tests).
	OpenMic func() huddle.Device
	// Attach takes the clip: "Done".
	Attach func(vclip.VideoFile)
	// Save keeps a copy of it on the computer: "Download". nil: no button.
	Save func(vclip.VideoFile)
	// Thumbs offers another picture to show the clip with (clip_thumb.go).
	Thumbs bool
	// Closed runs when the window goes, however it does.
	Closed func()
}

// clipWindow is an open recorder.
type clipWindow struct {
	c   *Controller
	h   popups.Host
	o   ClipOptions
	m   *popups.Modal
	rec *vclip.VideoRecorder
	up  atomic.Bool // rec and m are there
	lit atomic.Bool // the window is in the light theme: the panel is as well

	mu      sync.Mutex
	sources []*pickTile
	denied  bool // the system keeps screens from us
	panel   *miniPanel
	hid     string // the screen the window is out of the way of, "" with none

	stepping sync.Mutex
	away     bool // it is

	busy bool // a file is being read

	took   *vclip.VideoFile // what is played back
	seen   string           // took's address for the player
	row    *videoplayer.Row
	poster paint.ImageOp
	asking bool
	winH   int

	onPanel clipPanelClicks

	cam, mic, fx, set, upload, record, share, pause, stop, again, thumb, save, done, alert, link widget.Clickable
	tips                                                                                         [8]popups.TipState
	camAt, micAt, fxAt, setAt, shareAt                                                           image.Rectangle
	noAlert                                                                                      bool
	list                                                                                         layout.List
	vids                                                                                         videoOps
	pausedAt                                                                                     time.Time
}

// RecordClip opens the recorder on ph.
func (c *Controller) RecordClip(ph popups.Host, o ClipOptions) {
	if c.clip.Load() != nil {
		return
	}
	w := &clipWindow{c: c, h: ph, o: o}
	w.lit.Store(!ph.Theme().Dark)
	w.list.Axis = layout.Vertical
	bo := huddle.Options{Logf: log.Printf, VideoEffect: c.videoEffect()}
	if c.Tweak != nil {
		c.Tweak(&bo)
	}
	w.rec = vclip.OpenVideo(vclip.VideoOptions{Booth: bo, Camera: cameraSupported(), Mic: true, AGC: o.AGC, OpenMic: o.OpenMic, PlayCount: o.PlayCount, OnChange: w.changed})
	w.m = popups.NewModal(ph, popups.ModalOpts{
		Width: clipWide, HeadH: clipBar, Flush: true, BasePry: true,
		TitleFunc: func() string {
			if w.took == nil && w.rec.State() != vclip.Framing && w.rec.State() != vclip.Broken {
				return ""
			}
			if w.took != nil {
				return ""
			}
			return nsClips.T("Record video clip")
		},
		Body: w.body, Over: w.over,
		FocusStops: w.stops,
		Prepare:    w.prepare,
		CloseGuard: w.mayClose,
		OnClose:    w.closed,
	})
	w.up.Store(true)
	c.clip.Store(w)
	ph.ShowOverlay(w.m)
	go w.listSources()
}

// ClipOpen is whether a recorder is.
func (c *Controller) ClipOpen() bool { return c.clip.Load() != nil }

// ClipRecorder is the open one's (tests), nil with none.
func (c *Controller) ClipRecorder() *vclip.VideoRecorder {
	if w := c.clip.Load(); w != nil {
		return w.rec
	}
	return nil
}

// ClipPanelAt is where its panel is on the screen (tests), empty with none.
func (c *Controller) ClipPanelAt() image.Rectangle {
	w := c.clip.Load()
	if w == nil {
		return image.Rectangle{}
	}
	w.mu.Lock()
	p := w.panel
	w.mu.Unlock()
	if p == nil {
		return image.Rectangle{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.at
}

// CloseClip ends the recorder, and what it recorded, with the session it is in.
func (c *Controller) CloseClip() {
	if w := c.clip.Load(); w != nil {
		w.m.Close()
	}
}

// LeaveClip closes the recorder as the window goes, and is whether the window may: with
// something recorded it asks first.
func (c *Controller) LeaveClip() bool {
	w := c.clip.Load()
	if w == nil {
		return true
	}
	if !w.mayClose() {
		return false
	}
	w.m.Close()
	return true
}

// runPanel opens a panel, until it is closed (the tests have no screen).
var runPanel = (*miniPanel).run

// changed runs on any goroutine.
func (w *clipWindow) changed() {
	if !w.up.Load() { // it says so as it opens, before rec is there
		return
	}
	var open, shut *miniPanel
	w.mu.Lock() // what is read before it could be older than what another call did
	st := w.rec.State()
	scr := w.rec.Booth().Screen()
	live := st == vclip.Counting || st == vclip.Filming || st == vclip.Paused
	switch on := live && scr.State.Sharing() && !w.c.NoWindow; {
	case on && w.panel == nil:
		w.panel = &miniPanel{c: w.c, src: scr.Source, own: w.drawPanel, wide: clipPanelW, tall: clipPanelH, light: w.lit.Load()}
		open = w.panel
		if scr.Source.Kind() == huddle.ShareScreen {
			w.hid = cmp.Or(scr.Source.DisplayID, "?")
		}
	case !on && w.panel != nil:
		shut, w.panel, w.hid = w.panel, nil, ""
	}
	p := w.panel
	w.mu.Unlock()
	if open != nil {
		go runPanel(open)
	} else if p != nil {
		p.invalidate()
	}
	if shut != nil {
		shut.close()
	}
	w.step()
	w.h.Invalidate()
}

// step has the window out of the way, or back. Of the calls that come together, the last
// one leaves it as it has to be.
func (w *clipWindow) step() {
	w.stepping.Lock()
	defer w.stepping.Unlock()
	w.mu.Lock()
	hid := w.hid
	w.mu.Unlock()
	if w.away == (hid != "") {
		return
	}
	w.away = hid != ""
	if v, ok := w.c.h.(interface{ StepAside(display string) }); ok && w.away {
		v.StepAside(strings.TrimPrefix(hid, "?"))
	}
	if v, ok := w.c.h.(interface{ StepBack() }); ok && !w.away {
		v.StepBack()
	}
}

func (w *clipWindow) listSources() {
	screens, err := huddle.ListShareSources(huddle.ShareScreen)
	if err != nil {
		w.mu.Lock()
		w.denied = true
		w.mu.Unlock()
		w.h.Invalidate()
		return
	}
	windows, _ := huddle.ListShareSources(huddle.ShareWindow)
	// the recorder's own window is in front, and it isn't what one records
	if i := slices.IndexFunc(windows, func(s huddle.ShareSource) bool { return s.AppName == AppName }); i >= 0 {
		windows = slices.Delete(windows, i, i+1)
	}
	tiles := tilesOf(append(screens, windows...))
	w.mu.Lock()
	w.sources = tiles
	w.mu.Unlock()
	w.h.Invalidate()
}

// ---- closing ----

func (w *clipWindow) recording() bool {
	st := w.rec.State()
	return st == vclip.Filming || st == vclip.Paused || st == vclip.Wrapping
}

// mayClose asks, once something would be lost.
func (w *clipWindow) mayClose() bool {
	if w.took == nil && !w.recording() && w.rec.State() != vclip.Filmed { // it may not have been drawn yet
		return true
	}
	if w.asking {
		return false
	}
	w.asking = true
	del := &popups.ModalButton{Label: nsClips.T("Delete Clip"), Kind: popups.BtnDanger, Do: func() bool {
		w.m.Close()
		return true
	}}
	w.h.ShowOverlay(popups.NewModal(w.h, popups.ModalOpts{
		Title: nsClips.T("Delete clip?"),
		Body: func(gtx C) D {
			th := w.h.Theme()
			return popups.Para(gtx, th, 15, 22, theme.Regular, popups.ColorsOf(th).Fg, nsClips.T("Just a reminder, this won’t be saved if you leave now."), 0)
		},
		Buttons: []*popups.ModalButton{{Label: nsClips.T("Keep Recording"), Kind: popups.BtnOutline, Do: func() bool { return true }}, del}, AutoFocus: del,
		OnClose: func() { w.asking = false },
	}))
	return false
}

func (w *clipWindow) closed() {
	w.c.clip.CompareAndSwap(w, nil)
	w.forget()
	w.rec.Close()
	w.changed() // the panel goes, and the window is back
	if w.o.Closed != nil {
		w.o.Closed()
	}
}

// ---- what is played back ----

// clipFiles are the clips being played back, by the address their player asks for.
var clipFiles sync.Map

// ClipFile is the clip at u, for the window's player.
func ClipFile(u string) ([]byte, bool) {
	v, ok := clipFiles.Load(u)
	if !ok {
		return nil, false
	}
	return v.([]byte), true
}

const clipScheme = "clack-clip://"

// IsClip is whether u is one's address.
func IsClip(u string) bool { return strings.HasPrefix(u, clipScheme) }

func (w *clipWindow) review(f vclip.VideoFile) {
	w.forget()
	if f.Name == "" {
		kind := nsClips.T("Video")
		if f.Screen {
			kind = nsClips.T("Screenshare")
		}
		f.Name = kind + " - " + f.Made.Format("2006-01-02 15.04.05") + ".mp4"
	}
	w.took, w.seen = &f, clipScheme+f.Made.Format("20060102150405.000000")+"/"+f.Mime
	clipFiles.Store(w.seen, f.Data)
	w.poster = paint.ImageOp{}
	if f.First != nil {
		w.poster = paint.NewImageOp(f.First)
	}
	if v, ok := w.h.(interface {
		Videos() *videoplayer.Controller
	}); ok {
		if ctl := v.Videos(); ctl.Available() {
			w.row = ctl.Row("clip", "", w.seen, clipHost{})
		}
	}
}

func (w *clipWindow) forget() {
	if w.seen != "" {
		clipFiles.Delete(w.seen)
	}
	w.took, w.seen, w.row = nil, "", nil
}

// clipHost is the player's: nothing else opens from there.
type clipHost struct{}

func (clipHost) NoCorner()                                                       {}
func (clipHost) OpenFile(*richtext.File)                                         {}
func (clipHost) FileAction(richview.FileAction, *richtext.File, image.Rectangle) {}

// ---- what the user does ----

func (w *clipWindow) prepare(gtx C) {
	w.winH = gtx.Constraints.Max.Y
	st := w.rec.State()
	if w.took == nil && st == vclip.Filmed {
		if f, ok := w.rec.File(); ok {
			w.review(f)
		}
	}
	if st == vclip.Paused && w.pausedAt.IsZero() {
		w.pausedAt = gtx.Now
	} else if st != vclip.Paused {
		w.pausedAt = time.Time{}
	}
	if e := w.c.videoEffect(); w.rec.Booth().VideoEffect() != e {
		w.rec.Booth().SetVideoEffect(e)
	}
	if w.cam.Clicked(gtx) {
		w.noAlert = false
		w.rec.SetCamera(w.rec.Booth().Camera().State != huddle.CameraOn)
	}
	if w.mic.Clicked(gtx) {
		w.noAlert = false
		on, mst := w.rec.Mic()
		w.rec.SetMic(!on || mst.Problem())
	}
	if w.fx.Clicked(gtx) {
		w.c.pickClipBackground(w.h, w.rec.Booth())
	}
	if w.set.Clicked(gtx) {
		w.settings()
	}
	if w.upload.Clicked(gtx) {
		w.pickFile()
	}
	if w.record.Clicked(gtx) {
		w.noAlert = false
		w.rec.Start()
	}
	if w.share.Clicked(gtx) {
		if w.rec.Booth().Screen().State.Sharing() {
			w.rec.Pick(nil)
		} else {
			w.shareMenu()
		}
	}
	toggle := w.pause.Clicked(gtx)
	for {
		e, ok := gtx.Event(key.Filter{Name: key.NameSpace})
		if !ok {
			break
		}
		if e, ok := e.(key.Event); ok && e.State == key.Press && !w.asking {
			toggle = toggle || st == vclip.Filming || st == vclip.Paused
		}
	}
	if toggle {
		w.toggle()
	}
	if w.stop.Clicked(gtx) {
		w.rec.Stop()
	}
	if w.again.Clicked(gtx) {
		w.forget()
		w.rec.Restart()
	}
	if w.alert.Clicked(gtx) {
		w.noAlert = true
	}
	if w.link.Clicked(gtx) {
		_, mst := w.rec.Mic()
		at := avperm.SettingsURL(avperm.Camera)
		switch {
		case w.rec.Booth().Camera().State == huddle.CameraDenied:
		case mst.Problem():
			at = avperm.SettingsURL(avperm.Mic)
		default:
			at = screenRecordingSettings
		}
		go func() {
			if err := openurl.OpenSettings(at); err != nil {
				log.Printf("clip: settings: %v", err)
			}
		}()
	}
	if w.thumb.Clicked(gtx) && w.canPickThumb() {
		w.pickThumb()
	}
	if w.save.Clicked(gtx) && w.took != nil && w.o.Save != nil {
		w.o.Save(*w.took)
	}
	if w.done.Clicked(gtx) && w.took != nil {
		f := *w.took
		w.m.Close()
		if w.o.Attach != nil {
			w.o.Attach(f)
		}
		return
	}
	w.mu.Lock()
	tiles := w.sources
	w.mu.Unlock()
	for _, t := range tiles {
		if t.click.Clicked(gtx) {
			if p, ok := w.rec.Picked(); ok && p.ID == t.src.ID {
				w.rec.Pick(nil)
			} else {
				w.rec.Pick(&t.src)
			}
		}
	}
}

// toggle pauses, or goes on.
func (w *clipWindow) toggle() {
	if w.rec.State() == vclip.Paused {
		w.rec.Resume()
	} else {
		w.rec.Pause()
	}
}

// stops are what Tab goes through.
func (w *clipWindow) stops() []event.Tag {
	switch st := w.rec.State(); {
	case w.took != nil:
		out := []event.Tag{&w.again}
		if w.canPickThumb() {
			out = append(out, &w.thumb)
		}
		if w.o.Save != nil {
			out = append(out, &w.save)
		}
		return append(out, &w.done)
	case st == vclip.Framing:
		out := []event.Tag{&w.cam, &w.mic, &w.fx, &w.set}
		w.mu.Lock()
		for _, t := range w.sources {
			out = append(out, &t.click)
		}
		w.mu.Unlock()
		out = append(out, &w.upload)
		if w.rec.Ready() {
			out = append(out, &w.record)
		}
		return out
	case st == vclip.Counting:
		return []event.Tag{&w.stop}
	case st == vclip.Filming || st == vclip.Paused:
		out := []event.Tag{&w.pause, &w.stop}
		if w.rec.CameraOn() {
			out = append([]event.Tag{&w.share}, out...)
		}
		return out
	}
	return nil
}

// settings is the gear's menu: which camera, and which microphone.
func (w *clipWindow) settings() {
	var cams, mics []popups.MenuItem
	ds := listCameras()
	used := huddle.CameraInUse(ds)
	for i, d := range ds {
		cams = append(cams, popups.MenuItem{Label: d.Name, Checked: i == used, Radio: true, Do: func() {
			if i != used {
				huddle.SelectCamera(d.ID)
				w.rec.Booth().SwitchCamera()
			}
		}})
	}
	if len(cams) == 0 {
		cams = []popups.MenuItem{{Label: nsHuddles.T("No cameras found"), Disabled: true}}
	}
	mic, out := huddle.SelectedAudioDevices()
	ms, _ := huddle.AudioDevices(true)
	for _, d := range append([]huddle.AudioDevice{{Name: i18n.Own("System default", "Padrão do sistema")}}, ms...) {
		mics = append(mics, popups.MenuItem{Label: d.Name, Checked: d.ID == mic, Radio: true, Do: func() {
			huddle.SelectAudioDevices(d.ID, out)
			if on, _ := w.rec.Mic(); on {
				w.rec.SetMic(true)
			}
		}})
	}
	w.h.ShowOverlay(popups.NewMenuOpts(w.h, []popups.MenuItem{{Label: nsClips.T("Camera"), Icon: "video", Sub: cams}, {Label: nsClips.T("Microphone"), Icon: "mic", Sub: mics}},
		popups.MenuOpts{Anchor: w.onScreen(w.setAt), Side: popups.Above, Width: 225}))
}

// shareMenu lists what a recording of the camera can go on with.
func (w *clipWindow) shareMenu() {
	w.mu.Lock()
	tiles := w.sources
	w.mu.Unlock()
	var items []popups.MenuItem
	for _, t := range tiles {
		icon := "laptop"
		if t.src.Kind() == huddle.ShareWindow {
			icon = "window"
		}
		items = append(items, popups.MenuItem{Label: sourceName(t.src), Icon: icon, Do: func() { w.rec.Pick(&t.src) }})
	}
	if len(items) > 0 {
		w.h.ShowOverlay(popups.NewMenuOpts(w.h, items, popups.MenuOpts{Anchor: w.onScreen(w.shareAt), Side: popups.Above}))
	}
}

// onScreen is a place in the dialog, in the window's coordinates.
func (w *clipWindow) onScreen(r image.Rectangle) image.Rectangle { return r.Add(w.m.Rect().Min) }

func (w *clipWindow) pickFile() {
	if popups.PickFiles == nil || w.busy {
		return
	}
	w.busy = true
	go func() {
		fs, err := popups.PickFiles("video/*", false)
		w.c.post(func() {
			w.busy = false
			if err != nil {
				log.Printf("clip: %v", err)
			}
			if err == nil && len(fs) > 0 && w.rec.State() == vclip.Framing && !w.m.Dismissed() {
				w.rec.Put(vclip.FileOf(fs[0].Name, fs[0].Data)) // the next frame shows it
			}
			w.h.Invalidate()
		})
	}()
}

// ---- how it looks ----

func (w *clipWindow) live() bool {
	st := w.rec.State()
	return st == vclip.Counting || st == vclip.Filming || st == vclip.Paused || st == vclip.Wrapping
}

// over is what the header has besides its title.
func (w *clipWindow) over(gtx C) {
	if w.took == nil && w.rec.State() != vclip.Paused {
		return
	}
	th := w.h.Theme()
	width := gtx.Constraints.Max.X
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(width, gtx.Dp(36))}
	d := quietButton(g, th, &w.again, "repeat", nsClips.T("Start Over"))
	call := m.Stop()
	at(gtx, image.Pt(width-gtx.Dp(20+36+8)-d.Size.X, gtx.Dp(20)), d.Size, func(gtx C) D { call.Add(gtx.Ops); return d })
}

func (w *clipWindow) body(gtx C) D {
	th := w.h.Theme()
	w.lit.Store(!th.Dark)
	cl := popups.ColorsOf(th)
	dp := gtx.Dp
	width := gtx.Constraints.Max.X
	foot := dp(clipBar)
	most := max(dp(120), min(dp(clipTall), w.winH-2*dp(28))-dp(clipBar)-foot)
	rule := func(y int) { theme.Fill(gtx, image.Rect(0, y, width, y+max(1, dp(1))), cl.Ring) }
	st := w.rec.State()

	var content layout.Widget
	gap := 0
	switch {
	case w.took != nil:
		content = func(gtx C) D { return w.playback(gtx, th, width) }
	case st == vclip.Broken:
		content = func(gtx C) D {
			return w.notice(gtx, th, cl, width, nsClips.T("Can’t record this clip"), nsClips.T("Something went wrong. Close this window and try recording again."), "", false)
		}
	default:
		content = func(gtx C) D {
			y := 0
			if !w.live() {
				y += w.alerts(gtx, th, cl, width)
				y += dp(clipGap)
			}
			at(gtx, image.Pt(0, y), image.Pt(width, 1<<16), func(gtx C) D {
				d := w.picture(gtx, th, cl, width, y)
				y += d.Size.Y
				return d
			})
			if !w.live() {
				y += w.picker(gtx, th, cl, width, y)
			}
			return D{Size: image.Pt(width, y)}
		}
	}
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(width, 1<<20)}
	d := content(g)
	m.Stop()
	h := min(most, d.Size.Y)
	at(gtx, image.Pt(0, gap), image.Pt(width, h), func(gtx C) D {
		gtx.Constraints = layout.Exact(image.Pt(width, h))
		defer clip.Rect{Max: image.Pt(width, h)}.Push(gtx.Ops).Pop()
		return w.list.Layout(gtx, 1, func(gtx C, _ int) D {
			gtx.Constraints.Min = image.Point{}
			return content(gtx)
		})
	})
	if !w.live() {
		rule(0)
		rule(h)
	}
	at(gtx, image.Pt(0, h), image.Pt(width, foot), func(gtx C) D { w.footer(gtx, th, cl, image.Pt(width, foot), h); return D{} })
	return D{Size: image.Pt(width, h+foot)}
}

// place is where a picture goes, in the dialog's width.
func (w *clipWindow) place(gtx C, width int, screen bool) (r image.Rectangle, rad int) {
	dw, dh, rad := clipCamW, clipCamH, gtx.Dp(8)
	if screen {
		dw, dh, rad = clipScrW, clipScrH, 0
	}
	sw := min(width, gtx.Dp(1)*dw)
	if gtx.Metric.PxPerDp > 0 {
		sw = min(width, int(float32(dw)*gtx.Metric.PxPerDp+.5))
	}
	sh := sw * dh / dw
	x := (width - sw) / 2
	return image.Rect(x, 0, x+sw, sh), rad
}

// picture is what is being recorded, at top in the body.
func (w *clipWindow) picture(gtx C, th *theme.Theme, cl *popups.Colors, width, top int) D {
	dp := gtx.Dp
	st := w.rec.State()
	booth := w.rec.Booth()
	scr, cam := booth.Screen().State.Sharing(), booth.Camera().State
	r, rad := w.place(gtx, width, scr)
	sz := r.Size()
	at(gtx, r.Min, sz, func(gtx C) D {
		box := image.Rectangle{Max: sz}
		bg := cl.BgAlt
		if scr || cam == huddle.CameraOn {
			bg = clipBlack
		}
		theme.RRect(gtx, box, rad, bg)
		f := booth.Frame()
		switch {
		case f.Img != nil:
			img := w.vids.frame("clip", f.Img, f.Seq)
			if scr {
				fit(gtx, img, sz, 0)
			} else {
				cover(gtx, img, sz, rad)
			}
			if st != vclip.Paused {
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 30)})
			}
		case scr || cam == huddle.CameraStarting || cam == huddle.CameraOn:
			s := dp(32)
			at(gtx, image.Pt((sz.X-s)/2, (sz.Y-s)/2), image.Pt(s, s), func(gtx C) D { spinner(gtx, s, cl.Link); return D{} })
			gtx.Execute(op.InvalidateCmd{})
		default:
			a := dp(115)
			at(gtx, image.Pt((sz.X-a)/2, (sz.Y-a)/2), image.Pt(a, a), func(gtx C) D {
				avatar(gtx, th, w.h.Images(), w.c.avatarURL(w.c.selfID(), a), image.Pt(a, a), dp(16))
				return D{}
			})
		}
		switch st {
		case vclip.Framing:
			w.overPicture(gtx, th, sz, image.Pt(r.Min.X, top+dp(clipBar)), f.Img != nil)
		case vclip.Counting:
			theme.RRect(gtx, box, rad, clipShroud)
			centerLabel(gtx, th, sz, 22, theme.Black, hudWhite, nsClips.T("Recording begins in {seconds}…", "seconds", max(1, w.rec.Left())))
		case vclip.Paused, vclip.Wrapping:
			theme.RRect(gtx, box, rad, clipShroud)
			if st == vclip.Wrapping {
				s := dp(32)
				at(gtx, image.Pt((sz.X-s)/2, (sz.Y-s)/2), image.Pt(s, s), func(gtx C) D { spinner(gtx, s, hudWhite); return D{} })
				gtx.Execute(op.InvalidateCmd{})
				break
			}
			w.paused(gtx, th, sz)
		}
		return D{Size: sz}
	})
	return D{Size: image.Pt(width, sz.Y)}
}

// paused is the sign that comes and goes, and then how to go on.
func (w *clipWindow) paused(gtx C, th *theme.Theme, sz image.Point) {
	dp := gtx.Dp
	since := gtx.Now.Sub(w.pausedAt).Seconds()
	if since < 1 {
		gtx.Execute(op.InvalidateCmd{})
		a := uint8(255 * math.Sin(math.Pi*max(since, 0)))
		d := dp(64)
		at(gtx, image.Pt((sz.X-d)/2, (sz.Y-d)/2), image.Pt(d, d), func(gtx C) D {
			theme.RRect(gtx, image.Rect(0, 0, d, d), d/2, color.NRGBA{R: 0x1d, G: 0x1c, B: 0x1d, A: uint8(int(a) * 7 / 10)})
			iconAt(gtx, image.Pt(d, d), "pause", 42, color.NRGBA{R: 255, G: 255, B: 255, A: a})
			return D{}
		})
		return
	}
	boxW := dp(120)
	at(gtx, image.Pt((sz.X-boxW)/2, 0), image.Pt(boxW, sz.Y), func(gtx C) D {
		lines := wrapSpans(gtx, th, 13, []span{{Text: nsClips.T("Press spacebar to resume recording"), Bold: true}}, boxW)
		lh := dp(18)
		y := (sz.Y - len(lines)*lh) / 2
		for _, ln := range lines {
			lw := 0
			for _, s := range ln {
				lw += spanWidth(gtx, th, 13, s)
			}
			drawSpanLine(gtx, th, 13, defaultEntInk(hudWhite, color.NRGBA{}), ln, (boxW-lw)/2, y, lh)
			y += lh
		}
		return D{}
	})
}

// overPicture are the buttons over it. org is the picture's place in the dialog.
func (w *clipWindow) overPicture(gtx C, th *theme.Theme, sz, org image.Point, dark bool) {
	dp := gtx.Dp
	cl := popups.ColorsOf(th)
	micOn, mst := w.rec.Mic()
	camOn := w.rec.Booth().Camera().State == huddle.CameraOn
	type btn struct {
		c         *widget.Clickable
		icon, tip string
		at        *image.Rectangle
	}
	camBtn := btn{&w.cam, "video-off", nsClips.T("Turn camera on"), &w.camAt}
	if camOn {
		camBtn.icon, camBtn.tip = "video", nsClips.T("Turn camera off")
	}
	micBtn := btn{&w.mic, "mic-off", nsClips.T("Turn microphone on"), &w.micAt}
	if micOn && !mst.Problem() {
		micBtn.icon, micBtn.tip = "mic", nsClips.T("Turn microphone off")
	}
	bs := []btn{camBtn, micBtn, {&w.fx, "sparkles", "✨ " + nsClips.T("Effects"), &w.fxAt}, {&w.set, "settings", nsClips.T("Settings"), &w.setAt}}
	s, gap := dp(36), dp(8)
	x, y := sz.X-len(bs)*(s+gap), sz.Y-s-gap
	scroll := w.list.Position.Offset
	for i, b := range bs {
		*b.at = image.Rect(x, y, x+s, y+s).Add(org).Sub(image.Pt(0, scroll))
		at(gtx, image.Pt(x, y), image.Pt(s, s), func(gtx C) D {
			box := image.Rectangle{Max: image.Pt(s, s)}
			ink, line := cl.Fg2, cl.Ring
			d := button(gtx, b.c, box.Max, func(gtx C, hov bool) {
				if dark {
					ink, line = hudWhite, color.NRGBA{R: 255, G: 255, B: 255, A: 0x4d}
					theme.RRect(gtx, box, dp(8), clipOver)
				}
				if hov {
					h := cl.BgHover
					if dark {
						h = color.NRGBA{R: 255, G: 255, B: 255, A: 0x26}
					}
					theme.RRect(gtx, box, dp(8), h)
				}
				theme.Border(gtx, box, dp(8), max(1, dp(1)), line)
			}, func(gtx C) D {
				iconAt(gtx, box.Max, b.icon, 20, ink)
				if b.icon == "mic" { // how loud it is, in the microphone
					bw, bh := max(2, dp(4)), int(float32(dp(9))*w.rec.Level()+.5)
					if bh > 0 {
						bot := s/2 + dp(1)
						c := cl.Fg2
						if dark {
							c = hudWhite
						}
						theme.RRect(gtx, image.Rect((s-bw)/2, bot-bh, (s-bw)/2+bw, bot), bw/2, c)
					}
					gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 15)})
				}
				return D{Size: box.Max}
			})
			popups.Tooltip(gtx, th, &w.tips[i], b.c.Hovered(), box.Max, popups.Above, b.tip, "")
			return d
		})
		x += s + gap
	}
}

// alerts says which of the camera, the microphone and the screen couldn't be had.
func (w *clipWindow) alerts(gtx C, th *theme.Theme, cl *popups.Colors, width int) int {
	if w.noAlert {
		return 0
	}
	booth := w.rec.Booth()
	camBad := w.rec.CameraOn() && slices.Contains([]huddle.CameraState{huddle.CameraDenied, huddle.CameraFailed}, booth.Camera().State)
	micOn, mst := w.rec.Mic()
	micBad := micOn && mst.Problem()
	scrBad := booth.Screen().State > huddle.ShareOn
	title, text := "", ""
	switch {
	case camBad && micBad:
		title, text = nsClips.T("Can’t access camera and microphone"), i18n.F("Check your <a>system settings</a> to make sure {app} has permission to access your camera and microphone, and try again.", "app", AppName)
	case camBad:
		title, text = nsClips.T("Can’t access camera"), i18n.F("Check your <a>system settings</a> to make sure {app} has permission to access your camera, and try again.", "app", AppName)
	case micBad:
		title, text = nsClips.T("Can’t access microphone"), i18n.F("Check your <a>system settings</a> to make sure {app} has permission to access your microphone, and try again.", "app", AppName)
	case scrBad:
		title, text = nsClips.T("Can’t share your screen"), i18n.F("Check your <a>system settings</a> to make sure {app} has permission to record your screen, and try again.", "app", AppName)
	default:
		return 0
	}
	before, rest, _ := strings.Cut(text, "<a>")
	link, after, _ := strings.Cut(rest, "</a>")
	return w.notice(gtx, th, cl, width, title, before+"\x00"+link+"\x00"+after, link, true).Size.Y
}

var clipWarn = color.NRGBA{R: 0xe8, G: 0x91, B: 0x2d, A: 0xff}

// notice is a warning across the dialog: title over text, in which what is between NULs
// is a link.
func (w *clipWindow) notice(gtx C, th *theme.Theme, cl *popups.Colors, width int, title, text, link string, closes bool) D {
	dp := gtx.Dp
	mx, my, pad := dp(36), dp(16), dp(12)
	in := width - 2*mx - 2*pad - dp(28+28)
	parts := strings.Split(text, "\x00")
	var spans []span
	for i, p := range parts {
		if p != "" {
			spans = append(spans, span{Text: p, Bold: i == 1}) // a link, which a notice has in bold
		}
	}
	lines := wrapSpans(gtx, th, 15, spans, in)
	lh := dp(22)
	h := 2*pad + lh + len(lines)*lh
	box := image.Rect(mx, my, width-mx, my+h)
	theme.RRect(gtx, box, dp(8), cl.Bg)
	tint := clipWarn
	tint.A = 0x1a
	theme.RRect(gtx, box, dp(8), tint)
	theme.Border(gtx, box, dp(8), max(1, dp(1)), clipWarn)
	at(gtx, image.Pt(box.Min.X+pad, box.Min.Y+pad+dp(1)), image.Pt(dp(20), dp(20)), func(gtx C) D { return icons.GetSlack("warning")(gtx, 20, clipWarn) })
	x, y := box.Min.X+pad+dp(28), box.Min.Y+pad
	at(gtx, image.Pt(x, y), image.Pt(in, lh), func(gtx C) D { return th.Label(gtx, 15, theme.Black, cl.Fg, title) })
	y += lh
	ink, linked := defaultEntInk(cl.Fg, cl.Bg), defaultEntInk(cl.Link, cl.Bg)
	for _, ln := range lines {
		lx := x
		for i, s := range ln {
			if !s.Bold {
				lx += drawSpanLine(gtx, th, 15, ink, ln[i:i+1], lx, y, lh)
				continue
			}
			sw := drawSpanLine(gtx, th, 15, linked, ln[i:i+1], lx, y, lh)
			at(gtx, image.Pt(lx, y), image.Pt(sw, lh), func(gtx C) D { return button(gtx, &w.link, image.Pt(sw, lh), nil, func(C) D { return D{} }) })
			lx += sw
		}
		y += lh
	}
	if closes {
		s := dp(28)
		at(gtx, image.Pt(box.Max.X-s-dp(8), box.Min.Y+dp(8)), image.Pt(s, s), func(gtx C) D {
			return button(gtx, &w.alert, image.Pt(s, s), func(gtx C, hov bool) {
				if hov {
					theme.RRect(gtx, image.Rect(0, 0, s, s), dp(4), cl.BgHover)
				}
			}, func(gtx C) D { iconAt(gtx, image.Pt(s, s), "close", 20, clipWarn); return D{} })
		})
	}
	return D{Size: image.Pt(width, box.Max.Y)}
}

// picker is "Share your screen (optional)", y down the body.
func (w *clipWindow) picker(gtx C, th *theme.Theme, cl *popups.Colors, width, y int) int {
	dp := gtx.Dp
	w.mu.Lock()
	tiles, denied := w.sources, w.denied
	w.mu.Unlock()
	if len(tiles) == 0 && !denied {
		return dp(clipGap)
	}
	h := dp(clipGap + 8)
	label := nsClips.T("Share your screen (optional)")
	ls := labelSize(gtx, th, 13, theme.Bold, label)
	at(gtx, image.Pt((width-ls.X)/2, y+h), ls, func(gtx C) D { return th.Label(gtx, 13, theme.Bold, cl.Fg2, label) })
	h += ls.Y + dp(4)
	if denied {
		text := i18n.L("Allow screen recording access in <a>system preferences</a>")
		before, rest, _ := strings.Cut(text, "<a>")
		link, after, _ := strings.Cut(rest, "</a>")
		at(gtx, image.Pt(0, y+h), image.Pt(width, 1<<16), func(gtx C) D {
			d := w.notice(gtx, th, cl, width, i18n.Own("Screens aren’t available", "As telas não estão disponíveis"), before+"\x00"+link+"\x00"+after, link, false)
			h += d.Size.Y
			return d
		})
		return h + dp(16)
	}
	picked, _ := w.rec.Picked()
	tw, tall := dp(clipTileW), dp(clipTileH)
	left := (width - 3*tw) / 2
	for i, t := range tiles {
		pos := image.Pt(left+i%3*tw, y+h+i/3*(tall+dp(8)))
		w.tile(gtx, th, cl, t, pos, image.Pt(tw, tall), picked.ID == t.src.ID)
	}
	return h + (len(tiles)+2)/3*(tall+dp(8)) + dp(8)
}

func (w *clipWindow) tile(gtx C, th *theme.Theme, cl *popups.Colors, t *pickTile, pos, sz image.Point, on bool) {
	dp := gtx.Dp
	if !t.have && t.src.Thumb != nil {
		t.img, t.have = paint.NewImageOp(t.src.Thumb), true
	}
	at(gtx, pos, sz, func(gtx C) D {
		box := image.Rectangle{Max: sz}
		ink, wt := cl.Fg, theme.Regular
		return button(gtx, &t.click, sz, func(gtx C, hov bool) {
			switch {
			case on:
				theme.RRect(gtx, box, dp(4), clipBlue)
				ink = hudWhite
			case hov:
				theme.RRect(gtx, box, dp(4), cl.BgHover)
				theme.Border(gtx, box, dp(4), max(1, dp(1)), cl.Ring)
			}
			if hov {
				wt = theme.Bold
			}
		}, func(gtx C) D {
			pad := dp(8)
			thumb := image.Pt(sz.X-2*pad, dp(80))
			if t.have {
				at(gtx, image.Pt(pad, pad), thumb, func(gtx C) D { fit(gtx, t.img, thumb, 0); return D{} })
			}
			name := ellipsize(gtx, th, 13, wt, sourceName(t.src), thumb.X)
			ls := labelSize(gtx, th, 13, wt, name)
			at(gtx, image.Pt((sz.X-ls.X)/2, pad+thumb.Y+pad), ls, func(gtx C) D { return th.Label(gtx, 13, wt, ink, name) })
			aloud.Hint(gtx.Ops, sz, sourceName(t.src)) // also with only its picture in view, or the name cut
			aloud.Current(gtx.Ops, sz, on)
			return D{Size: sz}
		})
	})
}

// playback is the clip, to be looked at.
func (w *clipWindow) playback(gtx C, th *theme.Theme, width int) D {
	dp := gtx.Dp
	f := w.took
	r, rad := w.place(gtx, width, f.Screen || f.First == nil)
	sz := r.Size()
	pad := dp(16)
	at(gtx, image.Pt(r.Min.X, pad), sz, func(gtx C) D {
		box := image.Rectangle{Max: sz}
		theme.RRect(gtx, box, rad, clipBlack)
		if w.poster != (paint.ImageOp{}) {
			fit(gtx, w.poster, sz, rad)
		}
		if w.row == nil {
			return D{Size: sz}
		}
		file := &richtext.File{ID: w.seen, Name: f.Name, Title: f.Name, Mime: f.Mime, URL: w.seen, MediaURL: w.seen, IsVideo: true, Size: int64(len(f.Data)), DurationMS: int(f.Duration.Milliseconds()), Subtype: f.Subtype}
		inner := box
		if f.W > 0 && f.H > 0 {
			s := min(float32(sz.X)/float32(f.W), float32(sz.Y)/float32(f.H))
			iw, ih := int(float32(f.W)*s+.5), int(float32(f.H)*s+.5)
			inner = image.Rect((sz.X-iw)/2, (sz.Y-ih)/2, (sz.X-iw)/2+iw, (sz.Y-ih)/2+ih)
		}
		gtx.Constraints = layout.Exact(sz)
		return w.row.LayoutMedia(gtx, richview.MediaSlot{File: file, Files: 1, Poster: inner, Radii: [4]int{rad, rad, rad, rad}, Radius: rad})
	})
	return D{Size: image.Pt(width, sz.Y+2*pad)}
}

// footer is at y in the body.
func (w *clipWindow) footer(gtx C, th *theme.Theme, cl *popups.Colors, sz image.Point, y int) {
	dp := gtx.Dp
	pad, bh := dp(24), dp(36)
	top := (sz.Y - bh) / 2
	right := sz.X - pad
	put := func(c *widget.Clickable, kind popups.BtnKind, label string) image.Rectangle {
		bw := rightButton(gtx, th, c, kind, label, right, top)
		r := image.Rect(right-bw, top, right, top+bh)
		right -= bw
		return r
	}
	quiet := func(c *widget.Clickable, icon, label string, x int) int {
		m := op.Record(gtx.Ops)
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(sz.X, bh)}
		d := quietButton(g, th, c, icon, label)
		call := m.Stop()
		if x < 0 {
			x = right - d.Size.X
			right = x
		}
		at(gtx, image.Pt(x, top), d.Size, func(gtx C) D { call.Add(gtx.Ops); return d })
		return d.Size.X
	}
	st := w.rec.State()
	switch {
	case w.took != nil:
		put(&w.done, popups.BtnPrimary, nsClips.T("Done"))
		if w.o.Save != nil {
			right -= dp(8)
			quiet(&w.save, "cloud-download", nsClips.T("Download"), -1)
		}
		if w.canPickThumb() {
			right -= dp(8)
			quiet(&w.thumb, "image", nsClips.T("Select Thumbnail"), -1)
		}
	case st == vclip.Framing:
		ready := w.rec.Ready()
		kind := popups.BtnDanger
		if !ready {
			kind = popups.BtnDisabled
		}
		r := put(&w.record, kind, nsClips.T("Record"))
		if !ready {
			at(gtx, r.Min, r.Size(), func(gtx C) D {
				popups.Tooltip(gtx, th, &w.tips[4], w.record.Hovered(), r.Size(), popups.Above, nsClips.T("Turn on your camera, or select a screen to share (or both!)"), "")
				return D{}
			})
		}
		quiet(&w.upload, "cloud-upload", nsClips.T("Upload Video"), pad-dp(12))
	case st == vclip.Counting:
		put(&w.stop, popups.BtnDanger, nsClips.T("Stop"))
	case st == vclip.Filming || st == vclip.Paused || st == vclip.Wrapping:
		if st != vclip.Wrapping {
			put(&w.stop, popups.BtnDanger, nsClips.T("Stop"))
			right -= dp(12)
			icon, label := "pause", nsClips.T("Pause")
			if st == vclip.Paused {
				icon, label = "play", nsClips.T("Resume")
			}
			was := right
			bw := quiet(&w.pause, icon, label, -1)
			at(gtx, image.Pt(was-bw, top), image.Pt(bw, bh), func(gtx C) D {
				popups.Tooltip(gtx, th, &w.tips[5], w.pause.Hovered(), image.Pt(bw, bh), popups.Above, i18n.Plain(nsClips.RT("Press <key>Space</key>")), "")
				return D{}
			})
			right -= dp(12)
			if w.rec.CameraOn() {
				theme.Fill(gtx, image.Rect(right, top, right+max(1, dp(1)), top+bh), cl.Ring)
				right -= dp(12)
				label := nsClips.T("Share Screen")
				if w.rec.Booth().Screen().State.Sharing() {
					label = nsClips.T("Stop Sharing")
				}
				r := put(&w.share, popups.BtnOutline, label)
				w.shareAt = r.Add(image.Pt(0, dp(clipBar)+y))
				right -= dp(12)
			}
		}
		el := w.rec.Elapsed()
		clock := clipClock(el) + " / " + clipClock(vclip.VideoTimeLimit)
		widest := labelSize(gtx, th, 15, theme.Regular, "0:00 / 0:00").X
		ls := labelSize(gtx, th, 15, theme.Regular, clock)
		right -= max(widest, ls.X)
		at(gtx, image.Pt(right, (sz.Y-ls.Y)/2), ls, func(gtx C) D { return th.Label(gtx, 15, theme.Regular, cl.Fg, clock) })
		right -= dp(12)
		if right > pad+dp(20) {
			col := clipBlue
			if el >= vclip.VideoTimeLimit-vclip.VideoTimeWarning {
				col = clipLate
			}
			bar := image.Rect(pad, sz.Y/2-dp(2), right, sz.Y/2-dp(2)+dp(4))
			theme.RRect(gtx, bar, dp(2), cl.Ring)
			bar.Max.X = bar.Min.X + max(dp(4), int(float64(bar.Dx())*min(1, el.Seconds()/vclip.VideoTimeLimit.Seconds())))
			theme.RRect(gtx, bar, dp(2), col)
		}
	}
}

func clipClock(d time.Duration) string {
	s := int(d.Seconds())
	return string(rune('0'+s/60)) + ":" + string(rune('0'+s%60/10)) + string(rune('0'+s%10))
}

// quietButton is .p-video_recorder__borderless_button: an icon and words, without a box.
func quietButton(gtx C, th *theme.Theme, c *widget.Clickable, icon, label string) D {
	cl := popups.ColorsOf(th)
	ls := labelSize(gtx, th, 15, theme.Bold, label)
	pad, is, gap := gtx.Dp(12), gtx.Dp(20), gtx.Dp(8)
	sz := image.Pt(pad+is+gap+ls.X+pad, gtx.Dp(36))
	ink := cl.Fg2
	return button(gtx, c, sz, func(gtx C, hov bool) {
		if hov {
			ink = cl.Fg
			theme.RRect(gtx, image.Rectangle{Max: sz}, gtx.Dp(8), cl.BgHover)
		}
		if gtx.Focused(c) {
			popups.FocusRing(gtx, th, image.Rectangle{Max: sz}, gtx.Dp(8))
		}
	}, func(gtx C) D {
		at(gtx, image.Pt(pad, (sz.Y-is)/2), image.Pt(is, is), func(gtx C) D { return icons.GetSlack(icon)(gtx, 20, ink) })
		at(gtx, image.Pt(pad+is+gap, (sz.Y-ls.Y)/2), ls, func(gtx C) D { return th.Label(gtx, 15, theme.Bold, ink, label) })
		return D{Size: sz}
	})
}
