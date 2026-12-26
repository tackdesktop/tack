package teams

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/slack"
)

// allowedMedia is the rule for pictures: one view of a Teams media object,
// or a person's photo.
func allowedMedia(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || strings.Contains(u.Path, "..") {
		return false
	}
	h := u.Hostname()
	if h == "graph.microsoft.com" {
		return photoPath.MatchString(u.Path)
	}
	return mediaHost(h) && mediaPath.MatchString(u.Path)
}

func mediaHost(h string) bool {
	return strings.HasSuffix(h, ".asm.skype.com") || strings.HasSuffix(h, ".asyncgw.teams.microsoft.com")
}

var (
	photoPath = regexp.MustCompile(`^/v1\.0/users/[0-9a-fA-F-]{36}/photos/240x240/\$value$`)
	mediaPath = regexp.MustCompile(`^/v1/objects/[A-Za-z0-9._-]+/views/[A-Za-z0-9_]+$`)
)

// photoSlot is a person's photo, read once.
type photoSlot struct {
	mu   sync.Mutex
	done bool
	data []byte // nil: none
}

// photoGate keeps a sidebar full of faces from asking for all at once.
var photoGate = make(chan struct{}, 4)

func (b *Bridge) photo(id string) []byte {
	u, ok := b.person(id)
	oid, work := strings.CutPrefix(u.MRI, "8:orgid:")
	if b.remote == nil || !ok || !work {
		return nil
	}
	b.media1.Lock()
	s := b.photos[id]
	if s == nil {
		s = &photoSlot{}
		b.photos[id] = s
	}
	b.media1.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return s.data
	}
	photoGate <- struct{}{}
	defer func() { <-photoGate }()
	ctx, cancel := context.WithTimeout(b.ctx, 15*time.Second)
	defer cancel()
	data, _, err := b.remote.photo(ctx, oid)
	if err == nil || isStatus(err, 404) || isStatus(err, 403) {
		s.data, s.done = data, true
	}
	return s.data
}

// scaled is a picture as a px by px PNG.
func scaled(data []byte, px int) ([]byte, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	dst := image.NewRGBA(image.Rect(0, 0, px, px))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	err = png.Encode(&buf, dst)
	return buf.Bytes(), err
}

// pictures are the pictures pasted in a message, as Slack files.
func (b *Bridge) pictures(msg, content string) []slack.File {
	if !strings.Contains(content, "/v1/objects/") {
		return nil
	}
	root, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return nil
	}
	var out []slack.File
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Data == "blockquote" { // what is quoted was shown already
			return
		}
		if src := attr(n, "src"); n.Data == "img" && allowedMedia(src) {
			key := slackID("", src)
			b.media1.Lock()
			b.pics[key] = src
			b.media1.Unlock()
			at := b.base + "img/teams/media/" + key
			w, h := size(attr(n, "width"), 480), size(attr(n, "height"), 320)
			f := slack.File{ID: slackID("F", msg+src), Name: "imagem.png", Title: "imagem.png", Mimetype: "image/png", Filetype: "png", PrettyType: "PNG",
				Mode: "hosted", URLPrivate: at, URLPrivateDownload: at, OriginalW: w, OriginalH: h}
			f.Thumb360, f.Thumb360W, f.Thumb360H = at, w, h
			f.Thumb720, f.Thumb720W, f.Thumb720H = at, w, h
			out = append(out, f)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

func size(s string, unknown int) int {
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "px"), 64)
	if err != nil || v < 1 || v > 20000 {
		return unknown
	}
	return int(v + 0.5)
}

// media loads a picture a message showed. Only addresses found in messages
// are known here.
func (b *Bridge) media(key string) ([]byte, string, bool) {
	b.media1.Lock()
	src := b.pics[key]
	b.media1.Unlock()
	if src == "" || b.remote == nil {
		return nil, "", false
	}
	ctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
	defer cancel()
	data, kind, err := b.remote.object(ctx, src)
	return data, kind, err == nil
}
