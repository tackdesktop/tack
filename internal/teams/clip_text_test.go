package teams

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

// clipListener is a transcriber of clips: it says what is in the file it is given, and notes
// each time it is asked in told. gate, when it has something, is what it waits for.
func clipListener(t *testing.T) (path, told, gate string) {
	dir := t.TempDir()
	path, told, gate = filepath.Join(dir, "listen"), filepath.Join(dir, "told"), filepath.Join(dir, "gate")
	err := os.WriteFile(path, []byte(`#!/bin/sh
if [ "$1" = "--can" ]; then echo '{"can":true}'; exit; fi
echo "$1 ${2##*.}" >> '`+told+`'
while [ -e '`+gate+`' ]; do sleep 0.02; done
if [ "$1" = "xx" ]; then echo '{"error":"language"}'; exit 1; fi
echo "{\"state\":\"ready\",\"language\":\"$1\"}"
if [ "$1" = "it-IT" ]; then echo '{"state":"done"}'; exit; fi
if [ "$1" = "en-US" ]; then echo '{"words":[{"text":"Hi.","start":0,"end":1}]}'; else
echo "{\"words\":[{\"text\":\"$(cat "$2")\",\"start\":0.5,\"end\":1.5},{\"text\":\" Tudo bem?\",\"start\":2,\"end\":3}]}"; fi
echo '{"state":"done"}'
`), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	return path, told, gate
}

const voiceIn = "https://eu-api.asm.skype.com/v1/objects/0-eu-d1-voz/views/audio"

// voiceMessage has one in the chat, and returns where and the file.
func voiceMessage(t *testing.T, b *Bridge, p *fakePage, call func(string, ...string) map[string]any) (ch string, now func() slack.File) {
	t.Helper()
	ch = b.byConv[chatID]
	cards, _ := json.Marshal([]obj{{"contentType": audioCard, "content": `{"duration":"PT12S","media":[{"url":"` + voiceIn + `"}]}`}})
	raw, _ := json.Marshal(obj{"id": filedID, "from": "8:orgid:ana", "messagetype": "RichText/Html", "content": "", "conversationLink": "https://x/conversations/" + chatID,
		"composetime": "2023-11-14T22:13:29Z", "originalarrivaltime": "2023-11-14T22:13:29Z", "properties": obj{"cards": string(cards)}})
	p.set("conversations/"+chatID+"/messages", `{"messages":[`+string(raw)+`]}`)
	call("conversations.history", "channel", ch)
	return ch, func() slack.File {
		for _, m := range b.sess.World.Latest(ch, 9) {
			if len(m.Files) == 1 {
				return m.Files[0]
			}
		}
		t.Fatal("no message with a file")
		return slack.File{}
	}
}

// What is said in a voice message is written on this computer, once it is asked for: the
// message shows how it begins, the rest is given when it is opened, and it is there in the
// next run.
func TestClipTranscript(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	var told, gate string
	b.ListenPath, told, gate = clipListener(t)
	dir, key := t.TempDir(), bytes.Repeat([]byte{7}, 32)
	if err := b.KeepCalls(dir, key); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.clip = []byte("Bom dia.")
	p.mu.Unlock()
	_, now := voiceMessage(t, b, p, call)
	f := now()
	if !f.IsTranscriptionRegionSupported || len(f.Transcription) != 0 {
		t.Fatalf("before: %+v", f)
	}
	is := func(status string) func() bool {
		return func() bool { f := now(); return slack.TranscriptionOf(&f).Status == status }
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 { // asked twice, it is made once
		if r := call("files.retranscribe", "file_id", f.ID, "reason", "generate-transcript"); r["ok"] != true {
			t.Fatal(r)
		}
	}
	if !is("processing")() {
		t.Errorf("while it is made: %s", now().Transcription)
	}
	_ = os.Remove(gate)
	eventually(t, "it was never there", is("complete"))
	f = now()
	if s := slack.TranscriptionOf(&f); s.Preview == nil || s.Preview.Content != "Bom dia. Tudo bem?" || s.Preview.HasMore || s.Lines != nil {
		t.Errorf("the message has %s", f.Transcription)
	}
	whole := func(call func(string, ...string) map[string]any) string {
		file, _ := call("files.info", "file", f.ID, "include_transcription", "true")["file"].(map[string]any)
		raw, _ := json.Marshal(file["transcription"])
		return string(raw)
	}
	const lines = `"lines":[{"contents":"Bom dia.","end_time_ms":1500,"start_time_ms":500},{"contents":"Tudo bem?","end_time_ms":3000,"start_time_ms":2000}]`
	if s := whole(call); !strings.Contains(s, lines) {
		t.Errorf("the whole of it is %s", s)
	}
	if said, _ := os.ReadFile(told); strings.Count(string(said), "\n") != 1 || !strings.HasSuffix(string(said), " m4a\n") {
		t.Errorf("it was asked for %q", said)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "tack-clip-*")); len(left) > 0 {
		t.Errorf("left on the disk: %q", left)
	}

	// without its beginning in the message
	if r := call("files.edit", "file", f.ID, "exclude_transcription_preview", "true"); r["ok"] == true {
		t.Error("somebody else's preview was taken away")
	}
	if err := b.HideTranscript(f.ID); err != nil {
		t.Fatal(err)
	}
	if f = now(); slack.TranscriptionOf(&f).Preview != nil || slack.TranscriptionOf(&f).Status != "complete" {
		t.Errorf("hidden: %s", f.Transcription)
	}

	// another language, and one there is none for
	call("files.retranscribe", "file_id", f.ID, "locale", "en-US", "reason", "transcript-language-change")
	eventually(t, "it was never in English", func() bool { f := now(); return slack.TranscriptionOf(&f).Locale == "en-US" })
	call("files.retranscribe", "file_id", f.ID, "locale", "xx", "reason", "transcript-language-change")
	if !is("processing")() {
		t.Error("the third wasn't asked for")
	}
	eventually(t, "it was never as before", is("complete"))
	if s := whole(call); !strings.Contains(s, `"contents":"Hi."`) {
		t.Errorf("after one that failed there is %s", s)
	}
	there, _ := os.ReadDir(dir)
	if len(there) == 0 {
		t.Error("nothing is kept")
	}
	for _, e := range there {
		if raw, _ := os.ReadFile(filepath.Join(dir, e.Name())); bytes.Contains(raw, []byte("Hi.")) {
			t.Error("it is on the disk for anybody to read")
		}
	}

	// the next run
	next, p2, call2 := serveRemoteAs(t, true)
	next.ListenPath = b.ListenPath
	if err := next.KeepCalls(dir, key); err != nil {
		t.Fatal(err)
	}
	_, later := voiceMessage(t, next, p2, call2)
	if f := later(); slack.TranscriptionOf(&f).Status != "complete" || slack.TranscriptionOf(&f).Preview != nil || !strings.Contains(whole(call2), `"contents":"Hi."`) {
		t.Errorf("in the next run the message has %s, and the whole is %s", f.Transcription, whole(call2))
	}
}

// One that can't be read, or that this computer can't hear, says so.
func TestClipTranscriptRefused(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	b.ListenPath, _, _ = clipListener(t)
	_, now := voiceMessage(t, b, p, call)
	f := now() // p.clip is nil: it is gone
	if r := call("files.retranscribe", "file_id", f.ID); r["ok"] != true {
		t.Fatal(r)
	}
	eventually(t, "it never failed", func() bool { f := now(); return slack.TranscriptionOf(&f).Status == "failed" })
	if r := call("files.retranscribe", "file_id", "F0NONE"); r["ok"] == true {
		t.Error("a file that isn't here")
	}

	b, p, call = serveRemoteAs(t, true)
	b.ListenPath = filepath.Join(t.TempDir(), "none")
	_, now = voiceMessage(t, b, p, call)
	f = now()
	if f.IsTranscriptionRegionSupported {
		t.Error("it is offered where there is no transcriber")
	}
	if r := call("files.retranscribe", "file_id", f.ID); r["ok"] == true {
		t.Error("it was taken where there is no transcriber")
	}
}

// Nobody speaks in it: there is no transcript to have. In another language than the one there
// is one in, that one stays.
func TestClipWithoutSpeech(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	path, told, _ := clipListener(t)
	b.ListenPath = path
	_, now := voiceMessage(t, b, p, call)
	p.clip = []byte("oi")
	f := now()
	is := func(status, locale string) func() bool {
		return func() bool {
			f := now()
			t := slack.TranscriptionOf(&f)
			return t.Status == status && t.Locale == locale
		}
	}
	call("files.retranscribe", "file_id", f.ID, "locale", "it-IT")
	eventually(t, "it never said there is none", is("fatal", ""))
	call("files.retranscribe", "file_id", f.ID, "locale", "pt-BR")
	eventually(t, "it can't be asked for in another language", is("complete", "pt-BR"))
	call("files.retranscribe", "file_id", f.ID, "locale", "it-IT")
	eventually(t, "it was never heard again", func() bool { all, _ := os.ReadFile(told); return strings.Count(string(all), "it-IT") == 2 })
	eventually(t, "what there was is gone", is("complete", "pt-BR"))
}

func TestTranscriptPreview(t *testing.T) {
	show := func(lines ...string) *slack.TranscriptPreview {
		c := &clipText{}
		for _, l := range lines {
			c.Lines = append(c.Lines, slack.TranscriptLine{Contents: l})
		}
		return c.shown().Preview
	}
	if p := show(); p != nil {
		t.Errorf("nothing said: %+v", p)
	}
	long := strings.TrimSpace(strings.Repeat("palavra ", 30))
	if p := show("Oi.", long); p == nil || !p.HasMore || len(p.Content) > previewMost || !strings.HasPrefix(p.Content, "Oi. palavra") || strings.HasSuffix(p.Content, " ") || !strings.HasSuffix(p.Content, "palavra") {
		t.Errorf("a long one: %+v", p)
	}
	if p := show(strings.Repeat("好", 300)); p == nil || !p.HasMore || len([]rune(p.Content)) != previewMost {
		t.Errorf("without spaces: %+v", p)
	}
}
