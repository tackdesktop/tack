package huddleui

import (
	"math"
	"strings"
)

// The app's own sounds, for one that never reaches Slack: made here, each as
// recognizable as the name it goes by.

type note struct {
	hz, at, long float64 // seconds
	bend         float64 // where the pitch ends, as a part of hz (0: the same)
}

var synths = map[string][]note{
	"b2":                         {{hz: 1318.5, long: .55}},
	"animal_stick":               {{hz: 220, long: .35, bend: 2.2}},
	"been_tree":                  {{hz: 1046.5, long: .22, bend: .5}},
	"complete_quest_requirement": {{hz: 523.3, long: .14}, {hz: 659.3, at: .1, long: .14}, {hz: 784, at: .2, long: .5}},
	"confirm_delivery":           {{hz: 1568, long: .12}, {hz: 2093, at: .07, long: .3}},
	"flitterbug":                 {{hz: 600, long: .3, bend: 1.6}, {hz: 960, at: .25, long: .3, bend: .6}},
	"here_you_go_lighter":        {{hz: 784, long: .16}, {hz: 1046.5, at: .12, long: .4}},
	"hi_flowers_hit":             {{hz: 880, long: .15}, {hz: 740, at: .12, long: .35}},
	"knock_brush":                {{hz: 190, long: .07, bend: .6}, {hz: 190, at: .13, long: .07, bend: .6}, {hz: 240, at: .26, long: .1, bend: .6}},
	"save_and_checkout":          {{hz: 440, long: .4, bend: 1.8}},
	"item_pickup":                {{hz: 700, long: .1, bend: 2}, {hz: 1400, at: .09, long: .2}},
	"hummus":                     {{hz: 330, long: .5}, {hz: 415.3, at: .08, long: .45}},
	"boop":                       {{hz: 392, long: .16, bend: 1.3}},
	"bop_soft":                   {{hz: 523.3, long: .12, bend: 1.2}},
	"boop_remix":                 {{hz: 392, long: .14, bend: 1.3}, {hz: 523.3, at: .16, long: .2, bend: 1.3}},
	// who comes goes up, who leaves goes down
	"you_joined_call_v2":  {{hz: 523.3, long: .2}, {hz: 784, at: .12, long: .6}},
	"you_left_call_v2":    {{hz: 784, long: .2}, {hz: 523.3, at: .12, long: .6}},
	"they_joined_call_v2": {{hz: 659.3, long: .18}, {hz: 880, at: .1, long: .45}},
	"they_left_call_v2":   {{hz: 880, long: .18}, {hz: 659.3, at: .1, long: .45}},
}

// ringing is what rings for a call: any other sound of the build's.
var ringing = []note{{hz: 659.3, long: .3}, {hz: 830.6, at: .16, long: .3}, {hz: 987.8, at: .32, long: .5},
	{hz: 659.3, at: 1, long: .3}, {hz: 830.6, at: 1.16, long: .3}, {hz: 987.8, at: 1.32, long: .6}}

// synth is a sound by its file's name, 48 kHz interleaved stereo.
func synth(file string) []int16 {
	name, _, _ := strings.Cut(strings.TrimSuffix(file, ".mp3"), "-")
	notes, ok := synths[name]
	if !ok {
		notes = ringing
	}
	const rate = 48000
	end := 0.0
	for _, n := range notes {
		end = max(end, n.at+n.long)
	}
	mix := make([]float64, int(end*rate)+1)
	for _, n := range notes {
		phase, count := 0.0, int(n.long*rate)
		for i := range count {
			t := float64(i) / float64(count)
			hz := n.hz
			if n.bend > 0 {
				hz *= math.Pow(n.bend, t)
			}
			phase += 2 * math.Pi * hz / rate
			// a struck note: up in 4 ms, then fading out to nothing
			env := min(float64(i)/(.004*rate), 1) * math.Exp(-4*t) * (1 - t)
			mix[int(n.at*rate)+i] += env * (math.Sin(phase) + .25*math.Sin(2*phase))
		}
	}
	top := 0.0
	for _, v := range mix {
		top = max(top, math.Abs(v))
	}
	out := make([]int16, 0, 2*len(mix))
	for _, v := range mix {
		s := int16(v / max(top, 1e-9) * .45 * math.MaxInt16)
		out = append(out, s, s)
	}
	return out
}
