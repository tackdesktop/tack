package aloud

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op"
	"gioui.org/op/clip"
)

var size = image.Pt(400, 300)

// clicks are the buttons of the window being drawn.
var clicks []*gesture.Click

// window draws what f does and reads it.
func window(t *testing.T, f func(*op.Ops)) []Item {
	t.Helper()
	Set(true)
	t.Cleanup(func() { Set(false) })
	var (
		r   input.Router
		ops op.Ops
	)
	clicks = nil
	f(&ops)
	for _, c := range clicks { // a button is what asks for clicks
		for {
			if _, ok := c.Update(r.Source()); !ok {
				break
			}
		}
	}
	r.Frame(&ops)
	return Read(&r, size)
}

func at(ops *op.Ops, x, y int, f func()) {
	defer op.Offset(image.Pt(x, y)).Push(ops).Pop()
	f()
}

func button(ops *op.Ops, w, h int, f func()) {
	defer clip.Rect{Max: image.Pt(w, h)}.Push(ops).Pop()
	c := new(gesture.Click)
	c.Add(ops)
	clicks = append(clicks, c)
	if f != nil {
		f()
	}
}

// editor is a field to write in.
func editor(ops *op.Ops, w, h int) {
	button(ops, w, h, func() { semantic.Editor.Add(ops) })
}

// cover takes the clicks of an area and has no words, as the card of a menu does.
func cover(ops *op.Ops, w, h int) {
	defer clip.Rect{Max: image.Pt(w, h)}.Push(ops).Pop()
	event.Op(ops, new(int))
	pointer.CursorDefault.Add(ops)
}

func named(items []Item) (out []string) {
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}

// What somebody wrote is read whatever characters are in it: some are the marks that the
// labels here begin with.
func TestReadOddCharacters(t *testing.T) {
	ways := map[string]func(*op.Ops, image.Point, string){
		"Say": Say, "Prose": Prose,
		"Gio's own": func(ops *op.Ops, sz image.Point, s string) {
			defer clip.Rect{Max: sz}.Push(ops).Pop()
			semantic.LabelOp(s).Add(ops)
		},
		"Stands": func(ops *op.Ops, sz image.Point, s string) { button(ops, 200, 18, func() { Stands(ops, sz, s) }) },
		"Hint":   func(ops *op.Ops, sz image.Point, s string) { button(ops, 200, 18, func() { Hint(ops, sz, s) }) },
		"Also": func(ops *op.Ops, sz image.Point, s string) {
			button(ops, 200, 18, func() { Say(ops, sz, "erro"); Also(ops, sz, s) })
		},
		"Written": func(ops *op.Ops, sz image.Point, s string) {
			editor(ops, 200, 18)
			Written(ops, sz, new(struct{ text string }), s, s, true)
		},
	}
	for way, draw := range ways {
		for c := rune(0); c < 0x20; c++ {
			for _, text := range []string{string(c), string(c) + "erro", string(c) + "1erro", "erro" + string(c)} {
				got := strings.Join(named(window(t, func(ops *op.Ops) { draw(ops, image.Pt(200, 18), text) })), "|")
				if way != "Gio's own" && len(text) > 1 && !strings.Contains(got, "erro") {
					t.Errorf("%s of %q reads %q", way, text, got)
				}
				if strings.ContainsFunc(got, func(r rune) bool { return r < ' ' && r != '\n' && r != '\t' }) {
					t.Errorf("%s of %q reads %q, with a control character", way, text, got)
				}
			}
		}
	}
}

// A field that says what it is called is called that, also once something is written in
// it and its name changes: a conversation that was renamed.
func TestReadFieldRenamed(t *testing.T) {
	var ed struct{ text string }
	for _, c := range [][2]string{{"Mensagem para Ana", ""}, {"Mensagem para Ana", "oi"}, {"Mensagem para Bruno", "oi"}, {"Mensagem para Bruno", ""}} {
		all := window(t, func(ops *op.Ops) {
			editor(ops, 200, 18)
			Written(ops, image.Pt(200, 18), &ed, c[0], c[1], true)
		})
		if len(all) != 1 || all[0].Name != c[0] || all[0].Value != c[1] {
			t.Errorf("%q with %q in it: %+v", c[0], c[1], all)
		}
	}
}

// What is in a dialog is there piece by piece, and not as one line of a list: what is
// behind it, which takes the clicks outside, is as large as the window.
func TestReadDialog(t *testing.T) {
	got := named(window(t, func(ops *op.Ops) {
		button(ops, size.X, size.Y, func() {
			at(ops, size.X/2-90, 20, func() {
				button(ops, 180, size.Y-40, func() {
					at(ops, 10, 4, func() { Say(ops, image.Pt(40, 18), "Texto") })
					at(ops, 10, 26, func() { editor(ops, 120, 18) })
					at(ops, 10, size.Y-70, func() { button(ops, 60, 20, func() { Say(ops, image.Pt(50, 18), "Salvar") }) })
				})
			})
		})
	}))
	if want := []string{"Texto", "Texto", "Salvar"}; !slices.Equal(got, want) {
		t.Errorf("it reads %q, want %q", got, want)
	}
}

func TestRead(t *testing.T) {
	word := func(ops *op.Ops, x, y, w int, s string) {
		at(ops, x, y, func() { Say(ops, image.Pt(w, 18), s) })
	}
	for _, c := range []struct {
		what string
		draw func(*op.Ops)
		want []string
	}{
		{"a button's words are in it or over it, its number last", func(ops *op.Ops) {
			button(ops, 100, 30, func() { word(ops, 80, 4, 8, "2") })
			word(ops, 10, 4, 50, "DMs")
		}, []string{"DMs, 2"}},
		{"what there is besides its name is after it", func(ops *op.Ops) {
			button(ops, 100, 30, func() {
				Also(ops, image.Pt(100, 30), "não lida")
				word(ops, 10, 4, 50, "geral")
			})
		}, []string{"geral, não lida"}},
		{"what it does names one without words", func(ops *op.Ops) {
			button(ops, 30, 30, func() { Hint(ops, image.Pt(30, 30), "Fechar") })
		}, []string{"Fechar"}},
		{"its picture names one without that either", func(ops *op.Ops) {
			button(ops, 30, 30, func() { Stands(ops, image.Pt(30, 30), "Ana") })
			at(ops, 100, 0, func() {
				button(ops, 90, 30, func() {
					Stands(ops, image.Pt(20, 20), "Ana")
					word(ops, 24, 4, 50, "Perfil")
				})
			})
		}, []string{"Ana", "Perfil"}},
		{"a sentence drawn word by word", func(ops *op.Ops) {
			word(ops, 10, 10, 40, "Só")
			word(ops, 54, 10, 40, "entre")
			word(ops, 98, 10, 40, "nós")
			word(ops, 200, 10, 40, "Hoje")
		}, []string{"Só entre nós", "Hoje"}},
		{"names that come with their commas", func(ops *op.Ops) {
			button(ops, 300, 30, func() {
				word(ops, 10, 8, 60, "Ana,")
				word(ops, 100, 8, 60, "Bruno, ")
				word(ops, 200, 8, 60, "Carla")
			})
		}, []string{"Ana, Bruno, Carla"}},
		{"a row is one thing, and its buttons too", func(ops *op.Ops) {
			at(ops, 0, 40, func() {
				at(ops, 10, 4, func() { button(ops, 50, 18, func() { Say(ops, image.Pt(50, 18), "Ana") }) })
				word(ops, 80, 4, 40, "9h30")
				at(ops, 10, 24, func() { Prose(ops, image.Pt(300, 20), "Bom dia") })
				Row(ops, image.Pt(400, 60))
			})
		}, []string{"Ana, 9h30, Bom dia", "Ana"}},
		{"what a menu covers is not there", func(ops *op.Ops) {
			word(ops, 20, 20, 60, "embaixo")
			word(ops, 200, 20, 60, "ao lado")
			at(ops, 10, 10, func() {
				cover(ops, 120, 100)
				button(ops, 120, 30, func() { word(ops, 10, 8, 60, "Copiar") })
			})
		}, []string{"ao lado", "Copiar"}},
		{"what is scrolled away is not there", func(ops *op.Ops) {
			defer clip.Rect{Max: image.Pt(200, 50)}.Push(ops).Pop()
			word(ops, 0, 10, 60, "aqui")
			word(ops, 0, 80, 60, "abaixo")
		}, []string{"aqui"}},
	} {
		if got := named(window(t, c.draw)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
	how := window(t, func(ops *op.Ops) {
		for i, mark := range []func(){
			func() { Checked(ops, image.Pt(10, 10), true) },
			func() { Checked(ops, image.Pt(10, 10), false) },
			func() { Chosen(ops, image.Pt(10, 10), true) },
			func() { Current(ops, image.Pt(10, 10), true) },
			func() { Current(ops, image.Pt(10, 10), false) },
		} {
			at(ops, 0, i*30, func() {
				button(ops, 100, 30, func() {
					mark()
					word(ops, 20, 4, 50, string(rune('a'+i)))
				})
			})
		}
	})
	for i, want := range []Item{{Name: "a", Kind: Check, On: true}, {Name: "b", Kind: Check}, {Name: "c", Kind: Choice, On: true}, {Name: "d", Kind: Button, Selected: true}, {Name: "e", Kind: Button}} {
		want.At = image.Rect(0, i*30, 100, i*30+30)
		if i >= len(how) || how[i] != want {
			t.Errorf("how a button is: %+v, want %+v at %d", how, want, i)
			break
		}
	}
	all := window(t, func(ops *op.Ops) {
		at(ops, 0, 0, func() {
			at(ops, 10, 4, func() { button(ops, 50, 18, func() { Say(ops, image.Pt(50, 18), "Ana") }) })
			Reached(ops, image.Pt(400, 60), true)
			Row(ops, image.Pt(400, 60))
		})
		at(ops, 0, 100, func() {
			button(ops, 100, 30, func() {
				Say(ops, image.Pt(50, 18), "Copiar")
				Reached(ops, image.Pt(20, 20), true)
			})
		})
	})
	// a field is called what its placeholder said, also when there is something in it
	var search, other struct{ text string }
	field := func(text string) string {
		for _, it := range window(t, func(ops *op.Ops) {
			if text == "" {
				Say(ops, image.Pt(80, 18), "Buscar pessoas")
			}
			editor(ops, 200, 18)
			Written(ops, image.Pt(200, 18), &search, "", text, true)
			at(ops, 0, 50, func() {
				editor(ops, 200, 18)
				Written(ops, image.Pt(200, 18), &other, "", "x", false)
			})
		}) {
			if it.Kind == Field && it.Focused {
				return it.Name + "=" + it.Value
			}
		}
		return ""
	}
	if a, b := field(""), field("ana"); a != "Buscar pessoas=" || b != "Buscar pessoas=ana" {
		t.Errorf("the field is %q, and then %q", a, b)
	}
	// one that can't be used now
	dim := window(t, func(ops *op.Ops) {
		Say(ops, image.Pt(80, 18), "Compartilhar")
		Unusable(ops, image.Pt(100, 36), true)
	})
	if len(dim) != 1 || dim[0].Name != "Compartilhar" || dim[0].Kind != Button || !dim[0].Off {
		t.Errorf("a button that is off: %+v", dim)
	}
	// a row that is a button, with buttons in it
	list := window(t, func(ops *op.Ops) {
		button(ops, 400, 40, func() {
			at(ops, 50, 10, func() { Say(ops, image.Pt(80, 18), "Ana Modelo") })
			at(ops, 180, 5, func() {
				button(ops, 60, 30, func() { Say(ops, image.Pt(50, 18), "Perfil") })
			})
			Reached(ops, image.Pt(400, 40), true)
		})
	})
	if len(list) != 2 || list[0].Name != "Ana Modelo" || list[0].Kind != Button || !list[0].Focused || list[1].Name != "Perfil" || list[1].Focused {
		t.Errorf("a row with a button: %+v", list)
	}
	// and a card with a list of one in it isn't a row
	card := window(t, func(ops *op.Ops) {
		button(ops, 400, 80, func() {
			at(ops, 5, 5, func() { button(ops, 390, 32, func() { Say(ops, image.Pt(80, 18), "Ana Modelo") }) })
			at(ops, 5, 50, func() { Say(ops, image.Pt(80, 18), "esc para fechar") })
		})
	})
	if len(card) != 2 || card[0].Name != "Ana Modelo" || card[0].Kind != Button || card[1].Kind != Text {
		t.Errorf("a card with a list: %+v", card)
	}
	if len(all) != 3 || !all[0].Focused || all[1].Focused || !all[2].Focused {
		t.Errorf("where the keys are: %+v", all)
	}
	Set(false)
	var ops op.Ops
	Say(&ops, size, "ninguém")
	Hint(&ops, size, "ninguém")
	Row(&ops, size)
	var r input.Router
	r.Frame(&ops)
	if got := Read(&r, size); len(got) > 0 {
		t.Errorf("with nobody to read it: %v", got)
	}
}

// The parts of a place that takes the clicks itself are buttons of their own, a slider
// has where it is, and both are told when the keys are on them.
func TestReadParts(t *testing.T) {
	items := window(t, func(ops *op.Ops) {
		at(ops, 20, 20, func() {
			at(ops, 10, 60, func() { Say(ops, image.Pt(40, 18), "1:23") }) // drawn under it: the parts say it
			button(ops, 300, 100, nil)
			at(ops, 10, 60, func() { Part(ops, image.Pt(50, 30), "Reproduzir\x1e") })
			at(ops, 70, 60, func() {
				Slider(ops, image.Pt(200, 30), "Posição", "31 segundos", 0.25)
				Reached(ops, image.Pt(200, 30), true)
			})
		})
	})
	want := []Item{
		{Kind: Button, Name: "Reproduzir", At: image.Rect(30, 80, 80, 110)},
		{Kind: Slide, Name: "Posição", Value: "31 segundos", Along: 0.25, At: image.Rect(90, 80, 290, 110), Focused: true},
	}
	if !slices.Equal(items, want) {
		t.Errorf("read %+v, want %+v", items, want)
	}
	if got := window(t, func(ops *op.Ops) {
		button(ops, 300, 100, nil)
		Slider(ops, image.Pt(200, 30), "Posição", "fim", 7)
	}); len(got) != 1 || got[0].Along != 1 {
		t.Errorf("past its end: %+v", got)
	}
}
