package ui

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// Who can't answer now is said over the message field, and what they answer meanwhile on
// their card and in their profile.
func TestTackAway(t *testing.T) {
	dir := os.Getenv("AWAY_SHOTS_DIR")
	e, s, _ := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	a := e.a
	who, dms, group := map[string]string{}, map[string]string{}, ""
	for _, id := range a.Core().S.ConvIDs() {
		c, ok := a.Core().Conv(id)
		switch {
		case ok && c.Kind == "im" && c.User != "":
			if u, ok := a.Core().User(c.User); ok {
				who[u.Name], dms[u.Name] = u.ID, id
			}
		case ok && c.Kind == "mpim" && len(c.Members) >= 3:
			for _, m := range c.Members {
				if u, ok := a.Core().User(m); ok {
					who[u.Name] = m
				}
			}
			if len(c.Members) == 4 {
				group = id
			}
		}
	}
	ana, bruno, elisa := who["Ana Modelo"], who["Bruno Amostra"], who["Elisa Rascunho"]
	if ana == "" || bruno == "" || elisa == "" || group == "" {
		t.Fatalf("the people: %v, the group %q", who, group)
	}
	all := func() string {
		s := strings.Join(strings.Fields(strings.Join(e.drawnFrame(), " ")), " ")
		return strings.ReplaceAll(s, " .", ".")
	}
	shows := func(what string, want string, not ...string) {
		t.Helper()
		got := ""
		defer func() {
			if t.Failed() {
				t.Log(got)
			}
		}()
		e.until(what, 10*time.Second, func() bool {
			got = all()
			for _, w := range not {
				if strings.Contains(got, w) {
					return false
				}
			}
			return strings.Contains(got, want)
		})
		if dir != "" {
			e.settle(300 * time.Millisecond)
			e.shotTo(t, dir, strings.ReplaceAll(what, " ", "-"))
		}
	}
	day := time.Now().AddDate(0, 0, 9)
	back := time.Date(day.Year(), day.Month(), day.Day(), 9, 0, 0, 0, time.Local)
	until := popups.ReturnDate(back, time.Now())
	away := demo.StatusLine{Text: "Fora do escritório", Emoji: ":no_entry:", Until: back, Away: true,
		Reply: "De férias até o dia " + back.Format("2") + ".\nPara o que for urgente, fale com Bruno Amostra. " + strings.Repeat("O resto eu respondo na volta. ", 30)}
	busy := demo.StatusLine{Text: "Não incomodar", Emoji: ":no_entry:", Paused: true}

	e.openChannel(dms["Ana Modelo"])
	shows("somebody who is here", "Ana Modelo", "fora do escritório", "pausadas")
	s.World.SetPresence(ana, "away", away)
	shows("somebody away", "Ana Modelo está fora do escritório até "+until+" e talvez só responda quando voltar. Ver mais")
	busy.Away, busy.Until = true, back
	s.World.SetPresence(ana, "active", busy)
	shows("somebody who paused", "Ana Modelo está com as notificações pausadas", "fora do escritório até")
	s.World.SetPresence(elisa, "away", demo.StatusLine{Paused: true})
	e.until("their rows", 10*time.Second, func() bool {
		e.frame()
		n := 0
		for _, c := range []string{ana, bruno, elisa} {
			if a.Core().MemberInDND(c, time.Now()) {
				n++
			}
		}
		return n == 2
	})
	if dir != "" {
		e.shotTo(t, dir, "paused-in-the-sidebar")
	}
	s.World.SetPresence(elisa, "active", demo.StatusLine{})
	s.World.SetPresence(ana, "away", away)
	shows("not anymore", "fora do escritório até", "pausadas")

	// their profile, by the link, and the whole reply
	link := e.channelComposer(dms["Ana Modelo"]).PeopleLink()
	r := a.convos[dms["Ana Modelo"]+"/"].compRect
	at, ok := e.scanHover(link, r.Min.Add(image.Pt(0, 21)), image.Pt(r.Max.X, r.Min.Y+21))
	if !ok {
		t.Fatal("the link can't be reached")
	}
	e.click(at)
	shows("their profile", "Fora do escritório até "+until)
	a.ShowOverlay(popups.NewProfileCard(a, image.Pt(420, 180), ana))
	shows("their card", "Mensagem Huddle VIP Ana Modelo Produto Fora do escritório até "+until)
	a.closeOverlays()

	e.openChannel(group)
	shows("one of a group", "Ana Modelo está fora do escritório.")
	s.World.SetPresence(bruno, "away", away)
	shows("two of a group", "estão fora do escritório.")
	s.World.SetPresence(elisa, "away", away)
	shows("three of a group", "e mais 1 pessoa estão fora do escritório.")
	s.World.SetPresence(bruno, "active", demo.StatusLine{})
	s.World.SetPresence(elisa, "active", demo.StatusLine{})
	s.World.SetPresence(ana, "active", demo.StatusLine{})
	shows("everybody back", "App da loja", "fora do escritório")
}
