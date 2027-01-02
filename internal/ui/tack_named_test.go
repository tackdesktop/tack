package ui

import (
	"image"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
)

// A search's address says which results to show, and a person by their id: what is read,
// in the search box and the history, is the search.
func TestSearchOf(t *testing.T) {
	for r, want := range map[Route]string{
		"search?q=deploy": "deploy",
		"search?q=" + Route(url.QueryEscape("from:<@U1> 100%")) + "&module=files": "from:<@U1> 100%",
		"search?q=a b&module=messages":                                            "a b",
		"search?q=50%":                                                            "50%",
		"c/C1":                                                                    "",
	} {
		if got := searchOf(r); got != want {
			t.Errorf("%s: %q, want %q", r, got, want)
		}
	}
}

// What the window calls things in Portuguese: pages in the history, a search by its words,
// a group by its name in the list of direct messages.
func TestTackNames(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	a := e.a
	var who string
	e.until("the people", 20*time.Second, func() bool {
		for _, c := range a.model().Convs {
			if c.Kind == "im" && c.User != "" && c.displayName() != "" {
				who = c.User
				return true
			}
		}
		return false
	})
	for _, p := range []Route{"activity", "directories", "files", "calendar", "later", "saved", "threads", "unreads"} {
		h, ok := a.historyEntryFor(p)
		if en := pageName(p); p == "threads" {
			if h.label != "Todas as threads" {
				t.Errorf("%s is %q", p, h.label)
			}
		} else if !ok || h.label == en || h.label != i18n.L(en) {
			t.Errorf("%s is %q", p, h.label)
		}
	}
	h, ok := a.historyEntryFor("search?q=" + Route(url.QueryEscape("from:<@"+who+">")) + "&module=files")
	if !ok || strings.ContainsAny(h.label, "%&<>") || !strings.HasPrefix(h.label, "from:@") {
		t.Errorf("the search is %q", h.label)
	}
	group := ""
	for name := range ids {
		if strings.Contains(name, "App da loja") {
			group = name
		}
	}
	if group == "" {
		t.Fatal("no group with a name")
	}
	a.Navigate("dms")
	e.until("the group by its name", 20*time.Second, func() bool { return slices.Contains(e.drawnFrame(), "App da loja") })
}

// The line of a conversation is what its last message says, without the message it forwards.
func TestTackLineOfAForwardedMessage(t *testing.T) {
	e, _, _ := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	e.a.Navigate("dms")
	has := func(what string) bool {
		return slices.ContainsFunc(e.drawnFrame(), func(s string) bool { return strings.Contains(s, what) })
	}
	e.until("the conversations", 10*time.Second, func() bool { return has("Você viu isto?") })
	if has("conexão esgotada") {
		t.Error("the line has the forwarded message too")
	}
}
