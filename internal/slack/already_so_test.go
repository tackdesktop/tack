package slack

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A reaction taken back where there was none, put there, and taken back at once: the last
// one goes out too, though the same call was refused a moment ago.
func TestTakenBackTwice(t *testing.T) {
	on := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		add, answer := r.URL.Path == "/api/reactions.add", `{"ok":true}`
		switch {
		case add && on:
			answer = `{"ok":false,"error":"already_reacted"}`
		case !add && !on:
			answer = `{"ok":false,"error":"no_reaction"}`
		}
		on = add
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	c := New(Creds{Token: "t", TeamURL: srv.URL + "/"})
	for i, add := range []bool{false, true, false, true, true, false, true} {
		if _ = c.React(context.Background(), "C1", "1.1", "heart", add); on != add {
			t.Fatalf("call %d: the reaction is there: %v, want %v", i, on, add)
		}
	}
}
