package teams

import (
	"strings"
	"testing"
)

func TestRecordingTranscript(t *testing.T) {
	b, p, call := serveRemote(t)
	dm, _ := b.idOf(chatID)
	const id = "1700000900000"
	raw := `{"id":"` + id + `","from":"8:orgid:ana","messagetype":"RichText/Media_CallRecording","content":"<URIObject><RecordingStatus status=\"Success\"></RecordingStatus><a href=\"https://contoso-my.sharepoint.com/personal/ana/r.mp4?a=1&amp;b=2\">Play</a></URIObject>"}`
	p.set("conversations/"+chatID+"/messages/"+id, raw)
	p.set("conversations/"+chatID+"/messages", `{"messages":[`+raw+`]}`)
	if _, err := b.load(dm, false); err != nil {
		t.Fatal(err)
	}
	ts, _ := slackTS(id)
	m, ok := b.sess.World.Message(dm, ts)
	if !ok || len(m.Attachments) != 1 || !strings.Contains(string(m.Attachments[0].Blocks), recordingRead) {
		t.Fatalf("no button: %+v", m)
	}
	site := "https://contoso-my.sharepoint.com/_api/v2.1/"
	p.set(site+"shares/u!", `{"id":"01IT","parentReference":{"driveId":"b!dr"}}`)
	p.set(site+"drives/b!dr/items/01IT/media/transcripts", `{"value":[]}`)
	if s, err := b.recording(dm, ts); err != errNoTranscript {
		t.Errorf("%q %v", s, err)
	}
	p.set(site+"drives/b!dr/items/01IT/media/transcripts", `{"value":[{"id":"old","createdDateTime":"2026-01-01"},{"id":"t2","createdDateTime":"2026-02-01"},{"id":"no","createdDateTime":"2026-03-01","isVisible":false}]}`)
	p.set(site+"drives/b!dr/items/01IT/media/transcripts/t2/streamContent", `{"entries":[{"text":"Vamos começar.","speakerDisplayName":"Ana Modelo","startOffset":"00:00:01","endOffset":"00:00:03"},
		{"text":"O prazo é sexta.","speakerDisplayName":"Ana Modelo","startOffset":"00:00:04","endOffset":"00:00:06"},{"text":" ","startOffset":"0"},{"text":"Certo.","startOffset":"00:10:00.5","endOffset":"00:10:02"}]}`)
	for range 2 { // the second click finds it
		if r := call("blocks.actions", "actions", `[{"action_id":"`+recordingRead+`","value":"x"}]`, "container", `{"channel_id":"`+dm+`","message_ts":"`+ts+`"}`); r["ok"] != true {
			t.Fatal(r)
		}
		eventually(t, "no transcript", func() bool { c, x := cardsOf(b); return len(c) == 1 && len(x) == 1 })
	}
	_, texts := cardsOf(b)
	if s := texts[0].Text; !strings.Contains(s, "*Ana Modelo* (") || !strings.Contains(s, "Vamos começar. O prazo é sexta.") || !strings.Contains(s, "*?* (") {
		t.Errorf("%q", s)
	}
	if s, err := b.readCall(id); err != nil || !strings.Contains(s, "O prazo é sexta") {
		t.Error(s, err)
	}
}
