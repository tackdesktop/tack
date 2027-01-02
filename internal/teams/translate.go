package teams

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// Translating a message is Teams' own service, asked for one message at a time and only when
// the viewer wants it.

// What Translate says of a message that has no translation.
var (
	ErrNothingToTranslate = errors.New("teams: nada a traduzir")
	ErrTranslationOff     = errors.New("teams: a organização desligou a tradução")
)

// translatePath only reads, though it is a POST: a chat's messages, or a
// channel post's, in another language.
var translatePath = regexp.MustCompile(`^/api/csa/[a-z0-9-]+/api/v1/(chats/[^/]+|teams/[^/]+/channels/[^/]+/[0-9]+)/messages/languages/[a-z-]+$`)

// languageCode is a language as the service names it: "pt-BR" is pt.
func languageCode(l string) string {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(l, "_", "-")), "-")
	switch {
	case parts[0] == "":
		return "en"
	case parts[0] == "zh":
		for _, p := range parts[1:] {
			if p == "hant" || p == "hk" || p == "tw" {
				return "zh-cht"
			}
		}
		return "zh-chs"
	case len(parts) > 1 && len(parts[1]) == 4:
		return parts[0] + "-" + parts[1]
	}
	return parts[0]
}

// Translate is ch's message ts in the language lang, and the language it was in, "" when
// Teams isn't sure.
func (b *Bridge) Translate(ctx context.Context, ch, ts, lang string) (text string, blocks json.RawMessage, from string, err error) {
	conv, ok := b.convOf(ch)
	m, here := b.sess.World.Message(ch, ts)
	if !ok || !here {
		return "", nil, "", logged(errNotHere)
	}
	if b.remote == nil {
		return madeUpTranslation(m, lang)
	}
	where := "chats/" + url.PathEscape(conv)
	if strings.HasPrefix(ch, "C") {
		_, team, ok := b.channel(ch)
		if !ok {
			return "", nil, "", logged(errNotHere)
		}
		root := ts
		if m.ThreadTS != "" {
			root = m.ThreadTS
		}
		where = "teams/" + url.PathEscape(team.ID) + "/channels/" + url.PathEscape(conv) + "/" + teamsID(root)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var res []struct {
		Code    string `json:"resultCode"`
		Content string `json:"translatedContent"`
		From    struct {
			ID string `json:"languageId"`
		} `json:"detectedLanguage"`
	}
	err = b.remote.ask(ctx, request{what: "traduzir", method: http.MethodPost, aud: audCSA,
		url:     b.remote.csa + "/api/v1/" + where + "/messages/languages/" + languageCode(lang),
		headers: obj{"x-ms-use-acs-translation": "true", "x-ms-on-demand-translation": "true", "x-ms-request-id": uuid()},
		body:    []obj{{"id": teamsID(ts)}}}, &res)
	switch {
	case isStatus(err, http.StatusForbidden):
		return "", nil, "", ErrTranslationOff
	case err != nil:
		return "", nil, "", logged(err)
	case len(res) == 0:
		return "", nil, "", logged(errors.New("teams: tradução sem resposta"))
	}
	from = res[0].From.ID
	switch res[0].Code {
	case "Success":
		text, blocks = toSlackWith(res[0].Content, b.calledIn(m), b.orgEmojiNamed)
		if strings.TrimSpace(text) != "" {
			return text, blocks, from, nil
		}
		return "", nil, from, ErrNothingToTranslate
	case "SkipTranslation", "ContentIsEmpty", "LanguageDetectionFailed": // no words in it that are of a language
		return "", nil, from, ErrNothingToTranslate
	}
	return "", nil, from, logged(errors.New("teams: tradução: " + res[0].Code))
}

// calledIn is who the mentions of m, as it is in another language, are: by what they are
// called, or else by their place.
func (b *Bridge) calledIn(m slack.Message) func(id int, name string) string {
	var all []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			for _, k := range []string{"user_id", "usergroup_id", "range"} {
				if id, ok := v[k].(string); ok && id != "" {
					all = append(all, id)
				}
			}
			walk(v["elements"])
			walk(v["rows"])
		}
	}
	var blocks any
	_ = json.Unmarshal(m.Blocks, &blocks)
	walk(blocks)
	return func(id int, name string) string {
		name = strings.TrimPrefix(strings.TrimSpace(name), "@")
		if i := slices.IndexFunc(all, func(u string) bool {
			p, known := b.person(u)
			return known && name != "" && strings.EqualFold(p.Name, name)
		}); i >= 0 {
			return all[i]
		}
		if id >= 0 && id < len(all) {
			return all[id]
		}
		return ""
	}
}

// madeUpTranslation is the service of the made-up company, which knows a few sentences.
func madeUpTranslation(m slack.Message, lang string) (string, json.RawMessage, string, error) {
	to, said := languageCode(lang), strings.TrimSpace(plainText(m.Text))
	for _, s := range []map[string]string{
		{"pt": "Oi! Você viu o protótipo novo?", "en": "Hi! Have you seen the new prototype?", "es": "¡Hola! ¿Viste el prototipo nuevo?"},
		{"pt": "Vi sim, ficou bem melhor", "en": "Yes, I have, it’s much better", "es": "Sí, lo vi, quedó mucho mejor"},
		{"pt": "Consegue falar 5 min hoje à tarde?", "en": "Can you talk for 5 minutes this afternoon?", "es": "¿Puedes hablar 5 min esta tarde?"},
	} {
		if s["pt"] == said && to != "pt" && s[to] != "" {
			text, blocks := toSlack("<p>"+s[to]+"</p>", nil)
			return text, blocks, "pt", nil
		}
	}
	return "", nil, "pt", ErrNothingToTranslate
}
