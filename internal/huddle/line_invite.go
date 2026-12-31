package huddle

import (
	"context"
	"errors"
	"net/url"
)

// InviteLine is a Line that can ring more people into its call.
type InviteLine interface {
	// Invites reports whether this call takes more people.
	Invites() bool
	// Invite rings them, and returns once they are being rung. Whose tile says
	// that they were invited comes as in Slack, with the room's next event.
	Invite(ctx context.Context, users []string) error
}

// CanInvite reports whether more people can be rung into the huddle.
func (s *Session) CanInvite() bool {
	if s.line == nil {
		return s.o.Client != nil
	}
	l, ok := s.line.(InviteLine)
	return ok && l.Invites()
}

// Invite is Slack's inviteMembers: everyone is rung, whoever fails.
func (s *Session) Invite(ctx context.Context, users []string) error {
	if s.line != nil {
		l, ok := s.line.(InviteLine)
		if !ok || !l.Invites() {
			return errNotCarried
		}
		return l.Invite(ctx, users)
	}
	if s.o.Client == nil {
		return errors.New("huddle: no Slack client")
	}
	var failed []error
	for _, u := range users {
		var out struct {
			OK bool `json:"ok"`
		}
		if err := s.o.Client.Call(ctx, "rooms.notifyMember", url.Values{"channel_id": {s.join.Channel}, "user_id": {u}}, &out); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}
