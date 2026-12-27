package teams

import (
	"strings"
	"testing"
	"time"
)

// The other tests read the texts in the language they were written in.
func init() { language = func() string { return "pt-BR" } }

func TestTextsFollowTheLanguage(t *testing.T) {
	was := language
	defer func() { language = was }()
	b, _, _ := serveRemote(t)
	day := time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local)
	head := func() string {
		for _, x := range b.agendaBlocks(day, nil) {
			if o, ok := x.(obj); ok && o["type"] == "section" {
				return o["text"].(obj)["text"].(string)
			}
		}
		return ""
	}
	if got := head(); !strings.HasPrefix(got, "*Hoje, segunda, 28 de dezembro*") {
		t.Errorf("Portuguese: %q", got)
	}
	language = func() string { return "en-US" }
	if got := head(); got != "*Today, Monday, December 28*\nNo meetings." {
		t.Errorf("English: %q", got)
	}
	if _, text, _ := presenceOf("Busy"); text != "Busy" {
		t.Errorf("a busy person: %q", text)
	}
	for pt, en := range english {
		if strings.ContainsAny(en, "ãõçêáéíóú") {
			t.Errorf("%q is still %q", pt, en)
		}
		if strings.Count(pt, "%") != strings.Count(en, "%") {
			t.Errorf("%q and %q have different values", pt, en)
		}
	}
}

// A new language reaches what is already on the screen.
func TestLanguageChangesWhatIsShown(t *testing.T) {
	was := language
	defer func() { language = was }()
	b, _, call := serveRemoteAs(t, true)
	if sectionID(call, "Reuniões") == "" {
		t.Fatalf("sections: %v", sectionsOf(call))
	}
	language = func() string { return "en-US" }
	b.relabel()
	if sectionID(call, "Meetings") == "" || sectionID(call, "Reuniões") != "" {
		t.Errorf("sections: %v", sectionsOf(call))
	}
}
