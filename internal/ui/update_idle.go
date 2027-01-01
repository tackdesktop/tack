package ui

import (
	"log"
	"time"

	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/slackc"
)

// A downloaded update goes in when the app quits, and who leaves it open for
// weeks never gets there. With this on, it restarts by itself into the new
// version while nobody is at the computer and nothing would be lost.

const (
	idleBefore = 10 * time.Minute // with no key and no mouse
	idleCheck  = time.Minute
	idleAsks   = 24 * time.Hour // it didn't get to go in by then: the dialog asks
)

// idleUpdates is Preferences' "Update when the computer is idle".
func (a *App) idleUpdates() bool {
	return a.opts.InstallUpdateIdle != nil && a.prefs.UpdateIdle && a.autoUpdatesOn()
}

func (a *App) toggleIdleUpdates() {
	a.prefs.UpdateIdle = !a.prefs.UpdateIdle
	a.update.waitsFrom = time.Time{}
	a.savePrefs()
	a.watchIdle()
}

// watchIdle waits for the computer to be idle while an update is ready. UI
// goroutine.
func (a *App) watchIdle() {
	u := &a.update
	if !a.idleUpdates() || u.phase != updReady || u.idling || a.prefs.UpdateIdleTried == u.info.Tag {
		return
	}
	u.idling = true
	if u.waitsFrom.IsZero() {
		u.waitsFrom = time.Now().Round(0)
	}
	go func() {
		for time.Duration(systemIdleTime())*time.Second < idleBefore {
			time.Sleep(idleCheck)
			if a.quitting.Load() {
				return
			}
		}
		a.Post(a.updateIdle)
	}()
}

// idleWaits is whether the update may still go in by itself, so that nothing is asked.
func (a *App) idleWaits() bool {
	u := &a.update
	return a.idleUpdates() && a.prefs.UpdateIdleTried != u.info.Tag && (u.waitsFrom.IsZero() || time.Now().Round(0).Sub(u.waitsFrom) < idleAsks)
}

// updateIdle restarts into the update, or waits again.
func (a *App) updateIdle() {
	u := &a.update
	u.idling = false
	if !a.idleUpdates() || u.phase != updReady {
		return
	}
	why := a.halfDone()
	if why == "" && time.Duration(systemIdleTime())*time.Second < idleBefore {
		why = "somebody is back" // it was posted a while ago
	}
	if why != "" {
		if u.idleWhy != why {
			u.idleWhy = why
			log.Printf("ui: update: not while idle: %s", why)
		}
		time.AfterFunc(idleCheck, func() { a.Post(a.watchIdle) })
		return
	}
	info := u.info
	a.prefs.UpdateIdleTried = info.Tag // once: one that doesn't go in isn't tried every ten minutes
	a.savePrefs()
	u.phase = updInstalling
	hidden := a.windowOut
	go func() {
		err := a.opts.InstallUpdateIdle(info, hidden)
		a.Post(func() {
			if err != nil {
				log.Printf("ui: update while idle: %v", err)
				u.phase = updReady
				a.Invalidate()
				return
			}
			if u.quit != nil {
				u.quit()
				return
			}
			a.QuitBecause("restarting to install " + info.Tag + " with nobody at the computer")
		})
	}()
}

// dialogsOpen is whether anything is open over the page but the question about
// this update.
func (a *App) dialogsOpen() bool {
	n := 0
	for _, o := range a.overlays {
		if !o.Dismissed() && !invisible(o) {
			n++
		}
	}
	if a.update.dialog.open() {
		n--
	}
	return n > 0
}

// halfDone is what a restart now would end or lose, "" for nothing.
func (a *App) halfDone() string {
	switch {
	case a.login != nil || a.intro != nil || a.data == nil:
		return "nobody is signed in"
	case a.inHuddle() || a.VideoClipOpen():
		return "in a huddle, or recording"
	case a.dialogsOpen() || len(a.bgs.dialogs) > 0 || slackc.ModalOpen():
		return "a dialog is open"
	case composer.HalfDone():
		return "something is being written or recorded"
	case a.opts.Busy != nil && a.opts.Busy():
		return "the service is at work"
	}
	c := a.Core()
	if c == nil || c.ConnectionTrouble() {
		return "there is no connection"
	}
	if len(c.Downloads().Active()) > 0 {
		return "a file is being downloaded"
	}
	for _, q := range c.Queued() {
		if !q.Back { // one that failed, and isn't in the field again, is only in the list
			return "a message is on its way, or didn't go"
		}
	}
	return ""
}
