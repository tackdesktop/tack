package huddle

import (
	"testing"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
)

// The last picture of a screen where nothing moves any more loses its end, and
// nothing comes after it to tell: it is asked for all the same. When that
// doesn't come either, a whole picture is asked for.
func TestTheEndOfTheLastPicture(t *testing.T) {
	const w, h = 64, 48
	enc, err := newPCMEncoder(w, h)
	if err != nil {
		t.Fatal(err)
	}
	f := &CameraFrame{W: w, H: h, Y: make([]byte, w*h), YStride: w, UV: make([]byte, w*h/2), UVStride: w}
	for i := range f.Y {
		f.Y[i] = byte(16 + i%200)
	}
	au, err := enc.Encode(f, true)
	if err != nil {
		t.Fatal(err)
	}
	peer := func() *webrtc.PeerConnection {
		api, err := newAPI(true)
		if err != nil {
			t.Fatal(err)
		}
		pc, err := api.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pc.Close() })
		return pc
	}
	from, to := peer(), peer()
	track := &rawTrack{id: "screen", kind: webrtc.RTPCodecTypeVideo, mime: webrtc.MimeTypeH264}
	out, err := from.AddTrack(track)
	if err != nil {
		t.Fatal(err)
	}
	asked, whole := make(chan uint16, 64), make(chan struct{}, 64)
	go func() {
		for {
			ps, _, err := out.ReadRTCP()
			if err != nil {
				return
			}
			for _, p := range ps {
				switch p := p.(type) {
				case *rtcp.TransportLayerNack:
					asked <- p.Nacks[0].PacketID
				case *rtcp.PictureLossIndication:
					whole <- struct{}{}
				}
			}
		}
	}()
	done, shown := make(chan struct{}), make(chan struct{}, 8)
	defer close(done)
	to.OnTrack(func(r *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		v := &videoSink{ssrc: uint32(r.SSRC()), pc: to, notify: func() { shown <- struct{}{} }, logf: t.Logf}
		v.run(r, done)
	})
	settle := func(a, b *webrtc.PeerConnection, d webrtc.SessionDescription) webrtc.SessionDescription {
		all := webrtc.GatheringCompletePromise(a)
		if err := a.SetLocalDescription(d); err != nil {
			t.Fatal(err)
		}
		<-all
		if err := b.SetRemoteDescription(*a.LocalDescription()); err != nil {
			t.Fatal(err)
		}
		return *a.LocalDescription()
	}
	offer, err := from.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	settle(from, to, offer)
	answer, err := to.CreateAnswer(nil)
	if err != nil {
		t.Fatal(err)
	}
	settle(to, from, answer)

	parts := (&codecs.H264Payloader{}).Payload(1100, au)
	if len(parts) < 3 {
		t.Fatalf("%d packets", len(parts))
	}
	pt := uint8(out.GetParameters().Codecs[0].PayloadType)
	seq, ts := uint16(100), uint32(9000)
	send := func(i int) {
		track.mu.Lock()
		defer track.mu.Unlock()
		_, _ = track.w.WriteRTP(&rtp.Header{Version: 2, PayloadType: pt, SequenceNumber: seq + uint16(i), Timestamp: ts, SSRC: track.ssrc, Marker: i == len(parts)-1}, parts[i])
	}
	wait := func(what string, c <-chan struct{}) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(10 * time.Second):
			t.Fatal(what)
		}
	}
	for end := time.Now().Add(10 * time.Second); from.ConnectionState() != webrtc.PeerConnectionStateConnected || to.ConnectionState() != webrtc.PeerConnectionStateConnected; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never connected")
		}
	}
	for i := range parts {
		send(i)
	}
	wait("a picture that came whole doesn't show", shown)
	seq, ts = seq+uint16(len(parts)), ts+9000
	for len(whole) > 0 {
		<-whole
	}
	for i := range parts[:len(parts)-1] {
		send(i)
	}
	select {
	case n := <-asked:
		if n != seq+uint16(len(parts)-1) {
			t.Errorf("asked for %d, not %d", n, seq+uint16(len(parts)-1))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the last picture wasn't asked for")
	}
	send(len(parts) - 1)
	wait("the last picture doesn't show", shown)
	seq, ts = seq+uint16(len(parts)), ts+9000
	for i := range parts[:len(parts)-1] {
		send(i)
	}
	wait("no whole picture was asked for", whole)
}
