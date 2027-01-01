package teams

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
)

// groupMixer is Teams' side of a group call, for one viewer: it answers their
// lines, tells who is in it, and sends on each seat what they ask for.
// Source 415 is a test video and 628 is the viewer's own camera come back.
type groupMixer struct {
	t      *testing.T
	b      *Bridge
	pc     *webrtc.PeerConnection
	refuse map[int]int // source: times it is refused
	sound  bool        // it takes no video line

	mu     sync.Mutex
	lines  map[string]*webrtc.TrackLocalStaticRTP // by mid
	on     map[string]int                         // mid: source
	camera webrtc.SSRC
	told   []string // what the viewer said they send
	asked  []string
	moved  []int // sources asked for at its other address
	offers int
	placed map[string]any    // the body that placed the call
	calls  map[string]string // our callback addresses, by name
}

const mixerAt = "https://api.flightproxy.teams.microsoft.com/api/v2/ep/mixer/"

func (m *groupMixer) hook(method, u, body string, _ bool) (int, string) {
	switch {
	case u == relayTokens:
		return 200, `{"relay":[{"username":"u","password":"p"}]}`
	case method == "POST" && (u == callService || u == mixerAt+"renegotiate"):
		var o struct {
			Call struct {
				Links map[string]string
				Media struct{ Blob string } `json:"mediaContent"`
			} `json:"callInvitation"`
			Again struct {
				Links map[string]string
				Media struct{ Blob string } `json:"mediaContent"`
			} `json:"mediaNegotiation"`
			Conversation struct{ Roster struct{ RosterUpdate string } } `json:"conversationRequest"`
		}
		if err := json.Unmarshal([]byte(body), &o); err != nil {
			m.t.Error(err)
		}
		m.mu.Lock()
		if o.Conversation.Roster.RosterUpdate != "" {
			m.calls = o.Call.Links
			m.calls["roster"] = o.Conversation.Roster.RosterUpdate
		}
		m.offers++
		m.mu.Unlock()
		if u == callService {
			_ = json.Unmarshal([]byte(body), &m.placed)
			go m.answer(o.Call.Media.Blob, o.Call.Links["acceptance"], "callAcceptance")
		} else {
			go m.answer(o.Again.Media.Blob, o.Again.Links["mediaAnswer"], "mediaAnswer")
		}
		return 200, `{"links":{"leave":"` + mixerAt + `leave"}}`
	case u == mixerAt+"apply", u == mixerAt+"apply2":
		var a struct {
			P struct {
				M struct {
					Mids  []string
					Param string `json:"mediaParameter"`
				} `json:"multiChannelParameter"`
			} `json:"applyChannelParameters"`
		}
		var c struct {
			C struct {
				Info struct {
					Source int `json:"sourceId"`
					Stream int `json:"streamMsid"`
					Fmt    []map[string]any
				} `json:"controlInfo"`
			} `json:"controlVideoStreaming"`
		}
		if json.Unmarshal([]byte(body), &a) != nil || json.Unmarshal([]byte(a.P.M.Param), &c) != nil {
			m.t.Errorf("not a request for video: %s", body)
			return 400, `null`
		}
		mid, source := a.P.M.Mids[0], c.C.Info.Source
		m.mu.Lock()
		defer m.mu.Unlock()
		m.asked = append(m.asked, fmt.Sprintf("%s=%d", mid, source))
		if u == mixerAt+"apply2" {
			if m.moved == nil { // the first time it isn't ready
				m.moved = []int{}
				return 503, `{}`
			}
			m.moved = append(m.moved, source)
		}
		if c.C.Info.Stream != 201+atoi(mid) {
			m.t.Errorf("line %s asked as stream %d", mid, c.C.Info.Stream)
		}
		if m.refuse[source] > 0 {
			m.refuse[source]--
			return 409, `null`
		}
		m.on[mid] = source
		return 200, `null`
	case u == mixerAt+"describe":
		var d struct {
			U struct {
				D struct {
					Descriptions []map[string]any
				} `json:"mediaDescriptions"`
			} `json:"UpdateMediaDescriptions"`
		}
		_ = json.Unmarshal([]byte(body), &d)
		m.mu.Lock()
		for _, x := range d.U.D.Descriptions {
			m.told = append(m.told, fmt.Sprint(x["mid"], " ", x["direction"]))
		}
		m.mu.Unlock()
		return 200, `null`
	case strings.HasPrefix(u, mixerAt):
		return 200, `null`
	}
	return 0, ""
}

func atoi(s string) (n int) { _, _ = fmt.Sscan(s, &n); return n }

func (m *groupMixer) push(at string, body any) {
	raw, _ := json.Marshal(body)
	m.b.callPush(liveEvent{Path: strings.TrimPrefix(at, m.b.lines.base), Body: string(raw)})
}

func (m *groupMixer) answer(offer, at, name string) {
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		m.t.Error(err)
		return
	}
	m.mu.Lock()
	old := m.pc
	m.pc, m.lines, m.on, m.camera = pc, map[string]*webrtc.TrackLocalStaticRTP{}, map[string]int{}, 0
	m.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	shape := callShape{}
	d := readSDP(offer)
	for _, l := range d.media {
		shape = append(shape, shapeLine{kind: l.kind, mid: l.all("mid")[0], label: l.all("label")[0], ours: true, mixer: true})
	}
	plain, err := plainSDP(offer, shape, false)
	if err == nil {
		err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: plain})
	}
	if err != nil {
		m.t.Errorf("%v\n%s", err, offer)
		return
	}
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if t.Kind() == webrtc.RTPCodecTypeVideo {
			m.mu.Lock()
			m.camera = t.SSRC()
			m.mu.Unlock()
		}
		for {
			p, _, err := t.ReadRTP()
			if err != nil {
				return
			}
			if t.Kind() == webrtc.RTPCodecTypeVideo {
				m.send(628, p)
			}
		}
	})
	h264 := webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: videoFormat}
	for _, tr := range pc.GetTransceivers() {
		if tr.Kind() != webrtc.RTPCodecTypeVideo {
			continue
		}
		t, err := webrtc.NewTrackLocalStaticRTP(h264, "v"+tr.Mid(), "mixer")
		if err != nil {
			m.t.Error(err)
			return
		}
		sender, err := pc.AddTrack(t) // on the first line without one
		if err != nil {
			m.t.Error(err)
			return
		}
		go func() { // a picture asked for is the camera's to make
			for {
				if _, _, err := sender.ReadRTCP(); err != nil {
					return
				}
				m.mu.Lock()
				camera := m.camera
				m.mu.Unlock()
				if camera != 0 {
					_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(camera)}})
				}
			}
		}()
		m.mu.Lock()
		m.lines[tr.Mid()] = t
		m.mu.Unlock()
	}
	a, err := pc.CreateAnswer(nil)
	if err != nil {
		m.t.Error(err)
		return
	}
	done := webrtc.GatheringCompletePromise(pc)
	_ = pc.SetLocalDescription(a)
	<-done
	m.push(at, obj{name: obj{"acceptedBy": obj{"id": "8:orgid:ana"}, "mediaContent": obj{"blob": m.dialect(pc.LocalDescription().SDP, d), "fromMixer": true},
		"links": obj{"applyChannelParameters": mixerAt + "apply", "updateMediaDescriptions": mixerAt + "describe", "mediaRenegotiation": mixerAt + "renegotiate"}}})
}

// dialect writes the mixer's answer as Teams does: lines named by their
// place, and the number each has at the mixer.
func (m *groupMixer) dialect(plain string, offer sdpText) string {
	d := readSDP(plain)
	out := append([]string{}, d.session...)
	for i, l := range d.media {
		if m.sound && l.kind == "video" {
			out = append(out, "m=video 0 RTP/SAVP 34", "c=IN IP4 0.0.0.0", "a=inactive")
			continue
		}
		f := strings.Fields(l.head)
		out = append(out, strings.Join(append([]string{f[0], f[1], "RTP/SAVP"}, f[3:]...), " "), fmt.Sprintf("a=x-source-streamid:%d", 201+i), "a=label:"+offer.media[i].all("label")[0])
		out = append(out, l.attrs...)
	}
	return strings.Join(out, "\r\n") + "\r\n"
}

func (m *groupMixer) send(source int, p *rtp.Packet) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for mid, on := range m.on {
		if t := m.lines[mid]; on == source && t != nil {
			_ = t.WriteRTP(p.Clone())
		}
	}
}

// play sends the test video as source 415's camera and 425's screen.
func (m *groupMixer) play(ctx context.Context, clip []byte) {
	var frames [][]byte // whole pictures: one slice each
	for i, n := range bytes.Split(clip, []byte{0, 0, 1}) {
		if i == 0 || len(n) == 0 {
			continue
		}
		n = append([]byte{0, 0, 1}, bytes.TrimRight(n, "\x00")...)
		if last := len(frames) - 1; last >= 0 && !whole(frames[last]) {
			frames[last] = append(frames[last], n...)
		} else {
			frames = append(frames, n)
		}
	}
	pk := rtp.NewPacketizer(1200, 0, 1, &codecs.H264Payloader{}, rtp.NewRandomSequencer(), 90000)
	for i := 0; wait(ctx, time.Second/30); i++ {
		for _, p := range pk.Packetize(frames[i%len(frames)], 90000/30) {
			m.send(415, p)
			m.send(425, p)
		}
	}
}

// whole reports whether an access unit has its picture already.
func whole(au []byte) bool {
	for _, n := range bytes.Split(au, []byte{0, 0, 1}) {
		if len(n) > 0 && (n[0]&31 == 1 || n[0]&31 == 5) {
			return true
		}
	}
	return false
}

func (m *groupMixer) roster(people obj) {
	m.mu.Lock()
	at := m.calls["roster"]
	m.mu.Unlock()
	m.push(at, obj{"type": "Delta", "participants": people})
}

// inCall is someone of the call as the roster has them.
func inCall(name string, audio, camera, screen int) obj {
	dir := func(n int) string {
		if n > 0 {
			return "sendrecv"
		}
		return "recvonly"
	}
	return obj{"state": "active", "details": obj{"displayName": name}, "endpoints": obj{"e": obj{"call": obj{"mediaStreams": []obj{
		{"type": "audio", "label": "main-audio", "direction": "sendrecv", "sourceId": audio},
		{"type": "video", "label": "main-video", "direction": dir(camera), "sourceId": cmp.Or(camera, 900)},
		{"type": "applicationsharing-video", "label": "applicationsharing-video", "direction": dir(screen), "sourceId": cmp.Or(screen, 901)}}}}}}
}

// Several people's cameras and a screen show in a call through the mixer, on
// and off, and the viewer's go out.
func TestGroupVideo(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	clip, err := os.ReadFile("../huddle/testdata/testsrc-320x180.h264")
	if err != nil {
		t.Fatal(err)
	}
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}}
	page.mu.Lock()
	page.hook = m.hook
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	const ch = "GGROUP"
	b.meet("8:orgid:ana", "Ana")
	b.meet("8:orgid:bia", "Bia")
	ana, bia := b.userID("8:orgid:ana"), b.userID("8:orgid:bia")
	b.umu.Lock()
	b.members[ch], b.convs[ch] = []string{demo.SelfID, ana, bia}, "19:g@thread.v2"
	b.umu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.play(ctx, clip)
	s, err := huddle.Join(ctx, huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line: func(string) huddle.Line { return b.newLine(ch) },
		OpenCamera: func(func(string, ...any)) (huddle.Camera, error) {
			if huddle.SelectedCamera() == "other" {
				return huddle.NewTestCamera(192, 108, 15), nil
			}
			return huddle.NewTestCamera(160, 90, 15), nil
		},
		OpenShare: func(huddle.ShareSource, bool, func(string, ...any)) (huddle.ScreenCapture, error) {
			return huddle.NewTestScreen(640, 360, 10, false), nil
		},
		Logf: func(f string, a ...any) { log.Printf(f, a...) }}, ch)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				m.mu.Lock()
				defer m.mu.Unlock()
				t.Fatalf("%s\n%+v\nasked %v\ntold %v", what, s.State(), m.asked, m.told)
			}
		}
	}
	// shows reports a moving picture of width w as user's.
	shows := func(user string, screen bool, w int) func() bool {
		first := uint64(0)
		return func() bool {
			for _, v := range s.State().Videos {
				if v.UserID != user || v.Content != screen {
					continue
				}
				f := s.Frame(v.Key)
				if f.Img == nil {
					continue
				}
				if f.Img.Rect.Dx() != w {
					t.Fatalf("%s's picture is %d wide", user, f.Img.Rect.Dx())
				}
				if first == 0 {
					first = f.Seq
				}
				return f.Seq > first
			}
			return false
		}
	}
	none := func() bool { return len(s.State().Videos) == 0 }
	said := func(want ...string) func() bool {
		return func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return len(m.told) >= len(want) && reflect.DeepEqual(m.told[len(m.told)-len(want):], want)
		}
	}

	until("never connected", func() bool { return s.State().Phase == huddle.Connected })
	until("the mixer waits for a camera that is off", said("1 recvonly"))
	m.roster(obj{"8:orgid:ana": inCall("Ana", 414, 415, 0), "8:orgid:bia": inCall("Bia", 627, 0, 0)})
	until("Ana doesn't show", shows(ana, false, 320))
	s.SetCamera(true)
	until("the camera wasn't told", said("1 sendrecv"))
	m.roster(obj{"8:orgid:bia": inCall("Bia", 627, 628, 0)})
	until("Bia doesn't show", shows(bia, false, 160))
	until("Ana went with it", shows(ana, false, 320))
	huddle.SelectCamera("other")
	t.Cleanup(func() { huddle.SelectCamera("") })
	s.SwitchCamera()
	until("the other camera doesn't show", func() bool {
		f := s.Frame("line:" + bia)
		return f.Img != nil && f.Img.Rect.Dx() == 192
	})
	until("its picture stopped", shows(bia, false, 192))
	// the call goes on at another server: the cameras are asked for there, and
	// don't blink meanwhile
	m.mu.Lock()
	at := strings.Replace(pathOf(m.calls["acceptance"]), "/acceptance", "/mediaAcknowledgement", 1)
	m.mu.Unlock()
	b.callPush(liveEvent{Path: at, Body: `{"mediaAcknowledgement":{"links":{"applyChannelParameters":"` + mixerAt + `apply2"}}}`})
	until("the other server isn't asked for both cameras", func() bool {
		if len(s.State().Videos) != 2 {
			t.Fatal("a picture went meanwhile")
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		return slices.Contains(m.moved, 415) && slices.Contains(m.moved, 628)
	})
	until("Ana's picture stopped", shows(ana, false, 320))
	m.roster(obj{"8:orgid:ana": obj{"state": "active", "endpoints": obj{"e": obj{"endpointState": obj{"isMuted": true}}}}})
	until("muting took Ana's picture", shows(ana, false, 320))

	// Ana leaves her seat to Bia's other camera: never her picture as Bia's
	m.roster(obj{"8:orgid:ana": inCall("Ana", 414, 0, 425)})
	until("Ana's screen doesn't show", shows(ana, true, 320))
	until("Ana's camera stayed", func() bool { return len(s.State().Videos) == 2 })

	// the viewer's screen takes the turn, and Ana's takes it back
	s.StartShare(huddle.ShareSource{ID: "screen:1:0", Name: "Tela"}, false)
	until("the screen wasn't told", said("11 sendonly"))
	if s.State().Share.State != huddle.ShareOn {
		until("not sharing", func() bool { return s.State().Share.State == huddle.ShareOn })
	}
	until("Teams isn't told that the screen is shown", func() bool { return b.lines.doing() == presenting })
	m.roster(obj{"8:orgid:ana": inCall("Ana", 414, 0, 425)})
	time.Sleep(100 * time.Millisecond)
	if s.State().Share.State != huddle.ShareOn {
		t.Error("the screen the viewer took the turn from ended theirs")
	}
	m.roster(obj{"8:orgid:ana": inCall("Ana", 414, 0, 0)})
	m.roster(obj{"8:orgid:ana": inCall("Ana", 414, 0, 425)})
	until("both show their screens", func() bool { return s.State().Share.State == huddle.ShareOff })
	until("the screen's end wasn't told", said("11 recvonly"))
	until("the viewer goes on presenting", func() bool { return b.lines.doing() == inACall })

	s.SetCamera(false)
	until("the camera's end wasn't told", said("1 recvonly"))
	m.roster(obj{"8:orgid:ana": obj{"state": "inactive"}, "8:orgid:bia": inCall("Bia", 627, 0, 0)})
	until("someone's picture stayed", none)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.offers != 1 {
		t.Errorf("%d descriptions for changes that need none", m.offers)
	}
}

// A mixer that turns the video lines down still carries the call, and the
// camera says that it can't go.
func TestGroupWithoutVideo(t *testing.T) {
	b, page, _ := serveRemoteAs(t, true)
	m := &groupMixer{t: t, b: b, refuse: map[int]int{}, sound: true}
	page.mu.Lock()
	page.hook = m.hook
	page.mu.Unlock()
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	const ch = "GGROUP"
	b.meet("8:orgid:ana", "Ana")
	b.meet("8:orgid:bia", "Bia")
	ana, bia := b.userID("8:orgid:ana"), b.userID("8:orgid:bia")
	b.umu.Lock()
	b.members[ch], b.convs[ch] = []string{demo.SelfID, ana, bia}, "19:g@thread.v2"
	b.umu.Unlock()
	s, err := huddle.Join(context.Background(), huddle.Options{Client: roomCaller{}, SelfID: demo.SelfID, Device: huddle.NewToneDevice(440),
		Line:       func(string) huddle.Line { return b.newLine(ch) },
		OpenCamera: func(func(string, ...any)) (huddle.Camera, error) { return huddle.NewTestCamera(160, 90, 15), nil },
		Logf:       func(f string, a ...any) { log.Printf(f, a...) }}, ch)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Leave)
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, s.State())
			}
		}
	}
	until("never connected", func() bool { return s.State().Phase == huddle.Connected })
	s.SetCamera(true)
	until("the camera didn't say", func() bool { return s.State().Camera.State == huddle.CameraFailed })
	if st := s.State(); st.Phase != huddle.Connected || !strings.Contains(st.Camera.Err, errVideoRefused().Error()) {
		t.Errorf("%v, camera %q", st.Phase, st.Camera.Err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.told) > 0 {
		t.Errorf("told of lines that aren't there: %v", m.told)
	}
}

// Who is on a seat keeps it, the small size comes with company, and a stream
// the mixer refuses is asked for again a few times only.
func TestSeats(t *testing.T) {
	now := time.Now()
	seats := []*seat{{mid: "2"}, {mid: "3"}, {mid: "11", screen: true}}
	never := func(string) time.Time { return time.Time{} }
	do := func(refused map[want]refusal, w []want) (out []string) {
		for _, c := range plan(seats, w, refused, now) {
			out = append(out, fmt.Sprint(c.mid, " ", c.who, " ", c.source))
			c.seat.who, c.seat.source, c.seat.small = c.who, c.source, c.small
		}
		return out
	}
	for i, x := range []struct {
		pics map[string]picture
		want string
	}{
		{map[string]picture{"b": {camera: 5}}, "[2 b 5]"},
		{map[string]picture{"a": {camera: 4}, "b": {camera: 5}}, "[3 a 4]"},
		{map[string]picture{"a": {camera: 4}, "b": {camera: 5, screen: 6}}, "[11 b 6]"},
		{map[string]picture{"a": {camera: 7}, "b": {camera: 5}}, "[3 a 7 11  0]"},
		{map[string]picture{"b": {camera: 5}}, "[3  0]"},
		{map[string]picture{"b": {camera: 5}}, "[]"},
	} {
		if got := fmt.Sprint(do(nil, wanted(x.pics, 2, never))); got != x.want {
			t.Errorf("%d: %s, want %s", i, got, x.want)
		}
	}
	three := map[string]picture{"a": {camera: 1}, "b": {camera: 5}, "c": {camera: 3}}
	spoke := func(who string) time.Time { return map[string]time.Time{"c": now, "b": now.Add(-time.Second)}[who] }
	if w := wanted(three, 2, spoke); len(w) != 2 || w[0].who != "c" || w[1].who != "b" {
		t.Errorf("with too many cameras: %v", w)
	}
	x := []want{{"b", 5, false}, {"z", 9, false}}
	for times, asks := range map[int]bool{1: false, seatRetries + 1: false, 0: true} {
		if got := len(do(map[want]refusal{x[1]: {times, now}}, x)) > 0; got != asks {
			t.Errorf("refused %d times just now: asks %v", times, got)
		}
		seats[1].who = ""
	}
}

// What the mixer sends later keeps our lines when it goes on with them, and
// its folded lines are refused.
func TestMixerGoesOn(t *testing.T) {
	s := offered(huddle.Mids{Audio: "0", Camera: "1", Seats: []string{"2"}, Screen: "3"})
	line := func(kind, label, more string) string {
		return "m=" + kind + " 3480 RTP/SAVP 107\r\na=label:" + label + "\r\n" + more
	}
	head := "v=0\r\n" + line("audio", labelAudio, "") + line("video", labelCamera, "")
	if !s.goesOn(head + line("video", labelCamera, "") + line("video", labelScreen, "") + line("x-data", "data", "")) {
		t.Error("the same lines, and one more, are taken for others")
	}
	for what, offer := range map[string]string{
		"fewer":  head,
		"folded": head + line("video", labelCamera, "a=x-multi-stream:8 1 1 1\r\n") + line("video", labelScreen, ""),
		"moved":  head + line("video", labelScreen, "") + line("video", labelCamera, ""),
	} {
		if s.goesOn(offer) {
			t.Errorf("%s lines are taken for ours", what)
		}
	}
	if offered(huddle.Mids{Audio: "0", Camera: "1", Screen: "2"}).goesOn(head + line("video", labelScreen, "")) {
		t.Error("a call to one person is taken for the mixer's")
	}
}
