// SPDX-License-Identifier: Unlicense OR MIT

package app

import (
	"image"

	"gioui.org/io/input"
)

// AccessRole is what an AccessItem is to a screen reader.
type AccessRole int

const (
	AccessText AccessRole = iota
	AccessButton
	AccessField
	AccessCheck
	AccessRadio
	AccessSlider
)

// AccessItem is one thing in a window, for the system's screen reader (Clack
// patch, CLACK_PATCHES.md §75).
type AccessItem struct {
	Role     AccessRole
	Name     string
	Help     string
	Value    string          // what is written in a field, or where a slider is
	Along    float64         // and how far that is, from 0 to 1
	Bounds   image.Rectangle // in the window's pixels
	On       bool            // a check or a radio is ticked
	Selected bool
	Disabled bool
	Focused  bool
	Key      string // what it is, wherever it goes and whatever it says; "" if its name tells
	In       string // the row it is in: what is of one row never becomes what is of another
	Steps    bool   // a step of this slider is AccessStep's, not a click further on
}

// Access reads what is in a window of size from its router, in the order it is
// to be read. It is called on the UI's thread after a frame, and only while a
// screen reader is at work. Set it before Main; macOS only.
var Access func(q *input.Router, size image.Point) []AccessItem

// AccessStep has a slider with Steps go a step up or down. It is called on the
// window's thread, not the UI's; macOS only.
var AccessStep func(it AccessItem, up bool)

// AccessChanged is told when a screen reader starts and stops, and once as the
// app starts with one. UI thread; macOS only.
var AccessChanged func(on bool)

// ForceAccess has the app read as if a screen reader were at work, for a program
// that reads the screen without being one, and for tests. macOS only.
func ForceAccess(on bool) {
	if force != nil {
		force(on)
	}
}

var force func(on bool)

// Announce has the screen reader at work say text, after what it is saying. With
// none it does nothing. macOS only.
func Announce(text string) {
	if announce != nil && text != "" {
		announce(text)
	}
}

var announce func(text string)

// accessStep is how much of a slider one step of the reader goes.
const accessStep = 0.05

// accessStepAt is where to click on a slider to have it go a step up or down.
func accessStepAt(it AccessItem, up bool) image.Point {
	to := it.Along - accessStep
	if up {
		to = it.Along + accessStep
	}
	at, w := it.Bounds, it.Bounds.Dx()
	x := int(float64(w)*min(max(to, 0), 1) + 0.5)
	return image.Pt(at.Min.X+min(x, w-1), (at.Min.Y+at.Max.Y)/2)
}

// accessFrame is the platform's part, after each frame.
var accessFrame func(w *Window, size image.Point)

// accessIDs gives each of now's items the number it had in before: the one of
// its key, else of the same name in the same row, in order, else the one in its
// place. A reader stays where it is when something else in the window changes, and
// never finds itself on another row's button of the same name.
func accessIDs(before []AccessItem, ids []int, now []AccessItem, next *int) []int {
	type name struct {
		role    AccessRole
		in, key string
		name    string
	}
	type place struct {
		role    AccessRole
		in, key string
		at      image.Rectangle
	}
	nameOf := func(it AccessItem) name {
		if it.Key != "" {
			return name{it.Role, it.In, it.Key, ""}
		}
		return name{it.Role, it.In, "", it.Name}
	}
	placeOf := func(it AccessItem) place { return place{it.Role, it.In, it.Key, it.Bounds} }
	named, placed := map[name][]int{}, map[place]int{}
	for i, it := range before {
		named[nameOf(it)] = append(named[nameOf(it)], i)
		placed[placeOf(it)] = i
	}
	out, used := make([]int, len(now)), make([]bool, len(before))
	take := func(i, old int) { out[i], used[old] = ids[old], true }
	for i, it := range now {
		if old, ok := placed[placeOf(it)]; ok && before[old].Name == it.Name && !used[old] {
			take(i, old)
		}
	}
	for i, it := range now {
		k := nameOf(it)
		for out[i] == 0 && len(named[k]) > 0 {
			old := named[k][0]
			named[k] = named[k][1:]
			if !used[old] {
				take(i, old)
			}
		}
	}
	for i, it := range now {
		if out[i] != 0 {
			continue
		}
		if old, ok := placed[placeOf(it)]; ok && !used[old] {
			take(i, old)
			continue
		}
		*next++
		out[i] = *next
	}
	return out
}
