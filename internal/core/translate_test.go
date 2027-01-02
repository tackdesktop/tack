package core

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
)

func plainDoc(m Message) string { return richtext.PlainText(m.Doc) }

func TestTranslateInPlace(t *testing.T) {
	_, a := dlFake(t)
	const ch, ts = "D1", "1700000000.000100"
	a.S.PutFetched(ch, []slack.Message{{Type: "message", TS: ts, User: "U2", Text: "good morning"}}, a.S.LiveSeq())
	now := func() Message {
		m, ok := a.S.FindHeld(ch, ts)
		if !ok {
			t.Fatal("the message is gone")
		}
		return a.message(ch, &m)
	}
	until := func(what string, is func(m Message) bool) Message {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			if m := now(); is(m) {
				return m
			} else if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, m.Translation)
			}
		}
	}
	state := func(s TranslationState) func(Message) bool {
		return func(m Message) bool { return m.Translation != nil && m.Translation.State == s }
	}
	if m := now(); a.Translatable(&m) {
		t.Error("with nobody to ask")
	}
	nothing, off := errors.New("nothing"), errors.New("off")
	type said struct {
		text, from string
		err        error
	}
	next, asked := make(chan said), make(chan string, 9)
	a.Translator = TranslatorOf(func(_ context.Context, _, _, lang string) (string, json.RawMessage, string, error) {
		asked <- lang
		s := <-next
		return s.text, nil, s.from, s.err
	}, nothing, off)
	if m := now(); !a.Translatable(&m) {
		t.Error("it can't be translated")
	}
	plain := plainDoc(now())

	a.Translate(context.Background(), ch, ts, "pt")
	if m := now(); !state(TranslationPending)(m) || m.Translation.Shown {
		t.Errorf("asked: %+v", m.Translation)
	}
	a.Translate(context.Background(), ch, ts, "pt") // again: it waits for the same answer
	next <- said{text: "bom dia", from: "en"}
	m := until("translated", state(TranslationDone))
	if len(asked) != 1 || !m.Translation.Shown || m.Translation.From != "en" || m.Translation.To != "pt" || m.Text != "good morning" || plainDoc(m) != "bom dia" {
		t.Errorf("%d asked, %+v, %q as %q", len(asked), m.Translation, m.Text, plainDoc(m))
	}
	if d := m.Source(); richtext.PlainText(d) != plain {
		t.Errorf("an edit of it starts with %q", richtext.PlainText(d))
	}
	a.ShowTranslation(ch, ts, false)
	if m := now(); m.Translation.Shown || plainDoc(m) != plain {
		t.Errorf("the original is %q, %+v", plainDoc(m), m.Translation)
	}
	a.Translate(context.Background(), ch, ts, "pt") // it is there: nobody is asked
	if m := now(); len(asked) != 1 || !m.Translation.Shown || plainDoc(m) != "bom dia" {
		t.Errorf("%d asked, %+v", len(asked), m.Translation)
	}

	// another language, and while it comes one more: the last one that was asked for stays
	a.Translate(context.Background(), ch, ts, "es")
	a.Translate(context.Background(), ch, ts, "fr")
	for len(asked) < 3 {
		time.Sleep(time.Millisecond)
	}
	next <- said{text: "x", from: "en"}
	next <- said{text: "x", from: "en"}
	if m := until("the last", state(TranslationDone)); m.Translation.To != "fr" {
		t.Errorf("to %q", m.Translation.To)
	}

	for err, want := range map[error]TranslationState{nothing: TranslationNothing, off: TranslationOff, errors.New("odd"): TranslationFailed} {
		a.Translate(context.Background(), ch, ts, "de")
		next <- said{err: err}
		if m := until(err.Error(), state(want)); m.Translation.Shown || plainDoc(m) != plain {
			t.Errorf("%v: %q, %+v", err, plainDoc(m), m.Translation)
		}
	}

	// an edit: what there is isn't of these words
	a.Translate(context.Background(), ch, ts, "pt")
	next <- said{text: "bom dia", from: "en"}
	until("translated again", state(TranslationDone))
	a.S.PutFetched(ch, []slack.Message{{Type: "message", TS: ts, User: "U2", Text: "good night", Edited: &slack.Edited{TS: "1700000001.000000"}}}, a.S.LiveSeq())
	if m := now(); m.Translation != nil || plainDoc(m) != "good night" {
		t.Errorf("edited: %q, %+v", plainDoc(m), m.Translation)
	}
}

func TestLanguageOf(t *testing.T) {
	for code, want := range map[string]string{"pt-BR": "pt", "en_US": "en", "zh-TW": "zh-Hant", "zh-cht": "zh-Hant", "zh": "zh-Hans", "nn": "nb", "sr-latn": "sr", "xx": "", "": ""} {
		if l, ok := LanguageOf(code); l.Code != want || ok != (want != "") {
			t.Errorf("%q is %q", code, l.Code)
		}
	}
}
