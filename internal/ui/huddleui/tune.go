package huddleui

import "math"

// The app's own waiting music, for one that never reaches Slack or can't now:
// eight bars that loop, written and played here. Each of the songs in the menu
// is the same tune another way.

type tune struct {
	beats float64 // a minute
	up    float64 // semitones
	lead  voice   // nil: only who accompanies
	calm  bool    // held chords, without bass and brushes
	even  bool    // straight, not swung
}

var tunes = map[string]tune{
	"jazz":    {beats: 92, lead: vibes},
	"waiting": {beats: 84, up: -2, lead: electric},
	"subway":  {beats: 112, up: 2, lead: vibes},
	"whistle": {beats: 100, up: 5, lead: whistle},
	"focus":   {beats: 78, up: -4},
	"disco":   {beats: 116, up: 3, lead: electric, even: true},
	"zen":     {beats: 52, up: -5, calm: true},
	"nature":  {beats: 48, lead: vibes, calm: true},
	"piano":   {beats: 80, up: 3, lead: electric, calm: true},
}

// voice is an instrument: its sound at phase p (radians), t seconds in.
type voice func(p, t float64) float64

func electric(p, t float64) float64 {
	return (math.Sin(p) + .35*math.Exp(-5*t)*math.Sin(2*p) + .12*math.Exp(-9*t)*math.Sin(3*p)) * math.Exp(-1.5*t)
}

func vibes(p, t float64) float64 {
	return (math.Sin(p) + .2*math.Exp(-9*t)*math.Sin(4*p)) * math.Exp(-1.8*t) * (1 - .15*math.Sin(2*math.Pi*5*t))
}

func whistle(p, t float64) float64 {
	return .6 * math.Sin(p+.25*min(t*4, 1)*math.Sin(2*math.Pi*5.2*t))
}

func contrabass(p, t float64) float64 {
	return (math.Sin(p) + .3*math.Sin(2*p) + .08*math.Sin(3*p)) * math.Exp(-2.2*t)
}

func held(p, t float64) float64 {
	return min(t/.9, 1) * (.5*math.Sin(p) + .3*math.Sin(1.003*p) + .1*math.Sin(2*p))
}

// Two, five, one and back, twice. Notes are MIDI's.
var (
	tuneChords = [8][]float64{{53, 57, 60, 64}, {53, 57, 59, 64}, {52, 55, 59, 62}, {55, 61, 65}, {53, 57, 60, 64}, {53, 57, 59, 64}, {55, 59, 62}, {55, 61, 64}}
	tuneBass   = [8][4]float64{{38, 41, 45, 44}, {43, 47, 50, 49}, {48, 52, 50, 46}, {45, 49, 52, 39}, {38, 41, 45, 44}, {43, 47, 50, 41}, {40, 43, 47, 46}, {45, 43, 40, 39}}
	// what is sung: the beat of the bar, the note, how many beats
	tuneLead = [8][][3]float64{
		{{.5, 72, .5}, {1, 76, 1.6}},
		{{.5, 74, .5}, {1, 71, 1.2}, {2.5, 69, .5}, {3, 67, .9}},
		{{.5, 71, .5}, {1, 74, 2.4}},
		{{1, 73, .5}, {1.5, 76, .5}, {2, 77, 1.7}},
		{{0, 76, .5}, {.5, 74, .5}, {1, 72, .5}, {1.5, 69, 2}},
		{{1, 71, .5}, {1.5, 74, .5}, {2, 76, 1.7}},
		{{.5, 74, .5}, {1, 71, .5}, {1.5, 67, 2}},
		{{1, 73, .5}, {1.5, 76, .5}, {2, 79, .9}, {3, 73, .9}},
	}
)

// play is the tune as 48 kHz interleaved stereo. What sounds past the end goes
// on over the beginning, so the loop has no seam.
func (u tune) play() []int16 {
	const rate = 48000
	beat := 60 / u.beats
	n := int(32 * beat * rate)
	mix := make([]float64, n)
	when := func(bar int, at float64) int { // the second half of a beat comes late
		whole, half := math.Modf(at)
		if half > 0 && !u.even {
			half = .64
		}
		return int((float64(4*bar) + whole + half) * beat * rate)
	}
	note := func(v voice, from int, midi, beats, loud float64) {
		hz, long := 440*math.Pow(2, (midi+u.up-69)/12), beats*beat
		for i := range int((long + .12) * rate) {
			t := float64(i) / rate
			env := min(t/.006, 1) * min(max((long+.12-t)/.12, 0), 1)
			mix[(from+i)%n] += loud * env * v(2*math.Pi*hz*t, t)
		}
	}
	seed, last := uint32(1), 0.0
	brush := func(from int, long, loud float64) {
		for i := range int(long * 4 * rate) {
			t := float64(i) / rate
			seed = seed*1664525 + 1013904223
			hiss := float64(seed>>16)/32768 - 1
			mix[(from+i)%n] += loud * min(t/.004, 1) * math.Exp(-t/long) * (hiss - last)
			last = hiss
		}
	}
	for bar, chord := range tuneChords {
		for _, m := range chord {
			if u.calm {
				note(held, when(bar, 0), m, 4, .16)
				continue
			}
			note(electric, when(bar, 0), m, 1.4, .13)
			note(electric, when(bar, 1.5+float64(bar%2)), m, .5, .1)
		}
		if u.lead != nil && (!u.calm || bar%2 == 0) {
			for _, l := range tuneLead[bar] {
				note(u.lead, when(bar, l[0]), l[1], l[2], .2)
			}
		}
		if u.calm {
			continue
		}
		for i, m := range tuneBass[bar] {
			note(contrabass, when(bar, float64(i)), m, .9, .34)
		}
		for _, at := range []float64{0, 1, 1.5, 2, 3, 3.5} {
			brush(when(bar, at), .035, .02)
		}
		brush(when(bar, 1), .09, .03)
		brush(when(bar, 3), .09, .03)
	}
	top := 0.0
	for _, v := range mix {
		top = max(top, math.Abs(v))
	}
	out := make([]int16, 0, 2*n)
	for _, v := range mix {
		s := int16(v / top * .35 * math.MaxInt16)
		out = append(out, s, s)
	}
	return out
}

// ownTune is the app's music in the place of one of Slack's files, nil for a
// file that isn't music.
func ownTune(file string) []int16 {
	for key, f := range loungeSongs {
		if f == file {
			return tunes[key].play()
		}
	}
	for _, f := range milesDavisSongs {
		if f == file {
			return tunes["jazz"].play()
		}
	}
	return nil
}
