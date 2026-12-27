package huddleui

import (
	"testing"
	"time"
)

func TestRepeatRing(t *testing.T) {
	n := 0
	repeatRing(nil, 3, time.Microsecond, func() bool { n++; return true })
	if n != 3 {
		t.Errorf("rang %d times, want 3", n)
	}
	stop := make(chan struct{})
	n = 0
	repeatRing(stop, 9, time.Hour, func() bool { n++; close(stop); return true })
	if n != 1 {
		t.Errorf("rang %d times after it was answered", n)
	}
	n = 0
	repeatRing(nil, 9, time.Hour, func() bool { n++; return false })
	if n != 1 {
		t.Error("a sound that fails was tried again")
	}
}
