package demo

import "net/url"

// Calendar is a Remote with the viewer's calendar: Answer answers an
// invitation (accepted, declined or tentative) and shows it.
type Calendar interface {
	Answer(event, rsvp string) error
}

func (w *World) calendarAPI(method string, f url.Values) (out any, handled bool) {
	if method != "calendar.event.rsvp" && method != "calendar.event.copy" {
		return nil, false
	}
	c, _ := w.custom.Remote.(Calendar)
	if c == nil || w.custom.ReadOnly || method == "calendar.event.copy" {
		return failMap("restricted_action"), true
	}
	if c.Answer(f.Get("event_id"), f.Get("rsvp")) != nil {
		return failMap("fatal_error"), true
	}
	return okMap(), true
}
