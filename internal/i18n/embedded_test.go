package i18n

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// constant is e when it is a text written in the source.
func constant(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.Ident: // a constant, or a variable given texts in its function
		if x.Obj != nil {
			if v, ok := x.Obj.Decl.(*ast.ValueSpec); ok {
				for i, n := range v.Names {
					if n.Name == x.Name && i < len(v.Values) {
						return constant(v.Values[i])
					}
				}
			}
		}
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			s, err := strconv.Unquote(x.Value)
			return s, err == nil
		}
	case *ast.BinaryExpr:
		a, ok := constant(x.X)
		b, ok2 := constant(x.Y)
		return a + b, ok && ok2 && x.Op == token.ADD
	case *ast.ParenExpr:
		return constant(x.X)
	}
	return "", false
}

// sourceTexts are the texts the interface asks a translation of, and where.
func sourceTexts(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range []string{"../ui", "../core", "../huddle"} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			set := token.NewFileSet()
			f, err := goparser.ParseFile(set, p, nil, 0)
			if err != nil {
				return err
			}
			// what each variable is given, wherever it is
			given := map[*ast.Object][]string{}
			ast.Inspect(f, func(n ast.Node) bool {
				if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
					for i, l := range as.Lhs {
						if id, ok := l.(*ast.Ident); ok && id.Obj != nil {
							if src, ok := constant(as.Rhs[i]); ok {
								given[id.Obj] = append(given[id.Obj], src)
							}
						}
					}
				}
				return true
			})
			ast.Inspect(f, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				s, ok := c.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				at := 0
				if id, ok := s.X.(*ast.Ident); ok && id.Name == "i18n" && s.Sel.Name != "L" && s.Sel.Name != "F" {
					at = 1 // the namespace comes first
				}
				if slices.Contains([]string{"T", "A", "RT", "L", "F"}, s.Sel.Name) && len(c.Args) > at {
					srcs := []string{}
					if src, ok := constant(c.Args[at]); ok {
						srcs = append(srcs, src)
					} else if id, ok := c.Args[at].(*ast.Ident); ok && id.Obj != nil {
						srcs = given[id.Obj]
					}
					for _, src := range srcs {
						if strings.TrimSpace(src) != "" {
							out[src] = set.Position(c.Pos()).String()
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(out) < 2000 {
		t.Fatalf("found only %d texts", len(out))
	}
	return out
}

var tagName = regexp.MustCompile(`</?[a-zA-Z][a-zA-Z0-9_-]*`)

func arguments(nodes []node) (out []string) {
	for _, n := range nodes {
		if n.arg != "" {
			out = append(out, n.arg)
		}
		for _, c := range n.cases {
			out = append(out, arguments(c)...)
		}
	}
	return out
}

// names are the arguments and tags a text needs, each once.
func names(s string) []string {
	out := append(arguments(Parse(s).nodes), tagName.FindAllString(s, -1)...)
	slices.Sort(out)
	return slices.Compact(out)
}

// Every language that comes with the app has every text, and says it with the
// same arguments. A new text without a translation fails here: add it to the
// files in locales/ (docs/TRANSLATING.md).
func TestEmbeddedLanguagesAreComplete(t *testing.T) {
	texts := sourceTexts(t)
	for _, loc := range Embedded() {
		if loc == EnUS {
			continue
		}
		m := own(loc)
		if m == nil {
			t.Errorf("%s: can't be read", loc)
			continue
		}
		missing := 0
		for src, at := range texts {
			if m[src] == "" {
				if missing++; missing <= 20 {
					t.Errorf("%s: %q isn't translated (%s)", loc, src, at)
				}
			}
		}
		if missing > 20 {
			t.Errorf("%s: and %d more", loc, missing-20)
		}
		for src, text := range m {
			if err := Parse(text).Err(); err != nil && Parse(src).Err() == nil {
				t.Errorf("%s: %q: %v", loc, text, err)
			}
			if a, b := names(src), names(text); !slices.Equal(a, b) {
				t.Errorf("%s: %q needs %v, its translation has %v", loc, src, a, b)
			}
			if strings.TrimSpace(src) != "" && (src[0] == ' ') != (text[:min(1, len(text))] == " ") {
				t.Errorf("%s: %q and %q don't start alike", loc, src, text)
			}
			if again := m[text]; again != "" && again != text { // what is drawn is looked up again (L)
				t.Errorf("%s: %q is %q, which as a text of the interface is %q", loc, src, text, again)
			}
		}
	}
}
