package teams

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/slack"
)

const aGif = `[{"blocks":[{"type":"image","block_id":"g1","image_url":"https://media0.giphy.com/media/a/giphy.gif","alt_text":"Festa","image_width":500,"image_height":500,"is_animated":true}]}]`

// contents are what was sent to Teams as messages of the chat.
func contents(p *fakePage) (out []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, a := range p.asked {
		if strings.HasPrefix(a, "POST ") && strings.HasSuffix(a, chatID+"/messages") {
			var o struct{ Content string }
			_ = json.Unmarshal([]byte(p.sent[i]), &o)
			out = append(out, o.Content)
		}
	}
	return out
}

// An answer that failed is in the field, where a name may be as it was typed, and arrives after
// all: it isn't a draft in the next run.
func TestAnswerThatFailedArrives(t *testing.T) {
	for _, sentAgain := range []bool{true, false} {
		for _, quoted := range []bool{false, true} {
			t.Run(map[bool]string{true: "sent again", false: "Teams had it"}[sentAgain]+map[bool]string{true: ", an answer"}[quoted], func(t *testing.T) {
				c := closes(t, 3*time.Second)
				svc := c.client()
				with := func(b string) json.RawMessage {
					if quoted {
						return slack.WithQuote(slack.QuoteBlock("1700000002.000000", "Ana", "quando sobe?"), json.RawMessage(b))
					}
					return json.RawMessage(b)
				}
				c.answers(func() (int, string) { return 503, "null" })
				go func() {
					_, _ = svc.Send(context.Background(), core.SendOpts{Channel: c.dm, Text: "one", Blocks: with(asField("one", "sent")), ClientMsgID: "id-one"})
				}()
				eventually(t, "refused", func() bool { return failed(svc) == 1 })
				told := make(chan bool, 1)
				svc.PutBack("id-one", with(asField("@one", "x")), func() { told <- true })
				if r := c.call("drafts.create", "client_msg_id", "m-1", "blocks", string(with(asField("@one", "field"))), "file_ids", "[]", "destinations", `[{"channel_id":"`+c.dm+`"}]`); r["ok"] != true {
					t.Fatal(r)
				}
				n := <-c.names
				if sentAgain {
					c.answers(func() (int, string) {
						time.Sleep(300 * time.Millisecond)
						return 201, `{"OriginalArrivalTime":1700000009000}`
					})
					go func() { _, _ = svc.Resend(context.Background(), c.dm, "id-one") }()
					n = <-c.names
				}
				c.again()
				if sentAgain {
					<-told
				}
				c.has(n)
				c.b.unsent(context.Background())
				if ds := c.drafts(); len(ds) != 0 {
					t.Errorf("it arrived, and the next run has drafts %v", ds)
				}
			})
		}
	}
}

// What answers another message, or has another GIF, is another draft.
func TestDraftsOfTheSameWords(t *testing.T) {
	c := closes(t, 50*time.Millisecond)
	c.stuck()
	words := json.RawMessage(asBlocks("viva"))
	c.send("chat.postMessage", "channel", c.dm, "text", "viva", "blocks", string(slack.WithQuote(slack.QuoteBlock("1700000002.000000", "Ana", "oi"), words)), "client_msg_id", "one")
	c.call("drafts.create", "client_msg_id", "m-1", "blocks", string(words), "file_ids", "[]", "destinations", `[{"channel_id":"`+c.dm+`"}]`)
	c.again()
	c.has()
	c.b.unsent(context.Background())
	if ds := c.drafts(); len(ds) != 2 {
		t.Errorf("there are %d drafts: %v", len(ds), ds)
	}
}

// A GIF on its way as the app closes is a draft again when it didn't arrive, with words or not.
func TestGifOnItsWay(t *testing.T) {
	for name, words := range map[string]string{"alone": "", "with words": asBlocks("viva")} {
		t.Run(name, func(t *testing.T) {
			c := closes(t, 50*time.Millisecond)
			c.stuck()
			c.send("chat.postMessage", "channel", c.dm, "text", "", "blocks", words, "attachments", aGif, "client_msg_id", "gif-1")
			c.again()
			c.has()
			c.b.unsent(context.Background())
			ds := c.b.Session().FS.KeptDrafts()
			if len(ds) != 1 || !strings.Contains(string(ds[0].Attachments), "giphy.gif") {
				t.Errorf("the next run has %d drafts: %+v", len(ds), ds)
			}
		})
	}
}

// A draft may answer a message that this run didn't read: Teams is asked for it, once.
func TestAnswerToOneNotRead(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch, _ := b.idOf(chatID)
	p.set("POST conversations/"+chatID+"/messages", `{"OriginalArrivalTime":1700000020000}`)
	send := func(id, text string) string {
		t.Helper()
		ts, _ := slackTS(id)
		said := slack.WithQuote(slack.QuoteBlock(ts, "Ana", "de antes"), json.RawMessage(asBlocks(text)))
		if r := call("chat.postMessage", "channel", ch, "blocks", string(said), "text", text); r["ok"] != true {
			t.Fatal(r)
		}
		all := contents(p)
		return all[len(all)-1]
	}
	old := "conversations/" + chatID + "/messages/1600000000000"
	p.set(old, `{"id":"1600000000000","messagetype":"RichText/Html","from":"8:orgid:ana","imdisplayname":"Ana Modelo","content":"<p>quando sobe?</p>"}`)
	for _, text := range []string{"amanhã", "cedo"} {
		got := send("1600000000000", text)
		if !strings.Contains(got, `itemtype="`+replyType+`" itemid="1600000000000"`) || !strings.Contains(got, `itemid="8:orgid:ana"`) || !strings.Contains(got, "quando sobe?") || strings.Contains(got, "de antes") || !strings.Contains(got, text) {
			t.Errorf("Teams got %s", got)
		}
	}
	if n := p.count("messages/1600000000000"); n != 1 {
		t.Errorf("it was asked for %d times", n)
	}
	// one that is gone is words, of whoever wrote them
	p.set("conversations/"+chatID+"/messages/1600000001000", `{"id":"1600000001000","messagetype":"RichText/Html","from":"8:orgid:ana","content":"","properties":{"deletetime":1600000005000}}`)
	if got := send("1600000001000", "sim"); strings.Contains(got, replyType) || !strings.Contains(got, "de antes") || !strings.Contains(got, "sim") {
		t.Errorf("for one that is gone, Teams got %s", got)
	}
}

// An answer that was scheduled in Teams answers still as a draft, and sent from here.
func TestScheduledAnswerAsADraft(t *testing.T) {
	b, _, call, told := plannedThere(t, `<blockquote itemscope="" itemtype="`+replyType+`" itemid="1700000002000"><strong itemprop="mri" itemid="8:orgid:ana">Ana Modelo</strong><span itemprop="time" itemid="1700000002000"></span><p itemprop="preview">oi</p></blockquote><p>respondo</p>`)
	d := b.sess.FS.KeptDrafts()[0]
	if ts, who, text := slack.Quoted(d.Blocks); ts != "1700000002.000000" || who != "Ana Modelo" || text != "oi" || slack.Said("", d.Blocks) != "respondo" {
		t.Errorf("it is %s", d.Blocks)
	}
	if r := call("drafts.update", "draft_id", d.ID, "blocks", string(d.Blocks), "destinations", string(d.Destinations), "file_ids", "[]", "date_scheduled", "0"); r["ok"] != true {
		t.Fatal(r)
	}
	ch, _ := b.idOf(chatID)
	if r := call("chat.postMessage", "channel", ch, "blocks", string(d.Blocks), "client_msg_id", "x-1"); r["ok"] != true {
		t.Fatal(r)
	}
	var o struct{ Content string }
	_ = json.Unmarshal([]byte(told()), &o)
	if strings.Count(o.Content, "<blockquote") != 1 || !strings.Contains(o.Content, `itemtype="`+replyType+`" itemid="1700000002000"`) || !strings.Contains(o.Content, "respondo") {
		t.Errorf("Teams got %s", o.Content)
	}
}
