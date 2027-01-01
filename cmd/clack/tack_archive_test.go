package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/teams"
)

// A keychain that doesn't answer isn't a reason to delete what drafts have: it is asked
// again. Who wants nothing kept has it deleted all the same.
func TestKeychainLate(t *testing.T) {
	demo.LockNetwork()
	key, again := archiveKey, keyAgain
	t.Cleanup(func() { archiveKey, keyAgain = key, again })
	for _, off := range []bool{false, true} {
		b := teams.New(teams.Fixture(time.Now()), func(string, string, any) {})
		ln, err := teams.Listen()
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Serve(ln); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.Close)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		r := &tackRun{ctx: ctx, bridge: b}
		r.start.dir = t.TempDir()
		drafts := filepath.Join(r.start.dir, "drafts")
		old := filepath.Join(drafts, "0123456789abcdef0123456789abcdef")
		if err := errors.Join(os.MkdirAll(drafts, 0o700), os.WriteFile(old, []byte("sealed"), 0o600)); err != nil {
			t.Fatal(err)
		}
		if off {
			if err := os.WriteFile(keeping{r}.file(), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		asked, answer := make(chan bool, 9), make(chan bool)
		archiveKey = func(context.Context) ([]byte, error) {
			asked <- true
			if len(asked) < 3 {
				return nil, errors.New("locked")
			}
			<-answer
			return bytes.Repeat([]byte{7}, 32), nil
		}
		keyAgain = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
		r.keepMessages()
		there := func(p string) bool { _, err := os.Stat(p); return err == nil }
		if off {
			time.Sleep(20 * time.Millisecond)
			if there(drafts) || len(asked) != 1 {
				t.Errorf("not wanted: there %v, asked %d times", there(drafts), len(asked))
			}
			continue
		}
		for end := time.Now().Add(5 * time.Second); len(asked) < 3 && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		if !there(old) {
			t.Error("deleted while the keychain didn't answer")
		}
		close(answer)
		for end := time.Now().Add(5 * time.Second); !there(filepath.Join(drafts, "mark")) && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		if !there(filepath.Join(drafts, "mark")) {
			t.Error("it answered, and nothing is kept")
		}
	}
}

// A folder that can't be read at first is tried again, and whoever answers last in
// Preferences is who counts.
func TestKeepAgain(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads anything")
	}
	demo.LockNetwork()
	key, again := archiveKey, keyAgain
	t.Cleanup(func() { archiveKey, keyAgain = key, again })
	archiveKey = func(context.Context) ([]byte, error) { return bytes.Repeat([]byte{7}, 32), nil }
	keyAgain = []time.Duration{time.Millisecond, 20 * time.Millisecond, 50 * time.Millisecond, time.Second}
	b := teams.New(teams.Fixture(time.Now()), func(string, string, any) {})
	ln, err := teams.Listen()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Serve(ln); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	r := &tackRun{ctx: t.Context(), bridge: b}
	r.start.dir = t.TempDir()
	drafts := filepath.Join(r.start.dir, "drafts")
	mark := filepath.Join(drafts, "mark")
	there := func(p string) bool { _, err := os.Stat(p); return err == nil }
	if err := r.keepDrafts(bytes.Repeat([]byte{7}, 32)); err != nil || !there(mark) {
		t.Fatal(err)
	}
	_ = os.Chmod(mark, 0)
	lines := &logLines{}
	log.SetOutput(lines)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	r.keepMessages()
	_ = os.Chmod(mark, 0o600)
	for end := time.Now().Add(5 * time.Second); !lines.has("agora dá") && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if !lines.has("agora dá") {
		t.Error("it isn't tried again")
	}

	k := keeping{r}
	for _, last := range []bool{false, true} {
		var all sync.WaitGroup
		for i := range 8 {
			all.Add(1)
			go func() {
				defer all.Done()
				if err := k.Set(i%2 == 0); err != nil {
					t.Error(err)
				}
			}()
		}
		all.Wait()
		if err := k.Set(last); err != nil {
			t.Fatal(err)
		}
		if k.On() != last || there(mark) != last {
			t.Errorf("the last answer is %v: on %v, files kept %v", last, k.On(), there(mark))
		}
	}
	if err := errors.Join(k.Set(false), r.keepDraftsIfOn(r.sealed)); err != nil || there(mark) {
		t.Errorf("a try after no: %v, files kept %v", err, there(mark))
	}
}

type logLines struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *logLines) has(s string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Contains(l.b.Bytes(), []byte(s))
}
