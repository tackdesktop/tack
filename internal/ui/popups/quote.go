package popups

import "github.com/some-du6e/clack/internal/core"

// QuoteMessage has the open conversation's box answer m with a quote of it.
// Nil: there is no such thing here.
var QuoteMessage func(m core.Message)

// QuoteLabel names the action.
const QuoteLabel = "Reply with quote"

// QuoteShown is whether m can be answered with a quote: in a service without
// threads in its chats, on somebody's message in the conversation's own list.
func QuoteShown(app *core.App, m *core.Message, inThread bool) bool {
	if app == nil || !app.NotSlack || QuoteMessage == nil || inThread || m.TS == "" || m.Ephemeral || m.Pending || m.Failed || !actionable(app, m) {
		return false
	}
	c, ok := app.Conv(m.Channel)
	if !ok || c.Kind != "im" && c.Kind != "mpim" {
		return false
	}
	u, _ := app.User(c.User)
	return !u.IsBot
}

// MessageText is what m says, as text.
func MessageText(m core.Message) string { return actMsgText(m) }
