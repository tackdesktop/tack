package composer

import "testing"

func TestPopupLeft(t *testing.T) {
	for _, c := range []struct {
		name                                 string
		left, w, avail, origin, window, want int
	}{
		{"where it was asked for", 30, 420, 900, 300, 1300, 30},
		{"near the end", 700, 420, 900, 300, 1300, 480},
		{"a narrow pane with room beside it", 30, 420, 380, 300, 1300, 0},
		{"a narrow pane at the window's edge", 30, 420, 380, 580, 960, -40},
		{"a window narrower than it", 0, 420, 380, 0, 380, 0},
		{"a window nobody knows", 30, 420, 380, 580, 0, 0},
	} {
		if got := popupLeft(c.left, c.w, c.avail, c.origin, c.window); got != c.want {
			t.Errorf("%s: at %d, want %d", c.name, got, c.want)
		}
	}
}
