package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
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
