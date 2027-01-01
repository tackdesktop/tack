package teams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// A private channel has people of its own, out of those of its team, and its
// owners are who changes them: Slack's Channel Managers. The newer channels
// are kept by one service and the older ones by another, as Channel.Substrate
// says.

// A person's role in a channel, as both services number it.
const (
	roleUnknown = 0 // Teams' list didn't say
	roleMember  = 1
	roleOwner   = 2
)

// The codes a refusal is told to the app with, besides Slack's own.
const (
	RefusedLastOwner  = "last_manager"    // a channel keeps an owner
	RefusedLastPerson = "last_person"     // and somebody in it
	RefusedNotInTeam  = "not_in_team"     // the team comes first
	RefusedGuest      = "guest_forbidden" // a guest, or someone of another company
	RefusedFull       = "too_many_people" // in the channel
	RefusedOwners     = "too_many_owners" // of the channel
	refusedRights     = "restricted_action"
	refusedBusy       = "ratelimited"
	refusedOther      = "service_error" // who knows: trying again may do
)

// teamsCodes are the services' own names for them.
var teamsCodes = map[string]string{
	"OperationDeniedAsMemberIsLastAdminInChannel":                             RefusedLastOwner,
	"OperationDeniedAsMemberIsLastAdminInTeam":                                RefusedLastOwner,
	"RemoveFromTeamFailedAsUserIsLastOwnerOfPrivateChannel":                   RefusedLastOwner,
	"OperationDeniedLastMemberRemovalFromOwnerlessPrivateChannelNotSupported": RefusedLastPerson,
	"OperationDeniedAsMemberIsLastMemberInTeam":                               RefusedLastPerson,
	"UserNotFoundInSkypeTeam":                                                 RefusedNotInTeam,
	"UserNotFound":                                                            RefusedNotInTeam,
	"UserNotExist":                                                            RefusedNotInTeam,
	"UserNotFoundInTeamRoster":                                                RefusedNotInTeam,
	"ExternalAndGuestsForbidden":                                              RefusedGuest,
	"MemberForbidden":                                                         RefusedGuest,
	"MemberInviteeBlocked":                                                    RefusedGuest,
	"CurrentInviteeForbidden":                                                 RefusedGuest,
	"ParentTeamAddingGuestsForbidden":                                         RefusedGuest,
	"ExternallyAuthenticatedUserForbidden":                                    RefusedGuest,
	"GuestRestrictionViolation":                                               RefusedGuest,
	"ChannelMembersExceedLimit":                                               RefusedFull,
	"MaximumTeamMembersLimitReached":                                          RefusedFull,
	"ChannelOwnersExceedLimit":                                                RefusedOwners,
	"MaximumTeamOwnersLimitReached":                                           RefusedOwners,
	"GroupOwnersLimitExceeded":                                                RefusedOwners,
	"MemberIsNotAdminToPerformOperation":                                      refusedRights,
	"Forbidden":                                                               refusedRights,
	"AccessDenied":                                                            refusedRights,
	"CurrentUserForbidden":                                                    refusedRights,
	"Request_ThrottledTemporarily":                                            refusedBusy,
	"RequestThrottled":                                                        refusedBusy,
}

// whyRefused is err with what the app is told of it.
func whyRefused(err error) error {
	if err == nil || errors.As(err, new(*demo.Refusal)) { // it says why already
		return err
	}
	return &demo.Refusal{Code: codeOf(err), Err: err}
}

func codeOf(err error) string {
	var said teamsNo
	switch {
	case errors.As(err, &said) && teamsCodes[said.code] != "":
		return teamsCodes[said.code]
	case isStatus(err, http.StatusForbidden) || errors.Is(err, errNotAllowed):
		return refusedRights
	case isStatus(err, http.StatusTooManyRequests):
		return refusedBusy
	}
	return refusedOther
}

// private is a private channel of a team's, whose people are its own.
func (b *Bridge) private(ch string) (channelInfo, Team, bool) {
	c, t, ok := b.channel(ch)
	return c, t, ok && c.Private && !c.Shared
}

// runs reports whether the viewer is an owner of a private channel. Where the
// list of channels didn't say, who owns it is asked for.
func (b *Bridge) runs(ch string) bool {
	c, _, ok := b.private(ch)
	if !ok || b.remote == nil {
		return false
	}
	if c.Role == roleUnknown {
		b.managers(ch)
		c, _, _ = b.channel(ch)
	}
	return c.Role == roleOwner
}

// learnRole keeps the viewer's role in a private channel, from who owns it.
func (b *Bridge) learnRole(ch string, owners []string) {
	role := roleMember
	if slices.Contains(owners, b.tenant.Self) {
		role = roleOwner
	}
	c, _, ok := b.private(ch)
	if !ok || c.Role == role {
		return
	}
	b.setChannel(ch, func(c *channelInfo) { c.Role = role })
	if c.Role != roleUnknown || role == roleOwner { // what was said before is no longer so
		b.rightsChanged(ch)
	}
}

// refused is what the app is told of err, a change of ch's people. Where it is
// that the viewer may not, their role may have changed elsewhere: it is asked again.
func (b *Bridge) refused(ch string, err error) error {
	err = whyRefused(logged(err))
	var r *demo.Refusal
	if errors.As(err, &r) && r.Code == refusedRights {
		go b.managers(ch)
	}
	return err
}

// OnRights has to told of the channels where what the viewer may do changed.
func (b *Bridge) OnRights(to func(ch string)) {
	b.umu.Lock()
	defer b.umu.Unlock()
	b.onRights = to
}

func (b *Bridge) rightsChanged(ch string) {
	b.umu.RLock()
	to := b.onRights
	b.umu.RUnlock()
	if to != nil {
		to(ch)
	}
}

// fabricID is how the newer service names a group or a person of the tenant.
func (r *Remote) fabricID(id string) string {
	if strings.HasPrefix(id, "OID:") {
		return id
	}
	return "OID:" + id + "@" + r.me.Tenant
}

// channelAt is where a channel is managed, by the service that keeps it: older
// and newer are what of it, each with its service's name.
func (r *Remote) channelAt(t Team, c Channel, older, newer string) (target, aud string) {
	if c.Substrate != "" {
		return r.fabric + "/templates/api/teams/" + t.Group + "/channels/" + url.QueryEscape(r.fabricID(c.Substrate)) + newer + "?forceSync=false", audTemplates
	}
	return r.mt + "/beta/teams/" + url.PathEscape(t.ID) + "/channels/" + url.PathEscape(c.ID) + older, audSpaces
}

// channelPeople is where a private channel's people are changed: mri's place
// among them, or all of them when it is "".
func (r *Remote) channelPeople(t Team, c Channel, mri string) (target, aud string) {
	if mri == "" {
		return r.channelAt(t, c, "/members", "/users")
	}
	return r.channelAt(t, c, "/members/"+url.PathEscape(mri), "/users/"+url.QueryEscape(r.fabricID(strings.TrimPrefix(mri, "8:orgid:"))))
}

// fabricUsers is the body of the newer service.
func (r *Remote) fabricUsers(mris []string, role int) obj {
	var users []obj
	for _, m := range mris {
		users = append(users, obj{"id": r.fabricID(strings.TrimPrefix(m, "8:orgid:")), "role": role})
	}
	return obj{"users": users}
}

// peopleAnswer is what either service says of each person in a success.
type peopleAnswer struct {
	Value struct {
		Users []struct {
			Result any    `json:"resultCode"`
			Error  string `json:"errorType"`
			Who    struct {
				MRI string `json:"mri"`
			} `json:"value"`
		} `json:"updatedUsers"`
	} `json:"value"`
	Each []struct {
		ID     string `json:"id"`
		Status any    `json:"status"` // an HTTP one
		Code   string `json:"statusSubCode"`
	} `json:"multipleStatus"`
}

// refused are the people of asked that didn't come in, with why.
func (a peopleAnswer) refused(asked []string) map[string]string {
	out := map[string]string{}
	note := func(who, code string) {
		if code == alreadyThere {
			return
		}
		for _, m := range asked {
			if who == m || who != "" && strings.Contains(who, strings.TrimPrefix(m, "8:orgid:")) {
				out[m] = code
				return
			}
		}
		for _, m := range asked { // it didn't say who: nobody is told they are in
			out[m] = code
		}
	}
	for _, u := range a.Value.Users {
		if u.Result == "Error" || u.Result == float64(2) {
			note(u.Who.MRI, u.Error)
		}
	}
	for _, u := range a.Each {
		status := fmt.Sprint(u.Status)
		if strings.HasPrefix(status, "2") || u.Status == nil && u.Code == "" {
			continue
		}
		note(u.ID, u.Code)
	}
	return out
}

// addToChannel makes people of the team members of a private channel. Those
// that Teams doesn't take are in the Refusal it answers with.
func (b *Bridge) addToChannel(ch string, users []string) error {
	c, t, ok := b.private(ch)
	if !ok {
		return logged(errNotHere)
	}
	if !b.runs(ch) {
		return whyRefused(logged(errNotAllowed))
	}
	byMRI, mris := map[string]string{}, []string{}
	var came, left []string
	var why error
	several := false // reasons: none is said of all
	no := func(id string, err error) {
		left = append(left, id)
		several = several || why != nil && codeOf(why) != codeOf(err)
		why = err
	}
	for _, id := range users {
		u, ok := b.person(id)
		if !ok || !strings.HasPrefix(u.MRI, "8:orgid:") {
			no(id, teamsNo{"adicionar ao canal", "MemberForbidden"})
			continue
		}
		byMRI[u.MRI] = id
		mris = append(mris, u.MRI)
	}
	ctx, cancel := b.writing()
	defer cancel()
	target, aud := b.remote.channelPeople(t, c.Channel, "")
	parts := slices.Collect(slices.Chunk(mris, addMost))
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		method, body := http.MethodPut, obj{}
		if c.Substrate != "" {
			method, body = http.MethodPost, b.remote.fabricUsers(part, roleMember)
		} else {
			var value []obj
			for _, m := range part {
				value = append(value, obj{"mri": m, "role": roleMember})
			}
			body["value"] = value
		}
		raw, err := b.remote.manage(ctx, "adicionar ao canal", method, aud, target, body)
		if code := refusalCode(err); code == alreadyThere && len(part) == 1 {
			raw, err = nil, nil
		} else if err != nil {
			if len(part) > 1 && (code == alreadyThere || teamsCodes[code] == RefusedNotInTeam || teamsCodes[code] == RefusedGuest) {
				parts = append(parts, slices.Collect(slices.Chunk(part, (len(part)+1)/2))...) // it is of some, and it doesn't say who
				continue
			}
			for _, m := range part {
				no(byMRI[m], err)
			}
			continue
		}
		var said peopleAnswer
		_ = json.Unmarshal(raw, &said) // nothing to say is a success
		out := said.refused(part)
		for _, m := range part {
			if code, refused := out[m]; refused {
				no(byMRI[m], teamsNo{"adicionar ao canal", code})
			} else {
				came = append(came, byMRI[m])
			}
		}
	}
	b.regroup(ch, came, "")
	if why == nil {
		return nil
	}
	err := b.refused(ch, why)
	var r *demo.Refusal
	if errors.As(err, &r) {
		if r.Failed = left; several {
			r.Code = refusedOther
		}
	}
	return err
}

// takeOut removes somebody from a private channel, the viewer too.
func (b *Bridge) takeOut(ch, mri, what string) error {
	c, t, ok := b.private(ch)
	if !ok {
		return logged(errNotHere)
	}
	if mri != b.tenant.Self && !b.runs(ch) {
		return whyRefused(logged(errNotAllowed))
	}
	ctx, cancel := b.writing()
	defer cancel()
	target, aud := b.remote.channelPeople(t, c.Channel, mri)
	raw, err := b.remote.manage(ctx, what, http.MethodDelete, aud, target, nil)
	if err == nil {
		var said peopleAnswer
		_ = json.Unmarshal(raw, &said)
		if code, refused := said.refused([]string{mri})[mri]; refused {
			err = teamsNo{what, code}
		}
	}
	if teamsCodes[refusalCode(err)] == RefusedNotInTeam {
		if !b.stillIn(ctx, c.ID, mri) { // an earlier try did it, and its answer was lost
			return nil
		}
		err = errStillIn // that they aren't in it is no reason to tell
	}
	if err == nil {
		return nil
	}
	return b.refused(ch, err)
}

var errStillIn = errors.New("teams: disse que a pessoa não está no canal, e a lista")

// stillIn reports whether mri may be in conv still. Teams doesn't list its people
// to who is out of it.
func (b *Bridge) stillIn(ctx context.Context, conv, mri string) bool {
	in, err := b.remote.members(ctx, conv)
	if err != nil {
		return mri != b.tenant.Self || !isStatus(err, http.StatusForbidden) && !isStatus(err, http.StatusNotFound)
	}
	return slices.Contains(in, mri)
}

// Quit takes the viewer out of a private channel, for good: an owner has to
// bring them back. It does nothing, and says so, for a channel that is only
// shown or hidden.
func (b *Bridge) Quit(ch string) (bool, error) {
	if _, _, ok := b.private(ch); !ok || b.remote == nil {
		return false, nil
	}
	if err := b.takeOut(ch, b.tenant.Self, "sair do canal"); err != nil {
		return true, err
	}
	b.forget(ch)
	return true, nil
}

// forget drops a channel the viewer is no longer in, or that is gone. Teams'
// list may have it for a while yet: it doesn't bring it back.
func (b *Bridge) forget(ch string) {
	b.umu.Lock()
	defer b.umu.Unlock()
	c, ok := b.chans[ch]
	if !ok {
		return
	}
	delete(b.chans, ch)
	t := &b.tenant.Teams[c.team]
	t.Channels = slices.DeleteFunc(slices.Clone(t.Channels), func(x Channel) bool { return x.ID == c.ID })
	if b.dropped == nil {
		b.dropped = map[string]time.Time{}
	}
	b.dropped[c.ID] = time.Now()
}

// goneFor is how long Teams' list may still have what forget dropped.
const goneFor = 5 * time.Minute

// backByNow reports whether what forget dropped may be listed because somebody
// brought the viewer back. It is, until the list comes (applyTeams).
func (b *Bridge) backByNow() bool {
	b.umu.RLock()
	defer b.umu.RUnlock()
	for _, at := range b.dropped {
		if time.Since(at) >= goneFor {
			return true
		}
	}
	return false
}

// SetManager makes somebody of a private channel one of its owners, or one of
// its people again.
func (b *Bridge) SetManager(ch, user string, on bool) error {
	c, t, ok := b.private(ch)
	u, known := b.person(user)
	if !ok || !known {
		return logged(errNotHere)
	}
	if !b.runs(ch) {
		return whyRefused(logged(errNotAllowed))
	}
	role, name := roleMember, "User"
	if on {
		role, name = roleOwner, "Admin"
	}
	target, aud := b.remote.channelPeople(t, c.Channel, u.MRI)
	body := obj{"mri": u.MRI, "role": name}
	if c.Substrate != "" {
		target, aud = b.remote.channelPeople(t, c.Channel, "")
		body = b.remote.fabricUsers([]string{u.MRI}, role)
	}
	ctx, cancel := b.writing()
	defer cancel()
	raw, err := b.remote.manage(ctx, "gerente do canal", http.MethodPatch, aud, target, body)
	if err == nil {
		var said peopleAnswer
		_ = json.Unmarshal(raw, &said)
		if code, refused := said.refused([]string{u.MRI})[u.MRI]; refused {
			err = teamsNo{"gerente do canal", code}
		}
	}
	if err != nil {
		return b.refused(ch, err)
	}
	if u.MRI == b.tenant.Self { // what the viewer may do there went with it
		b.setChannel(ch, func(c *channelInfo) { c.Role = role })
		b.rightsChanged(ch)
	}
	return nil
}

// teamsNo is an answer with a reason in it, which may come as a success.
type teamsNo struct{ what, code string }

func (r teamsNo) Error() string { return "Teams recusou: " + r.what + " (" + r.code + ")" }

func refusalCode(err error) string {
	var r teamsNo
	errors.As(err, &r)
	return r.code
}

// refusedWith is err, an HTTP status, with the reason its body has.
type refusedWith struct {
	statusError
	why teamsNo
}

func (e refusedWith) Error() string   { return e.statusError.Error() + " (" + e.why.code + ")" }
func (e refusedWith) Unwrap() []error { return []error{e.statusError, e.why} }

// reason is a service's name for what went wrong, never what somebody wrote.
var reason = regexp.MustCompile(`^[A-Za-z][A-Za-z_]{3,90}$`)

// withReason adds to a status the reason in the answer's body.
func withReason(st statusError, body json.RawMessage) error {
	type coded struct {
		Code any `json:"errorCode"`
	}
	var said struct {
		coded
		Errors []coded `json:"errors"`
	}
	if code := saidOfTags(body); code != "" {
		return refusedWith{st, teamsNo{st.what, code}}
	}
	if emojiFull.Match(body) {
		return refusedWith{st, teamsNo{st.what, emojiTooMany}}
	}
	if json.Unmarshal(body, &said) != nil {
		return st
	}
	for _, c := range append(said.Errors, said.coded) { // the inner one says more
		if code, _ := c.Code.(string); reason.MatchString(code) {
			return refusedWith{st, teamsNo{st.what, code}}
		}
	}
	return st
}

var (
	membersPath = regexp.MustCompile(`^/api/mt/[A-Za-z0-9/-]+/beta/teams/([^/]+)/channels/([^/]+)/members(?:/([^/]+))?$`)
	usersPath   = regexp.MustCompile(`^/fabric/[a-z0-9-]+/templates/api/teams/[0-9a-fA-F-]{36}/channels/OID%3A[0-9a-fA-F-]{36}%40[0-9a-fA-F-]{36}/users(/OID%3A[0-9a-fA-F-]{36}%40[0-9a-fA-F-]{36})?$`)
	personMRI   = regexp.MustCompile(`^8:orgid:[A-Za-z0-9-]+$`)
)

// allowedPeople is the rule for changing who is in a channel.
func allowedPeople(method string, u *url.URL) bool {
	whole := method == http.MethodPut
	one := method == http.MethodPatch || method == http.MethodDelete
	path := u.EscapedPath()
	if m := membersPath.FindStringSubmatch(path); m != nil {
		for _, conv := range m[1:3] {
			if c, err := url.PathUnescape(conv); err != nil || !threadConv.MatchString(c) {
				return false
			}
		}
		who, err := url.PathUnescape(m[3])
		return u.RawQuery == "" && err == nil && (who == "" && whole || personMRI.MatchString(who) && one)
	}
	if m := usersPath.FindStringSubmatch(path); m != nil {
		return u.RawQuery == "forceSync=false" && (m[1] == "" && (method == http.MethodPost || method == http.MethodPatch) || m[1] != "" && method == http.MethodDelete)
	}
	return false
}

// keepRoles carries over the roles Teams' list doesn't have, and lists the
// channels where the viewer's changed.
func keepRoles(old, now map[string]channelInfo) (changed []string) {
	for id, c := range now {
		was, known := old[id]
		if !known {
			continue
		}
		if c.Role == roleUnknown && was.Role != roleUnknown {
			c.Role = was.Role
			now[id] = c
		}
		if c.Role != was.Role {
			changed = append(changed, id)
		}
	}
	return changed
}
