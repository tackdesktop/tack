package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/workspaces"
)

func testTack(t *testing.T) (*tackRun, *accountHub, func(slack.Creds) session) {
	t.Helper()
	dir := t.TempDir()
	r := &tackRun{name: "Contoso", creds: slack.Creds{Token: "xoxc-local", Team: "T0TEAMS", UserID: "U0ME", TeamURL: "http://127.0.0.1:1/segredo/"}}
	tack = r
	t.Cleanup(func() { tack = nil })
	ws, err := workspaces.Open(filepath.Join(dir, "workspaces.json"))
	if err != nil {
		t.Fatal(err)
	}
	hub := newAccountHub(filepath.Join(dir, "creds.json"), &tackStore{inner: ws, t: r})
	return r, hub, func(c slack.Creds) session { return session{c: slack.New(c), creds: c} }
}

func TestTeamsNextToSlack(t *testing.T) {
	r, hub, build := testTack(t)
	hub.adoptStartup(build(r.creds).c, r.creds)
	if got := hub.accounts(); len(got) != 1 || got[0].Name != "Contoso" {
		t.Fatalf("at first: %+v", got)
	}
	acme := slack.Creds{Token: "xoxc-1", Cookie: "xoxd-1", Team: "T0ACME", UserID: "U0ACME", TeamURL: "https://acme.slack.com/"}
	if _, _, err := hub.signIn(build, acme, true); err != nil {
		t.Fatal(err)
	}
	if got := hub.accounts(); len(got) != 2 || hub.liveKey() != workspaces.Key(acme) {
		t.Fatalf("with Slack: %+v, live %s", got, hub.liveKey())
	}
	if _, _, err := hub.switchTo(build, slack.Creds{Team: "T0TEAMS", UserID: "U0ME"}); err != nil {
		t.Fatal(err)
	}
	if hub.liveKey() != r.key() {
		t.Errorf("live: %s", hub.liveKey())
	}
	// neither file has the way in to the bridge
	for _, f := range []string{"creds.json", "workspaces.json"} {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(hub.credsPath), f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "segredo") || strings.Contains(string(b), "xoxc-local") {
			t.Errorf("%s holds Teams' address", f)
		}
	}
	if c, err := slack.ReadCreds(hub.credsPath); err != nil || !r.is(c) {
		t.Errorf("the last workspace isn't remembered: %v", err)
	}
	// a workspace elsewhere is still refused
	bad := acme
	bad.TeamURL = "http://127.0.0.1:2/"
	if _, _, err := hub.signIn(build, bad, true); err == nil {
		t.Error("signed in to a workspace that isn't Slack's")
	}
}

func TestOnlyTeams(t *testing.T) {
	r, _, _ := testTack(t)
	r.start.readOnly = true
	if r.allowSlack() == nil {
		t.Error("Slack opens in read-only mode")
	}
	var none *tackRun
	if none.allowSlack() != nil || none.is(slack.Creds{}) || none.onDisk(slack.Creds{Token: "x"}).Token != "x" {
		t.Error("plain Clack changed")
	}
	none.close()
	for h, want := range map[string]bool{"slack.com": true, "acme.slack.com": true, "a.slack-edge.com": true, "slack.com.evil.example": false, "notslack.com": false, "teams.microsoft.com": false} {
		if slackHost(h) != want {
			t.Errorf("%s", h)
		}
	}
}
