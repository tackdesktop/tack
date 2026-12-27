package teams

import (
	"strings"

	"github.com/some-du6e/clack/internal/i18n"
)

// language is the interface's.
var language = i18n.Wanted

func portuguese() bool { return strings.HasPrefix(language(), "pt") }

// say is a text of the bridge's in the interface's language: Portuguese, or
// English for any other.
func say(en, pt string) string {
	if portuguese() {
		return pt
	}
	return en
}

// tr is say for a text of english.go.
func tr(pt string) string {
	if en, ok := english[pt]; ok && !portuguese() {
		return en
	}
	return pt
}
