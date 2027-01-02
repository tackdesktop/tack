package clip

import (
	"context"
	"errors"
	"image"
	"log"
	"math"
	"mime"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// A video clip, as Slack's recorder makes one (VideoRecorderModal and its
// StreamManager, boot-shared): you, a screen or both, counted down from three, for up to
// five minutes, paused and resumed, and one MP4 at the end.
const (
	VideoSubtype = "slack_video"
	VideoMime    = "video/mp4"
	// VideoTimeLimit is where a recording stops by itself.
	VideoTimeLimit = 300 * time.Second
	// VideoTimeWarning is how long before that its bar turns red.
	VideoTimeWarning = 30 * time.Second
	// videoCount is what the countdown starts from.
	videoCount = 3
)

// VideoState is where a video clip is.
type VideoState int

const (
	Framing  VideoState = iota // choosing what is in it: nothing is recorded
	Counting                   // 3, 2, 1
	Filming
	Paused
	Wrapping // making the file
	Filmed   // File has it
	Broken   // "Can't record this clip"
	Closed
)

func (s VideoState) String() string {
	return [...]string{"framing", "counting", "filming", "paused", "wrapping", "filmed", "broken", "closed"}[s]
}

// VideoFile is a recorded clip.
type VideoFile struct {
	Name          string // "" for a recording, which is named by who attaches it
	Mime, Subtype string
	Data          []byte
	Duration      time.Duration
	W, H          int
	First         *image.RGBA // the picture it is shown with: its first, until another is chosen
	Screen        bool        // it shows a screen (Slack names it so)
	Made          time.Time
}

// VideoOptions configure a recorder.
type VideoOptions struct {
	// Booth says how cameras and screens are opened, and the camera's background.
	Booth huddle.Options
	// Camera and Mic are what is on from the start.
	Camera, Mic bool
	// AGC is prefs.audio.enableAGC.
	AGC bool
	// OpenMic replaces the microphone (tests, CLACK_CLIP_TONE).
	OpenMic func() huddle.Device
	// PlayCount plays the countdown's sound, once a second.
	PlayCount func()
	// OnChange runs, on any goroutine, when something that is drawn changed, but for
	// the pictures: those Frame has.
	OnChange func()
	// Now is the clock (tests).
	Now func() time.Time
	// Second is the countdown's (0: a second), and TimeLimit the recording's.
	Second, TimeLimit time.Duration
}

// VideoRecorder is one window of the recorder: a clip, and the ones made in its place. Its
// methods are safe for concurrent use and none waits for a device.
type VideoRecorder struct {
	o      VideoOptions
	booth  *huddle.Booth
	ctx    context.Context
	cancel context.CancelFunc
	level  atomic.Uint32 // the microphone's, a float32

	mu     sync.Mutex
	state  VideoState
	camera bool // wanted
	micOn  bool // wanted
	micGen uint64
	mic    *huddle.ClipMic
	micSt  huddle.MicStatus
	pick   *huddle.ShareSource
	left   int           // of the countdown
	began  time.Time     // the stretch being recorded
	before time.Duration // the ones before it
	turn   uint64        // a take's number: what an older one still does is for nothing
	take   *videoTake
	file   VideoFile
	err    error
}

// videoTake is what is written while it records.
type videoTake struct {
	mu     sync.Mutex
	over   bool
	movie  movie
	enc    soundEncoder // nil without a microphone
	heard  int          // samples given to it
	first  *image.RGBA
	screen bool
}

// OpenVideo opens the camera and the microphone, and records nothing yet.
func OpenVideo(o VideoOptions) *VideoRecorder {
	if o.Second == 0 {
		o.Second = time.Second
	}
	if o.TimeLimit == 0 {
		o.TimeLimit = VideoTimeLimit
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	r := &VideoRecorder{o: o, micSt: huddle.MicOK}
	r.ctx, r.cancel = context.WithCancel(context.Background())
	bo := o.Booth
	bo.OnChange = r.onBooth
	if bo.Logf == nil {
		bo.Logf = log.Printf
	}
	r.booth = huddle.OpenBooth(bo)
	r.SetCamera(o.Camera)
	r.SetMic(o.Mic)
	return r
}

func (r *VideoRecorder) changed() {
	if r.o.OnChange != nil {
		r.o.OnChange()
	}
}

// Booth has the pictures, the camera's and the screen's status, and the camera's
// background. What is on is the recorder's to say.
func (r *VideoRecorder) Booth() *huddle.Booth { return r.booth }

// State is where it is now.
func (r *VideoRecorder) State() VideoState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

// Left is the countdown's number.
func (r *VideoRecorder) Left() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.left
}

// Elapsed is how much was recorded.
func (r *VideoRecorder) Elapsed() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.elapsed()
}

func (r *VideoRecorder) elapsed() time.Duration {
	if r.state == Filming {
		return min(r.before+r.o.Now().Sub(r.began), r.o.TimeLimit)
	}
	return r.before
}

// File is the clip, once Filmed.
func (r *VideoRecorder) File() (VideoFile, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.file, r.state == Filmed
}

// Err is why it is Broken.
func (r *VideoRecorder) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// ---- what is in it ----

// CameraOn is whether the camera is wanted; the booth says how it went.
func (r *VideoRecorder) CameraOn() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.camera
}

// SetCamera turns the camera on or off.
func (r *VideoRecorder) SetCamera(on bool) {
	r.mu.Lock()
	if r.state == Closed {
		r.mu.Unlock()
		return
	}
	r.camera = on
	r.mu.Unlock()
	r.booth.SetCamera(on)
	r.mu.Lock()
	over := r.state > Paused
	r.mu.Unlock()
	if on && over { // it ended meanwhile
		r.booth.SetCamera(false)
	}
}

// Mic is whether the microphone is wanted, and how that went.
func (r *VideoRecorder) Mic() (on bool, st huddle.MicStatus) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.micOn, r.micSt
}

// Level is how loud the microphone is, 0 to 1.
func (r *VideoRecorder) Level() float32 { return math.Float32frombits(r.level.Load()) }

// SetMic turns the microphone on or off. With on again it opens the one picked now.
func (r *VideoRecorder) SetMic(on bool) {
	r.mu.Lock()
	if r.state == Closed {
		r.mu.Unlock()
		return
	}
	r.micOn = on
	if r.state <= Paused { // later it is for the next one
		r.openMic(on)
	}
	r.mu.Unlock()
	r.changed()
}

// openMic closes the microphone there is and, with on, opens one. r.mu is held.
func (r *VideoRecorder) openMic(on bool) {
	r.micGen++
	gen, old := r.micGen, r.mic
	r.mic, r.micSt = nil, huddle.MicOK
	r.level.Store(0)
	if old != nil {
		go old.Close()
	}
	if !on {
		return
	}
	r.micSt = huddle.MicStarting
	go func() {
		o := huddle.ClipMicOptions{AGC: r.o.AGC, Logf: log.Printf}
		if r.o.OpenMic != nil {
			o.Device = r.o.OpenMic()
		}
		m, st, err := huddle.OpenClipMic(r.ctx, o, func(pcm []int16) { r.hear(gen, pcm) })
		r.mu.Lock()
		if gen != r.micGen {
			r.mu.Unlock()
			if m != nil {
				m.Close()
			}
			return
		}
		r.mic, r.micSt = m, st
		r.mu.Unlock()
		if err != nil {
			log.Printf("clip: microphone: %v", err)
		}
		r.changed()
	}()
}

// hear is the microphone's, 10 ms at a time.
func (r *VideoRecorder) hear(gen uint64, pcm []int16) {
	r.mu.Lock()
	if gen != r.micGen {
		r.mu.Unlock()
		return
	}
	take, at := r.take, r.elapsed()
	on := r.state == Filming
	r.mu.Unlock()
	sum := 0.0
	for _, v := range pcm {
		sum += float64(v) * float64(v)
	}
	// -50 dB is silence and -10 loud; it falls slower than it rises
	db := 10 * math.Log10(sum/float64(max(len(pcm), 1))/(1<<30)+1e-9)
	l := float32(min(max((db+50)/40, 0), 1))
	r.level.Store(math.Float32bits(max(l, r.Level()*.9)))
	if on && take != nil {
		if err := take.hear(pcm, at); err != nil {
			go r.fail(take, err)
		}
	}
}

// Picked is the screen or the window to record.
func (r *VideoRecorder) Picked() (huddle.ShareSource, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pick == nil {
		return huddle.ShareSource{}, false
	}
	return *r.pick, true
}

// Pick is the screen or the window to record; nil is none. Before the recording it is
// only chosen, and captured from the countdown on.
func (r *VideoRecorder) Pick(src *huddle.ShareSource) {
	r.mu.Lock()
	if r.state > Paused {
		r.mu.Unlock()
		return
	}
	if src != nil { // its own
		s := *src
		src = &s
	}
	live := r.state != Framing
	if src == nil || !live {
		r.pick = src
	}
	r.mu.Unlock()
	if src == nil || !live { // the failure of the one before, if it had one, isn't shown any more
		r.booth.StopScreen()
		r.onBooth()
		return
	}
	r.booth.SetScreen(*src)
	r.mu.Lock()
	over := r.state == Framing || r.state > Paused
	if !over {
		r.pick = src
	}
	r.mu.Unlock()
	if over { // it ended meanwhile
		r.booth.StopScreen()
	}
	r.onBooth()
}

// Ready is whether there is something to record.
func (r *VideoRecorder) Ready() bool {
	r.mu.Lock()
	picked := r.pick != nil
	r.mu.Unlock()
	return picked || r.booth.Camera().State == huddle.CameraOn
}

// onBooth is a camera or a screen that came or went. What they are is read after what is
// being done: Start asks for the screen before it says that it counts, so that what is read
// here is never of a try before it.
func (r *VideoRecorder) onBooth() {
	r.mu.Lock()
	state, pick, turn := r.state, r.pick, r.turn
	r.mu.Unlock()
	cam, scr := r.booth.Camera().State, r.booth.Screen().State
	switch state {
	case Counting:
		if pick != nil && scr > huddle.ShareOn {
			r.stop(turn) // and the window says that it can't be recorded
		}
	case Filming, Paused:
		if pick != nil && !scr.Sharing() { // its window was closed
			r.mu.Lock()
			if r.pick == pick {
				r.pick = nil
			}
			r.mu.Unlock()
		}
		if cam != huddle.CameraOn && cam != huddle.CameraStarting && !scr.Sharing() {
			r.stop(turn) // nothing is left to record
		}
	}
	r.changed()
}

// ---- the recording ----

// Start counts down and records.
func (r *VideoRecorder) Start() {
	if !r.Ready() {
		return
	}
	r.mu.Lock()
	if r.state != Framing {
		r.mu.Unlock()
		return
	}
	pick := r.pick
	r.mu.Unlock()
	if pick != nil {
		r.booth.SetScreen(*pick)
	}
	r.mu.Lock()
	if r.state != Framing { // closed meanwhile
		over := r.state > Paused
		r.mu.Unlock()
		if over {
			r.booth.StopScreen()
		}
		return
	}
	r.turn++
	r.state, r.left, r.before = Counting, videoCount, 0
	turn := r.turn
	r.mu.Unlock()
	r.onBooth() // it may have failed already
	go r.count(turn, r.o.Second)
}

// Put has f, a file, in the place of a clip: what was on is let go, as when one is done.
func (r *VideoRecorder) Put(f VideoFile) bool {
	r.mu.Lock()
	if r.state != Framing {
		r.mu.Unlock()
		return false
	}
	r.turn++
	r.state, r.file = Filmed, f
	r.openMic(false)
	r.mu.Unlock()
	r.booth.SetCamera(false)
	r.booth.StopScreen()
	r.changed()
	return true
}

func (r *VideoRecorder) count(turn uint64, second time.Duration) {
	for {
		if r.o.PlayCount != nil {
			r.o.PlayCount()
		}
		select {
		case <-time.After(second):
		case <-r.ctx.Done():
			return
		}
		r.mu.Lock()
		if r.turn != turn || r.state != Counting {
			r.mu.Unlock()
			return
		}
		r.left--
		left := r.left
		r.mu.Unlock()
		if left == 0 {
			break
		}
		r.changed()
	}
	r.film(turn)
}

func (r *VideoRecorder) film(turn uint64) {
	t := &videoTake{screen: r.booth.Screen().State.Sharing()} // or from tick, when it comes later
	on, _ := r.Mic()
	if on {
		enc, err := newSoundEncoder()
		if err != nil {
			r.broke(turn, err)
			return
		}
		t.enc = enc
		t.movie.sound, t.movie.hasSound = enc.kind(), true
	}
	r.mu.Lock()
	if r.turn != turn || r.state != Counting {
		r.mu.Unlock()
		t.end()
		return
	}
	r.state, r.began, r.take = Filming, r.o.Now(), t
	r.mu.Unlock()
	r.booth.Record(huddle.BoothRecording{
		Clock: func() (time.Duration, bool) {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.elapsed(), r.take == t && r.state == Filming
		},
		Size: func(w, h int, hd bool, first *image.RGBA) {
			t.mu.Lock()
			defer t.mu.Unlock()
			t.movie.W, t.movie.H, t.movie.HD, t.first = w, h, hd, first
		},
		Picture: func(au []byte, key bool, at time.Duration) {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !t.over {
				t.movie.picture(au, key, at)
			}
		},
		Failed: func(err error) { go r.fail(t, err) },
	})
	r.changed()
	go r.tick(turn)
}

// tick moves the bar, and ends the recording at its limit.
func (r *VideoRecorder) tick(turn uint64) {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-t.C:
		case <-r.ctx.Done():
			return
		}
		screen := r.booth.Screen().State.Sharing()
		r.mu.Lock()
		if r.turn != turn || r.state != Filming && r.state != Paused {
			r.mu.Unlock()
			return
		}
		filming, over := r.state == Filming, r.elapsed() >= r.o.TimeLimit
		r.take.screen = r.take.screen || screen
		r.mu.Unlock()
		if over {
			r.stop(turn)
			return
		}
		if filming {
			r.changed()
		}
	}
}

// Pause stops the clock; what goes on meanwhile isn't in the clip.
func (r *VideoRecorder) Pause() {
	r.mu.Lock()
	if r.state != Filming {
		r.mu.Unlock()
		return
	}
	r.before = r.elapsed()
	r.state = Paused
	r.mu.Unlock()
	r.changed()
}

// Resume goes on from there.
func (r *VideoRecorder) Resume() {
	r.mu.Lock()
	if r.state != Paused {
		r.mu.Unlock()
		return
	}
	r.state, r.began = Filming, r.o.Now()
	r.mu.Unlock()
	r.changed()
}

// Stop ends the countdown, back to choosing, or the recording: then the file is made,
// and the camera, the microphone and the screen are let go.
func (r *VideoRecorder) Stop() {
	r.mu.Lock()
	turn := r.turn
	r.mu.Unlock()
	r.stop(turn)
}

// stop is Stop of that take, and of none after it.
func (r *VideoRecorder) stop(turn uint64) {
	r.mu.Lock()
	if r.turn != turn {
		r.mu.Unlock()
		return
	}
	switch r.state {
	case Counting:
		r.turn++
		r.state = Framing
		r.mu.Unlock()
		if r.booth.Screen().State.Sharing() { // a failure stays, for the window to say
			r.booth.StopScreen()
		}
		r.changed()
		return
	case Filming, Paused:
	default:
		r.mu.Unlock()
		return
	}
	r.before = r.elapsed()
	r.state = Wrapping
	long, take := r.before, r.take
	r.take = nil
	r.openMic(false)
	r.mu.Unlock()
	r.changed()
	go func() {
		screen := r.booth.Screen().State.Sharing()
		r.booth.EndRecord()
		r.booth.SetCamera(false)
		if screen {
			r.booth.StopScreen()
		}
		f, err := take.wrap(long)
		if errors.Is(err, errNoPictures) { // it ended before the first: as if it hadn't begun
			r.restart(turn, false)
			return
		}
		r.mu.Lock()
		still := r.turn == turn
		r.mu.Unlock()
		if still { // a failure is of no more use
			r.booth.StopScreen()
		}
		if err != nil {
			r.broke(turn, err)
			return
		}
		f.Made, f.Screen = r.o.Now(), take.screen || screen
		r.mu.Lock()
		if r.turn != turn || r.state != Wrapping {
			r.mu.Unlock()
			return
		}
		r.state, r.file = Filmed, f
		r.mu.Unlock()
		log.Printf("clip: a video of %.1f s, %dx%d, %d KB", f.Duration.Seconds(), f.W, f.H, len(f.Data)>>10)
		r.changed()
	}()
}

// fail is an encoder that stopped in the middle: what it had made is the clip.
func (r *VideoRecorder) fail(t *videoTake, err error) {
	r.mu.Lock()
	turn, now := r.turn, r.take == t
	r.mu.Unlock()
	switch {
	case !now:
	case t.begun():
		log.Printf("clip: it ends here: %v", err)
		r.stop(turn)
	default:
		r.broke(turn, err)
	}
}

func (r *VideoRecorder) broke(turn uint64, err error) {
	r.mu.Lock()
	if r.turn != turn || r.state == Closed || r.state == Framing {
		r.mu.Unlock()
		return
	}
	take := r.take
	r.take, r.state, r.err = nil, Broken, err
	r.openMic(false)
	r.mu.Unlock()
	log.Printf("clip: the video stopped: %v", err)
	r.booth.EndRecord()
	r.booth.SetCamera(false)
	r.booth.StopScreen()
	if take != nil {
		take.end()
	}
	r.changed()
}

// Restart throws away what there is, and what was on is on again.
func (r *VideoRecorder) Restart() {
	r.mu.Lock()
	turn := r.turn
	r.mu.Unlock()
	r.restart(turn, true)
}

// restart is Restart of that take. Without clean a screen that failed stays so, for the
// window to say.
func (r *VideoRecorder) restart(turn uint64, clean bool) {
	r.mu.Lock()
	if r.turn != turn || r.state == Closed || r.state == Framing {
		r.mu.Unlock()
		return
	}
	take := r.take
	r.turn++
	r.state, r.take, r.file, r.err, r.before = Framing, nil, VideoFile{}, nil, 0
	camera := r.camera
	if r.mic == nil {
		r.openMic(r.micOn)
	}
	r.mu.Unlock()
	if take != nil {
		go func() {
			r.booth.EndRecord()
			take.end()
		}()
	}
	if clean || r.booth.Screen().State.Sharing() {
		r.booth.StopScreen()
	}
	if camera {
		r.booth.SetCamera(true)
	}
	r.changed()
}

// Close turns everything off. What was recorded and not taken with File is gone.
func (r *VideoRecorder) Close() {
	r.mu.Lock()
	if r.state == Closed {
		r.mu.Unlock()
		return
	}
	take := r.take
	r.turn++
	r.state, r.take, r.file = Closed, nil, VideoFile{}
	r.openMic(false)
	r.mu.Unlock()
	r.cancel()
	go func() {
		r.booth.Close()
		if take != nil {
			take.end()
		}
	}()
}

// ---- what is written ----

// hear adds pcm, which ended at at. A microphone that came late, stopped for a while or
// runs ahead is put back in step: the pictures have the clock.
func (t *videoTake) hear(pcm []int16, at time.Duration) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over || t.enc == nil {
		return nil
	}
	gap := int(at*Rate/time.Second) - len(pcm) - t.heard
	if gap < -Rate/10 {
		return nil
	}
	if gap > Rate/10 {
		if err := t.silence(gap); err != nil {
			return err
		}
	}
	t.heard += len(pcm)
	return t.enc.encode(pcm, false, t.movie.packet)
}

func (t *videoTake) silence(n int) error {
	quiet := make([]int16, min(n, Rate))
	for n > 0 {
		k := min(n, len(quiet))
		if err := t.enc.encode(quiet[:k], false, t.movie.packet); err != nil {
			return err
		}
		n -= k
		t.heard += k
	}
	return nil
}

// begun is whether there is a picture.
func (t *videoTake) begun() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.movie.pics) > 0
}

// wrap makes the file.
func (t *videoTake) wrap(long time.Duration) (VideoFile, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return VideoFile{}, errors.New("clip: it was over")
	}
	defer t.endLocked()
	if t.enc != nil {
		var err error
		if n := int(long*Rate/time.Second) - t.heard; n > 0 {
			err = t.silence(n)
		}
		if err == nil {
			err = t.enc.encode(nil, true, t.movie.packet)
		}
		if err != nil { // the pictures are still good, with the sound there is
			log.Printf("clip: its sound ends before it: %v", err)
		}
	}
	data, err := t.movie.finish(long)
	if err != nil {
		return VideoFile{}, err
	}
	if t.first != nil {
		KeepPoster(data, t.first)
	}
	return VideoFile{Mime: VideoMime, Subtype: VideoSubtype, Data: data, Duration: long, W: t.movie.W, H: t.movie.H, First: t.first}, nil
}

func (t *videoTake) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.endLocked()
}

func (t *videoTake) endLocked() {
	if t.over {
		return
	}
	t.over = true
	if t.enc != nil {
		t.enc.close()
		t.enc = nil
	}
	t.movie = movie{}
}

// FileOf is a video chosen from the computer, as a clip.
func FileOf(name string, data []byte) VideoFile {
	f := VideoFile{Name: name, Mime: VideoMime, Data: data, Made: time.Now()}
	if t := mime.TypeByExtension(strings.ToLower(filepath.Ext(name))); strings.HasPrefix(t, "video/") {
		f.Mime = t
	}
	return f
}
