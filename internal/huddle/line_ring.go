package huddle

import "math"

// ringTone is what a caller hears while the other side rings: 425 Hz, a
// second on and four off, quiet, and easing in and out so that it never
// clicks. Interleaved stereo, to be looped.
func ringTone() []int16 {
	const on, period, ease = sampleRate, 5 * sampleRate, sampleRate / 50
	pcm := make([]int16, period*playChannels)
	for i := range on {
		v := 1600 * math.Sin(2*math.Pi*425*float64(i)/sampleRate) * min(1, float64(i)/ease, float64(on-i)/ease)
		for c := range playChannels {
			pcm[i*playChannels+c] = int16(v)
		}
	}
	return pcm
}

// Ringing says someone is being called: the viewer hears it until Connected.
func (l *Leg) Ringing() {
	l.s.mu.Lock()
	waits := l.s.phase == Connecting
	l.s.mu.Unlock()
	if waits {
		l.s.play.playLocal(ringTone(), true)
	}
}
