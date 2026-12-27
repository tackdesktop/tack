package openurl

import "testing"

func TestHelp(t *testing.T) {
	t.Cleanup(func() { ownHelp.Store(nil) })
	const article = "https://slack.com/help/articles/1"
	if u := Help(article); u != article {
		t.Error(u)
	}
	own := "https://help.example"
	SetHelp(func() string { return own })
	if u := Help(article); u != own {
		t.Error(u)
	}
	if own = ""; Help(article) != article { // a Slack workspace is open
		t.Error("Slack's own help is gone")
	}
}
