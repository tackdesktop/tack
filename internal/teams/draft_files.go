package teams

import (
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	return at, s.a.seal(at, data)
}

func (s draftStore) Get(at string) []byte {
	if !draftName.MatchString(at) {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(s.a.dir, at))
	if err == nil {
		b, err = s.a.unseal(b, at)
	}
	if err != nil {
		log.Printf("teams: arquivo de rascunho: %v", err)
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
		if !slices.Contains(at, e.Name()) {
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
