package teams

import (
	"strings"

	"github.com/some-du6e/clack/internal/i18n"
)

// say is a text of the bridge's in the interface's language: Portuguese, or
// English for any other.
func say(en, pt string) string {
	if strings.HasPrefix(i18n.Wanted(), "pt") {
		return pt
	}
	return en
}
