package teams

import (
	"context"
	"encoding/binary"
	"math"
	"runtime"
	"strings"
	"testing"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/slack"
)

// recorded is a clip as the composer records it.
func recorded(t *testing.T, secs float64) []byte {
	t.Helper()
	e, err := vclip.NewEncoder(1, vclip.BitRate)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int16, int(secs*clipRate))
	for i := range pcm {
		pcm[i] = int16(9000 * math.Sin(2*math.Pi*440*float64(i)/clipRate))
	}
	if err := e.Write(pcm); err != nil {
		t.Fatal(err)
	}
	data, err := e.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A recorded clip goes in a format every player opens, with its length in the
// name; another file goes as it is.
func TestAudioClip(t *testing.T) {
	data := recorded(t, 3)
	got := audioClip(context.Background(), demo.Upload{Name: vclip.FileName, Data: data})
	if runtime.GOOS == "darwin" {
		if got.Name != "audio_message_0m03s.m4a" || !strings.Contains(string(got.Data), "mp4a") || strings.Contains(string(got.Data), "Opus") {
			t.Errorf("%s, %d bytes", got.Name, len(got.Data))
		}
	} else if got.Name != "audio_message_0m03s.wav" {
		t.Error(got.Name)
	}
	for _, f := range []demo.Upload{{Name: "outra.m4a", Data: data}, {Name: vclip.FileName, Data: []byte("nada")}} {
		if g := audioClip(context.Background(), f); g.Name != f.Name || len(g.Data) != len(f.Data) {
			t.Errorf("%s became %s", f.Name, g.Name)
		}
	}
}

func TestClipWAV(t *testing.T) {
	info, err := vclip.Probe(recorded(t, 2))
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := clipSound(info)
	if err != nil {
		t.Fatal(err)
	}
	w := wav(thin(pcm, clipRate/wavRate), wavRate)
	if string(w[:4]) != "RIFF" || string(w[8:16]) != "WAVEfmt " || int(binary.LittleEndian.Uint32(w[40:])) != len(w)-44 || int(binary.LittleEndian.Uint32(w[4:])) != len(w)-8 {
		t.Fatalf("% x", w[:44])
	}
	if secs := float64(len(w)-44) / 2 / wavRate; secs < 1.85 || secs > 2.05 {
		t.Errorf("%.2f s", secs)
	}
	zero, top := 0, 0
	for i := 46 + wavRate; i+1 < len(w); i += 2 { // its second half, past the codec's start
		a, z := int16(binary.LittleEndian.Uint16(w[i-2:])), int16(binary.LittleEndian.Uint16(w[i:]))
		if a < 0 != (z < 0) {
			zero++
		}
		top = max(top, int(z))
	}
	secs := float64(len(w)-46-wavRate) / 2 / wavRate
	if hz := float64(zero) / 2 / secs; math.Abs(hz-440) > 5 || top < 6000 || top > 12000 {
		t.Errorf("%.0f Hz up to %d", hz, top)
	}
}

func TestPlayable(t *testing.T) {
	for name, want := range map[string]struct {
		plays bool
		sub   string
		ms    int
	}{
		"audio_message_1m05s.m4a":   {true, "slack_audio", 65000},
		"audio_message_0m03s 2.m4a": {true, "slack_audio", 3000},
		"reuniao.mp3":               {true, "", 0},
		"audio_message_1m75s.wav":   {true, "", 0},
		"planilha.xlsx":             {false, "", 0},
		"audio.ogg":                 {false, "", 0},
	} {
		f := slack.File{Name: name, Filetype: name[strings.LastIndex(name, ".")+1:], IsExternal: true, ExternalType: "onedrive", URLPrivate: "https://x.sharepoint.com/" + name}
		playable(&f)
		if slack.FileIsPlayableAudio(&f) != want.plays || f.Subtype != want.sub || f.DurationMS != want.ms {
			t.Errorf("%s: plays %v, %q, %d ms", name, slack.FileIsPlayableAudio(&f), f.Subtype, f.DurationMS)
		}
	}
	if f := (slack.File{Filetype: "m4a", IsExternal: true, ExternalType: "onedrive"}); slack.FileIsPlayableAudio(&f) {
		t.Error("a file Slack only links to isn't played")
	}
}
