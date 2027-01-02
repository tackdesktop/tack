package ui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"image"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/aloud"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/theme"
	"github.com/some-du6e/clack/internal/ui/theme/pixeltest"
)

// Somebody who clicks, types and scrolls anywhere, for as long as it is told to, looking for
// what nobody wrote a test for: an error that closes the app, a frame that takes long, a text
// that isn't translated, a dialog Escape doesn't close. It opens links and files and turns
// microphones on, so it is for a machine nobody is at:
//
//	TACK_MONKEY=20m TACK_MONKEY_SEED=7 TACK_MONKEY_DIR=/tmp/monkey go test ./internal/ui -run '^TestTackMonkey$' -timeout 0
//
// With TACK_MONKEY_ALOUD=1 a screen reader is at work: what it is told is looked at too.
// With TACK_MONKEY_WINDOWS=1 conversations open in windows of their own, and it goes from one
// to another. With TACK_MONKEY_TWO=1 a Slack workspace is beside Teams, and they trade places at any moment.
//
// A round has its own window and seed: TACK_MONKEY_SEED=<the round's> TACK_MONKEY=1s does it
// again. What was found is in found.json, with pictures, and what was done in steps.txt.
func TestTackMonkey(t *testing.T) {
	all, err := time.ParseDuration(os.Getenv("TACK_MONKEY"))
	if err != nil {
		t.Skip("TACK_MONKEY not set")
	}
	dir := os.Getenv("TACK_MONKEY_DIR")
	if dir == "" {
		dir = t.TempDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed, _ := strconv.ParseUint(os.Getenv("TACK_MONKEY_SEED"), 10, 64)
	f, err := os.Create(filepath.Join(dir, "steps.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	found := &finds{dir: dir, of: map[string]*find{}}
	for end := time.Now().Add(all); time.Now().Before(end); seed++ {
		t.Run(fmt.Sprint("seed", seed), func(t *testing.T) {
			m := &monkey{t: t, rnd: rand.New(rand.NewPCG(seed, 1)), seed: seed, steps: bufio.NewWriter(f), found: found}
			m.round()
		})
	}
	found.write(t)
}

// find is one thing that was found, how many times, and how to see it again.
type find struct {
	Times int
	Seed  uint64
	Step  int
	After []string // what was done just before the first time
	More  string   `json:",omitempty"`
	Worst int64    `json:",omitempty"` // milliseconds
}

type finds struct {
	dir string
	of  map[string]*find
}

func (f *finds) write(t *testing.T) {
	raw, _ := json.MarshalIndent(f.of, "", " ")
	if err := os.WriteFile(filepath.Join(f.dir, "found.json"), raw, 0o644); err != nil {
		t.Error(err)
	}
	for _, what := range slices.Sorted(maps.Keys(f.of)) {
		at := f.of[what]
		t.Logf("%s: %d times, first with seed %d at step %d, after %s", what, at.Times, at.Seed, at.Step, strings.Join(at.After, "; "))
		if strings.HasPrefix(what, "panic") {
			t.Error(at.More)
		}
	}
}

const (
	monkeySteps = 400
	monkeySlow  = 400 * time.Millisecond
	monkeyLast  = 8 // steps told with a find
)

type monkey struct {
	t      *testing.T
	e      *perfEnv
	s      *demo.Session
	rnd    *rand.Rand
	seed   uint64
	step   int
	last   []string
	steps  *bufio.Writer
	found  *finds
	drawn  map[string]bool
	told   map[string]bool // texts already looked at
	chans  []string
	two    *tradingPlaces
	was    *side // in front as the last step was taken
	since  int   // steps with it in front
	listed bool  // the list of the workspaces may have been open at the last look
	wins   *monkeyWindows
}

func (m *monkey) round() {
	t := m.t
	lang := "pt-BR"
	size := monkeySizes[m.rnd.IntN(len(monkeySizes))]
	m.drawn, m.told = map[string]bool{}, map[string]bool{}
	var e *perfEnv
	if os.Getenv("TACK_MONKEY_TWO") != "" {
		m.two = newTradingPlaces(t, size)
		e, m.s, m.was = m.two.perfEnv, m.two.demo, m.two.sides[0]
		m.chans = m.two.chans()
	} else {
		var ids map[string]string
		e, m.s, ids = tackWindow(t, lang, size, 1)
		m.chans = slices.Sorted(maps.Values(ids))
	}
	m.e = e
	e.setDark(m.rnd.IntN(2) == 0)
	name := AppName
	SetAppName("Tack")
	i18n.SetBrand("Tack")
	theme.DrawHook = func(s string) { m.drawn[strings.TrimSpace(s)] = true }
	defer func() {
		SetAppName(name)
		theme.DrawHook = nil
		_ = m.steps.Flush()
		if r := recover(); r != nil {
			stack := string(debug.Stack())
			m.find("panic: "+fmt.Sprint(r)+" at "+firstOfOurs(stack), stack, 0)
			m.found.write(t)
		}
	}()
	if os.Getenv("TACK_MONKEY_ALOUD") != "" {
		aloud.Set(true)
		aloud.Nameless = true
		defer func() { aloud.Set(false); aloud.Nameless = false }()
	}
	if os.Getenv("TACK_MONKEY_WINDOWS") != "" {
		m.wins = takeMonkeyWindows(m)
		defer m.wins.end()
	}
	e.openChannel(m.chans[m.rnd.IntN(len(m.chans))])
	e.settle(time.Second)
	before := runtime.NumGoroutine()
	for m.step = 1; m.step <= monkeySteps; m.step++ {
		m.does()
		m.looks()
		if m.two != nil && !e.untilSoft(20*time.Second, func() bool { return e.a.Core() != nil }) || m.two == nil && e.a.Core() == nil { // it signed out
			m.did("signed out")
			break
		}
		if m.step%50 == 0 {
			m.closesAll()
			_ = m.steps.Flush()
		}
	}
	e.settle(2 * time.Second)
	if n := runtime.NumGoroutine(); n > before+150 {
		m.find("goroutines left behind", fmt.Sprintf("%d, from %d", n, before), 0)
	}
}

// firstOfOurs is the first function of ours in a stack.
func firstOfOurs(stack string) string {
	_, after, _ := strings.Cut(stack, "panic(")
	for _, l := range strings.Split(after, "\n") {
		if strings.Contains(l, "/internal/") && strings.Contains(l, ".go:") {
			return filepath.Base(strings.Fields(strings.TrimSpace(l))[0])
		}
	}
	return "?"
}

func (m *monkey) find(what, more string, ms int64) {
	f := m.found.of[what]
	if f == nil {
		f = &find{Seed: m.seed, Step: m.step, After: slices.Clone(m.last), More: more}
		m.found.of[what] = f
		if len(m.found.of) <= 150 && !strings.HasPrefix(what, "panic") {
			m.e.shotTo(m.t, m.found.dir, fmt.Sprintf("%03d", len(m.found.of)))
			f.More = strings.TrimSpace(fmt.Sprintf("picture %03d %s", len(m.found.of), more))
		}
	}
	f.Times++
	f.Worst = max(f.Worst, ms)
}

// did notes a step before it is taken.
func (m *monkey) did(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	if m.last = append(m.last, s); len(m.last) > monkeyLast {
		m.last = m.last[1:]
	}
	fmt.Fprintf(m.steps, "%d.%d %s\n", m.seed, m.step, s)
}

// target is something that can be clicked, and what it says.
type target struct {
	at   image.Rectangle
	says string
}

// places are where the window says something can be clicked.
func (m *monkey) places() []target { return placesIn(&m.e.r, m.e.size) }

func placesIn(r *input.Router, size image.Point) (out []target) {
	var says func(n input.SemanticNode) string
	says = func(n input.SemanticNode) string {
		if s := strings.TrimSpace(n.Desc.Label + " " + n.Desc.Description); s != "" {
			return s
		}
		for _, c := range n.Children {
			if s := says(c); s != "" {
				return s
			}
		}
		return ""
	}
	window := image.Rectangle{Max: size}
	for _, n := range r.AppendSemantics(nil) {
		at := n.Desc.Bounds.Intersect(window)
		if n.Desc.Gestures&input.ClickGesture != 0 && !n.Desc.Disabled && !at.Empty() && at.Dx()*at.Dy() < size.X*size.Y/3 {
			out = append(out, target{at, says(n)})
		}
	}
	return out
}

// point is somewhere to click: three times in four on something, each kind of thing as
// often as another, whatever room it takes.
func (m *monkey) point() (image.Point, string) { return m.pointAmong(m.places(), m.e.size) }

func (m *monkey) pointAmong(ps []target, size image.Point) (image.Point, string) {
	if len(ps) > 0 && m.rnd.IntN(4) > 0 {
		p := ps[m.rnd.IntN(len(ps))]
		return p.at.Min.Add(image.Pt(m.rnd.IntN(p.at.Dx()), m.rnd.IntN(p.at.Dy()))), p.says
	}
	return image.Pt(m.rnd.IntN(size.X), m.rnd.IntN(size.Y)), ""
}

var (
	monkeyWords = []string{"olá, tudo bem?", "ação é já", ":tada:", "@", "@an", "#", "#eng", "/", "/st", "`código`", "*forte*", "- item", "> citação", "https://example.com/a", "```", "1. um", "👍", "x", " ", "\n", "\x1b", "\x1b[31merro\x1b[0m", "\x1f\x1d", "uma frase bem mais comprida, que passa da largura do campo e precisa de outra linha para caber inteira na tela de quem escreve", ":", ":fes"}
	monkeyKeys  = []key.Name{key.NameReturn, key.NameReturn, key.NameEscape, key.NameEscape, key.NameTab, key.NameTab, key.NameUpArrow, key.NameDownArrow, key.NameLeftArrow, key.NameRightArrow, key.NameDeleteBackward, key.NameDeleteForward, key.NameHome, key.NameEnd, key.NamePageUp, key.NamePageDown, key.NameSpace}
	monkeyMods  = "KGFBIUNTASJLEDZXCV1234567890,./[]"
	monkeySizes = []image.Point{{1440, 900}, {1200, 800}, {1000, 680}, {820, 600}}
	monkeyPages = []Route{"activity", "later", "files", "directories", "drafts", "threads", "dms", "huddles", "calendar", "search"}
)

func (m *monkey) does() {
	e := m.e
	if m.wins != nil && m.wins.does() {
		return
	}
	if m.two != nil {
		switch m.rnd.IntN(40) {
		case 0, 1:
			m.trades()
			return
		case 2, 3:
			m.hears()
			return
		}
	}
	switch n := m.rnd.IntN(100); {
	case n < 42:
		p, what := m.point()
		m.did("click %v %q", p, what)
		e.click(p)
	case n < 52:
		p, what := m.point()
		m.did("right click %v %q", p, what)
		pt := f32.Pt(float32(p.X), float32(p.Y))
		e.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pt},
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: pt},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pt})
	case n < 60:
		p, what := m.point()
		m.did("over %v %q", p, what)
		e.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y))})
		m.frames(300 * time.Millisecond)
	case n < 68:
		p, _ := m.point()
		dy := float32(m.rnd.IntN(3000) - 1500)
		m.did("scroll %v %v", p, dy)
		e.scroll(p, dy)
	case n < 80:
		w := monkeyWords[m.rnd.IntN(len(monkeyWords))]
		m.did("type %q", w)
		e.typeText(w)
	case n < 90:
		k := monkeyKeys[m.rnd.IntN(len(monkeyKeys))]
		mods := []key.Modifiers{0, 0, 0, key.ModShift, key.ModShortcut}[m.rnd.IntN(5)]
		m.did("key %v%s", mods, k)
		e.key(k, mods)
	case n < 94:
		k := key.Name(monkeyMods[m.rnd.IntN(len(monkeyMods)):][:1])
		mods := key.ModShortcut
		if m.rnd.IntN(3) == 0 {
			mods |= key.ModShift
		}
		m.did("key %v%s", mods, k)
		e.key(k, mods)
	case n < 95:
		m.turns()
	case n < 96:
		p := monkeyPages[m.rnd.IntN(len(monkeyPages))]
		m.did("page %s", p)
		e.a.Navigate(string(p))
	case n < 98:
		m.arrives()
	case n < 99:
		m.attaches()
	default:
		a, _ := m.point()
		b, _ := m.point()
		m.did("drag %v to %v", a, b)
		at := func(k pointer.Kind, p image.Point, b pointer.Buttons) {
			e.r.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: b, Position: f32.Pt(float32(p.X), float32(p.Y))})
			m.frame()
		}
		at(pointer.Move, a, 0)
		at(pointer.Press, a, pointer.ButtonPrimary)
		at(pointer.Move, a.Add(b).Div(2), pointer.ButtonPrimary)
		at(pointer.Move, b, pointer.ButtonPrimary)
		at(pointer.Release, b, 0)
	}
	for range 3 {
		m.frame()
	}
	if m.rnd.IntN(3) == 0 {
		m.frames(time.Duration(m.rnd.IntN(400)) * time.Millisecond)
	}
}

// attaches puts a file or a table in the field of the conversation that is open, or in the
// edit of a message there.
func (m *monkey) attaches() {
	var in *composer.Composer
	for _, cv := range m.e.a.convos {
		if b, ok := cv.comp.(composerBox); ok && cv == m.e.a.convos[m.e.a.router.Current().Channel()+"/"] {
			in = b.Composer
		}
		if l, ok := cv.list.(interface{ EditComposer() *composer.Composer }); ok && l.EditComposer() != nil {
			in = l.EditComposer()
		}
	}
	if in == nil {
		return
	}
	switch m.rnd.IntN(4) {
	case 0:
		m.did("attach a picture")
		in.AttachFile("tela.png", sendSynthPNG(m.t, 120, 80))
	case 1:
		m.did("attach a video")
		in.AttachFile("tela.mp4", []byte("a video"))
	case 2:
		m.did("paste a table")
		in.PasteText("Serviço\tErros\npedidos\t12\nbusca\t0")
	default:
		m.did("attach a document")
		in.AttachFile("plano.pdf", []byte("%PDF-1.4"))
	}
}

// turns changes how the window is: its size, its colours, what is beside.
func (m *monkey) turns() {
	a := m.e.a
	switch m.rnd.IntN(4) {
	case 0:
		m.e.size = monkeySizes[m.rnd.IntN(len(monkeySizes))]
		m.did("the window is %v", m.e.size)
		if m.e.gpu != nil { // what it is drawn in has a size too
			if w, err := pixeltest.NewWindow(m.e.size.X, m.e.size.Y); err == nil {
				m.e.gpu.Release()
				m.e.gpu = w
			}
		}
	case 1:
		m.did("dark: %v", !a.th.Dark)
		a.ToggleDark()
	case 2:
		ch := m.chans[m.rnd.IntN(len(m.chans))]
		m.did("%s beside", ch)
		a.OpenSplit("c/" + ch)
	case 3:
		m.did("nothing beside")
		a.CloseSplit()
	}
}

// trades asks for the other workspace, whatever is going on.
func (m *monkey) trades() {
	f := m.two.front()
	if f == nil {
		return
	}
	to := m.two.sides[0]
	if f == to {
		to = m.two.sides[1]
	}
	m.did("the other workspace, %s", to.creds.Team)
	m.e.a.requestSwitch(WorkspaceKey(to.core))
	for range 1 + m.rnd.IntN(6) {
		m.frame()
	}
}

// hears is somebody writing in Slack's, in front or not.
func (m *monkey) hears() {
	s := m.two.sides[1]
	ids, us := s.fs.ChannelIDs(), s.core.S.UserIDs()
	if len(ids) == 0 || len(us) == 0 {
		return
	}
	ch, w := ids[m.rnd.IntN(len(ids))], monkeyWords[m.rnd.IntN(len(monkeyWords))]
	m.did("a message in Slack's %s: %q", ch, w)
	_, ev := s.fs.PostQuiet(ch, us[m.rnd.IntN(len(us))], w)
	s.fs.Push(ev)
}

// turned reports whether the last step is of two workspaces, one going and the other coming.
func (m *monkey) turned() bool {
	if m.two == nil {
		return false
	}
	f := m.two.front()
	if f == nil || f != m.was || !m.two.settled() {
		if f != nil {
			m.was, m.chans = f, m.two.chans()
		}
		m.since = 0
		return true
	}
	m.since++
	return m.since < 4
}

// arrives is what others do meanwhile, in Teams.
func (m *monkey) arrives() {
	svc := m.e.a.Core()
	if m.two != nil {
		svc = m.two.sides[0].core
	}
	if svc == nil {
		return
	}
	ids := m.chans
	if m.two != nil {
		ids = m.two.sides[0].chans()
	}
	ch := ids[m.rnd.IntN(len(ids))]
	us := svc.S.UserIDs()
	if len(us) == 0 {
		return
	}
	u := us[m.rnd.IntN(len(us))]
	w := monkeyWords[m.rnd.IntN(len(monkeyWords))]
	m.did("a message of %s in %s: %q", u, ch, w)
	msg := slack.Message{User: u, Text: w}
	switch m.rnd.IntN(8) {
	case 0, 1: // one that can be edited, with files
		msg.User = demo.SelfID
		for i := range m.rnd.IntN(3) + 1 {
			id := "F0MONKEY" + strconv.Itoa(m.step) + "N" + strconv.Itoa(i)
			msg.Files = append(msg.Files, slack.File{ID: id, Name: id + ".pdf", Title: id + ".pdf", Mimetype: "application/pdf", Filetype: "pdf", PrettyType: "PDF", Mode: "hosted", URLPrivate: m.s.FS.URL + "x/" + id, Size: 2048})
		}
	case 2:
		said, _ := json.Marshal(w)
		cell := `{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":` + string(said) + `}]}]}`
		row := `[` + strings.Repeat(cell+",", m.rnd.IntN(8)) + cell + `]`
		msg.Blocks = json.RawMessage(`[{"type":"table","rows":[` + strings.Repeat(row+",", m.rnd.IntN(14)) + row + `]}]`)
	}
	if tl := svc.S.Timeline(ch); tl != nil && len(tl.Msgs) > 0 && strings.HasPrefix(ch, "C") && m.rnd.IntN(2) == 0 {
		msg.ThreadTS = tl.Msgs[m.rnd.IntN(len(tl.Msgs))].TS
	}
	ts := m.s.World.Receive(ch, msg)
	switch m.rnd.IntN(4) {
	case 0:
		m.s.World.ReceiveReaction(u, ch, ts, "tada", true)
	case 1:
		m.s.World.Change(ch, ts, func(x *slack.Message) { x.Text += " (editada)" })
	case 2:
		m.s.World.ReceiveTyping(u, ch, "")
	}
}

func (m *monkey) frame() {
	began := time.Now()
	m.e.frame()
	if took := time.Since(began) - m.e.raster; took > monkeySlow {
		m.find("slow frame on "+string(m.e.a.router.Current().Page()), "", took.Milliseconds())
	}
	if m.wins != nil {
		m.wins.frame()
	}
}

func (m *monkey) frames(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		m.frame()
	}
}

var unfilled = regexp.MustCompile(`\{[a-zA-Z_]+\}|%!|<nil>|\bNaN\b|\bundefined\b|\[object`)

// switching is whether the list of the workspaces, which has the unread of each, may be open.
func (m *monkey) switching() bool {
	return m.e.a.workspaceSwitcherOpen() || slices.ContainsFunc(m.e.a.overlays, func(o Overlay) bool {
		_, ok := o.(*popups.Menu)
		return ok && !o.Dismissed()
	})
}

// hearing looks at what a screen reader is told of the window.
func (m *monkey) hearing() {
	if m.wins != nil {
		m.wins.hearing()
	}
	since := time.Now()
	all := aloud.Read(&m.e.r, m.e.size)
	took := time.Since(since)
	if took > 30*time.Millisecond {
		m.find("aloud: slow", fmt.Sprintf("%d things in %v", len(all), took), took.Milliseconds())
	}
	where := "a dialog or a menu"
	if len(m.e.a.overlays) == 0 {
		where = string(m.e.a.router.Current())
		if strings.HasPrefix(where, "c/") {
			where = "a conversation"
		}
	}
	if len(all) == 0 {
		m.find("aloud: nothing, in "+where, "", 0)
	}
	if len(m.e.a.overlays) == 0 {
		for what, at := range misplaced(all, m.e.size, where == "a conversation") {
			m.find("placed: "+what+", in "+where, at, 0)
		}
	}
	seen := map[aloud.Item]bool{}
	for _, it := range all {
		holds := func(f aloud.Item) bool { return f.Kind == aloud.Field && f.At.In(it.At) && f.At != it.At }
		if it.Name == "" && it.At.Dx() > 14 && !slices.ContainsFunc(all, holds) { // not a scrollbar, nor the box of a field
			m.find(fmt.Sprintf("aloud: no words for %dx%d, in %s", it.At.Dx(), it.At.Dy(), where), fmt.Sprint(it.At), 0)
		}
		if seen[it] {
			m.find(fmt.Sprintf("aloud: twice %q, in %s", it.Name, where), fmt.Sprint(it.At), 0)
		}
		seen[it] = true
	}
}

// looks reads what was drawn.
func (m *monkey) looks() {
	if aloud.On() {
		m.hearing()
	}
	listed := m.listed // also while it closes
	m.listed = m.two != nil && m.switching()
	if m.turned() {
		clear(m.drawn)
		return
	}
	if m.two != nil {
		if m.e.a.inCall() == nil && !listed && !m.listed { // which are of any of them
			for _, s := range m.two.strangers(slices.Collect(maps.Keys(m.drawn))) {
				m.find("of the other workspace: "+s, "", 0)
			}
		}
		if m.was != m.two.sides[0] { // in its own language
			clear(m.drawn)
			return
		}
	}
	for s := range m.drawn {
		if m.told[s] {
			delete(m.drawn, s)
		}
		m.told[s] = true
	}
	// the search's own word, and a language by its own name
	delete(m.drawn, "from:")
	delete(m.drawn, "English (US)")
	for _, s := range stillEnglish(m.t, "pt-BR", m.drawn) {
		m.find("English: "+s, "", 0)
	}
	for s := range m.drawn {
		if unfilled.MatchString(s) {
			m.find("unfilled: "+s, "", 0)
		}
	}
	clear(m.drawn)
}

// closesAll has every dialog and menu closed by Escape.
func (m *monkey) closesAll() {
	m.did("Escape, until nothing is open")
	for range 12 {
		m.e.key(key.NameEscape, 0)
		m.frames(60 * time.Millisecond)
		if !m.e.a.overlayOpen() {
			break
		}
	}
	if !m.e.a.overlayOpen() {
		return
	}
	var open []string
	for _, o := range m.e.a.overlays {
		what := fmt.Sprintf("%T", o)
		if peeking(o) {
			what += " under the pointer"
		}
		if r, ok := o.(interface{ Rect() image.Rectangle }); ok {
			what += " at " + r.Rect().String()
		}
		open = append(open, what)
	}
	m.find("Escape doesn't close "+strings.Join(open, ", "), "", 0)
	for _, o := range slices.Clone(m.e.a.overlays) {
		if d, ok := o.(interface{ Dismiss() }); ok {
			d.Dismiss()
		}
	}
	m.frames(60 * time.Millisecond)
}
