package core

// Await is being told once somebody is available, where the service has more than
// active and away (Tack's Teams).
type Await struct {
	// State reports whether that can be asked about user, who isn't available now, and
	// whether it was. Menus ask it as they open.
	State func(user string) (can, asked bool)
	Ask   func(user string, on bool)
}
