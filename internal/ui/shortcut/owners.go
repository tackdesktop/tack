package shortcut

import "gioui.org/io/event"

// Escape owners. The shell reads its global bindings first in every frame,
// and Gio hands a key event to the first Event call whose filter matches,
// so the global plain Escape ("Close / mark as read") would take the key
// from any focused widget that handles it itself (a Lists cell, its inline
// editor). A widget that wants Escape while it has the key focus calls
// OwnEscape(tag) every frame it is laid out; at the start of the next
// frame the shell takes the claims (TakeEscapeOwners) and leaves plain
// Escape alone while one of those tags is focused.
//
// UI goroutine only.

// Claims are the keys that what is in a window wants for itself: each window has its own.
type Claims struct {
	esc  []event.Tag
	held bool // plain Escape, whatever has the focus
	msg  []msgKeyOwner
}

var claims Claims

// Trade puts c in the place of the window's claims there are, and has them in c: another
// window is the one that is drawn.
func Trade(c *Claims) { *c, claims = claims, *c }

// HoldEscape claims plain Escape wherever the focus is: a drag ends with it.
func HoldEscape() { claims.held = true }

// TakeHeldEscape reports whether it was since the last call.
func TakeHeldEscape() bool {
	h := claims.held
	claims.held = false
	return h
}

// OwnEscape claims plain Escape for tag while tag has the key focus.
func OwnEscape(tag event.Tag) {
	if tag != nil {
		claims.esc = append(claims.esc, tag)
	}
}

// TakeEscapeOwners returns the claims made since the last call and
// forgets them.
func TakeEscapeOwners() []event.Tag {
	o := claims.esc
	claims.esc = nil
	return o
}

// OwnsEscape reports whether tag claimed plain Escape since the last
// TakeEscapeOwners (in the frame laid out so far), keeping the claims.
func OwnsEscape(tag event.Tag) bool {
	for _, t := range claims.esc {
		if t == tag {
			return true
		}
	}
	return false
}

// A focused message's key commands (MessageActions' Mousetrap bindings on
// the message element) see a keydown before the document's global
// shortcuts do: its Mod+Shift+S saves the message rather than opening
// Later. A list with a selected message that binds such a key claims it
// with OwnMessageKey(tag, combo) every frame; the shell leaves the global
// binding alone while tag has the key focus (TakeMessageKeyOwners).

type msgKeyOwner struct {
	tag   event.Tag
	combo string
}

// OwnMessageKey claims combo ("Mod+Shift+S") for tag while it has the key
// focus.
func OwnMessageKey(tag event.Tag, combo string) {
	if tag != nil {
		claims.msg = append(claims.msg, msgKeyOwner{tag, combo})
	}
}

// TakeMessageKeyOwners returns the claims made since the last call, the
// tags by combo, and forgets them.
func TakeMessageKeyOwners() map[string][]event.Tag {
	out := map[string][]event.Tag{}
	for _, o := range claims.msg {
		out[o.combo] = append(out[o.combo], o.tag)
	}
	claims.msg = nil
	return out
}
