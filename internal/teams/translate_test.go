package teams

import (
	"context"
	"errors"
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
	ask := func(s string) (text, from string, err error) {
		p.set("POST /messages/languages/pt", s)
		text, blocks, from, err := b.Translate(context.Background(), dm, ts, "pt-BR")
		if (err == nil) != (len(blocks) > 0) {
			t.Errorf("%v, with the blocks %s", err, blocks)
		}
		return text, from, err
	}
	if s, from, err := ask(`[{"id":"1","resultCode":"Success","translatedContent":"<p>Bom <b>dia</b> &lt;todos&gt;</p>","detectedLanguage":{"languageId":"en","score":0.9}}]`); err != nil || s != "Bom dia &lt;todos&gt;" || from != "en" {
		t.Errorf("%q from %q: %v", s, from, err)
	}
	for _, code := range []string{"SkipTranslation", "ContentIsEmpty", "LanguageDetectionFailed"} {
		if _, _, err := ask(`[{"id":"1","resultCode":"` + code + `"}]`); !errors.Is(err, ErrNothingToTranslate) {
			t.Errorf("%s: %v", code, err)
		}
	}
	for _, s := range []string{`[{"id":"1","resultCode":"Odd"}]`, `[]`} {
		if _, _, err := ask(s); err == nil || errors.Is(err, ErrNothingToTranslate) || errors.Is(err, ErrTranslationOff) {
			t.Errorf("%s: %v", s, err)
		}
	}
	p.hook = func(method, u, body string, _ bool) (int, string) {
		if method == "POST" && strings.Contains(u, "/messages/languages/") {
			return 403, `{}`
		}
		return 0, ""
	}
	if _, _, _, err := b.Translate(context.Background(), dm, ts, "en"); !errors.Is(err, ErrTranslationOff) {
		t.Errorf("turned off: %v", err)
	}
	for l, want := range map[string]string{"pt-BR": "pt", "en_US": "en", "zh-TW": "zh-cht", "zh-Hans-CN": "zh-chs", "zh-Hant": "zh-cht", "sr-Latn-RS": "sr-latn", "": "en"} {
		if got := languageCode(l); got != want {
			t.Errorf("%s: %s, want %s", l, got, want)
		}
	}
}
