package ui

import (
	"cmp"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/i18n"
)

// An app whose workspace isn't Slack's: its texts carry the app's name, and
// its help and release notes are its own.

func (a *App) brandFor(c *core.App) {
	if c.NotSlack {
		i18n.SetBrand(AppName)
	} else {
		i18n.SetBrand("")
	}
}

// ownHelp is where help is when the open workspace isn't Slack's ("": Slack's
// own articles).
var ownHelp string

func helpURL(slacks string) string {
	if i18n.Brand() != "" && ownHelp != "" {
		return ownHelp
	}
	return slacks
}

func (a *App) releasesURL() string { return cmp.Or(a.opts.ReleasesURL, releasesPage) }

// Service is what the service behind such a workspace shows in Preferences.
type Service interface {
	// Connected is whether what happens there arrives at once, and since
	// when it does or doesn't, in words.
	Connected() (ok bool, detail string)
	// Clear deletes the messages kept on this computer.
	Clear() error
	// Reminder is how many minutes before a meeting it is told: -1 as the
	// meeting says, 0 never.
	Reminder() int
	SetReminder(minutes int)
}

func (p *prefsModal) serviceRows(f *prefsForm) {
	s := p.a.opts.Service
	c := p.a.Core()
	if s == nil || c == nil || !c.NotSlack {
		return
	}
	f.subheading(quickText("Connection", "Conexão"))
	ok, detail := s.Connected()
	state := quickText("Connected", "Conectado")
	if !ok {
		state = quickText("Not connected", "Sem conexão")
	}
	f.para(state + ". " + detail)
	f.hr()
	f.subheading(quickText("Meeting reminders", "Lembretes de reunião"))
	names := []struct {
		m    int
		name string
	}{{-1, quickText("As set in each meeting", "Como cada reunião pede")}, {0, quickText("Never", "Nunca")}, {1, quickText("1 minute before", "1 minuto antes")},
		{5, quickText("5 minutes before", "5 minutos antes")}, {10, quickText("10 minutes before", "10 minutos antes")}, {15, quickText("15 minutes before", "15 minutos antes")}}
	now, label := s.Reminder(), names[0].name
	var items []MenuItem
	for _, n := range names {
		if n.m == now {
			label = n.name
		}
		items = append(items, MenuItem{Label: n.name, Radio: true, Checked: n.m == now, Do: func() { s.SetReminder(n.m); p.a.Invalidate() }})
	}
	f.selectBox("meeting_reminder", "", label, true, items)
	if k := p.a.opts.Keeping; k != nil && k.On() {
		f.hr()
		f.button("clear_kept", quickText("Delete the messages kept on this computer", "Apagar as mensagens guardadas neste computador"), true, func() {
			go func() {
				err := s.Clear()
				p.a.Post(func() {
					if err != nil {
						p.a.Toast(quickText("Couldn’t delete them", "Não deu para apagar"))
						return
					}
					p.a.Toast(quickText("Deleted. New ones are kept from now on.", "Apagadas. As novas voltam a ser guardadas."))
				})
			}()
		})
	}
}

// ---- microphone and speakers ----

// useAudioDevices opens calls on the devices picked before.
func (a *App) useAudioDevices() {
	if a.opts.Service == nil {
		return
	}
	huddle.SelectAudioDevices(a.prefs.Microphone, a.prefs.Speaker)
	huddle.OnSelectAudio = func() { a.Post(a.keepAudioDevices) }
}

// keepAudioDevices stores the pick, made here or in a call's menu.
func (a *App) keepAudioDevices() {
	mic, out := huddle.SelectedAudioDevices()
	if mic != a.prefs.Microphone || out != a.prefs.Speaker {
		a.prefs.Microphone, a.prefs.Speaker = mic, out
		a.savePrefsSoon()
	}
}

func (p *prefsModal) audioDevices(f *prefsForm) {
	mic, out := huddle.SelectedAudioDevices()
	box := func(key, label, sel string, capture bool, pick func(id string)) {
		value := "Default"
		items := []MenuItem{{Label: "Default", Radio: true, Checked: sel == "", Do: func() { pick("") }}}
		for _, d := range p.devices(capture) {
			if d.ID == sel {
				value = d.Name
			}
			items = append(items, MenuItem{Label: d.Name, Radio: true, Checked: d.ID == sel, Do: func() { pick(d.ID) }})
		}
		f.selectBox(key, label, value, true, items)
	}
	set := func(mic, out string, speakers bool) {
		huddle.SelectAudioDevices(mic, out)
		if p.a.hud != nil {
			if s := p.a.hud.Session(); s != nil {
				s.SwitchAudio(speakers, !speakers)
			}
		}
		p.a.Invalidate()
	}
	box("microphone", "Microphone", mic, true, func(id string) { set(id, out, false) })
	box("speaker", "Speaker", out, false, func(id string) { set(mic, id, true) })
}

// devices lists them once while Preferences is open: the system takes a
// moment to answer.
func (p *prefsModal) devices(capture bool) []huddle.AudioDevice {
	i := 0
	if capture {
		i = 1
	}
	if !p.audio[i].asked {
		p.audio[i].asked = true
		go func() {
			ds, _ := huddle.AudioDevices(capture)
			p.a.Post(func() { p.audio[i].list = ds; p.a.Invalidate() })
		}()
	}
	return p.audio[i].list
}
