package teams

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	vclip "github.com/some-du6e/clack/internal/clip"
)

// draftStore keeps the files of drafts, sealed as the messages are (archive.go): what was
// attached and not sent has no other copy.
type draftStore struct{ a *Archive }

var draftName = regexp.MustCompile(`^[0-9a-f]{32}$`)

func (s draftStore) Put(data []byte) (string, error) {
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

func (s draftStore) read(name string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(s.a.dir, name))
	if err != nil {
		return nil, err
	}
	return s.a.unseal(b, name)
}

func (s draftStore) Get(at string) []byte {
	if !draftName.MatchString(at) {
		return nil
	}
	b, err := s.read(at)
	if err != nil {
		log.Printf("teams: arquivo de rascunho: %v", err)
		return nil
	}
	if jpeg := s.Cover(at); jpeg != nil {
		vclip.KeepPosterJPEG(b, jpeg)
	}
	return b
}

func (s draftStore) Cover(at string) []byte {
	if !draftName.MatchString(at) {
		return nil
	}
	b, err := s.read(at + coverExt)
	if err != nil {
		return nil
	}
	return b
}

func (s draftStore) Has(at string) bool {
	if !draftName.MatchString(at) {
		return false
	}
	i, err := os.Stat(filepath.Join(s.a.dir, at))
	return err == nil && i.Mode().IsRegular()
}

func (s draftStore) Only(at []string) {
	es, err := os.ReadDir(s.a.dir)
	if err != nil {
		return
	}
	for _, e := range es {
		if !slices.Contains(at, strings.TrimSuffix(e.Name(), coverExt)) {
			_ = os.Remove(filepath.Join(s.a.dir, e.Name()))
		}
	}
}

// KeepDraftFiles has the files of drafts stay in dir for the next start, with the key of
// the messages. Without a key they last until the app closes, and dir goes.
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
		w.KeepFiles(nil)
		return err
	}
	w.KeepFiles(draftStore{a})
	return nil
}
