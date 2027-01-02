package huddleui

import (
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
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
	ring := synth("anything-else.mp3")
	for _, f := range []string{reactedSound, youJoinedSound, youLeftSound, theyJoinedSound, theyLeftSound} {
		if slices.Equal(synth(f), ring) {
			t.Errorf("%s rings as a call", f)
		}
	}
	if n := len(ring); n < 2*48000 {
		t.Errorf("a ring of %d samples", n)
	}
}

// Each song in the menu has a tune of the app's own: music by its measures,
// without a click where it starts over.
func TestOwnTunes(t *testing.T) {
	files := maps.Clone(loungeSongs)
	files["so_what"] = milesDavisSongs["so_what"]
	for key, file := range files {
		pcm := ownTune(file)
		if len(pcm) < 2*48000*12 || len(pcm)%2 != 0 {
			t.Errorf("%s: %d samples", key, len(pcm))
			continue
		}
		if dir := os.Getenv("CLACK_SHOTS"); dir != "" {
			raw := make([]byte, 0, 2*len(pcm))
			for _, s := range pcm {
				raw = binary.LittleEndian.AppendUint16(raw, uint16(s))
			}
			_ = os.WriteFile(filepath.Join(dir, "tune-"+key+".pcm"), raw, 0o600)
		}
		top, step, sum := 0, 0, 0.0
		for i := 0; i < len(pcm); i += 2 {
			v := int(pcm[i])
			top = max(top, v, -v)
			step = max(step, v-int(pcm[(i+len(pcm)-2)%len(pcm)]))
			sum += float64(v) * float64(v)
		}
		level := 10 * math.Log10(sum/float64(len(pcm)/2)/math.MaxInt16/math.MaxInt16)
		if seam := int(pcm[0]) - int(pcm[len(pcm)-2]); top > math.MaxInt16*36/100 || step > 4000 || seam > 600 || seam < -600 || level < -32 || level > -14 {
			t.Errorf("%s: peak %d, steepest %d, seam %d, %.0f dB", key, top, step, seam, level)
		}
	}
	if ownTune("knock_brush-ac2b6e8.mp3") != nil {
		t.Error("a knock is music")
	}
}
