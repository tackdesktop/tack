package ui

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// An email sent to a channel of Teams opens as Slack's do: in the message, and
// beside the conversation. With TACK_INLINE_SHOTS_DIR both are drawn.
func TestTackEmail(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1440, 1000), 1)
	dir := os.Getenv("TACK_INLINE_SHOTS_DIR")
	c, ch := e.a.Core(), ids["vendas-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	var file *richtext.File
	ts := ""
	for _, m := range s.World.History(ch) {
		got, _ := c.StoredMessage(ch, m.TS)
		for _, b := range got.Doc.Blocks {
			if b.File != nil && b.File.Email != nil {
				file, ts = b.File, m.TS
			}
		}
	}
	if file == nil {
		t.Fatal("no email")
	}
	c.ExpandFile(ch, ts, file.ID)
	e.settle(900 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "email-open")
	}
	e.a.OpenEmailFile(file, ch, ts)
	pane, ok := e.a.secondary.view.(*emailPane)
	if !ok {
		t.Fatal("no pane")
	}
	e.until("the email", 10*time.Second, func() bool { return !pane.loading })
	e.settle(600 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "email-pane")
	}
	if pane.full == nil || !strings.Contains(pane.file().Email.HTML, "segundo semestre") {
		t.Errorf("the email's page isn't there: %+v", pane.full)
	}
	words := strings.Join(e.drawnFrame(), " ")
	for _, w := range []string{"Email", "Share File", "From", "Open original"} {
		if strings.Contains(" "+words+" ", " "+w+" ") {
			t.Errorf("%q is drawn in English", w)
		}
	}

	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e.settle(300 * time.Millisecond)
	said := ""
	for _, it := range aloud.Read(&e.r, e.size) {
		if strings.HasPrefix(it.Name, "Olá, time!") {
			said = it.Name
		}
	}
	if lines := strings.Split(said, "\n"); len(lines) < 4 || !strings.Contains(lines[1], "segundo semestre") {
		t.Errorf("the email is read as %q", said)
	}
}
