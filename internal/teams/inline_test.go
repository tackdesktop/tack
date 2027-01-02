package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// sharePoint answers what storage asks.
type sharePoint struct {
	mu    sync.Mutex
	asked []string
	files map[string][]byte // a part of the address -> the file
	shut  int               // that many answers are 403
	busy  int               // and that many, 503
}

func (s *sharePoint) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rng := r.Header.Get("Range")
	s.asked = append(s.asked, r.URL.String()+" "+rng)
	res := &http.Response{StatusCode: 404, Header: http.Header{}, Body: http.NoBody, Request: r}
	if len(r.Cookies()) > 0 || r.Header.Get("Authorization") != "" {
		res.StatusCode = 400
		return res, nil
	}
	if s.shut > 0 {
		s.shut--
		res.StatusCode = 403
		return res, nil
	}
	if s.busy > 0 {
		s.busy--
		res.StatusCode = 503
		return res, nil
	}
	for at, data := range s.files {
		if !strings.Contains(r.URL.String(), at) {
			continue
		}
		var off int
		if _, err := fmt.Sscanf(rng, "bytes=%d-", &off); err != nil {
			break
		}
		res.StatusCode = 206
		res.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, len(data)-1, len(data)))
		res.Header.Set("ETag", `"1"`)
		res.Body = io.NopCloser(bytes.NewReader(data[off:]))
	}
	return res, nil
}

func (s *sharePoint) count(what string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, a := range s.asked {
		if strings.Contains(a, what) {
			n++
		}
	}
	return n
}

func inSharePoint(t *testing.T, files map[string][]byte) *sharePoint {
	t.Helper()
	s, was := &sharePoint{files: files}, storage.Transport
	storage.Transport = s
	t.Cleanup(func() { storage.Transport = was })
	return s
}

var (
	aPNG = []byte("\x89PNG\r\n\x1a\nposter")
	aGIF = []byte("GIF89a moves")
	film = bytes.Repeat([]byte("0123456789"), 50)
)

const (
	docs    = "https://contoso.sharepoint.com/sites/time/Docs/"
	content = "https://contoso.sharepoint.com/sites/time/_layouts/15/download.aspx?UniqueId=1&tempauth=x"
	look    = "https://brazilsouth1-mediap.svc.ms/transform/thumbnail?provider=spo&inputFormat=mp4&docid=https%3A%2F%2Fcontoso&width=800&height=800&cb=1"
)

// withFiles is a conversation whose message 1700000009000 has files.
func withFiles(t *testing.T, files string) (b *Bridge, p *fakePage, dm, ts string) {
	t.Helper()
	b, p, _ = serveRemote(t)
	raw, _ := json.Marshal(files)
	p.set("conversations/"+chatID+"/messages", `{"messages":[{"id":"1700000009000","messagetype":"RichText/Html","content":"<p>segue</p>","from":"8:orgid:ana","conversationLink":"https://x/v1/users/ME/conversations/`+chatID+`","properties":{"files":`+string(raw)+`}}]}`)
	dm, _ = b.idOf(chatID)
	if _, err := b.load(dm, true); err != nil {
		t.Fatal(err)
	}
	ts, _ = slackTS("1700000009000")
	return b, p, dm, ts
}

func (b *Bridge) filesAt(t *testing.T, ch, ts string) []slack.File {
	t.Helper()
	m, ok := b.sess.World.Message(ch, ts)
	if !ok {
		t.Fatal("no message")
	}
	return m.Files
}

func keyOf(b *Bridge, at string) string { return strings.TrimPrefix(at, b.base+"img/teams/media/") }

// Pictures and videos attached as documents are in the conversation: what
// SharePoint says of one is read when it is on screen, once.
func TestInlineFiles(t *testing.T) {
	s := inSharePoint(t, map[string][]byte{"mediap.svc.ms": aPNG, "download.aspx": aGIF})
	const ours = "https://eu-api.asm.skype.com/v1/objects/0-eu-d1/views/imgo"
	b, p, dm, ts := withFiles(t, `[{"id":"1","fileName":"tela.PNG","fileType":"PNG","fileInfo":{"fileUrl":"`+docs+`tela.PNG"},"filePreview":{"previewUrl":"`+ours+`","previewWidth":1600,"previewHeight":900}},
		{"id":"2","fileName":"demo.mp4","fileType":"mp4","fileInfo":{"fileUrl":"`+docs+`demo.mp4"}},
		{"id":"3","fileName":"festa.gif","fileType":"","fileInfo":{"fileUrl":"`+docs+`festa.gif"}},
		{"id":"4","fileName":"plano.docx","fileType":"docx","fileInfo":{"fileUrl":"`+docs+`plano.docx"},"filePreview":{"previewUrl":"`+ours+`"}},
		{"id":"5","fileName":"fora.mp4","fileType":"mp4","fileInfo":{"fileUrl":"https://contoso.example/fora.mp4"}}]`)
	p.mu.Lock()
	p.files = map[string][]byte{"0-eu-d1": []byte("teams copy")}
	p.mu.Unlock()
	p.set("/driveItem", `{"size":500,"@content.downloadUrl":"`+content+`","video":{"width":1080,"height":1920,"duration":61000},"thumbnails":[{"large":{"url":"`+look+`"}}]}`)

	fs := b.filesAt(t, dm, ts)
	if len(fs) != 5 {
		t.Fatalf("%d files", len(fs))
	}
	picture, video, gif := fs[0], fs[1], fs[2]
	if !slack.FileIsImage(&picture) || picture.OriginalW != 1600 || picture.Thumb720H != 900 || picture.URLPrivate != docs+"tela.PNG" {
		t.Errorf("the picture: %+v", picture)
	}
	if !slack.FileIsPlayableVideo(&video) || video.MP4 != docs+"demo.mp4" || video.ThumbVideoW != 1280 {
		t.Errorf("the video: %+v", video)
	}
	if !slack.FileIsImage(&gif) || gif.Mimetype != "image/gif" {
		t.Errorf("the GIF: %+v", gif)
	}
	for _, f := range fs[3:] {
		if slack.FileIsImage(&f) || slack.FileIsPlayableVideo(&f) || f.Thumb360 != "" {
			t.Errorf("%s isn't a card", f.Name)
		}
	}
	if p.count("/driveItem") != 0 {
		t.Error("it asked before anybody looked")
	}

	if data, _, ok := b.media(keyOf(b, picture.Thumb360)); !ok || string(data) != "teams copy" || p.count("/driveItem") != 0 {
		t.Errorf("Teams' own copy of the picture: %q %v", data, ok)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if data, kind, ok := b.media(keyOf(b, video.ThumbVideo)); !ok || !bytes.Equal(data, aPNG) || kind != "image/png" {
				t.Errorf("the video's picture: %q %s %v", data, kind, ok)
			}
		}()
	}
	wg.Wait()
	if n := p.count("/driveItem?$expand=thumbnails"); n != 1 {
		t.Errorf("SharePoint was asked %d times", n)
	}
	if s.count("width=1280&height=1280") != 4 {
		t.Errorf("the picture's size: %v", s.asked)
	}
	video = b.filesAt(t, dm, ts)[1]
	if video.OriginalW != 1080 || video.ThumbVideoH != 1920 || video.DurationMS != 61000 || video.Size != 500 {
		t.Errorf("the video, once seen: %+v", video)
	}
	if data, kind, ok := b.media(keyOf(b, gif.Thumb360)); !ok || !bytes.Equal(data, aGIF) || kind != "image/gif" {
		t.Errorf("the GIF doesn't move: %q %s", data, kind)
	}
	// read again, it is as it was learned
	again := b.inline(dm, ts, []slack.File{{ID: video.ID, Filetype: "mp4", ExternalType: "onedrive", URLPrivate: docs + "demo.mp4"}})
	if again[0].OriginalH != 1920 || again[0].DurationMS != 61000 {
		t.Errorf("read again: %+v", again[0])
	}
}

// An iPhone's photo, and a TIFF, are in the conversation by the picture SharePoint makes of them,
// and whole as a JPEG. One it makes none of is a card.
func TestInlineFilesOfTheSystem(t *testing.T) {
	heic := []byte("\x00\x00\x00\x18ftypheic and what isn't a photo")
	s := inSharePoint(t, map[string][]byte{"mediap.svc.ms": aPNG, "download.aspx": heic})
	b, p, dm, ts := withFiles(t, `[{"id":"1","fileName":"IMG_0001.HEIC","fileType":"HEIC","fileInfo":{"fileUrl":"`+docs+`IMG_0001.HEIC"}},
		{"id":"2","fileName":"planta.tif","fileType":"tif","fileInfo":{"fileUrl":"`+docs+`planta.tif"}}]`)
	p.set("/driveItem", `{"size":500,"@content.downloadUrl":"`+content+`","image":{"width":3024,"height":4032},"thumbnails":[{"large":{"url":"`+look+`"}}]}`)
	fs := b.filesAt(t, dm, ts)
	for i, want := range []string{"image/heic", "image/tiff"} {
		if !slack.FileIsImage(&fs[i]) || fs[i].Mimetype != want {
			t.Errorf("%s: %+v", want, fs[i])
		}
	}
	if data, kind, ok := b.media(keyOf(b, fs[0].Thumb360)); !ok || !bytes.Equal(data, aPNG) || kind != "image/png" {
		t.Errorf("it is seen as %q %s %v", data, kind, ok)
	}
	if s.count("download.aspx") != 0 {
		t.Error("the whole of it was read to show it small")
	}
	if f := b.filesAt(t, dm, ts)[0]; f.OriginalW != 3024 || f.Thumb720H != 4032 {
		t.Errorf("once seen: %+v", f)
	}
	// this one isn't a photo inside: what is seen whole is what was seen small
	if data, err := b.Picture(context.Background(), docs+"IMG_0001.HEIC"); err != nil || !bytes.Equal(data, aPNG) {
		t.Errorf("whole, it is %q: %v", data, err)
	}

	p.set("/driveItem", `{"size":500,"@content.downloadUrl":"`+content+`"}`)
	if _, _, ok := b.media(keyOf(b, fs[1].Thumb360)); ok {
		t.Error("there is a picture of one SharePoint has none of")
	}
	if f := b.filesAt(t, dm, ts)[1]; slack.FileIsImage(&f) || f.URLPrivate != docs+"planta.tif" {
		t.Errorf("it isn't a card: %+v", f)
	}
	if f := b.inline(dm, ts, []slack.File{{ID: "F", Filetype: "tif", ExternalType: "onedrive", URLPrivate: docs + "planta.tif"}})[0]; f.Thumb360 != "" {
		t.Error("read again, it is a picture")
	}
	if _, err := b.Picture(context.Background(), docs+"planta.tif"); err == nil {
		t.Error("it opens whole")
	}
}

// A document has its first page in its card, as SharePoint draws it, and nothing of the document
// itself is read for that. One SharePoint can't draw is a card as before, and stays so.
func TestInlineFirstPage(t *testing.T) {
	s := inSharePoint(t, map[string][]byte{"inputFormat=docx": aPNG})
	b, p, dm, ts := withFiles(t, `[{"id":"1","fileName":"Plano.docx","fileType":"docx","fileInfo":{"fileUrl":"`+docs+`Plano.docx"}},`+
		`{"id":"2","fileName":"Trancado.pdf","fileType":"pdf","fileInfo":{"fileUrl":"`+docs+`Trancado.pdf"}},`+
		`{"id":"3","fileName":"Notas.txt","fileType":"txt","fileInfo":{"fileUrl":"`+docs+`Notas.txt"}}]`)
	says := func(kind string) {
		p.set("/driveItem", `{"size":900,"@content.downloadUrl":"`+content+`","thumbnails":[{"large":{"url":"`+strings.Replace(look, "mp4", kind, 1)+`"}}]}`)
	}
	fs := b.filesAt(t, dm, ts)
	for i, want := range []bool{true, true, false} {
		if f := fs[i]; (f.ThumbPDF != "") != want || slack.FileIsImage(&f) || slack.FileIsPlayableVideo(&f) || f.Mimetype != "" || f.Thumb360 != "" {
			t.Errorf("before it is seen: %+v", f)
		}
	}
	if p.count("/driveItem") != 0 {
		t.Error("SharePoint was asked before any was on screen")
	}

	says("docx")
	if data, kind, ok := b.media(keyOf(b, fs[0].ThumbPDF)); !ok || !bytes.Equal(data, aPNG) || kind != "image/png" {
		t.Errorf("the first page is %q %s %v", data, kind, ok)
	}
	if s.count("width=1280&height=1280") != 1 || s.count("download.aspx") != 0 {
		t.Errorf("asked: %q", s.asked)
	}
	if f := b.filesAt(t, dm, ts)[0]; f.ThumbPDF == "" || f.Size != 900 || f.OriginalW != 0 {
		t.Errorf("once seen: %+v", f)
	}

	says("pdf")
	s.busy = 2
	key := keyOf(b, fs[1].ThumbPDF)
	for range 2 {
		if _, _, ok := b.media(key); ok || b.filesAt(t, dm, ts)[1].ThumbPDF == "" {
			t.Fatal("SharePoint too busy for a moment took the page away")
		}
	}
	if _, _, ok := b.media(key); ok {
		t.Error("there is a page of a document that is locked")
	}
	if f := b.filesAt(t, dm, ts)[1]; f.ThumbPDF != "" || f.URLPrivate != docs+"Trancado.pdf" {
		t.Errorf("it isn't a card: %+v", f)
	}
	again := b.inline(dm, ts, []slack.File{{ID: "F", Filetype: "pdf", ExternalType: "onedrive", URLPrivate: docs + "Trancado.pdf"},
		{ID: "G", Filetype: "docx", ExternalType: "onedrive", URLPrivate: docs + "Plano.docx"}})
	if again[0].ThumbPDF != "" || again[1].ThumbPDF == "" {
		t.Errorf("read again: %+v", again)
	}
	if b.showAgain(docs+"Trancado.pdf", storedFile{At: content}); b.filesAt(t, dm, ts)[1].ThumbPDF != "" {
		t.Error("with nothing new, its page is back")
	}
	if b.showAgain(docs+"Trancado.pdf", storedFile{At: content, Poster: look}); b.filesAt(t, dm, ts)[1].ThumbPDF == "" {
		t.Error("once it can be seen, it isn't")
	}
}

// A document the viewer can't open, or with no picture of it, is a card.
func TestInlineFirstPageNone(t *testing.T) {
	inSharePoint(t, nil)
	b, p, dm, ts := withFiles(t, `[{"id":"1","fileName":"a.xlsx","fileType":"xlsx","fileInfo":{"fileUrl":"`+docs+`a.xlsx"}},`+
		`{"id":"2","fileName":"b.pptx","fileType":"pptx","fileInfo":{"fileUrl":"`+docs+`b.pptx"}}]`)
	fs := b.filesAt(t, dm, ts)
	p.set("/driveItem", `{"size":500,"@content.downloadUrl":"`+content+`"}`)
	if _, _, ok := b.media(keyOf(b, fs[0].ThumbPDF)); ok || b.filesAt(t, dm, ts)[0].ThumbPDF != "" {
		t.Error("with no picture of it, it has a first page")
	}
	p.mu.Lock()
	p.hook = func(_, url, _ string, _ bool) (int, string) {
		if strings.Contains(url, "/driveItem") {
			return 403, "null"
		}
		return 0, ""
	}
	p.mu.Unlock()
	if _, _, ok := b.media(keyOf(b, fs[1].ThumbPDF)); ok || b.filesAt(t, dm, ts)[1].ThumbPDF != "" {
		t.Error("one the viewer has no access to has a first page")
	}
}

// A file the viewer can't read is a card, as before; one SharePoint has no
// picture of still plays; and what it says is checked.
func TestInlineFileGone(t *testing.T) {
	inSharePoint(t, nil)
	b, p, dm, ts := withFiles(t, `[{"id":"2","fileName":"demo.mov","fileType":"mov","fileInfo":{"fileUrl":"`+docs+`demo.mov"}}]`)
	status := 503
	answer := func(hook func(method, url, body string, fresh bool) (int, string)) {
		p.mu.Lock()
		p.hook = hook
		p.mu.Unlock()
	}
	answer(func(_, url, _ string, _ bool) (int, string) {
		if strings.Contains(url, "/driveItem") {
			return status, "null"
		}
		return 0, ""
	})
	video := b.filesAt(t, dm, ts)[0]
	key := keyOf(b, video.ThumbVideo)
	if _, _, ok := b.media(key); ok || !slack.FileIsPlayableVideo(&b.filesAt(t, dm, ts)[0]) {
		t.Error("SharePoint out of reach for a moment took the video away")
	}
	status = 403
	if _, _, ok := b.media(key); ok {
		t.Error("a picture of one it can't read")
	}
	if f := b.filesAt(t, dm, ts)[0]; slack.FileIsPlayableVideo(&f) || f.Mimetype != "" || f.URLPrivate != docs+"demo.mov" {
		t.Errorf("it isn't a card: %+v", f)
	}
	if f := b.inline(dm, ts, []slack.File{{ID: "F", Filetype: "mov", ExternalType: "onedrive", URLPrivate: docs + "demo.mov"}})[0]; f.ThumbVideo != "" {
		t.Error("read again, it is a video")
	}

	answer(nil)
	for i, c := range []struct {
		item   string
		fails  bool
		poster string
	}{
		{`{"size":5,"@content.downloadUrl":"` + content + `"}`, false, ""},
		{`{"size":5,"@microsoft.graph.downloadUrl":"` + content + `","thumbnails":[{"large":{"url":"https://evil.example/transform/thumbnail?width=1"}}]}`, false, ""},
		{`{"size":5,"@content.downloadUrl":"https://evil.example/_layouts/15/download.aspx"}`, true, ""},
		{`{"size":5}`, true, ""}, // only to be seen in the browser
	} {
		p.set("/driveItem", c.item)
		s, err := b.stored(context.Background(), fmt.Sprintf("%sn%d.mp4", docs, i), false)
		if (err != nil) != c.fails || s.Poster != c.poster {
			t.Errorf("%s: %+v %v", c.item, s, err)
		}
	}
	for raw, want := range map[string]bool{look: true, "http://a-mediap.svc.ms/transform/thumbnail": false, "https://mediap.svc.ms.evil.example/transform/thumbnail": false, "https://a-mediap.svc.ms/other": false, "": false} {
		if allowedPoster(raw) != want {
			t.Errorf("%s: not %v", raw, want)
		}
	}
}

// What plays is read from where it is, and an address that lapsed is asked
// again.
func TestDocumentFrom(t *testing.T) {
	s := inSharePoint(t, map[string][]byte{"download.aspx": film})
	b, p, _ := serveRemote(t)
	p.set("/driveItem", `{"size":500,"@content.downloadUrl":"`+content+`"}`)
	read := func(off int64) (string, slack.RangeInfo, error) {
		body, info, err := b.DocumentFrom(context.Background(), docs+"demo.mp4", off)
		if err != nil {
			return "", info, err
		}
		defer body.Close()
		data, err := io.ReadAll(body)
		return string(data), info, err
	}
	got, info, err := read(495)
	if err != nil || got != "56789" || !info.Seekable || info.Total != 500 || info.Start != 495 || info.ETag == "" {
		t.Fatalf("%q %+v %v", got, info, err)
	}
	if _, _, err := read(0); err != nil || p.count("/driveItem") != 1 {
		t.Errorf("the second read: %v, asked %d times", err, p.count("/driveItem"))
	}
	s.mu.Lock()
	s.shut = 1
	s.mu.Unlock()
	if got, _, err := read(490); err != nil || len(got) != 10 || p.count("/driveItem") != 2 {
		t.Errorf("once its address lapsed: %q %v, asked %d times", got, err, p.count("/driveItem"))
	}
	s.mu.Lock()
	s.shut = 2
	s.mu.Unlock()
	if _, _, err := read(0); !errors.Is(err, errFileGone) {
		t.Errorf("shut: %v", err)
	}
	s.mu.Lock()
	s.files = nil
	s.mu.Unlock()
	if _, _, err := b.DocumentFrom(context.Background(), "https://contoso.example/x.mp4", 0); !errors.Is(err, errFileGone) {
		t.Errorf("another site: %v", err)
	}
}

// A video in pause isn't given up, as a read that brings nothing is
// (TestStoredAddress).
func TestStoredBody(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r, w := io.Pipe()
	body := &storedBody{r, cancel}
	go func() { _, _ = w.Write([]byte("abc")) }()
	if n, err := body.Read(make([]byte, 3)); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	time.Sleep(20 * time.Millisecond)
	if ctx.Err() != nil {
		t.Error("paused, it was given up")
	}
	_ = body.Close()
	if ctx.Err() == nil {
		t.Error("closed, it goes on")
	}
}

// A recorded meeting plays in the conversation when it is in SharePoint.
func TestRecordingPlays(t *testing.T) {
	m := rawMessage{ID: "1700000900000", MessageType: "RichText/Media_CallRecording", Content: `<URIObject><RecordingStatus status="Success"></RecordingStatus><a href="` + docs + `r.mp4?a=1&amp;b=2">Play</a></URIObject>`}
	b := &Bridge{base: "https://x/"}
	fs := b.inline("D1", "1.0", filesOf(m))
	if len(fs) != 1 || !slack.FileIsPlayableVideo(&fs[0]) || fs[0].URLPrivate != docs+"r.mp4?a=1&b=2" {
		t.Errorf("%+v", fs)
	}
	m.Content = strings.ReplaceAll(m.Content, docs, "https://contoso.example/")
	if fs := filesOf(m); len(fs) != 0 {
		t.Errorf("elsewhere: %+v", fs)
	}
}
