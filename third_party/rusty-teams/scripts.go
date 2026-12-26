// Package rustyteams carries the page scripts of Rusty Teams
// (https://github.com/danieldaeschle/rusty-teams, MIT, see LICENSE),
// unmodified. They run inside a signed-in Teams web page and make requests
// with that page's own tokens.
package rustyteams

import (
	_ "embed"
	"strings"
)

var (
	//go:embed fetch.js
	fetch string
	//go:embed unseal.js
	Unseal string
	//go:embed asks_for_sign_in.js
	asksForSignIn string
	//go:embed trouter.js
	trouter string
	// Emotions is a table of emoji and Teams' reaction keys for each, the
	// one to send first.
	//go:embed emotions.tsv
	Emotions string
)

// Fetch is a JavaScript function expression: it takes the requests and the
// token they need, and resolves to their answers.
func Fetch() string {
	return strings.NewReplacer("__UNSEAL__", expr(Unseal), "__ASKS_FOR_SIGN_IN__", expr(asksForSignIn)).Replace(strings.TrimSpace(fetch))
}

// Trouter is a script (statements) that holds Teams' realtime socket and
// reports to window.__chatsvcRealtime. A registration gets either messages or
// calls: with calls it is a second script beside the first, under names of
// its own (window.__chatsvcCalls, window.__chatsvcTrouterCalls).
func Trouter(calls bool) string {
	s := strings.TrimSpace(trouter)
	if calls {
		s = strings.NewReplacer("const FORWARD_CALLBACKS = false;", "const FORWARD_CALLBACKS = true;", "const RINGABLE = false;", "const RINGABLE = true;",
			"'__chatsvcTrouter'", "'__chatsvcTrouterCalls'", "'__chatsvcRealtime'", "'__chatsvcCalls'", "'__chatsvcEpid'", "'__chatsvcEpidCalls'").Replace(s)
	}
	return s
}

// expr is a script as an expression: its leading comment lines end in
// newlines, so parentheses may follow them.
func expr(s string) string { return "(\n" + strings.TrimRight(strings.TrimSpace(s), ";") + "\n)" }
