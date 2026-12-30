package teams

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/pion/webrtc/v4"
	"time"

	"github.com/some-du6e/clack/internal/huddle"
)

// pairLine is a call between two sessions here that only see each other
// through Teams' dialect, in the order line.go goes about it.
type pairLine struct {
	other   string // who is at the other end
	calls   bool
	out, in chan [2]string // offer or answer, description
	own     chan chan error
	mu      sync.Mutex
	seen    []string // the other side's descriptions
	again   bool     // look for another way with the next change
}

func (l *pairLine) SetMuted(bool) {}

func (l *pairLine) Renegotiate() error {
	done := make(chan error, 1)
	l.own <- done
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		return errors.New("no answer")
	}
}

func (l *pairLine) Run(ctx context.Context, leg *huddle.Leg) error {
	var shape callShape
	var waiting chan error
	theirs, up := "", false
	if l.calls {
		o, err := leg.Offer(ctx, nil, true, 0)
		if err != nil {
			return err
		}
		shape = offered(leg.Mids())
		o, err = teamsSDP(o, true, shape, "", false)
		if err != nil {
			return err
		}
		l.out <- [2]string{"offer", o}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case waiting = <-l.own:
			make := leg.Reoffer
			l.mu.Lock()
			if l.again {
				make, l.again = leg.Restart, false
			}
			l.mu.Unlock()
			o, err := make(ctx)
			if err == nil {
				o, err = teamsSDP(o, true, shape, theirs, false)
			}
			if err != nil {
				return err
			}
			l.out <- [2]string{"offer", o}
		case m := <-l.in:
			theirs = m[1]
			l.mu.Lock()
			l.seen = append(l.seen, theirs)
			l.mu.Unlock()
			if m[0] == "offer" {
				before := shape
				shape = shapeOf(theirs, true)
				o, err := plainSDP(theirs, shape, false, before...)
				if err != nil {
					return err
				}
				if shape.screenOn(theirs) {
					leg.ScreenTaken()
				}
				if o, err = leg.Accept(ctx, nil, o, shape.mids(), true); err != nil {
					return err
				}
				if o, err = teamsSDP(o, true, shape, theirs, true); err != nil {
					return err
				}
				l.out <- [2]string{"answer", o}
			} else {
				a, err := plainSDP(theirs, shape, true)
				if err != nil {
					return err
				}
				if up {
					err = leg.Reanswered(a)
				} else {
					err = leg.Answer(a)
				}
				if waiting != nil {
					waiting <- err
					waiting = nil
				} else if err != nil {
					return err
				}
			}
			if !up {
				up = true
				leg.Connected()
				leg.People([]huddle.LinePerson{{User: l.other}})
			}
		}
	}
}

type roomCaller struct{}

func (roomCaller) Call(_ context.Context, method string, _ url.Values, out any) error {
	if method != "rooms.join" {
		return errors.New(method)
	}
	raw, _ := json.Marshal(obj{"call": obj{"call_id": "R1", "free_willy": obj{
		"meeting":  obj{"MeetingId": "m", "MediaPlacement": obj{"SignalingUrl": huddle.LineScheme + "x"}},
		"attendee": obj{"AttendeeId": "me", "JoinToken": "line"}}}})
	return json.Unmarshal(raw, out)
}

// The camera and the screen go both ways in a call, on and off, over
// descriptions as Teams writes them.
func TestCallVideo(t *testing.T) {
	ab, ba := make(chan [2]string, 8), make(chan [2]string, 8)
	join := func(self, other string, calls bool, out, in chan [2]string) (*huddle.Session, *pairLine) {
		l := &pairLine{other: other, calls: calls, out: out, in: in, own: make(chan chan error, 2)}
		s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: self, Device: huddle.NewToneDevice(440),
			Line:       func(string) huddle.Line { return l },
			OpenCamera: func(func(string, ...any)) (huddle.Camera, error) { return huddle.NewTestCamera(320, 180, 15), nil },
			OpenShare: func(huddle.ShareSource, bool, func(string, ...any)) (huddle.ScreenCapture, error) {
				return huddle.NewTestScreen(640, 360, 10, false), nil
			},
			Logf: func(f string, a ...any) { log.Printf(self+": "+f, a...) }}, "D1")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Leave)
		return s, l
	}
	a, la := join("UA", "UB", true, ab, ba)
	b, lb := join("UB", "UA", false, ba, ab)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s\na: %+v\nb: %+v", what, a.State(), b.State())
			}
		}
	}
	// watches reports whether s shows user's camera or screen, moving.
	watches := func(s *huddle.Session, user string, screen bool) func() bool {
		first := uint64(0)
		return func() bool {
			for _, v := range s.State().Videos {
				if v.UserID != user || v.Content != screen {
					continue
				}
				f := s.Frame(v.Key)
				if first == 0 {
					first = f.Seq
				}
				return f.Img != nil && f.Seq > first
			}
			return false
		}
	}
	gone := func(s *huddle.Session, user string, screen bool) func() bool {
		return func() bool {
			for _, v := range s.State().Videos {
				if v.UserID == user && v.Content == screen {
					return false
				}
			}
			return true
		}
	}
	wait("never connected", func() bool { return a.State().Phase == huddle.Connected && b.State().Phase == huddle.Connected })
	lb.mu.Lock()
	first := lb.seen[0]
	lb.mu.Unlock()
	if strings.Count(first, "a=inactive") != 2 || !strings.Contains(first, "a=label:applicationsharing-video") || strings.Contains(first, "VP8") || strings.Count(first, "RTP/SAVP 106\r\n") != 2 {
		t.Errorf("the first offer shows video already, or not as Teams has it:\n%s", first)
	}

	for _, want := range []string{" RTP/SAVP 111 97\r\n", "a=rtpmap:97 RED/8000\r\n", "a=fmtp:97 111/111\r\n"} {
		if !strings.Contains(first, want) {
			t.Errorf("the first offer has no %q:\n%s", want, first)
		}
	}

	a.SetCamera(true)
	wait("b doesn't see a's camera", watches(b, "UA", false))
	b.SetCamera(true)
	wait("a doesn't see b's camera", watches(a, "UB", false))
	for _, l := range []*pairLine{la, lb} { // each looks for another way, as after a change of network
		l.mu.Lock()
		l.again = true
		l.mu.Unlock()
		if err := l.Renegotiate(); err != nil {
			t.Fatalf("another way: %v", err)
		}
		wait("b doesn't see a's camera any more", watches(b, "UA", false))
		wait("a doesn't see b's camera any more", watches(a, "UB", false))
	}
	a.StartShare(huddle.ShareSource{ID: "screen:1:0", Name: "Tela"}, false)
	wait("b doesn't see a's screen", watches(b, "UA", true))
	wait("the camera stopped with the screen", watches(b, "UA", false))
	lb.mu.Lock()
	last := lb.seen[len(lb.seen)-1]
	lb.mu.Unlock()
	if k := kinds(false, false, last); strings.Join(k, " ") != "Audio Video ScreenViewer" {
		t.Errorf("b takes the call for %v", k)
	}
	a.StopShare()
	wait("a's screen stayed", gone(b, "UA", true))
	a.SetCamera(false)
	wait("a's camera stayed", gone(b, "UA", false))
	wait("b's camera went with it", watches(a, "UB", false))
	b.StartShare(huddle.ShareSource{ID: "screen:1:0", Name: "Tela"}, false)
	wait("a doesn't see b's screen", watches(a, "UB", true))
	a.StartShare(huddle.ShareSource{ID: "screen:1:0", Name: "Tela"}, false) // takes the turn
	wait("b doesn't see a's screen", watches(b, "UA", true))
	wait("both show their screens", func() bool { return b.State().Share.State == huddle.ShareOff && gone(a, "UB", true)() })
	a.SetCamera(true)
	wait("b doesn't see a's camera again", watches(b, "UA", false))
	la.mu.Lock()
	n := len(la.seen)
	la.mu.Unlock()
	if n < 5 {
		t.Errorf("only %d descriptions came", n)
	}
}

// What a group's mixer or a phone offers besides sound is refused, line by
// line and in place.
// The number for packets that have the ones before them again is taken from
// Teams' description, and only when there would be Opus in them.
func TestRedOf(t *testing.T) {
	for text, want := range map[string]string{
		"m=audio 9 RTP/SAVP 109 111 97 9\r\na=rtpmap:111 OPUS/48000/2\r\na=rtpmap:97 RED/8000\r\n":                   "97",
		"m=audio 9 RTP/SAVP 111 63\r\na=rtpmap:111 opus/48000/2\r\na=rtpmap:63 red/48000/2\r\na=fmtp:63 111/111\r\n": "63",
		"m=audio 9 RTP/SAVP 111 97\r\na=rtpmap:111 opus/48000/2\r\na=rtpmap:97 RED/8000\r\na=fmtp:97 104/104\r\n":    "",
		"m=audio 9 RTP/SAVP 111\r\na=rtpmap:111 opus/48000/2\r\na=rtpmap:97 RED/8000\r\n":                            "",
		"m=audio 9 RTP/SAVP 111 97\r\na=rtpmap:111 opus/48000/2\r\na=rtpmap:97 CN/8000\r\n":                          "",
	} {
		m, ok := readSDP("v=0\r\n" + text).audio()
		if got := m.red(m.opus()); !ok || got != want {
			t.Errorf("%q, not %q, in %q", got, want, text)
		}
		const more = "a=ice-ufrag:u\r\na=ice-pwd:p\r\na=fingerprint:sha-256 AA\r\n"
		plain, err := plainSDP("v=0\r\n"+text+more, callShape{{kind: "audio", mid: "0", ours: true}}, true)
		if has := strings.Contains(plain, "a=rtpmap:"+want+" red/48000/2\r\na=fmtp:"+want+" 111/111\r\n") && strings.Contains(plain, " 111 "+want+"\r\n"); err != nil || want != "" && !has || want == "" && strings.Contains(plain, "red/") {
			t.Errorf("%v, for %q:\n%s", err, text, plain)
		}
	}
}

func TestForeignLines(t *testing.T) {
	const offer = "v=0\r\no=- 1 2 IN IP4 1.2.3.4\r\ns=-\r\nt=0 0\r\na=group:BUNDLE 0 1 2 3\r\n" +
		"m=audio 3480 RTP/SAVP 111\r\na=rtpmap:111 OPUS/48000/2\r\na=mid:0\r\na=ice-ufrag:u\r\na=ice-pwd:p\r\na=fingerprint:sha-256 AA\r\na=sendrecv\r\n" +
		"m=video 3480 RTP/SAVP 107 122\r\na=rtpmap:107 X-H264UC/90000\r\na=rtpmap:122 H264/90000\r\na=fmtp:122 packetization-mode=1;profile-level-id=42C02A\r\na=mid:1\r\na=x-multi-stream:9 1 1 1\r\na=label:main-video\r\n" +
		"m=video 3480 RTP/SAVP 107\r\na=rtpmap:107 X-H264UC/90000\r\na=mid:2\r\na=label:applicationsharing-video\r\n" +
		"m=x-data 3480 RTP/SAVP 127\r\na=mid:3\r\na=label:data\r\n"
	s := shapeOf(offer, true)
	if m := s.mids(); m.Audio != "0" || m.Camera != "" || m.Screen != "" || m.Seats != nil || len(s) != 4 {
		t.Errorf("took %+v of %+v", m, s)
	}
	plain, err := plainSDP(offer, s, false)
	if err != nil || strings.Count(plain, "m=") != 1 {
		t.Fatalf("%v\n%s", err, plain)
	}
	answer, err := teamsSDP(strings.Replace(plain, "a=rtcp-mux", "a=rtcp-mux\r\na=ssrc:7 cname:x", 1), false, s, offer, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"m=video 0 RTP/SAVP 107\r\n", "m=x-data 0 RTP/SAVP 127\r\n", "a=group:BUNDLE 0\r\n"} {
		if !strings.Contains(answer, want) {
			t.Errorf("no %q in\n%s", want, answer)
		}
	}
	if strings.Count(answer, "\r\nm=") != 4 {
		t.Errorf("lines went missing:\n%s", answer)
	}
	// one that is plain enough is taken
	one := strings.Replace(offer, "a=x-multi-stream:9 1 1 1\r\n", "", 1)
	if m := shapeOf(one, true).mids(); m.Camera != "1" || m.Screen != "" {
		t.Errorf("took %+v", m)
	}
	if m := shapeOf(one, false).mids(); m.Camera != "" {
		t.Error("took video from the mixer")
	}
}

// An answer that turns lines down is one the library takes, in a call
// between two as through the mixer.
func TestRefusedLines(t *testing.T) {
	for _, direct := range []bool{true, false} {
		pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		shape := callShape{{mid: "0", kind: "audio", label: labelAudio, ours: true}, {mid: "1", kind: "video", label: labelCamera, ours: true, mixer: !direct}, {mid: "2", kind: "video", label: labelScreen, ours: true, mixer: !direct}}
		_, _ = pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio)
		_, _ = pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
		_, _ = pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
		o, err := pc.CreateOffer(nil)
		if err == nil {
			err = pc.SetLocalDescription(o)
		}
		if err != nil {
			t.Fatal(err)
		}
		theirs := "v=0\r\nm=audio 3480 RTP/SAVP 111\r\na=setup:passive\r\na=ice-ufrag:abcd\r\na=ice-pwd:abcdefghijklmnopqrstuvwx\r\na=fingerprint:sha-256 " +
			strings.TrimSuffix(strings.Repeat("AB:", 32), ":") + "\r\na=rtpmap:111 OPUS/48000/2\r\nm=video 0 RTP/SAVP 34\r\nc=IN IP4 0.0.0.0\r\na=inactive\r\n"
		plain, err := plainSDP(theirs, shape, true)
		if err == nil {
			err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: plain})
		}
		if err != nil {
			t.Errorf("direct %v: %v", direct, err)
		}
		if !shape.refused(theirs, "1") || !shape.refused(theirs, "2") {
			t.Error("a refused line isn't seen as one")
		}
		_ = pc.Close()
	}
}

func TestSessionOf(t *testing.T) {
	for sdp, want := range map[string]string{"v=0\r\no=- 77 3 IN IP4 1.2.3.4\r\ns=-": "77", "o=- 5 1 IN IP4 0.0.0.0": "5", "v=0\r\ns=o=9": "1", "v=0\r\no=x y z": "1", "": "1"} {
		if got := sessionOf(sdp); got != want {
			t.Errorf("%q: %s", sdp, got)
		}
	}
}
