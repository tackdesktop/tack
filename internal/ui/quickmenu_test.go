package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/ui/menubar"
)

func quickLines(list []menubar.Entry) string {
	var b strings.Builder
	var walk func([]menubar.Entry, string)
	walk = func(list []menubar.Entry, in string) {
		for _, e := range list {
			switch {
			case e.Sep:
				b.WriteString(in + "-\n")
			case e.Header:
				b.WriteString(in + "[" + e.Title + "]\n")
			default:
				b.WriteString(in + e.Title + "\n")
			}
			walk(e.Sub, in+"  ")
		}
	}
	walk(list, "")
	return b.String()
}

// The menu bar icon and the Dock list what is unread, mentions and direct
// messages first; they are remade only when that changes, and the icon goes
// away with its preference.
func TestQuickMenus(t *testing.T) {
	a, _, _ := fakePrefsApp(t)
	oldS, oldH, oldD := quickStatus, quickHideStatus, quickDock
	t.Cleanup(func() { quickStatus, quickHideStatus, quickDock, quickAnyOS = oldS, oldH, oldD, false })
	quickAnyOS = true
	var label, status, dock string
	made, hidden := 0, 0
	quickStatus = func(l, _ string, list []menubar.Entry) { label, status = l, quickLines(list); made++ }
	quickHideStatus = func() { hidden++ }
	quickDock = func(list []menubar.Entry) { dock = quickLines(list) }

	a.syncQuickMenus()
	if made != 0 {
		t.Fatal("the menus show without being asked for")
	}
	a.opts.QuickMenus = true
	m := a.model()
	m.Convs = map[string]*convInfo{
		"C1": {ID: "C1", Name: "geral", Kind: "channel", Unread: true, Latest: "9"},
		"C2": {ID: "C2", Name: "deploys", Kind: "channel", Unread: true, Mentions: 2, Latest: "1"},
		"D1": {ID: "D1", Name: "Ana", Kind: "im", Unread: true, Latest: "5"},
		"C3": {ID: "C3", Name: "mudo", Kind: "channel", Unread: true, Muted: true},
		"C4": {ID: "C4", Name: "lido", Kind: "channel"},
	}
	m.SelfActive = true
	m.version++
	a.syncQuickMenus()
	want := "[Unread]\nAna\n# deploys (2)\n# geral\n-\nSet yourself as away\nPause notifications\n  For 30 minutes\n  For 1 hour\n  For 2 hours\n  Until tomorrow\n"
	if dock != want {
		t.Errorf("the Dock's menu:\n%s\nwant:\n%s", dock, want)
	}
	if w := "Open " + AppName + "\n-\n" + want + "-\nPreferences…\nQuit " + AppName + "\n"; status != w {
		t.Errorf("the icon's menu:\n%s\nwant:\n%s", status, w)
	}
	n := made
	a.syncQuickMenus()
	if made != n {
		t.Error("remade with nothing new")
	}
	for i := range 12 {
		id := "D9" + string(rune('a'+i))
		m.Convs[id] = &convInfo{ID: id, Name: id, Kind: "im", Unread: true}
	}
	m.version++
	a.syncQuickMenus()
	if !strings.Contains(dock, "7 more…\n") {
		t.Errorf("a long list isn't cut:\n%s", dock)
	}
	m.Convs = map[string]*convInfo{}
	m.version++
	a.syncQuickMenus()
	if !strings.HasPrefix(dock, "No unread messages\n") || label != "" {
		t.Errorf("label %q, menu:\n%s", label, dock)
	}
	a.prefs.NoMenuBarIcon = true
	n = made
	a.syncQuickMenus()
	if hidden != 1 || made != n {
		t.Errorf("hidden %d times, made %d more", hidden, made-n)
	}
}

func TestMinutesToTomorrow(t *testing.T) {
	at := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	if n := minutesToTomorrow(at); n != 9*60+31 {
		t.Error(n)
	}
}
