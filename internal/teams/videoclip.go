package teams

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"html"
	"log"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/demo"
)

// A video clip recorded here goes as one recorded in Teams' composer does: to the service
// that keeps those, in pieces, which makes what every device of whoever gets it plays, and
// in the message as a <video>. Where that service doesn't take it, it goes as a document.

const (
	clipSent  = 2 << 20 // a piece; the service takes 1 MiB or more
	clipTries = 5
)

var objectID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,200}$`)

// clipWait is the pause before a piece's try n, from the second on.
var clipWait = func(n int) time.Duration { return time.Second << (n - 1) }

// sendClip gives f to the service, for conv to read, and returns how the message has it.
func (b *Bridge) sendClip(ctx context.Context, conv string, f demo.Upload) (string, error) {
	d, w, h, ok := vclip.Shape(f.Data)
	if !ok {
		return "", errors.New("teams: não deu para ler o clipe")
	}
	poster := vclip.Poster(f.Data)
	src := b.clipAlready(conv, f.Data)
	if src == "" {
		var err error
		if src, err = b.remote.putClip(ctx, conv, f.Data, poster); err != nil {
			return "", err
		}
		b.keepClip(src, &sentClip{conv: conv, data: f.Data, poster: poster})
	}
	return `<video src="` + html.EscapeString(src) + `" itemscope="" itemtype="` + clipType + `" data-duration="PT` + clipTime(d) + `" width="` + strconv.Itoa(w) + `" height="` + strconv.Itoa(h) + `">` +
		say("Video clip", "Clipe de vídeo") + `</video>`, nil
}

// clipTime is d as an ISO 8601 length has it, in whole seconds: 1M5S.
func clipTime(d time.Duration) string {
	s := max(1, int(math.Round(d.Seconds())))
	if s >= 60 {
		return strconv.Itoa(s/60) + "M" + strconv.Itoa(s%60) + "S"
	}
	return strconv.Itoa(s) + "S"
}

// putClip makes the service's object of a clip, and is its address.
func (r *Remote) putClip(ctx context.Context, conv string, data, poster []byte) (string, error) {
	base, err := url.Parse(r.media)
	if !r.write || len(data) == 0 || err != nil || base.Scheme != "https" || !mediaHost(base.Hostname()) || (r.only != "" && conv != r.only) {
		return "", errNotHere
	}
	at := "https://" + base.Hostname() + "/v1/objects/"
	var made struct {
		ID string `json:"id"`
	}
	body, _ := json.Marshal(obj{"type": "sharing/videototranscode", "permissions": obj{conv: []string{"read"}}, "sharingMode": "Unknown"})
	body, _ = json.Marshal(string(body)) // as the page's string
	err = r.mediaCall(ctx, "POST", at, obj{"Content-Type": "application/json", "Accept": "application/json", "x-ams-post-sharing-mode": "Unknown"}, string(body), &made)
	if err != nil {
		return "", err
	}
	if !objectID.MatchString(made.ID) {
		return "", errors.New("teams: o serviço de mídia não devolveu o clipe")
	}
	content := at + made.ID + "/content/"
	if len(poster) > 0 { // without it the clip goes all the same
		if err := r.mediaCall(ctx, "PUT", content+"thumbnail", obj{"Content-Type": "application/octet-stream"}, pageBytes(poster), nil); err != nil {
			log.Printf("teams: clip: %v", err)
		}
	}
	for from := 0; from < len(data); from += clipSent {
		part := data[from:min(from+clipSent, len(data))]
		err := r.mediaCall(ctx, "PUT", content+"original", obj{"Content-Type": "application/octet-stream", "X-AMS-Resumable-Upload-Supported": "true",
			"Content-Range": "bytes " + strconv.Itoa(from) + "-" + strconv.Itoa(from+len(part)-1) + "/" + strconv.Itoa(len(data))}, pageBytes(part), nil)
		if err != nil {
			return "", err
		}
	}
	return at + made.ID + "/views/video", nil
}

// pageBytes is data as the page has it.
func pageBytes(data []byte) string {
	return `Uint8Array.from(atob('` + b64(data) + `'), (c) => c.charCodeAt(0))`
}

// mediaCall asks the service of media for something, again when it is the service, or the
// way to it, that failed. body is an expression of the page's.
func (r *Remote) mediaCall(ctx context.Context, method, at string, headers obj, body string, out any) error {
	args, _ := json.Marshal(obj{"at": at, "method": method, "headers": headers})
	expr := `(async () => {
		` + mediaToken() + `
		const args = ` + string(args) + `;
		const res = await fetch(args.at, {method: args.method, body: ` + body + `,
			headers: {...args.headers, Authorization: 'skype_token ' + cache.token, 'x-ms-client-version': '1415/1.0.0.2018090100'}});
		if (res.status === 401) cache.token = '';
		let body = null;
		try { body = await res.json(); } catch (error) {}
		return {results: [{status: res.status, body: res.ok ? body : null}]};
	})()`
	for n := 1; ; n++ {
		err := r.runFor(ctx, sending(len(body)*3/4), "envio de clipe", expr, out)
		var st statusError
		switch {
		case err == nil || n == clipTries || ctx.Err() != nil || errors.Is(err, errSignIn):
			return err
		case errors.As(err, &st) && st.status == 401 && n == 1: // with a new token
		case errors.As(err, &st) && st.status != 409 && st.status != 429 && st.status < 500:
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(clipWait(n)):
		}
	}
}

var videoTag = regexp.MustCompile(`<video\b[^>]*>`)

// clipRefs are the service's objects a message has clips of, which it has to name.
func clipRefs(content string) []string {
	out := []string{}
	for _, tag := range videoTag.FindAllString(content, -1) {
		if !strings.Contains(tag, clipType) {
			continue
		}
		if _, id, ok := strings.Cut(tag, "/v1/objects/"); ok {
			if id, _, _ = strings.Cut(id, "/"); objectID.MatchString(id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// ---- until the service has made it ----

// sentClip is a clip that was just sent. The service takes a while to have it ready:
// until then it is played, and shown, from here.
type sentClip struct {
	conv         string
	data, poster []byte
	at           time.Time
	over         *time.Timer
}

const (
	clipKeep = 10 * time.Minute // how long
	clipsMax = 160 << 20        // and how much, the last one aside: they are big
)

// clipAlready is where data is for conv: the message that was to have it didn't go, and
// this is the next try.
func (b *Bridge) clipAlready(conv string, data []byte) string {
	b.media1.Lock()
	defer b.media1.Unlock()
	for src, c := range b.sentClips {
		if c.conv == conv && bytes.Equal(c.data, data) {
			return src
		}
	}
	return ""
}

func (b *Bridge) keepClip(src string, c *sentClip) {
	b.media1.Lock()
	defer b.media1.Unlock()
	for {
		first, size := "", len(c.data)
		for at, o := range b.sentClips {
			size += len(o.data)
			if first == "" || o.at.Before(b.sentClips[first].at) {
				first = at
			}
		}
		if first == "" || size <= clipsMax {
			break
		}
		b.dropClip(first)
	}
	if b.sentClips == nil {
		b.sentClips = map[string]*sentClip{}
	}
	c.at = time.Now()
	c.over = time.AfterFunc(clipKeep, func() { // without c, which would stay until then
		b.media1.Lock()
		defer b.media1.Unlock()
		b.dropClip(src)
	})
	b.sentClips[src] = c
}

// dropClip lets go of the one at src. b.media1 is held.
func (b *Bridge) dropClip(src string) {
	if c := b.sentClips[src]; c != nil {
		c.over.Stop()
		delete(b.sentClips, src)
	}
}

func (b *Bridge) dropClips() {
	b.media1.Lock()
	defer b.media1.Unlock()
	for src := range b.sentClips {
		b.dropClip(src)
	}
}

// clipKept is what is played of the clip at src, or nil.
func (b *Bridge) clipKept(src string) []byte {
	b.media1.Lock()
	defer b.media1.Unlock()
	if c := b.sentClips[src]; c != nil {
		return c.data
	}
	return nil
}

// posterKept is its picture, at the address of that one.
func (b *Bridge) posterKept(src string) []byte {
	b.media1.Lock()
	defer b.media1.Unlock()
	if at, ok := strings.CutSuffix(src, "/thumbnail"); ok {
		if c := b.sentClips[at+"/video"]; c != nil {
			return c.poster
		}
	}
	return nil
}
