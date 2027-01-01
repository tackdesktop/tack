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
}

// age has all that was learned of files be by older.
func (b *Bridge) age(by time.Duration) {
	b.media1.Lock()
	defer b.media1.Unlock()
	for _, s := range b.storage {
		s.at = s.at.Add(-by)
	}
	for _, st := range b.sites {
		st.at, st.until = st.at.Add(-by), st.until.Add(-by)
	}
}

// A sign-in that gives nothing may be the viewer's session, or a network that
// answers for everybody: the files wait, and only once Teams answers and their
// site still doesn't are they cards.
func TestInlineSessionGone(t *testing.T) {
	inSharePoint(t, map[string][]byte{"mediap.svc.ms": aPNG})
	for _, said := range []string{"", "interaction_required: all refresh tokens expired", "Teams web renews its tokens itself", "SyntaxError: Unexpected token '<'", "other_account: another", "server_error: AADSTS90033", "invalid_grant: AADSTS50173"} {
		b, p, dm, ts := withFiles(t, videosAt(docs, 2))
		refused := answers(fmt.Sprintf(`{"noToken":true,"refreshError":%q}`, said))
		asked := p.storageSays(refused)
		look := func() (video bool) {
			for _, f := range b.filesAt(t, dm, ts) {
				if f.ThumbVideo != "" {
					b.media(keyOf(b, f.ThumbVideo))
				}
			}
			f := b.filesAt(t, dm, ts)[0]
			return slack.FileIsPlayableVideo(&f)
		}
		if !look() || !look() || asked.Load() != 1 {
			t.Errorf("%q: a card at once, or asked %d times", said, asked.Load())
		}
		b.age(time.Hour)
		b.remote.answered.Store(0)
		if !look() || asked.Load() != 2 {
			t.Errorf("%q: with Teams out too, a card, or asked %d times", said, asked.Load())
		}
		b.age(time.Hour)
		b.remote.answered.Store(time.Now().UnixNano())
		if look() || asked.Load() != 3 {
			t.Errorf("%q: with Teams answering, no card, or asked %d times", said, asked.Load())
		}
		// and once it lets in, both come back, wherever they are
		p.storageSays(answers(`{"results":[{"status":200,"body":` + described + `}]}`))
		if b.reconsider(context.Background()); len(b.cardsDue(10)) != 0 {
			t.Errorf("%q: asked before its time", said)
		}
		b.age(time.Hour)
		b.reconsider(context.Background())
		eventually(t, said+": they stayed cards", func() bool {
			fs := b.filesAt(t, dm, ts)
			return slack.FileIsPlayableVideo(&fs[0]) && slack.FileIsPlayableVideo(&fs[1]) && fs[1].OriginalH == 1920
		})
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

// A card becomes the video once the viewer may see it, in every message that has
// it, with nothing shown until that is known.
func TestInlineComesBack(t *testing.T) {
	inSharePoint(t, map[string][]byte{"mediap.svc.ms": aPNG})
	b, p, dm, ts := withFiles(t, videosAt(docs, 1))
	asked := p.storageSays(answers(`{"results":[{"status":403,"body":null}]}`))
	card := b.filesAt(t, dm, ts)[0]
	const other = "1700000008.000000"
	same := func() []slack.File {
		return b.inline(dm, other, []slack.File{{ID: "FB", Name: "v0.mp4", Title: "v0.mp4", Filetype: "mp4", Mode: "external", IsExternal: true, ExternalType: "onedrive", URLPrivate: card.URLPrivate}})
	}
	b.sess.World.Merge(dm, []slack.Message{{Type: "message", TS: other, User: "UANA", Text: "o mesmo", Files: same()}}, nil)
	b.media(keyOf(b, card.ThumbVideo))
	b.media(keyOf(b, b.filesAt(t, dm, other)[0].ThumbVideo))
	videos := func() (n int) {
		for _, at := range []string{ts, other} {
			if f := b.filesAt(t, dm, at)[0]; slack.FileIsPlayableVideo(&f) {
				n++
			}
		}
		return n
	}
	if videos() != 0 || asked.Load() != 1 {
		t.Fatalf("%d videos, asked %d times", videos(), asked.Load())
	}
	slot := func() storedSlot {
		b.media1.Lock()
		defer b.media1.Unlock()
		return *b.storage[card.URLPrivate]
	}
	if b.reconsider(context.Background()); asked.Load() != 1 {
		t.Error("asked again at once")
	}
	b.age(storedNot + time.Second)
	b.reconsider(context.Background())
	eventually(t, "it didn't ask again", func() bool { return slot().refused == 2 })
	if f := same()[0]; f.Mimetype != "" || videos() != 0 {
		t.Error("a video before knowing")
	}
	if s := slot(); s.stands() != 2*storedNot {
		t.Errorf("the second refusal stands for %v", s.stands())
	}
	if s := (&storedSlot{err: errFileGone, refused: 90}); s.stands() != time.Hour {
		t.Errorf("the 90th refusal stands for %v", s.stands())
	}
	// in trouble, it waits its turn again
	asked = p.storageSays(answers(`{"results":[{"status":503,"body":null}]}`))
	b.age(time.Hour)
	for range 20 {
		b.reconsider(context.Background())
		time.Sleep(time.Millisecond)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("asked %d times of a service in trouble", n)
	}
	p.storageSays(answers(`{"results":[{"status":200,"body":` + described + `}]}`))
	b.age(time.Hour)
	eventually(t, "they stayed cards", func() bool { b.reconsider(context.Background()); return videos() == 2 })
}

// The picture of a video the player is opening waits no longer than others do.
func TestPosterWait(t *testing.T) {
	inSharePoint(t, nil)
	b, p, _, _ := withFiles(t, videosAt(docs, 1))
	stop := make(chan struct{})
	asked := p.storageSays(func(context.Context, any) error { <-stop; return errors.New("x") })
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); _, _ = b.stored(context.Background(), docs+"v0.mp4", false) }()
	eventually(t, "nobody asked", func() bool { return asked.Load() == 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	begun := time.Now()
	if _, err := b.stored(ctx, docs+"v0.mp4", false); !errors.Is(err, context.DeadlineExceeded) || time.Since(begun) > 2*time.Second {
		t.Errorf("%v after %v", err, time.Since(begun))
	}
	close(stop)
	wg.Wait()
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
	onScreen := slackID("", "stored:D1000F"+docs+"1000.png")
	b.media(onScreen)
	for i := range inlinedKeep / 2 {
		show(5000+i, "")
	}
	b.learnSize(docs+"2009.png", 3, 4)
	if len(b.inlined) > inlinedKeep || len(b.storage) > storedKeep {
		t.Errorf("%d files and %d answers", len(b.inlined), len(b.storage))
	}
	if f, _, _ := b.storedKnown(docs + "2009.png"); f.W != 3 {
		t.Error("the newest was forgotten")
	}
	if _, ok := b.inlined[onScreen]; !ok {
		t.Error("one that was looked at was forgotten")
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

// A picture seen by Teams' own copy stays one when its download is refused.
func TestInlinePictureStays(t *testing.T) {
	inSharePoint(t, nil)
	const ours = "https://eu-api.asm.skype.com/v1/objects/0-eu-d1/views/imgo"
	for kind, stays := range map[string]bool{"png": true, "gif": false} { // a GIF moves only in its own file
		b, p, dm, ts := withFiles(t, `[{"id":"1","fileName":"tela.`+kind+`","fileType":"`+kind+`","fileInfo":{"fileUrl":"https://parceiro.sharepoint.com/x/tela.`+kind+`"},"filePreview":{"previewUrl":"`+ours+`","previewWidth":1600,"previewHeight":900}}]`)
		p.mu.Lock()
		p.files = map[string][]byte{"0-eu-d1": aPNG}
		p.mu.Unlock()
		p.storageSays(answers(`{"noToken":true,"refreshError":"invalid_resource: AADSTS500011"}`))
		f := b.filesAt(t, dm, ts)[0]
		if _, _, err := b.DocumentFrom(context.Background(), f.URLPrivate, 0); err == nil {
			t.Fatal("it was let in")
		}
		conv, _ := b.convOf(dm)
		pg, err := b.remote.messages(b.ctx, b.remote.messagesURL(conv, "", 20))
		if err != nil {
			t.Fatal(err)
		}
		if err := b.sync(dm, pg.messages); err != nil {
			t.Fatal(err)
		}
		f = b.filesAt(t, dm, ts)[0]
		if slack.FileIsImage(&f) != stays {
			t.Errorf("%s: a picture still: %v", kind, !stays)
		}
		if _, _, ok := b.media(keyOf(b, f.Thumb360)); stays && !ok {
			t.Error("its picture is gone")
		}
	}
}

// One whose copy Teams lost too becomes a card once, and doesn't come and go at
// each reading of the conversation; with Teams in trouble it waits.
func TestInlineNoCopyEither(t *testing.T) {
	inSharePoint(t, nil)
	const ours = "https://eu-api.asm.skype.com/v1/objects/0-eu-d1/views/imgo"
	b, p, dm, ts := withFiles(t, `[{"id":"1","fileName":"tela.png","fileType":"png","fileInfo":{"fileUrl":"https://parceiro.sharepoint.com/x/tela.png"},"filePreview":{"previewUrl":"`+ours+`","previewWidth":1600,"previewHeight":900}}]`)
	p.storageSays(answers(`{"noToken":true,"refreshError":"invalid_resource: AADSTS500011"}`))
	at := keyOf(b, b.filesAt(t, dm, ts)[0].Thumb360)
	picture := func() bool { f := b.filesAt(t, dm, ts)[0]; return slack.FileIsImage(&f) }
	conv, _ := b.convOf(dm)
	read := func() (changes int) { // as the open conversation is, every 20 s
		t.Helper()
		was := picture()
		for range 10 {
			if picture() {
				b.media(at)
			}
			for range 2 {
				if now := picture(); now != was {
					changes, was = changes+1, now
				}
				pg, err := b.remote.messages(b.ctx, b.remote.messagesURL(conv, "", 20))
				if err != nil {
					t.Fatal(err)
				}
				if err := b.sync(dm, pg.messages); err != nil {
					t.Fatal(err)
				}
			}
		}
		return changes
	}
	p.mu.Lock()
	p.copies = 503
	p.mu.Unlock()
	if n := read(); n != 0 || !picture() {
		t.Errorf("with Teams in trouble it changed %d times, and is a picture: %v", n, picture())
	}
	p.mu.Lock()
	p.copies = 404
	p.mu.Unlock()
	if n := read(); n != 1 || picture() {
		t.Errorf("it changed %d times, and is a picture: %v", n, picture())
	}
}
