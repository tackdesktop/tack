package teams

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"

	"github.com/some-du6e/clack/internal/huddle"
)

func audioPeer(t *testing.T) (*webrtc.PeerConnection, *webrtc.TrackLocalStaticSample) {
	t.Helper()
	me := &webrtc.MediaEngine{}
	if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, PayloadType: 111}, webrtc.RTPCodecTypeAudio); err != nil {
		t.Fatal(err)
	}
	pc, err := webrtc.NewAPI(webrtc.WithMediaEngine(me)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	tr, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "audio", "x")
	if err == nil {
		_, err = pc.AddTrack(tr)
	}
	if err != nil {
		t.Fatal(err)
	}
	return pc, tr
}

func settle(t *testing.T, pc *webrtc.PeerConnection, d webrtc.SessionDescription, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	done := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(d); err != nil {
		t.Fatal(err)
	}
	<-done
	return pc.LocalDescription().SDP
}

// Two ends that only see each other through Teams' dialect get sound across.
func TestCallDescriptions(t *testing.T) {
	a, sound := audioPeer(t)
	b, _ := audioPeer(t)
	heard := make(chan struct{})
	b.OnTrack(func(tr *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if _, _, err := tr.ReadRTP(); err == nil {
			close(heard)
		}
	})
	d, err := a.CreateOffer(nil)
	offer, err := teamsSDP(settle(t, a, d, err), true, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(offer, " RTP/SAVP 111\r\n") || !strings.Contains(offer, "a=x-ssrc-range:") || strings.Contains(offer, "1755259772 ") {
		t.Errorf("offer:\n%s", offer)
	}
	offer += "m=video 3480 RTP/SAVP 107 99\r\na=mid:video_1\r\na=label:main-video\r\n" // Teams always has one
	plain, err := plainSDP(offer, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: plain}); err != nil {
		t.Fatal(err)
	}
	d, err = b.CreateAnswer(nil)
	answer, err := teamsSDP(settle(t, b, d, err), true, offer)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer, "m=video 0 RTP/SAVP 107\r\n") {
		t.Errorf("the video line wasn't refused:\n%s", answer)
	}
	if plain, err = plainSDP(answer, "0"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: plain}); err != nil {
		t.Fatal(err)
	}
	limit := time.After(15 * time.Second)
	for {
		select {
		case <-heard:
			return
		case <-limit:
			t.Fatal("no sound across")
		case <-time.After(20 * time.Millisecond):
			_ = sound.WriteSample(media.Sample{Data: []byte{0xf8, 0xff, 0xfe}, Duration: 20 * time.Millisecond})
		}
	}
}

func TestCallAddresses(t *testing.T) {
	for raw, want := range map[string]bool{
		callService: true,
		"https://api-amer.flightproxy.teams.microsoft.com/api/v2/ep/x/y":       true,
		"https://api.flightproxy.teams.microsoft.com/other":                    false,
		"https://api.flightproxy.teams.microsoft.com.evil.example/api/v2/ep/x": false,
		"http://api.flightproxy.teams.microsoft.com/api/v2/ep/x":               false,
		"https://cc-brso-01.cc.skype.com/cc/v1/x":                              false,
	} {
		if allowedCall("POST", raw) != want {
			t.Errorf("%s: want %v", raw, want)
		}
	}
	if got := callRoute("https://cc-brso-01.cc.skype.com/cc/v1/x?y=1"); got != "https://api.flightproxy.teams.microsoft.com/api/v2/ep/cc-brso-01.cc.skype.com/cc/v1/x?y=1" {
		t.Error(got)
	}
	if got := callRoute("https://skype.com.evil.example/x"); allowedCall("POST", got) {
		t.Errorf("%s got through", got)
	}
}

func TestJoinAnswersARoom(t *testing.T) {
	b, _, call := serveRemoteAs(t, true)
	dm := b.byConv[chatID]
	opened := make(chan string, 4)
	b.OpenCall = func(u string) { opened <- u }
	if r := call("rooms.join", "channel_id", dm); r["ok"] == true { // the socket isn't up
		t.Fatal(r)
	}
	<-opened
	b.rung(`{"channel":"endpoint","endpointId":"e1","trouterUri":"https://x.trouter.teams.microsoft.com:3443/v4/f/abc//unifiedPresenceService"}`)
	if b.lines.base != "https://x.trouter.teams.microsoft.com:3443/v4/f/abc/" {
		t.Fatal(b.lines.base)
	}
	r := call("rooms.join", "channel_id", dm)
	raw, _ := json.Marshal(r)
	if r["ok"] != true || !strings.Contains(string(raw), huddle.LineScheme+dm) {
		t.Fatalf("%s", raw)
	}
	l := b.Line(dm).(*line)
	if err := l.open(); err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(l.callback("call", "acceptance"), b.lines.base)
	reply, mine := b.callPush(liveEvent{Channel: "callback", Path: path, Body: "{}"})
	if !mine || !strings.Contains(reply, "mediaRenegotiation") {
		t.Errorf("%q %v", reply, mine)
	}
	if e := <-l.events; e.scope != "call" || e.name != "acceptance" {
		t.Errorf("%+v", e)
	}
	l.close()
	if _, mine := b.callPush(liveEvent{Path: path}); !mine || len(l.events) != 0 {
		t.Error("an ended call still gets events")
	}
	if to, conv := l.others(); len(to) != 1 || conv != chatID || to[0]["id"] == b.tenant.Self {
		t.Errorf("%v %q", to, conv)
	}
}
