package richtext

import (
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
)

// A date in a message reads as the rest of the app does, in the language and
// on the clock of who reads it.
func TestDateInTheirLanguage(t *testing.T) {
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	at := time.Date(2027, 1, 4, 14, 5, 9, 0, time.UTC)
	old := Time24
	t.Cleanup(func() { Time24 = old; i18n.SetLocale(i18n.EnUS, nil) })
	try := func(when time.Time, format, want string) {
		t.Helper()
		if got := formatDate(when, format, now); got != want {
			t.Errorf("%s: %q, want %q", format, got, want)
		}
	}
	try(at, "{date_long_pretty}, {time}", "Monday, January 4th, 2:05 PM")
	Time24 = func() bool { return true }
	try(at, "{time} {time_secs}", "14:05 14:05:09")
	ready := make(chan error, 1)
	i18n.SetLocale("pt-BR", func(err error) { ready <- err })
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	for format, want := range map[string]string{
		"{date_num}": "2027-01-04", "{date_slash}": "04/01/2027", "{date}": "4 de janeiro", "{date_long}": "Segunda-feira, 4 de janeiro",
		"{date_long_full}": "Segunda-feira, 4 de janeiro de 2027", "{date_short_pretty}": "4 jan", "{time}": "14h05", "{unknown} x": "{unknown} x",
	} {
		try(at, format, want)
	}
	try(now.Add(24*time.Hour), "{date_long_pretty}, {time}", "Amanhã, 10h")
	try(now.Add(-24*time.Hour), "Desde {date_pretty}", "Desde ontem")
	try(now.Add(-3*time.Hour), "{ago}", "há 3 horas")
}
