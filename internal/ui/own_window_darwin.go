package ui

import "gioui.org/app"

// ownNavStart is where the title bar's buttons begin (dp): after the traffic lights.
const ownNavStart = 80

// ownWindowChrome is the frame of a conversation's own window: the main window's.
func ownWindowChrome() []app.Option { return mainWindowChrome() }
