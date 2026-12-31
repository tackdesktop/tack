package core

import "testing"

func TestSidebarFilterIgnoresAccents(t *testing.T) {
	for name, q := range map[string]string{"João Amostra": "joao", "duvidas-gerais": "Dúvidas G", "Produção": "producao"} {
		if !sidebarFilterMatch(name, normalizeSidebarFilterText(q)) {
			t.Errorf("%q isn't found by %q", name, q)
		}
	}
}
