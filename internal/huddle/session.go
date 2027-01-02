// Package huddle joins Slack huddles natively: rooms.join for the Amazon
// Chime meeting, Chime's signaling websocket, and a pion WebRTC peer
// connection for audio (Opus) in and out and remote video (H.264) in.
// It has no UI; internal/ui/huddleui draws the bar and the window.
package huddle

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/dtls/v3"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/nack"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/some-du6e/clack/internal/huddle/avperm"
)

// Phase is where the session is.
type Phase int

const (
	Connecting Phase = iota
	Connected
	Reconnecting
	Ended
)

func (p Phase) String() string {
	return [...]string{"connecting", "connected", "reconnecting", "ended"}[p]
}

// Participant is one person in the huddle.
type Participant struct {
	UserID     string
	AttendeeID string
	InMedia    bool // Chime has their audio
	Muted      bool
	Volume     float64 // 0..1, from Chime's audio metadata
	SpokeAt    time.Time
	Camera     bool // sending camera video
	Sharing    bool // sharing their screen
	Reaction   string
	ReactedAt  time.Time
	// Sticker is their sticky emoji (awareness.go): raised_hand… while
	// their hand is up, coffee for Be right back, speaker for Audio-only.
	Sticker   string
	StickerAt time.Time // their last awareness broadcast
	// StickerTS is the sticker's field_timestamp_ms (when it was put on;
	// 0 = not sent: huddles_awareness_timestamp is off on their side).
	StickerTS int64
	Self      bool
}

// Speaking reports whether the speaking ring should show at now.
func (p Participant) Speaking(now time.Time) bool {
	return !p.Muted && !p.SpokeAt.IsZero() && now.Sub(p.SpokeAt) < speakingFor
}

// speakingFor is how long a participant counts as speaking after they
// were last heard.
const speakingFor = 450 * time.Millisecond

// SpeakingUntil is when Speaking turns false unless they're heard again
// (a window that draws the speaker redraws then).
func (p Participant) SpeakingUntil() time.Time { return p.SpokeAt.Add(speakingFor) }

// Video is a remote video the session receives.
type Video struct {
	Key        string // pass to Session.Frame
	AttendeeID string
	UserID     string
	Content    bool // screen share
	W, H       int
}

// Caption is one live-caption line, or (Start) the event log's
// START_TRANSCRIPTION: "Captions have been turned on." (transcribe.go).
type Caption struct {
	ID      string
	UserID  string
	Text    string
	Partial bool
	At      time.Time
	Start   bool
}

// State is a snapshot of the session.
type State struct {
	Phase         Phase
	Ringing       bool // someone is being called, and nobody answered yet
	Err           error
	RoomID        string
	Channel       string
	ThreadChannel string
	ThreadTS      string
	Name          string
	// Background is the huddle's theme: a huddles.listBackgrounds id
	// ("" = none; HuddleBackground draws nothing then).
	Background   string
	Started      time.Time
	SelfAttendee string
	Muted        bool
	Deafened     bool
	CaptionsOn   bool
	Mic          MicStatus     // MicStatus.Problem: tell the user
	MicErr       string        // why, for MicFailed and MicSilent
	Participants []Participant // you first, then by join order
	Videos       []Video
	Captions     []Caption    // most recent last
	Log          []LogEvent   // the event log's other events, in order (transcribe.go)
	Camera       CameraStatus // yours (SetCamera)
	Share        ShareStatus  // your screen share (StartShare)
	// Invites are the people the huddle rang who aren't in it (yet), in
	// the order they were rung: Slack draws them as pending tiles.
	Invites []Invite
	// Knocking are the people outside who ask to come in, and whom the viewer may
	// let in (Slack's knockingUsers).
	Knocking []string
}

// Invite is one rung person: Status is Slack's invite status ("pending",
// "joining_soon", "declined"; "missed" and "accepted" don't show).
type Invite struct {
	UserID string
	Status string
}

// Options configure a session.
type Options struct {
	Client Caller // *slack.Client
	SelfID string
	Region string // Chime media region for rooms.join ("" = us-east-2)
	// Device is the sound card; nil opens the system default (or a test
	// tone when CLACK_HUDDLE_TONE=<hz> is set).
	Device Device
	// MicAccess replaces the OS permission request for the default
	// microphone, and OpenAudio replaces opening the default sound card
	// (once for the speakers, once for the microphone): tests, the demo.
	MicAccess func() <-chan avperm.Status
	OpenAudio func(logf func(string, ...any)) (Device, error)
	Muted     bool
	// Captions starts with live captions shown (huddles_cc_by_default).
	Captions bool
	// AGC and NoiseSuppression are Audio & video's "Enable automatic gain
	// control" and "Enable noise suppression" (apm.go); SetMicProcessing
	// changes them mid-huddle.
	AGC, NoiseSuppression bool
	// VideoEffect is the camera's background effect (Slack's
	// prefs.video.effect: "blur" blurs it, videofx.go); SetVideoEffect
	// changes it mid-huddle.
	VideoEffect VideoEffect
	// OpenCamera replaces the system camera for SetCamera (tests, the demo:
	// NewTestCamera); nil = the default camera behind the OS permission.
	OpenCamera func(logf func(string, ...any)) (Camera, error)
	// OpenShare replaces the OS screen capture for StartShare (tests, the
	// demo: NewTestScreen); nil = the OS's (or CLACK_HUDDLE_TESTSCREEN's).
	OpenShare func(src ShareSource, audio bool, logf func(string, ...any)) (ScreenCapture, error)
	Logf      func(format string, args ...any)
	// OnChange is called (from any goroutine, coalesced) when State or a
	// video frame changed.
	OnChange func()
	// OnPicture is called in its place when all there is to show is a newer
	// picture of somebody's camera or screen.
	OnPicture func()
	// OnPeer receives every peer message (data-channel, awareness and
	// transcript catch-up topics), for Taut's api.huddles.onPeerMessage.
	OnPeer func(PeerEvent)
	// OnTranscription gets each status Chime's transcription reports
	// (started, interrupted, resumed, stopped, failed), as Slack's
	// processAwsTranscription sees them.
	OnTranscription func(status string)
	// Listen starts this computer's own transcription of a Line's call, for
	// its captions; nil: there is none.
	Listen func(channel string, hear func(Heard) (user string)) (Listener, error)
	// OnEnd is called once when the session ends (err nil = you left).
	OnEnd func(err error)
	// Experiments are the Slack experiments the session follows
	// (SetExperiments changes them mid-huddle).
	Experiments Experiments
	// MultiDevice is startHuddle's isMultiDevice: rooms.join's multidevice
	// (the multi-device modal's "Use both devices").
	MultiDevice bool
	// Line makes the call for a room that isn't Chime's (line.go).
	Line func(channel string) Line
}

// Experiments are the Slack experiments the media layer reads (the UI
// takes them from core: huddleui's experiments).
type Experiments struct {
	// AwarenessTimestamp is huddles_awareness_timestamp ("on"): your
	// awareness broadcasts carry each entry's field_timestamp_ms
	// (ChimeChannelBroadcaster's isHuddlesAwarenessTimestampEnabled).
	AwarenessTimestamp bool
	// MultiDevice is huddles_multi_device ("treatment"): awareness is kept
	// per device (the sender's attendee, uniqueId), not per person.
	MultiDevice bool
}

// Session is a joined huddle. Its methods are safe for concurrent use.
type Session struct {
	o        Options
	join     *joinInfo
	line     Line                 // nil for Chime
	voices   map[uint32]string    // who each source in a call's mix is (listen.go); under mu
	talks    []talk               // who spoke lately; under mu
	began    map[string]time.Time // when a text not final yet began; under mu
	listener Listener             // while captions are made here (listen.go); under mu

	lineVideo  atomic.Bool // the Line's connection has video lines
	lineNeg    sync.Mutex  // one change of what is sent at a time
	lineScreen atomic.Pointer[lineSlot]
	lineShare  atomic.Pointer[lineShare]
	seats      map[string]*seat // a mixer's lines and who is on them; under mu
	dev        Device           // speakers (and the microphone for Options.Device)
	voiceMu    sync.Mutex       // openVoice
	noVoice    atomic.Bool      // it didn't open, or gave nothing (voiceMute)
	voiceMute  atomic.Bool
	quiet      quietMic    // mu
	voiceTries atomic.Bool // tryVoice is at it
	watching   func()      // ends watchPlain (mu)
	micDev     Device      // the default microphone, once the OS allowed it
	// micReq numbers the microphone's opens and micGen is the one that is heard:
	// one that took long to open must not take the place of a later one that did
	micReq, micGen atomic.Uint64
	play           playBuffer
	// outReq numbers the speakers' opens (the join's, each Speaker pick:
	// SwitchSpeakers), outGen is the one playing the huddle: each output
	// pulls the playback buffer only while outGen is its own, so the old
	// output plays until the new one is swapped in (installSpeakers) and
	// the two never take turns at the one buffer, and an open a later
	// pick replaced is never swapped in, however late it finishes
	outReq atomic.Uint64
	outGen atomic.Uint64
	mic    *micFramer
	apm    *micProcessor // the microphone's AGC and noise suppression (apm.go)

	ctx    context.Context
	cancel context.CancelFunc

	mu            sync.Mutex
	phase         Phase
	ringing       bool
	err           error
	muted         bool
	deafened      bool
	captions      bool
	sticker       string // yours (awareness.go)
	stickerTS     int64  // when you put it on (ms)
	mutedTalk     bool   // SpeakingWhenMuted (devices.go)
	mutedTrack    speakingMuted
	selfAudio     bool // hasSelfAudioBeenDetected
	exp           Experiments
	micStatus     MicStatus
	micErr        string
	people        map[string]*Participant // by user id
	order         []string
	invites       map[string]string // user -> invite status (Invite)
	knocking      []string          // who asks to come in (line_door.go)
	inviteOrd     []string
	byAtt         map[string]string // attendee id -> people key (user id, or "U…/<attendee>" for a second device)
	streamAt      map[uint32]string // audio stream id -> attendee id
	sources       map[uint32]streamDesc
	lines         []Caption  // the event log's events (transcribe.go)
	meta          []LogEvent // its non-transcription events (transcribe.go)
	events        bool       // the event log is on (startEventLog)
	eventsLoading bool
	sinks         map[string]*videoSink // by video key
	cam           camPipe               // your camera (videosend.go)
	share         sharePipe             // your screen share (share.go, content.go)
	ended         bool
	leaving       bool // LEAVE sent: a closing socket is expected, not a drop

	// connection (replaced on reconnect)
	conn     *websocket.Conn
	wmu      sync.Mutex
	pc       *webrtc.PeerConnection
	audio    func(pkt []byte) error // sends 20 ms of the microphone
	waiters  map[int][]chan *signalFrame
	negMu    sync.Mutex
	slots    []uint32          // video m-section -> subscribed stream id
	ssrcOf   map[uint32]uint32 // ssrc -> stream id (SUBSCRIBE_ACK tracks)
	slotSSRC map[int]uint32
	connDone chan struct{}

	changeMu   sync.Mutex
	changeT    *time.Timer
	changeMore bool      // than a picture
	changeAt   time.Time // last told

	stats struct {
		outPeak, inPeak              float64   // since the diary's last line
		heardAt                      time.Time // the other side made a sound
		audioIn, audioOut, audioLost int64
		audioSaved                   int64 // of the lost, what the next packet had

		// what the other side says of our voice (line_voice.go)
		theirLost   float64 // the worst share lost, 0 to 1
		theirJitter time.Duration
		roundTrip   time.Duration
		inLevel     float64
	}
	doneCh   chan struct{}
	doneOnce sync.Once

	// logMu/logOff gate o.Logf: once the session has ended, callbacks
	// still in flight (pion runs OnConnectionStateChange and friends on
	// their own goroutines, so "peer connection closed" can arrive after
	// Leave returns) log nothing. finish takes logMu for writing, so a log
	// call already running completes before Leave returns.
	logMu  sync.RWMutex
	logOff bool
}

// logf is o.Logf until the session has ended.
func (s *Session) logf(format string, args ...any) {
	s.logMu.RLock()
	defer s.logMu.RUnlock()
	if !s.logOff {
		s.o.Logf(format, args...)
	}
}

// ErrEnded is the end reason when the huddle itself ended (Chime 4410).
var ErrEnded = errors.New("huddle: the huddle ended")

// Join starts or joins the huddle in channel (a channel or DM id). It
// returns after rooms.join; media connects in the background (watch
// State().Phase). Call it off the UI goroutine.
func Join(ctx context.Context, o Options, channel string) (*Session, error) {
	if o.Logf == nil {
		o.Logf = log.Printf
	}
	ji, err := roomsJoin(ctx, o.Client, channel, o.Region, o.MultiDevice)
	if err != nil {
		return nil, err
	}
	s := &Session{o: o, join: ji, muted: o.Muted, captions: o.Captions, exp: o.Experiments, people: map[string]*Participant{}, byAtt: map[string]string{},
		streamAt: map[uint32]string{}, sources: map[uint32]streamDesc{}, sinks: map[string]*videoSink{},
		waiters: map[int][]chan *signalFrame{}, doneCh: make(chan struct{}), mic: newMicFramer(),
		apm: newMicProcessor(o.AGC, o.NoiseSuppression)}
	if strings.HasPrefix(ji.Meeting.MediaPlacement.SignalingURL, LineScheme) {
		if o.Line == nil {
			return nil, errors.New("huddle: no line for this room")
		}
		s.line = o.Line(channel)
	}
	s.cam.init()
	s.cam.fx.set(o.VideoEffect)
	s.share.preview.plain = true
	s.ctx, s.cancel = context.WithCancel(context.Background())
	live.Add(1)
	if o.SelfID != "" {
		s.person(o.SelfID).Self = true
	}
	s.person(o.SelfID).AttendeeID = ji.Attendee.AttendeeID
	s.byAtt[ji.Attendee.AttendeeID] = o.SelfID
	for _, u := range ji.Participants {
		s.person(u)
	}
	s.setInvites(ji.Invites)
	o.Logf("huddle: joined room %s in %s (meeting %s, region %s)", ji.RoomID, channel, ji.Meeting.MeetingID, ji.Meeting.MediaRegion)
	s.openDevice()
	if s.line != nil {
		go s.runLine()
	} else {
		go s.run()
	}
	return s, nil
}

// person returns (creating) the participant for user id. Callers hold mu
// (or own s exclusively).
func (s *Session) person(uid string) *Participant { return s.personKey(uid, uid) }

func (s *Session) personKey(key, uid string) *Participant {
	p := s.people[key]
	if p == nil {
		p = &Participant{UserID: uid, Self: key == s.o.SelfID}
		s.people[key] = p
		s.order = append(s.order, key)
	}
	return p
}

// keyFor maps a Chime attendee to its participant key. One person in the
// huddle from two devices has two attendees and, like Slack, two tiles.
// Callers hold mu.
func (s *Session) keyFor(att, uid string) string {
	if k, ok := s.byAtt[att]; ok {
		return k
	}
	if uid == "" {
		return ""
	}
	k := uid
	if p := s.people[uid]; p != nil && p.AttendeeID != "" && p.AttendeeID != att {
		k = uid + "/" + att
	}
	s.byAtt[att] = k
	if p := s.personKey(k, uid); p.AttendeeID == "" {
		p.AttendeeID = att
	}
	return k
}

// userOf is the Slack user behind an attendee ("" if unknown). Callers hold mu.
func (s *Session) userOf(att string) string {
	if p := s.people[s.byAtt[att]]; p != nil {
		return p.UserID
	}
	return ""
}

// UserOf is the Slack user behind a Chime attendee id ("" if unknown).
func (s *Session) UserOf(att string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userOf(att)
}

// Done is closed when the session ended.
func (s *Session) Done() <-chan struct{} { return s.doneCh }

// RoomID is the huddle's room id (R…).
func (s *Session) RoomID() string { return s.join.RoomID }

// Channel is the conversation the huddle is in.
func (s *Session) Channel() string { return s.join.Channel }

// SelfAttendee is your Chime attendee id.
func (s *Session) SelfAttendee() string { return s.join.Attendee.AttendeeID }

// State returns a snapshot.
func (s *Session) State() State {
	cam := s.CameraStatus()
	share := s.ShareStatus()
	sharePic := s.share.preview.has()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := State{Phase: s.phase, Ringing: s.ringing, Err: s.err, RoomID: s.join.RoomID, Channel: s.join.Channel,
		ThreadChannel: s.join.ThreadCh, ThreadTS: s.join.ThreadTS, Name: s.join.Name, Background: s.join.Background,
		SelfAttendee: s.join.Attendee.AttendeeID, Muted: s.muted, Deafened: s.deafened, CaptionsOn: s.captions,
		Mic: s.micStatus, MicErr: s.micErr, Knocking: s.knocking}
	if s.join.DateStart > 0 {
		st.Started = time.Unix(s.join.DateStart, 0)
	}
	ids := append([]string(nil), s.order...)
	sort.SliceStable(ids, func(i, j int) bool { return s.people[ids[i]].Self && !s.people[ids[j]].Self })
	for _, u := range s.inviteOrd {
		if p := s.people[u]; p != nil && (p.InMedia || p.Self) {
			continue // here: their tile, not the invite's
		}
		switch v := s.invites[u]; v {
		case "pending", "joining_soon", "declined":
			st.Invites = append(st.Invites, Invite{UserID: u, Status: v})
		}
	}
	now := time.Now()
	for _, id := range ids {
		p := *s.people[id]
		if !p.InMedia && !p.Self && invited(st.Invites, p.UserID) {
			continue // rung, not here yet: the invite's tile
		}
		if p.Self {
			p.Muted = s.muted
			p.Camera = cam.State == CameraOn
			p.Sharing = share.State.Sharing() // yours is local state (isScreenshareEnabled), not INDEX
			p.Sticker, p.StickerTS = s.sticker, s.stickerTS
		}
		if s.line == nil { // a Line says when a hand goes down
			p.Sticker = stickerAt(p, now)
		}
		if p.Sticker == "" {
			p.StickerTS = 0
		}
		st.Participants = append(st.Participants, p)
	}
	for k, v := range s.sinks {
		vid := Video{Key: k, AttendeeID: strings.TrimSuffix(k, "#content"), Content: strings.HasSuffix(k, "#content")}
		vid.UserID = s.userOf(vid.AttendeeID)
		vid.W, vid.H = v.size()
		st.Videos = append(st.Videos, vid)
	}
	if share.State.Sharing() && sharePic {
		// your share as the others see it: the content share tile the SDK
		// binds to your own stream (contentShareTile)
		st.Videos = append(st.Videos, Video{Key: SelfShareKey, AttendeeID: s.join.Attendee.AttendeeID, UserID: s.o.SelfID, Content: true})
	}
	sort.Slice(st.Videos, func(i, j int) bool {
		if st.Videos[i].Content != st.Videos[j].Content {
			return st.Videos[i].Content
		}
		return st.Videos[i].Key < st.Videos[j].Key
	})
	st.Captions = append(st.Captions, s.lines...)
	st.Log = append(st.Log, s.meta...)
	st.Camera = cam
	st.Share = share
	return st
}

func invited(l []Invite, u string) bool {
	for _, x := range l {
		if x.UserID == u {
			return true
		}
	}
	return false
}

// setInvites replaces the invite statuses (nil: no change). Callers hold
// mu (or own s exclusively).
func (s *Session) setInvites(m map[string]string) {
	if m == nil {
		return
	}
	keep := s.inviteOrd[:0]
	for _, u := range s.inviteOrd {
		if _, ok := m[u]; ok {
			keep = append(keep, u)
		}
	}
	s.inviteOrd = keep
	have := map[string]bool{}
	for _, u := range s.inviteOrd {
		have[u] = true
	}
	var add []string
	for u := range m {
		if !have[u] && u != s.o.SelfID {
			add = append(add, u)
		}
	}
	sort.Strings(add)
	s.inviteOrd = append(s.inviteOrd, add...)
	s.invites = m
}

// Frame returns the newest picture of a video (State().Videos[i].Key).
func (s *Session) Frame(key string) VideoFrame {
	if key == SelfVideoKey {
		return s.cam.preview.latest()
	}
	if key == SelfShareKey {
		return s.share.preview.latest()
	}
	s.mu.Lock()
	v := s.sinks[key]
	s.mu.Unlock()
	if v == nil {
		return VideoFrame{}
	}
	return v.latest()
}

// changed schedules OnChange (coalesced to ~30 Hz).
func (s *Session) changed() { s.change(true) }

// pictured schedules OnPicture, or OnChange when something else changed too.
func (s *Session) pictured() { s.change(false) }

// changeWait is how long a change is kept for others to join it. A picture that
// comes when nothing was told for that long is shown at once: it is late enough.
func changeWait(more bool, since time.Duration) time.Duration {
	const most = 33 * time.Millisecond
	if more {
		return most
	}
	return min(most, max(0, most-since))
}

func (s *Session) change(more bool) {
	if s.o.OnChange == nil {
		return
	}
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	s.changeMore = s.changeMore || more || s.o.OnPicture == nil
	if s.changeT != nil {
		return
	}
	s.changeT = time.AfterFunc(changeWait(s.changeMore, time.Since(s.changeAt)), func() {
		s.changeMu.Lock()
		more := s.changeMore
		s.changeT, s.changeMore, s.changeAt = nil, false, time.Now()
		s.changeMu.Unlock()
		if more || s.o.OnPicture == nil { // told nothing of itself: a timer Close was too late to stop ran first
			s.o.OnChange()
		} else {
			s.o.OnPicture()
		}
	})
}

// SetMuted mutes or unmutes your microphone. Unmuting drops the
// SpeakingWhenMuted alert, as Slack's setMuted does.
func (s *Session) SetMuted(m bool) {
	s.mu.Lock()
	s.muted = m
	if !m {
		s.mutedTalk = false
		s.mutedTrack = speakingMuted{}
	}
	s.mu.Unlock()
	if s.line != nil {
		go s.line.SetMuted(m)
	} else {
		s.send(encodeMute(m))
	}
	s.changed()
}

// SetMicProcessing turns the microphone's automatic gain control and
// noise suppression on or off (the Audio & video prefs changed).
func (s *Session) SetMicProcessing(agc, ns bool) { s.apm.set(agc, ns) }

// MicProcessing reports them.
func (s *Session) MicProcessing() (agc, ns bool) { return s.apm.enabled() }

// PlayLocal plays pcm (interleaved stereo, 48 kHz) on your speakers
// only, mixed over the huddle (Slack's lounge music when you're alone);
// loop repeats it. Nil stops it.
func (s *Session) PlayLocal(pcm []int16, loop bool) { s.play.playLocal(pcm, loop) }

// LocalPlaying reports whether a PlayLocal sound is still playing.
func (s *Session) LocalPlaying() bool { return s.play.localPlaying() }

// PlaySound plays one of the app's sounds (interleaved stereo, 48 kHz) on
// your speakers, from its start each time, beside the huddle and the
// PlayLocal music (Test Speaker; name is its file). nil stops it.
func (s *Session) PlaySound(name string, pcm []int16) { s.play.playSound(name, pcm) }

// SoundPlaying reports whether name's PlaySound sound is still playing.
func (s *Session) SoundPlaying(name string) bool { return s.play.soundPlaying(name) }

// SetDeafened stops (or resumes) playing the huddle's audio. Deafening
// also mutes you, like Slack.
func (s *Session) SetDeafened(d bool) {
	s.mu.Lock()
	s.deafened = d
	s.mu.Unlock()
	s.play.setMuted(d)
	if d {
		s.SetMuted(true)
	}
	s.changed()
}

// SetCaptions shows or hides live captions locally (Chime delivers the
// transcript to every attendee once someone started transcription).
func (s *Session) SetCaptions(on bool) {
	s.mu.Lock()
	s.captions = on
	s.mu.Unlock()
	s.changed()
}

// SendPeer broadcasts a peer message on topic (TopicData when "").
func (s *Session) SendPeer(topic string, m *PeerMessage) error {
	if topic == "" {
		topic = TopicData
	}
	if m.FromPeerIDString == "" {
		m.FromPeerIDString = s.join.Attendee.AttendeeID
	}
	b := m.Encode()
	if len(b) > 2048 {
		return errors.New("huddle: peer message over 2048 bytes")
	}
	return s.send(encodeData(dataMessage{Topic: topic, Data: b}))
}

// React sends an emoji reaction (by emoji name, e.g. "tada") everyone
// sees on your tile.
func (s *Session) React(emoji, url string) error {
	if s.line != nil {
		return s.lineReact(emoji)
	}
	typ := ReacjiStandard
	if url != "" {
		typ = ReacjiGif
	}
	err := s.SendPeer(TopicData, &PeerMessage{Reacji: &Reacji{Emoji: emoji, Type: typ, EmojiURL: url}})
	if err == nil {
		s.reacted(emoji)
	}
	return err
}

// reacted shows your own reaction.
func (s *Session) reacted(emoji string) {
	s.mu.Lock()
	p := s.person(s.o.SelfID)
	p.Reaction, p.ReactedAt = emoji, time.Now()
	s.pushEventLocked("SEND_REACTION", s.o.SelfID, emoji) // sendReaction
	s.mu.Unlock()
	s.changed()
}

// Leave leaves the huddle (the Chime LEAVE frame) and frees everything.
func (s *Session) Leave() {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.leaving = true
	connected := s.phase == Connected
	s.mu.Unlock()
	// your screen share's content attendee leaves first, while the
	// connection still runs (stopHuddle stops the content share)
	s.closeShare()
	if connected {
		s.awarenessClose() // everyone drops your sticker
	}
	ack := s.wait(ftLeaveAck)
	if s.send(encodeLeave()) == nil {
		select {
		case <-ack:
		case <-time.After(1500 * time.Millisecond):
		}
	}
	s.finish(nil)
}

// within runs f, part of the end, and waits a second for it at the most: a
// camera or a connection slow to close goes on closing by itself, and the
// huddle is over for whoever is looking at it.
func (s *Session) within(what string, f func()) {
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	t := time.NewTimer(time.Second)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
		s.logf("huddle: %s takes long, the huddle ends without it", what)
	}
}

func (s *Session) finish(err error) {
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended = true
	live.Add(-1)
	s.phase = Ended
	s.err = err
	s.mu.Unlock()
	s.cancel()
	s.within("closing the camera", s.closeCamera)
	s.within("closing the screen share", s.closeShare)
	s.within("closing the connection", s.closeConn)
	s.stopListening()
	s.mu.Lock()
	mic := s.micDev
	s.micDev = nil
	s.mu.Unlock()
	s.mu.Lock()
	spk := s.dev
	s.mu.Unlock()
	for _, d := range []Device{spk, mic} {
		if d != nil {
			d.Close()
		}
	}
	s.doneOnce.Do(func() { close(s.doneCh) })
	s.logMu.Lock()
	s.logOff = true
	s.logMu.Unlock()
	s.changeMu.Lock()
	if s.changeT != nil {
		s.changeT.Stop()
		s.changeT = nil
	}
	s.changeMu.Unlock()
	if s.o.OnEnd != nil {
		s.o.OnEnd(err)
	}
	s.changed()
}

func (s *Session) closeConn() {
	s.wmu.Lock()
	c, pc := s.conn, s.pc
	s.conn, s.pc = nil, nil
	s.wmu.Unlock()
	if c != nil {
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
	if pc != nil {
		_ = pc.Close()
	}
}

func (s *Session) send(b []byte) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if s.conn == nil {
		return errors.New("huddle: not connected")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	return s.conn.Write(ctx, websocket.MessageBinary, b)
}

// wait registers for the next frame of type t.
func (s *Session) wait(t int) <-chan *signalFrame {
	ch := make(chan *signalFrame, 1)
	s.mu.Lock()
	s.waiters[t] = append(s.waiters[t], ch)
	s.mu.Unlock()
	return ch
}

func (s *Session) await(ch <-chan *signalFrame, d time.Duration, what string) (*signalFrame, error) {
	select {
	case f := <-ch:
		if f == nil {
			return nil, fmt.Errorf("huddle: connection closed waiting for %s", what)
		}
		return f, nil
	case <-time.After(d):
		return nil, fmt.Errorf("huddle: timed out waiting for %s", what)
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	}
}

// run connects, and reconnects after drops, until the session ends.
func (s *Session) run() {
	backoff := time.Second
	for attempt := 0; ; attempt++ {
		err := s.connect()
		if s.ctx.Err() != nil {
			return
		}
		var ce websocket.CloseError
		if errors.As(err, &ce) && ce.Code == 4410 {
			s.finish(ErrEnded)
			return
		}
		if attempt >= 4 {
			s.finish(err)
			return
		}
		s.mu.Lock()
		if s.ended || s.leaving {
			s.mu.Unlock()
			return
		}
		s.phase = Reconnecting
		s.mu.Unlock()
		s.logf("huddle: connection lost: %v (reconnecting)", err)
		s.changed()
		s.closeConn()
		select {
		case <-time.After(backoff):
		case <-s.ctx.Done():
			return
		}
		backoff *= 2
	}
}

func signalingURL(base string) string {
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "X-Chime-Control-Protocol-Version=3&X-Amzn-Chime-Send-Close-On-Error=1"
}

// connect runs one signaling + media connection until it drops.
func (s *Session) connect() error {
	ji := s.join
	dctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dctx, signalingURL(ji.Meeting.MediaPlacement.SignalingURL), &websocket.DialOptions{
		Subprotocols: []string{"_aws_wt_session", ji.Attendee.JoinToken},
		// Chime, not Slack: this socket carries no Slack cookie or token, and
		// Chime's signaling may check Origin (Slack's web client sends this
		// one). Requests to Slack itself never send Origin (slack/ua.go).
		HTTPHeader: map[string][]string{"Origin": {"https://app.slack.com"}},
	})
	cancel()
	if err != nil {
		return fmt.Errorf("huddle: signaling: %w", err)
	}
	conn.SetReadLimit(4 << 20)
	s.wmu.Lock()
	s.conn = conn
	s.wmu.Unlock()
	readErr := make(chan error, 1)
	connDone := make(chan struct{})
	s.wmu.Lock()
	s.connDone = connDone
	s.wmu.Unlock()
	defer close(connDone)
	go func() { readErr <- s.readLoop(conn) }()

	var sid [8]byte
	_, _ = rand.Read(sid[:])
	ackCh, idxCh := s.wait(ftJoinAck), s.wait(ftIndex)
	if err := s.send(encodeJoin(binary.LittleEndian.Uint64(sid[:]) >> 1)); err != nil {
		return err
	}
	ack, err := s.await(ackCh, 10*time.Second, "JOIN_ACK")
	if err != nil {
		return s.firstErr(readErr, err)
	}
	if _, err := s.await(idxCh, 10*time.Second, "INDEX"); err != nil {
		return s.firstErr(readErr, err)
	}
	if err := s.setupMedia(ack.Turn); err != nil {
		return s.firstErr(readErr, err)
	}
	s.mu.Lock()
	s.phase = Connected
	s.mu.Unlock()
	s.changed()
	s.logf("huddle: media connected (attendee %s)", ji.Attendee.AttendeeID)

	go s.sendAudio(connDone)
	go s.awarenessOnConnect(connDone)
	ping := time.NewTicker(10 * time.Second)
	defer ping.Stop()
	var pid uint32
	for {
		select {
		case err := <-readErr:
			return err
		case <-ping.C:
			pid++
			_ = s.send(encodePing(pingTypePing, pid))
		case <-s.ctx.Done():
			return s.ctx.Err()
		}
	}
}

func (s *Session) firstErr(readErr chan error, err error) error {
	select {
	case e := <-readErr:
		if e != nil {
			return e
		}
	case <-time.After(50 * time.Millisecond):
	}
	return err
}

func (s *Session) readLoop(conn *websocket.Conn) error {
	defer func() {
		s.mu.Lock()
		for t, ws := range s.waiters {
			for _, w := range ws {
				close(w)
			}
			delete(s.waiters, t)
		}
		s.mu.Unlock()
	}()
	for {
		_, b, err := conn.Read(s.ctx)
		if err != nil {
			return err
		}
		f, err := decodeFrame(b)
		if err != nil {
			s.logf("huddle: bad signaling frame: %v", err)
			continue
		}
		s.handle(f)
	}
}

func (s *Session) handle(f *signalFrame) {
	s.mu.Lock()
	ws := s.waiters[f.Type]
	delete(s.waiters, f.Type)
	s.mu.Unlock()
	for _, w := range ws {
		w <- f
	}
	if f.ErrStatus != 0 || f.ErrDesc != "" {
		s.logf("huddle: signaling error %d: %s (frame %d)", f.ErrStatus, f.ErrDesc, f.Type)
	}
	switch f.Type {
	case ftPingPong:
		if f.PingType == pingTypePing {
			go s.send(encodePing(pingTypePong, f.PingID))
		}
	case ftIndex:
		s.onIndex(f.Index)
	case ftAudioStreamIDInfo:
		s.onAudioInfo(f.AudioInfo)
	case ftAudioMetadata:
		s.onAudioMeta(f.AudioStates)
	case ftDataMessage:
		for _, m := range f.Data {
			s.onData(m)
		}
	case ftNotification:
		s.logf("huddle: chime notice (%d): %s", f.NoticeLevel, f.Notice)
	case ftAudioStatus:
		if f.AudioStatus != 0 && f.AudioStatus != 200 {
			s.logf("huddle: audio status %d", f.AudioStatus)
		}
	}
}

// ---- media ----

// testSettings lets tests adjust the ICE setup (loopback candidates). The
// fake sets and clears it while sessions (and content attendees) may still
// be connecting, hence the lock.
var (
	testSettingsMu sync.Mutex
	testSettings   func(*webrtc.SettingEngine)
)

func setTestSettings(f func(*webrtc.SettingEngine)) {
	testSettingsMu.Lock()
	testSettings = f
	testSettingsMu.Unlock()
}

var h264Fmtp = []struct {
	pt   uint8
	fmtp string
}{
	{102, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42001f"},
	{106, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"},
	{127, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=4d001f"},
	{112, "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=64001f"},
}

// newAPI is how we speak WebRTC; red: also with packets of the voice that have
// the ones before them again.
func newAPI(red bool) (*webrtc.API, error) {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{
		MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: "minptime=10;useinbandfec=1"},
		PayloadType: 111}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	if red {
		if err := me.RegisterCodec(redCodec, webrtc.RTPCodecTypeAudio); err != nil {
			return nil, err
		}
	}
	fb := []webrtc.RTCPFeedback{{Type: "goog-remb"}, {Type: "transport-cc"}, {Type: "ccm", Parameter: "fir"},
		{Type: "nack"}, {Type: "nack", Parameter: "pli"}}
	for _, c := range h264Fmtp {
		if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: c.fmtp, RTCPFeedback: fb},
			PayloadType: webrtc.PayloadType(c.pt)}, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	ir := &interceptor.Registry{}
	// a lost piece of a picture is asked for again soon, and not for longer
	// than the picture waits for it (pictureWait)
	nacks := webrtc.WithNackGeneratorOptions(nack.GeneratorInterval(40*time.Millisecond), nack.GeneratorMaxNacksPerPacket(6))
	if err := webrtc.RegisterDefaultInterceptorsWithOptions(me, ir, nacks); err != nil {
		return nil, err
	}
	se := webrtc.SettingEngine{}
	// Whoever picks up may not be reachable yet: their client is still opening
	// the microphone. Seven tries, the default, give up on every address
	// within a second and a half, for good; these last half a minute.
	se.SetICEMaxBindingRequests(150)
	// The keys are agreed on after that, and a hello nobody was there for yet
	// is said again after this long, then twice, four times it: from a whole
	// second on, a word lost at the start costs several.
	se.SetDTLSRetransmissionInterval(250 * time.Millisecond)
	// Chime's audio server only speaks AES-CM: with GCM it drops you.
	se.SetSRTPProtectionProfiles(dtls.SRTP_AES128_CM_HMAC_SHA1_80)
	testSettingsMu.Lock()
	ts := testSettings
	testSettingsMu.Unlock()
	if ts != nil {
		ts(&se)
	}
	return webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithInterceptorRegistry(ir), webrtc.WithSettingEngine(se)), nil
}

func (s *Session) setupMedia(turn *turnCreds) error {
	api, err := newAPI(false)
	if err != nil {
		return err
	}
	cfg := webrtc.Configuration{BundlePolicy: webrtc.BundlePolicyMaxBundle, SDPSemantics: webrtc.SDPSemanticsUnifiedPlan}
	if turn != nil && len(turn.URIs) > 0 {
		cfg.ICEServers = []webrtc.ICEServer{{URLs: turn.URIs, Username: turn.Username, Credential: turn.Password}}
		cfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	pc, err := api.NewPeerConnection(cfg)
	if err != nil {
		return err
	}
	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "audio", "clack")
	if err != nil {
		_ = pc.Close()
		return err
	}
	if _, err := pc.AddTransceiverFromTrack(track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendrecv}); err != nil {
		_ = pc.Close()
		return err
	}
	// The first video section is the local camera: recvonly until
	// SetCamera(true) gives it the camera track (sendrecv).
	camT, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	if err != nil {
		_ = pc.Close()
		return err
	}
	s.cameraAttach(api, pc, camT, nil)
	pc.OnTrack(s.onTrack)
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		s.logf("huddle: peer connection %s", st)
	})
	s.wmu.Lock()
	s.pc, s.audio = pc, func(pkt []byte) error {
		return track.WriteSample(media.Sample{Data: pkt, Duration: 20 * time.Millisecond})
	}
	s.wmu.Unlock()
	s.negMu.Lock()
	s.slots = []uint32{0}
	s.ssrcOf = map[uint32]uint32{}
	s.slotSSRC = map[int]uint32{}
	s.negMu.Unlock()
	if err := s.subscribe(true); err != nil {
		return err
	}
	// Ask for videos the first INDEX already listed.
	go s.updateVideos()
	return nil
}

// subscribe (re)negotiates: offer → SUBSCRIBE → SUBSCRIBE_ACK → answer.
func (s *Session) subscribe(first bool) error {
	s.negMu.Lock()
	defer s.negMu.Unlock()
	s.wmu.Lock()
	pc := s.pc
	s.wmu.Unlock()
	if pc == nil {
		return errors.New("huddle: no peer connection")
	}
	// one recvonly transceiver per wanted stream
	for n := countVideo(pc); n < len(s.slots); n++ {
		if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
			return err
		}
	}
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	select {
	case <-gathered:
	case <-time.After(10 * time.Second):
		s.logf("huddle: ICE gathering slow; sending what we have")
	}
	ld := pc.LocalDescription()
	if ld == nil {
		return errors.New("huddle: peer connection closed during ICE gathering")
	}
	sdp := strings.Replace(ld.SDP, "o=- ", "o=mozilla-chrome ", 1)
	s.mu.Lock()
	muted := s.muted
	s.mu.Unlock()
	ackCh := s.wait(ftSubscribeAck)
	if err := s.send(encodeSubscribe(subscribeReq{SDP: sdp, AudioHost: s.join.Meeting.MediaPlacement.AudioHostURL,
		AudioMuted: muted, AttendeeID: s.join.Attendee.AttendeeID, Receive: append([]uint32(nil), s.slots...),
		Video: s.cameraDesc()})); err != nil {
		return err
	}
	ack, err := s.await(ackCh, 15*time.Second, "SUBSCRIBE_ACK")
	if err != nil {
		return err
	}
	if ack.SDPAnswer == "" {
		return errors.New("huddle: SUBSCRIBE_ACK without an SDP answer")
	}
	for _, t := range ack.Tracks {
		if t.SSRC != 0 {
			s.ssrcOf[t.SSRC] = t.StreamID
		}
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: ack.SDPAnswer}); err != nil {
		return fmt.Errorf("huddle: answer: %w", err)
	}
	return nil
}

func countVideo(pc *webrtc.PeerConnection) int {
	n := 0
	for _, t := range pc.GetTransceivers() {
		if t.Kind() == webrtc.RTPCodecTypeVideo {
			n++
		}
	}
	return n
}

var live atomic.Int32

// Live reports a huddle going on in this process: what stops everything for a
// moment is heard in it, and can wait.
func Live() bool { return live.Load() > 0 }

// micBehind is how many frames may wait for sendAudio before it leaves out
// those in which nobody speaks.
const micBehind = 5

// micGone is how long after its last sound a microphone counts as gone.
const micGone = time.Second

// sendAudio sends a 20 ms Opus frame every 20 ms (wall clock): the
// microphone when unmuted, else silence. Chime only counts you as present
// while your audio flows.
func (s *Session) sendAudio(done <-chan struct{}) {
	enc, err := newOpusEnc()
	if err != nil {
		s.logf("huddle: opus encoder: %v", err)
		return
	}
	for len(s.mic.out) > 0 { // from before anybody could hear it
		<-s.mic.out
	}
	silence := make([]int16, frameSamples)
	buf := make([]byte, 0, 1500)
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	var lvlAt, micAt time.Time
	var win levelWindow // Slack's 300 ms level updates (devices.go)
	for {
		// The microphone sets the pace: a clock of our own beside its would
		// put silence between two words whenever one runs ahead. Ours goes on
		// when there is no microphone. One that is late, as on a busy
		// computer, still has every word: silence in its place cuts them up,
		// and makes the other side hurry to catch up with what comes after.
		pcm := silence
		captured := false
		var now time.Time
		select {
		case <-done:
			return
		case now = <-t.C:
			s.checkMic(now)
			if now.Sub(micAt) < micGone || len(s.mic.out) > 0 {
				continue // it is there, or its words are, waiting after a stall
			}
		case pcm = <-s.mic.out:
			now = time.Now()
			// what waited here is late for them too: the pauses go first
			skip := len(s.mic.out) > micBehind && level(pcm) < quiet
			// gain control and noise suppression run on every captured
			// frame, muted or not, so their state is warm on unmute
			s.apm.process(pcm)
			captured, micAt = true, now
			if skip {
				continue
			}
		}
		s.mu.Lock()
		muted := s.muted
		s.mu.Unlock()
		if captured { // the level runs muted too (the speaking-while-muted check)
			if lv, ok := win.add(pcm, now); ok {
				s.noteLevel(lv, muted)
			}
		}
		if l := s.listening(); l != nil && captured && !muted {
			l.Mine(pcm)
		}
		lvl := 0.0
		if muted {
			pcm = silence
		} else if lvl = level(pcm); lvl > 0.02 && time.Since(lvlAt) > 100*time.Millisecond {
			lvlAt = time.Now()
			s.mu.Lock()
			s.person(s.o.SelfID).SpokeAt = lvlAt
			s.mu.Unlock()
			s.changed()
		}
		pkt, err := enc.encode(pcm, buf)
		if err != nil {
			continue
		}
		s.wmu.Lock()
		send := s.audio
		s.wmu.Unlock()
		if send != nil && send(pkt) == nil {
			s.mu.Lock()
			s.stats.audioOut++
			s.stats.outPeak = max(s.stats.outPeak, lvl)
			s.mu.Unlock()
		}
	}
}

func (s *Session) onTrack(track *webrtc.TrackRemote, recv *webrtc.RTPReceiver) {
	s.logf("huddle: remote %s track ssrc %d codec %s", track.Kind(), track.SSRC(), track.Codec().MimeType)
	s.wmu.Lock()
	done := s.connDone
	s.wmu.Unlock()
	if track.Kind() == webrtc.RTPCodecTypeAudio {
		go s.recvAudio(track, nil, done)
		return
	}
	s.negMu.Lock()
	sid, ok := s.ssrcOf[uint32(track.SSRC())]
	if !ok { // fall back to the transceiver's slot
		s.wmu.Lock()
		pc := s.pc
		s.wmu.Unlock()
		if pc != nil {
			i := 0
			for _, t := range pc.GetTransceivers() {
				if t.Kind() != webrtc.RTPCodecTypeVideo {
					continue
				}
				if t.Receiver() == recv && i < len(s.slots) {
					sid = s.slots[i]
				}
				i++
			}
		}
	}
	s.negMu.Unlock()
	s.mu.Lock()
	src, known := s.sources[sid]
	s.mu.Unlock()
	key := src.AttendeeID
	if !known || key == "" {
		key = "ssrc:" + strconv.FormatUint(uint64(track.SSRC()), 10)
	}
	s.wmu.Lock()
	pc := s.pc
	s.wmu.Unlock()
	v := &videoSink{key: key, ssrc: uint32(track.SSRC()), pc: pc, notify: s.pictured, logf: s.logf}
	s.mu.Lock()
	s.sinks[key] = v
	s.mu.Unlock()
	s.changed()
	go func() {
		v.run(track, done)
		s.mu.Lock()
		if s.sinks[key] == v {
			delete(s.sinks, key)
		}
		s.mu.Unlock()
		s.changed()
	}()
}

// recvAudio plays track. speech says which payload number is Opus now; nil:
// whatever the track's codec says.
func (s *Session) recvAudio(track *webrtc.TrackRemote, speech func(number uint8) bool, done <-chan struct{}) {
	dec, err := newOpusDec()
	if err != nil {
		s.logf("huddle: opus decoder: %v", err)
		return
	}
	var peak float64
	logAt := time.Now()
	v := &voiceIn{play: &s.play, dec: dec, bad: func(err error) {
		if n := opusAborts.Load(); n == 1 || n%500 == 0 {
			s.logf("huddle: %v (%d so far)", err, n)
		}
	}}
	v.voice = func(pcm []int16) {
		if l := s.listening(); l != nil {
			l.Theirs(pcm)
		}
	}
	v.heard = func(pcm []int16, pkt *rtp.Packet) {
		lv := level(pcm)
		peak = max(peak, lv)
		s.mu.Lock()
		s.stats.audioIn++
		audioIn := s.stats.audioIn
		s.stats.audioLost, s.stats.audioSaved = s.stats.audioLost+int64(v.lost), s.stats.audioSaved+int64(v.saved)
		v.lost, v.saved = 0, 0
		s.stats.inLevel = lv
		s.stats.inPeak = max(s.stats.inPeak, lv)
		if lv > .003 {
			s.stats.heardAt = time.Now()
		}
		s.talkLocked(pkt.CSRC, lv, time.Now())
		s.mu.Unlock()
		if debugLog && time.Since(logAt) > 3*time.Second {
			s.logf("huddle: audio in: %d packets, peak level %.3f", audioIn, peak)
			logAt, peak = time.Now(), 0
		}
	}
	for {
		select {
		case <-done:
			return
		default:
		}
		wait := 2 * time.Second
		if len(v.held) > 0 {
			wait = voiceLook
		}
		_ = track.SetReadDeadline(time.Now().Add(wait))
		b := make([]byte, 1500) // voiceIn may keep it
		n, _, err := track.Read(b)
		codec := track.Codec().MimeType
		switch {
		case err == nil:
		case isTimeout(err):
			v.tick(time.Now())
			continue
		case errors.Is(err, webrtc.ErrCodecNotFound): // comfort noise, tones: numbers that weren't described
			codec = ""
		default:
			return
		}
		pkt := &rtp.Packet{}
		if pkt.Unmarshal(b[:n]) == nil {
			v.take(pkt, codec, speech, time.Now())
		}
	}
}

var debugLog = os.Getenv("CLACK_HUDDLE_LOG") != ""

// Stats is a debug summary.
func (s *Session) Stats() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var vids []string
	for k, v := range s.sinks {
		vids = append(vids, fmt.Sprintf("%s: %d pkts %d frames", k, v.packets.Load(), v.decoded.Load()))
	}
	sort.Strings(vids)
	return fmt.Sprintf("audio out %d, in %d (lost %d, level %.3f); video [%s]; camera out %d; share out %d", s.stats.audioOut, s.stats.audioIn,
		s.stats.audioLost, s.stats.inLevel, strings.Join(vids, "; "), s.cam.sent.Load(), s.share.sent())
}

// ---- signaling state ----

func (s *Session) onIndex(ix *indexFrame) {
	if ix == nil {
		return
	}
	s.mu.Lock()
	s.sources = map[uint32]streamDesc{}
	cams, shares := map[string]bool{}, map[string]bool{}
	for _, src := range ix.Sources {
		s.sources[src.StreamID] = src
		att := strings.TrimSuffix(src.AttendeeID, "#content")
		if u := userOfExternal(src.ExternalUserID); u != "" && att != "" {
			s.keyFor(att, u)
		}
		if strings.HasSuffix(src.AttendeeID, "#content") {
			shares[att] = true
		} else {
			cams[att] = true
		}
	}
	for _, p := range s.people {
		p.Camera, p.Sharing = cams[p.AttendeeID], shares[p.AttendeeID]
	}
	s.mu.Unlock()
	s.changed()
	go s.updateVideos()
}

// wantedStreams picks one stream per remote video source: the best layer
// of a screen share, a mid layer of a camera.
func (s *Session) wantedStreams() map[uint32]uint32 { // group -> stream
	s.mu.Lock()
	defer s.mu.Unlock()
	self := s.join.Attendee.AttendeeID
	groups := map[uint32][]streamDesc{}
	for _, src := range s.sources {
		if strings.TrimSuffix(src.AttendeeID, "#content") == self || src.MediaType == mediaAudio {
			continue
		}
		groups[src.GroupID] = append(groups[src.GroupID], src)
	}
	out := map[uint32]uint32{}
	for g, l := range groups {
		sort.Slice(l, func(i, j int) bool { return l[i].MaxBitrateKbps > l[j].MaxBitrateKbps })
		pick := l[0]
		if !strings.HasSuffix(pick.AttendeeID, "#content") {
			for _, c := range l { // cameras: the best layer at or under 900 kbps
				if c.MaxBitrateKbps <= 900 {
					pick = c
					break
				}
			}
		}
		out[g] = pick.StreamID
	}
	return out
}

// updateVideos resubscribes when the set of remote videos changed.
func (s *Session) updateVideos() {
	want := s.wantedStreams()
	s.negMu.Lock()
	if s.slots == nil {
		s.negMu.Unlock()
		return
	}
	s.mu.Lock()
	groupOf := func(sid uint32) (uint32, bool) {
		src, ok := s.sources[sid]
		return src.GroupID, ok
	}
	have := map[uint32]bool{}
	changed := false
	for i := 1; i < len(s.slots); i++ {
		sid := s.slots[i]
		if sid == 0 {
			continue
		}
		g, ok := groupOf(sid)
		if !ok || want[g] == 0 {
			s.slots[i] = 0 // source gone
			changed = true
			continue
		}
		have[g] = true
	}
	for g, sid := range want {
		if have[g] {
			continue
		}
		s.slots = append(s.slots, sid) // a fresh m-section per new source
		changed = true
	}
	s.mu.Unlock()
	s.negMu.Unlock()
	if !changed {
		return
	}
	if err := s.subscribe(false); err != nil {
		s.logf("huddle: video resubscribe: %v", err)
	}
}

func (s *Session) onAudioInfo(info []audioStreamInfo) {
	self := s.join.Attendee.AttendeeID
	s.mu.Lock()
	for _, st := range info {
		// a screen share's content attendee is nobody's tile: Slack's
		// realtimeAttendeeIdPresenceCallback returns early for one
		// (isAttendeeOfTypeContent); yours present means your share
		// started (DefaultContentShareController's contentShareDidStart)
		if att := firstNonEmpty(st.AttendeeID, s.streamAt[st.StreamID]); strings.HasSuffix(att, "#content") {
			owner := strings.TrimSuffix(att, "#content")
			if st.AttendeeID != "" {
				if s.streamAt[st.StreamID] == "" { // SCREENSHARE_START (onPeerVideoTileUpdate / onSelfVideoTileUpdate, isContent)
					s.pushEventLocked("SCREENSHARE_START", firstNonEmpty(userOfExternal(st.ExternalUserID), s.userOf(owner)), "")
				}
				s.streamAt[st.StreamID] = st.AttendeeID
			} else if !st.HasMuted {
				if s.streamAt[st.StreamID] != "" { // SCREENSHARE_STOP (onVideoTileRemoved)
					s.pushEventLocked("SCREENSHARE_STOP", s.userOf(owner), "")
				}
				delete(s.streamAt, st.StreamID)
			}
			if strings.TrimSuffix(att, "#content") == self {
				if st.AttendeeID != "" {
					s.share.present.Store(true)
				} else if !st.HasMuted {
					s.share.present.Store(false)
				}
			}
			continue
		}
		switch {
		case st.AttendeeID != "":
			s.streamAt[st.StreamID] = st.AttendeeID
			k := s.keyFor(st.AttendeeID, userOfExternal(st.ExternalUserID))
			if k == "" {
				continue
			}
			p := s.people[k]
			if !p.InMedia && st.AttendeeID != self { // onPeerJoined: JOIN
				s.pushEventLocked("JOIN", p.UserID, "")
			}
			p.InMedia = true
			if st.HasMuted && !p.Self {
				p.Muted = st.Muted
			}
		case st.HasMuted:
			if uid := s.byAtt[s.streamAt[st.StreamID]]; uid != "" {
				if p := s.people[uid]; p != nil && !p.Self {
					p.Muted = st.Muted
				}
			}
		default: // the stream went away
			att := s.streamAt[st.StreamID]
			delete(s.streamAt, st.StreamID)
			if k := s.byAtt[att]; k != "" {
				if p := s.people[k]; p != nil {
					if p.InMedia && att != self { // onPeerLeft: LEAVE
						s.pushEventLocked("LEAVE", p.UserID, "")
					}
					p.InMedia = false
					if strings.Contains(k, "/") { // a second device left: drop its tile
						delete(s.people, k)
						delete(s.byAtt, att)
						for i, o := range s.order {
							if o == k {
								s.order = append(s.order[:i], s.order[i+1:]...)
								break
							}
						}
					}
				}
			}
		}
	}
	s.mu.Unlock()
	s.changed()
}

// Chime reports volume as -dBFS; the SDK maps -42..-14 dB onto 0..1.
func normVolume(v uint32) float64 {
	db := -float64(v)
	n := 1 - (db-(-14))/(-42-(-14))
	return max(0, min(1, n))
}

func (s *Session) onAudioMeta(states []audioState) {
	now := time.Now()
	s.mu.Lock()
	dirty := false
	for _, st := range states {
		uid := s.byAtt[s.streamAt[st.StreamID]]
		p := s.people[uid]
		if p == nil {
			continue
		}
		if st.HasVolume {
			p.Volume = normVolume(st.Volume)
			if p.Volume > 0.2 {
				p.SpokeAt = now
			}
			dirty = true
		}
		if st.HasMuted && !p.Self {
			p.Muted = st.Muted
			dirty = true
		}
	}
	s.mu.Unlock()
	if dirty {
		s.changed()
	}
}

func (s *Session) onData(m dataMessage) {
	self := s.join.Attendee.AttendeeID
	switch m.Topic {
	case TopicTranscript:
		s.onTranscript(m.Data)
		return
	case TopicData, TopicAwareness, TopicCatchUp:
	default:
		return
	}
	if m.SenderAttendee == self {
		return
	}
	pm, err := DecodePeerMessage(m.Data)
	if err != nil {
		return
	}
	if s.o.OnPeer != nil {
		s.o.OnPeer(PeerEvent{Topic: m.Topic, Message: pm, Kind: pm.Kind(), SenderAttendeeID: m.SenderAttendee, SelfAttendeeID: self})
	}
	if m.Topic == TopicAwareness {
		s.onAwareness(pm, m.SenderAttendee)
		return
	}
	if m.Topic != TopicData {
		return
	}
	s.mu.Lock()
	key := s.byAtt[m.SenderAttendee]
	known := key != ""
	uid := s.userOf(m.SenderAttendee)
	s.mu.Unlock()
	switch {
	case pm.Reacji != nil && pm.Reacji.Emoji != "" && known:
		s.mu.Lock()
		if p := s.people[key]; p != nil {
			p.Reaction, p.ReactedAt = pm.Reacji.Emoji, time.Now()
			s.pushEventLocked("SEND_REACTION", p.UserID, pm.Reacji.Emoji) // onPeerReacji
		}
		s.mu.Unlock()
		s.changed()
	case pm.MuteRequest != nil && pm.MuteRequest.PeerID == self && known:
		s.logf("huddle: %s muted you", uid)
		s.SetMuted(true)
	case pm.KickNotification != nil && pm.KickNotification.KickedUserID == s.o.SelfID && known:
		s.logf("huddle: %s removed you from the huddle", uid)
		go s.Leave()
	}
}

func (s *Session) onTranscript(b []byte) {
	res, status := decodeTranscript(b)
	if status != "" {
		s.logf("huddle: transcription %s", status)
		if s.o.OnTranscription != nil {
			s.o.OnTranscription(status)
		}
	}
	if len(res) == 0 {
		return
	}
	now := time.Now()
	s.mu.Lock()
	if !s.events { // updateTranscriptions keeps nothing while the log is off
		s.mu.Unlock()
		return
	}
	for _, r := range res {
		if r.Text == "" {
			continue
		}
		uid := s.userOf(r.Speaker)
		if uid == "" {
			uid = userOfExternal(r.SpeakerEx)
		}
		s.captionLocked(Caption{ID: r.ResultID, UserID: uid, Text: r.Text, Partial: r.Partial, At: now})
	}
	s.mu.Unlock()
	s.changed()
}

// maxEventLines bounds the event log in memory (Slack keeps the whole
// huddle's; HuddleClosedCaptions shows the last 5 grouped events).
const maxEventLines = 200

// ---- Slack room events ----

// HandleRoomEvent applies a realtime sh_room_join / sh_room_leave /
// sh_room_update (core's "huddle" event: name and raw JSON).
func (s *Session) HandleRoomEvent(name string, raw json.RawMessage) {
	var ev struct {
		User   string   `json:"user"`
		Room   roomJSON `json:"room"`
		Huddle roomJSON `json:"huddle"`
		CallID string   `json:"call_id"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	r := ev.Room
	if r.ID == "" {
		r = ev.Huddle
	}
	id := firstNonEmpty(r.ID, ev.CallID)
	if id != s.join.RoomID {
		return
	}
	s.mu.Lock()
	if r.ThreadRootTS != "" && s.join.ThreadTS == "" {
		s.join.ThreadTS = r.ThreadRootTS
	}
	if r.Name != "" {
		s.join.Name = r.Name
	}
	// HtDl's updateHuddle: a room with its channels and thread root sets
	// the theme as it stands, background_id absent = none (a theme was
	// taken off)
	if len(r.Channels) > 0 && r.ThreadRootTS != "" && r.ThreadRootTS != "0000000000.000000" {
		s.join.Background = r.BackgroundID
	}
	s.setInvites(r.invites())
	if r.Participants != nil {
		in := map[string]bool{}
		for _, u := range r.Participants {
			in[u] = true
			s.person(u)
		}
		keep := s.order[:0]
		for _, u := range s.order {
			if in[u] || s.people[u].Self || s.people[u].InMedia {
				keep = append(keep, u)
			} else {
				delete(s.people, u)
			}
		}
		s.order = keep
	}
	switch name {
	case "sh_room_join":
		if ev.User != "" {
			s.person(ev.User)
			delete(s.invites, ev.User) // Slack clears a joiner's invite status
		}
	case "sh_room_leave":
		if ev.User != "" && ev.User != s.o.SelfID {
			if p := s.people[ev.User]; p != nil && !p.InMedia {
				delete(s.people, ev.User)
				for i, u := range s.order {
					if u == ev.User {
						s.order = append(s.order[:i], s.order[i+1:]...)
						break
					}
				}
			}
		}
	}
	ended := r.HasEnded || r.DateEnd > 0
	s.mu.Unlock()
	s.changed()
	if ended {
		go s.finish(ErrEnded)
	}
}
