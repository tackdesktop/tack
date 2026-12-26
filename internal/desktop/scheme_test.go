package desktop

import (
	"testing"
	"time"
)

func TestSchemeLoan(t *testing.T) {
	const slack, tack = "/Applications/Slack.app", "/Applications/Tack.app"
	at, sets := slack, 0
	loan := func(home, me string) *SchemeLoan {
		return &SchemeLoan{Scheme: "slack", Home: home, owner: func(string) string { return at }, own: func() string { return me },
			set: func(app, _ string) error { at = app; sets++; return nil }}
	}
	l := loan("", tack)
	l.Take(time.Hour)
	if at != tack {
		t.Fatal("not taken")
	}
	l.Take(time.Hour) // clicked twice
	l.Return()
	if at != slack {
		t.Errorf("given to %s", at)
	}
	l.Return()
	if sets != 2 {
		t.Errorf("%d changes", sets)
	}
	at = tack // a crash in the middle
	loan(slack, tack).Return()
	if at != slack {
		t.Error("a loan left open stays open")
	}
	at = tack
	loan("", tack).Return() // no Slack app here: Tack may keep it
	if at != tack {
		t.Error("given to nobody")
	}
	at, sets = slack, 0
	loan("", "/tmp/go-build/exe").Take(time.Hour) // not an app
	if sets != 0 {
		t.Error("a bare program took it")
	}
}
