package teams

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	return mediaHost(h) && (mediaPath.MatchString(u.Path) || proxyPath.MatchString(u.Path))
}

// allowedInfo is the address that tells of a link's page (linkpreview.go).
func allowedInfo(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && mediaHost(u.Hostname()) && infoPath.MatchString(u.Path)
}

const pictureProxy = "https://de-prod.asyncgw.teams.microsoft.com/urlp/v1/url/content?v=1&url="

// pictureAt is where the page gets a picture: Teams' media service, which
// also fetches those of other sites, so that these never see the viewer. A
// small picture may be in its own address. "" is none.
func pictureAt(src string) string {
	if allowedMedia(src) {
		return src
	}
	if strings.HasPrefix(src, "data:image/") && len(src) < 1<<20 {
		return src
	}
	u, err := url.Parse(src)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || mediaHost(u.Hostname()) || !strings.Contains(u.Hostname(), ".") {
		return ""
	}
	return pictureProxy + url.QueryEscape(src)
}

// wholeSize ends the address of a picture as it was sent. The one a message
// has is a copy, made lighter for the conversation.
const wholeSize = "/full"

var lightView = regexp.MustCompile(`/views/img[A-Za-z0-9_]*$`)

// wholeAt is where the picture at src is as it was sent; src itself when there
// is no other.
func wholeAt(src string) string {
	if !allowedMedia(src) || strings.Contains(src, "/views/imgpsh_fullsize") {
		return src
	}
	return lightView.ReplaceAllString(src, "/views/imgpsh_fullsize_anim")
}

func dataPicture(src string) ([]byte, string, bool) {
	head, data, ok := strings.Cut(strings.TrimPrefix(src, "data:"), ";base64,")
	raw, err := base64.StdEncoding.DecodeString(data)
	return raw, head, ok && err == nil
}

func mediaHost(h string) bool {
	return strings.HasSuffix(h, ".asm.skype.com") || strings.HasSuffix(h, ".asyncgw.teams.microsoft.com")
}

var (
	photoPath = regexp.MustCompile(`^/v1\.0/users/[0-9a-fA-F-]{36}/photos/240x240/\$value$`)
	proxyPath = regexp.MustCompile(`^/urlp/v1/url/(content|image/[A-Za-z]+)$`)
	mediaPath = regexp.MustCompile(`^/v1/objects/[A-Za-z0-9._-]+/views/[A-Za-z0-9_]+$`)
)

// photoSlot is a person's photo. It is read when it is first shown, and looked at
// again now and then (newFaces).
type photoSlot struct {
	mu   sync.Mutex
	done bool
	data []byte // nil: none

	at time.Time // when Teams was last asked; zero: not yet (media1)
}

// photoGate keeps a sidebar full of faces from asking for all at once.
var photoGate = make(chan struct{}, 4)

func (b *Bridge) photo(id string) []byte {
	u, ok := b.person(id)
	if b.remote == nil || !ok || !strings.HasPrefix(u.MRI, "8:orgid:") && !strings.HasPrefix(u.MRI, "28:") {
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
	if !s.done {
		b.askPhoto(b.ctx, id, s)
	}
	return s.data
}

// askPhoto reads id's photo into s, whose lock is held, and reports whether Teams answered.
// The initials stand for one that couldn't be read, or a picture that is no more: the
// client keeps what an address showed, so what comes after them has another.
func (b *Bridge) askPhoto(ctx context.Context, id string, s *photoSlot) bool {
	photoGate <- struct{}{}
	defer func() { <-photoGate }()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	u, _ := b.person(id)
	var data []byte
	var err error
	if oid, work := strings.CutPrefix(u.MRI, "8:orgid:"); work {
		data, _, err = b.remote.photo(ctx, oid)
	} else {
		data, err = b.remote.botPicture(ctx, u.MRI)
	}
	b.media1.Lock()
	first := s.at.IsZero()
	s.at = time.Now()
	b.media1.Unlock()
	if err != nil && !isStatus(err, 404) && !isStatus(err, 403) {
		return false
	}
	fresh := !first && !bytes.Equal(s.data, data)
	s.data, s.done = data, true
	if fresh {
		n, _ := b.redrawn.LoadOrStore(id, new(atomic.Int32))
		n.(*atomic.Int32).Add(1)
		go b.sess.World.Redraw(id, b.setAvatar) // it may be the picture's own request that is here
	}
	return true
}

const (
	faceLasts   = 6 * time.Hour // a photo changes once in a while, and Teams doesn't tell
	faceRetries = time.Minute   // one that couldn't be read
	facesATurn  = 4
)

// newFaces looks again at the photos that were read long ago, or couldn't be, a few at a time.
func (b *Bridge) newFaces(ctx context.Context, now time.Time) {
	type face struct {
		id string
		s  *photoSlot
		at time.Time
	}
	var old []face
	b.media1.Lock()
	for id, s := range b.photos {
		if !s.at.IsZero() && now.Sub(s.at) > faceRetries {
			old = append(old, face{id, s, s.at})
		}
	}
	b.media1.Unlock()
	slices.SortFunc(old, func(x, y face) int { return x.at.Compare(y.at) })
	asked := 0
	for _, f := range old {
		if asked == facesATurn || ctx.Err() != nil {
			return
		}
		if !f.s.mu.TryLock() {
			continue // it is being read
		}
		ok := true
		if !f.s.done || now.Sub(f.at) > faceLasts {
			asked++
			ok = b.askPhoto(ctx, f.id, f.s)
		}
		f.s.mu.Unlock()
		if !ok {
			return // the others wait for a better moment
		}
	}
}

// scaled is a picture as a px by px PNG.
func scaled(data []byte, px int) ([]byte, error) {
	if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || c.Width > 4096 || c.Height > 4096 {
		return nil, errors.New("teams: figura de perfil grande demais ou ilegível")
	}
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

// pictures are the pictures pasted in a message, and the clips recorded in it, as
// Slack files.
func (b *Bridge) pictures(msg, content string) []slack.File {
	if !strings.Contains(content, "<img") && !strings.Contains(content, "<video") {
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
		if n.Data == "video" {
			if f, ok := b.clip(msg, n); ok {
				out = append(out, f)
			}
			return
		}
		if src := pictureAt(attr(n, "src")); n.Data == "img" && src != "" && attr(n, "itemtype") != emojiType && attr(n, "itemtype") != orgEmojiType {
			key := slackID("", src)
			b.media1.Lock()
			b.pics[key] = src
			b.media1.Unlock()
			at := b.base + "img/teams/media/" + key
			w, h := size(attr(n, "width"), 480), size(attr(n, "height"), 320)
			f := slack.File{ID: slackID("F", msg+src), Name: say("image", "imagem") + ".png", Title: say("image", "imagem") + ".png", Mimetype: "image/png", Filetype: "png", PrettyType: "PNG",
				Mode: "hosted", URLPrivate: at + wholeSize, URLPrivateDownload: at + wholeSize, OriginalW: w, OriginalH: h}
			if isGiphy(attr(n, "src")) {
				f.Name, f.Title, f.Mimetype, f.Filetype, f.PrettyType = "giphy.gif", orDefault(attr(n, "alt"), "GIF"), "image/gif", "gif", "GIF"
			}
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
	key, full := strings.CutSuffix(key, wholeSize)
	b.media1.Lock()
	src := b.pics[key]
	in, inlined := b.inlined[key]
	if inlined {
		in.seen = time.Now()
		b.inlined[key] = in
	}
	b.media1.Unlock()
	if inlined {
		ctx := context.Background()
		if b.ctx != nil {
			ctx = b.ctx
		}
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return b.poster(ctx, in)
	}
	if b.remote == nil {
		at, _ := url.QueryUnescape(strings.TrimPrefix(src, pictureProxy))
		data := drawnGIF(at)
		return data, "image/gif", data != nil
	}
	if src == "" {
		return nil, "", false
	}
	if strings.HasPrefix(src, "data:") {
		return dataPicture(src)
	}
	ctx, cancel := context.WithTimeout(b.ctx, 30*time.Second)
	defer cancel()
	if at := wholeAt(src); full && at != src {
		if data, kind, err := b.remote.object(ctx, at); err == nil && len(data) > 0 {
			return data, kind, true
		}
	}
	if p := b.posterKept(src); p != nil {
		return p, "image/jpeg", true
	}
	data, kind, err := b.remote.object(ctx, src)
	return data, kind, err == nil
}

// cardPic stands before a picture's key in a card, until the bridge puts its
// own address there.
const cardPic = "tack-pic:"

// cardPictures gives a card's pictures an address the client can ask.
func (b *Bridge) cardPictures(as []slack.Attachment, pics map[string]string) {
	if len(pics) == 0 {
		return
	}
	b.media1.Lock()
	for k, src := range pics {
		b.pics[k] = src
	}
	b.media1.Unlock()
	for i := range as {
		as[i].Blocks = bytes.ReplaceAll(as[i].Blocks, []byte(cardPic), []byte(b.base+"img/teams/media/"))
		for _, at := range []*string{&as[i].ImageURL, &as[i].ThumbURL} {
			if k, ours := strings.CutPrefix(*at, cardPic); ours {
				*at = b.base + "img/teams/media/" + k
			}
		}
	}
}

// botPicture is an app's icon; nil when it has none.
func (r *Remote) botPicture(ctx context.Context, mri string) ([]byte, error) {
	var res struct {
		Value []struct{ MRI, ImageURI string }
	}
	q := "?isMailAddress=false&enableGuest=true&includeIBBarredUsers=true&skypeTeamsInfo=true&includeBots=true"
	if err := r.do(ctx, "aplicativo", "POST", audSpaces, r.mt+"/beta/users/fetchShortProfile"+q, []string{mri}, &res); err != nil {
		return nil, err
	}
	for _, p := range res.Value {
		if src := pictureAt(p.ImageURI); p.MRI == mri && strings.HasPrefix(src, "https://") {
			data, _, err := r.object(ctx, src)
			return data, err
		}
	}
	return nil, nil
}

var imgTag = regexp.MustCompile(`<img [^>]*>`)

// outsidePicture reports whether a message shows a picture of another site.
func outsidePicture(content string) bool {
	for _, t := range imgTag.FindAllString(content, -1) {
		if strings.Contains(t, `src="https://`) && !strings.Contains(t, `Emoji"`) {
			return true
		}
	}
	return false
}
