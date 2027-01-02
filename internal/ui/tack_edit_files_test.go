package ui

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/demo"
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

func focusedItem(e *perfEnv) string {
	for _, it := range aloud.Read(&e.r, e.size) {
		if it.Focused {
			return it.Name
		}
	}
	return ""
}
