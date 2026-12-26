package fakeslack

import (
	"sort"
	"strconv"
	"time"
)

// What a workspace over a real service (demo.Custom) does with drafts: it
// keeps them between runs, and brings the ones scheduled elsewhere.

// DraftOf is a copy of the live draft id.
func (s *Server) DraftOf(id string) (Draft, bool) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	d := s.drafts[id]
	if d == nil || d.IsDeleted || d.IsSent {
		return Draft{}, false
	}
	return *d, true
}

// KeptDrafts are the live drafts, oldest first.
func (s *Server) KeptDrafts() []Draft {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	var out []Draft
	for _, d := range s.drafts {
		if !d.IsDeleted && !d.IsSent {
			out = append(out, *d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DateCreated != out[j].DateCreated {
			return out[i].DateCreated < out[j].DateCreated
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// KeepDraft stores a draft under a new id and tells the client.
func (s *Server) KeepDraft(d Draft) string {
	now := time.Now()
	s.draftMu.Lock()
	d.ID = s.newID("Dr")
	if d.ClientMsgID == "" {
		d.ClientMsgID = d.ID + "-client"
	}
	if d.DateCreated == 0 {
		d.DateCreated = now.Unix()
	}
	if d.LastUpdatedTS == "" {
		d.LastUpdatedTS = strconv.FormatInt(now.UnixMilli(), 10)
	}
	if d.FileIDs == nil {
		d.FileIDs = []string{}
	}
	s.drafts[d.ID] = &d
	obj := s.draftJSON(&d)
	s.draftMu.Unlock()
	s.Push(map[string]any{"type": "draft_create", "draft": obj, "event_ts": strconv.FormatInt(now.Unix(), 10) + ".000100"})
	return d.ID
}

// DraftSent ends a draft whose message went out.
func (s *Server) DraftSent(id string) {
	s.draftMu.Lock()
	d := s.drafts[id]
	if d == nil || d.IsSent || d.IsDeleted {
		s.draftMu.Unlock()
		return
	}
	d.IsSent = true
	obj := s.draftJSON(d)
	s.draftMu.Unlock()
	s.Push(map[string]any{"type": "draft_send", "draft_id": id, "draft": obj, "event_ts": strconv.FormatInt(time.Now().Unix(), 10) + ".000200"})
}
