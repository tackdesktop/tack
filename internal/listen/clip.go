package listen

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Said is a line of a clip's transcript.
type Said struct {
	Start, End time.Duration
	Text       string
}

// Can is whether this computer makes transcripts with the transcriber in path. It is asked
// once.
func Can(path string) bool {
	if path == "" {
		return false
	}
	can.Lock()
	defer can.Unlock()
	if yes, ok := can.m[path]; ok {
		return yes
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--can")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	var r struct{ Can bool }
	yes := err == nil && json.Unmarshal(bytes.TrimSpace(out), &r) == nil && r.Can
	if ctx.Err() == nil { // too slow to say is no answer
		can.m[path] = yes
	}
	return yes
}

var can = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// Clip is what is said in the sound or the video in file, in language ("pt-BR"), and the
// language it was heard in. It is over in a small part of the time the clip takes to play; the
// first one in a language waits for the system to get it.
func Clip(ctx context.Context, path, language, file string) (lines []Said, heard string, err error) {
	if path == "" {
		return nil, "", ErrSystem
	}
	cmd := exec.CommandContext(ctx, path, language, file)
	cmd.WaitDelay = 3 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", err
	}
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	why := ErrFailed
	var all []word
	r := bufio.NewScanner(out)
	r.Buffer(nil, 16<<20) // a phrase may be the whole clip
	for r.Scan() {
		var m struct {
			Words                  []word
			State, Language, Error string
		}
		if json.Unmarshal(r.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Error == "system" || m.Error == "unsupported":
			why = ErrSystem
		case m.Error == "language":
			why = ErrLanguage
		case m.Error == "silent": // a video with no sound: nothing is said
			why = nil
		case m.State == "ready":
			heard = m.Language
		case m.State == "done":
			why = nil
		}
		all = append(all, m.Words...)
	}
	_ = cmd.Wait()
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if why != nil {
		return nil, "", why
	}
	return inLines(all), heard, nil
}

type word struct {
	Text       string
	Start, End float64 // in seconds
}

const (
	lineMost = 120 // letters
	pause    = 1500 * time.Millisecond
)

// inLines makes lines of what was said: one for a sentence, and for what comes after a pause;
// a long sentence is cut at a comma, or else at a word.
func inLines(all []word) (out []Said) {
	at := func(s float64) time.Duration { return time.Duration(s * float64(time.Second)).Round(time.Millisecond) }
	var now Said
	comma := Said{} // the line up to its last comma
	end := func() {
		if now.Text = strings.TrimSpace(now.Text); words(now.Text) {
			out = append(out, now)
		} else if now.Text != "" && len(out) > 0 { // a lone full stop
			out[len(out)-1].Text += now.Text
		}
		now, comma = Said{}, Said{}
	}
	for _, w := range all {
		if w.Text == "" {
			continue
		}
		if now.Text != "" && at(w.Start)-now.End >= pause {
			end()
		}
		if now.Text != "" && startsWord(w.Text) && utf8.RuneCountInString(now.Text+w.Text) > lineMost {
			if rest := strings.TrimSpace(strings.TrimPrefix(now.Text, comma.Text)); comma.Text != "" && rest != "" {
				whole := now
				now = comma
				end()
				now = Said{Start: out[len(out)-1].End, End: whole.End, Text: rest}
			} else {
				end()
			}
		}
		if strings.TrimSpace(now.Text) == "" {
			now.Start, now.Text = at(w.Start), ""
		}
		now.Text += w.Text
		now.End = max(now.End, at(w.End))
		switch t := strings.TrimSpace(w.Text); {
		case strings.HasSuffix(t, ".") || strings.HasSuffix(t, "?") || strings.HasSuffix(t, "!") || strings.HasSuffix(t, "。") || strings.HasSuffix(t, "？") || strings.HasSuffix(t, "！"):
			end()
		case strings.HasSuffix(t, ","), strings.HasSuffix(t, ";"), strings.HasSuffix(t, ":"):
			comma = now
		}
	}
	end()
	return out
}

// startsWord is whether s begins another word: languages with no spaces begin one anywhere.
func startsWord(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(r) || unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai)
}
