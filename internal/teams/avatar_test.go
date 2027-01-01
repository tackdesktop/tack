package teams

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/some-du6e/clack/internal/imgcache"
)

// A count is drawn over the last face of a row: that one has no letters under it, and the
// colour is the same.
func TestFaceWithoutLetters(t *testing.T) {
	b, _, _ := serve(t)
	colours := func(path string) map[any]bool {
		t.Helper()
		raw, _, ok := b.image(path)
		if !ok {
			t.Fatalf("no picture at %s", path)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds() != image.Rect(0, 0, 48, 48) {
			t.Errorf("%s is %v", path, img.Bounds())
		}
		out := map[any]bool{}
		for y := range 48 {
			for x := range 48 {
				out[img.At(x, y)] = true
			}
		}
		return out
	}
	const address = "http://127.0.0.1:1/x/img/teams/avatar/U0SELF/v-48.png"
	bare := imgcache.Unlettered(address)
	if bare == address || imgcache.Unlettered("https://ca.slack-edge.com/T1-U1-abc-48") != "https://ca.slack-edge.com/T1-U1-abc-48" {
		t.Errorf("without letters it is at %s", bare)
	}
	with, without := colours("teams/avatar/U0SELF/v-48.png"), colours(bare[len("http://127.0.0.1:1/x/img/"):])
	if len(with) < 3 || len(without) != 1 {
		t.Errorf("%d colours with letters, %d without", len(with), len(without))
	}
	for c := range without {
		if !with[c] {
			t.Error("it changes colour")
		}
	}
}
