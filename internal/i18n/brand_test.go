package i18n

import "testing"

func TestBrand(t *testing.T) {
	defer SetBrand("")
	ns := NS("prefs")
	before := ns.T("When Slack is in the background:")
	SetBrand("Tack")
	for in, want := range map[string]string{
		"When Slack is in the background:": "When Tack is in the background:",
		"Slackbot is {name}’s friend":      "Slackbot is Ana’s friend",
		"Restart Clack, {name}":            "Restart Tack, Ana",
	} {
		if got := ns.T(in, "name", "Ana"); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := Plain(ns.RT("<b>Slack</b> uses it")); got != "Tack uses it" {
		t.Errorf("rich text: %q", got)
	}
	SetBrand("")
	if got := ns.T("When Slack is in the background:"); got != before {
		t.Errorf("back to %q, want %q", got, before)
	}
}
