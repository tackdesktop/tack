package teams

import (
	"strings"
	"testing"
)

func TestTranslate(t *testing.T) {
	b, p, _ := serveRemote(t)
	dm, _ := b.idOf(chatID)
	if _, err := b.load(dm, false); err != nil {
		t.Fatal(err)
	}
	ts := b.sess.World.Latest(dm, 1)[0].TS
	answer := func(s string) string {
		p.set("POST /messages/languages/pt", s)
		text, err := b.translated(dm, ts)
		if err != nil {
			return "erro: " + err.Error()
		}
		return text
	}
	if s := answer(`[{"id":"1","resultCode":"Success","translatedContent":"<p>Bom <b>dia</b> &lt;todos&gt;</p>"}]`); !strings.Contains(s, "*Tradução*") || !strings.Contains(s, "Bom dia &lt;todos&gt;") {
		t.Errorf("%q", s)
	}
	if s := answer(`[{"id":"1","resultCode":"SkipTranslation"}]`); !strings.Contains(s, "já está") {
		t.Error(s)
	}
	if s := answer(`[{"id":"1","resultCode":"Odd"}]`); !strings.Contains(s, "não conseguiu") {
		t.Error(s)
	}
	if s := answer(`[]`); !strings.HasPrefix(s, "erro") {
		t.Error(s)
	}
	for l, want := range map[string]string{"pt-BR": "pt", "en_US": "en", "zh-TW": "zh-cht", "zh-Hans-CN": "zh-chs", "sr-Latn-RS": "sr-latn", "": "en"} {
		if got := languageCode(l); got != want {
			t.Errorf("%s: %s, want %s", l, got, want)
		}
	}
}
