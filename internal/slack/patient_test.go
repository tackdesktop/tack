package slack

import (
	"context"
	"testing"
	"time"
)

// A share to a service on this computer is waited for longer, and only that one.
func TestPatient(t *testing.T) {
	c := New(Creds{Token: "xoxc-1", TeamURL: "http://127.0.0.1:1/"})
	ctx := context.Background()
	if h := c.client(ctx); h != c.HTTP || h.Timeout != RequestTimeout {
		t.Errorf("any request waits %v", h.Timeout)
	}
	h := c.client(Patient(ctx, time.Hour))
	if h.Timeout != time.Hour || h.Transport != c.HTTP.Transport || c.HTTP.Timeout != RequestTimeout {
		t.Errorf("a share waits %v, and the others %v now", h.Timeout, c.HTTP.Timeout)
	}
}
