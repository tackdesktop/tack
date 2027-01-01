package teams

import (
	"context"
	"html"
	"log"
	"regexp"
	"strings"
)

// The organisation's own emoji. Teams names one "name;object": the object is
// its picture.

const orgEmojiType = "http://schema.skype.com/CustomEmoji"

var orgEmojiRe = regexp.MustCompile(`^([^;"<>]+);([A-Za-z0-9-]+)$`)

var orgEmojiHeaders = obj{"x-ms-client-type": "web", "x-ms-client-version": "1415/1.0.0.2018090100"}

func (r *Remote) orgEmoji(ctx context.Context) ([]string, error) {
	var res struct {
		Categories []struct {
			Emoticons []struct {
				ID      string `json:"id"`
				Deleted bool   `json:"isDeleted"`
			} `json:"emoticons"`
		} `json:"categories"`
	}
	err := r.ask(ctx, request{what: "emojis da empresa", method: "GET", aud: audCSA, url: r.csa + "/api/v1/customemoji/metadata", headers: orgEmojiHeaders}, &res)
	if isStatus(err, 403) || isStatus(err, 404) { // the organisation has none
		return nil, nil
	}
	var out []string
	for _, c := range res.Categories {
		for _, e := range c.Emoticons {
			if !e.Deleted && orgEmojiRe.MatchString(e.ID) {
				out = append(out, e.ID)
			}
		}
	}
	return out, err
}

func (b *Bridge) loadEmoji(ctx context.Context) {
	keys, err := b.remote.orgEmoji(ctx)
	if err != nil {
		log.Printf("teams: %v", err)
		return
	}
	all := map[string]string{}
	for _, k := range keys {
		if name, at, ok := b.orgEmojiNamed(k); ok {
			all[name] = at
		}
	}
	if len(all) > 0 {
		log.Printf("teams: %d emojis da empresa", len(all))
		b.sess.World.SetEmoji(all)
	}
}

// orgEmojiNamed is the Slack name of an organisation's emoji and where this
// app serves its picture.
func (b *Bridge) orgEmojiNamed(key string) (name, at string, ok bool) {
	m := orgEmojiRe.FindStringSubmatch(key)
	if m == nil || b.remote == nil || b.remote.media == "" {
		return "", "", false
	}
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 32
		}
		return '_'
	}, m[1])
	if _, std := b.hexByEmoji[name]; std { // the standard one keeps the name
		name = "org_" + name
	}
	src := strings.TrimSuffix(b.remote.media, "/") + "/v1/objects/" + m[2] + "/views/imgt2_anim"
	pic := slackID("", src)
	b.media1.Lock()
	b.pics[pic] = src
	b.org[name] = key
	b.media1.Unlock()
	return name, b.base + "img/teams/media/" + pic, true
}

func (b *Bridge) orgEmojiKey(name string) (string, bool) {
	b.media1.Lock()
	defer b.media1.Unlock()
	k, ok := b.org[name]
	return k, ok
}

// emojiHTML is an emoji in a message to Teams: the character, or the
// organisation's picture.
func (b *Bridge) emojiHTML(name string) string {
	key, ok := b.orgEmojiKey(name)
	if !ok {
		return html.EscapeString(emojiText(name))
	}
	label, id, _ := strings.Cut(key, ";")
	src := strings.TrimSuffix(b.remote.media, "/") + "/v1/objects/" + id + "/views/imgt2_anim"
	return `<span contenteditable="false"><img alt="` + html.EscapeString(label) + `" itemid="` + html.EscapeString(key) + `" itemtype="` + orgEmojiType + `" src="` + html.EscapeString(src) + `" style="width:20px;height:20px;"></span>`
}
