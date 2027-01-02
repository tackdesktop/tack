package demo

import (
	"bytes"
	"encoding/json"
	"net/url"
	"slices"

	"github.com/some-du6e/clack/internal/slack"
)

// Transcriber writes what is said in clips.
type Transcriber interface {
	// Transcribe begins it for f, in locale or, with none, in the language the service takes
	// it to be in. What comes of it is told with Transcribed.
	Transcribe(f slack.File, locale string) error
	// Transcript is the whole of a file's.
	Transcript(id string) (slack.Transcription, bool)
	// HideTranscript leaves the message without how it begins.
	HideTranscript(id string) error
}

func (w *World) transcriptAPI(method string, f url.Values) (any, bool) {
	id := orStr(f.Get("file_id"), f.Get("file"))
	t := w.custom.Clips
	if t == nil || id == "" {
		return nil, false
	}
	switch method {
	case "files.retranscribe":
		file, ok := w.fileOf(id)
		if !ok || !file.IsTranscriptionRegionSupported {
			return failMap("file_not_found"), true
		}
		if err := t.Transcribe(file, f.Get("locale")); err != nil {
			return failMap("transcription_failed"), true
		}
		return okMap(), true
	case "files.info":
		if f.Get("include_transcription") != "true" {
			return nil, false
		}
		file, ok := w.fileOf(id)
		if !ok {
			return nil, false
		}
		if whole, ok := t.Transcript(id); ok {
			file.Transcription, _ = json.Marshal(whole)
		}
		return okMap("file", file), true
	case "files.edit":
		if f.Get("exclude_transcription_preview") != "true" {
			return nil, false
		}
		if file, ok := w.fileOf(id); !ok || file.User != "" && file.User != SelfID || t.HideTranscript(id) != nil {
			return failMap("file_not_found"), true
		}
		return okMap(), true
	}
	return nil, false
}

// Transcribed has the messages with the file id show what there is of its transcript now.
func (w *World) Transcribed(id string, t slack.Transcription) {
	t.Lines = nil
	raw, err := json.Marshal(t)
	if err != nil {
		return
	}
	for _, at := range w.messagesWith(id) {
		w.change(at[0], at[1], func(m *slack.Message) {
			if f := fileOf(m, id); f != nil {
				f.Transcription = raw
			}
		})
	}
}

// messagesWith are the conversation and the ts of each message with the file id.
func (w *World) messagesWith(id string) (at [][2]string) {
	w.eachMessage(func(ch string, m *slack.Message) bool {
		if fileOf(m, id) != nil && !slices.Contains(at, [2]string{ch, m.TS}) { // a reply can be in the channel too
			at = append(at, [2]string{ch, m.TS})
		}
		return true
	})
	return at
}

// fileOf is the file id of a message here.
func (w *World) fileOf(id string) (f slack.File, ok bool) {
	w.eachMessage(func(_ string, m *slack.Message) bool {
		if its := fileOf(m, id); its != nil {
			f, ok = *its, true
			f.Transcription = bytes.Clone(f.Transcription)
			if f.User == "" {
				f.User = m.User
			}
		}
		return !ok
	})
	return f, ok
}

// eachMessage gives f copies of the messages here, until it is false.
func (w *World) eachMessage(f func(ch string, m *slack.Message) bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for ch, all := range w.hist {
		for _, m := range all {
			if !f(ch, &m) {
				return
			}
		}
	}
	for ch, threads := range w.replies {
		for _, all := range threads {
			for _, m := range all {
				if !f(ch, &m) {
					return
				}
			}
		}
	}
}

// fileOf is the file id of m, or of a message it shares, to be changed: what was read of m
// before keeps its own.
func fileOf(m *slack.Message, id string) *slack.File {
	its := func(f slack.File) bool { return f.ID == id }
	if i := slices.IndexFunc(m.Files, its); i >= 0 {
		m.Files = slices.Clone(m.Files)
		return &m.Files[i]
	}
	for i := range m.Attachments {
		if j := slices.IndexFunc(m.Attachments[i].Files, its); j >= 0 {
			m.Attachments = slices.Clone(m.Attachments)
			m.Attachments[i].Files = slices.Clone(m.Attachments[i].Files)
			return &m.Attachments[i].Files[j]
		}
	}
	return nil
}
