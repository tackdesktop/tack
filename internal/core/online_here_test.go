package core

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/store"
)

// Another network leaves alone what is on this computer: only who is behind
// the API looks for a new way.
func TestNetworkChangeHere(t *testing.T) {
	for _, here := range []bool{false, true} {
		var closes, told atomic.Int32
		c := slack.New(slack.Creds{})
		c.HTTP.Transport = closeCounting{http.DefaultTransport, &closes}
		a := New(c, store.New(""))
		t.Cleanup(a.Shutdown)
		a.PinNetwork()
		a.NotSlack = here
		a.NetworkChanged = func() { told.Add(1) }
		before := closes.Load()
		a.networkChanged("test")
		if dropped := closes.Load() > before; dropped == here || told.Load() != 1 {
			t.Errorf("here %v: connections dropped %v, told %d times", here, dropped, told.Load())
		}
	}
}
