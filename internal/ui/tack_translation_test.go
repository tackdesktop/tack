package ui

import (
	"image"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// A message in another language: it is translated in its place, its line has the way back, and
// the language is asked for once.
func TestTackTranslation(t *testing.T) {
	aloud.Set(true)
	t.Cleanup(func() { aloud.Set(false) })
	shots := os.Getenv("TACK_SHOTS")
	e, s, ids := tackWindow(t, "en-US", image.Pt(1100, 800), 1)
	ch := ids["deploys"]
	people := map[string]string{}
	for _, u := range s.WS.Users {
		people[u.RealName] = u.ID
	}
	ts := s.World.Receive(ch, slack.Message{User: people["Ana Modelo"], Text: "Oi! Você viu o protótipo novo?"})
	s.World.ReceiveReaction(people["Bruno Amostra"], ch, ts, "eyes", true)
	other := s.World.Receive(ch, slack.Message{User: people["Bruno Amostra"], Text: "Deploy 418"})
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	e.settle(500 * time.Millisecond)
	message := func(ts string) core.Message {
		t.Helper()
		m, ok := e.a.data.core.StoredMessage(ch, ts)
		if !ok {
			t.Fatal("the message is gone")
		}
		return m
	}
	at := func(name string) (image.Point, bool) {
		for _, it := range aloud.Read(&e.r, e.size) {
			if it.Name == name {
				return it.At.Min.Add(it.At.Size().Div(2)), true
			}
		}
		return image.Point{}, false
	}
	press := func(name string) {
		t.Helper()
		p, ok := at(name)
		if !ok {
			t.Fatalf("there is no %q", name)
		}
		e.click(p)
		e.settle(300 * time.Millisecond)
	}
	menu := func(ts string) []string {
		t.Helper()
		m := popups.NewMessageMenu(e.a, image.Pt(900, 200), message(ts))
		e.a.ShowOverlay(m)
		e.settle(300 * time.Millisecond)
		return m.Labels()
	}

	if l := menu(ts); !slices.Contains(l, "Translate message") || slices.Contains(l, "See original") {
		t.Fatalf("the menu has %q", l)
	}
	e.shotTo(t, shots, "translation-1-menu")
	press("Translate message")
	d, ok := topOverlay[*popups.TranslationModal](e.a)
	if !ok {
		t.Fatal("the first time, it doesn't ask for the language")
	}
	e.shotTo(t, shots, "translation-2-dialog")
	d.Pick("es", true)
	e.settle(200 * time.Millisecond)
	press("Translate")
	e.until("it translated", 5*time.Second, func() bool { t := message(ts).Translation; return t != nil && t.State == core.TranslationDone })
	e.settle(500 * time.Millisecond)
	if m := message(ts); richtext.PlainText(m.Doc) != "¡Hola! ¿Viste el prototipo nuevo?" || m.Translation.From != "pt" {
		t.Errorf("it is %q, %+v", richtext.PlainText(m.Doc), m.Translation)
	}
	e.until("the preference", 5*time.Second, func() bool { return e.a.data.core.PrefString(core.TranslationPref) == "es" })
	e.shotTo(t, shots, "translation-3-done")
	if l := menu(ts); slices.Contains(l, "Translate message") || !slices.Contains(l, "See original") || !slices.Contains(l, "Change translation language") {
		t.Errorf("translated, the menu has %q", l)
	}
	e.a.closeOverlays()
	e.settle(300 * time.Millisecond)

	press("See original")
	if m := message(ts); richtext.PlainText(m.Doc) != "Oi! Você viu o protótipo novo?" {
		t.Errorf("the original is %q", richtext.PlainText(m.Doc))
	}
	e.shotTo(t, shots, "translation-4-original")
	press("See translation")
	if m := message(ts); richtext.PlainText(m.Doc) != "¡Hola! ¿Viste el prototipo nuevo?" {
		t.Errorf("and the translation %q", richtext.PlainText(m.Doc))
	}
	var more image.Point
	_, line := at("See original")
	for _, it := range aloud.Read(&e.r, e.size) {
		if it.Name == "More actions" && it.At.Dx() == 20 {
			more = it.At.Min.Add(image.Pt(10, 10))
		}
	}
	if !line || more == (image.Point{}) {
		t.Fatal("the line has no menu")
	}
	e.click(more)
	e.settle(300 * time.Millisecond)
	l, ok := topOverlay[*popups.Menu](e.a)
	if !ok || !slices.Equal(l.Labels(), []string{"Translated from Portuguese", "Change translation language", "Translation settings"}) {
		t.Fatalf("the line's menu is %+v", l)
	}
	e.shotTo(t, shots, "translation-5-line-menu")
	e.a.closeOverlays()

	// with the language chosen it isn't asked for again, and there may be nothing to translate
	e.a.ShowOverlay(popups.NewMessageMenu(e.a, image.Pt(900, 200), message(other)))
	e.settle(300 * time.Millisecond)
	press("Translate message")
	if _, ok := topOverlay[*popups.TranslationModal](e.a); ok {
		t.Error("it asks for the language again")
	}
	e.until("the answer", 5*time.Second, func() bool { t := message(other).Translation; return t != nil && t.State != core.TranslationPending })
	e.settle(300 * time.Millisecond)
	if _, ok := at("Nothing to translate here."); message(other).Translation.State != core.TranslationNothing {
		t.Errorf("%+v, said %v", message(other).Translation, ok)
	}
	e.shotTo(t, shots, "translation-6-nothing")
	e.setDark(true)
	e.settle(500 * time.Millisecond)
	e.shotTo(t, shots, "translation-7-dark")
	popups.OpenPreferencesSection("language_region")
	e.settle(800 * time.Millisecond)
	e.shotTo(t, shots, "translation-8-prefs")
}
