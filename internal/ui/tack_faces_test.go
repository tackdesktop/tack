package ui

import (
	"image"
	"os"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/slack"
)

// Seven people answered: five faces, and "+2" on the last one, which has no initials under
// the number.
func TestTackCountOnFace(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1440, 900), 1)
	ch := ids["engenharia-geral"]
	e.openChannel(ch)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
	root := s.World.Receive(ch, slack.Message{User: demo.SelfID, Text: "Quem vem na sexta?"})
	people := []string{demo.SelfID}
	st := e.a.Core().S
	st.RLock()
	for id, u := range st.Users {
		if id != demo.SelfID && !u.IsBot && !u.Deleted && len(people) < 7 {
			people = append(people, id)
		}
	}
	st.RUnlock()
	if len(people) < 7 {
		t.Fatalf("%d people", len(people))
	}
	for _, u := range people {
		s.World.Receive(ch, slack.Message{User: u, ThreadTS: root, Text: "eu"})
	}
	pics := e.a.Images()
	bare := 0
	e.until("the faces", 20*time.Second, func() bool {
		e.frame()
		bare = 0
		for _, id := range people {
			u, _ := e.a.Core().User(id)
			for _, px := range []int{24, 48} {
				if pics.Loaded(imgcache.Unlettered(e.a.Core().AvatarAt(u.Avatar, px))) {
					bare++
					break
				}
			}
		}
		return bare > 0
	})
	e.settle(500 * time.Millisecond)
	if bare != 1 {
		t.Errorf("%d faces without letters", bare)
	}
	if dir := os.Getenv("TACK_CLIP_SHOTS_DIR"); dir != "" {
		e.shotTo(t, dir, "count-on-face")
	}
}
