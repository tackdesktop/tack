package ui

import (
	"context"
	"image"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/views"
)

// teamGroups are groups that are each in a team, as the bridge answers them.
type teamGroups struct {
	mu     sync.Mutex
	w      *demo.World
	groups []fakeslack.UsergroupFixture
	home   map[string]core.GroupHome
	refuse string
	forms  []string
	last   url.Values
}

func (g *teamGroups) put(id, name, about string, home core.GroupHome, users ...string) {
	g.home[id] = home
	g.groups = append(slices.DeleteFunc(g.groups, func(f fakeslack.UsergroupFixture) bool { return f.Group.ID == id }), fakeslack.UsergroupFixture{Members: users,
		Group: slack.Usergroup{ID: id, Name: name, Handle: strings.ToLower(name), Description: about, TeamID: demo.TeamID, UserCount: len(users)}})
	g.w.SetUsergroups(slices.Clone(g.groups))
}

func (g *teamGroups) answer(method string, f url.Values) (any, bool) {
	if !strings.HasPrefix(method, "usergroups.") && method != "subteams.validateName" || method == "usergroups.list" || method == "usergroups.search" || method == "usergroups.users.list" || method == "usergroups.membership" {
		return nil, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if method == "subteams.validateName" {
		return map[string]any{"ok": true}, true
	}
	g.forms = append(g.forms, method+" "+f.Get("place")+" "+f.Get("usergroup")+" "+f.Get("name")+" "+f.Get("users"))
	g.last = f
	if g.refuse != "" {
		return map[string]any{"ok": false, "error": g.refuse}, true
	}
	id, users := f.Get("usergroup"), strings.Split(f.Get("users"), ",")
	i := slices.IndexFunc(g.groups, func(x fakeslack.UsergroupFixture) bool { return x.Group.ID == id })
	switch method {
	case "usergroups.create":
		id = "SNOVO"
		g.put(id, f.Get("name"), f.Get("description"), core.GroupHome{Place: core.GroupPlace{ID: f.Get("place"), Name: map[string]string{"t1": "Engenharia", "t2": "Vendas"}[f.Get("place")]}, ID: "tag-novo", May: true}, users...)
	case "usergroups.update":
		was := g.groups[i].Group
		if f.Has("name") {
			was.Name = f.Get("name")
		}
		if f.Has("description") {
			was.Description = f.Get("description")
		}
		g.put(id, was.Name, was.Description, g.home[id], g.groups[i].Members...)
	case "usergroups.users.update":
		g.put(id, g.groups[i].Group.Name, g.groups[i].Group.Description, g.home[id], users...)
	case "usergroups.disable", "usergroups.enable":
		all := slices.Clone(g.groups)
		all[i].Group.DateDelete = 0
		if method == "usergroups.disable" {
			all[i].Group.DateDelete = time.Now().Unix()
		}
		g.groups = all
		g.w.SetUsergroups(slices.Clone(all))
	}
	for _, x := range g.groups {
		if x.Group.ID == id {
			return map[string]any{"ok": true, "usergroup": map[string]any{"id": id, "name": x.Group.Name, "handle": x.Group.Handle, "description": x.Group.Description,
				"team_id": demo.TeamID, "user_count": len(x.Members), "users": x.Members, "date_delete": x.Group.DateDelete}}, true
		}
	}
	return map[string]any{"ok": false, "error": "no_such_subteam"}, true
}

// Groups of Teams are a team's: they are made in one, have its people only, and have none of
// what only Slack's have.
func TestTackGroups(t *testing.T) {
	dir := os.Getenv("GROUPS_SHOTS_DIR")
	e, s, _ := tackWindow(t, "pt-BR", image.Pt(1280, 820), 1)
	a, svc := e.a, e.a.Core()
	who := map[string]string{}
	for _, id := range svc.S.ConvIDs() {
		if c, ok := svc.Conv(id); ok && c.Kind == "im" {
			if u, ok := svc.User(c.User); ok && !u.IsBot {
				who[u.Name] = u.ID
			}
		}
	}
	ana, bruno := who["Ana Modelo"], who["Bruno Amostra"]
	if ana == "" || bruno == "" {
		t.Fatalf("the people: %v", who)
	}
	eng, ven := core.GroupPlace{ID: "t1", Name: "Engenharia"}, core.GroupPlace{ID: "t2", Name: "Vendas"}
	g := &teamGroups{w: s.World, home: map[string]core.GroupHome{}}
	g.put("SPLANTAO", "Plantão", "Quem atende hoje", core.GroupHome{Place: eng, ID: "tag-plantao", May: true}, demo.SelfID, ana)
	g.put("SCAMPO", "Campo", "", core.GroupHome{Place: core.GroupPlace{ID: "t3", Name: "Diretoria"}, ID: "tag-campo"}, bruno)
	svc.GroupsIn = core.Groups{
		Places: func() []core.GroupPlace { return []core.GroupPlace{eng, ven} },
		Home: func(id string) (core.GroupHome, bool) {
			g.mu.Lock()
			defer g.mu.Unlock()
			h, ok := g.home[id]
			return h, ok
		},
		People: func(_ context.Context, place string) ([]string, bool, error) {
			return map[string][]string{"t1": {demo.SelfID, ana, bruno}, "t2": {demo.SelfID, bruno}}[place], true, nil
		},
	}
	s.FS.SetHook(g.answer)

	all := func() string { return strings.Join(strings.Fields(strings.Join(e.drawnFrame(), " ")), " ") }
	shows := func(what string, want []string, not ...string) {
		t.Helper()
		got := ""
		defer func() {
			if t.Failed() {
				t.Log(got)
			}
		}()
		e.until(what, 15*time.Second, func() bool {
			got = all()
			return !slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(got, w) }) && !slices.ContainsFunc(not, func(w string) bool { return strings.Contains(got, w) })
		})
		if dir != "" {
			e.settle(300 * time.Millisecond)
			e.shotTo(t, dir, strings.ReplaceAll(what, " ", "-"))
		}
	}
	asked := func() string {
		g.mu.Lock()
		defer g.mu.Unlock()
		return g.forms[len(g.forms)-1]
	}
	a.Navigate("directories")
	e.settle(300 * time.Millisecond)
	d, _ := a.views[Route("directories")].(*views.Directories)
	if d == nil {
		t.Fatalf("the directory is %T", a.views[Route("directories")])
	}
	d.ShowTab(2)
	shows("the directory", []string{"Plantão", "2 membros", "Engenharia", "Quem atende hoje", "Campo", "Diretoria", "Criar grupo de usuários"})

	// make one
	d.CreateUserGroup()
	dialog := func() *popups.UserGroupEditModal {
		for _, o := range a.overlays {
			if m, ok := o.(*popups.UserGroupEditModal); ok && !m.Dismissed() {
				return m
			}
		}
		return nil
	}
	m := dialog()
	if m == nil {
		t.Fatal("no dialog")
	}
	m.SetName(strings.Repeat("x", 41))
	shows("a name that is too long", []string{"40 caracteres"})
	m.SetName("Vitrine")
	m.SetPurpose("Quem cuida da vitrine")
	shows("the first step", []string{"Nome", "Equipe", "Engenharia", "Propósito", "Só as pessoas desta equipe podem estar no grupo.", "Próximo"}, "Identificador", "40 caracteres", "Canais Group", "seção em")
	if m.SetPlace(1); !m.CanSave() {
		t.Error("it can't go on")
	}
	m.Save()
	shows("the second step", []string{"Adicionar membros", "Criar grupo"})
	m.Members().Type("modelo")
	e.settle(700 * time.Millisecond)
	if n := len(m.Members().Options()); n != 0 {
		t.Errorf("%d of another team are offered", n)
	}
	m.Members().Type("amostra")
	e.until("who is in the team", 10*time.Second, func() bool { e.frame(); return len(m.Members().Options()) == 1 })
	m.Members().Pick(m.Members().Options()[0])
	g.refuse = "too_many_groups"
	m.Save()
	shows("it is refused", []string{"Vendas não pode ter mais grupos"})
	if dialog() == nil {
		t.Fatal("what was written went with the refusal")
	}
	g.refuse = ""
	m.Save()
	shows("the new group", []string{"Grupo de usuários", "Vitrine", "Quem cuida da vitrine", "Grupo de Vendas", "Editar membros", "Editar detalhes", "Bruno Amostra"}, "Editar canais")
	if f := asked(); f != "usergroups.create t2  Vitrine "+bruno {
		t.Errorf("asked: %q", f)
	}

	shows("it is in the directory", []string{"Vitrine @vitrine 1 membro", "Campo @campo"})

	// one where the viewer may change nothing
	a.OpenUserGroup("SCAMPO")
	shows("somebody else's group", []string{"Campo", "Grupo de Diretoria", "Bruno Amostra"}, "Editar membros", "Editar detalhes")

	// change one
	a.OpenUserGroup("SPLANTAO")
	shows("a group", []string{"Plantão", "Grupo de Engenharia", "Editar membros", "Ana Modelo"})
	stored := func() core.UsergroupProfile { p, _ := svc.StoredUsergroupProfile("SPLANTAO"); return p }
	popups.OpenUserGroupEdit(a, stored(), "")
	shows("its details", []string{"Editar grupo de usuários", "tag-plantao"}, "Identificador")
	dialog().SetName("Plantão 2")
	dialog().Save()
	shows("its new name", []string{"Plantão 2 @plantão 2 2 membros"}, "Editar grupo de usuários")
	if g.last.Has("description") {
		t.Errorf("the purpose wasn't changed, and is sent: %v", g.last)
	}
	popups.OpenUserGroupMembers(a, stored().Usergroup)
	var people *popups.UserGroupMembersModal
	e.until("its people", 10*time.Second, func() bool {
		e.frame()
		for _, o := range a.overlays {
			if p, ok := o.(*popups.UserGroupMembersModal); ok && p.Loaded() {
				people = p
			}
		}
		return people != nil
	})
	people.Select().Remove(ana)
	g.refuse = "restricted_action"
	people.Save()
	shows("a change that is refused", []string{"Você não pode mudar os grupos de Engenharia"})
	g.refuse = ""
	people.Save()
	e.until("its people changed", 15*time.Second, func() bool {
		e.frame()
		return stored().UserCount == 1 && !slices.ContainsFunc(a.overlays, func(o Overlay) bool { p, ok := o.(*popups.UserGroupMembersModal); return ok && !p.Dismissed() })
	})
	if f := asked(); f != "usergroups.users.update  SPLANTAO  "+demo.SelfID {
		t.Errorf("asked: %q", f)
	}
	if shown := strings.Split(g.last.Get("shown"), ","); len(shown) != 2 || !slices.Contains(shown, ana) {
		t.Errorf("who was shown: %v", shown)
	}

	// deactivate it, and have it back
	click := func(what string) {
		t.Helper()
		var r image.Rectangle
		e.until(what, 10*time.Second, func() bool { e.frame(); r = a.secondary.view.(*popups.UserGroupView).Hit(what); return !r.Empty() })
		e.click(a.secondaryOrigin.Add(r.Min).Add(r.Size().Div(2)))
		e.frame()
	}
	click("options")
	shows("its menu", []string{"Copiar ID do grupo", "Desativar grupo"})
	e.press(key.NameUpArrow, 0)
	e.press(key.NameReturn, 0)
	shows("before it is deactivated", []string{"Desativar Plantão 2?", "Você só pode reativar o grupo por algum tempo."})
	e.press(key.NameReturn, 0)
	shows("deactivated", []string{"Grupo de usuários Plantão 2 (desativado)", "Ativar grupo"}, "Editar membros")
	if f := asked(); f != "usergroups.disable  SPLANTAO  " {
		t.Errorf("asked: %q", f)
	}
	click("enable")
	shows("back", []string{"Plantão 2", "Editar membros"}, "(desativado)")
}

// The list of @ says of which team a group is, has the one of this channel's team first when
// two have the same name, and knows of one that was made since.
func TestTackGroupMentions(t *testing.T) {
	dir := os.Getenv("GROUPS_SHOTS_DIR")
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1280, 820), 1)
	a, svc := e.a, e.a.Core()
	g := &teamGroups{w: s.World, home: map[string]core.GroupHome{}}
	svc.GroupsIn = core.Groups{Home: func(id string) (core.GroupHome, bool) {
		g.mu.Lock()
		defer g.mu.Unlock()
		h, ok := g.home[id]
		return h, ok
	}}
	in := func(team string) core.GroupHome { return core.GroupHome{Place: core.GroupPlace{ID: team, Name: team}} }
	g.put("SENG", "Plantão", "", in("Engenharia"), demo.SelfID)
	g.put("SVEN", "Plantão", "", in("Vendas"), demo.SelfID, "U2")
	for name, want := range map[string][]string{"vendas-geral": {"SVEN", "SENG"}, "engenharia-geral": {"SENG", "SVEN"}} {
		ch := ids[name]
		e.openChannel(ch)
		e.until(name, 20*time.Second, func() bool { return e.loadedMessages(ch) > 0 })
		e.settle(300 * time.Millisecond)
		e.click(image.Pt(800, 740))
		e.settle(200 * time.Millisecond)
		comp := a.convoFor(ch, "").comp.(composerBox).Composer
		groups := func() []string {
			return slices.DeleteFunc(comp.PopupIDs(), func(id string) bool { return !strings.HasPrefix(id, "S") })
		}
		e.typeText("@plan")
		e.until("the groups", 10*time.Second, func() bool { e.frame(); return slices.Equal(groups(), want) })
		if got := strings.Join(strings.Fields(strings.Join(e.drawnFrame(), " ")), " "); !strings.Contains(got, "(1 membro) Engenharia") || !strings.Contains(got, "(2 membros) Vendas") {
			t.Errorf("the list: %s", got)
		}
		if dir != "" {
			e.shotTo(t, dir, "mentions-in-"+name)
		}
		id := "SNEW" + strings.ToUpper(name[:3])
		g.put(id, "Planta", "", in("Vendas"), demo.SelfID)
		e.typeText("t")
		e.until("one that was made since", 10*time.Second, func() bool { e.frame(); return slices.Contains(groups(), id) })
		g.groups = slices.DeleteFunc(g.groups, func(f fakeslack.UsergroupFixture) bool { return f.Group.ID == id })
		s.World.SetUsergroups(slices.Clone(g.groups))
		for range "@plant" {
			e.key(key.NameDeleteBackward, 0)
		}
	}
}

// What is made of a name and words is in the language of the interface, as what is words only.
func TestTackJoinedPhrases(t *testing.T) {
	e, _, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	e.openChannel(ids["engenharia-geral"])
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(ids["engenharia-geral"]) > 0 })
	if got := e.a.windowTitle(); !strings.Contains(got, "(canal)") || strings.Contains(got, "new item") {
		t.Errorf("the window's title: %q", got)
	}
	e.a.Navigate("files")
	if got := e.a.windowTitle(); !strings.HasPrefix(got, i18n.L("Files")+" - ") || i18n.L("Files") == "Files" {
		t.Errorf("the title of a page: %q", got)
	}
	for src, want := range map[string]string{"In 20 minutes": "Em 20 minutos", "Copy member ID": "Copiar ID do membro", "In this DM": "Nesta DM", "Search results": "Resultados da busca"} {
		if got := i18n.L(src); got != want {
			t.Errorf("%q: %q", src, got)
		}
	}
}
