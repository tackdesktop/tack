package icons

import "sync/atomic"

// ownMark draws Tack's mark where Slack's logo stands for the app itself:
// the search's source, a built-in command, the custom emoji's tab.
var ownMark atomic.Bool

// SetOwnMark goes with the workspace shown.
func SetOwnMark(on bool) { ownMark.Store(on) }

func init() {
	// assets/tackicon/tack-small.svg without its tile
	regArt("tack-mark", 604,
		artPart{"M88 5 L247 5 A88 88 0 0 1 247 181 L88 181 A88 88 0 0 1 88 5 Z", 0x5b5fc7},
		artPart{"M453 5 L516 5 A88 88 0 0 1 516 181 L453 181 A88 88 0 0 1 453 5 Z", 0x1fb89a},
		artPart{"M335 299 L335 511 A88 88 0 0 1 159 511 L159 299 A88 88 0 0 1 335 299 Z", 0xf2606a},
		artPart{"M365 299 A88 88 0 1 1 541 299 A88 88 0 1 1 365 299 Z", 0xf6b03c},
	)
	// the same in one colour, on the icons' 20-unit grid
	reg("tack-logo", f("M4.68 2.62 L8.64 2.62 A2.19 2.19 0 0 1 8.64 7 L4.68 7 A2.19 2.19 0 0 1 4.68 2.62 Z M13.76 2.62 L15.3 2.62 A2.19 2.19 0 0 1 15.3 7 L13.76 7 A2.19 2.19 0 0 1 13.76 2.62 Z M10.83 9.93 L10.83 15.2 A2.19 2.19 0 0 1 6.45 15.2 L6.45 9.93 A2.19 2.19 0 0 1 10.83 9.93 Z M11.57 9.93 A2.19 2.19 0 1 1 15.95 9.93 A2.19 2.19 0 1 1 11.57 9.93 Z"))
	registry["clack-logo"].own = registry["tack-logo"]
	registry["slack-logo"].own = registry["tack-logo"] // Slack's is there: files' inits run in the order of their names
}
