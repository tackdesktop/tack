package huddleui

import (
	"fmt"
	"testing"
)

// Every sound that can be chosen has one of the app's own, unlike the others,
// and a call rings.
func TestOwnSounds(t *testing.T) {
	seen := map[string]string{}
	for pref, cdn := range slackSounds {
		pcm := synth(cdn)
		loud := 0
		for _, v := range pcm {
			loud = max(loud, int(v), -int(v))
		}
		if len(pcm)%2 != 0 || len(pcm) < 48000/10 || len(pcm) > 2*48000 || loud < 8000 {
			t.Errorf("%s: %d samples, %d at its loudest", pref, len(pcm), loud)
		}
		if last := pcm[len(pcm)-1]; last > 300 || last < -300 {
			t.Errorf("%s ends with a click (%d)", pref, last)
		}
		k := fmt.Sprint(len(pcm), pcm[2000:2020])
		if o := seen[k]; o != "" {
			t.Errorf("%s sounds as %s", pref, o)
		}
		seen[k] = pref
	}
	if n := len(synth("anything-else.mp3")); n < 2*48000 {
		t.Errorf("a ring of %d samples", n)
	}
}
