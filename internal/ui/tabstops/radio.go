package tabstops

import (
	"image"
	"slices"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/unit"
)

// Radios are the radio buttons among tags, which are in the order they were drawn: a browser
// has those of a group for one stop, the one that is on, and the arrows go through them and
// choose. A group is told by what it looks like: one right after the other, no more than
// gap apart, and one of them on at most.
func Radios(src input.Source, tags []event.Tag, gap int) (groups []Group) {
	var g Group
	var last image.Rectangle
	end := func() {
		if len(g.Tags) > 0 {
			groups = append(groups, g)
		}
		g = Group{}
	}
	for _, t := range tags {
		b, ok := src.BoxIn(t)
		if !ok || b.Class != semantic.RadioButton {
			end()
			continue
		}
		at, _, _ := src.AreaBounds(t)
		if len(g.Tags) > 0 && (at.Min.Y-last.Max.Y > gap || b.On && g.On != nil) {
			end()
		}
		if last = at; b.On {
			g.On = t
		}
		g.Tags = append(g.Tags, t)
	}
	end()
	return groups
}

// RadioGap is how far apart two of a group are, at most: more, and a title is between them.
const RadioGap = unit.Dp(28)

// Group is some radio buttons of which one is chosen.
type Group struct {
	Tags []event.Tag
	On   event.Tag // nil: none is
}

// Passes reports whether Tab goes past t: it is of one of the groups, and not its stop.
func Passes(groups []Group, t event.Tag) bool {
	for _, g := range groups {
		if slices.Contains(g.Tags, t) {
			return t != g.On && (g.On != nil || t != g.Tags[0])
		}
	}
	return false
}

// Next is the one by steps from t in its group, round from its last to its first; nil: t is
// of none.
func Next(groups []Group, t event.Tag, by int) event.Tag {
	for _, g := range groups {
		if i := slices.Index(g.Tags, t); i >= 0 {
			return g.Tags[(i+by+len(g.Tags))%len(g.Tags)]
		}
	}
	return nil
}
