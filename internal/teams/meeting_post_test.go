package teams

import (
	"encoding/json"
	"strings"
	"testing"
)

func postedMeeting(kind, title, more string) map[string]any {
	return map[string]any{"meeting": `{"@type":"http://schema.skype.com/` + kind + `","meetingtitle":"` + title + `","organizerId":"ana","meetingJoinUrl":"https://teams.microsoft.com/l/meetup-join/19%3ax/1?context=1","scheduledmeetinginfo":{"startTime":"2027-01-04T17:00:00Z","endTime":"2027-01-04T17:30:00Z","eventType":"Single"` + more + `}}`}
}

// A channel's meeting is a card that says when it is and lets one join.
func TestChannelMeeting(t *testing.T) {
	for _, c := range []struct {
		name, content string
		props         map[string]any
		want, not     []string
		text          string
	}{
		{"scheduled", "<div>Revisão &amp; plano</div>", postedMeeting("ScheduledMeetingCreated", "Revisão & plano", ""),
			[]string{"Reunião marcada", "*Revisão &amp; plano*", "<!date^1799082000^{date_long_pretty}|", "<!date^1799082000^{time}|", "<!date^1799083800^{time}|", "meetup-join", "Entrar"}, []string{"📍", "Toda"}, ""},
		{"with a text of its own", "<div>Tragam os números</div>", postedMeeting("ScheduledMeetingCreated", "Revisão", ""), []string{"*Revisão*"}, nil, "Tragam os números"},
		{"weekly, somewhere", "", postedMeeting("ScheduledMeetingUpdated", "Revisão", `,"location":"Sala <2>","eventRecurrencePattern":{"patternType":"Weekly"}`),
			[]string{"Reunião alterada", "Toda semana", "📍 Sala &lt;2&gt;"}, nil, ""},
		{"cancelled", "", postedMeeting("ScheduledMeetingCancelled", "Revisão", `,"isCancelled":true`), []string{"Reunião cancelada", "~*Revisão*~"}, []string{"Entrar", "meetup-join"}, ""},
		{"without a name", "", postedMeeting("ScheduledMeetingCreated", "", ""), []string{"(Sem título)"}, nil, ""},
	} {
		raw := rawOf(c.content, c.props)
		msg, _, ok := raw.message()
		if !ok || len(msg.Attachments) != 1 {
			t.Fatalf("%s: %v %+v", c.name, ok, msg.Attachments)
		}
		var blocks []any
		if err := json.Unmarshal(msg.Attachments[0].Blocks, &blocks); err != nil {
			t.Fatal(err)
		}
		var all strings.Builder
		enc := json.NewEncoder(&all)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(blocks)
		for _, w := range c.want {
			if !strings.Contains(all.String(), w) {
				t.Errorf("%s: no %q in %s", c.name, w, all.String())
			}
		}
		for _, w := range c.not {
			if strings.Contains(all.String(), w) {
				t.Errorf("%s: %q in %s", c.name, w, all.String())
			}
		}
		if got := strings.TrimSpace(tag.ReplaceAllString(msg.Content, "")); got != c.text {
			t.Errorf("%s: text %q", c.name, got)
		}
	}
	if _, _, err := edited(rawOf("<p>oi</p>", postedMeeting("ScheduledMeetingCreated", "Revisão", "")), "oi", "<p>olá</p>"); err == nil {
		t.Error("the meeting's post was edited as a message")
	}
	// One that doesn't say when is the message that it was.
	raw := rawOf("<p>oi</p>", map[string]any{"meeting": `{"meetingtitle":"Revisão"}`})
	if msg, _, ok := raw.message(); !ok || len(msg.Attachments) != 0 || !strings.Contains(msg.Content, "oi") {
		t.Errorf("without a time: %v %+v", ok, msg)
	}
}
