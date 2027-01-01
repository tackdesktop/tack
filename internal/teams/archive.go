package teams

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// The last messages of the conversations the viewer opened, so they show
// before Teams answers. On disk they are encrypted with a key that is kept
// elsewhere (cmd/clack: the system's keychain), under names that say nothing.
// What is shown from here is checked against Teams as soon as it answers.

const (
	archiveKeep  = 100                 // messages of a conversation
	archiveFiles = 300                 // conversations
	archiveAge   = 30 * 24 * time.Hour // since it was last written
	archiveEvery = 20 * time.Second
)

// Archive keeps conversations in a directory.
type Archive struct {
	dir  string
	key  []byte
	aead cipher.AEAD
	most int // messages of a conversation

	mu      sync.Mutex
	pending map[string]pendingPage
	closed  bool
}

type pendingPage struct {
	raws  []rawMessage
	whole bool // what is on disk doesn't join up with these
}

// NewArchive opens the archive at dir with a 32-byte key.
func NewArchive(dir string, key []byte) (*Archive, error) {
	a, err := openArchive(dir, key, archiveKeep)
	if err == nil {
		a.prune(time.Now())
	}
	return a, err
}

func openArchive(dir string, key []byte, most int) (*Archive, error) {
	c, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(c)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	a := &Archive{dir: dir, key: slices.Clone(key), aead: g, most: most, pending: map[string]pendingPage{}}
	return a, nil
}

func (a *Archive) name(conv string) string {
	h := sha256.Sum256(append(slices.Clone(a.key), conv...))
	return hex.EncodeToString(h[:20])
}

func (a *Archive) read(conv string) []rawMessage {
	if a == nil {
		return nil
	}
	name := a.name(conv)
	path := filepath.Join(a.dir, name)
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	raws, err := a.open(b, name)
	if err != nil { // another key, or a torn file: of no use to anybody
		_ = os.Remove(path)
		return nil
	}
	return raws
}

func (a *Archive) open(b []byte, name string) ([]rawMessage, error) {
	plain, err := a.unseal(b, name)
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(bytes.NewReader(plain))
	if err != nil {
		return nil, err
	}
	var raws []rawMessage
	err = json.NewDecoder(io.LimitReader(z, 64<<20)).Decode(&raws)
	return raws, err
}

func (a *Archive) write(conv string, raws []rawMessage) error {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if err := json.NewEncoder(z).Encode(raws); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return a.seal(a.name(conv), buf.Bytes())
}

func (a *Archive) unseal(b []byte, name string) ([]byte, error) {
	n := a.aead.NonceSize()
	if len(b) < n {
		return nil, errors.New("short")
	}
	return a.aead.Open(nil, b[:n], b[n:], []byte(name))
}

// seal writes plain in the file name, which it can't be moved from.
func (a *Archive) seal(name string, plain []byte) error {
	nonce := make([]byte, a.aead.NonceSize(), a.aead.NonceSize()+len(plain)+a.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	path := filepath.Join(a.dir, name)
	if err := os.WriteFile(path+".tmp", a.aead.Seal(nonce, nonce, plain, []byte(name)), 0o600); err != nil {
		_ = os.Remove(path + ".tmp")
		return err
	}
	return os.Rename(path+".tmp", path)
}

// add notes messages of conv for the next flush. whole: they replace what
// is on disk instead of joining it.
func (a *Archive) add(conv string, raws []rawMessage, whole bool) {
	if a == nil || len(raws) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.pending[conv]
	if whole {
		p = pendingPage{whole: true}
	}
	p.raws = fold(p.raws, raws, a.most)
	a.pending[conv] = p
}

// replace has conv be raws and nothing else.
func (a *Archive) replace(conv string, raws []rawMessage) {
	if a == nil {
		return
	}
	if len(raws) > 0 {
		a.add(conv, raws, true)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.pending, conv)
	_ = os.Remove(filepath.Join(a.dir, a.name(conv)))
}

// fold joins two sets of messages, the newer version of each, newest first.
func fold(old, now []rawMessage, most int) []rawMessage {
	at := map[string]rawMessage{}
	for _, m := range old {
		at[m.ID] = m
	}
	for i := len(now) - 1; i >= 0; i-- { // the newest version comes first
		at[now[i].ID] = now[i]
	}
	out := make([]rawMessage, 0, len(at))
	for _, m := range at {
		out = append(out, m)
	}
	slices.SortFunc(out, func(x, y rawMessage) int { return strings.Compare(y.ID, x.ID) })
	return out[:min(len(out), most)]
}

// Flush writes what changed.
func (a *Archive) Flush() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for conv, p := range a.pending {
		delete(a.pending, conv)
		if a.closed {
			continue
		}
		raws := p.raws
		if !p.whole {
			raws = fold(a.read(conv), raws, a.most)
		}
		if err := a.write(conv, raws); err != nil {
			log.Printf("teams: cache de mensagens: %v", err)
		}
	}
}

func (a *Archive) follow(ctx context.Context) {
	t := time.NewTicker(archiveEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.Flush()
		}
	}
}

// Reopen keeps messages again after a Wipe.
func (a *Archive) Reopen() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = false
	return os.MkdirAll(a.dir, 0o700)
}

// Wipe deletes every message kept and keeps no more.
func (a *Archive) Wipe() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	clear(a.pending)
	return os.RemoveAll(a.dir)
}

func (a *Archive) prune(now time.Time) {
	es, err := os.ReadDir(a.dir)
	if err != nil {
		return
	}
	type file struct {
		path string
		at   time.Time
	}
	var fs []file
	for _, e := range es {
		if i, err := e.Info(); err == nil && !e.IsDir() {
			fs = append(fs, file{filepath.Join(a.dir, e.Name()), i.ModTime()})
		}
	}
	slices.SortFunc(fs, func(x, y file) int { return y.at.Compare(x.at) })
	for i, f := range fs {
		if i >= archiveFiles || now.Sub(f.at) > archiveAge || strings.HasSuffix(f.path, ".tmp") {
			_ = os.Remove(f.path)
		}
	}
}

// ---- the bridge's side ----

// KeepMessages shows conversations from a before Teams answers, and keeps
// them there.
func (b *Bridge) KeepMessages(ctx context.Context, a *Archive) {
	b.archive = a
	go a.follow(ctx)
}

// KeepCalls keeps the transcripts of calls in dir, with the same key. They
// are apart from the messages, which Teams can always give again: these have
// no other copy, and only the viewer deletes them.
func (b *Bridge) KeepCalls(dir string, key []byte) error {
	a, err := openArchive(dir, key, 10000)
	if err != nil {
		return err
	}
	b.callStore = a
	b.restoreCalls()
	return nil
}

// Early reports whether what ch shows is from the disk, with Teams still to
// answer.
func (b *Bridge) early(ch string) bool {
	if b.archive == nil || b.remote == nil || b.remote.isOpen() {
		return false
	}
	st := b.state(ch)
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.kept != nil
}

// fromDisk shows what is kept of a conversation; false when nothing is.
func (b *Bridge) fromDisk(ch string) bool {
	conv, ok := b.convOf(ch)
	if b.archive == nil || !ok {
		return false
	}
	st := b.state(ch)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.kept != nil || st.done {
		return true
	}
	raws := b.archive.read(conv)
	if len(raws) == 0 {
		return false
	}
	b.merge(ch, raws)
	st.kept = []string{}
	for _, m := range raws {
		st.kept = append(st.kept, m.ID)
	}
	if ts, err := slackTS(raws[0].ID); err == nil { // Teams says what is unread
		b.sess.World.SetRead(ch, ts)
	}
	return true
}

const checkPages = 6

// check reads from Teams everything a conversation showed from the disk:
// edits, reactions and new messages come in, and what was deleted goes. It
// returns the next older page.
func (b *Bridge) check(ch, conv string, kept []string) (raws []rawMessage, older string, err error) {
	target, oldest := b.remote.messagesURL(conv, "", pageSize), slices.Min(kept)
	here := map[string]bool{}
	for n := 0; n < checkPages && target != ""; n++ {
		p, err := b.remote.messages(b.ctx, target)
		if err != nil {
			return nil, "", err
		}
		raws, target = append(raws, p.messages...), p.older
		reached := len(p.messages) == 0
		for _, m := range p.messages {
			here[m.ID] = true
			reached = reached || m.ID <= oldest
		}
		if reached {
			break
		}
	}
	for _, id := range kept {
		if !here[id] {
			if ts, err := slackTS(id); err == nil {
				b.sess.World.Remove(ch, ts)
			}
		}
	}
	for _, m := range raws {
		if tm, deleted, _ := b.gone(m); deleted {
			b.sess.World.Remove(ch, tm.TS)
		}
	}
	return raws, target, nil
}

func (b *Bridge) gone(raw rawMessage) (slack.Message, bool, error) {
	_, deleted, _ := raw.message()
	if !deleted {
		return slack.Message{}, false, nil
	}
	ts, err := slackTS(raw.ID)
	return slack.Message{TS: ts}, err == nil, err
}

// checkKept checks what is on show from the disk, before the client is told
// to read again.
func (b *Bridge) checkKept() {
	b.mu.Lock()
	var chs []string
	for ch, st := range b.loads {
		if st.mu.TryLock() {
			if st.kept != nil && !st.done {
				chs = append(chs, ch)
			}
			st.mu.Unlock()
		}
	}
	b.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		slots := make(chan struct{}, 4)
		for _, ch := range chs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				slots <- struct{}{}
				defer func() { <-slots }()
				_, _ = b.first(ch)
			}()
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(6 * time.Second): // the rest is checked when it is read
	case <-b.ctx.Done():
	}
}
