package teams

import (
	"strconv"
	"time"
)

// Connected is whether Teams tells what happens as it happens, for
// Preferences.
func (b *Bridge) Connected() (ok bool, detail string) {
	if b.remote == nil {
		return true, ""
	}
	b.mu.Lock()
	at := b.polledAt
	b.mu.Unlock()
	last := say("Nothing from Teams yet.", "Nada do Teams ainda.")
	if !at.IsZero() {
		last = say("Last answer from Teams at ", "Última resposta do Teams às ") + at.Format("15:04") + "."
	}
	switch {
	case !b.remote.isOpen():
		return false, say("Signing in to Teams. What is shown is what was kept here.", "Entrando no Teams. O que aparece é o que ficou guardado aqui.")
	case b.live.isUp():
		return true, say("Messages arrive as they are sent. ", "As mensagens chegam na hora. ") + last
	case time.Since(at) < 2*time.Minute:
		return true, say("Asking Teams every few seconds, as the direct line is down. ", "Perguntando ao Teams a cada poucos segundos, porque a linha direta caiu. ") + last
	}
	return false, last
}

const reminderPref = "tack_meeting_reminder"

// Reminder is how many minutes before a meeting it is told: -1 as the
// meeting says, 0 never.
func (b *Bridge) Reminder() int {
	v, _ := b.sess.FS.Prefs()[reminderPref].(string)
	if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 24*60 {
		return n
	}
	return -1
}

// SetReminder changes it, from now on.
func (b *Bridge) SetReminder(minutes int) {
	b.sess.World.SetPrefs(map[string]any{reminderPref: strconv.Itoa(minutes)})
}
