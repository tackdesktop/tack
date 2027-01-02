package ui

import (
	"image"
	"slices"
	"time"

	"gioui.org/app"
	"gioui.org/io/input"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// readAloud lets the system's screen reader read every window, and has them
// drawn again with their words as one starts. Call it before the first opens.
func (a *App) readAloud() {
	app.Access, aloud.Voice = a.accessItems, app.Announce
	app.AccessStep = func(it app.AccessItem, up bool) { a.Post(func() { a.inFront(func() { a.stepResizer(it.Name, up) }) }) }
	app.AccessChanged = func(on bool) {
		aloud.Set(on)
		a.Invalidate()
	}
}

// readOut has a screen reader at work say the message ev brings to the conversation
// on screen, or to the thread: "Automatically read new messages in the current
// conversation".
func (b *backend) readOut(a *App, ev core.Event) {
	m := ev.Msg
	if !aloud.On() || !a.focused || m == nil || m.NoDisplay || m.User != "" && m.User == b.selfID ||
		b.core.UserHidden(m.User) || !b.core.PrefBool("a11y_dm_read_out", true) {
		return
	}
	if time.Since(tsTime(m.TS)) > 10*time.Minute {
		return // from while the computer slept: they would be read one after the other
	}
	if m.ThreadTS != "" && m.ThreadTS != m.TS && noteThreadOnScreen(a, ev.Channel, m.ThreadTS, nil) {
		// in the thread, whatever is beside it
	} else if noteHiddenReply(m) {
		return
	} else if _, other := a.selectedTab(ev.Channel); other || a.router.Current().Channel() != ev.Channel {
		return
	}
	text := notifyText(noteNames{b.core.S, b}, m, b.noteSpanText)
	if name := b.notifyFrom(ev); name != "" {
		text = name + ": " + text
	}
	aloud.Announce(text)
}

// accessItems is what is in a window, as the system wants it.
func (a *App) accessItems(q *input.Router, size image.Point) []app.AccessItem {
	roles := map[aloud.Kind]app.AccessRole{aloud.Button: app.AccessButton, aloud.Field: app.AccessField, aloud.Check: app.AccessCheck, aloud.Choice: app.AccessRadio, aloud.Slide: app.AccessSlider}
	items := aloud.Read(q, size)
	var handles []string
	if p := a.resizerNames.Load(); p != nil {
		handles = *p
	}
	out := make([]app.AccessItem, len(items))
	for i, it := range items {
		out[i] = app.AccessItem{
			Role: roles[it.Kind], Name: it.Name, Help: it.Help, Value: it.Value, Bounds: it.At,
			On: it.On, Selected: it.Selected, Disabled: it.Off, Focused: it.Focused,
			Along: it.Along, Key: it.ID, In: it.In,
		}
		out[i].Steps = it.Kind == aloud.Slide && slices.Contains(handles, it.Name) // too thin for a click further on
	}
	return out
}
