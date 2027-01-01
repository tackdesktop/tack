package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/emoji"
	"github.com/some-du6e/clack/internal/teams"
)

// A standard emoji's picture has a public address. In Tack it must still
// come from this computer: the network is closed to it.
func TestEmojiDoesNotNeedTheNetwork(t *testing.T) {
	if _, err := os.Stat("/System/Library/Fonts/Apple Color Emoji.ttc"); err != nil {
		t.Skip("not a Mac")
	}
	demo.LockNetwork()
	b := teams.New(teams.Fixture(time.Now()), func(string, string, any) {})
	ln, err := teams.Listen()
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Serve(ln); err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	old := tack
	defer func() { tack = old }()
	tack = &tackRun{ctx: context.Background(), bridge: b, creds: b.Session().Creds()}
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	load := pictures(session{c: c, creds: tack.creds}, nil)
	for _, stem := range []string{"1f602", "1f6a8", "1f534"} {
		if d, err := load(context.Background(), emoji.URL(stem, "")); err != nil || len(d) == 0 {
			t.Errorf("%s: %v", stem, err)
		}
	}
}
