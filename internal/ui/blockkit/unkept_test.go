package blockkit

import (
	"runtime"
	"testing"

	"github.com/some-du6e/clack/internal/ui/composer"
)

// What is written in a card is nowhere else until the card is sent.
func TestCardFieldUnkept(t *testing.T) {
	me := &Message{vals: Values{}}
	w := newEW(me, &Block{BlockID: "b"}, &Element{Type: "plain_text_input", ActionID: "a"}, true)
	runtime.GC() // what other tests left
	is := func(what string, want bool) {
		t.Helper()
		if got := composer.HalfDone(); got != want {
			t.Errorf("%s: something would be lost is %v", what, got)
		}
	}
	write := func(s string) {
		w.value().Text = s
		w.wrote()
	}
	is("nothing in it", false)
	write("o motivo")
	is("written", true)
	me.fired.Add(1)
	is("sent", false)
	write("outro motivo")
	is("written again", true)
	write("")
	is("emptied", false)
	runtime.KeepAlive(w)
}
