package teams

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Translating a message is Teams' own service, asked for one message at a
// time and only when the viewer wants it.

const actTranslate = "tack_translate"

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

func (b *Bridge) translated(ch, ts string) (string, error) {
	conv, ok := b.convOf(ch)
	m, here := b.sess.World.Message(ch, ts)
	if !ok || !here {
		return "", errNotHere
	}
	where := "chats/" + url.PathEscape(conv)
	if strings.HasPrefix(ch, "C") {
		_, team, ok := b.channel(ch)
		if !ok {
			return "", errNotHere
		}
		root := ts
		if m.ThreadTS != "" {
			root = m.ThreadTS
		}
		where = "teams/" + url.PathEscape(team.ID) + "/channels/" + url.PathEscape(conv) + "/" + teamsID(root)
	}
	ctx, cancel := b.writing()
	defer cancel()
	var res []struct {
		Code    string `json:"resultCode"`
		Content string `json:"translatedContent"`
	}
	err := b.remote.ask(ctx, request{what: "traduzir", method: http.MethodPost, aud: audCSA,
		url:     b.remote.csa + "/api/v1/" + where + "/messages/languages/" + languageCode(language()),
		headers: obj{"x-ms-use-acs-translation": "true", "x-ms-on-demand-translation": "true", "x-ms-request-id": uuid()},
		body:    []obj{{"id": teamsID(ts)}}}, &res)
	if isStatus(err, http.StatusForbidden) {
		return say("Your organization turned translation off.", "A sua organização desligou a tradução."), nil
	}
	if err != nil {
		return "", err
	}
	if len(res) == 0 {
		return "", errors.New("teams: tradução sem resposta")
	}
	switch res[0].Code {
	case "Success":
		text, _ := toSlack(res[0].Content, nil)
		if strings.TrimSpace(text) != "" {
			return ":globe_with_meridians: *" + say("Translation", "Tradução") + "*\n" + text, nil
		}
	case "SkipTranslation", "ContentIsEmpty":
		return say("There is nothing to translate: it is in your language already.", "Não há o que traduzir: já está no seu idioma."), nil
	case "LanguageDetectionFailed":
		return say("Teams didn’t recognize this message’s language.", "O Teams não reconheceu o idioma desta mensagem."), nil
	}
	return say("Teams couldn’t translate this message.", "O Teams não conseguiu traduzir esta mensagem."), nil
}
