package ui

import (
	"cmp"
	"context"
	"log"
	"sync/atomic"

	"github.com/some-du6e/clack/internal/agenda"
	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/icons"
	"github.com/some-du6e/clack/internal/ui/openurl"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/views"
)

// An app whose workspace isn't Slack's: its texts carry the app's name, and
// its help and release notes are its own.

func (a *App) brandFor(c *core.App) {
	c.HasCalendar = c.NotSlack && a.opts.Agenda != nil
	icons.SetOwnMark(c.NotSlack)
	if c.NotSlack {
		i18n.SetBrand(AppName)
	} else {
		i18n.SetBrand("")
	}
}

// helpURL is where help is (openurl.Help).
func helpURL(slacks string) string { return openurl.Help(slacks) }

// calendarPage is the calendar's tab. What is done from there is told there:
// the calendar's conversation, which tells it too, may never be opened.
func (a *App) calendarPage() View {
	src := a.opts.Agenda
	if c := a.Core(); c == nil || !c.HasCalendar || src == nil {
		return nil
	}
	v := views.NewCalendar(a, src)
	a.calendar.page.Store(v)
	a.hearCalendar(src)
	return v
}

// huddlesPage is Slack's, with the calendar's next calls where there is one.
func (a *App) huddlesPage() View {
	v := views.NewHuddles(a)
	if c, src := a.Core(), a.opts.Agenda; c != nil && c.HasCalendar && src != nil {
		v.Upcoming(src)
		a.calendar.huddles.Store(v)
		a.hearCalendar(src)
	}
	return v
}

// calendarPages are who is told that the calendar changed: the last of each
// page made.
type calendarPages struct {
	page    atomic.Pointer[views.Calendar]
	huddles atomic.Pointer[views.Huddles]
	asked   bool // a form was opened from elsewhere, where its answer is told (UI goroutine)
}

// SchedulesHuddles is whether a huddle can be made for later in the service's
// calendar.
func (a *App) SchedulesHuddles() bool {
	c, src := a.Core(), a.opts.Agenda
	return c != nil && c.HasCalendar && src != nil && src.Writes()
}

// scheduleHuddle opens the calendar's form with who is in ch, and in a channel
// with its name for title, as Slack's.
func (a *App) scheduleHuddle(ch string) {
	c, src := a.Core(), a.opts.Agenda
	cv, ok := c.Conv(ch)
	if !ok {
		return
	}
	title, guests := "", cv.Members
	switch cv.Kind {
	case "im", "app":
		guests = []string{cv.User}
	case "mpim":
		title, _ = c.MpdmCustomName(ch)
	default: // who comes is for the viewer to say: it may be half the company
		title, guests = i18n.F("{name} huddle", "name", "#"+cv.Name), nil
	}
	a.hearCalendar(src)
	a.calendar.asked = true
	token := c.Interactive().ClientToken()
	go src.Huddle(token, title, guests)
}

func (a *App) hearCalendar(src agenda.Source) {
	src.OnChange(func(note string) {
		if v := a.calendar.page.Load(); v != nil {
			v.Changed()
		}
		if v := a.calendar.huddles.Load(); v != nil {
			v.CalendarChanged()
		}
		if note != "" {
			a.Post(func() {
				p := a.router.Current().Page()
				if p == "calendar" || p == "huddles" || a.calendar.asked {
					a.Toast(note)
				}
				a.calendar.asked = false
			})
		}
	})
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
	// CallLanguage is what is spoken in calls, for their captions.
	CallLanguage() string
	SetCallLanguage(l string)
	// MeetingsHere is whether a meeting's call opens in the app.
	MeetingsHere() bool
	// Document reads a file kept in the company's storage, by its link.
	Document(ctx context.Context, link string) ([]byte, error)
	SetMeetingsHere(on bool)
	// Claude is whether the conversation with the viewer's own Claude Code is
	// on, and the server for other agents. ServeAgents returns the command
	// that connects one; ClaudeConv is the conversation, "" while off.
	Claude() (on, server bool)
	SetClaude(on bool) error
	ServeAgents(on bool) (command string, err error)
	ClaudeConv() string
	// Brief is when, on working days, Claude tells what is unread and the
	// day's meetings: "09:00", or "" never.
	Brief() string
	SetBrief(at string)
	// AgentServers are the MCP servers of the viewer's Claude Code, and
	// whether Claude may use each here.
	AgentServers() []AgentServer
	SetAgentServer(name string, on bool) error
}

// AgentServer is one of those servers: Where is its address or program.
type AgentServer struct {
	Name, Where string
	On          bool
}

// callLanguages are those the system's transcription knows.
var callLanguages = [][2]string{{"pt-BR", "Português (Brasil)"}, {"en-US", "English (US)"}, {"en-GB", "English (UK)"}, {"es-ES", "Español (España)"}, {"es-MX", "Español (México)"},
	{"fr-FR", "Français"}, {"de-DE", "Deutsch"}, {"it-IT", "Italiano"}, {"ja-JP", "日本語"}, {"ko-KR", "한국어"}, {"zh-CN", "中文（简体）"}}

// agentRows are the settings of calls' captions, of Claude and of other agents.
func (p *prefsModal) agentRows(f *prefsForm, s Service) {
	f.subheading(quickText("Captions in huddles", "Legendas nos huddles"))
	f.para(quickText("Made on this computer, in the language spoken in the huddle. No sound leaves it. Tell the others when you turn them on.", "Feitas neste computador, no idioma falado no huddle. Nenhum som sai daqui. Avise as outras pessoas quando ligar."))
	now := s.CallLanguage()
	label := now
	var items []MenuItem
	for _, l := range callLanguages {
		if l[0] == now {
			label = l[1]
		}
		items = append(items, MenuItem{Label: l[1], Radio: true, Checked: l[0] == now, Do: func() { s.SetCallLanguage(l[0]); p.a.Invalidate() }})
	}
	f.selectBox("call_language", "", label, true, items)
	f.hr()
	f.subheading("Claude")
	on, server := s.Claude()
	told := func(err error, ok string) {
		p.a.Post(func() {
			switch {
			case err != nil:
				log.Printf("preferences: %v", err)
				p.a.Toast(quickText("That didn’t work. Try again.", "Não deu certo. Tente de novo."))
			case ok != "":
				p.a.Toast(ok)
			}
			p.a.Invalidate()
		})
	}
	f.option("claude", quickText("Show the conversation with Claude", "Mostrar a conversa com o Claude"),
		quickText("It uses the Claude Code and the account of this computer: it reads conversations and huddles to answer you, and only you send messages.", "Usa o Claude Code e a conta deste computador: ele lê conversas e huddles para responder a você, e só você envia mensagens."), on, false, func() {
			go func() { told(s.SetClaude(!on), "") }()
		})
	if on {
		f.para(quickText("Brief of the day: on working days, what you haven’t read and today’s meetings, in the conversation with Claude.", "Resumo do dia: nos dias úteis, o que você não leu e as reuniões de hoje, na conversa com o Claude."))
		at, label := s.Brief(), quickText("Never", "Nunca")
		times := []MenuItem{{Label: label, Radio: true, Checked: at == "", Do: func() { s.SetBrief(""); p.a.Invalidate() }}}
		for _, h := range []string{"07:00", "08:00", "09:00", "10:00", "11:00"} {
			if h == at {
				label = h
			}
			times = append(times, MenuItem{Label: h, Radio: true, Checked: h == at, Do: func() { s.SetBrief(h); p.a.Invalidate() }})
		}
		f.selectBox("claude_brief", "", label, true, times)
	}
	if servers := s.AgentServers(); on && len(servers) > 0 {
		f.para(quickText("Claude may also use these MCP servers of your Claude Code. It asks you before each use.", "O Claude também pode usar estes servidores MCP do seu Claude Code. Ele pergunta antes de cada uso."))
		for _, v := range servers {
			f.option("agent_server."+v.Name, v.Name, v.Where, v.On, false, func() {
				go func() { told(s.SetAgentServer(v.Name, !v.On), "") }()
			})
		}
	}
	f.option("agents_server", quickText("Let other agents on this computer use Tack (MCP)", "Deixar outros agentes deste computador usarem o Tack (MCP)"),
		quickText("Who has the command below can read your conversations while Tack is open.", "Quem tiver o comando abaixo consegue ler as suas conversas enquanto o Tack estiver aberto."), server, false, func() {
			go func() { _, err := s.ServeAgents(!server); told(err, "") }()
		})
	if server {
		f.button("agents_command", quickText("Copy the command for Claude Code", "Copiar o comando para o Claude Code"), true, func() {
			go func() {
				c, err := s.ServeAgents(true)
				if err == nil {
					p.a.Post(func() { p.a.clipboard = c })
				}
				told(err, quickText("Copied", "Copiado"))
			}()
		})
	}
	f.hr()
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
	f.hr()
	here := s.MeetingsHere()
	f.option("meetings_here", quickText("Join meetings in Tack (being tested)", "Entrar nas reuniões pelo Tack (em teste)"),
		quickText("With this off, a meeting opens in the Teams web window. So does one of people outside your conversations, always.", "Desligado, a reunião abre na janela do Teams web. A de gente fora das suas conversas sempre abre lá."), here, false, func() {
			s.SetMeetingsHere(!here)
			p.a.Invalidate()
		})
	f.hr()
	p.agentRows(f, s)
	if k := p.a.opts.Keeping; k != nil && k.On() {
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
	popups.Document = a.opts.Service.Document
	popups.ForgetPreviews()
	huddle.SelectAudioDevices(a.prefs.Microphone, a.prefs.Speaker)
	huddle.OnSelectAudio = func() { a.Post(a.keepAudioDevices) }
	huddle.SelectCamera(a.prefs.Camera)
	huddle.OnSelectCamera = func() {
		a.Post(func() {
			if id := huddle.SelectedCamera(); id != a.prefs.Camera {
				a.prefs.Camera = id
				a.savePrefsSoon()
			}
		})
	}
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
	p.cameraDevice(f)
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
		if s := p.a.inCall(); s != nil {
			s.SwitchAudio(speakers, !speakers)
		}
		p.a.Invalidate()
	}
	box("microphone", "Microphone", mic, true, func(id string) { set(id, out, false) })
	box("speaker", "Speaker", out, false, func(id string) { set(mic, id, true) })
}

// testHuddle starts a huddle in the viewer's own conversation, where the other
// side says back what it hears. This page stays open beside it: a device picked
// meanwhile is heard at once.
func (p *prefsModal) testHuddle(f *prefsForm, c *core.App) {
	f.y += f.gtx.Dp(8)
	f.button("test_huddle", "Start a test huddle", p.a.inCall() == nil, func() { p.a.huddlesOf(c).StartWith(c.Self().ID) })
	f.muted("Say something and hear it back, to check your microphone and speaker.", false)
}

// cameraDevice is the camera's box, where there is one to choose.
func (p *prefsModal) cameraDevice(f *prefsForm) {
	if !p.cameras.asked {
		p.cameras.asked = true
		go func() {
			ds := huddle.CameraDevices()
			p.a.Post(func() { p.cameras.list = ds; p.a.Invalidate() })
		}()
	}
	ds := p.cameras.list
	used := huddle.CameraInUse(ds)
	if used < 0 {
		return
	}
	var items []MenuItem
	for i, d := range ds {
		items = append(items, MenuItem{Label: d.Name, Radio: true, Checked: i == used, Do: func() {
			huddle.SelectCamera(d.ID)
			if s := p.a.inCall(); s != nil {
				s.SwitchCamera()
			}
			p.a.Invalidate()
		}})
	}
	f.selectBox("camera", "Camera", ds[used].Name, true, items)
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
