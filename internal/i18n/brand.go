package i18n

import (
	"regexp"
	"strings"
	"sync/atomic"
)

var (
	brand     atomic.Pointer[string]
	brandName = regexp.MustCompile(`\b[SC]lack\b`)
)

// SetBrand has the interface's texts say name where they say Slack: an app
// whose open workspace isn't Slack's isn't Slack. "" leaves them as they are.
func SetBrand(name string) {
	if Brand() == name {
		return
	}
	brand.Store(&name)
	s := cur.Load()
	install(s.locale, s.cat)
}

// Brand is SetBrand's name.
func Brand() string {
	if p := brand.Load(); p != nil {
		return *p
	}
	return ""
}

func (s *state) branded(text string) string {
	if s.brand == "" || !strings.Contains(text, "lack") {
		return text
	}
	return brandName.ReplaceAllLiteralString(text, s.brand)
}
