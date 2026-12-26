package teams

import (
	"encoding/binary"
	"errors"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/harfbuzz"

	"github.com/some-du6e/clack/internal/emoji"
)

const appleEmoji = "/System/Library/Fonts/Apple Color Emoji.ttc"

// emojiFont reads emoji pictures from the system's own font, so none are
// downloaded. The pictures (some 180 MB) stay in the file: only the glyphs
// drawn are read.
type emojiFont struct {
	mu     sync.Mutex
	f      *os.File
	shaper *harfbuzz.Font
	strike int64 // the picture set used
	glyphs int
	bad    error // a read that failed: the file, not the emoji
}

// noPictures hides the picture table from the font parser, which would
// load it whole.
type noPictures struct {
	*os.File
	at int64 // where the table's name is
}

func (n noPictures) ReadAt(p []byte, off int64) (int, error) {
	c, err := n.File.ReadAt(p, off)
	n.hide(p[:c], off)
	return c, err
}

func (n noPictures) Read(p []byte) (int, error) {
	off, err := n.File.Seek(0, 1)
	if err != nil {
		return 0, err
	}
	c, err := n.File.Read(p)
	n.hide(p[:c], off)
	return c, err
}

func (n noPictures) hide(p []byte, off int64) {
	for i := range int64(4) {
		if at := n.at + i - off; at >= 0 && at < int64(len(p)) {
			p[at] = 'x'
		}
	}
}

// systemEmoji is the system's emoji font, opened when first needed. A failure
// isn't kept: one bad open or read must not leave every emoji broken until
// the app is closed.
var systemEmoji = emojiSource{path: appleEmoji}

type emojiSource struct {
	mu    sync.Mutex
	path  string
	font  *emojiFont
	again time.Time // after a failure: not before
}

const emojiRetry = 2 * time.Second

func (s *emojiSource) png(rs []rune) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for range 2 {
		if s.font == nil {
			if time.Now().Before(s.again) {
				return nil, false
			}
			f, err := newEmojiFont(s.path)
			if err != nil {
				s.failed(err)
				return nil, false
			}
			s.font = f
		}
		b, ok := s.font.png(rs)
		if s.font.bad == nil {
			return b, ok
		}
		// the file stopped answering: open it again, once
		log.Printf("teams: emoji font: %v; opening it again", s.font.bad)
		s.font.f.Close()
		s.font = nil
	}
	s.failed(errors.New("still unreadable"))
	return nil, false
}

func (s *emojiSource) failed(err error) {
	s.again = time.Now().Add(emojiRetry)
	if !errors.Is(err, os.ErrNotExist) { // not a Mac: nothing to say
		log.Printf("teams: emoji font: %v", err)
	}
}

func newEmojiFont(path string) (*emojiFont, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	e := &emojiFont{f: f}
	var bad error
	u32 := func(at int64) int64 {
		var b [4]byte
		if _, err := f.ReadAt(b[:], at); err != nil {
			bad = err
		}
		return int64(binary.BigEndian.Uint32(b[:]))
	}
	dir := u32(12) // the collection's first font
	var sbix, name, maxp int64
	for i := range u32(dir+4) >> 16 {
		rec := dir + 12 + i*16
		switch u32(rec) {
		case 0x73626978: // sbix
			sbix, name = u32(rec+8), rec
		case 0x6d617870: // maxp
			maxp = u32(rec + 8)
		}
	}
	if bad != nil || sbix == 0 || maxp == 0 {
		f.Close()
		return nil, errors.Join(errors.New("teams: no pictures in the emoji font"), bad)
	}
	e.glyphs = int(u32(maxp+4) >> 16)
	best := int64(0)
	for i := range u32(sbix + 4) {
		at := sbix + u32(sbix+8+i*4)
		ppem := u32(at) >> 16
		if e.strike == 0 || best < 64 && ppem > best || ppem >= 64 && ppem < best {
			e.strike, best = at, ppem
		}
	}
	// only the first: the collection's other font has the same pictures
	fonts, err := opentype.NewLoaders(noPictures{f, name})
	if err != nil || len(fonts) == 0 || bad != nil {
		f.Close()
		return nil, errors.Join(errors.New("teams: the emoji font can't be read"), err, bad)
	}
	face, err := font.NewFont(fonts[0])
	if err != nil {
		f.Close()
		return nil, err
	}
	e.shaper = harfbuzz.NewFont(font.NewFace(face))
	return e, nil
}

// png is the picture of a sequence of code points.
func (e *emojiFont) png(rs []rune) ([]byte, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	buf := harfbuzz.NewBuffer()
	buf.AddRunes(rs, 0, len(rs))
	buf.GuessSegmentProperties()
	buf.Shape(e.shaper, nil)
	gid := -1
	for _, g := range buf.Info {
		if d, ok := e.picture(int(g.Glyph), 0); ok && len(d) > 0 {
			if gid >= 0 {
				return nil, false // the font has no single picture for it
			}
			gid = int(g.Glyph)
		}
	}
	if gid < 0 {
		return nil, false
	}
	return e.picture(gid, 0)
}

func (e *emojiFont) picture(gid, depth int) ([]byte, bool) {
	if gid < 0 || gid >= e.glyphs || depth > 2 {
		return nil, false
	}
	var o [8]byte
	if _, err := e.f.ReadAt(o[:], e.strike+4+int64(gid)*4); err != nil {
		e.bad = err
		return nil, false
	}
	from, to := int64(binary.BigEndian.Uint32(o[:])), int64(binary.BigEndian.Uint32(o[4:]))
	if to-from <= 8 || to-from > 1<<20 {
		return nil, false
	}
	b := make([]byte, to-from)
	if _, err := e.f.ReadAt(b, e.strike+from); err != nil {
		e.bad = err
		return nil, false
	}
	switch string(b[4:8]) {
	case "png ":
		return b[8:], true
	case "dupe":
		if len(b) >= 10 {
			return e.picture(int(binary.BigEndian.Uint16(b[8:])), depth+1)
		}
	}
	return nil, false
}

// Emoji is the picture for a standard emoji's address, from the system's
// font; ok is false where there is none.
func Emoji(raw string) ([]byte, bool) {
	rest, ok := emoji.TrimCDN(raw)
	if !ok {
		return nil, false
	}
	_, file, _ := strings.Cut(rest, "/")
	var rs []rune
	for _, p := range strings.Split(strings.TrimSuffix(strings.TrimSuffix(file, ".png"), "@2x"), "-") {
		r, err := strconv.ParseUint(p, 16, 32)
		if err != nil {
			return nil, false
		}
		rs = append(rs, rune(r))
	}
	return systemEmoji.png(rs)
}
