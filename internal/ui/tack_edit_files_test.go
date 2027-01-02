package ui

import (
	"fmt"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/composer"
)

// A message's files while it is edited, as in Slack: one goes, another comes, and Save
// leaves the message so. Its text may go too, and the files stay.
func TestTackEditFiles(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1100, 800), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	file := func(id, name string) slack.File {
		return slack.File{ID: id, Name: name, Title: name, Mimetype: "application/pdf", Filetype: "pdf", PrettyType: "PDF", Mode: "hosted", URLPrivate: s.FS.URL + "x/" + id, Size: 2048}
	}
	ts := s.World.Receive(ch, slack.Message{User: demo.SelfID, Text: "segue o plano", Files: []slack.File{file("F0UM", "um.pdf"), file("F0DOIS", "dois.pdf")}})
	now := func() (slack.Message, string) {
		raw, _ := s.World.Message(ch, ts)
		var names []string
		for _, f := range raw.Files {
			names = append(names, f.Name)
		}
		return raw, strings.Join(names, " ")
	}
	e.toLatest()
	list := e.a.convos[ch+"/"].list.(interface{ EditComposer() *composer.Composer })
	edit := func() *composer.Composer {
		t.Helper()
		e.channelComposer(ch)
		e.press(key.NameUpArrow, 0)
		e.until("the edit", 10*time.Second, func() bool { return list.EditComposer() != nil })
		e.settle(400 * time.Millisecond)
		return list.EditComposer()
	}
	c := edit()
	if c.Attached() != 2 {
		t.Fatalf("the edit has %d files", c.Attached())
	}
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "edit-files-1")
	e.press(key.NameTab, 0)
	if it := focusedItem(e); it != "Remover arquivo, um.pdf" {
		t.Fatalf("Tab goes to %q", it)
	}
	e.press(key.NameDeleteForward, 0)
	c.AttachFile("tela.png", sendSynthPNG(t, 320, 200))
	e.settle(600 * time.Millisecond)
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "edit-files-2")
	c.Focus()
	e.settle(100 * time.Millisecond)
	e.press(key.NameReturn, 0)
	e.until("it saved", 10*time.Second, func() bool { _, names := now(); return names == "dois.pdf tela.png" })
	e.settle(600 * time.Millisecond)
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "edit-files-3")
	if m, _ := now(); m.Edited == nil || !strings.Contains(m.Text, "segue o plano") {
		t.Errorf("it is %q, edited %v", m.Text, m.Edited)
	}
	if len(e.a.overlays) != 0 {
		t.Fatal("saving it opened something")
	}

	edit()
	e.press("A", key.ModShortcut)
	e.press(key.NameDeleteBackward, 0)
	e.press(key.NameReturn, 0)
	e.until("its text gone", 10*time.Second, func() bool { m, names := now(); return m.Text == "" && names == "dois.pdf tela.png" })
	e.settle(600 * time.Millisecond)
	e.shotTo(t, os.Getenv("TACK_SHOTS"), "edit-files-4")
	if len(e.a.overlays) != 0 {
		t.Error("it asks whether to delete a message that has files")
	}
}

// A change that is refused is in the message's place again, as it was written, with its
// files; saved then, it goes.
func TestTackEditRefused(t *testing.T) {
	for _, file := range []bool{false, true} {
		e, s, ids := tackWindow(t, "pt-BR", image.Pt(1100, 800), 1)
		ch := ids["engenharia-geral"]
		e.openChannel(ch)
		e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
		ts := s.World.Receive(ch, slack.Message{User: demo.SelfID, Text: "a pauta"})
		e.toLatest()
		list := e.a.convos[ch+"/"].list.(interface{ EditComposer() *composer.Composer })
		e.channelComposer(ch)
		e.press(key.NameUpArrow, 0)
		e.until("the edit", 10*time.Second, func() bool { return list.EditComposer() != nil })
		e.settle(400 * time.Millisecond)
		first := list.EditComposer()
		e.typeText(" de hoje")
		if file {
			first.AttachFile("tela.png", sendSynthPNG(t, 320, 200))
			e.settle(600 * time.Millisecond)
			first.Focus()
		}
		refused := func(want string) {
			t.Helper()
			s.FS.SetFault("chat.update", fakeslack.Fault{Error: "restricted_action", Times: 1})
			before := list.EditComposer()
			e.press(key.NameReturn, 0)
			e.until("it back", 10*time.Second, func() bool {
				return len(e.a.overlays) == 1 && list.EditComposer() != nil && list.EditComposer() != before
			})
			e.settle(400 * time.Millisecond)
			e.shotTo(t, os.Getenv("TACK_SHOTS"), fmt.Sprint("edit-refused-", file))
			n := 0
			if file {
				n = 1
			}
			if c := list.EditComposer(); strings.TrimSpace(c.DocText()) != want || c.Attached() != n {
				t.Errorf("the field has %q and %d files, want %q and %d", c.DocText(), c.Attached(), want, n)
			}
			if m, _ := s.World.Message(ch, ts); m.Text != "a pauta" || m.Edited != nil {
				t.Errorf("refused, the message is %q", m.Text)
			}
			e.press(key.NameReturn, 0) // the dialog's OK
			e.until("no dialog", 5*time.Second, func() bool { return len(e.a.overlays) == 0 })
			e.until("the keyboard in the field", 5*time.Second, func() bool { return list.EditComposer().Focused() })
		}
		refused("a pauta de hoje")
		e.typeText(", às dez")
		refused("a pauta de hoje, às dez")
		e.press(key.NameReturn, 0)
		e.until("it saved", 10*time.Second, func() bool {
			m, _ := s.World.Message(ch, ts)
			return strings.Contains(m.Text, "a pauta de hoje, às dez") && (len(m.Files) == 1) == file
		})
		e.settle(600 * time.Millisecond)
		if list.EditComposer() != nil || len(e.a.overlays) != 0 || composer.AnyEditLeft() {
			t.Error("saved, and it is still being changed")
		}
		e.shutdown()
	}
}

func focusedItem(e *perfEnv) string {
	for _, it := range aloud.Read(&e.r, e.size) {
		if it.Focused {
			return it.Name
		}
	}
	return ""
}
