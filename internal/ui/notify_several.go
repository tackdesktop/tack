package ui

import "runtime"

// With more than one workspace signed in, a notification says which one it is of, as
// Slack's do (getNotificationTitle, getNotificationSubtitle): on a Mac its name is the
// title and the conversation is under it, elsewhere they are in one line.

var noteUnderTitle = runtime.GOOS == "darwin" // the system shows a subtitle

func (a *App) severalWorkspaces() bool { return a.ws.list != nil && len(a.ws.list()) > 1 }

// notePlace is a message's title and subtitle among several workspaces; title is what it has
// with one, from who wrote it.
func (b *backend) notePlace(title, from string, c *convInfo) (string, string) {
	s := b.core.S
	s.RLock()
	team, domain := s.TeamName, s.TeamDomain
	s.RUnlock()
	if team == "" {
		return title, ""
	}
	if b.core.NotSlack || domain == "" {
		domain = team
	}
	where, person := from, c == nil || c.Kind == "im" || c.Kind == "app"
	switch {
	case !person:
		where = notifyChannelName(c)
	case c != nil && noteNamed(c):
		where = c.Name
	}
	switch {
	case noteUnderTitle:
		return team, where
	case person:
		return nsGrowl.T("[{team_domain}] from {name}", "team_domain", domain, "name", where), ""
	}
	return nsGrowl.T("[{team_domain}] in {channel}", "team_domain", domain, "channel", where), ""
}
