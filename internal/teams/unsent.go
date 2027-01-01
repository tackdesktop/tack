package teams

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"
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
		id := ""
		if conv, ok := b.convOf(u.Channel); ok {
			thread := ""
			if u.Thread != "" && strings.HasPrefix(u.Channel, "C") {
				thread = teamsID(u.Thread)
			}
			var err error
			if id, err = b.remote.arrived(ctx, conv, thread, u.Try, u.Since); err != nil && !isGone(err) {
				log.Printf("teams: o que ia ao fechar: %v", err)
				continue // it is asked again
			}
		}
		log.Printf("teams: o que ia ao fechar: chegou %v", id != "")
		b.sess.World.UnsentKnown(u, id != "")
	}
}

// isGone reports whether err is that there is nothing there for the viewer: asking again
// would be told the same.
func isGone(err error) bool {
	return isStatus(err, http.StatusBadRequest) || isStatus(err, http.StatusForbidden) || isStatus(err, http.StatusNotFound) || isStatus(err, http.StatusGone)
}
