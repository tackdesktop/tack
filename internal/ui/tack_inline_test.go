package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/imgcache"
	"github.com/some-du6e/clack/internal/media/mediatest"
	"github.com/some-du6e/clack/internal/slack"
	"github.com/some-du6e/clack/internal/ui/messages"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// drawnPicture is a picture of w by h, a few hills under a sky.
func drawnPicture(t *testing.T, w, h int) []byte {
	t.Helper()
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{uint8(120 + 90*y/h), uint8(170 + 40*y/h), 235, 255}
			for i, top := range []int{h * 5 / 10, h * 7 / 10} {
				d := (x+i*w/3)%(w/2) - w/4
				if y > top+d*d*4*h/10/(w*w/16+1)/2 {
					c = color.RGBA{uint8(60 - 20*i), uint8(140 - 40*i), uint8(110 - 30*i), 255}
				}
			}
			m.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A picture and a video attached as documents are in the conversation as Slack's
// own: the picture opens whole in the viewer, and the video plays there, read a
// part at a time. With TACK_INLINE_SHOTS_DIR they are drawn.
func TestTackInlineFiles(t *testing.T) {
	fakeVideos(t)
	size, scale := image.Pt(1440, 1000), float32(1)
	dir := os.Getenv("TACK_INLINE_SHOTS_DIR")
	if dir != "" {
		size, scale = image.Pt(2560, 1800), 2
	}
	e, s, _ := tackWindow(t, "pt-BR", size, scale)
	const docs = "https://contoso.sharepoint.com/sites/time/Docs/"
	var mu sync.Mutex
	var fetched, read []string
	e.a.th.Images.(*imgcache.Cache).SetFetcher(func(ctx context.Context, raw string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasPrefix(raw, docs):
			fetched = append(fetched, raw)
			return drawnPicture(t, 1600, 900), nil
		case strings.HasSuffix(raw, "/wide"):
			return drawnPicture(t, 800, 450), nil
		case strings.HasSuffix(raw, "/tall"):
			return drawnPicture(t, 405, 720), nil
		}
		return s.Fetch(ctx, raw)
	})
	c := e.a.Core()
	c.Stored = func(_ context.Context, link string, off int64) (io.ReadCloser, slack.RangeInfo, error) {
		mu.Lock()
		defer mu.Unlock()
		read = append(read, link)
		film := mediatest.GreyGreyRed
		if strings.HasSuffix(link, ".png") {
			film = drawnPicture(t, 160, 90)
		}
		return io.NopCloser(bytes.NewReader(film[off:])), slack.RangeInfo{Status: 206, Start: off, Total: int64(len(film)), Seekable: true}, nil
	}

	dm, user := "", ""
	for _, id := range c.S.ConvIDs() {
		cv, _ := c.Conv(id)
		if u, ok := c.User(cv.User); ok && cv.Kind == "im" && strings.HasPrefix(u.RealName, "Elisa") {
			dm, user = id, cv.User
		}
	}
	e.openChannel(dm)
	e.until("the messages", 20*time.Second, func() bool { return e.loadedMessages(dm) > 0 })
	doc := slack.File{Mode: "external", IsExternal: true, ExternalType: "onedrive"}
	picture, video := doc, doc
	picture.ID, picture.Name, picture.Title, picture.Filetype, picture.Mimetype, picture.PrettyType = "FPIC", "tela.png", "tela.png", "png", "image/png", "PNG"
	picture.URLPrivate, picture.Thumb360, picture.Thumb720 = docs+"tela.png", "https://pictures.example/wide", "https://pictures.example/wide"
	picture.OriginalW, picture.OriginalH, picture.Thumb360W, picture.Thumb360H, picture.Thumb720W, picture.Thumb720H = 1600, 900, 1600, 900, 1600, 900
	video.ID, video.Name, video.Title, video.Filetype, video.Mimetype, video.PrettyType = "FVID", "demo.mp4", "demo.mp4", "mp4", "video/mp4", "MP4"
	video.URLPrivate, video.MP4, video.ThumbVideo = docs+"demo.mp4", docs+"demo.mp4", "https://pictures.example/tall"
	video.Video, video.OriginalW, video.OriginalH, video.ThumbVideoW, video.ThumbVideoH = &slack.FileVideo{Outputs: json.RawMessage(`["mp4"]`)}, 1280, 720, 1280, 720
	pic := s.World.Receive(dm, slack.Message{User: user, Text: "Ficou assim:", Files: []slack.File{picture}})
	vid := s.World.Receive(dm, slack.Message{User: user, Text: "E funcionando:", Files: []slack.File{video}})
	tile := func(ts string) (out messages.FileRect) {
		t.Helper()
		e.until("the tile", 15*time.Second, func() bool {
			rs := rectsOf(e.channelFiles(dm), ts)
			if len(rs) == 1 {
				out = rs[0]
			}
			return len(rs) == 1
		})
		return out
	}
	wide := tile(vid)
	// what its file says of it comes once it is on screen
	s.World.Change(dm, vid, func(m *slack.Message) {
		f := m.Files[0]
		f.OriginalW, f.OriginalH, f.ThumbVideoW, f.ThumbVideoH, f.DurationMS = 405, 720, 405, 720, 3000
		m.Files = []slack.File{f}
	})
	e.until("the video's own shape", 10*time.Second, func() bool { r := tile(vid).R; return r.Dx() < wide.R.Dx() && r.Dy() > r.Dx() })
	e.settle(500 * time.Millisecond)
	p := tile(pic)
	if !p.File.IsImage || p.R.Dx() < p.R.Dy() {
		t.Errorf("the picture's tile: %v %+v", p.R, p.File)
	}
	if dir != "" {
		e.shotTo(t, dir, "inline")
	}

	// the pointer on the picture: it downloads, with the progress Slack shows
	got := t.TempDir()
	oldDir := popups.ChooseDownloadDir
	popups.ChooseDownloadDir = func() (string, bool, error) { return got, true, nil }
	t.Cleanup(func() { popups.ChooseDownloadDir = oldDir })
	e.videoHover(mid(p.R), 200*time.Millisecond)
	e.settle(300 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "inline-hover")
	}
	popups.DownloadFile(e.a, p.File)
	e.until("the download", 10*time.Second, func() bool {
		d, ok := c.Downloads().Get("FPIC")
		return ok && d.State == core.DownloadCompleted
	})
	if left, _ := os.ReadDir(got); len(left) != 1 || left[0].Name() != "tela.png" {
		t.Errorf("downloaded %v", left)
	}

	state := func() (playing bool) {
		st, _ := e.a.vids.TileState("channel", dm, vid, "FVID")
		return st.Playing && !st.Loading
	}
	e.clickAt(mid(tile(vid).R), time.Second)
	e.until("the video plays", 15*time.Second, state)
	e.settle(300 * time.Millisecond)
	if dir != "" {
		e.shotTo(t, dir, "inline-playing")
	}
	mu.Lock()
	if !slices.Contains(read, docs+"demo.mp4") {
		t.Errorf("it read %v", read)
	}
	mu.Unlock()
	e.clickAt(mid(tile(vid).R), 3*time.Second)
	e.until("it stops", 5*time.Second, func() bool { return !state() })

	e.clickAt(mid(tile(pic).R), 5*time.Second)
	e.until("the picture whole", 10*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		_, open := topOverlay[*popups.Lightbox](e.a)
		return open && len(fetched) > 0
	})
	e.settle(600 * time.Millisecond)
	if fetched[0] != docs+"tela.png" {
		t.Errorf("the viewer asked for %v", fetched)
	}
	if got := strings.Join(e.drawnFrame(), "\n"); !strings.Contains(got, "em uma mensagem direta – tela.png") {
		t.Errorf("the viewer's line isn't in the viewer's language:\n%s", got)
	}
	if dir != "" {
		e.shotTo(t, dir, "inline-viewer")
	}
}
