package huddle

import (
	"encoding/binary"
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/pion/rtp"
)

// voicePackets are six seconds of a made-up voice (harmonics through moving
// formants, in syllables), twenty milliseconds each, as a Teams client codes
// them: libopus for speech, with each packet's sound again in the next one.
//
//	ffmpeg -f s16le -ar 48000 -ac 1 -i voice.raw -c:a libopus -application voip
//	  -b:a 28k -frame_duration 20 -fec 1 -packet_loss 20 voice.ogg
func voicePackets(t testing.TB) (all [][]byte) {
	b, err := os.ReadFile("testdata/voice-fec.opus.bin")
	if err != nil {
		t.Fatal(err)
	}
	for len(b) > 2 {
		n := int(binary.LittleEndian.Uint16(b))
		all, b = append(all, b[2:2+n]), b[2+n:]
	}
	return all
}

// network is how long each packet is on its way; under zero it never comes.
type network func(n int, r *rand.Rand) time.Duration

var networks = map[string]network{
	"cable": func(_ int, r *rand.Rand) time.Duration { return ms(20 + r.Float64()*3) },
	"wifi":  func(_ int, r *rand.Rand) time.Duration { return ms(20 + r.ExpFloat64()*12) },
	"far wifi": func(n int, r *rand.Rand) time.Duration { // and now and then it takes its time
		if r.IntN(60) == 0 {
			return ms(60 + r.Float64()*80)
		}
		return ms(40 + r.ExpFloat64()*15)
	},
	"busy wifi": func(n int, r *rand.Rand) time.Duration { // nothing gets through for up to 90 ms, twice a second
		if at := n % 25; at < 5 {
			return ms(20 + float64(90-at*20) + r.Float64()*4)
		}
		return ms(20 + r.ExpFloat64()*6)
	},
	"out of order": func(n int, r *rand.Rand) time.Duration {
		if r.IntN(12) == 0 {
			return ms(45 + r.Float64()*5)
		}
		return ms(20 + r.Float64()*4)
	},
	"loses 5%": func(_ int, r *rand.Rand) time.Duration {
		if r.IntN(20) == 0 {
			return -1
		}
		return ms(20 + r.Float64()*5)
	},
	"one long stop": func(n int, r *rand.Rand) time.Duration {
		if at := n % 1500; at >= 500 && at < 515 {
			return ms(20 + float64(300-(at-500)*20))
		}
		return ms(20 + r.Float64()*4)
	},
}

func ms(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }

// heardBy is what became of a minute of talk over a network.
type heardBy struct {
	dry   int           // ms of nothing to play, once it began
	holes int           // and how many times
	delay time.Duration // from being said to being played, on average
}

// overNetwork plays a minute of the voice, without a clock, on speakers that take
// step at a time: put takes a packet as it comes, and tick is called every five
// milliseconds.
func overNetwork(t testing.TB, name string, step time.Duration, p *playBuffer, put func(*rtp.Packet, time.Time), tick func(time.Time)) (h heardBy) {
	type parcel struct {
		n  int
		at time.Duration
	}
	const packets = 3000
	voice, r := voicePackets(t), rand.New(rand.NewPCG(1, 2))
	way, overtakes := networks[name], name == "out of order"
	var on []parcel
	for n := range packets {
		d := way(n, r)
		if d < 0 {
			continue
		}
		at := time.Duration(n)*20*time.Millisecond + d
		if k := len(on); k > 0 && at < on[k-1].at && !overtakes { // they wait in a line
			at = on[k-1].at
		}
		on = append(on, parcel{n, at})
	}
	slices.SortStableFunc(on, func(a, b parcel) int { return int(a.at - b.at) })
	t0, out, due := time.Now(), make([]int16, int(step*playMs/time.Millisecond)/playChannels*playChannels), time.Duration(0)
	var sum time.Duration
	pulls := 0
	for at := time.Duration(0); at < packets*20*time.Millisecond; at += 5 * time.Millisecond {
		for ; len(on) > 0 && on[0].at <= at; on = on[1:] {
			n := on[0].n
			put(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(65000 + n), Timestamp: uint32(1<<32 - 9600 + n*frameSamples)}, Payload: voice[n%len(voice)]}, t0.Add(on[0].at))
		}
		tick(t0.Add(at))
		if at >= due {
			due += step
			if at > time.Second {
				if n := len(out) - len(p.buf); n > 0 || !p.primed {
					if p.primed {
						h.holes++
					}
					h.dry += min(max(n, 0)+len(out)*b2i(!p.primed && n <= 0), len(out)) / playMs
				}
				sum += time.Duration(len(p.buf)/playMs) * time.Millisecond
				pulls++
			}
			p.pull(out)
		}
	}
	h.delay = sum / time.Duration(pulls)
	return h
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
