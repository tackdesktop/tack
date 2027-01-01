package core

import (
	"testing"

	"github.com/some-du6e/clack/internal/slack"
)

func TestMpdmPeople(t *testing.T) {
	a, _ := testApp(t)
	a.S.PutUsers([]slack.User{{ID: a.S.SelfID(), Name: "alex-exemplo"}})
	for _, c := range []struct {
		not        bool
		name, want string
	}{
		{true, "mpdm-alex-exemplo--carla-teste--elis-1", "Carla Teste, Elis"},
		{true, "mpdm-élis-de-souza--alex-exemplo-12", "Élis De Souza"},
		{true, "mpdm-", ""},
		{false, "mpdm-alex-exemplo--carla-teste-1", "alex-exemplo--carla-teste-1"},
	} {
		a.NotSlack = c.not
		if got := a.MpdmPeople(c.name); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
