package teams

import (
	"context"
	"log"
	"strings"
	"time"
)

// lastWords is how long closing the app waits for what is on its way: a text takes less
// than a second, and a big file isn't waited for.
var lastWords = 3 * time.Second

// unsent asks Teams about the messages that were on their way when the app last closed. One
// that arrived, with only its answer lost, isn't a draft.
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
			if id, err = b.remote.arrived(ctx, conv, thread, u.Try); unsure(err) {
				log.Printf("teams: o que ia ao fechar: %v", err)
				return // it is asked again
			}
		}
		log.Printf("teams: o que ia ao fechar: chegou %v", id != "")
		b.sess.World.UnsentKnown(u, id != "")
	}
}
