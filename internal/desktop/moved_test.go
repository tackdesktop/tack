package desktop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A repository that changed owners still updates the apps that know its
// old address; an answer that leads to another host is refused.
func TestReleaseCheckAfterAMove(t *testing.T) {
	oldP, oldL, oldH, oldU := product, ReleasesURL, updateHTTP, ReleaseListURL
	t.Cleanup(func() { product, ReleasesURL, updateHTTP, ReleaseListURL = oldP, oldL, oldH, oldU })
	SetProduct(Product{Name: "Tack", Exe: "tack", Repo: "someone/tack"})

	release := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"tag_name":"v9.0.0"}`)) }
	other := httptest.NewServer(http.HandlerFunc(release))
	defer other.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/new", release)
	mux.HandleFunc("/old", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/new", http.StatusMovedPermanently) })
	mux.HandleFunc("/away", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusMovedPermanently)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusMovedPermanently)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	t.Setenv("CLACK_UPDATE_URL", srv.URL+"/old")
	if r, err := LatestRelease(context.Background(), "v1.0.0"); err != nil || r.Tag != "v9.0.0" {
		t.Errorf("after a move: %+v %v", r, err)
	}
	for _, path := range []string{"/away", "/loop"} {
		t.Setenv("CLACK_UPDATE_URL", srv.URL+path)
		var se *StatusError
		if r, err := LatestRelease(context.Background(), "v1.0.0"); !errors.As(err, &se) || se.Code != http.StatusMovedPermanently {
			t.Errorf("%s: %+v %v", path, r, err)
		}
	}
}
