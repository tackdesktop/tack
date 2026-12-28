package ui

import (
	"slices"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// What other apps hand over: files dropped on the Dock's icon, and files or
// text from their Services menu. The quick switcher asks where it goes, and
// it lands in that conversation's draft: nothing is sent.

type sharedIn struct {
	text  string
	paths []string
	pop   Overlay   // the switcher, once it was up
	to    string    // the conversation picked
	until time.Time // when to give up on it
}

// sharedFor is how long a pick may take to have its message box: a direct
// message is made first.
const sharedFor = 15 * time.Second

// ShareIn takes text and files (paths) from another app. Any goroutine; it
// may come before there is a window.
func (a *App) ShareIn(text string, paths []string) {
	if text == "" && len(paths) == 0 {
		return
	}
	a.Post(func() {
		if s := a.shared; s != nil && text == "" && (s.pop == nil || !s.pop.Dismissed()) { // the Dock hands over one file at a time
			s.paths = append(s.paths, paths...)
			return
		}
		a.shared = &sharedIn{text: text, paths: slices.Clone(paths)}
		a.Invalidate()
	})
}

// shareHost is the switcher's host: what it opens is where the share goes.
type shareHost struct {
	*App
	s *sharedIn
}

func (h shareHost) Navigate(route string) {
	if ch := Route(route).Channel(); ch != "" && h.shared == h.s {
		h.s.to, h.s.until = ch, time.Now().Add(sharedFor)
	}
	h.App.Navigate(route)
}

// placeShared moves what was handed over along, once per frame.
func (a *App) placeShared() {
	s := a.shared
	if s == nil || a.data == nil || !a.realFramed || a.login != nil {
		return
	}
	switch {
	case s.pop == nil:
		if i := a.searchPopoverAt(); i >= 0 {
			a.dismissAt(i)
		}
		s.pop = popups.NewQuickSwitcher(shareHost{a, s})
		a.ShowOverlay(s.pop)
		a.Toast(i18n.L("Choose where to send it. It waits in the message box until you send it."))
		return
	case !s.pop.Dismissed():
		return
	case s.until.IsZero(): // a person's conversation may still be on its way
		s.until = time.Now().Add(sharedFor)
	}
	if s.to != "" {
		if c := a.convos[s.to+"/"]; c != nil && c.comp != nil && !c.compRect.Empty() {
			a.shared = nil
			if !a.dropCanPost(c) {
				a.Toast(i18n.L("You can’t write in this conversation."))
				return
			}
			if t, ok := c.comp.(interface{ InsertText(string) }); ok && s.text != "" {
				t.InsertText(s.text)
			}
			a.dropFiles(c, s.paths, false)
			return
		}
	}
	if time.Now().After(s.until) {
		a.shared = nil
	}
}
