package core

import (
	"cmp"
	"sync"

	"github.com/some-du6e/clack/assets/tackicon"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/localimg"
)

// appPicture is the app's own icon, as a member's picture.
var appPicture = sync.OnceValue(func() string { return localimg.Put(tackicon.PNG128) })

// SpeaksAs reports whether id is who the app speaks as where there is no
// Slackbot to: what it says to the viewer alone ("Your status is active") is
// the app's, which is nobody's card and nobody to write to.
func (a *App) SpeaksAs(id string) bool { return a != nil && a.NotSlack && id == "USLACKBOT" }

// itself is the app as a message's sender. It isn't stored: the people to
// find, to mention and to write to don't have it.
func (a *App) itself() User {
	name, pic := cmp.Or(i18n.Brand(), "Tack"), appPicture()
	return User{ID: "USLACKBOT", Name: name, RealName: name, IsBot: true, Avatar: pic, Avatar192: pic, Avatar512: pic}
}
