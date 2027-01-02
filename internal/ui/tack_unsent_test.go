package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// A message that was on its way when the app closed isn't in the field until it is known
// that it didn't arrive: Enter would send it twice.
func TestTackUnsent(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	ch := ids["engenharia-geral"]
	blocks := func(text string) string {
		return `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"` + text + `"}]}]}]`
	}
	back := func(text string) {
		t.Helper()
		raw := fmt.Sprintf(`{"prefs":{},"drafts":[{"blocks":%s,"destinations":[{"channel_id":"%s"}],"going":"way-1"}]}`, blocks(text), ch)
		if err := s.World.Restore([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		if n := len(s.World.Unsent()); n != 1 {
			t.Fatalf("%d in doubt", n)
		}
	}
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	text := func() string { return e.channelComposer(ch).DocText() }
	drafts := func() (out []string) {
		for _, d := range s.FS.KeptDrafts() {
			out = append(out, string(d.Blocks))
		}
		return out
	}

	back("chegou, sim")
	e.settle(time.Second)
	if text() != "" || len(drafts()) != 0 {
		t.Errorf("in doubt: the field says %q, drafts %v", text(), drafts())
	}
	s.World.UnsentKnown(s.World.Unsent()[0], true)
	e.settle(time.Second)
	if text() != "" || len(drafts()) != 0 {
		t.Errorf("it arrived: the field says %q, drafts %v", text(), drafts())
	}

	back("ficou pelo caminho")
	s.World.UnsentKnown(s.World.Unsent()[0], false)
	e.until("it in the field", 10*time.Second, func() bool { return strings.TrimSpace(text()) == "ficou pelo caminho" })
	e.typeText(", de novo")
	e.until("what was written since is its draft", 10*time.Second, func() bool {
		ds := drafts()
		return len(ds) == 1 && strings.Contains(ds[0], "de novo")
	})

	// one that is refused goes back to the field, and is a draft there too
	s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	e.press(key.NameReturn, 0)
	e.until("it back in the field", 10*time.Second, func() bool { return strings.Contains(text(), "de novo") })
	e.until("a draft of it", 10*time.Second, func() bool {
		ds := drafts()
		return len(ds) == 1 && json.Valid([]byte(ds[0])) && strings.Contains(ds[0], "de novo")
	})
}

// refusing is a window whose workspace refuses messages while it is told to.
type refusing struct {
	*testing.T
	e      *perfEnv
	s      *demo.Session
	ch     string
	refuse atomic.Bool
}

func refuses(t *testing.T) *refusing {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	r := &refusing{T: t, e: e, s: s, ch: ids["engenharia-geral"]}
	e.openChannel(r.ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(r.ch) > 0 })
	s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" && r.refuse.Load() {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	r.text()
	return r
}

func (r *refusing) text() string { return strings.TrimSpace(r.e.channelComposer(r.ch).DocText()) }

// sends sends words, which are refused, and waits for them to be in the field again.
func (r *refusing) sends(words string) {
	r.Helper()
	r.refuse.Store(true)
	r.e.typeText(words)
	r.e.press(key.NameReturn, 0)
	r.e.until("it back in the field", 10*time.Second, func() bool { return r.text() != "" && len(r.s.FS.KeptDrafts()) == 1 })
	r.refuse.Store(false)
}

// retries sends the one that failed again, as the list's Retry.
func (r *refusing) retries() error {
	r.Helper()
	for _, q := range r.e.a.Core().Queued() {
		if q.Failed {
			_, err := r.e.a.Core().Resend(r.Context(), r.ch, q.ClientMsgID)
			return err
		}
	}
	r.Fatal("it isn't in the list")
	return nil
}

// One that is refused is a draft while it is in the field. Once it arrived, sent again with
// the list's Retry, it isn't one anymore, nor in the field.
func TestTackRetry(t *testing.T) {
	for _, words := range []string{"uma mensagem", "feito :tada: ", "veja https://example.com/a agora", "*forte* e `codigo`"} {
		r := refuses(t)
		r.sends(words)
		r.e.typeText("x") // and back as it was
		r.e.key(key.NameDeleteBackward, 0)
		r.refuse.Store(true)
		if r.retries() == nil {
			t.Fatal("it went")
		}
		was := r.text()
		r.e.settle(2 * time.Second)
		if r.text() != was || was == "" || len(r.s.FS.KeptDrafts()) != 1 {
			t.Errorf("%q is refused again: the field has %q, %d drafts", words, r.text(), len(r.s.FS.KeptDrafts()))
		}
		r.refuse.Store(false)
		if err := r.retries(); err != nil {
			t.Fatal(err)
		}
		r.e.until("the field and the drafts empty", 10*time.Second, func() bool { return r.text() == "" && len(r.s.FS.KeptDrafts()) == 0 })
	}
}

// What was put in the field since stays there, and is a draft.
func TestTackRetryAndMore(t *testing.T) {
	r := refuses(t)
	r.sends("uma mensagem")
	r.e.typeText(" e mais")
	r.e.until("it changed", 10*time.Second, func() bool { return r.text() == "uma mensagem e mais" })
	if err := r.retries(); err != nil {
		t.Fatal(err)
	}
	r.e.settle(2 * time.Second)
	if r.text() != "uma mensagem e mais" || len(r.s.FS.KeptDrafts()) != 1 {
		t.Errorf("what was changed: %q, %d drafts", r.text(), len(r.s.FS.KeptDrafts()))
	}

	r = refuses(t)
	r.sends("segue o arquivo")
	box := r.e.channelComposer(r.ch)
	box.AttachFile("notas.txt", []byte("as notas"))
	draft := func(text string) bool {
		ds := r.s.FS.KeptDrafts()
		return len(ds) == 1 && len(ds[0].FileIDs) == 1 && strings.Contains(string(ds[0].Blocks), "segue o arquivo") == (text != "")
	}
	r.e.until("the file in the draft", 20*time.Second, func() bool { r.e.frame(); return draft("segue o arquivo") })
	if err := r.retries(); err != nil {
		t.Fatal(err)
	}
	r.e.until("only the file in the field and in the draft", 10*time.Second, func() bool { return r.text() == "" && draft("") })
	if n := box.Attached(); n != 1 {
		t.Errorf("%d files in the field", n)
	}
}

// kept is what the next run would have, were the app closed now.
func (r *refusing) kept() (out []string) {
	r.Helper()
	svc := r.e.a.Core()
	r.s.World.SetQueue(func() (out []demo.Queued) {
		for _, o := range svc.Queued() {
			out = append(out, demo.Queued{Channel: o.Channel, Thread: o.ThreadTS, Text: o.Text, ID: o.ClientMsgID, Blocks: o.Blocks, At: o.At, Failed: o.Failed, Back: o.Back, Written: o.Written})
		}
		return out
	})
	raw, err := r.s.World.State("")
	if err != nil {
		r.Fatal(err)
	}
	var st struct {
		Drafts []struct{ Blocks json.RawMessage }
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		r.Fatal(err)
	}
	for _, d := range st.Drafts {
		out = append(out, slack.Said("", d.Blocks))
	}
	slices.Sort(out)
	return out
}

func (r *refusing) keeps(when string, want ...string) {
	r.Helper()
	slices.Sort(want)
	if got := r.kept(); !slices.Equal(got, want) {
		r.Errorf("%s: closing keeps %q, want %q", when, got, want)
	}
}

// over writes words in the place of everything in the field.
func (r *refusing) over(words string) {
	r.text()
	r.e.press("A", key.ModShortcut)
	if words == "" {
		r.e.press(key.NameDeleteBackward, 0)
	} else {
		r.e.typeText(words)
	}
	r.e.until("it written", 10*time.Second, func() bool { return r.text() == words })
	r.e.settle(2 * time.Second) // its draft
}

// What was refused is kept until what it says arrives: whatever is done with the field.
func TestTackRefusedIsKept(t *testing.T) {
	r := refuses(t)
	r.sends("uma mensagem")
	r.keeps("in the field", "uma mensagem")
	r.over("")
	r.keeps("emptied by hand", "uma mensagem")
	r.over("outro assunto")
	r.keeps("written over", "outro assunto", "uma mensagem")
	r.over("uma mensagem e mais")
	r.keeps("in something longer", "uma mensagem e mais")
	r.e.press(key.NameReturn, 0)
	r.e.until("it went", 10*time.Second, func() bool { return r.text() == "" && len(r.e.a.Core().Queued()) == 0 })
	r.e.settle(2 * time.Second)
	r.keeps("sent in something longer")

	r = refuses(t)
	r.sends("sim")
	r.over("simples assim")
	r.e.press(key.NameReturn, 0)
	r.e.until("it went", 10*time.Second, func() bool { return r.text() == "" })
	r.e.settle(2 * time.Second)
	r.keeps("another message went", "sim")
	r.e.a.Core().DiscardPending(r.ch, r.e.a.Core().Queued()[0].ClientMsgID)
	r.keeps("given up")
}

// What is put right beside it doesn't make it another message.
func TestTackRefusedAndEmoji(t *testing.T) {
	for name, more := range map[string]func(r *refusing){
		"picker": func(r *refusing) { r.e.channelComposer(r.ch).InsertEmoji("tada") },
		"typed":  func(r *refusing) { r.e.typeText("🎉") },
	} {
		t.Run(name, func(t *testing.T) {
			r := refuses(t)
			r.sends("bom dia")
			more(r)
			r.e.settle(2 * time.Second)
			r.keeps("in the field", "bom dia:tada:")
			r.text()
			r.e.press(key.NameReturn, 0)
			r.e.until("it went", 10*time.Second, func() bool { return r.text() == "" })
			r.e.settle(2 * time.Second)
			r.keeps("sent")
		})
	}
}

// A name that is typed, and not chosen from the list, goes as a mention: the field has the
// words, and it is one message all the same.
func TestTackRefusedWithANameTyped(t *testing.T) {
	r := refuses(t)
	r.refuse.Store(true)
	r.e.typeText("veja no #engenharia-geral hoje")
	r.e.settle(600 * time.Millisecond)
	r.e.press(key.NameReturn, 0)
	r.e.until("it back in the field", 10*time.Second, func() bool { return r.text() != "" && len(r.e.a.Core().Queued()) == 1 })
	r.refuse.Store(false)
	r.e.settle(2 * time.Second)
	if q := r.e.a.Core().Queued(); slack.Said("", q[0].Blocks) == slack.Said("", q[0].Written) {
		t.Fatalf("it went as it was typed: %s", q[0].Blocks)
	}
	r.keeps("in the field", "veja no #engenharia-geral hoje")
	if err := r.retries(); err != nil {
		t.Fatal(err)
	}
	r.e.until("the field without it", 10*time.Second, func() bool { return r.text() == "" })
	r.e.settle(2 * time.Second)
	r.keeps("sent again")
}

// Enter twice while it is refused are two messages, and the field is emptied whichever of
// them the list's Retry sends.
func TestTackRefusedTwice(t *testing.T) {
	for i, which := range []string{"first", "last"} {
		t.Run(which, func(t *testing.T) {
			r := refuses(t)
			r.sends("bom dia")
			r.refuse.Store(true)
			r.text()
			r.e.press(key.NameReturn, 0)
			r.e.until("both in the list", 10*time.Second, func() bool {
				q := r.e.a.Core().Queued()
				return len(q) == 2 && q[0].Back && q[1].Back && r.text() != ""
			})
			r.refuse.Store(false)
			r.e.settle(2 * time.Second)
			if _, err := r.e.a.Core().Resend(t.Context(), r.ch, r.e.a.Core().Queued()[i].ClientMsgID); err != nil {
				t.Fatal(err)
			}
			r.e.until("the field without it", 10*time.Second, func() bool { return r.text() == "" })
			r.e.settle(2 * time.Second)
			r.keeps("one of them went")
		})
	}
}

// It is held by the question before a whole channel is called, which is answered with no.
func TestTackRefusedAndAsked(t *testing.T) {
	r := refuses(t)
	r.sends("reuniao hoje")
	r.e.typeText(" @canal")
	r.e.settle(time.Second) // the list, for the first Enter to choose from
	r.e.press(key.NameReturn, 0)
	r.e.settle(300 * time.Millisecond)
	r.e.press(key.NameReturn, 0)
	r.e.until("the question", 10*time.Second, r.e.a.overlayOpen)
	r.keeps("asked", "reuniao hoje")
	r.e.press(key.NameEscape, 0)
	r.e.until("it back", 10*time.Second, func() bool { return !r.e.a.overlayOpen() && r.text() != "" })
	r.e.settle(2 * time.Second)
	r.keeps("not sent", "reuniao hoje channel")
	r.over("")
	r.keeps("emptied by hand", "reuniao hoje")
}

// It goes from the field with a file, and is refused again.
func TestTackRefusedWithAFile(t *testing.T) {
	r := refuses(t)
	r.sends("segue o contrato")
	r.s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" || strings.HasPrefix(m, "files.share") {
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	box := r.e.channelComposer(r.ch)
	box.AttachFile("notas.txt", []byte("as notas"))
	r.e.settle(2 * time.Second)
	r.text()
	r.e.press(key.NameReturn, 0)
	r.e.until("both back", 20*time.Second, func() bool { return r.text() != "" && box.Attached() == 1 })
	if r.e.a.overlayOpen() {
		r.e.press(key.NameEscape, 0)
	}
	r.e.settle(2 * time.Second)
	r.keeps("refused with the file", "segue o contrato")
	r.over("")
	if got := r.kept(); !slices.Contains(got, "segue o contrato") {
		t.Errorf("the words taken out: closing keeps %q", got)
	}
}

// Sent as a command that there isn't, it didn't arrive.
func TestTackRefusedAndCommand(t *testing.T) {
	r := refuses(t)
	r.sends("reuniao hoje")
	r.over("/naoexiste reuniao hoje")
	r.e.press(key.NameReturn, 0)
	r.e.settle(3 * time.Second)
	r.over("")
	r.keeps("a command", "reuniao hoje")
}

// With something else in the field when it is refused, it stays in the list, and the client
// says so to who keeps it.
func TestTackRefusedWhileWriting(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	hold := make(chan struct{})
	s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" {
			<-hold
			return map[string]any{"ok": false, "error": "restricted_action"}, true
		}
		return nil, false
	})
	text := func() string { return strings.TrimSpace(e.channelComposer(ch).DocText()) }
	text()
	for _, w := range []string{"primeira", "segunda"} {
		e.typeText(w)
		e.press(key.NameReturn, 0)
		e.until("it on its way", 10*time.Second, func() bool { return text() == "" })
	}
	e.typeText("outra coisa")
	e.until("something else in the field", 10*time.Second, func() bool { return text() == "outra coisa" })
	close(hold)
	svc := e.a.Core()
	e.until("both refused", 20*time.Second, func() bool {
		n := 0
		for _, q := range svc.Queued() {
			if q.Failed && !q.Back {
				n++
			}
		}
		return n == 2
	})
	if text() != "outra coisa" {
		t.Errorf("the field says %q", text())
	}
}

// beside opens the conversation in the split view too, and gives its field.
func (r *refusing) beside() composerBox {
	r.Helper()
	r.e.a.OpenSplit("c/" + r.ch)
	r.e.until("the split view's field", 10*time.Second, func() bool {
		cv := r.e.a.split.pane.convos[r.ch+"/"]
		return cv != nil && cv.comp != nil
	})
	r.e.settle(500 * time.Millisecond)
	return r.e.a.split.pane.convos[r.ch+"/"].comp.(composerBox)
}

func wrote(c composerBox) string { return strings.TrimSpace(c.DocText()) }

// The conversation is in the split view too, with more written there. The message that
// arrives leaves the main view's field, and what was written is the draft still, wherever
// the conversation is opened next.
func TestTackRefusedAndMoreBeside(t *testing.T) {
	r := refuses(t)
	r.sends("uma mensagem")
	r.e.settle(2 * time.Second)
	two := r.beside()
	two.InsertText(" e mais uma coisa")
	r.e.settle(2 * time.Second)
	if err := r.retries(); err != nil {
		t.Fatal(err)
	}
	r.e.settle(2 * time.Second)
	if got := wrote(two); got != "uma mensagem e mais uma coisa" {
		t.Errorf("the split view has %q", got)
	}
	r.keeps("it arrived", "uma mensagem e mais uma coisa")
	r.e.a.CloseSplit()
	r.e.settle(2 * time.Second)
	if got := r.text(); got != "uma mensagem e mais uma coisa" {
		t.Errorf("with the split view closed the main one has %q", got)
	}
	r.keeps("with the split view closed", "uma mensagem e mais uma coisa")
}

// It goes from the split view's field, slowly, and the next one is written there meanwhile.
func TestTackRefusedAndNextBeside(t *testing.T) {
	r := refuses(t)
	r.sends("uma mensagem")
	r.e.settle(2 * time.Second)
	two := r.beside()
	hold := make(chan struct{})
	r.s.FS.SetHook(func(m string, _ url.Values) (any, bool) {
		if m == "chat.postMessage" {
			<-hold
		}
		return nil, false
	})
	two.Focus()
	r.e.frame()
	r.e.press(key.NameReturn, 0)
	r.e.until("on its way", 10*time.Second, func() bool { return wrote(two) == "" })
	two.InsertText("a proxima coisa")
	r.e.settle(2 * time.Second)
	close(hold)
	r.e.until("it arrived", 10*time.Second, func() bool { return len(r.e.a.Core().Queued()) == 0 })
	r.e.settle(2 * time.Second)
	r.keeps("it arrived", "a proxima coisa")
	if got := wrote(two); got != "a proxima coisa" {
		t.Errorf("the split view has %q", got)
	}
}

// A conversation open on both sides is one draft: its two fields have the same, what is
// sent from one leaves the other, and nothing of it is lost with a file, a refusal, a
// Retry or one of them closed.
func TestTackOneDraftBeside(t *testing.T) {
	r := refuses(t)
	two := r.beside()
	main := r.e.channelComposer(r.ch)
	sides := map[string]composerBox{"main": main, "split": two}
	both := func(when, want string, files int) {
		t.Helper()
		for side, c := range sides {
			if wrote(c) != want || c.Attached() != files {
				t.Errorf("%s: the %s view has %q and %d files", when, side, wrote(c), c.Attached())
			}
		}
		if want != "" {
			r.keeps(when, want)
		} else if got := r.kept(); len(got) != 0 {
			t.Errorf("%s: closing keeps %q", when, got)
		}
		if ds := r.s.FS.KeptDrafts(); files > 0 && (len(ds) != 1 || len(ds[0].FileIDs) != files) {
			t.Errorf("%s: %d drafts are kept, %+v", when, len(ds), ds)
		}
	}
	enter := func(c composerBox) {
		t.Helper()
		c.Focus()
		r.e.frame()
		r.e.press(key.NameReturn, 0)
		r.e.until("it left the field", 10*time.Second, func() bool { return wrote(c) == "" })
		r.e.settle(2 * time.Second)
	}
	two.InsertText("antes")
	r.e.settle(2 * time.Second)
	both("written on the right", "antes", 0)
	enter(two)
	both("sent from the right", "", 0)

	main.InsertText("outro assunto")
	r.e.settle(time.Second)
	main.AttachFile("notas.txt", []byte("as notas"))
	r.e.settle(3 * time.Second)
	both("with a file on the left", "outro assunto", 1)
	enter(main)
	r.e.until("the file went", 20*time.Second, func() bool { return main.Attached() == 0 })
	r.e.settle(2 * time.Second)
	both("sent with its file", "", 0)

	r.refuse.Store(true)
	main.InsertText("uma mensagem")
	r.e.settle(time.Second)
	main.Focus()
	r.e.frame()
	r.e.press(key.NameReturn, 0)
	r.e.until("refused and back", 10*time.Second, func() bool {
		q := r.e.a.Core().Queued()
		return len(q) == 1 && q[0].Back && wrote(main) == "uma mensagem"
	})
	r.refuse.Store(false)
	r.e.settle(2 * time.Second)
	both("refused", "uma mensagem", 0)
	r.e.a.CloseSplit()
	delete(sides, "split")
	r.e.settle(time.Second)
	if err := r.retries(); err != nil {
		t.Fatal(err)
	}
	r.e.settle(2 * time.Second)
	both("sent with Retry", "", 0)
}

// An answer that failed is one message with the draft it is again, though a name in it is as it
// was typed: the next run asks Teams whether it arrived.
func TestAnswerThatFailedIsOne(t *testing.T) {
	for _, quoted := range []bool{false, true} {
		t.Run(fmt.Sprintf("an answer %v", quoted), func(t *testing.T) {
			r := refuses(t)
			if quoted {
				r.e.channelComposer(r.ch).Quote(core.Message{TS: "1700000000.000100", Username: "Ana", Text: "quando sobe?"})
				r.e.settle(300 * time.Millisecond)
			}
			r.refuse.Store(true)
			r.e.typeText("veja no #engenharia-geral hoje")
			r.e.settle(600 * time.Millisecond)
			r.e.press(key.NameReturn, 0)
			r.e.until("it back in the field", 10*time.Second, func() bool { return r.text() != "" && len(r.e.a.Core().Queued()) == 1 })
			r.refuse.Store(false)
			r.kept() // the app has its queue
			r.e.until("its draft saved", 15*time.Second, func() bool { return len(r.s.FS.KeptDrafts()) == 1 })
			r.e.until("one draft, which Teams may have", 5*time.Second, func() bool {
				raw, err := r.s.World.State("")
				if err != nil {
					t.Fatal(err)
				}
				var st struct{ Drafts []struct{ Going string } }
				if err := json.Unmarshal(raw, &st); err != nil {
					t.Fatal(err)
				}
				return len(st.Drafts) == 1 && st.Drafts[0].Going != ""
			})
		})
	}
}
