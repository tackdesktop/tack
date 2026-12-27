package teams

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// /giphy, as in Slack: a GIF only the viewer sees, to send, change for
// another or leave. The search is the one Teams' own picker uses, and an
// organization may have it turned off.

const (
	gifCommand = "/giphy"
	gifSend    = "tack_gif_send"
	gifNext    = "tack_gif_next"
	gifDrop    = "tack_gif_drop"
	gifType    = "http://schema.skype.com/Giphy"
	gifHeight  = 250 // as Teams shows them
	gifsKept   = 20
)

var gifPath = regexp.MustCompile(`^/api/mt/[a-z0-9/-]+/beta/commands/com\.microsoft\.teamspace\.inputextension\.giphy/execute$`)

type gif struct {
	url, small, title string
	w, h              int
}

// gifOffer is a search whose GIFs the viewer is looking at.
type gifOffer struct {
	id, ch, thread, words string
	list                  []gif
	at                    int
	ts                    string // the note that shows it
}

func (r *Remote) gifs(ctx context.Context, words string) ([]gif, error) {
	var res struct {
		Result []struct {
			Result []struct {
				Compose string `json:"composeValue"`
				Fields  []struct {
					Name  string `json:"fieldName"`
					Value any    `json:"fieldValue"`
				} `json:"fieldValues"`
			} `json:"result"`
		} `json:"result"`
	}
	arg := func(k, v string) obj { return obj{"name": k, "value": v} }
	err := r.do(ctx, "GIFs", http.MethodPost, audSpaces, r.mt+"/beta/commands/com.microsoft.teamspace.inputextension.giphy/execute?version=1.0",
		[]obj{arg("query", words), arg("rating", "g"), arg("limit", "27"), arg("lang", say("en-us", "pt-br"))}, &res)
	if err != nil || len(res.Result) == 0 {
		return nil, err
	}
	var out []gif
	for _, x := range res.Result[0].Result {
		f := map[string]string{}
		for _, v := range x.Fields {
			f[v.Name] = fmt.Sprint(v.Value)
		}
		g := gif{url: x.Compose, small: f["previewImageFW"], title: f["title"]}
		g.w, _ = strconv.Atoi(f["width"])
		g.h, _ = strconv.Atoi(f["height"])
		if !isGiphy(g.url) || g.w <= 0 || g.h <= 0 {
			continue
		}
		if !isGiphy(g.small) {
			g.small = g.url
		}
		if g.h > gifHeight {
			g.w, g.h = max(1, g.w*gifHeight/g.h), gifHeight
		}
		out = append(out, g)
	}
	return out, nil
}

func isGiphy(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && (u.Hostname() == "giphy.com" || strings.HasSuffix(u.Hostname(), ".giphy.com"))
}

func (g gif) html() string {
	return fmt.Sprintf(`<p><img src="%s" width="%d" height="%d" alt="%s" itemtype="%s"></p>`, html.EscapeString(g.url), g.w, g.h, html.EscapeString(g.title), gifType)
}

func (b *Bridge) giphy(ch string, m slack.Message) error {
	words := strings.Join(strings.Fields(m.Text), " ")
	ctx, cancel := b.writing()
	defer cancel()
	list, err := b.remote.gifs(ctx, words)
	switch {
	case isStatus(err, 403):
		b.sess.World.Whisper(ch, m.ThreadTS, appID, say("Your organization turned GIFs off in Teams.", "Sua organização desligou os GIFs no Teams."))
		return nil
	case err != nil:
		return logged(err)
	case len(list) == 0:
		b.sess.World.Whisper(ch, m.ThreadTS, appID, say("No GIF found for ", "Nenhum GIF para ")+"*"+slackText(words)+"*.")
		return nil
	}
	o := &gifOffer{id: uuid(), ch: ch, thread: m.ThreadTS, words: words, list: list}
	b.mu.Lock()
	b.offers = append(b.offers, o)
	b.offers = b.offers[max(0, len(b.offers)-gifsKept):]
	b.showGif(o)
	b.mu.Unlock()
	return nil
}

// showGif puts the offer's GIF of now in a note of its own. Callers hold mu.
func (b *Bridge) showGif(o *gifOffer) {
	g := o.list[o.at]
	src := pictureAt(g.small)
	key := slackID("", src)
	b.media1.Lock()
	b.pics[key] = src
	b.media1.Unlock()
	button := func(action, text, style string) obj {
		x := obj{"type": "button", "action_id": action, "value": o.id, "text": obj{"type": "plain_text", "text": text}}
		if style != "" {
			x["style"] = style
		}
		return x
	}
	buttons := []any{button(gifSend, say("Send", "Enviar"), "primary")}
	if len(o.list) > 1 {
		buttons = append(buttons, button(gifNext, say("Another", "Outro"), ""))
	}
	alt := orDefault(clip(g.title, 1900), "GIF")
	raw, _ := json.Marshal([]any{
		obj{"type": "image", "block_id": "g", "image_url": b.base + "img/teams/media/" + key, "alt_text": alt, "title": obj{"type": "plain_text", "text": clip(orDefault(o.words, "GIF"), 200)}},
		obj{"type": "actions", "block_id": "gb" + o.id, "elements": append(buttons, button(gifDrop, say("Cancel", "Cancelar"), ""))}})
	old := o.ts
	o.ts = b.sess.World.WhisperBlocks(o.ch, o.thread, appID, "GIF", raw)
	if old != "" {
		b.sess.World.Unwhisper(o.ch, old)
	}
}

// gifClicked is a button of one: a second click on Send finds it gone.
func (b *Bridge) gifClicked(action, id string) {
	b.mu.Lock()
	i := slices.IndexFunc(b.offers, func(o *gifOffer) bool { return o.id == id })
	if i < 0 {
		b.mu.Unlock()
		return
	}
	o := b.offers[i]
	if action == gifNext {
		o.at = (o.at + 1) % len(o.list)
		b.showGif(o)
		b.mu.Unlock()
		return
	}
	b.offers = slices.Delete(b.offers, i, i+1)
	b.mu.Unlock()
	b.sess.World.Unwhisper(o.ch, o.ts)
	if action != gifSend {
		return
	}
	g := o.list[o.at]
	if _, err := b.sendHTML(o.ch, slack.Message{ThreadTS: o.thread, ClientMsgID: fmt.Sprintf("gif-%d", time.Now().UnixNano())}, g.html(), nil, ""); err != nil {
		b.sess.World.Whisper(o.ch, o.thread, appID, say("The GIF wasn’t sent: Teams refused it.", "O GIF não foi enviado: o Teams recusou."))
		return
	}
	if conv, ok := b.convOf(o.ch); ok { // it shows as it arrived
		if err := b.refresh(b.ctx, conv); err != nil {
			log.Printf("teams: %v", err)
		}
	}
}
