package richview

import (
	"cmp"
	"image"
	"strings"

	"gioui.org/f32"
	"gioui.org/op"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/aloud"
)

// toggleSaid is what the button that hides and shows n files is called
// (FilesMetaTextWrapper's aria-label).
func toggleSaid(n int) string {
	return i18n.T("files", "{fileCount, plural, =1 {Toggle attachment} other {Toggle # attachments}}", "fileCount", n)
}

// longestSaid is how much of a card is said as its button's name: all of it is read in
// the message.
const longestSaid = 120

// readParts has a screen reader find by itself each thing that can be clicked in the text
// (a link, a mention, a file, a picture, a button), which it only hears in the message
// otherwise. Options.Parts turns it on: where all of a row opens something, as a search
// result does, the row is the button.
func (v *View) readParts(ops *op.Ops) {
	d := &v.d
	type part struct {
		at     image.Rectangle
		line   int32
		p0, p1 int32
		loose  []string // words that aren't of the message's text
	}
	parts := make([]part, len(d.targets))
	for i := range d.frags {
		f := &d.frags[i]
		if f.target < 0 || int(f.target) >= len(parts) {
			continue
		}
		p, r := &parts[f.target], fragRect(f)
		if f.kind == fImage {
			r = image.Rect(int(f.x), f.top, int(f.x)+f.size, f.bot)
		}
		switch { // a click is in the middle, so it is where the link starts, and not all it runs over
		case p.at.Empty():
			p.at, p.line = r, f.line
		case p.line == f.line:
			p.at = p.at.Union(r)
		}
		switch {
		case f.p0 >= 0 && f.p1 > f.p0:
			if p.p1 == 0 {
				p.p0 = f.p0
			}
			p.p0, p.p1 = min(p.p0, f.p0), max(p.p1, f.p1)
		case f.sh != nil:
			p.loose = append(p.loose, f.sh.str)
		}
	}
	for _, h := range d.hits {
		if h.t >= 0 && int(h.t) < len(parts) && parts[h.t].at.Empty() {
			parts[h.t].at = h.r
		}
	}
	for i := range parts {
		p, t := &parts[i], int16(i)
		if p.at.Empty() || v.targetAt(f32.Pt(float32(p.at.Min.X+p.at.Max.X)/2, float32(p.at.Min.Y+p.at.Max.Y)/2)) != t {
			continue
		}
		said := ""
		if p.p1 > p.p0 && int(p.p1) <= len(d.plain) {
			said = string(d.plain[p.p0:p.p1])
		}
		if said = v.partSaid(t, cmp.Or(said, strings.Join(p.loose, " ")), p.at); said == "" {
			continue
		}
		off := op.Offset(p.at.Min).Push(ops)
		aloud.Part(ops, p.at.Size(), said)
		off.Pop()
	}
}

// partSaid names target t, whose own words are words, "" for what isn't to be found.
func (v *View) partSaid(t int16, words string, at image.Rectangle) string {
	tg := &v.d.targets[t]
	if tg.cardOnly || tg.menuOnly || tg.kind == tDate {
		return ""
	}
	if tg.says != "" {
		return tg.says
	}
	if words = strings.Join(strings.Fields(words), " "); words != "" {
		return words
	}
	switch tg.kind {
	case tImage:
		if tg.img != nil {
			return cmp.Or(tg.img.Alt, tg.img.Title, i18n.T("files", "Image"))
		}
	case tFile:
		if tg.file != nil {
			return fileSaid(tg.file)
		}
	case tCollapse:
		if tg.img != nil {
			return toggleSaid(1)
		}
	case tExpandable:
		return toggleSaid(1)
	case tTranscript:
		if tg.id == "" {
			return i18n.T("stories_av", "View transcript")
		}
		return i18n.T("stories_av", "Remove transcript")
	case tRemove, tRemoveFile:
		for i := range v.d.removes {
			if r := &v.d.removes[i]; r.del == t {
				return cmp.Or(r.tip, i18n.T("inline_attachments", "Remove preview"))
			}
		}
	case tCard, tWorkObject, tContact:
		return v.saidIn(at)
	}
	return ""
}

// fileSaid is what a picture shows, if who sent it wrote that, or the file's name.
func fileSaid(f *richtext.File) string {
	alt := ""
	if f.IsImage && f.Thumb != nil {
		alt = f.Thumb.Alt
	}
	return cmp.Or(alt, f.Title, f.Name, f.PrettyType)
}

// saidIn is what is written in the card at r.
func (v *View) saidIn(r image.Rectangle) string {
	var b strings.Builder
	for i := range v.d.frags {
		f := &v.d.frags[i]
		if f.kind != fText || f.sh == nil || !fragRect(f).In(r) {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		if b.WriteString(f.sh.str); b.Len() > longestSaid {
			b.WriteString("…")
			break
		}
	}
	return b.String()
}
