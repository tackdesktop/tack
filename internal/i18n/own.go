package i18n

import "strings"

// Own is a text Slack doesn't have, so its translations don't either: in
// Portuguese for a Portuguese interface, in English for any other.
func Own(en, pt string) string {
	if strings.HasPrefix(Locale(), "pt") {
		return pt
	}
	return en
}
