package huddle

import (
	"fmt"
	"math"
	"testing"
)

// What goes in comes out, as loud and as clean: a codec that adds noise is
// static in somebody's ear. Every encoder of the app, on a pure tone, whose
// noise can be told apart, and on something shaped like a voice.
func TestEncodersAreClean(t *testing.T) {
	voice := func(n int) float64 {
		ts := float64(n) / sampleRate
		env := .5 + .5*math.Sin(2*math.Pi*4*ts)
		return 14000 * env * (.6*math.Sin(2*math.Pi*140*ts) + .3*math.Sin(2*math.Pi*700*ts) + .1*math.Sin(2*math.Pi*2300*ts))
	}
	loud := func(pcm []int16) float64 {
		var e float64
		for _, v := range pcm {
			e += float64(v) * float64(v)
		}
		return 10 * math.Log10(e/float64(len(pcm))/32768/32768+1e-10)
	}
	type encode func([]int16) ([]byte, error)
	call, err := newOpusEnc()
	if err != nil {
		t.Fatal(err)
	}
	encoders := map[string]encode{"call": func(p []int16) ([]byte, error) { return call.encode(p, make([]byte, 0, 1500)) }}
	for _, bps := range []int{16000, 32000, 64000, 128000} {
		for _, vbr := range []bool{true, false} {
			e, err := NewOpusEncoder(1, bps, vbr)
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			encoders[fmt.Sprintf("clip %d vbr %v", bps, vbr)] = func(p []int16) ([]byte, error) { return e.Encode(p, frameSamples, make([]byte, 0, 1500)) }
		}
	}
	for name, enc := range encoders {
		for _, sound := range []string{"tone", "voice"} {
			dec, err := NewOpusDecoder(1)
			if err != nil {
				t.Fatal(err)
			}
			var in, out []int16
			for i := range 100 {
				pcm := make([]int16, frameSamples)
				for j := range pcm {
					n := i*frameSamples + j
					if pcm[j] = int16(6000 * math.Sin(2*math.Pi*440*float64(n)/sampleRate)); sound == "voice" {
						pcm[j] = int16(voice(n))
					}
				}
				in = append(in, pcm...)
				pkt, err := enc(pcm)
				if err != nil {
					t.Fatalf("%s, %s: %v", name, sound, err)
				}
				got, err := dec.Decode(pkt)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, got...)
			}
			dec.Close()
			in, out = in[len(in)/4:], out[len(out)/4:]
			if d := loud(out) - loud(in); math.Abs(d) > 1.5 {
				t.Errorf("%s: a %s comes out %+.0f dB louder", name, sound, d)
			}
			if at, rest := tone(out, 440); sound == "tone" && rest > at-20 {
				t.Errorf("%s: %.0f dB of tone, %.0f of noise", name, at, rest)
			}
		}
	}
}
