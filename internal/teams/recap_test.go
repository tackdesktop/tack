package teams

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeClaudeCode is a claude in the PATH that keeps what it was told.
func fakeClaudeCode(t *testing.T, script string) (told func() string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho \"$@\" > '"+dir+"/args'\ncat > '"+dir+"/in'\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	return func() string {
		a, _ := os.ReadFile(filepath.Join(dir, "args"))
		b, _ := os.ReadFile(filepath.Join(dir, "in"))
		return string(a) + "\n" + string(b)
	}
}

func TestRecap(t *testing.T) {
	b, _, call := serveRemoteAs(t, true) // read only, there are no commands
	told := fakeClaudeCode(t, `echo "*Assunto*: deploy <sexta>"`)
	dm, _ := b.idOf(chatID)
	if _, err := b.load(dm, false); err != nil {
		t.Fatal(err)
	}
	s, err := b.recapped(dm, "", "")
	if err != nil || !strings.Contains(s, "*Assunto*: deploy &lt;sexta&gt;") || !strings.Contains(s, "· 2 mensagens") {
		t.Fatalf("%q %v", s, err)
	}
	in := told()
	for _, want := range []string{"--tools", "--strict-mcp-config", "--no-session-persistence", "Ana Modelo", ": oi", "<registro>"} {
		if !strings.Contains(in, want) {
			t.Errorf("Claude wasn't told %q: %s", want, in)
		}
	}
	args, _, _ := strings.Cut(in, "\n")
	if strings.Contains(args, "Ana Modelo") {
		t.Error("the conversation is in the process list")
	}
	last := b.sess.World.Latest(dm, 1)[0]
	if s, err := b.recapped(dm, last.TS, "quem fala?"); err != nil || !strings.Contains(s, "*quem fala?* · 1") || !strings.Contains(told(), "Responda com base no registro: quem fala?") {
		t.Errorf("since a message: %q %v", s, err)
	}

	// a channel's talk is in its threads
	ch, _ := b.idOf(generalConv)
	if _, err := b.load(ch, false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.recapped(ch, "", ""); err != nil || !strings.Contains(told(), "resposta") {
		t.Errorf("a channel: %v %s", err, told())
	}

	list := func() string { return strings.Join(namesOf(call("commands.list")), " ") }
	b.agentHere.Store(false)
	if strings.Contains(list(), recapCommand) {
		t.Error("offered with Claude off")
	}
	b.agentHere.Store(true)
	if l := b.shortcuts(); l[len(l)-1].ID != actRecap {
		t.Error("not in the message menu with Claude on")
	}
	if !strings.Contains(list(), recapCommand) {
		t.Error("not offered with Claude on")
	}
}

func namesOf(r map[string]any) (out []string) {
	m, _ := r["commands"].(map[string]any)
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestAskOnceFails(t *testing.T) {
	b, _, _ := serveRemote(t)
	fakeClaudeCode(t, `echo "sem login" >&2; exit 1`)
	if _, err := b.askOnce(context.Background(), "s", "p"); err == nil || !strings.Contains(err.Error(), "sem login") {
		t.Error(err)
	}
	fakeClaudeCode(t, `exec sleep 20`)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := b.askOnce(ctx, "s", "p"); err != context.DeadlineExceeded {
		t.Error(err)
	}
	fakeClaudeCode(t, `true`)
	if _, err := b.askOnce(context.Background(), "s", "p"); err == nil {
		t.Error("an empty answer passed")
	}
}
