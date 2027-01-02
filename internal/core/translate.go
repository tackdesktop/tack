package core

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
)

// A message in another language is read in its own place, as in Slack (AiTranslationsBar): its
// words give way to the translation, which the service makes when it is asked, and come back.

// TranslationPref is Slack's preference of the language messages are translated into, the
// interface's while there is none.
const TranslationPref = "slack_ai_translation_target_language"

// Translated is what a service made of a message.
type Translated struct {
	Text   string
	Blocks json.RawMessage
	From   string // the language it was in, "" when the service isn't sure
}

// What a Translator says of a message it doesn't translate.
var (
	ErrNothingToTranslate = errors.New("core: nothing to translate")
	ErrTranslationOff     = errors.New("core: the organization turned translation off")
)

// Translator asks the service for a message in another language.
type Translator func(ctx context.Context, ch, ts, lang string) (Translated, error)

// TranslatorOf is ask as a Translator, with the errors it has for a message that has nothing
// to translate and for an organization that turned this off.
func TranslatorOf(ask func(ctx context.Context, ch, ts, lang string) (string, json.RawMessage, string, error), nothing, off error) Translator {
	return func(ctx context.Context, ch, ts, lang string) (t Translated, err error) {
		t.Text, t.Blocks, t.From, err = ask(ctx, ch, ts, lang)
		switch {
		case errors.Is(err, nothing):
			err = ErrNothingToTranslate
		case errors.Is(err, off):
			err = ErrTranslationOff
		}
		return t, err
	}
}

// TranslationState is how far a translation is.
type TranslationState int

const (
	TranslationPending TranslationState = iota
	TranslationDone
	TranslationNothing // it is in that language, or says nothing
	TranslationOff
	TranslationFailed
)

// Translation is a message's, in the language To. Shown: the message's Doc is it.
type Translation struct {
	State    TranslationState
	From, To string
	Shown    bool
	Original richtext.Doc // the message's own words, while it is shown
}

// Source is what m itself says, whatever language it is read in.
func (m *Message) Source() richtext.Doc {
	if t := m.Translation; t != nil && t.Shown {
		return t.Original
	}
	return m.Doc
}

// AsWritten is m in its own words, for what shows a message without the line that says that it
// is translated: a search, Activity, Later.
func (m Message) AsWritten() Message {
	m.Doc, m.Translation = m.Source(), nil
	return m
}

type translation struct {
	Translation
	text   string
	blocks json.RawMessage
	edited string // the change of the message it is of
}

// TranslationLanguage is the language messages are translated into, as "pt-BR".
func (a *App) TranslationLanguage() string {
	if l := a.PrefString(TranslationPref); l != "" {
		return l
	}
	return i18n.Locale()
}

// Translatable is whether the service can be asked for m in another language.
func (a *App) Translatable(m *Message) bool {
	return a.Translator != nil && !m.Ephemeral && !m.System && !m.Tombstone && !m.Pending && !m.Failed && len(m.Huddle) == 0 && (strings.TrimSpace(m.Text) != "" || len(m.Blocks) > 0)
}

// Translate has ch's message ts read in the language lang, TranslationLanguage for "". It
// comes back at once: what the service says shows in the message.
func (a *App) Translate(ctx context.Context, ch, ts, lang string) {
	if lang == "" {
		lang = a.TranslationLanguage()
	}
	m, ok := a.S.FindHeld(ch, ts)
	if !ok || a.Translator == nil {
		return
	}
	edited, key := editOf(&m), ch+"/"+ts
	a.mu.Lock()
	if a.translations == nil {
		a.translations = map[string]*translation{}
	}
	if t := a.translations[key]; t != nil && t.To == lang && t.edited == edited && (t.State == TranslationPending || t.State == TranslationDone) {
		shown := t.Shown || t.State == TranslationPending
		t.Shown = true
		a.mu.Unlock()
		if !shown {
			a.emitUpdate(ch, &m)
		}
		return
	}
	t := &translation{Translation: Translation{To: lang}, edited: edited}
	a.translations[key] = t
	a.mu.Unlock()
	a.emitUpdate(ch, &m)
	go func() {
		res, err := a.Translator(ctx, ch, ts, lang)
		a.mu.Lock()
		t.State, t.Shown = TranslationDone, true
		switch {
		case errors.Is(err, ErrNothingToTranslate), err == nil && strings.TrimSpace(res.Text) == "" && len(res.Blocks) == 0:
			t.State = TranslationNothing
		case errors.Is(err, ErrTranslationOff):
			t.State = TranslationOff
		case err != nil:
			t.State = TranslationFailed
			log.Printf("core: a translation: %v", err)
		}
		t.text, t.blocks, t.From = res.Text, res.Blocks, res.From
		last := a.translations[key] == t
		a.mu.Unlock()
		if m, ok := a.S.FindHeld(ch, ts); ok && last {
			a.emitUpdate(ch, &m)
		}
	}()
}

// ShowTranslation puts the translation a message has in place of its words, or these back.
func (a *App) ShowTranslation(ch, ts string, on bool) {
	a.mu.Lock()
	t := a.translations[ch+"/"+ts]
	change := t != nil && t.State == TranslationDone && t.Shown != on
	if change {
		t.Shown = on
	}
	a.mu.Unlock()
	if m, ok := a.S.FindHeld(ch, ts); ok && change {
		a.emitUpdate(ch, &m)
	}
}

// translated gives v, which is m, the translation it has. One of the words before a change of
// the message goes.
func (a *App) translated(v *Message, m *slack.Message, ch string, rn *refNames) {
	key := v.Channel + "/" + m.TS
	a.mu.Lock()
	t := a.translations[key]
	if t != nil && t.edited != editOf(m) {
		delete(a.translations, key)
		t = nil
	}
	if t == nil {
		a.mu.Unlock()
		return
	}
	now := *t
	a.mu.Unlock()
	now.Shown = now.Shown && now.State == TranslationDone
	v.Translation = &now.Translation
	if !now.Shown {
		return
	}
	now.Original = v.Doc
	in := *m
	in.Text, in.Blocks = now.text, now.blocks
	v.Doc = richtext.FromMessageIn(rn, &in, ch)
	v.Refs = rn.refs
}

func editOf(m *slack.Message) string {
	if m.Edited == nil {
		return ""
	}
	return m.Edited.TS
}
