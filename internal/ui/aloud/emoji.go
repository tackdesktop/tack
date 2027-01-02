package aloud

import (
	"strings"

	"github.com/some-du6e/clack/internal/emoji"
	"github.com/some-du6e/clack/internal/i18n"
)

// Emoji is what an emoji is called in the interface's language, by its name in
// Slack: a picture has no words of its own.
func Emoji(name string) string {
	name = strings.Trim(name, ":")
	name, _, _ = strings.Cut(name, "::") // a skin tone
	if w := emoji.Words(i18n.Locale())[name]; len(w) > 0 {
		return w[0]
	}
	return strings.NewReplacer("_", " ", "-", " ").Replace(name)
}
