package teams

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/slack"
)

// Audio clips. The composer records Slack's: Opus in an MP4, which Windows'
// and older iPhones' players don't open. Who gets it in Teams opens it there,
// so it goes as AAC, or as WAV where nothing makes AAC. Its name says how long
// it is: a message has nowhere else to tell it.

var clipFile = regexp.MustCompile(`^audio_message_(\d{1,3})m([0-5]\d)s(?: \d+)?\.(?:m4a|wav)$`) // OneDrive numbers a name it has

const (
	clipRate = 48000
	wavRate  = 16000 // five minutes stay under what a player here reads
)

// audioClip is f as it is sent: another file when it is a recorded clip.
func audioClip(ctx context.Context, f demo.Upload) demo.Upload {
	if f.Name != vclip.FileName {
		return f
	}
	info, err := vclip.Probe(f.Data)
	if err != nil || info.Codec != "Opus" || info.Channels < 1 || info.Channels > 2 {
		return f
	}
	pcm, err := clipSound(info)
	if err != nil || len(pcm) == 0 {
		log.Printf("teams: clip: %v", err)
		return f
	}
	secs := (len(pcm) + clipRate/2) / clipRate
	name := fmt.Sprintf("audio_message_%dm%02ds", secs/60, secs%60)
	if data, err := toAAC(ctx, wav(pcm, clipRate)); err == nil {
		return demo.Upload{Name: name + ".m4a", Data: data}
	} else if runtime.GOOS == "darwin" {
		log.Printf("teams: clip: %v", err)
	}
	return demo.Upload{Name: name + ".wav", Data: wav(thin(pcm, clipRate/wavRate), wavRate)}
}

// clipSound is a clip's sound in one channel. A packet that can't be read is
// silence as long as it was.
func clipSound(info *vclip.Info) ([]int16, error) {
	d, err := huddle.NewOpusDecoder(info.Channels)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	var out []int16
	for _, p := range info.Packets() {
		pcm, err := d.Decode(p)
		if err != nil {
			out = append(out, make([]int16, vclip.FrameSamples)...)
			continue
		}
		for i := 0; i+info.Channels <= len(pcm); i += info.Channels {
			s := 0
			for _, v := range pcm[i : i+info.Channels] {
				s += int(v)
			}
			out = append(out, int16(s/info.Channels))
		}
	}
	return out[min(max(info.PreSkip, 0), len(out)):], nil
}

// thin keeps one sample of every n, the mean of them: a plain low pass, enough
// for speech.
func thin(pcm []int16, n int) []int16 {
	out := make([]int16, 0, len(pcm)/n)
	for i := 0; i+n <= len(pcm); i += n {
		s := 0
		for _, v := range pcm[i : i+n] {
			s += int(v)
		}
		out = append(out, int16(s/n))
	}
	return out
}

// wav is mono sound as a file.
func wav(pcm []int16, rate int) []byte {
	var b bytes.Buffer
	size := uint32(2 * len(pcm))
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, 36+size)
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, binary.LittleEndian, struct {
		Size           uint32
		Format, Chans  uint16
		Rate, PerSec   uint32
		PerFrame, Bits uint16
	}{16, 1, 1, uint32(rate), uint32(2 * rate), 2, 16})
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, size)
	_ = binary.Write(&b, binary.LittleEndian, pcm)
	return b.Bytes()
}

// toAAC has macOS's own converter encode sound; other systems have none.
func toAAC(ctx context.Context, sound []byte) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, fmt.Errorf("no AAC here")
	}
	dir, err := os.MkdirTemp("", "tack-clip-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	from, to := filepath.Join(dir, "in.wav"), filepath.Join(dir, "out.m4a")
	if err := os.WriteFile(from, sound, 0o600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/afconvert", "-f", "m4af", "-d", "aac", "-b", "64000", from, to)
	cmd.WaitDelay = time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("afconvert: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return os.ReadFile(to)
}

// playable makes a document that is sound one the message plays: in Slack's
// player, and a recorded clip as one.
func playable(f *slack.File) {
	switch f.Filetype {
	case "m4a":
		f.Mimetype = "audio/mp4"
	case "mp3":
		f.Mimetype = "audio/mpeg"
	case "wav":
		f.Mimetype = "audio/wav"
	default:
		return
	}
	f.AAC = f.URLPrivate
	if m := clipFile.FindStringSubmatch(f.Name); m != nil {
		mins, _ := strconv.Atoi(m[1])
		secs, _ := strconv.Atoi(m[2])
		f.Subtype, f.DurationMS = "slack_audio", (mins*60+secs)*1000
	}
}
