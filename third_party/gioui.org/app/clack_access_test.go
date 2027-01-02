// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"image"
	"slices"
	"testing"
)

// A thing in the window keeps its number while it is there, where it moves to or
// what it says changing; a new one never has an old one's.
func TestAccessIDs(t *testing.T) {
	at := func(y int) image.Rectangle { return image.Rect(0, y, 100, y+10) }
	row := func(name string, y int) AccessItem { return AccessItem{Role: AccessButton, Name: name, Bounds: at(y)} }
	said := func(key, name string, y int) AccessItem {
		return AccessItem{Role: AccessText, Key: key, Name: name, Bounds: at(y)}
	}
	react := func(in, name string, y int) AccessItem {
		return AccessItem{Role: AccessButton, In: in, Name: name, Bounds: at(y)}
	}
	var (
		next   int
		before []AccessItem
		ids    []int
	)
	for _, step := range []struct {
		what string
		now  []AccessItem
		want []int
	}{
		{"the first", []AccessItem{row("Ana", 0), row("Bruno", 10), row("Ana", 20)}, []int{1, 2, 3}},
		{"the same", []AccessItem{row("Ana", 0), row("Bruno", 10), row("Ana", 20)}, []int{1, 2, 3}},
		{"one above, and all go down", []AccessItem{row("Carla", 0), row("Ana", 10), row("Bruno", 20), row("Ana", 30)}, []int{4, 1, 2, 3}},
		{"a number on one", []AccessItem{row("Carla", 0), row("Ana, 1", 10), row("Bruno", 20), row("Ana", 30)}, []int{4, 1, 2, 3}},
		{"none", nil, nil},
		{"another", []AccessItem{row("Ana", 0)}, []int{5}},
		{"what it is changes", []AccessItem{{Role: AccessText, Name: "Ana", Bounds: at(0)}}, []int{6}},
		{"three messages, each with a reaction", []AccessItem{said("1", "oi", 0), react("1", "tada", 5), said("2", "olá", 10), react("2", "tada", 15), said("3", "e aí", 20), react("3", "tada", 25)}, []int{7, 8, 9, 10, 11, 12}},
		{"the first goes, another comes", []AccessItem{said("2", "olá", 0), react("2", "tada", 5), said("3", "e aí", 10), react("3", "tada", 15), said("4", "oi", 20), react("4", "tada", 25)}, []int{9, 10, 11, 12, 13, 14}},
		{"one more reacts, and it goes up", []AccessItem{said("3", "e aí", 0), react("3", "tada", 5), said("4", "oi, tada, 2", 8), react("4", "tada, 2", 25)}, []int{11, 12, 13, 14}},
		{"all are others, in the same places", []AccessItem{said("8", "oi", 0), react("8", "tada", 5)}, []int{15, 16}},
	} {
		got := accessIDs(before, ids, step.now, &next)
		if !slices.Equal(got, step.want) && len(got)+len(step.want) > 0 {
			t.Errorf("%s: %v, want %v", step.what, got, step.want)
		}
		before, ids = step.now, got
	}
}

func TestAccessStepAt(t *testing.T) {
	it := AccessItem{Role: AccessSlider, Bounds: image.Rect(100, 10, 300, 30), Along: 0.5}
	for _, c := range []struct {
		along float64
		up    bool
		x     int
	}{{0.5, true, 210}, {0.5, false, 190}, {0, false, 100}, {0.02, false, 100}, {1, true, 299}} {
		it.Along = c.along
		if got := accessStepAt(it, c.up); got != image.Pt(c.x, 20) {
			t.Errorf("from %v, up %v: a click at %v, want it at %d", c.along, c.up, got, c.x)
		}
	}
}
