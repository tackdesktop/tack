package teams

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// lastWords is how long closing the app waits for what is on its way: a text takes less
// than a second, and a big file isn't waited for.
var lastWords = 3 * time.Second

// unsent asks Teams about the messages that were on their way when the app last closed. Those
// that didn't arrive are drafts again.
func (b *Bridge) unsent(ctx context.Context) {
	if b.remote == nil {
		return
	}
	for _, u := range b.sess.World.Unsent() {
		id, err := b.whereIs(ctx, u)
		if err != nil {
			log.Printf("teams: o que ia ao fechar: %v", err)
			continue // it is asked again
		}
		log.Printf("teams: o que ia ao fechar: chegou %v", id != "")
		b.sess.World.UnsentKnown(u, id != "")
	}
}

// whereIs is the id of one of them in Teams, "" when it isn't there.
func (b *Bridge) whereIs(ctx context.Context, u demo.Unsent) (id string, err error) {
	chats := []string{u.Channel}
	if _, known := b.convOf(u.Channel); !known && len(u.Users) > 0 { // a chat made in that run has another id now
		chats = b.chatsOf(append([]string{demo.SelfID}, u.Users...))
	}
	thread := ""
	if u.Thread != "" && strings.HasPrefix(u.Channel, "C") {
		thread = teamsID(u.Thread)
	}
	for _, ch := range chats {
		conv, ok := b.convOf(ch)
		if !ok {
			continue
		}
		if id, err = b.remote.arrived(ctx, conv, thread, u.Try, u.Since); id != "" || err != nil && !isGone(err) {
			return id, err
		}
	}
	return "", nil
}

// isGone reports whether err is that there is nothing there for the viewer: asking again
// would be told the same.
func isGone(err error) bool {
	return isStatus(err, http.StatusBadRequest) || isStatus(err, http.StatusForbidden) || isStatus(err, http.StatusNotFound) || isStatus(err, http.StatusGone)
}
