package ui

import (
	"context"
	"image"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/popups"
	"github.com/some-du6e/clack/internal/ui/views"
)

// Who is in a private channel of a team, and who manages it, is changed by its
// owners in Slack's own dialogs, which say why when Teams says no.
func TestTackPrivateChannel(t *testing.T) {
	e, s, ids := tackWindow(t, "pt-BR", image.Pt(1200, 800), 1)
	c, ch := e.a.data.core, ids["incidentes"]
	if ch == "" {
		t.Fatalf("no private channel in %v", ids)
	}
	self := c.Self().ID
	var mu sync.Mutex
	owner, refuse := false, map[string]map[string]any{}
	var did []string
	no := func(code string, who ...string) map[string]any {
		var each []any
		for _, id := range who {
			each = append(each, map[string]any{"user": id, "error": code})
		}
		return map[string]any{"ok": false, "error": code, "errors": each}
	}
	c.TeamOf = func(string) (string, bool, bool) { mu.Lock(); defer mu.Unlock(); return "Engenharia", false, owner }
	s.World.Before(func(method string, f url.Values) (any, bool) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "edge/permissions/info":
			allowed := []string{"CAN_AT_CHANNEL"}
			if owner {
				allowed = append(allowed, core.PermInviteToChannel, core.PermAssignChannelManager, core.PermRemoveFromPrivateChannel)
			}
			return map[string]any{"ok": true, "allowed": allowed}, true
		case "admin.roles.entity.listAssignments":
			return map[string]any{"ok": true, "role_assignments": []any{map[string]any{"role_id": "Rl0A", "users": []string{self}}}}, true
		case "conversations.invite", "conversations.kick", "conversations.leave", "admin.roles.addMembers", "admin.roles.removeMembers":
			did = append(did, method+" "+f.Get("users")+f.Get("user")+f.Get("user_ids"))
			if out := refuse[method]; out != nil {
				return out, true
			}
			if method != "conversations.invite" {
				return map[string]any{"ok": true}, true
			}
		}
		return nil, false
	})
	set := func(f func()) { mu.Lock(); f(); mu.Unlock() }
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(did) == 0 {
			return ""
		}
		return did[len(did)-1]
	}
	words := func() string { return strings.Join(e.drawnFrame(), "|") }
	details := func(people int) *views.ChannelDetails {
		t.Helper()
		e.a.closeOverlays()
		e.openChannel(ch)
		e.a.OpenDetails(ch)
		e.settle(200 * time.Millisecond)
		d := topDetails(t, e)
		d.ShowTab("Members")
		e.until("the people and who manages them", 10*time.Second, func() bool {
			e.frame()
			return len(d.MembersShown()) == people && d.ManagersLoaded() && c.ChannelGrant(ch, "CAN_AT_CHANNEL")
		})
		return d
	}
	var in, out []core.User // the channel's people besides the viewer, and others
	members, _ := c.Conv(ch)
	d := details(3)
	for _, u := range c.KnownUsers() {
		switch {
		case u.IsBot || u.ID == self:
		case slices.Contains(d.MembersShown(), u.ID):
			in = append(in, u)
		default:
			out = append(out, u)
		}
	}
	if len(in) != 2 || len(out) < 2 || members.Kind != "private" {
		t.Fatalf("%d in it, %d out, %q", len(in), len(out), members.Kind)
	}

	// somebody who doesn't manage it is told who does, and can't try
	for _, id := range []string{in[0].ID, self} {
		if got := d.MemberRowMenuItems(id); len(got) != 0 {
			t.Errorf("without the right to, the menu of %s: %q", id, got)
		}
	}
	add := func(users ...core.User) *popups.AddPeopleModal {
		t.Helper()
		e.a.closeOverlays()
		e.settle(100 * time.Millisecond)
		d := views.NewChannelDetails(e.a, ch) // as the header's people do
		d.InviteOnOpen(nil)
		e.a.ShowOverlay(detailsOverlay{d: d, a: e.a})
		var m *popups.AddPeopleModal
		e.until("the dialog", 5*time.Second, func() bool {
			e.frame()
			var ok bool
			m, ok = topOverlay[*popups.AddPeopleModal](e.a)
			return ok
		})
		for _, u := range users {
			m.Pick(u)
		}
		e.settle(100 * time.Millisecond)
		return m
	}
	m := add(out[0])
	if got := words(); !strings.Contains(got, "Só um gerente do canal pode adicionar pessoas a ele.") {
		t.Errorf("not said: %s", got)
	}
	e.press(key.NameReturn, 0)
	m.Add()
	e.settle(200 * time.Millisecond)
	if got := last(); got != "" || m.Dismissed() {
		t.Errorf("asked for %q", got)
	}
	e.darkShot("private-channel-not-yours")

	set(func() { owner = true })
	c.ForgetGrants(ch)
	e.until("the new rights", 5*time.Second, func() bool { e.frame(); return c.ChannelGrant(ch, core.PermAssignChannelManager) })

	// the list says who can't be added and why, and Enter passes them over
	name := func(u core.User) string { return firstNonEmptyStr(u.DisplayName, u.RealName) }
	c.CantJoin = func(_ context.Context, _ string, ids []string) map[string]string {
		cant := map[string]string{}
		for _, id := range ids {
			switch {
			case slices.ContainsFunc(in, func(u core.User) bool { return u.ID == id }):
				cant[id] = "already_in_channel"
			case id == out[1].ID:
				cant[id] = "not_in_team"
			}
		}
		return cant
	}
	for _, c := range []struct {
		who  core.User
		says string
	}{{in[0], "Já está neste canal"}, {out[1], "Não está em Engenharia"}} {
		m = add()
		e.typeText(name(c.who))
		e.until("why not "+name(c.who), 5*time.Second, func() bool { e.frame(); return strings.Contains(words(), c.says) })
		e.darkShot("private-channel-cant-" + c.who.ID)
		e.press(key.NameReturn, 0)
		e.settle(50 * time.Millisecond)
		if slices.ContainsFunc(m.Picked(), func(u core.User) bool { return u.ID == c.who.ID }) {
			t.Errorf("%s was picked", name(c.who))
		}
	}
	m = add()
	e.typeText(name(out[0]))
	e.until("who can", 5*time.Second, func() bool { e.frame(); e.press(key.NameReturn, 0); return len(m.Picked()) == 1 })
	c.CantJoin = nil

	// one of two isn't in the team: the other came in, and the dialog keeps them
	set(func() { refuse["conversations.invite"] = no("not_in_team", out[1].ID) })
	m = add(out[0], out[1])
	if got := words(); !strings.Contains(got, "Só quem é de Engenharia pode estar neste canal.") {
		t.Errorf("not said: %s", got)
	}
	e.darkShot("private-channel-add")
	e.press(key.NameReturn, 0) // nothing to read first: Enter adds
	e.until("what Teams said", 5*time.Second, func() bool { e.frame(); return e.a.toast.text != "" })
	if got := e.a.toast.text; !strings.Contains(got, "não está em Engenharia") || !strings.HasPrefix(got, firstNonEmptyStr(out[1].DisplayName, out[1].RealName)) {
		t.Errorf("toast: %q", got)
	}
	if p := m.Picked(); m.Dismissed() || len(p) != 1 || p[0].ID != out[1].ID {
		t.Errorf("left to add: %v", p)
	}
	set(func() { delete(refuse, "conversations.invite") })
	m = add(out[0])
	m.Add()
	e.until("they are in", 5*time.Second, func() bool { e.frame(); return m.Dismissed() })

	// make one a manager, and stop being the only one
	d = details(4)
	if got, want := d.MemberRowMenuItems(in[0].ID), []string{"Tornar gerente do canal", "Remover do canal"}; !slices.Equal(got, want) {
		t.Fatalf("an owner's menu: %q, not %q", got, want)
	}
	set(func() { refuse["admin.roles.removeMembers"] = no("last_manager") })
	dlg := popups.OpenRemoveManagerModal(e.a, ch, self)
	e.settle(100 * time.Millisecond)
	dlg.Go.Do()
	e.until("why not", 5*time.Second, func() bool { e.frame(); return dlg.Error() != "" })
	if got := dlg.Error(); got != "Um canal não pode ficar sem gerente. Torne outra pessoa gerente antes." {
		t.Errorf("the only manager: %q", got)
	}
	e.darkShot("private-channel-last-manager")
	e.a.closeOverlays()
	dlg = popups.OpenMakeChannelManagerModal(e.a, ch, in[0].ID)
	dlg.Go.Do()
	e.until("a manager", 5*time.Second, func() bool { e.frame(); return dlg.Dismissed() })
	if got := last(); got != "admin.roles.addMembers "+in[0].ID || !c.IsMemberChannelManager(ch, in[0].ID) {
		t.Errorf("made a manager: %q", got)
	}

	// remove one, refused and then not
	set(func() { refuse["conversations.kick"] = no("service_error") })
	gone := 0
	rm := popups.OpenRemoveMemberDialog(e.a, ch, in[1].ID, func() { gone++ })
	e.settle(100 * time.Millisecond)
	e.press(key.NameReturn, 0)
	e.until("it failed", 5*time.Second, func() bool { e.frame(); return rm.Error() != "" })
	set(func() { delete(refuse, "conversations.kick") })
	e.a.closeOverlays()
	e.settle(100 * time.Millisecond)
	rm = popups.OpenRemoveMemberDialog(e.a, ch, in[1].ID, func() { gone++ })
	e.settle(100 * time.Millisecond)
	e.press(key.NameReturn, 0)
	e.until("removed", 5*time.Second, func() bool { e.frame(); return rm.Dismissed() })
	if gone != 1 || last() != "conversations.kick "+in[1].ID {
		t.Errorf("removed %d times, asked %q", gone, last())
	}

	// leaving as its only manager
	set(func() { refuse["conversations.leave"] = no("last_manager") })
	popups.LeaveConversation(e.a, ch, false)
	e.settle(100 * time.Millisecond)
	e.press(key.NameReturn, 0) // Leave Channel, in the warning
	e.until("why not", 5*time.Second, func() bool { e.frame(); return strings.Contains(words(), "Um canal não pode ficar sem gerente.") })
	e.darkShot("private-channel-cant-leave")
	if got := words(); strings.Contains(got, "Tentar novamente") {
		t.Errorf("trying again is offered: %s", got)
	}
	if cv, _ := c.Conv(ch); !cv.Member {
		t.Error("left all the same")
	}
}
