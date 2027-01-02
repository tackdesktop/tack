//go:build !darwin

package ui

import "gioui.org/app"

// ownNavStart is where the title bar's buttons begin (dp).
const ownNavStart = 12

// ownWindowChrome is the frame of a conversation's own window: the system's.
func ownWindowChrome() []app.Option { return nil }
