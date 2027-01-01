package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// storageSays has drive answer what is asked of SharePoint from now on, and
// returns how many times it was.
func (p *fakePage) storageSays(drive func(ctx context.Context, out any) error) *atomic.Int32 {
	n := new(atomic.Int32)
	p.mu.Lock()
	p.drive = func(ctx context.Context, out any) error { n.Add(1); return drive(ctx, out) }
	p.mu.Unlock()
	return n
}

func answers(raw string) func(context.Context, any) error {
	return func(_ context.Context, out any) error { return json.Unmarshal([]byte(raw), out) }
}

// videosAt is a message with n videos kept at site.
func videosAt(site string, n int) string {
	var fs []string
	for i := range n {
		fs = append(fs, fmt.Sprintf(`{"id":"%d","fileName":"v%d.mp4","fileType":"mp4","fileInfo":{"fileUrl":"%sv%d.mp4"}}`, i, i, site, i))
	}
	return "[" + strings.Join(fs, ",") + "]"
}

const described = `{"size":500,"@content.downloadUrl":"` + content + `","video":{"width":1080,"height":1920,"duration":61000},"thumbnails":[{"large":{"url":"` + look + `"}}]}`

// The files of an organization the viewer has no way into are cards, and its
// site isn't asked for each of them. A network that is out says nothing of them.
func TestInlineOfAnotherOrganization(t *testing.T) {
	inSharePoint(t, nil)
	b, p, dm, ts := withFiles(t, videosAt("https://parceiro.sharepoint.com/sites/x/", 3))
	p.storageSays(answers(`{"noToken":true,"refreshError":"TypeError: Failed to fetch"}`))
	fs := b.filesAt(t, dm, ts)
	b.media(keyOf(b, fs[0].ThumbVideo))
	if f := b.filesAt(t, dm, ts)[0]; !slack.FileIsPlayableVideo(&f) {
		t.Error("with no network the video is a card")
	}
	asked := p.storageSays(answers(`{"noToken":true,"refreshError":"invalid_resource: AADSTS500011: not found in the tenant"}`))
	for range 3 {
		for _, f := range fs {
			b.media(keyOf(b, f.ThumbVideo))
		}
	}
	for _, f := range b.filesAt(t, dm, ts) {
		if f.Mimetype != "" || slack.FileIsPlayableVideo(&f) || f.URLPrivate == "" {
			t.Errorf("%s isn't a card: %+v", f.Name, f)
		}
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the site was asked %d times", n)
	}
	for code, want := range map[string]time.Duration{"interaction_required": storedNot, "": storedNot, "invalid_resource": storedFor} {
		if got := (signInError{code}).lasts(); got != want {
			t.Errorf("%q lasts %v", code, got)
		}
	}
}

// What is learned of each video of a gallery stays when all come at once.
func TestInlineGallery(t *testing.T) {
	inSharePoint(t, map[string][]byte{"mediap.svc.ms": aPNG})
	b, p, dm, ts := withFiles(t, videosAt(docs, 8))
	p.set("/driveItem", described)
	first := b.filesAt(t, dm, ts)
	for range 60 {
		b.sess.World.Change(dm, ts, func(m *slack.Message) { m.Files = append([]slack.File(nil), first...) })
		b.media1.Lock()
		b.storage = nil
		b.media1.Unlock()
		var wg sync.WaitGroup
		for _, f := range first {
			wg.Add(1)
			go func() { defer wg.Done(); b.media(keyOf(b, f.ThumbVideo)) }()
		}
		wg.Wait()
		for _, f := range b.filesAt(t, dm, ts) {
			if f.DurationMS != 61000 {
				t.Fatalf("%s lost what was read of it", f.Name)
			}
		}
	}
}

// SharePoint slow, or asking to slow down, holds no conversation back.
func TestSlowStorage(t *testing.T) {
	inSharePoint(t, nil)
	for name, drive := range map[string]func(context.Context, any) error{
		"hangs": func(ctx context.Context, _ any) error { <-ctx.Done(); return ctx.Err() },
		"429":   answers(`{"results":[{"status":429,"body":null}]}`),
	} {
		t.Run(name, func(t *testing.T) {
			b, p, dm, ts := withFiles(t, videosAt(docs, 8))
			asked := p.storageSays(drive)
			ctx, stop := context.WithCancel(context.Background())
			var wg sync.WaitGroup
			defer wg.Wait()
			defer stop()
			for _, f := range b.filesAt(t, dm, ts) {
				b.media1.Lock()
				in := b.inlined[keyOf(b, f.ThumbVideo)]
				b.media1.Unlock()
				wg.Add(1)
				go func() { defer wg.Done(); b.poster(ctx, in) }()
			}
			for asked.Load() < filesAtOnce {
				time.Sleep(time.Millisecond)
			}
			time.Sleep(20 * time.Millisecond)
			if n := asked.Load(); name == "hangs" && n != filesAtOnce {
				t.Errorf("%d asked at once", n)
			}
			begun := time.Now()
			if _, err := b.remote.messages(context.Background(), b.remote.messagesURL(chatID, "", pageSize)); err != nil || time.Since(begun) > 700*time.Millisecond {
				t.Errorf("the messages took %v: %v", time.Since(begun), err)
			}
		})
	}
}

// A card becomes the video once the viewer may see it, with nothing shown until
// that is known.
func TestInlineComesBack(t *testing.T) {
	inSharePoint(t, map[string][]byte{"mediap.svc.ms": aPNG})
	b, p, dm, ts := withFiles(t, videosAt(docs, 1))
	asked := p.storageSays(answers(`{"results":[{"status":403,"body":null}]}`))
	b.media(keyOf(b, b.filesAt(t, dm, ts)[0].ThumbVideo))
	card := b.filesAt(t, dm, ts)[0]
	read := func() slack.File { // what reading the conversation again does
		return b.inline(dm, ts, []slack.File{{ID: card.ID, Filetype: "mp4", ExternalType: "onedrive", URLPrivate: card.URLPrivate}})[0]
	}
	due := func() {
		b.media1.Lock()
		s := b.storage[card.URLPrivate]
		s.at = time.Now().Add(-s.stands() - time.Second)
		b.media1.Unlock()
	}
	if read(); asked.Load() != 1 {
		t.Error("asked again at once")
	}
	refusals := func(n int) bool {
		b.media1.Lock()
		defer b.media1.Unlock()
		return b.storage[card.URLPrivate].refused == n
	}
	wait := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	due()
	if f := read(); f.Mimetype != "" {
		t.Error("it showed a video before knowing")
	}
	wait("it didn't ask again", func() bool { return refusals(2) })
	if s := (&storedSlot{err: errFileGone, refused: 2}); s.stands() != 2*storedNot {
		t.Errorf("the second refusal stands for %v", s.stands())
	}
	if s := (&storedSlot{err: errFileGone, refused: 90}); s.stands() != time.Hour {
		t.Errorf("the 90th refusal stands for %v", s.stands())
	}
	p.storageSays(answers(`{"results":[{"status":200,"body":` + described + `}]}`))
	due()
	read()
	wait("it stayed a card", func() bool { f := b.filesAt(t, dm, ts)[0]; return slack.FileIsPlayableVideo(&f) && f.OriginalH == 1920 })
}

// A picture Teams has a copy of, with no word of its shape, has the copy's.
func TestInlineShape(t *testing.T) {
	inSharePoint(t, nil)
	var tall bytes.Buffer
	if err := png.Encode(&tall, image.NewGray(image.Rect(0, 0, 90, 160))); err != nil {
		t.Fatal(err)
	}
	b, p, dm, ts := withFiles(t, `[{"id":"1","fileName":"tela.png","fileType":"png","fileInfo":{"fileUrl":"`+docs+`tela.png"},"filePreview":{"previewUrl":"https://eu-api.asm.skype.com/v1/objects/0-eu-d1/views/imgo"}}]`)
	p.mu.Lock()
	p.files = map[string][]byte{"0-eu-d1": tall.Bytes()}
	p.mu.Unlock()
	f := b.filesAt(t, dm, ts)[0]
	if _, _, ok := b.media(keyOf(b, f.Thumb360)); !ok {
		t.Fatal("no picture")
	}
	again := b.inline(dm, ts, []slack.File{{ID: f.ID, Filetype: "png", ExternalType: "onedrive", URLPrivate: f.URLPrivate}})[0]
	for _, f := range []slack.File{b.filesAt(t, dm, ts)[0], again} {
		if f.OriginalW != 90 || f.Thumb720H != 160 {
			t.Errorf("%dx%d", f.OriginalW, f.Thumb720H)
		}
	}
	if p.count("/driveItem") != 0 {
		t.Error("SharePoint was asked for it")
	}
}

// What is kept of files has an end, and it is the oldest that goes.
func TestInlineForgets(t *testing.T) {
	b, _, _ := serveRemote(t)
	show := func(i int, copied string) {
		b.inline("D", fmt.Sprint(i), []slack.File{{ID: "F", Filetype: "png", ExternalType: "onedrive", URLPrivate: fmt.Sprintf("%s%d.png", docs, i), Thumb360: copied}})
	}
	for i := range 50 {
		show(i, "data:image/png;base64,"+strings.Repeat("A", 1<<20))
	}
	held := 0
	for _, in := range b.inlined {
		held += len(in.copied)
	}
	if held > copiedKeep {
		t.Errorf("%d MB of copies", held>>20)
	}
	for i := range inlinedKeep + 10 {
		show(i, "")
	}
	b.learnSize(docs+"2009.png", 3, 4)
	show(5000, "")
	if len(b.inlined) > inlinedKeep || len(b.storage) > storedKeep {
		t.Errorf("%d files and %d answers", len(b.inlined), len(b.storage))
	}
	if f, _, _ := b.storedKnown(docs + "2009.png"); f.W != 3 {
		t.Error("the newest was forgotten")
	}
}

type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The address of a file's content is followed nowhere else, is in no error, and
// a read that brings nothing is given up.
func TestStoredAddress(t *testing.T) {
	was, wait := storage.Transport, storedWait
	t.Cleanup(func() { storage.Transport, storedWait = was, wait })
	b, p, _ := serveRemote(t)
	p.set("/driveItem", described)
	var hosts []string
	storage.Transport = tripper(func(r *http.Request) (*http.Response, error) {
		hosts = append(hosts, r.URL.Host)
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://evil.example/x"}}, Body: http.NoBody, Request: r}, nil
	})
	if _, _, err := b.DocumentFrom(context.Background(), docs+"demo.mp4", 10); !errors.Is(err, errFileGone) {
		t.Errorf("sent elsewhere: %v", err)
	}
	if got := strings.Join(hosts, " "); got != "contoso.sharepoint.com contoso.sharepoint.com" || p.count("/driveItem") != 2 {
		t.Errorf("asked %s, and for %d addresses", got, p.count("/driveItem"))
	}

	storage.Transport = tripper(func(*http.Request) (*http.Response, error) { return nil, errors.New("connection reset") })
	if _, _, err := b.DocumentFrom(context.Background(), docs+"demo.mp4", 0); err == nil || strings.Contains(err.Error(), "tempauth") || strings.Contains(err.Error(), "contoso") {
		t.Errorf("the error: %v", err)
	}

	storage.Transport = tripper(func(r *http.Request) (*http.Response, error) {
		body, w := io.Pipe() // and nothing ever comes
		context.AfterFunc(r.Context(), func() { _ = w.CloseWithError(r.Context().Err()) })
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: body, Request: r}, nil
	})
	// the company's name as the link has it
	body, _, err := b.DocumentFrom(context.Background(), strings.Replace(docs, "contoso", "Contoso", 1)+"demo.mp4", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	storedWait = 30 * time.Millisecond
	done := make(chan error, 1)
	go func() { _, err := body.Read(make([]byte, 1)); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("it read something")
		}
	case <-time.After(5 * time.Second):
		t.Error("a read that brings nothing goes on")
	}
}
