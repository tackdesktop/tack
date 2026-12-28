package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/fakeslack"
)

// What another app hands over waits for a conversation, lands in its draft
// and sends nothing; closing the switcher drops it.
func TestShareIn(t *testing.T) {
	fs, err := fakeslack.Start(fakeslack.Small)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	e := startEnv(t, fs, t.TempDir())
	e.waitReady()
	e.a.realFramed = true // as the window's loop says after its first real frame
	from, to := fs.ChannelIDs()[0], fs.ChannelIDs()[1]
	e.openChannel(from)
	var paths []string
	for _, n := range []string{"plan.txt", "notes.txt"} {
		p := filepath.Join(t.TempDir(), n)
		if err := os.WriteFile(p, []byte(n), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	box := func(ch string) composerBox { return e.a.convos[ch+"/"].comp.(composerBox) }
	asked := func() bool { return e.a.shared != nil && e.a.shared.pop != nil && e.a.searchPopoverAt() >= 0 }
	pick := func(ch string) {
		s := e.a.shared
		s.pop.(dismisser).Dismiss()
		shareHost{e.a, s}.Navigate("c/" + ch)
	}
	for _, p := range paths { // the Dock's: one at a time
		e.a.ShareIn("", []string{p})
	}
	e.until("the question", 5*time.Second, asked)
	if n := box(from).Attached(); n != 0 {
		t.Fatalf("%d files in the conversation that was open", n)
	}
	pick(to)
	e.until("the files in the draft", 10*time.Second, func() bool { return e.a.convos[to+"/"] != nil && box(to).Attached() == 2 })
	if e.a.shared != nil || box(from).Attached() != 0 {
		t.Error("shared twice")
	}
	e.a.ShareIn("text of another app", nil)
	e.until("the question", 5*time.Second, asked)
	pick(from)
	text := func(ch string) string { return box(ch).DocText() }
	e.until("the text in the draft", 10*time.Second, func() bool { return strings.Contains(text(from), "text of another app") })

	e.a.ShareIn("never mind", nil)
	e.until("the question", 5*time.Second, asked)
	e.a.shared.pop.(dismisser).Dismiss()
	e.frame()
	e.a.Navigate("c/" + to) // moving on by themselves isn't an answer
	for range 20 {
		e.frame()
	}
	if strings.Contains(text(to), "never mind") || strings.Contains(text(from), "never mind") {
		t.Error("shared after the question was closed")
	}
	e.a.shared.until = time.Now().Add(-time.Second)
	if e.frame(); e.a.shared != nil {
		t.Error("still waiting")
	}
}
