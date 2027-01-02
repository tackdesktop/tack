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
	} {
		got := accessIDs(before, ids, step.now, &next)
		if !slices.Equal(got, step.want) && len(got)+len(step.want) > 0 {
			t.Errorf("%s: %v, want %v", step.what, got, step.want)
		}
		before, ids = step.now, got
	}
}
