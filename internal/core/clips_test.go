package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/slack"
)

// Who may send a clip: the team has a preference for each kind, and another for the
// channels it shares with a company of somebody else's.
func TestClipsAllowed(t *testing.T) {
	_, a := dlFake(t)
	a.S.PutConv(slack.Conversation{ID: "C1", Name: "geral", IsChannel: true})
	a.S.PutConv(slack.Conversation{ID: "C2", Name: "fora", IsChannel: true, IsExtShared: true})
	for _, c := range []struct {
		prefs        string
		video, audio string // the channels that have it
	}{
		{"", "", ""},
		{"allow_video_clips", "C1", ""},
		{"allow_audio_clips", "", "C1"},
		{"allow_video_clips allow_video_clip_sharing_slack_connect allow_audio_clips", "C1 C2", "C1"},
		{"allow_video_clip_sharing_slack_connect allow_audio_clip_sharing_slack_connect", "", ""},
	} {
		prefs := map[string]json.RawMessage{}
		for _, p := range strings.Fields(c.prefs) {
			prefs[p] = json.RawMessage("true")
		}
		a.SetTeamPrefs(prefs)
		var video, audio []string
		for _, ch := range []string{"C1", "C2"} {
			if a.VideoClipsAllowed(ch) {
				video = append(video, ch)
			}
			if a.AudioClipsAllowed(ch) {
				audio = append(audio, ch)
			}
		}
		if strings.Join(video, " ") != c.video || strings.Join(audio, " ") != c.audio {
			t.Errorf("%s: video in %q, audio in %q", c.prefs, video, audio)
		}
	}
}

// A clip that is still only here goes to the download folder like any file does: under its
// own name, beside one that is there, and in the list of downloads.
func TestDownloadKeep(t *testing.T) {
	_, a := dlFake(t)
	dir := t.TempDir()
	in := func(context.Context) (string, error) { return dir, nil }
	f := richtext.File{ID: "clip-1", Name: "Vídeo - 2027-01-02 15.04.05.mp4", Mime: "video/mp4"}
	for i, want := range []string{"Vídeo - 2027-01-02 15.04.05.mp4", "Vídeo - 2027-01-02 15.04.05 (1).mp4"} {
		f.ID = "clip-" + string(rune('1'+i))
		if err := a.Downloads().Keep(DownloadRequest{ID: f.ID, File: f, Dir: in}, []byte{1, 2, byte(i)}); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, want))
		if err != nil || len(b) != 3 || b[2] != byte(i) {
			t.Errorf("%s: %v, %v", want, b, err)
		}
		d, ok := a.Downloads().Get(f.ID)
		if !ok || d.State != DownloadCompleted || d.Path != filepath.Join(dir, want) || d.Received != 3 || d.Progress() != 1 {
			t.Errorf("in the list: %+v, %v", d, ok)
		}
	}
	if names := dirNames(t, dir); len(names) != 2 {
		t.Errorf("the folder holds %v", names)
	}
	no := errors.New("no")
	if err := a.Downloads().Keep(DownloadRequest{ID: "x", File: f, Dir: func(context.Context) (string, error) { return "", no }}, nil); !errors.Is(err, no) {
		t.Errorf("without a folder: %v", err)
	}
	if err := a.Downloads().Keep(DownloadRequest{ID: "x", File: f, Dir: func(context.Context) (string, error) { return filepath.Join(dir, dirNames(t, dir)[0]), nil }}, nil); err == nil {
		t.Error("it went into a file")
	}
	if _, ok := a.Downloads().Get("x"); ok {
		t.Error("what failed is in the list")
	}
}
