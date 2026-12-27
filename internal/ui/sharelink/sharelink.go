// Package sharelink translates links between the ones this client uses and
// the ones people elsewhere can open. In Tack a Teams message has a Slack
// link inside the client only: what is copied is Teams' own.
package sharelink

import (
	"strings"
	"sync/atomic"

	"github.com/some-du6e/clack/internal/ui/openurl"
)

// Translator is set by a mode whose links aren't Slack's.
type Translator struct {
	// Out is a link of the client's as others can open it; the text itself
	// when it isn't one.
	Out func(s string) string
	// App is a link of the client's that opens in this app wherever it is
	// clicked; "" when it has none.
	App func(s string) string
	// In is a link from elsewhere as the client's own, for the account
	// (team and user id) the window shows. handled says the link was opened
	// already, some other way.
	In func(team, user, u string) (own string, handled bool)
}

var current atomic.Pointer[Translator]

// Use sets the translator (nil: none).
func Use(t *Translator) { current.Store(t) }

// Out is s as it goes to the clipboard; "" when it must not leave the app.
func Out(s string) string {
	if openurl.Kept(s) {
		return ""
	}
	if t := current.Load(); t != nil && t.Out != nil {
		return t.Out(s)
	}
	return s
}

// App is the link that opens in this app, or "".
func App(s string) string {
	if t := current.Load(); t != nil && t.App != nil {
		return t.App(s)
	}
	return ""
}

// Scheme is the app's own links'.
const Scheme = "tack"

// Own reports whether u is one of them.
func Own(u string) bool {
	return len(u) > len(Scheme)+3 && strings.EqualFold(u[:len(Scheme)+3], Scheme+"://")
}

// In is u as the client follows it.
func In(team, user, u string) (own string, handled bool) {
	if t := current.Load(); t != nil && t.In != nil {
		return t.In(team, user, u)
	}
	return u, false
}
