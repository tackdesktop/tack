package teams

import (
	"strings"
	"testing"
)

// A kind of media Tack doesn't show says what it is and opens in Teams.
func TestOtherMedia(t *testing.T) {
	for kind, want := range map[string]string{"RichText/Media_AudioMsg": "Mensagem de voz", "RichText/Media_VideoMsg": "Vídeo", "RichText/Media_Whatever": "Mídia"} {
		m, _, ok := rawMessage{ID: "1700000005000", From: "8:orgid:ana", MessageType: kind,
			Content: `<URIObject type="Audio.1/Message.1" uri="https://media.example/1"><OriginalName v="segredo.m4a"/>texto</URIObject>`}.message()
		if !ok || !strings.Contains(m.Content, want) || len(m.Attachments) != 1 || !strings.Contains(string(m.Attachments[0].Blocks), openCard) {
			t.Errorf("%s: %v %q %+v", kind, ok, m.Content, m.Attachments)
		}
	}
	got := skeleton(`<URIObject type="Audio.1" uri="https://media.example/1"><OriginalName v="segredo.m4a"/>texto</URIObject>`)
	if got != "<uriobject type uri><originalname v>" {
		t.Errorf("its shape: %s", got)
	}
}
