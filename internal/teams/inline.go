package teams

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/photo"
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
	storedFor   = 30 * time.Minute // what it said is good for
	storedNot   = 2 * time.Minute  // that it can't be read, the first time
	storedKeep  = 1000
	inlinedKeep = 2000
	copiedKeep  = 32 << 20 // of the copies that come in the messages themselves
	posterSide  = 1280
	posterMost  = 10 << 20
	gifMost     = 8 << 20          // of one that moves in the conversation
	posterWait  = 10 * time.Second // the other pictures wait behind it
)

var storedWait = 30 * time.Second

// storedSlot is the answer for one file. Who is in asking asks; the rest is
// b.media1's.
type storedSlot struct {
	asking  chan struct{}
	f       storedFile
	err     error // errFileGone, or none
	at      time.Time
	refused int  // times in a row
	bySite  bool // for its site, and not for itself
	noCopy  bool // Teams has lost its own copy too
	missed  int  // times the first page of a document didn't come
	used    time.Time
}

// siteState is a site the sign-in gave no way into.
type siteState struct {
	refused   int // times in a row
	at, until time.Time
	shut      bool // it is about the site, and not about the viewer's whole session
}

// errSiteWaits is for a site that is let alone for now: nobody knows yet whose
// the trouble is.
var errSiteWaits = errors.New("teams: sem acesso ao site do arquivo agora")

// stands is for how long the answer is good.
func (s *storedSlot) stands() time.Duration {
	if s.err == nil {
		return storedFor
	}
	if s.bySite {
		return 0 // the site's own wait
	}
	return min(storedNot<<min(s.refused-1, 5), time.Hour)
}

// inlineFile is one a message shows: its place there, and Teams' own copy of it
// as a picture, when it has one.
type inlineFile struct {
	link, ch, ts, id string
	copied           string
	kind             string
	at               string // where its picture is asked for
	w, h             int    // as the message said, or 0
	seen             time.Time
}

var (
	pictureKinds = []string{"png", "jpg", "jpeg", "gif", "webp", "bmp", "heic", "heif", "tif", "tiff"}
	videoKinds   = map[string]string{"mp4": "video/mp4", "mov": "video/quicktime", "m4v": "video/x-m4v"}
	// paperKinds are of documents whose first page SharePoint makes a picture of.
	paperKinds = []string{"pdf", "doc", "docx", "docm", "odt", "rtf", "ppt", "pptx", "pptm", "pps", "ppsx", "odp", "xls", "xlsx", "xlsm", "ods"}
)

// InStorage reports the address of a file kept in SharePoint or OneDrive.
func InStorage(link string) bool {
	u, err := url.Parse(link)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && strings.HasSuffix(strings.ToLower(u.Hostname()), ".sharepoint.com")
}

// inline makes the pictures and videos among files, those of ts in ch, ones the
// message shows, and gives documents their first page.
func (b *Bridge) inline(ch, ts string, files []slack.File) []slack.File {
	for i := range files {
		f := &files[i]
		copied, w, h := f.Thumb360, f.Thumb360W, f.Thumb360H // filesOf's: Teams' address
		f.Thumb360, f.Thumb360W, f.Thumb360H = "", 0, 0
		if f.ExternalType != "onedrive" || !InStorage(f.URLPrivate) {
			continue
		}
		if paper := slices.Contains(paperKinds, f.Filetype); paper && b.remote != nil {
			copied, w, h = "", 0, 0
		} else if paper || !slices.Contains(pictureKinds, f.Filetype) && videoKinds[f.Filetype] == "" {
			continue
		}
		key := slackID("", "stored:"+ch+ts+f.ID+f.URLPrivate)
		in := inlineFile{link: f.URLPrivate, ch: ch, ts: ts, id: f.ID, copied: copied, kind: f.Filetype, at: b.base + "img/teams/media/" + key, w: w, h: h, seen: time.Now()}
		b.keepInline(key, in)
		known, gone, noCopy := b.storedKnown(f.URLPrivate)
		if gone = gone || in.unseen(known); !gone || in.still() && copied != "" && !noCopy {
			in.show(f, known)
		}
	}
	return files
}

func (b *Bridge) keepInline(key string, in inlineFile) {
	b.media1.Lock()
	defer b.media1.Unlock()
	if b.inlined == nil {
		b.inlined = map[string]inlineFile{}
	}
	b.inlined[key] = in
	size := 0
	for _, in := range b.inlined {
		size += len(in.copied)
	}
	if len(b.inlined) > inlinedKeep || size > copiedKeep {
		dropOldest(b.inlined, func(in inlineFile) time.Time { return in.seen })
	}
}

// dropOldest leaves out a quarter of m, what was of use the longest ago.
func dropOldest[V any](m map[string]V, when func(V) time.Time) {
	keys := slices.SortedFunc(maps.Keys(m), func(x, y string) int { return when(m[x]).Compare(when(m[y])) })
	for _, k := range keys[:(len(keys)+3)/4] {
		delete(m, k)
	}
}

// still reports a picture that Teams' copy shows as well as the file does.
func (in inlineFile) still() bool {
	return videoKinds[in.kind] == "" && in.kind != "gif" && !in.paper()
}

// paper reports a document, which the message has as a card with its first page.
func (in inlineFile) paper() bool { return slices.Contains(paperKinds, in.kind) }

// foreign reports a picture that only the system opens: there is the one that SharePoint, or
// Teams, makes of it to be seen in the conversation.
func (in inlineFile) foreign() bool {
	return slices.Contains([]string{"heic", "heif", "tif", "tiff"}, in.kind)
}

// unseen is whether there is nothing to be seen of it, as SharePoint said.
func (in inlineFile) unseen(s storedFile) bool {
	return (in.foreign() || in.paper()) && in.copied == "" && s.At != "" && s.Poster == ""
}

// show makes f one the message shows, as far as it is known.
func (in inlineFile) show(f *slack.File, known storedFile) {
	if in.paper() {
		f.ThumbPDF = in.at
	} else if videoKinds[in.kind] == "" {
		f.Mimetype = "image/" + cmp.Or(map[string]string{"jpg": "jpeg", "tif": "tiff"}[in.kind], in.kind)
		f.Thumb360, f.Thumb720 = in.at, in.at
		known.W, known.H = orSize(known.W, in.w, 480), orSize(known.H, in.h, 320)
	} else {
		f.Mimetype, f.MP4 = videoKinds[in.kind], f.URLPrivate
		f.Video = &slack.FileVideo{Outputs: json.RawMessage(`["mp4"]`)} // Slack's mark of an outside file that plays
		f.ThumbVideo = in.at
		known.W, known.H = orSize(known.W, in.w, 1280), orSize(known.H, in.h, 720)
	}
	measure(f, known)
}

// reconsider asks again for the files that messages have as cards, each at its
// time: access may have come since. One pass at a time.
func (b *Bridge) reconsider(ctx context.Context) {
	links := b.cardsDue(10)
	if len(links) == 0 || !b.looking.TryLock() {
		return
	}
	go func() {
		defer b.looking.Unlock()
		for _, link := range links {
			if _, err := b.stored(ctx, link, false); err != nil && !errors.Is(err, errFileGone) {
				return
			}
		}
	}()
}

func (b *Bridge) cardsDue(most int) (out []string) {
	b.media1.Lock()
	defer b.media1.Unlock()
	shown := map[string]bool{}
	for _, in := range b.inlined {
		shown[in.link] = true
	}
	for link, s := range b.storage {
		if s.err == nil || !shown[link] || time.Since(s.at) < s.stands() {
			continue
		}
		if st := b.sites[siteOf(link)]; st != nil && time.Until(st.until) > 0 {
			continue
		}
		out = append(out, link)
	}
	slices.SortFunc(out, func(x, y string) int { return b.storage[x].at.Compare(b.storage[y].at) })
	return out[:min(most, len(out))]
}

// showAgain has every message with link show the file it had as a card.
func (b *Bridge) showAgain(link string, s storedFile) {
	b.media1.Lock()
	var all []inlineFile
	for _, in := range b.inlined {
		if in.link == link {
			all = append(all, in)
		}
	}
	b.media1.Unlock()
	for _, in := range all {
		b.changeInline(in, func(f *slack.File) bool {
			if pictured(f) || in.unseen(s) {
				return false
			}
			in.show(f, s)
			b.withText(f)
			return true
		})
	}
}

func siteOf(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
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
	if s.W > 0 && s.H > 0 && f.ThumbPDF == "" {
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

// pictured reports one that its message shows something of.
func pictured(f *slack.File) bool { return f.Mimetype != "" || f.ThumbPDF != "" }

// asCard leaves f as any other document: the viewer can't read it here.
func asCard(f *slack.File) {
	f.ThumbPDF = ""
	f.Mimetype, f.MP4, f.Video, f.DurationMS = "", "", nil, 0
	f.ThumbVideo, f.ThumbVideoW, f.ThumbVideoH, f.OriginalW, f.OriginalH = "", 0, 0, 0, 0
	f.Thumb360, f.Thumb360W, f.Thumb360H, f.Thumb720, f.Thumb720W, f.Thumb720H = "", 0, 0, "", 0, 0
}

// changeInline changes the file where its message shows it, when change has news.
// Those of a gallery are read at the same time, so each writes only its own.
func (b *Bridge) changeInline(in inlineFile, change func(*slack.File) bool) {
	m, ok := b.sess.World.Message(in.ch, in.ts)
	f := fileIn(&m, in.id)
	if !ok || f == nil || !change(f) {
		return
	}
	b.sess.World.Change(in.ch, in.ts, func(m *slack.Message) {
		if f := fileIn(m, in.id); f != nil {
			change(f)
		}
	})
}

// fileIn is a file of m, or of one it forwards, to be changed: what was read of
// m before keeps its own.
func fileIn(m *slack.Message, id string) *slack.File {
	its := func(f slack.File) bool { return f.ID == id }
	if i := slices.IndexFunc(m.Files, its); i >= 0 {
		m.Files = slices.Clone(m.Files)
		return &m.Files[i]
	}
	for i := range m.Attachments {
		if j := slices.IndexFunc(m.Attachments[i].Files, its); j >= 0 {
			m.Attachments = slices.Clone(m.Attachments)
			a := &m.Attachments[i]
			a.Files = slices.Clone(a.Files)
			return &a.Files[j]
		}
	}
	return nil
}

// poster is the picture of one a message shows, asked for when it is on screen:
// what the message couldn't say of it is read then too.
func (b *Bridge) poster(ctx context.Context, in inlineFile) ([]byte, string, bool) {
	lost := true // Teams' copy, as far as it is known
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
		var said statusError
		lost = errors.As(err, &said) && slices.Contains([]int{http.StatusForbidden, http.StatusNotFound, http.StatusGone}, said.status)
		return data, kind, err == nil && len(data) > 0
	}
	if in.still() || b.remote == nil {
		if data, kind, ok := ofTeams(); ok || b.remote == nil {
			if c, _, err := image.DecodeConfig(bytes.NewReader(data)); ok && in.w == 0 && err == nil { // the message didn't say its shape
				b.learnSize(in.link, c.Width, c.Height)
				b.changeInline(in, func(f *slack.File) bool { return measure(f, storedFile{W: c.Width, H: c.Height}) })
			}
			return data, kind, ok
		}
	}
	asking, done := context.WithTimeout(ctx, posterWait)
	s, err := b.stored(asking, in.link, false)
	done()
	switch {
	case errors.Is(err, errFileGone):
		if in.still() && !lost { // the copy may come yet
			return nil, "", false
		}
		b.media1.Lock()
		b.storedSlotLocked(in.link).noCopy = in.still()
		b.media1.Unlock()
		b.changeInline(in, func(f *slack.File) bool {
			showed := pictured(f)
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
		data, err := b.remote.stored(ctx, s.Poster, posterMost)
		if err == nil {
			return data, http.DetectContentType(data), true
		}
		var said statusError
		if !in.paper() || !errors.As(err, &said) || !b.noPage(in.link, said.status) {
			return ofTeams()
		}
	}
	if (in.foreign() || in.paper()) && lost { // there is nothing of it to be seen here
		b.changeInline(in, func(f *slack.File) bool {
			showed := pictured(f)
			asCard(f)
			return showed
		})
		return nil, "", false
	}
	return ofTeams()
}

// Picture is a picture kept in SharePoint as it was sent, or Teams' copy of it. One that only
// the system opens is a JPEG, or else what the conversation shows of it.
func (b *Bridge) Picture(ctx context.Context, link string) ([]byte, error) {
	data, err := b.Document(ctx, link)
	if err == nil && photo.Foreign(data) {
		if data, err = photo.JPEG(ctx, data); err != nil {
			log.Printf("teams: abrir foto: %v", err)
		}
	}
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
	if b.remote != nil {
		if s, err := b.stored(ctx, link, false); err == nil && s.Poster != "" {
			if data, err := b.remote.stored(ctx, s.Poster, posterMost); err == nil {
				return data, nil
			}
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
	if isClip(link) {
		if data := b.clipKept(link); data != nil && off >= 0 && off <= int64(len(data)) {
			return io.NopCloser(bytes.NewReader(data[off:])), slack.RangeInfo{Status: 206, Total: int64(len(data)), Seekable: true}, nil
		}
		return b.remote.clipFrom(ctx, link, off)
	}
	for again := false; ; again = true {
		s, err := b.stored(ctx, link, again)
		if err != nil {
			return nil, none, err
		}
		body, info, err := b.remote.storedFrom(ctx, s.At, off)
		var st statusError
		if lapsed := errors.As(err, &st) && (st.status/100 == 3 || slices.Contains([]int{401, 403, 404, 410}, st.status)); !lapsed {
			return body, info, err
		} else if again {
			return nil, none, errFileGone
		}
	}
}

func (b *Bridge) storedSlotLocked(link string) *storedSlot {
	s := b.storage[link]
	if s == nil {
		if b.storage == nil {
			b.storage = map[string]*storedSlot{}
		}
		s = &storedSlot{asking: make(chan struct{}, 1)}
		b.storage[link] = s
	}
	s.used = time.Now()
	if len(b.storage) > storedKeep {
		dropOldest(b.storage, func(s *storedSlot) time.Time { return s.used })
	}
	return s
}

// storedKnown is what was read of link before, without waiting for anything:
// gone when it couldn't be, and noCopy when Teams' own isn't there either.
func (b *Bridge) storedKnown(link string) (f storedFile, gone, noCopy bool) {
	b.media1.Lock()
	defer b.media1.Unlock()
	s := b.storedSlotLocked(link)
	return s.f, s.err != nil, s.noCopy
}

// noPage notes that the first page of link didn't come, and reports whether there is none: the
// document is locked, or SharePoint can't open it either. What may be SharePoint too busy is
// believed the third time.
func (b *Bridge) noPage(link string, status int) bool {
	b.media1.Lock()
	defer b.media1.Unlock()
	s := b.storedSlotLocked(link)
	s.missed++
	if busy := status/100 == 5 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests; busy && s.missed < 3 {
		return false
	}
	s.f.Poster = ""
	return true
}

// learnSize keeps the shape of a picture SharePoint wasn't asked about.
func (b *Bridge) learnSize(link string, w, h int) {
	b.media1.Lock()
	defer b.media1.Unlock()
	if s := b.storedSlotLocked(link); s.f.W == 0 {
		s.f.W, s.f.H = w, h
	}
}

// stored is what SharePoint says of link, now when again.
func (b *Bridge) stored(ctx context.Context, link string, again bool) (storedFile, error) {
	b.media1.Lock()
	s := b.storedSlotLocked(link)
	b.media1.Unlock()
	select {
	case s.asking <- struct{}{}:
		defer func() { <-s.asking }()
	case <-ctx.Done():
		return storedFile{}, ctx.Err()
	}
	site := siteOf(link)
	b.media1.Lock()
	f, err := s.f, s.err
	good := !s.at.IsZero() && time.Since(s.at) < s.stands() && (err != nil || !again)
	waits, shut := false, false
	if st := b.sites[site]; st != nil && time.Until(st.until) > 0 {
		waits, shut = !st.shut, st.shut
	}
	b.media1.Unlock()
	switch {
	case good:
		return f, err
	case waits:
		return storedFile{}, errSiteWaits
	case shut:
		err = errFileGone
	default:
		ctx, cancel := context.WithTimeout(ctx, storedWait)
		defer cancel()
		f, err = b.remote.describe(ctx, link)
	}
	b.media1.Lock()
	defer b.media1.Unlock()
	var noToken signInError
	switch {
	case errors.As(err, &noToken):
		shut = b.siteRefusedLocked(site, noToken)
		if !shut {
			break
		}
		err = errFileGone
	case err == nil || errors.Is(err, errFileGone) && !shut:
		delete(b.sites, site)
	}
	if err != nil && !errors.Is(err, errFileGone) { // not its answer: the next one asks
		if s.err != nil {
			s.at = time.Now() // and a card waits its turn again
		}
		return storedFile{}, err
	}
	if err != nil {
		s.err, s.at, s.bySite = errFileGone, time.Now(), shut
		if !shut {
			s.refused++
		}
		return storedFile{}, s.err
	}
	if f.W == 0 {
		f.W, f.H = s.f.W, s.f.H
	}
	if s.err != nil {
		go b.showAgain(link, f)
	}
	s.f, s.err, s.at, s.refused, s.bySite, s.noCopy = f, nil, time.Now(), 0, false, false
	return f, nil
}

// siteRefusedLocked notes that the sign-in gave no way into site, and reports
// whether that is the site's: another organization's, or one the company keeps
// from here. What may be the viewer's session gone, or a network that answers
// for everybody, is the site's only when it is so again after a while in which
// Teams answered.
func (b *Bridge) siteRefusedLocked(site string, e signInError) bool {
	st := b.sites[site]
	if st == nil {
		if b.sites == nil {
			b.sites = map[string]*siteState{}
		}
		st = &siteState{}
		b.sites[site] = st
	}
	st.shut = st.shut || e.ofSite() || st.refused > 0 && b.remote.answered.Load() > st.at.UnixNano()
	st.refused, st.at = st.refused+1, time.Now()
	wait := storedNot
	if st.shut {
		wait = storedFor
	}
	st.until = st.at.Add(wait)
	return st.shut
}

// describe reads what SharePoint says of the file link leads to.
func (r *Remote) describe(ctx context.Context, link string) (storedFile, error) {
	if !InStorage(link) {
		return storedFile{}, errFileGone
	}
	u, _ := url.Parse(link)
	host := strings.ToLower(u.Hostname())
	site := "https://" + host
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
	if !allowedDownload(f.At, host) {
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
