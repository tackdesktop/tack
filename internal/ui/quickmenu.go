package ui

import (
	"cmp"
	"context"
	"log"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/menubar"
)

// The icon in the macOS menu bar and the Dock icon's menu: what is unread,
// your status and pausing notifications, without opening the window. Slack
// has neither; they are only in an app that asks for them (Options.QuickMenus).

// quickMost is how many conversations a menu lists.
const quickMost = 8

type quickKey struct {
	set, signedIn, icon, active, paused bool
	version                             uint64
	count                               int
	unread                              bool
	locale                              string
	team                                string
	standing                            string // the chosen availability
}

type quickMenus struct {
	last  quickKey
	shown bool // the icon
}

// The calls to the system (tests swap them).
var (
	quickStatus     = menubar.SetStatus
	quickHideStatus = menubar.HideStatus
	quickDock       = menubar.SetDock
	quickAnyOS      bool
)

// quickPrefChanged is syncQuickMenus for the preferences page, which the
// menus open: set here, or the two would initialize each other.
var quickPrefChanged func(*App)

func init() { quickPrefChanged = (*App).syncQuickMenus }

func quickText(en, pt string) string {
	if strings.HasPrefix(i18n.Locale(), "pt") {
		return pt
	}
	return en
}

// syncQuickMenus remakes both menus when what they show changed. UI
// goroutine; only comparisons otherwise.
func (a *App) syncQuickMenus() {
	if !a.opts.QuickMenus || a.inert || runtime.GOOS != "darwin" && !quickAnyOS {
		return
	}
	k := quickKey{set: true, signedIn: a.login == nil && a.data != nil, icon: !a.prefs.NoMenuBarIcon, locale: i18n.Locale()}
	du := a.desktopUnreads()
	k.count, k.unread = du.Count, du.HasUnreads
	if k.signedIn {
		k.version, k.active, k.team = uint64(a.data.m.version), a.data.m.SelfActive, a.teamName()
		if a.data.core != nil {
			k.paused = a.data.core.DNDHeld()
			if s := a.data.core.Standing; s != nil {
				k.standing = s().State
			}
		}
	}
	if k == a.quick.last {
		return
	}
	a.quick.last = k
	unread, state := a.quickUnread(k), a.quickState(k)
	quickDock(quickJoin(unread, state))
	if !k.icon {
		if a.quick.shown {
			a.quick.shown = false
			quickHideStatus()
		}
		return
	}
	a.quick.shown = true
	label := ""
	if k.count > 0 {
		label = strconv.Itoa(min(k.count, 99))
		if k.count > 99 {
			label += "+"
		}
	}
	end := []menubar.Entry{}
	if k.signedIn {
		end = append(end, menubar.Entry{Title: quickText("Preferences…", "Preferências…"), Do: func() { a.Raise(); a.Post(a.openPrefs) }})
	}
	end = append(end, menubar.Entry{Title: quickText("Quit ", "Encerrar o ") + AppName, Do: func() { a.QuitBecause("Quit in the menu bar icon's menu") }})
	quickStatus(label, AppName+": "+TrayTooltip(k.count, k.unread),
		quickJoin([]menubar.Entry{{Title: quickText("Open ", "Abrir o ") + AppName, Do: a.Raise}}, unread, state, end))
}

// quickJoin puts a line between the parts that have something.
func quickJoin(parts ...[]menubar.Entry) (out []menubar.Entry) {
	for _, p := range parts {
		if len(p) > 0 && len(out) > 0 {
			out = append(out, menubar.Entry{Sep: true})
		}
		out = append(out, p...)
	}
	return out
}

// quickUnread lists the unread conversations: mentions and direct messages
// first, the latest first.
func (a *App) quickUnread(k quickKey) []menubar.Entry {
	if !k.signedIn {
		return nil
	}
	var cs []*convInfo
	for _, c := range a.data.m.Convs {
		if (c.Unread || c.Mentions > 0) && !c.Muted && !c.Archived && !c.Preview {
			cs = append(cs, c)
		}
	}
	if len(cs) == 0 {
		return []menubar.Entry{{Title: quickText("No unread messages", "Nenhuma mensagem não lida"), Disabled: true}}
	}
	rank := func(c *convInfo) int {
		if c.Mentions > 0 || c.Kind == "im" || c.Kind == "mpim" {
			return 0
		}
		return 1
	}
	slices.SortFunc(cs, func(x, y *convInfo) int {
		return cmp.Or(cmp.Compare(rank(x), rank(y)), strings.Compare(y.Latest, x.Latest), strings.Compare(x.ID, y.ID))
	})
	out := []menubar.Entry{{Title: quickText("Unread", "Não lidas"), Header: true}}
	for i, c := range cs {
		if i == quickMost {
			n := len(cs) - quickMost
			out = append(out, menubar.Entry{Title: quickText(strconv.Itoa(n)+" more…", "Mais "+strconv.Itoa(n)+"…"), Do: a.Raise})
			break
		}
		name, id := c.displayName(), c.ID
		if c.Kind == "channel" || c.Kind == "private" {
			name = "# " + name
		}
		if r := []rune(name); len(r) > 48 {
			name = string(r[:47]) + "…"
		}
		if c.Mentions > 0 {
			name += " (" + strconv.Itoa(c.Mentions) + ")"
		}
		out = append(out, menubar.Entry{Title: name, Do: func() { a.Raise(); a.Post(func() { a.Navigate(id) }) }})
	}
	return out
}

// quickState is your presence and the notifications' pause.
func (a *App) quickState(k quickKey) []menubar.Entry {
	if !k.signedIn || a.data.core == nil {
		return nil
	}
	b := a.data
	presence := menubar.Entry{Title: quickText("Set yourself as away", "Ficar como ausente")}
	if !k.active {
		presence.Title = quickText("Set yourself as active", "Ficar como ativo")
	}
	presence.Do = func() { a.Post(func() { b.togglePresence(); a.syncQuickMenus(); a.Invalidate() }) }
	if c := b.core; c.Standing != nil {
		now := k.standing
		var sub []menubar.Entry
		set := func(state string) func() {
			return func() {
				if err := c.Stand(state, time.Time{}); err != nil {
					a.Post(func() { a.Toast(quickText("Couldn’t change your status", "Não deu para mudar o seu status")) })
				}
				time.Sleep(500 * time.Millisecond)
				a.Post(func() { a.syncQuickMenus(); a.Invalidate() })
			}
		}
		for _, s := range core.StandingStates {
			name := core.StandingName(s)
			if s == now {
				name = "✓ " + name
			}
			sub = append(sub, menubar.Entry{Title: name, Do: set(s)})
		}
		if now != "" {
			sub = append(sub, menubar.Entry{Title: quickText("Reset status", "Voltar ao automático"), Do: set("")})
		}
		presence = menubar.Entry{Title: quickText("Availability", "Disponibilidade"), Sub: sub}
	}
	pause := func(minutes func() int) func() {
		return func() {
			ctx, cancel := context.WithTimeout(b.ctx, 20*time.Second)
			defer cancel()
			end := b.core.EndPause
			if n := minutes(); n > 0 {
				end = func(ctx context.Context) error { return b.core.SetDND(ctx, n) }
			}
			if err := end(ctx); err != nil {
				log.Printf("ui: pausing notifications from the menu: %v", err)
				a.Post(func() { a.Toast(quickText("Couldn’t change notifications", "Não deu para mudar as notificações")) })
			}
			time.Sleep(500 * time.Millisecond) // the new state comes as an event
			a.Post(func() { a.syncQuickMenus(); a.Invalidate() })
		}
	}
	mins := func(n int) func() int { return func() int { return n } }
	if k.paused {
		return []menubar.Entry{presence, {Title: quickText("Resume notifications", "Retomar notificações"), Do: pause(mins(0))}}
	}
	return []menubar.Entry{presence, {Title: quickText("Pause notifications", "Pausar notificações"), Sub: []menubar.Entry{
		{Title: quickText("For 30 minutes", "Por 30 minutos"), Do: pause(mins(30))},
		{Title: quickText("For 1 hour", "Por 1 hora"), Do: pause(mins(60))},
		{Title: quickText("For 2 hours", "Por 2 horas"), Do: pause(mins(120))},
		{Title: quickText("Until tomorrow", "Até amanhã"), Do: pause(func() int { return minutesToTomorrow(time.Now()) })},
	}}}
}

// minutesToTomorrow is until 9:00 of the next day.
func minutesToTomorrow(now time.Time) int {
	y, m, d := now.Date()
	return int(time.Date(y, m, d+1, 9, 0, 0, 0, now.Location()).Sub(now).Minutes()) + 1
}
