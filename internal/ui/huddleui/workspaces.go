package huddleui

import "sync"

// A Controller is one workspace's. Slack has a single huddle, and a single
// invite that rings, for all the workspaces that are signed in (XWSHuddle…:
// each part is drawn with the store of the huddle's own team, whichever team
// is in front); Others is how a Controller knows of the rest.

// others are the Controllers of the other workspaces.
func (c *Controller) others() []*Controller {
	if c.Others == nil {
		return nil
	}
	return c.Others()
}

// elsewhere reports whether you're in a huddle of another workspace.
func (c *Controller) elsewhere() bool {
	for _, o := range c.others() {
		if o.Active() {
			return true
		}
	}
	return false
}

// joiningElsewhere is the Controller whose huddle is still being joined.
func (c *Controller) joiningElsewhere() *Controller {
	for _, o := range c.others() {
		o.mu.Lock()
		on := o.joining != ""
		o.mu.Unlock()
		if on {
			return o
		}
	}
	return nil
}

// leaveOthers leaves the huddle you're in in another workspace, and waits.
func (c *Controller) leaveOthers() {
	for _, o := range c.others() {
		if s := o.Session(); s != nil {
			o.leave(s)
		}
	}
}

// invites is held while an invite takes the place of another workspace's: of
// two that come at once, one has to be left.
var invites sync.Mutex

// inviting is upsertInvite's: the invite that rings is the last one, whatever
// workspace it is of. The one it replaces stays unread.
func (c *Controller) inviting(take func() *incoming) {
	var gone []func()
	invites.Lock()
	inv := take()
	if inv != nil {
		for _, o := range c.others() {
			o.mu.Lock()
			old := o.inv
			o.inv = nil
			o.gen++
			o.mu.Unlock()
			if old != nil {
				gone = append(gone, func() { o.dropInvite(old); o.changed() })
			}
		}
	}
	invites.Unlock()
	for _, f := range gone {
		f()
	}
	if inv != nil {
		go c.presentInvite(inv)
	}
}

// Renew forgets the huddles going on, for a workspace that starts again: what
// happened meanwhile wasn't heard, and Seed asks. Any goroutine.
func (c *Controller) Renew() {
	c.mu.Lock()
	c.live, c.seeded = map[string]liveRoom{}, false
	c.gen++
	c.mu.Unlock()
}

// Release is the end of the workspace's session: nobody can answer what rings.
// A huddle you're in goes on. Any goroutine.
func (c *Controller) Release() { c.clearInvite("") }

// CardUp reports whether the invite is the sidebar's card. Any goroutine.
func (c *Controller) CardUp() bool { return c.cardInvite() != nil }

// Moved is the workspace leaving the front, or its session ending, which ends
// the lists and the fields of its conversations (messages.ForgetCore): the
// huddle window's start again, with what was written. UI goroutine, under the frame
// lock its windows share, before that.
func (c *Controller) Moved() {
	c.mu.Lock()
	w := c.win
	c.mu.Unlock()
	if w == nil {
		return
	}
	w.chat.drop()
	w.invalidate()
}
