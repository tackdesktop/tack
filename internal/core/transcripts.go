package core

import (
	"context"
	"encoding/json"
	"log"
	"net/url"
	"slices"
	"time"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// What is said in a clip, which the service writes when it is asked to (files.retranscribe).
// How far it is comes with the file: with file_change in Slack, and with the message in other
// services.

// TranscriptLanguage is one a clip can be heard in, with its name in itself.
type TranscriptLanguage struct{ Code, Name string }

// TranscriptLanguages are those a clip can be heard in: Slack's, in its order, or those the
// system of this computer knows, which writes it elsewhere.
func (a *App) TranscriptLanguages() []TranscriptLanguage {
	latin := TranscriptLanguage{"es-LA", "Español (Latinoamérica)"}
	if a.NotSlack {
		latin = TranscriptLanguage{"es-MX", "Español (México)"}
	}
	return []TranscriptLanguage{{"de-DE", "Deutsch (Deutschland)"}, {"en-GB", "English (UK)"}, {"en-US", "English (US)"}, {"es-ES", "Español (España)"}, latin,
		{"fr-FR", "Français (France)"}, {"ja-JP", "日本語"}, {"pt-BR", "Português (Brasil)"}, {"ko-KR", "한국어"}, {"it-IT", "Italiano (Italia)"},
		{"zh-CN", "简体中文"}, {"zh-TW", "繁體中文"}}
}

// Transcribe asks for the transcript of a clip, in locale or in the one the service takes it to
// be in. Until it says more the clip is being heard (useTranscriptionState's isTranscribing).
func (a *App) Transcribe(file, locale, reason string) {
	was := map[store.MsgRef]json.RawMessage{}
	for _, r := range a.S.WithFile(file) {
		a.setTranscription(r, file, func(f *slack.File) {
			was[r] = f.Transcription
			t := slack.TranscriptionOf(f)
			t.Status, t.Lines = "processing", nil
			f.Transcription, _ = json.Marshal(t)
		})
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.bg, time.Minute)
		defer cancel()
		v := url.Values{"file_id": {file}, "reason": {reason}}
		if locale != "" {
			v.Set("locale", locale)
		}
		err := a.C.Call(ctx, "files.retranscribe", v, nil)
		if err == nil {
			return
		}
		log.Printf("core: a clip's transcript: %v", err)
		for r, t := range was {
			a.setTranscription(r, file, func(f *slack.File) {
				if slack.TranscriptionOf(f).Status == "processing" {
					f.Transcription = t
				}
			})
		}
	}()
}

// Transcript is the whole of a clip's transcript.
func (a *App) Transcript(ctx context.Context, file string) (slack.Transcription, error) {
	var r struct {
		File slack.File `json:"file"`
	}
	if err := a.C.Call(ctx, "files.info", url.Values{"file": {file}, "include_transcription": {"true"}}, &r); err != nil {
		return slack.Transcription{}, err
	}
	return slack.TranscriptionOf(&r.File), nil
}

// RemoveTranscriptPreview leaves the messages with a clip of the viewer's without how its
// transcript begins, for everybody.
func (a *App) RemoveTranscriptPreview(ctx context.Context, file string) error {
	if err := a.C.Call(ctx, "files.edit", url.Values{"file": {file}, "exclude_transcription_preview": {"true"}}, nil); err != nil {
		return err
	}
	for _, r := range a.S.WithFile(file) {
		a.setTranscription(r, file, func(f *slack.File) {
			t := slack.TranscriptionOf(f)
			t.Preview = nil
			f.Transcription, _ = json.Marshal(t)
		})
	}
	return nil
}

// setTranscription changes the file of a message, and has the message drawn again.
func (a *App) setTranscription(r store.MsgRef, file string, set func(*slack.File)) {
	if m, ok := a.S.MutateNoted(r.Channel, r.TS, func(m *slack.Message) {
		i := slices.IndexFunc(m.Files, func(f slack.File) bool { return f.ID == file })
		if i < 0 {
			return
		}
		m.Files = slices.Clone(m.Files)
		set(&m.Files[i])
	}); ok {
		a.emitUpdate(r.Channel, &m)
	}
}

// TranscriptState is how far the transcript of a message's file is, without what it says.
func (a *App) TranscriptState(ch, ts, file string) (slack.Transcription, bool) {
	m, ok := a.S.FindHeld(ch, ts)
	if !ok {
		return slack.Transcription{}, false
	}
	for i := range m.Files {
		if m.Files[i].ID == file {
			return slack.TranscriptionOf(&m.Files[i]), true
		}
	}
	return slack.Transcription{}, false
}
