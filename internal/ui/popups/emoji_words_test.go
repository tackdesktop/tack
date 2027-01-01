package popups

import (
	"slices"
	"testing"

	"github.com/some-du6e/clack/internal/acrank"
	"github.com/some-du6e/clack/internal/i18n"
)

// An emoji is found by its name in the app's language, in the picker and in
// the ":" list, and goes in by its own name.
func TestEmojiWords(t *testing.T) {
	set := func(l string) {
		done := make(chan error, 1)
		i18n.SetLocale(l, func(err error) { done <- err })
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	x := epBuild(epStandardFor(true), "google", nil)
	picker := func(q string) (out []string) {
		var s epSearcher
		s.setFrecency(nil)
		ids, rows := s.search(x, q, 12)
		for i := range ids {
			out = append(out, x.rowName(rows[i]))
		}
		return out
	}
	list := func(q string) (out []string) {
		for _, m := range epAutocomplete(x, 0, q, acrank.Options{}) {
			out = append(out, m.Name)
			if len(out) == 12 {
				break
			}
		}
		return out
	}
	if got := picker("foguete"); len(got) > 0 {
		t.Errorf("in English: %v", got)
	}
	set("pt-BR")
	t.Cleanup(func() { set(i18n.EnUS) })
	for q, want := range map[string]string{"rir": "joy", "festa": "tada", "fogue": "rocket", "cafe": "coffee", "café": "coffee", "joia": "+1", "parabéns": "tada", "bandeira_br": "flag-br", "smile": "smile"} {
		if got := picker(q); !slices.Contains(got, want) {
			t.Errorf("picker %q: %v, want %s", q, got, want)
		}
		if got := list(q); !slices.Contains(got, want) {
			t.Errorf(":%s: %v, want %s", q, got, want)
		}
	}
	// many emoji have the same word: the one people mean is the first
	for q, want := range map[string]string{"coração": "heart", "triste": "sob", "festa": "tada", "obrigado": "pray", "kkkk": "joy", "fogo": "fire", "valeu": "+1",
		"urgente": "rotating_light", "alerta": "warning", "errado": "x", "certo": "white_check_mark", "reunião": "calendar", "férias": "palm_tree", "sol": "sunny"} {
		if got := list(q); len(got) == 0 || got[0] != want {
			t.Errorf(":%s starts with %v, want %s", q, got, want)
		}
		if got := picker(q); !slices.Contains(got[:min(3, len(got))], want) {
			t.Errorf("the picker's %s starts with %v, want %s", q, got, want)
		}
	}
	if got := list("rir"); !slices.Contains(got[:min(3, len(got))], "joy") {
		t.Errorf(":rir starts with %v", got)
	}
	if got := list("foguete"); len(got) == 0 || got[0] != "rocket" {
		t.Errorf(":foguete starts with %v", got)
	}
	if got := picker("foguete"); len(got) == 0 || got[0] != "rocket" {
		t.Errorf("the picker's foguete starts with %v", got)
	}
	if got := list("smile"); len(got) == 0 || got[0] != "smile" {
		t.Errorf(":smile starts with %v", got)
	}
}
