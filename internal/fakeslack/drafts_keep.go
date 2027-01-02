package fakeslack

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/slack"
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

// ChangeDraft is a scheduled draft changed elsewhere: what it says and its files (nil
// blocks: as they were), and when it goes.
func (s *Server) ChangeDraft(id string, blocks json.RawMessage, files []string, at int64) {
	s.draftMu.Lock()
	d := s.drafts[id]
	if d == nil || d.IsSent || d.IsDeleted {
		s.draftMu.Unlock()
		return
	}
	now := time.Now()
	n := *d // others may be reading the one there was
	if blocks != nil {
		n.Blocks, n.FileIDs = blocks, append([]string{}, files...)
	}
	n.DateScheduled, n.LastUpdatedTS = at, strconv.FormatInt(now.UnixMilli(), 10)
	s.drafts[id] = &n
	obj := s.draftJSON(&n)
	s.draftMu.Unlock()
	s.Push(map[string]any{"type": "draft_update", "draft_id": id, "draft": obj, "event_ts": strconv.FormatInt(now.Unix(), 10) + ".000300"})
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

// KeptFile is what is noted of a draft's file to have it again in another run. Its
// bytes are somewhere else, under the name At.
type KeptFile struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Type    string `json:"type,omitempty"`
	Snippet string `json:"snippet,omitempty"`
	Subtype string `json:"subtype,omitempty"`
	Size    int64  `json:"size"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	Millis  int64  `json:"millis,omitempty"`
	At      string `json:"at"`
	// Own is one that another service has already, and Said what it says of it.
	Own  *slack.File `json:"own,omitempty"`
	Said string      `json:"said,omitempty"`
}

func (f *UploadedFile) bytes() []byte {
	if f.data == nil && f.read != nil {
		return f.read()
	}
	return f.data
}

func (f *UploadedFile) duration() int64 {
	if f.data == nil {
		return f.millis
	}
	return mp4DurationMS(f.data)
}

// At is where the file's bytes are kept, "" when they aren't.
func (f UploadedFile) At() string { return f.at }

// FileKept says where a file's bytes are kept from now on; "" is nowhere, and then
// those that were only there are held here.
func (s *Server) FileKept(id, at string) {
	up, ok := s.File(id)
	if !ok {
		return
	}
	var held []byte
	if at == "" && up.data == nil && up.read != nil {
		held = up.read()
	}
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	if f := s.files[id]; f != nil {
		f.at = at
		if held != nil && f.read != nil {
			f.data, f.read = held, nil
		}
	}
}

// KeptFiles is where the files that are kept are, by their ids.
func (s *Server) KeptFiles() map[string]string {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	out := map[string]string{}
	for id, f := range s.files {
		if f.at != "" {
			out[id] = f.at
		}
	}
	return out
}

// FileGone says that a file isn't kept anymore: what this run has of it stays.
func (s *Server) FileGone(id string) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	if f := s.files[id]; f != nil {
		f.at, f.read, f.cover = "", nil, nil
	}
}

// Note is what to note of a file that is kept.
func (f UploadedFile) Note() KeptFile {
	return KeptFile{Name: f.Name, Title: f.Title, Type: f.PartType, Snippet: f.URLArgs.Get("snippet_type"),
		Subtype: firstSet(f.CompleteSubtype, f.Subtype), Size: f.Size, Width: f.W, Height: f.H, Millis: f.duration(), At: f.at}
}

// KeepFile has a file of another run again, under a new id. read gets its bytes, and cover
// the picture of a video.
func (s *Server) KeepFile(k KeptFile, read, cover func() []byte) string {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	f := &UploadedFile{ID: s.newID("F"), Name: k.Name, Title: k.Title, Size: k.Size, Subtype: k.Subtype, CompleteSubtype: k.Subtype,
		PartType: k.Type, PartName: k.Name, W: k.Width, H: k.Height, Bytes: int(k.Size), Completed: true, Processed: true,
		URLArgs: url.Values{}, at: k.At, read: read, cover: cover, millis: k.Millis}
	if k.Snippet != "" {
		f.URLArgs.Set("snippet_type", k.Snippet)
	}
	s.files[f.ID] = f
	return f.ID
}

// KeepFileOf has a file that another service has already among those drafts may have.
func (s *Server) KeepFileOf(f slack.File) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	s.files[f.ID] = &UploadedFile{ID: f.ID, Name: f.Name, Title: f.Title, Size: f.Size, Completed: true, Processed: true, URLArgs: url.Values{}, Kept: &f}
}

// DropFiles takes out of the drafts the files that lost says are gone, and the drafts
// that had nothing else. What is scheduled stays: it goes out all the same.
func (s *Server) DropFiles(lost func(f UploadedFile) bool) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	for _, d := range s.drafts {
		if d.IsDeleted || d.IsSent || len(d.FileIDs) == 0 {
			continue
		}
		d.FileIDs = slices.DeleteFunc(slices.Clone(d.FileIDs), func(id string) bool {
			f := s.files[id]
			return f == nil || lost(*f)
		})
		if len(d.FileIDs) == 0 && !d.Written() && d.DateScheduled == 0 {
			d.IsDeleted = true
		}
	}
}

// Written reports whether the draft says something, besides its files: a GIF does.
func (d Draft) Written() bool {
	var blocks []any
	return json.Unmarshal(d.Blocks, &blocks) == nil && says(blocks) || slack.Holds(d.Attachments)
}

// says reports whether rich text has anything in it: a link, a person and an emoji say
// something with no text of theirs.
func says(v any) bool {
	switch v := v.(type) {
	case []any:
		return slices.ContainsFunc(v, says)
	case map[string]any:
		if inside, ok := v["elements"]; ok {
			return says(inside)
		}
		switch kind, _ := v["type"].(string); {
		case kind == "text":
			return v["text"] != ""
		default:
			return kind != "" && !strings.HasPrefix(kind, "rich_text")
		}
	}
	return false
}

// coverPath is where the pictures of drafts' videos are, under img/.
const coverPath = "cover/"

// uploadedPicture is what raw shows of a file that was uploaded as a picture, which needs
// no request.
func (s *Server) uploadedPicture(raw string) []byte {
	rest, ok := strings.CutPrefix(raw, s.URL+"img/")
	if id, is := strings.CutPrefix(rest, coverPath); ok && is {
		if f, ok := s.File(strings.TrimSuffix(id, ".jpg")); ok && f.cover != nil {
			return f.cover()
		}
		return nil
	}
	_, name, _ := strings.Cut(rest, "/")
	id, png := strings.CutSuffix(name, ".png")
	if !ok || !png {
		return nil
	}
	if f, ok := s.File(id); ok && f.W > 0 {
		return f.bytes()
	}
	return nil
}

// serveUpload answers a request for an uploaded file, which a draft's tile plays.
func (s *Server) serveUpload(w http.ResponseWriter, r *http.Request, id string) bool {
	f, ok := s.File(id)
	if !ok {
		return false
	}
	b := f.bytes()
	if b == nil {
		return false
	}
	mt, _, _ := f.types()
	w.Header().Set("Content-Type", mt)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	return true
}
