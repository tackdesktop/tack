package teams

import (
	"cmp"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// heard is how people were as last told, by MRI.
type heard struct {
	mu sync.Mutex
	of map[string]string
}

func (h *heard) set(mri, state string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.of == nil {
		h.of = map[string]string{}
	}
	h.of[mri] = state
}

func (h *heard) get(mri string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.of[mri]
}

// free is somebody who can talk now, and not only somebody who is there.
func free(state string) bool { return state == "Available" }

// AwaitState reports whether the viewer can ask to be told once user is available, which
// they aren't now, and whether they did. Teams keeps such a list as people's contacts,
// and tells at every change; this one is kept here, and tells once.
func (b *Bridge) AwaitState(user string) (can, asked bool) {
	p, ok := b.person(user)
	if !ok || user == demo.SelfID {
		return false, false
	}
	asked = b.sess.World.Awaited(user)
	state := cmp.Or(b.states.get(p.MRI), p.Presence)
	return asked || state != "" && !free(state), asked
}

// Await has the viewer told once user is available, or not anymore.
func (b *Bridge) Await(user string, on bool) {
	b.sess.World.Await(user, on)
	go b.save()
}

// cameBack is somebody's state as Teams says it.
func (b *Bridge) cameBack(mri, state string) {
	b.states.set(mri, state)
	if free(state) {
		b.tellFree(b.userID(mri))
	}
}

// owedAgain is how long after they were last asked for the presences are asked for again
// because somebody is owed (owesFree); tests change it.
var owedAgain = time.Minute

// owesFree is whether somebody came when it couldn't be told, and now it can: how they are
// is to be asked again (presences), which tells if they are still there. It may have been
// last night, and this computer asleep since.
func (b *Bridge) owesFree() bool {
	return b.canTell() && slices.ContainsFunc(b.sess.World.Awaiting(), func(user string) bool {
		p, ok := b.person(user)
		return ok && free(b.states.get(p.MRI))
	})
}

// canTell is whether a notification would be seen: the viewer's own aren't paused, and the
// client is there to show it.
func (b *Bridge) canTell() bool { return !b.sess.World.Paused() && b.sess.FS.Sockets() > 0 }

// tellFree tells the viewer, if they asked, that somebody is available.
func (b *Bridge) tellFree(user string) {
	w := b.sess.World
	if !w.Awaited(user) || !b.canTell() {
		return
	}
	ch, ok := b.directWith(user)
	if !ok {
		ch, ok = b.idOf(notesID)
	}
	if !ok || !w.TakeAwaited(user) {
		return
	}
	go b.save()
	p, _ := b.person(user)
	ts := fmt.Sprintf("%d.000000", time.Now().Unix())
	w.Push(map[string]any{"type": "desktop_notification", "title": p.Name, "subtitle": "",
		"content": say("Is available now", "Está disponível agora"),
		"msg":     ts, "ts": ts, "channel": ch, "user": user, "is_channel_invite": true})
}
