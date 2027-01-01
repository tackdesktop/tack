package popups

import "github.com/some-du6e/clack/internal/i18n"

// AwaitLabel is the menu row that asks to be told once user is available, or not to be
// anymore: "" where nobody can be asked about, or they are available now. Slack has none:
// it is Teams' "Notify when available".
func AwaitLabel(h Host, user string) string {
	a := h.Core()
	if a == nil || a.Awaits.State == nil || user == "" {
		return ""
	}
	can, asked := a.Awaits.State(user)
	switch {
	case asked:
		return i18n.L("Don't notify me when available")
	case can:
		return i18n.L("Notify me when available")
	}
	return ""
}

// await is that row's click.
func await(h Host, user string) {
	a := h.Core()
	_, asked := a.Awaits.State(user)
	a.Awaits.Ask(user, !asked)
	name := ""
	if u, ok := a.User(user); ok {
		name = pfMentionName(u)
	}
	if asked {
		h.Toast(i18n.F("You won't be notified about {name}", "name", name))
		return
	}
	h.Toast(i18n.F("You'll be notified once {name} is available", "name", name))
}
