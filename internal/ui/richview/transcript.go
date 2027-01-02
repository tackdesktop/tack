package richview

import (
	"image"

	"gioui.org/font"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
)

// Transcripts is optional on Media: how a clip's transcript begins, which the message shows
// under the player (MediaTranscriptPreview).
type Transcripts interface {
	// ShowsTranscript is whether f's shows at all.
	ShowsTranscript(f *richtext.File) bool
	// ViewTranscript opens the whole of it beside "View transcript" (win in window
	// coordinates, empty when unknown; view in the View's).
	ViewTranscript(f *richtext.File, win, view image.Rectangle)
	RemoveTranscriptPreview(f *richtext.File)
}

// transcriptPreview lays out, 8px under a clip, how its transcript begins: a quote of 13px text
// at .7, at most 500 wide, and "View transcript", with the x of an attachment left of it for
// whose clip it is.
func (l *lay) transcriptPreview(f *richtext.File, x, y, w int) int {
	tr, ok := l.opts.Media.(Transcripts)
	if !ok || f.TranscriptPreview == "" || !tr.ShowsTranscript(f) {
		return 0
	}
	top, bar, in := l.dp(8), l.dp(4), l.dp(16)
	w = min(w, l.dp(500))
	fs := l.small(l.st.Palette.Text)
	fs.col.A = uint8(float32(fs.col.A) * 0.7)
	fs.size, fs.lineH = l.sp(13), l.dp(18)
	said := f.TranscriptPreview + " "
	if f.TranscriptMore {
		said = f.TranscriptPreview + "… "
	}
	k := l.faceFor(fs.face, fs.size, 0)
	l.addText(said, &fs, k, fs.col, 0, -1, -1)
	t := l.d.addTarget(target{kind: tTranscript, file: f})
	l.addText(i18n.T("stories_av", "View transcript"), &fs, l.faceFor(font.Font{Typeface: l.st.Face}, fs.size, 0), l.st.Palette.Link, 0, -1, t)
	h, _ := l.flow(x+in, y+top, max(1, w-in), &fs)
	l.d.boxes = append(l.d.boxes, box{kind: bFill, r: image.Rect(x, y+top, x+bar, y+top+h), fill: l.st.Palette.QuoteBar, radius: l.dp(8), target: -1})
	if l.opts.Own {
		s := l.dp(20)
		r := image.Rect(x, y+top, x+w, y+top+h)
		br := image.Rect(x-s, r.Min.Y+l.dp(1), x, r.Min.Y+l.dp(1)+s)
		d := l.d.addTarget(target{kind: tTranscript, file: f, id: "remove"})
		l.d.hits = append(l.d.hits, hit{r: br, t: d})
		l.d.removes = append(l.d.removes, removeBtn{r: br, card: -1, del: d, cardTo: -1, rail: true, col: image.Rect(x-s, r.Min.Y, x, r.Max.Y),
			area: image.Rect(x-s, r.Min.Y, r.Max.X, r.Max.Y), tip: i18n.T("stories_av", "Remove transcript")})
	}
	return top + h
}

// loneFile is whether the file bs[i] is its message's only one.
func loneFile(bs []richtext.Block, i int) bool {
	is := func(i int) bool { return i >= 0 && i < len(bs) && bs[i].Kind == richtext.FileBlock }
	return is(i) && !is(i-1) && !is(i+1)
}

// transcriptClick is a click on "View transcript", or on its x.
func (v *View) transcriptClick(tg *target) {
	tr, ok := v.opts.Media.(Transcripts)
	if !ok || tg.file == nil {
		return
	}
	if tg.id == "remove" {
		tr.RemoveTranscriptPreview(tg.file)
		return
	}
	r, _ := v.targetRect(tg)
	at, win := v.actionRect(r)
	if win {
		tr.ViewTranscript(tg.file, at, r)
		return
	}
	tr.ViewTranscript(tg.file, image.Rectangle{}, at)
}
