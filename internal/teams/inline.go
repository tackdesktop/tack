package teams

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// Pictures and videos attached as documents, and recorded meetings, which Teams
// keeps in SharePoint: they are in the conversation as Slack's own are, and a
// video is read as it plays. SharePoint gives each an address that needs no
// sign-in, for about an hour, and a picture of it. Both stay in memory.

// storedFile is what SharePoint says of one.
type storedFile struct {
	Size   int64
	At     string // its content
	Poster string // a picture of it
	W, H   int
	MS     int // how long it plays
}

const (
	storedFor  = 30 * time.Minute // what it said is good for
	storedNot  = 2 * time.Minute  // that it can't be read
	storedKeep = 1000
	posterSide = 1280
	posterMost = 10 << 20
	gifMost    = 8 << 20 // of one that moves in the conversation
	storedWait = 30 * time.Second
)

// storedSlot is the answer for one file: only one asks.
type storedSlot struct {
	mu  sync.Mutex
	f   storedFile
	err error
	at  time.Time
}

// inlineFile is one a message shows: its place there, and Teams' own copy of it
// as a picture, when it has one.
type inlineFile struct {
	link, ch, ts, id string
	copied           string
	kind             string
}

var (
	pictureKinds = []string{"png", "jpg", "jpeg", "gif", "webp", "bmp"}
	videoKinds   = map[string]string{"mp4": "video/mp4", "mov": "video/quicktime", "m4v": "video/x-m4v"}
)

// InStorage reports the address of a file kept in SharePoint or OneDrive.
func InStorage(link string) bool {
	u, err := url.Parse(link)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && strings.HasSuffix(u.Hostname(), ".sharepoint.com")
}

// inline makes the pictures and videos among files, those of ts in ch, ones the
// message shows.
func (b *Bridge) inline(ch, ts string, files []slack.File) []slack.File {
	for i := range files {
		f := &files[i]
		copied, w, h := f.Thumb360, f.Thumb360W, f.Thumb360H // filesOf's: Teams' address
		f.Thumb360, f.Thumb360W, f.Thumb360H = "", 0, 0
		if f.ExternalType != "onedrive" || !InStorage(f.URLPrivate) {
			continue
		}
		picture := slices.Contains(pictureKinds, f.Filetype)
		if !picture && videoKinds[f.Filetype] == "" {
			continue
		}
		known, err := b.storedKnown(f.URLPrivate)
		if errors.Is(err, errFileGone) {
			continue
		}
		key := slackID("", "stored:"+ch+ts+f.ID+f.URLPrivate)
		b.media1.Lock()
		if b.inlined == nil {
			b.inlined = map[string]inlineFile{}
		}
		b.inlined[key] = inlineFile{link: f.URLPrivate, ch: ch, ts: ts, id: f.ID, copied: copied, kind: f.Filetype}
		b.media1.Unlock()
		at := b.base + "img/teams/media/" + key
		if picture {
			f.Mimetype = "image/" + strings.Replace(f.Filetype, "jpg", "jpeg", 1)
			f.Thumb360, f.Thumb720 = at, at
			known.W, known.H = orSize(known.W, w, 480), orSize(known.H, h, 320)
		} else {
			f.Mimetype, f.MP4 = videoKinds[f.Filetype], f.URLPrivate
			f.Video = &slack.FileVideo{Outputs: json.RawMessage(`["mp4"]`)} // Slack's mark of an outside file that plays
			f.ThumbVideo = at
			known.W, known.H = orSize(known.W, w, 1280), orSize(known.H, h, 720)
		}
		measure(f, known)
	}
	return files
}

func orSize(known ...int) int {
	for _, k := range known {
		if k > 0 {
			return k
		}
	}
	return 0
}

// measure writes what SharePoint says of f, and reports whether it is news.
func measure(f *slack.File, s storedFile) bool {
	was := [4]int64{int64(f.OriginalW), int64(f.OriginalH), f.Size, int64(f.DurationMS)}
	if s.W > 0 && s.H > 0 {
		f.OriginalW, f.OriginalH = s.W, s.H
		if f.ThumbVideo != "" {
			f.ThumbVideoW, f.ThumbVideoH = s.W, s.H
		} else {
			f.Thumb360W, f.Thumb360H, f.Thumb720W, f.Thumb720H = s.W, s.H, s.W, s.H
		}
	}
	if s.Size > 0 {
		f.Size = s.Size
	}
	if s.MS > 0 {
		f.DurationMS = s.MS
	}
	return was != [4]int64{int64(f.OriginalW), int64(f.OriginalH), f.Size, int64(f.DurationMS)}
}

// asCard leaves f as any other document: the viewer can't read it here.
func asCard(f *slack.File) {
	f.Mimetype, f.MP4, f.Video, f.DurationMS = "", "", nil, 0
	f.ThumbVideo, f.ThumbVideoW, f.ThumbVideoH, f.OriginalW, f.OriginalH = "", 0, 0, 0, 0
	f.Thumb360, f.Thumb360W, f.Thumb360H, f.Thumb720, f.Thumb720W, f.Thumb720H = "", 0, 0, "", 0, 0
}

// changeInline changes the file where its message shows it, when change has news.
func (b *Bridge) changeInline(in inlineFile, change func(*slack.File) bool) {
	m, ok := b.sess.World.Message(in.ch, in.ts)
	i := slices.IndexFunc(m.Files, func(f slack.File) bool { return f.ID == in.id })
	if !ok || i < 0 {
		return
	}
	files := slices.Clone(m.Files)
	if change(&files[i]) {
		b.sess.World.Change(in.ch, in.ts, func(m *slack.Message) { m.Files = files })
	}
}

// poster is the picture of one a message shows, asked for when it is on screen:
// what the message couldn't say of it is read then too.
func (b *Bridge) poster(ctx context.Context, in inlineFile) ([]byte, string, bool) {
	video := videoKinds[in.kind] != ""
	ofTeams := func() ([]byte, string, bool) {
		switch {
		case in.copied == "":
			return nil, "", false
		case strings.HasPrefix(in.copied, "data:"):
			return dataPicture(in.copied)
		case b.remote == nil:
			return nil, "", false
		}
		data, kind, err := b.remote.object(ctx, in.copied)
		return data, kind, err == nil && len(data) > 0
	}
	if !video && in.kind != "gif" || b.remote == nil {
		if data, kind, ok := ofTeams(); ok || b.remote == nil {
			return data, kind, ok
		}
	}
	s, err := b.stored(ctx, in.link, false)
	switch {
	case errors.Is(err, errFileGone):
		b.changeInline(in, func(f *slack.File) bool {
			showed := f.Mimetype != ""
			asCard(f)
			return showed
		})
		return nil, "", false
	case err != nil:
		log.Printf("teams: ver arquivo: %v", err)
		return ofTeams()
	}
	b.changeInline(in, func(f *slack.File) bool { return measure(f, s) })
	if in.kind == "gif" && s.Size > 0 && s.Size <= gifMost { // its picture is still
		if data, err := b.remote.stored(ctx, s.At, gifMost); err == nil {
			return data, "image/gif", true
		}
	}
	if s.Poster != "" {
		if data, err := b.remote.stored(ctx, s.Poster, posterMost); err == nil {
			return data, http.DetectContentType(data), true
		}
	}
	return ofTeams()
}

// Picture is a picture kept in SharePoint as it was sent, or Teams' copy of it.
func (b *Bridge) Picture(ctx context.Context, link string) ([]byte, error) {
	data, err := b.Document(ctx, link)
	if err == nil {
		return data, nil
	}
	b.media1.Lock()
	copied := ""
	for _, in := range b.inlined {
		if in.link == link && in.copied != "" {
			copied = in.copied
			break
		}
	}
	b.media1.Unlock()
	if allowedMedia(copied) && b.remote != nil {
		if data, _, e := b.remote.object(ctx, wholeAt(copied)); e == nil && len(data) > 0 {
			return data, nil
		}
	}
	return nil, err
}

// DocumentFrom is a file kept in SharePoint from its byte off on: what plays
// reads only what it needs.
func (b *Bridge) DocumentFrom(ctx context.Context, link string, off int64) (io.ReadCloser, slack.RangeInfo, error) {
	none := slack.RangeInfo{Total: -1}
	if b.remote == nil {
		return nil, none, errFile
	}
	for again := false; ; again = true {
		s, err := b.stored(ctx, link, again)
		if err != nil {
			return nil, none, err
		}
		body, info, err := b.remote.storedFrom(ctx, s.At, off)
		if lapsed := isStatus(err, 401) || isStatus(err, 403) || isStatus(err, 404) || isStatus(err, 410); !lapsed {
			return body, info, err
		} else if again {
			return nil, none, errFileGone
		}
	}
}

func (b *Bridge) storedSlot(link string) *storedSlot {
	b.media1.Lock()
	defer b.media1.Unlock()
	s := b.storage[link]
	if s == nil {
		if b.storage == nil || len(b.storage) >= storedKeep {
			b.storage = map[string]*storedSlot{}
		}
		s = &storedSlot{}
		b.storage[link] = s
	}
	return s
}

// storedKnown is what was read of link before, without waiting for anything.
func (b *Bridge) storedKnown(link string) (storedFile, error) {
	s := b.storedSlot(link)
	if !s.mu.TryLock() {
		return storedFile{}, nil
	}
	defer s.mu.Unlock()
	if s.err != nil && time.Since(s.at) > storedNot {
		return storedFile{}, nil
	}
	return s.f, s.err
}

// stored is what SharePoint says of link, now when again.
func (b *Bridge) stored(ctx context.Context, link string, again bool) (storedFile, error) {
	s := b.storedSlot(link)
	s.mu.Lock()
	defer s.mu.Unlock()
	old := time.Since(s.at)
	if s.err != nil && old < storedNot || s.err == nil && !s.at.IsZero() && old < storedFor && !again {
		return s.f, s.err
	}
	ctx, cancel := context.WithTimeout(ctx, storedWait)
	defer cancel()
	f, err := b.remote.describe(ctx, link)
	if err != nil && !errors.Is(err, errFileGone) {
		return f, err // not its answer: the next one asks
	}
	s.f, s.err, s.at = f, err, time.Now()
	return f, err
}

// describe reads what SharePoint says of the file link leads to.
func (r *Remote) describe(ctx context.Context, link string) (storedFile, error) {
	if !InStorage(link) {
		return storedFile{}, errFileGone
	}
	u, _ := url.Parse(link)
	site := "https://" + u.Hostname()
	var item struct {
		Size  int64  `json:"size"`
		At    string `json:"@content.downloadUrl"`
		Graph string `json:"@microsoft.graph.downloadUrl"`
		Image struct{ Width, Height int }
		Video struct{ Width, Height, Duration int }
		Thumb []struct {
			Large struct{ URL string }
		} `json:"thumbnails"`
	}
	from := site + "/_api/v2.1/shares/u!" + base64.RawURLEncoding.EncodeToString([]byte(link)) + "/driveItem"
	err := r.do(ctx, "arquivo", http.MethodGet, site, from+"?$expand=thumbnails", nil, &item)
	if isStatus(err, 400) { // without its picture, then
		err = r.do(ctx, "arquivo", http.MethodGet, site, from, nil, &item)
	}
	switch {
	case isStatus(err, 401), isStatus(err, 403), isStatus(err, 404):
		return storedFile{}, errFileGone
	case err != nil:
		return storedFile{}, err
	}
	f := storedFile{Size: item.Size, At: orDefault(item.At, item.Graph), W: orSize(item.Video.Width, item.Image.Width), H: orSize(item.Video.Height, item.Image.Height), MS: item.Video.Duration}
	if f.At == "" { // only to be seen in the browser
		return storedFile{}, errFileGone
	}
	if !allowedDownload(f.At, u.Host) {
		return storedFile{}, errors.New("teams: endereço de arquivo inesperado")
	}
	if len(item.Thumb) > 0 && allowedPoster(item.Thumb[0].Large.URL) {
		f.Poster = posterSize.ReplaceAllString(item.Thumb[0].Large.URL, fmt.Sprintf("${1}=%d", posterSide))
	}
	return f, nil
}

var (
	posterHost = regexp.MustCompile(`^[a-z0-9-]+mediap\.svc\.ms$`)
	posterSize = regexp.MustCompile(`\b(width|height)=\d+`)
)

// allowedPoster is the rule for the address of a stored file's picture.
func allowedPoster(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && posterHost.MatchString(u.Host) && path.Clean(u.Path) == "/transform/thumbnail"
}

// storage reads those addresses. They need no sign-in, so none goes with them,
// and a file is never somewhere else than where SharePoint said.
var storage = &http.Client{
	Transport: func() http.RoundTripper {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.DisableCompression = true // what is asked for is counted in the file's own bytes
		t.ResponseHeaderTimeout = storedWait
		return t
	}(),
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// storedFrom opens at, one of describe's addresses, from its byte off on.
func (r *Remote) storedFrom(ctx context.Context, at string, off int64) (io.ReadCloser, slack.RangeInfo, error) {
	info := slack.RangeInfo{Total: -1}
	ctx, cancel := context.WithCancel(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		cancel()
		return nil, info, errors.New("teams: endereço de arquivo inesperado")
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", off))
	res, err := storage.Do(req)
	if err != nil {
		cancel()
		var u *url.Error
		if errors.As(err, &u) { // its text has the address
			err = u.Err
		}
		return nil, info, fmt.Errorf("teams: ler arquivo: %w", err)
	}
	info.Status, info.ETag, info.LastModified = res.StatusCode, res.Header.Get("ETag"), res.Header.Get("Last-Modified")
	switch res.StatusCode {
	case http.StatusPartialContent:
		var last int64
		if n, _ := fmt.Sscanf(res.Header.Get("Content-Range"), "bytes %d-%d/%d", &info.Start, &last, &info.Total); n == 3 && info.Start == off {
			info.Seekable = true
			return &storedBody{res.Body, cancel}, info, nil
		}
		err = errors.New("teams: o arquivo veio de outro ponto")
	case http.StatusOK:
		info.Total = res.ContentLength
		return &storedBody{res.Body, cancel}, info, nil
	default:
		err = statusError{what: "arquivo", status: res.StatusCode}
	}
	res.Body.Close()
	cancel()
	return nil, info, err
}

// stored is the whole of a small one.
func (r *Remote) stored(ctx context.Context, at string, most int64) ([]byte, error) {
	body, _, err := r.storedFrom(ctx, at, 0)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, most+1))
	if err == nil && int64(len(data)) > most {
		err = errBig
	}
	return data, err
}

// storedBody gives up on a read that brings nothing for too long. One that
// nobody reads, of a video in pause, is left alone.
type storedBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (s *storedBody) Read(p []byte) (int, error) {
	t := time.AfterFunc(storedWait, s.cancel)
	defer t.Stop()
	return s.ReadCloser.Read(p)
}

func (s *storedBody) Close() error {
	defer s.cancel()
	return s.ReadCloser.Close()
}
