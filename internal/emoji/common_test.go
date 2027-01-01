package emoji

import "testing"

// The common emoji, and those with words of our own, are standard ones by
// their primary names.
func TestCommonAreStandard(t *testing.T) {
	primary := map[string]bool{}
	for _, e := range StandardList() {
		primary[e.Names[0]] = true
	}
	seen := map[string]bool{}
	for _, n := range common {
		if !primary[n] || seen[n] {
			t.Errorf("%q: standard %v, twice %v", n, primary[n], seen[n])
		}
		seen[n] = true
	}
	for loc, m := range moreWords {
		words := Words(loc)
		for n := range m {
			if !primary[n] || len(words[n]) <= len(m[n]) {
				t.Errorf("%s: %q: standard %v, words %v", loc, n, primary[n], words[n])
			}
		}
	}
	if Seldom("joy") != 0 || Seldom("heart") >= Seldom("zap") || Seldom("abacus") != 1 {
		t.Error("the order is not the list's")
	}
}
