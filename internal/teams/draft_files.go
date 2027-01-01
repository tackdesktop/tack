package teams

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	vclip "github.com/some-du6e/clack/internal/clip"
)

// draftStore keeps the files of drafts, sealed as the messages are (archive.go): what was
// attached and not sent has no other copy.
type draftStore struct {
	a *Archive

	mu   sync.Mutex // what was read last, for a clip that plays asks for it bit by bit
	at   string
	last []byte
	drop *time.Timer
}

// draftHeld is how long that stays.
const draftHeld = 30 * time.Second

var draftName = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s *draftStore) Put(data []byte) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	at := hex.EncodeToString(b[:])
	if jpeg := vclip.Poster(data); jpeg != nil { // a clip's: where it is sent asks for it
		if err := s.a.seal(at+coverExt, jpeg); err != nil {
			return "", err
		}
	}
	return at, s.a.seal(at, data)
}

// coverExt ends the name of a clip's picture, beside the clip.
const coverExt = ".cover"

func (s *draftStore) read(name string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(s.a.dir, name))
	if err != nil {
		return nil, err
	}
	return s.a.unseal(b, name)
}

func (s *draftStore) Get(at string) []byte {
	if !draftName.MatchString(at) {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.at != at {
		b, err := s.read(at)
		if err != nil {
			log.Printf("teams: arquivo de rascunho: %v", err)
			return nil
		}
		if jpeg := s.Cover(at); jpeg != nil {
			vclip.KeepPosterJPEG(b, jpeg)
		}
		s.at, s.last = at, b
	}
	if s.drop == nil {
		s.drop = time.AfterFunc(draftHeld, s.let)
	}
	s.drop.Reset(draftHeld)
	return s.last
}

func (s *draftStore) let() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.at, s.last = "", nil
}

func (s *draftStore) Cover(at string) []byte {
	if !draftName.MatchString(at) {
		return nil
	}
	b, err := s.read(at + coverExt)
	if err != nil {
		return nil
	}
	return b
}

func (s *draftStore) Has(at string) bool {
	if !draftName.MatchString(at) {
		return false
	}
	i, err := os.Stat(filepath.Join(s.a.dir, at))
	return err == nil && i.Mode().IsRegular()
}

func (s *draftStore) Only(at []string) {
	s.mu.Lock()
	if !slices.Contains(at, s.at) {
		s.at, s.last = "", nil
	}
	s.mu.Unlock()
	es, err := os.ReadDir(s.a.dir)
	if err != nil {
		return
	}
	for _, e := range es {
		if e.Name() != draftMark && !slices.Contains(at, strings.TrimSuffix(e.Name(), coverExt)) {
			_ = os.Remove(filepath.Join(s.a.dir, e.Name()))
		}
	}
}

// draftMark is sealed with the key that the others are.
const draftMark = "mark"

// own has the folder be of this key. What another sealed nobody reads again: the
// keychain has one, and it was made because there was none.
func (s *draftStore) own() error {
	ok, err := s.opens(draftMark)
	if ok || err != nil {
		return err
	}
	if ok, err = s.anyOpens(); err != nil {
		return err
	}
	if !ok {
		s.Only(nil)
	}
	return s.a.seal(draftMark, []byte("Tack"))
}

// opens reports whether what is called name is there and of this key. The error says that
// it can't be told now.
func (s *draftStore) opens(name string) (bool, error) {
	_, err := s.read(name)
	if at := new(fs.PathError); errors.As(err, &at) && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return err == nil, nil
}

// anyOpens reports whether the files there are of this key, by the smallest of them: it is
// only the mark that is gone.
func (s *draftStore) anyOpens() (bool, error) {
	es, err := os.ReadDir(s.a.dir)
	if err != nil {
		return false, err
	}
	size := map[string]int64{}
	var names []string
	for _, e := range es {
		if i, err := e.Info(); err == nil && draftName.MatchString(strings.TrimSuffix(e.Name(), coverExt)) {
			names, size[e.Name()] = append(names, e.Name()), i.Size()
		}
	}
	slices.SortFunc(names, func(a, b string) int { return cmp.Compare(size[a], size[b]) })
	for _, name := range names[:min(len(names), 3)] { // one may be damaged
		if ok, err := s.opens(name); ok || err != nil {
			return ok, err
		}
	}
	return false, nil
}

// KeepDraftFiles has the files of drafts stay in dir for the next start, with the key of
// the messages. Without a key they last until the app closes, and dir goes: that is for
// who wants none kept. When there is no key for now, don't call it: dir stays as it is,
// and the drafts go on saying what they have there.
func (b *Bridge) KeepDraftFiles(dir string, key []byte) error {
	b.saveMu.Lock()
	defer b.saveMu.Unlock()
	w := b.sess.World
	if key == nil {
		w.LeaveFiles()
		w.KeepFiles(nil)
		return os.RemoveAll(dir)
	}
	a, err := openArchive(dir, key, 0)
	if err != nil {
		return err
	}
	s := &draftStore{a: a}
	if err := s.own(); err != nil {
		return err
	}
	w.KeepFiles(s)
	return nil
}
