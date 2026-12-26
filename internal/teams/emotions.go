package teams

import (
	"fmt"
	"strings"
	"sync"

	rustyteams "github.com/some-du6e/clack/third_party/rusty-teams"

	"github.com/some-du6e/clack/internal/emoji"
)

// emotionTable maps Teams' reaction keys to Slack's emoji names and back.
type emotionTable struct{ name, key map[string]string }

var loadEmotions = sync.OnceValue(func() *emotionTable {
	t := &emotionTable{name: map[string]string{}, key: map[string]string{}}
	std := map[string][]string{} // code points -> Slack names
	for _, e := range emoji.StandardList() {
		std[bare(strings.ToLower(e.Unicode))] = e.Names
	}
	for _, line := range strings.Split(rustyteams.Emotions, "\n") {
		glyph, keys, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		var hex []string
		for _, r := range glyph {
			hex = append(hex, fmt.Sprintf("%04x", r))
		}
		names := std[bare(strings.Join(hex, "-"))]
		if len(names) == 0 {
			continue
		}
		for i, k := range strings.Fields(keys) {
			t.name[k] = names[0]
			if i == 0 {
				for _, n := range names {
					t.key[n] = k
				}
			}
		}
	}
	return t
})

// bare drops the variation selectors, which the two sides use differently.
func bare(stem string) string { return strings.ReplaceAll(stem, "-fe0f", "") }

// reactions maps the keys Teams' first six reactions have always had.
var reactions = map[string]string{
	"like": "+1", "heart": "heart", "laugh": "laughing", "surprised": "open_mouth", "sad": "cry", "angry": "rage",
	"yes": "+1", "no": "-1",
}

func (b *Bridge) reactionName(key string) (string, bool) {
	if strings.Contains(key, ";") {
		name, _, ok := b.orgEmojiNamed(key)
		return name, ok
	}
	key, tone, toned := strings.Cut(key, "-tone")
	n, ok := reactions[key]
	if !ok {
		n, ok = b.emotions.name[key]
	}
	if !ok {
		hex, _, _ := strings.Cut(key, "_")
		n, ok = b.emojiByHex[strings.ToLower(hex)]
	}
	if ok && toned && len(tone) == 1 && tone >= "1" && tone <= "5" {
		n += "::skin-tone-" + string(tone[0]+1)
	}
	return n, ok
}

// reactionKey is the Teams key for a Slack reaction name.
func (b *Bridge) reactionKey(name string) (string, bool) {
	if k, ok := b.orgEmojiKey(name); ok {
		return k, true
	}
	name, _, _ = strings.Cut(name, "::") // Teams refuses tones on most keys
	for _, k := range []string{"like", "heart", "laugh", "surprised", "sad", "angry"} {
		if reactions[k] == name {
			return k, true
		}
	}
	if k, ok := b.emotions.key[name]; ok {
		return k, true
	}
	hex, ok := b.hexByEmoji[name]
	if !ok {
		return "", false
	}
	return hex + "_" + strings.ReplaceAll(name, "_", ""), true
}
