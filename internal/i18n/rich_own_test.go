package i18n

import "testing"

// A text with tags is translated from the app's own words too.
func TestRichOwnWords(t *testing.T) {
	done := make(chan error, 1)
	SetLocale("pt-BR", func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { SetLocale("en-US", func(error) {}) })
	got := NS("notification_bar").RT("<b>Shift + Return</b> to add a new line")
	if len(got) != 2 || got[0].Tag != "b" || got[1].Text != " para quebrar a linha" {
		t.Errorf("%+v", got)
	}
}
