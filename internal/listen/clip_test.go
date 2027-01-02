package listen

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClip(t *testing.T) {
	for _, c := range []struct {
		how   string
		err   error
		lines string
	}{
		{"clip", nil, "[{100ms 700ms Bom dia.} {900ms 1.5s Tudo bem?}]"},
		{"silent", nil, "[]"},
		{"cut", ErrFailed, "[]"}, // it was gone before the end: a part isn't the transcript
		{"old", ErrSystem, "[]"},
	} {
		t.Setenv("LISTEN_FAKE", c.how)
		lines, heard, err := Clip(context.Background(), os.Args[0], "pt-BR", "voz.m4a")
		if !errors.Is(err, c.err) || fmt.Sprint(lines) != c.lines || c.how == "clip" && heard != "pt-BR" {
			t.Errorf("%s: %v %q %v", c.how, lines, heard, err)
		}
	}
	if _, _, err := Clip(context.Background(), "", "pt-BR", "voz.m4a"); !errors.Is(err, ErrSystem) {
		t.Errorf("with no transcriber: %v", err)
	}
	t.Setenv("LISTEN_FAKE", "stuck")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, err := Clip(ctx, os.Args[0], "pt-BR", "voz.m4a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("given up: %v", err)
	}
}

func TestCan(t *testing.T) {
	t.Setenv("LISTEN_FAKE", "can")
	if Can("") || !Can(os.Args[0]) {
		t.Error("it can't")
	}
	t.Setenv("LISTEN_FAKE", "old")
	if !Can(os.Args[0]) {
		t.Error("it was asked again")
	}
	if Can(os.Args[0] + "-none") {
		t.Error("one that isn't there can")
	}
}

// timed gives each word of s a third of a second, and a pause of 2 s where there is a "|".
func timed(s string) (out []word) {
	at := 0.0
	for i, w := range strings.Fields(s) {
		if w == "|" {
			at += 2
			continue
		}
		if i > 0 {
			w = " " + w
		}
		out = append(out, word{w, at, at + 1.0/3})
		at += 1.0 / 3
	}
	return out
}

func TestLines(t *testing.T) {
	long := "Ontem de noite subimos a versão nova do portal, que demorou um pouco mais do que a gente esperava, e hoje de manhã ela já estava no ar para todo mundo."
	for _, c := range []struct{ said, want string }{
		{"", ""},
		{"Bom dia, pessoal. Tudo bem?", "0s Bom dia, pessoal./1s Tudo bem?"},
		{"Então | vamos lá", "0s Então/2.333s vamos lá"},
		{"Bom dia | .", "0s Bom dia."}, // a pause may come as a lone full stop
		{long, "0s Ontem de noite subimos a versão nova do portal, que demorou um pouco mais do que a gente esperava,/6.333s e hoje de manhã ela já estava no ar para todo mundo."},
		{strings.Repeat("palavra ", 20), "0s " + strings.TrimSpace(strings.Repeat("palavra ", 15)) + "/5s " + strings.TrimSpace(strings.Repeat("palavra ", 5))},
	} {
		var got []string
		for i, l := range inLines(timed(c.said)) {
			got = append(got, fmt.Sprint(l.Start, " ", l.Text))
			if l.End <= l.Start || i > 0 && l.Start < inLines(timed(c.said))[i-1].End {
				t.Errorf("%q: line %d is from %v to %v", c.said, i, l.Start, l.End)
			}
		}
		if s := strings.Join(got, "/"); s != c.want {
			t.Errorf("%q:\n%s\nwant\n%s", c.said, s, c.want)
		}
	}
	var zh []word
	for i := range 130 {
		zh = append(zh, word{"好", float64(i) / 5, float64(i+1) / 5})
	}
	if got := inLines(zh); len(got) != 2 || len([]rune(got[0].Text)) != lineMost {
		t.Errorf("without spaces: %v", got)
	}
}
