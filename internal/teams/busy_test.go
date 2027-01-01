package teams

import "testing"

func TestBusy(t *testing.T) {
	b := &Bridge{}
	if b.Busy() {
		t.Error("busy with nothing going on")
	}
	b.agent.cancel = func() {}
	if !b.Busy() {
		t.Error("Claude is writing")
	}
}
