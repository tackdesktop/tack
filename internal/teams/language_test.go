package teams

import "testing"

// The interface starts in the system's language, once: what the person
// chooses later stays.
func TestFirstLanguage(t *testing.T) {
	defer func(f func() string) { systemLanguage = f }(systemLanguage)
	path := t.TempDir() + "/state.json"
	for i, c := range []struct{ system, choose, want string }{
		{"pt-BR", "", "pt-BR"},
		{"en-US", "", "pt-BR"}, // kept
		{"pt-BR", "en-US", "en-US"},
		{"pt-BR", "", "en-US"},
	} {
		systemLanguage = func() string { return c.system }
		b, _, call := serveRemote(t)
		b.Keep(path)
		if c.choose != "" {
			call("users.prefs.set", "name", "locale", "value", c.choose)
		}
		if got := b.sess.World.Pref("locale"); got != c.want {
			t.Errorf("%d: %v, want %s", i, got, c.want)
		}
		b.save()
	}
}
