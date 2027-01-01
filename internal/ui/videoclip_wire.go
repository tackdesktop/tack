package ui

import (
	"bytes"
	"errors"
	"io"

	"gioui.org/io/system"

	vclip "github.com/some-du6e/clack/internal/clip"
	"github.com/some-du6e/clack/internal/huddle"
	"github.com/some-du6e/clack/internal/media"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/composer"
	"github.com/some-du6e/clack/internal/ui/huddleui"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// Record video clip (huddleui/clip_window.go), from a composer.

var _ composer.VideoClipHost = (*App)(nil)

// RecordVideoClip is composer.VideoClipHost: attach gets the clip, if there is one.
func (a *App) RecordVideoClip(attach func(vclip.VideoFile), closed func()) {
	agc, _ := a.HuddleAudioPrefs()
	a.huddles().RecordClip(a, huddleui.ClipOptions{
		AGC: agc, PlayCount: composer.ClipStartSound, OpenMic: composer.ClipDevice, Attach: attach, Closed: closed,
		Thumbs: a.Core().NotSlack,
		Save: func(f vclip.VideoFile) {
			popups.SaveBytes(a, &richtext.File{ID: "clip-" + f.Made.Format("20060102150405.000"), Name: f.Name, Title: f.Name, Mime: f.Mime, Type: "mp4", Size: int64(len(f.Data)), IsVideo: true}, f.Data)
		},
	})
}

// VideoClipOpen is whether its window is.
func (a *App) VideoClipOpen() bool { return a.recording() != nil }

// recording is the controller its window is of, nil for none.
func (a *App) recording() *huddleui.Controller {
	for _, h := range a.hud.controllers() {
		if h.ClipOpen() {
			return h
		}
	}
	return nil
}

// stepAside and stepBack are the platform's: the window leaves the display that is
// being recorded, and comes back.
var (
	stepAside func(display string) bool
	stepBack  func()
)

// StepAside is huddleui's: the window gets out of the way of a recording of display, if
// that is the one it is on.
func (a *App) StepAside(display string) {
	if stepAside != nil && stepAside(display) {
		return
	}
	// which one it is on can't be told: it is, where there is no other
	if s, err := huddle.ListShareSources(huddle.ShareScreen); err == nil && len(s) == 1 {
		a.aside.Store(true)
		a.perform(system.ActionMinimize)
	}
}

// StepBack is the end of it.
func (a *App) StepBack() {
	if stepBack != nil {
		stepBack()
	}
	if a.aside.Swap(false) {
		a.Raise()
	}
}

// openClip is openVideo of a clip that is being looked at.
func openClip(u string, off int64) (io.ReadCloser, media.Info, error) {
	b, ok := huddleui.ClipFile(u)
	if !ok || off < 0 || off > int64(len(b)) {
		return nil, media.Info{Total: -1}, errors.New("video: no such clip")
	}
	return io.NopCloser(bytes.NewReader(b[off:])), media.Info{Status: 206, Total: int64(len(b)), Seekable: true, ETag: u}, nil
}

// CloseVideoClip is composer.VideoClipHost's: the recording goes too.
func (a *App) CloseVideoClip() {
	if h := a.recording(); h != nil {
		h.CloseClip()
	}
}
