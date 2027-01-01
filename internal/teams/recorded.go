package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/slack"
)

// A clip recorded in Teams' composer, and a voice message, are kept by the
// service that has the pictures pasted in messages. It wants a token that never
// leaves the page, so the page reads them, a piece at a time as they play.

const clipType = "http://schema.skype.com/AMSVideo"

const (
	pieceOfClip = 2 << 20
	wholeClip   = 64 << 20 // the most of one the service only gives whole
)

var (
	clipPath   = regexp.MustCompile(`^/v1/objects/[A-Za-z0-9][A-Za-z0-9._-]*/views/(?:video|audio|original)$`)
	clipHost   = regexp.MustCompile(`^[a-z0-9-]+(?:\.[a-z0-9-]+)+$`)
	clipLength = regexp.MustCompile(`^PT(?:(\d{1,3})H)?(?:(\d{1,4})M)?(?:(\d{1,5})(?:\.\d+)?S)?$`)
)

// isClip reports the address of a clip's video or sound.
func isClip(link string) bool {
	u, err := url.Parse(link)
	return err == nil && u.Scheme == "https" && u.User == nil && clipHost.MatchString(u.Host) && mediaHost(u.Host) && clipPath.MatchString(u.Path)
}

// playsHere reports whether n is a clip that is shown as a file.
func playsHere(n *html.Node) bool { return attr(n, "itemtype") == clipType && isClip(attr(n, "src")) }

// clip is the one in n as Slack's video clips are.
func (b *Bridge) clip(msg string, n *html.Node) (f slack.File, ok bool) {
	src := attr(n, "src")
	if !playsHere(n) {
		return f, false
	}
	still := strings.TrimSuffix(src, "video") + "thumbnail"
	key := slackID("", still)
	b.media1.Lock()
	b.pics[key] = still
	b.media1.Unlock()
	name := say("Video clip", "Clipe de vídeo")
	f = slack.File{ID: slackID("F", msg+src), Name: name + ".mp4", Title: name, Mimetype: "video/mp4", Filetype: "mp4", PrettyType: "MP4", Subtype: "slack_video",
		Mode: "hosted", URLPrivate: src, URLPrivateDownload: src, MP4: src, ThumbVideo: b.base + "img/teams/media/" + key}
	measure(&f, storedFile{W: size(attr(n, "width"), 1280), H: size(attr(n, "height"), 720), MS: playsFor(attr(n, "data-duration"))})
	return f, true
}

// playsFor is a length as Teams writes it, PT1M5S, in ms; 0: unknown.
func playsFor(s string) int {
	secs := 0
	if m := clipLength.FindStringSubmatch(s); m != nil {
		for _, part := range m[1:] {
			v, _ := strconv.Atoi(part)
			secs = secs*60 + v
		}
	}
	return secs * 1000
}

const audioCard = "application/vnd.microsoft.card.audio"

// voices are the voice messages in m, which are cards of sound, as files the
// message plays. whole is false when one of them isn't where it can be read.
func voices(m rawMessage) (out []slack.File, whole bool) {
	var list []struct {
		ContentType string          `json:"contentType"`
		Content     json.RawMessage `json:"content"`
	}
	inner(m.Properties["cards"], &list)
	whole = true
	for _, c := range list {
		if !strings.EqualFold(c.ContentType, audioCard) {
			continue
		}
		var v struct {
			Duration string
			Media    []struct{ URL string }
		}
		inner(c.Content, &v)
		if len(v.Media) == 0 || !isClip(v.Media[0].URL) {
			whole = false
			if _, told := mediaTold.LoadOrStore(audioCard, true); !told {
				log.Printf("teams: a voice message is made of %s", strings.Join(keysOf(c.Content), " "))
			}
			continue
		}
		at, name := v.Media[0].URL, say("Voice message", "Mensagem de voz")
		out = append(out, slack.File{ID: slackID("F", m.ID+at), Name: name + ".m4a", Title: name, Mimetype: "audio/mp4", Filetype: "m4a", PrettyType: "M4A", Subtype: "slack_audio",
			Mode: "hosted", URLPrivate: at, URLPrivateDownload: at, AAC: at, DurationMS: playsFor(v.Duration)})
	}
	return out, whole
}

// keysOf are the names in a JSON object, and in those inside it: how it is made,
// and nothing of what it says.
func keysOf(raw json.RawMessage) (out []string) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		raw = json.RawMessage(text)
	}
	var o map[string]json.RawMessage
	var l []json.RawMessage
	if json.Unmarshal(raw, &o) != nil {
		if json.Unmarshal(raw, &l) == nil && len(l) > 0 {
			return keysOf(l[0])
		}
		return nil
	}
	for _, k := range slices.Sorted(maps.Keys(o)) {
		if out = append(out, clip(k, 40)); len(out) < 40 {
			for _, in := range keysOf(o[k]) {
				out = append(out, clip(k, 40)+"."+in)
			}
		}
	}
	return out
}

// clipPiece is what the service gives of a clip from one of its bytes on.
type clipPiece struct {
	blob
	Left  int64 // how much there was from there on; 0: it didn't say
	Whole bool  // it is all of it, from the start
}

// clipPiece reads one. measure is whether to find out its size.
func (r *Remote) clipPiece(ctx context.Context, at string, off int64, measure bool) (p clipPiece, data []byte, err error) {
	if !isClip(at) {
		return p, nil, errors.New("teams: endereço de vídeo recusado")
	}
	link, _ := json.Marshal(at)
	expr := `(async () => {
		` + mediaToken() + `
		const link = ` + string(link) + `, from = ` + strconv.FormatInt(off, 10) + `, stop = new AbortController();
		const ask = (range, signal) => fetch(link, {signal, headers: {Authorization: 'skype_token ' + cache.token, 'x-ms-client-version': '1415/1.0.0.2018090100', Range: 'bytes=' + range}});
		const response = await ask(from + '-', stop.signal);
		if (response.status === 401) cache.token = '';
		if (!response.ok || !response.body) return {results: [{status: response.ok ? 502 : response.status, body: null}]};
		const whole = response.status !== 206, most = whole ? ` + strconv.Itoa(wholeClip) + ` : ` + strconv.Itoa(pieceOfClip) + `;
		const reader = response.body.getReader(), parts = [];
		let size = 0, ended = false;
		while (!ended && size < most) {
			const {done, value} = await reader.read();
			ended = done;
			if (value) { parts.push(value); size += value.length; }
		}
		if (!ended) stop.abort();
		if (whole && !ended) return {results: [{status: 413, body: null}]};
		// how much there is from here on. A service may give less than what was asked
		// for, and only this header tells; when the page can't read it, one more byte is asked for
		const all = /\/(\d+)\s*$/.exec(response.headers.get('Content-Range') || '');
		let left = all ? Number(all[1]) - from : ended ? size : Number(response.headers.get('Content-Length')) || 0;
		if (!whole && !all && left) {
			const more = ` + strconv.FormatBool(measure) + ` && await ask((from + left) + '-' + (from + left));
			if (more && more.body) more.body.cancel();
			if (!more || more.status !== 416) left = 0;
		}
		let text = '';
		for (const part of parts) for (let i = 0; i < part.length; i += 0x8000) text += String.fromCharCode.apply(null, part.subarray(i, i + 0x8000));
		return {results: [{status: 200, body: {base64: btoa(text), whole, left}}]};
	})()`
	if err = r.run(ctx, "vídeo", expr, &p); err != nil {
		return p, nil, err
	}
	data, _, err = p.bytes()
	return p, data, err
}

// clipFrom opens a clip from its byte off on.
func (r *Remote) clipFrom(ctx context.Context, at string, off int64) (io.ReadCloser, slack.RangeInfo, error) {
	info := slack.RangeInfo{Total: -1}
	p, data, err := r.clipPiece(ctx, at, off, true)
	if err != nil {
		return nil, info, err
	}
	c := &clipBody{r: r, at: at, rest: data}
	c.ctx, c.stop = context.WithCancel(ctx)
	if p.Whole {
		info.Status, info.Total = http.StatusOK, int64(len(data))
		c.at = ""
		return c, info, nil
	}
	info.Status, info.Start, info.Seekable = http.StatusPartialContent, off, true
	if p.Left > 0 {
		info.Total = off + p.Left
	}
	c.next, c.end = off+int64(len(data)), info.Total
	return c, info, nil
}

// clipBody is a clip as it is read: each piece is asked for when it is needed.
type clipBody struct {
	r         *Remote
	ctx       context.Context
	stop      context.CancelFunc
	at        string // "": rest is all there is
	rest      []byte
	next, end int64 // the next piece's first byte, and the clip's size; -1: unknown
}

func (c *clipBody) Read(to []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	if len(c.rest) == 0 {
		if c.at == "" || c.end >= 0 && c.next >= c.end {
			return 0, io.EOF
		}
		p, data, err := c.r.clipPiece(c.ctx, c.at, c.next, false)
		switch {
		case err != nil && c.end < 0 && isStatus(err, http.StatusRequestedRangeNotSatisfiable): // it ended with the last one
			return 0, io.EOF
		case err != nil:
			return 0, fmt.Errorf("ler o clipe: %w", err)
		case p.Whole, len(data) == 0:
			return 0, io.ErrUnexpectedEOF
		}
		c.rest, c.next = data, c.next+int64(len(data))
	}
	n := copy(to, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

func (c *clipBody) Close() error {
	c.stop()
	return nil
}
