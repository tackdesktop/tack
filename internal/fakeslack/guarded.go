package fakeslack

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// A server with real conversations behind it (Size.Token). Its address may
// end up where it shouldn't, in a browser or on a page, so an address alone
// opens nothing but the picture it names, and that picture can't do
// anything there.

func (s *Server) tokenIs(t string) bool {
	return subtle.ConstantTimeCompare([]byte(t), []byte(s.Size.Token)) == 1
}

// tokenOK is whether a call brought the token. An upload's address is made
// for it and says nothing back.
func (s *Server) tokenOK(method string, form url.Values, edge map[string]json.RawMessage) bool {
	if s.Size.Token == "" || strings.HasPrefix(method, "upload/") {
		return true
	}
	t := form.Get("token")
	if edge != nil {
		_ = json.Unmarshal(edge["token"], &t)
	}
	return s.tokenIs(t)
}

// cookieOK is whether a request for a file is the client's own.
func (s *Server) cookieOK(r *http.Request) bool {
	c, err := r.Cookie("d")
	return err == nil && s.tokenIs(c.Value)
}

// serveGuarded answers calls, the socket, pictures and the files of drafts, and nothing
// else.
func (s *Server) serveGuarded(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Referrer-Policy", "no-referrer")
	socket, isSocket := strings.CutPrefix(r.URL.Path, "/ws/")
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/") && r.Method == http.MethodPost:
		s.api(w, r)
	case isSocket && s.tokenIs(socket):
		s.ws(w, r)
	case strings.HasPrefix(r.URL.Path, "/img/") && r.Method == http.MethodGet:
		s.picture(w, r)
	case strings.HasPrefix(r.URL.Path, "/files-pri/") && r.Method == http.MethodGet && s.cookieOK(r):
		if id, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/files-pri/"), "/"); !s.serveUpload(w, r, id) {
			http.NotFound(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

// picture serves what the image hook has, when its bytes are a picture's:
// what somebody said they are doesn't count.
func (s *Server) picture(w http.ResponseWriter, r *http.Request) {
	var b []byte
	if s.cookieOK(r) { // a draft's is the client's own
		b = s.uploadedPicture(s.URL + strings.TrimPrefix(r.URL.Path, "/"))
	}
	ok := b != nil
	if f := s.imageHook(); !ok && f != nil {
		b, _, ok = f(strings.TrimPrefix(r.URL.Path, "/img/"))
	}
	kind := http.DetectContentType(b)
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
	default:
		ok = false
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	_, _ = w.Write(b)
}
