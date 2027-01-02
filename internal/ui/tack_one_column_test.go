package ui

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// In a window too narrow for the conversation and the pane, the pane has the place of the
// conversation: an arrow goes back, there is no x, and going somewhere shows it.
func TestTackOneColumn(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(900, 640), 1)
	a := e.a
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	shot := func(name string) {
		if dir := os.Getenv("TACK_SHOTS"); dir != "" {
			e.settle(300 * time.Millisecond)
			e.shotTo(t, dir, "one-column-"+name)
		}
	}
	// what is in the workspace to the right of x, by its name
	named := func(name string, x int) (at image.Point, ok bool) {
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Name == name && it.At.Min.X >= x {
				return it.At.Min.Add(it.At.Size().Div(2)), true
			}
		}
		return image.Point{}, false
	}
	back := func(what string, x int) {
		t.Helper()
		e.settle(300 * time.Millisecond)
		if _, ok := named("Fechar", x); ok {
			t.Errorf("%s has an x", what)
		}
		at, ok := named("Voltar", x)
		if !ok {
			t.Fatalf("%s has no arrow back", what)
		}
		e.click(at)
		e.settle(300 * time.Millisecond)
	}
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	side := 70 + int(a.sidebar.width) // where the conversation begins
	room := func() int { return e.size.X - 4 - side }
	var root string
	for _, m := range a.data.core.S.Timeline(ch).Msgs {
		if m.ReplyCount > 0 {
			root = m.TS
		}
	}
	if root == "" {
		t.Fatal("no thread")
	}

	a.OpenThread(ch, root)
	e.settle(600 * time.Millisecond)
	if !a.secondary.alone || a.secondary.drawnW != room() {
		t.Fatalf("the thread is %d wide of %d", a.secondary.drawnW, room())
	}
	shot("thread")
	back("the thread", side)
	if a.secondary.open() || a.router.Current() != Route("c/"+ch) {
		t.Errorf("back from the thread is %s, a pane open %v", a.router.Current(), a.secondary.open())
	}
	shot("channel")

	// a profile over the thread goes back to it, and then to the conversation
	a.OpenThread(ch, root)
	e.settle(300 * time.Millisecond)
	a.navSrc = srcSecondary // a name pressed in it
	a.OpenUserProfile(demo.SelfID)
	a.navSrc = srcPrimary
	e.settle(300 * time.Millisecond)
	shot("profile")
	back("the profile", side)
	if a.secondary.kind != secThread || !a.secondary.open() {
		t.Fatalf("back from the profile is %v", a.secondary.kind)
	}
	// its own conversation, pressed in the sidebar, is what is shown
	a.Navigate("c/" + ch)
	e.settle(300 * time.Millisecond)
	if a.secondary.open() {
		t.Error("the thread stayed over the conversation that was asked for")
	}

	// the list of Activity stays at its side
	a.Navigate("activity")
	e.settle(600 * time.Millisecond)
	a.OpenUserProfile(demo.SelfID)
	e.settle(300 * time.Millisecond)
	shot("activity")
	if list := e.size.X - 74 - a.secondary.drawnW; !a.secondary.alone || list < 320 || list > 360 {
		t.Errorf("the list of Activity has %d", list)
	}
	back("the profile over Activity", 70+320)
	shot("activity-back")

	// so does the sidebar of Files, as wide as Home's
	a.Navigate("files")
	e.settle(600 * time.Millisecond)
	a.OpenUserProfile(demo.SelfID)
	e.settle(300 * time.Millisecond)
	if !a.secondary.alone || a.secondary.drawnW != room() {
		t.Errorf("over Files the profile has %d of %d", a.secondary.drawnW, room())
	}
	back("the profile over Files", side)

	// and a wider window has both again, with the x
	a.Navigate("c/" + ch)
	a.OpenThread(ch, root)
	e.size = image.Pt(1280, 640)
	e.settle(600 * time.Millisecond)
	if a.secondary.alone || a.secondary.drawnW >= room() {
		t.Errorf("in a wide window the thread has %d of %d", a.secondary.drawnW, room())
	}
	if _, ok := named("Fechar", side); !ok {
		t.Error("it has no x there")
	}
	shot("wide")

	// who writes in the conversation as the window narrows goes on in the thread
	e.channelComposer(ch)
	e.until("the keyboard in the conversation", 5*time.Second, func() bool {
		f, _ := a.convos[ch+"/"].comp.(interface{ Focused() bool })
		return f.Focused()
	})
	e.typeText("na conversa")
	e.settle(100 * time.Millisecond)
	e.size = image.Pt(900, 640)
	e.settle(300 * time.Millisecond)
	e.typeText("na thread")
	e.settle(100 * time.Millisecond)
	said := func(ts string) string {
		return strings.TrimSpace(a.convos[ch+"/"+ts].comp.(interface{ DocText() string }).DocText())
	}
	if said("") != "na conversa" || said(root) != "na thread" {
		t.Errorf("the conversation has %q, and the thread %q", said(""), said(root))
	}
}
