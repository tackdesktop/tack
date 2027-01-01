package teams

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// filmed is an MP4's index with size bytes after it.
func filmed(d time.Duration, w, h, size int) []byte {
	box := func(kind string, in ...byte) []byte {
		b := binary.BigEndian.AppendUint32(nil, uint32(8+len(in)))
		return append(append(b, kind...), in...)
	}
	mvhd := make([]byte, 100)
	binary.BigEndian.PutUint32(mvhd[12:], 1000)
	binary.BigEndian.PutUint32(mvhd[16:], uint32(d.Milliseconds()))
	tkhd := make([]byte, 84)
	binary.BigEndian.PutUint32(tkhd[76:], uint32(w)<<16)
	binary.BigEndian.PutUint32(tkhd[80:], uint32(h)<<16)
	film := make([]byte, size)
	for i := range film {
		film[i] = byte(i * 7)
	}
	return slices.Concat(box("ftyp", []byte("isom\x00\x00\x00\x00")...), box("moov", slices.Concat(box("mvhd", mvhd...), box("trak", box("tkhd", tkhd...)...))...), box("mdat", film...))
}

// A clip goes to the service that keeps clips, a piece at a time, each one again while
// the service can't, and in the message as Teams' own; until the service has made it, it
// plays from here.
func TestClipSent(t *testing.T) {
	old := clipWait
	clipWait = func(int) time.Duration { return time.Millisecond }
	t.Cleanup(func() { clipWait = old })
	b, p, _ := serveRemoteAs(t, true)
	dm, _ := b.idOf(chatID)
	b.remote.media = "https://eu-prod.asyncgw.teams.microsoft.com/v1"
	data := filmed(65*time.Second, 1280, 720, 2*clipSent+500)
	vclip.KeepPoster(data, image.NewRGBA(image.Rect(0, 0, 64, 36)))

	var calls []string
	var got, still []byte
	bad := 2 // the first answers to the second piece
	p.mu.Lock()
	p.media = func(method, at string, h map[string]string, body []byte) (int, string) {
		calls = append(calls, method+" "+at[strings.Index(at, "/v1/objects/")+len("/v1/objects/"):])
		switch {
		case method == "POST":
			var m struct {
				Type, SharingMode string
				Permissions       map[string][]string
			}
			if err := json.Unmarshal(body, &m); err != nil || m.Type != "sharing/videototranscode" || len(m.Permissions) != 1 || !strings.HasPrefix(at, "https://") {
				t.Errorf("%v: %s, to %s", err, body, at)
			}
			for conv, may := range m.Permissions {
				if !strings.HasPrefix(conv, "19:") || !slices.Equal(may, []string{"read"}) {
					t.Errorf("%s may %v", conv, may)
				}
			}
			return 201, `{"id":"0-eu-d9-novo"}`
		case strings.HasSuffix(at, "/thumbnail"):
			still = body
			return 201, ""
		}
		want := "bytes " + strconv.Itoa(len(got)) + "-" + strconv.Itoa(len(got)+len(body)-1) + "/" + strconv.Itoa(len(data))
		if h["Content-Range"] != want || h["X-AMS-Resumable-Upload-Supported"] != "true" {
			t.Errorf("a piece says %v, not %q", h, want)
		}
		if b.live.sends(chatID) {
			t.Error("what comes waits for the clip")
		}
		if len(got) > 0 && bad > 0 {
			bad--
			return []int{503, 429}[bad], ""
		}
		got = append(got, body...)
		return 201, ""
	}
	sent := ""
	p.hook = func(method, url, body string, _ bool) (int, string) {
		if method == "POST" && strings.HasSuffix(url, "/messages") {
			sent = body
			return 201, `{"OriginalArrivalTime":1785753000123}`
		}
		return 0, ""
	}
	p.mu.Unlock()
	ts, stored, err := b.Share(dm, slack.Message{Text: "olha"}, []demo.Upload{{Name: "Video - 2027-01-01.mp4", Subtype: vclip.VideoSubtype, Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) || len(still) == 0 || !bytes.HasPrefix(still, []byte{0xff, 0xd8}) {
		t.Errorf("%d bytes of %d arrived, and %d of its picture", len(got), len(data), len(still))
	}
	if want := "POST |PUT 0-eu-d9-novo/content/thumbnail|PUT 0-eu-d9-novo/content/original"; !strings.HasPrefix(strings.Join(calls, "|"), want) || len(calls) != 7 {
		t.Errorf("it asked %q", calls)
	}
	var m struct {
		Content string
		Refs    []string `json:"amsreferences"`
	}
	if err := json.Unmarshal([]byte(sent), &m); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"olha", `itemtype="http://schema.skype.com/AMSVideo"`, `data-duration="PT1M5S"`, `width="1280" height="720"`, `/v1/objects/0-eu-d9-novo/views/video"`} {
		if !strings.Contains(m.Content, want) {
			t.Errorf("no %s in %s", want, m.Content)
		}
	}
	if !slices.Equal(m.Refs, []string{"0-eu-d9-novo"}) {
		t.Errorf("it names %q", m.Refs)
	}
	if ts == "" || len(stored) != 1 || stored[0].Subtype != "slack_video" || stored[0].DurationMS != 65000 || stored[0].OriginalW != 1280 {
		t.Fatalf("here it is %q, %+v", ts, stored)
	}

	// sent again, it isn't put there again
	if n := len(calls); true {
		if _, err := b.sendClip(context.Background(), chatID, demo.Upload{Data: slices.Clone(data)}); err != nil || len(calls) != n {
			t.Errorf("again: %v, %d more calls", err, len(calls)-n)
		}
	}

	// it plays, and shows, before the service has it
	rc, info, err := b.DocumentFrom(context.Background(), stored[0].MP4, 10)
	if err != nil {
		t.Fatal(err)
	}
	if rest, _ := io.ReadAll(rc); !bytes.Equal(rest, data[10:]) || info.Total != int64(len(data)) {
		t.Errorf("%d bytes play", len(rest))
	}
	key := stored[0].ThumbVideo[strings.LastIndex(stored[0].ThumbVideo, "/")+1:]
	if pic, kind, ok := b.media(key); !ok || kind != "image/jpeg" || !bytes.Equal(pic, still) {
		t.Errorf("its picture: %v, %s, %d bytes", ok, kind, len(pic))
	}
}

// Where the service doesn't take it, it goes as any file: once, and nothing is lost.
func TestClipAsDocument(t *testing.T) {
	old := clipWait
	clipWait = func(int) time.Duration { return time.Millisecond }
	t.Cleanup(func() { clipWait = old })
	b, p, _ := serveRemoteAs(t, true)
	b.remote.media = "https://eu-prod.asyncgw.teams.microsoft.com/v1"
	n := 0
	p.mu.Lock()
	p.media = func(string, string, map[string]string, []byte) (int, string) { n++; return 403, "" }
	p.mu.Unlock()
	f := demo.Upload{Name: "Video.mp4", Subtype: vclip.VideoSubtype, Data: filmed(3*time.Second, 640, 360, 100)}
	if _, err := b.sendClip(context.Background(), chatID, f); err == nil || n != 1 {
		t.Errorf("refused, it says %v after %d tries", err, n)
	}
	p.mu.Lock()
	n = 0
	p.media = func(string, string, map[string]string, []byte) (int, string) { n++; return 500, "" }
	p.mu.Unlock()
	if _, err := b.sendClip(context.Background(), chatID, f); err == nil || n != clipTries {
		t.Errorf("failing, it says %v after %d tries", err, n)
	}
	if _, err := b.sendClip(context.Background(), chatID, demo.Upload{Data: []byte("nada")}); err == nil {
		t.Error("what isn't a clip goes as one")
	}
}

func TestClipWords(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "1S", 900 * time.Millisecond: "1S", 59 * time.Second: "59S", 60 * time.Second: "1M0S", 299600 * time.Millisecond: "5M0S"} {
		if got := clipTime(d); got != want || playsFor("PT"+got) == 0 {
			t.Errorf("%v is %q, not %q", d, got, want)
		}
	}
	if got := clipRefs(`<p>a</p><video src="https://x/v1/objects/0-a/views/video" itemtype="` + clipType + `"></video><video src="https://x/v1/objects/0-b/views/video"></video><img src="https://x/v1/objects/0-c/views/imgo">`); !slices.Equal(got, []string{"0-a"}) {
		t.Errorf("the message names %q", got)
	}
	if got, _ := json.Marshal(clipRefs("")); string(got) != "[]" {
		t.Errorf("none is %s", got)
	}
}

// sends is whether pushes for conv wait.
func (l *live) sends(conv string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sending[conv] > 0
}
