package teams

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

// What a message says is on screen, and is still there after an edit that
// didn't touch it.
func TestNothingIsLostInListsAndQuotes(t *testing.T) {
	for name, c := range map[string]struct {
		html  string
		words string
	}{
		"code in an item":     {`<ol><li>um<pre><code>dois tres</code></pre>quatro</li><li>cinco</li></ol>`, "um dois tres quatro cinco"},
		"quote in an item":    {`<ul><li>um<blockquote>dois</blockquote></li><li>tres</li></ul>`, "um dois tres"},
		"wrapped sub-list":    {`<ul><li>um<div><ul><li>dois</li></ul></div></li><li>tres</li></ul>`, "um dois tres"},
		"list in a quote":     {`<blockquote><p>um</p><ul><li>dois</li><li>tres</li></ul></blockquote>`, "um dois tres"},
		"code in a quote":     {`<blockquote><pre><code>um</code></pre></blockquote><p>dois</p>`, "um dois"},
		"paragraphs and item": {`<ul><li><p>um</p><p>dois</p></li></ul>`, "um dois"},
	} {
		_, blocks := toSlack(c.html, nil)
		back, _ := toTeams(blocks, "", func(string) (person, bool) { return person{}, false }, func(string) string { return "" })
		for step, s := range map[string]string{"shown": string(blocks), "saved": back} {
			at := 0
			for _, w := range strings.Fields(c.words) {
				i := strings.Index(s[at:], w)
				if i < 0 {
					t.Errorf("%s, %s: %q is missing or out of place in %s", name, step, w, s)
					break
				}
				at += i + len(w)
			}
		}
	}
}

func TestNumbersGoOn(t *testing.T) {
	_, blocks := toSlack(`<ol start="3"><li>c<ul><li>x</li></ul></li><li>d</li></ol>`, nil)
	back, _ := toTeams(blocks, "", nil, nil)
	if !strings.Contains(back, `<ol start="3"><li>c</li></ol>`) || !strings.Contains(back, `<ol start="4"><li>d</li></ol>`) {
		t.Error(back)
	}
}

func TestEmptyLineStays(t *testing.T) {
	text, _ := toSlack(`<p>um</p><p>&nbsp;</p><p>dois</p><p>tres</p><p>&nbsp;</p>`, nil)
	if text != "um\n\ndois\ntres" {
		t.Errorf("%q", text)
	}
}

func TestTableIsNotFlattened(t *testing.T) {
	old := rawMessage{ID: "1", MessageType: "RichText/Html", Content: `<table><tr><td>a</td></tr></table>`}
	if _, _, err := edited(old, "", "<p>b</p>"); err == nil {
		t.Error("a table would be saved as lines")
	}
}

// losesAnswers is a page whose sends arrive and whose answers don't.
type losesAnswers struct {
	*fakePage
}

func (p *losesAnswers) sentID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var m struct{ ClientMessageID string }
	for i := len(p.sent) - 1; i >= 0; i-- {
		if json.Unmarshal([]byte(p.sent[i]), &m) == nil && m.ClientMessageID != "" {
			return m.ClientMessageID
		}
	}
	return ""
}

// "Resend" after a lost answer finds the message instead of sending another.
func TestResendDoesNotDuplicate(t *testing.T) {
	b, p, _ := serveRemoteAs(t, true)
	pg := &losesAnswers{fakePage: p}
	ch, _ := b.idOf(chatID)
	msgs := "conversations/" + chatID + "/messages"
	m := slack.Message{Text: "uma vez", ClientMsgID: "tentativa-1"}
	p.set("POST "+msgs, `"answer lost"`)
	if _, err := b.Send(ch, m); err == nil {
		t.Fatal("the lost answer went unseen")
	}
	id := pg.sentID()
	posts := func() (n int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, a := range p.asked {
			if strings.HasPrefix(a, "POST ") && strings.HasSuffix(a, "/messages") {
				n++
			}
		}
		return n
	}
	p.set(msgs, `{"messages":[{"id":"1700000700000","clientmessageid":"`+id+`","messagetype":"RichText/Html","content":"<p>uma vez</p>","from":"8:orgid:me"}]}`)
	ts, err := b.Send(ch, m)
	if want, _ := slackTS("1700000700000"); err != nil || ts != want || posts() != 1 {
		t.Errorf("ts %q, err %v, sent %d times", ts, err, posts())
	}
	// one that didn't arrive goes out, under the same number
	m.ClientMsgID = "tentativa-2"
	if _, err := b.Send(ch, m); err == nil {
		t.Fatal("the lost answer went unseen")
	}
	first := pg.sentID()
	p.set("POST "+msgs, `{"OriginalArrivalTime":1700000800000}`)
	if _, err := b.Send(ch, m); err != nil || posts() != 3 || pg.sentID() != first {
		t.Errorf("err %v, sent %d times, as %s and %s", err, posts(), first, pg.sentID())
	}
	if errors.Is(err, errSignIn) || first == id {
		t.Error("two messages have the same number")
	}
}
