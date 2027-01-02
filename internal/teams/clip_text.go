package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/listen"
	"github.com/some-du6e/clack/internal/slack"
)

// clipTexts are what is said in the clips of messages, written on this computer when the
// viewer asks for it. Teams has a transcript of meetings, and none of these.
type clipTexts struct {
	mu   sync.Mutex
	all  map[string]*clipText // by file
	turn chan struct{}        // one at a time
}

type clipText struct {
	slack.Transcription
	Hidden bool `json:"hidden,omitempty"` // the message doesn't show how it begins
}

const (
	clipTextPatience = 30 * time.Minute
	clipTextMost     = 1 << 30 // bytes of a clip
	previewMost      = 200     // letters of how it begins
)

// shown is what a message has of it.
func (t *clipText) shown() slack.Transcription {
	s := t.Transcription
	s.Preview, s.Lines = nil, nil
	if t.Hidden || len(t.Lines) == 0 {
		return s
	}
	var words []string
	for _, l := range t.Lines {
		words = append(words, strings.Fields(l.Contents)...)
	}
	n, letters := 0, 0
	for n < len(words) && letters+len([]rune(words[n])) <= previewMost {
		letters += len([]rune(words[n])) + 1
		n++
	}
	s.Preview = &slack.TranscriptPreview{Content: strings.Join(words[:n], " "), HasMore: n < len(words)}
	if n == 0 { // one word with no end: a language with no spaces
		s.Preview.Content = string([]rune(words[0])[:previewMost])
	}
	return s
}

// textOfLocked is what is known of a file's; nil: nothing.
func (b *Bridge) textOfLocked(id string) *clipText {
	if t, ok := b.texts.all[id]; ok {
		return t
	}
	if b.texts.all == nil {
		b.texts.all = map[string]*clipText{}
	}
	var t *clipText
	if kept := b.callStore.read("clip " + id); len(kept) == 1 {
		t = &clipText{}
		if json.Unmarshal([]byte(kept[0].Content), t) != nil || t.Status != "complete" {
			t = nil
		}
	}
	b.texts.all[id] = t
	return t
}

// keepText remembers t, and has the messages show it.
func (b *Bridge) keepText(id string, t *clipText) {
	b.texts.mu.Lock()
	_ = b.textOfLocked(id)
	b.texts.all[id] = t
	b.texts.mu.Unlock()
	if t.Status == "complete" && b.callStore != nil {
		if raw, err := json.Marshal(t); err == nil {
			b.callStore.replace("clip "+id, []rawMessage{{ID: id, Content: string(raw)}})
			b.callStore.Flush()
		}
	}
	b.sess.World.Transcribed(id, t.shown())
}

// withTexts has each of files that plays say whether what is said in it can be written here,
// and what there is of it.
func (b *Bridge) withTexts(files []slack.File) []slack.File {
	for i := range files {
		b.withText(&files[i])
	}
	return files
}

// withText is also called with the world's lock: what it has to ask or read is asked once.
func (b *Bridge) withText(f *slack.File) {
	if !slack.FileIsPlayableAudio(f) && !slack.FileIsPlayableVideo(f) || soundOf(*f) == "" {
		return
	}
	if b.remote != nil && !listen.Can(b.listener()) {
		return
	}
	f.IsTranscriptionRegionSupported = true
	b.texts.mu.Lock()
	t := b.textOfLocked(f.ID)
	b.texts.mu.Unlock()
	if t != nil {
		f.Transcription, _ = json.Marshal(t.shown())
	}
}

// soundOf is where what f plays is read.
func soundOf(f slack.File) string {
	link := or(f.MP4, f.URLPrivate)
	if slack.FileIsPlayableAudio(&f) {
		link = or(f.AAC, f.URLPrivate)
	}
	if !isClip(link) && !InStorage(link) {
		return ""
	}
	return link
}

func (b *Bridge) Transcript(id string) (slack.Transcription, bool) {
	b.texts.mu.Lock()
	defer b.texts.mu.Unlock()
	t := b.textOfLocked(id)
	if t == nil {
		return slack.Transcription{}, false
	}
	return t.Transcription, true
}

func (b *Bridge) HideTranscript(id string) error {
	b.texts.mu.Lock()
	t := b.textOfLocked(id)
	b.texts.mu.Unlock()
	if t == nil {
		return errNotHere
	}
	now := *t
	now.Hidden = true
	b.keepText(id, &now)
	return nil
}

func (b *Bridge) Transcribe(f slack.File, locale string) error {
	link := soundOf(f)
	if link == "" {
		return logged(errNotHere)
	}
	b.texts.mu.Lock()
	was := b.textOfLocked(f.ID)
	if was != nil && was.Status == "processing" {
		b.texts.mu.Unlock()
		return nil
	}
	if was == nil {
		was = &clipText{}
	}
	now := &clipText{Hidden: was.Hidden}
	now.Status = "processing"
	b.texts.all[f.ID] = now
	if b.texts.turn == nil {
		b.texts.turn = make(chan struct{}, 1)
	}
	b.texts.mu.Unlock()
	b.sess.World.Transcribed(f.ID, now.shown())
	go b.transcribe(f, link, locale, *was)
	return nil
}

// transcribe writes what is said in f; with a failure it has what it was before.
func (b *Bridge) transcribe(f slack.File, link, locale string, was clipText) {
	now := clipText{Hidden: was.Hidden}
	lines, heard, err := b.linesOf(f, link, or(locale, b.CallLanguage()))
	switch {
	case err == nil && len(lines) == 0:
		if now = was; now.Status == "complete" { // in another language there was something
			b.notice(say("Nothing was heard in this language", "Nada foi ouvido neste idioma"))
		} else {
			now.Status = "fatal" // nobody speaks in it
			b.notice(say("There is no speech in this clip", "Não há fala neste clipe"))
		}
	case err == nil:
		now.Status, now.Locale = "complete", heard
		for _, l := range lines {
			now.Lines = append(now.Lines, slack.TranscriptLine{StartMS: int(l.Start.Milliseconds()), EndMS: int(l.End.Milliseconds()), Contents: l.Text})
		}
	case b.ctx.Err() != nil:
		return
	default:
		log.Printf("teams: a clip's transcript: %v", err)
		if now = was; now.Status != "complete" {
			now.Status = "failed"
		}
		if errors.Is(err, listen.ErrLanguage) {
			b.notice(say("There is no transcript in this language yet", "Ainda não há transcrição neste idioma"))
		} else {
			b.notice(say("Transcript generation failed. Please try again.", "Não deu para gerar a transcrição. Tente de novo."))
		}
	}
	b.keepText(f.ID, &now)
}

func (b *Bridge) linesOf(f slack.File, link, language string) ([]listen.Said, string, error) {
	if b.remote == nil {
		return madeUpText(f), language, nil
	}
	ctx, cancel := context.WithTimeout(b.ctx, clipTextPatience)
	defer cancel()
	select {
	case b.texts.turn <- struct{}{}:
		defer func() { <-b.texts.turn }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	dir, err := os.MkdirTemp("", "tack-clip-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "clip."+or(safeKind(f.Filetype), "mp4"))
	began := time.Now()
	if err := b.download(ctx, link, path); err != nil {
		return nil, "", err
	}
	came := time.Since(began)
	lines, heard, err := listen.Clip(ctx, b.listener(), language, path)
	if err == nil {
		log.Printf("teams: a clip's transcript: %d lines of %d s, %v to read it and %v to hear it", len(lines), f.DurationMS/1000, came.Round(time.Millisecond), (time.Since(began) - came).Round(time.Millisecond))
	}
	return lines, heard, err
}

func (b *Bridge) download(ctx context.Context, link, path string) error {
	body, _, err := b.DocumentFrom(ctx, link, 0)
	if err != nil {
		return err
	}
	defer body.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(body, clipTextMost+1))
	if n > clipTextMost {
		err = fmt.Errorf("teams: a clip of more than %d MB", clipTextMost>>20)
	}
	return errors.Join(err, out.Close())
}

// safeKind is kind, when a file's name can end with it: the system goes by it.
func safeKind(kind string) string {
	if slices.Contains([]string{"m4a", "mp3", "wav", "mp4", "mov", "m4v"}, kind) {
		return kind
	}
	return ""
}

// madeUpText is what is said in a clip of the made-up company.
func madeUpText(f slack.File) (out []listen.Said) {
	said := []string{"Oi, pessoal, tudo bem?", "Acabei de olhar o protótipo e ficou ótimo.", "Só senti falta do botão de voltar na segunda tela.",
		"Consegue colocar antes da reunião de quinta?", "Qualquer coisa me chama aqui. Valeu!"}
	each := time.Duration(max(f.DurationMS, 10000)/len(said)) * time.Millisecond
	for i, s := range said {
		out = append(out, listen.Said{Start: each * time.Duration(i), End: each * time.Duration(i+1), Text: s})
	}
	return out
}
