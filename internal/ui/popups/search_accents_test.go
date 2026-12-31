package popups

import "testing"

// A name is found with or without its accents, and the letters it matched are
// the ones marked.
func TestSearchIgnoresAccents(t *testing.T) {
	for _, k := range []struct{ name, q, hit string }{
		{"João Amostra", "joao", "João"}, {"Joao Amostra", "joão", "Joao"}, {"Integração e Dúvidas", "duvidas", "Dúvidas"}, {"Straße", "straße", "Straße"},
	} {
		tier, from, to := srMatch(k.name, k.q)
		if tier == srNone || k.name[from:to] != k.hit {
			t.Errorf("%q in %q: tier %d, %q", k.q, k.name, tier, k.name[from:to])
		}
	}
}
