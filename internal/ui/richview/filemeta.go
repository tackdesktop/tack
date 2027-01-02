package richview

import (
	"image"
	"strings"

	"gioui.org/font"

	"github.com/some-du6e/clack/internal/expandable"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/richtext"
	"github.com/some-du6e/clack/internal/ui/uipref"
)

// The line above a message's files in channels and threads: Slack's
// FilesMetaTextWrapper, which MessageFiles wraps around the gallery
// whenever shouldUseCompactStack is unset (the message pane and threads
// never set it). .c-message_kit__file__meta: 13px text in
// foreground_max .7, flex and centred in a 22px line (measured on
// Karim's screenshot of Slack), 4px under it; then a non-breaking space
// and the collapse button (caret-down-filled / caret-right-filled, 1em,
// the text color).
//
//	the file's owner and " | " first when someone other than the sender
//	  owns the one file (renderUploader: "BetterClient | Canvas")
//	one image, snippet or video, or any collapsed file: its title
//	one other file, expanded: pretty_type ("PDF"; "Video", "Audio",
//	  "Post" for Arugula; an app's email "Email", or "Email from
//	  {appName}" when the file names the app)
//	several files: "N attachments", and after the button, where two or
//	  more can be downloaded, a 1px line and "Download all"
//	  (maybeRenderDownloadAllButton)
//
// The button toggles the files' expandable (getExpandableKey("files",
// ts, {fileIds, viewContext}) in the expandables store, expander.go):
// collapsed, only the line is left. With no state yet, files are
// expanded unless the sender is an unverified outsider in a DM
// (collapseFromUnverifiedUser) or one is an image and
// expand_internal_inline_imgs is off (FilesMetaTextWrapper's
// isExpanded); toggleExpanded sets the opposite of what shows.

// fileMetaLineH is the meta line's height (dp).
const fileMetaLineH = 22

// filesKey is the files' expandables key: getExpandableKey("files", ts,
// {fileIds, viewContext}), the message's ts and the view's context; ""
// in a doc drawn without a message ts (filesLocalKey).
func (l *lay) filesKey(files []*richtext.File) string {
	ids := make([]string, len(files))
	for i, f := range files {
		ids[i] = f.ID
	}
	return expandable.Key(expandable.Files, l.opts.TS, expandable.Opts{FileIDs: ids, ViewContext: l.opts.ViewContext})
}

// filesLocalKey is the files' toggle in the View's own state, in a doc
// drawn without a message ts (a plugin's Blocks host, kit content), where
// the store has no key for them: set, the files show the opposite of
// their default.
func filesLocalKey(files []*richtext.File) string {
	ids := make([]string, len(files))
	for i, f := range files {
		ids[i] = f.ID
	}
	return "files:" + strings.Join(ids, "_")
}

// filesExpanded is FilesMetaTextWrapper's isExpanded: the key's state,
// else filesDefault; without a key the View's toggle of the default.
func (l *lay) filesExpanded(files []*richtext.File) bool {
	k := l.filesKey(files)
	if k == "" {
		return l.filesDefault(files) != l.collapsed[filesLocalKey(files)]
	}
	if on, ok := xp().Expanded(k); ok {
		return on
	}
	return l.filesDefault(files)
}

// filesDefault is isExpanded with no state: collapsed for an unverified
// outsider's files in a DM or when one is an image and
// expand_internal_inline_imgs is off.
func (l *lay) filesDefault(files []*richtext.File) bool {
	if l.filesFromUnverified() {
		return false
	}
	for _, f := range files {
		if f.IsImage && uipref.Get().NoInternalImgs {
			return false
		}
	}
	return true
}

// filesFromUnverified is FilesMetaTextWrapper's collapseFromUnverifiedUser.
func (l *lay) filesFromUnverified() bool {
	return l.opts.Sender != "" && xp().CollapseFromUnverifiedUser(l.opts.Sender, l.opts.Channel)
}

// filesDisclosure is shouldShowUnverifiedDisclosure: collapsed by the
// unverified rule, with no state of the viewer's.
func (l *lay) filesDisclosure(files []*richtext.File) bool {
	k := l.filesKey(files)
	if k == "" { // no key: "just show this one" would have nothing to set
		return false
	}
	if _, ok := xp().Expanded(k); ok {
		return false
	}
	return l.filesFromUnverified()
}

// fileMetaText is renderMetaText for the files.
func fileMetaText(files []*richtext.File, expanded bool) string {
	return fileMetaTextFor(files, expanded, false)
}

// fileMetaTextFor is fileMetaText with new_email_rendering off (emailV1).
func fileMetaTextFor(files []*richtext.File, expanded, emailV1 bool) string {
	if len(files) != 1 {
		return attachmentsText(len(files))
	}
	f := files[0]
	if f.IsImage || f.IsSnippet || f.IsVideo || !expanded {
		return firstNonEmptyStr(f.Title, f.Name)
	}
	switch {
	case f.IsAudio:
		return i18n.L("Audio")
	case f.Email != nil && f.Email.AppID != "":
		// renderEmailMetaText: "Email" with new_email_rendering on and no
		// app_name, else "Email from {appName}", the app named or
		// "Unknown email app"
		if !emailV1 && f.Email.AppName == "" {
			return i18n.T("files", "Email")
		}
		app := f.Email.AppName
		if app == "" {
			app = i18n.T("files", "Unknown email app")
		}
		return i18n.T("files", "Email from {appName}", "appName", app)
	case f.PrettyType == "Arugula":
		return "Post"
	case richtext.IsCanvasFile(f): // renderSingleFileTitle: isCanvas
		return "Canvas"
	case f.PrettyType != "":
		return f.PrettyType
	}
	return i18n.L("file")
}

func attachmentsText(n int) string {
	return i18n.T("files", "{fileCount, plural, =1 {attachment} other {# attachments}}", "fileCount", n)
}

func firstNonEmptyStr(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// fileMeta lays out the meta line for files at (x, y) and returns its
// height (with the 4px under it) and whether the files are shown.
func (l *lay) fileMeta(files []*richtext.File, x, y, w int) (int, bool) {
	return l.fileMetaWith(files, 0, x, y, w)
}

// fileMetaWith is fileMeta with wos work object cards in the gallery
// too (work_objects_rearrangement): renderMetaText counts them, "{n}
// attachments" for more than one item.
func (l *lay) fileMetaWith(files []*richtext.File, wos, x, y, w int) (int, bool) {
	p := &l.st.Palette
	expanded := l.filesExpanded(files)
	lineH := l.dp(fileMetaLineH)
	fs := flowStyle{face: font.Font{Typeface: l.st.Face}, size: l.sp(13), lineH: lineH, col: p.Text2,
		emoji: l.dp(16), maxLines: 1, ellipsis: true}
	label := fileMetaTextFor(files, expanded, l.st.emailV1)
	if wos > 0 {
		label = attachmentsText(len(files) + wos)
	}
	k := l.faceFor(fs.face, fs.size, 0)
	if l.curPart != 0 {
		k = l.partFace(k, l.curPart)
	}
	before := float32(0) // what is drawn ahead of the label
	if f := files[0]; len(files) == 1 && wos == 0 && f.Uploader != "" {
		// renderUploader: the owner (a member link in the text's color)
		// and the separator (sk_primary_foreground .33)
		ut := l.d.addTarget(target{kind: tUser, id: f.UploaderID, underline: true})
		l.addText(f.Uploader, &fs, k, fs.col, 0, -1, ut)
		l.addText(" | ", &fs, k, rgba(p.Text.R, p.Text.G, p.Text.B, 0.33), 0, -1, -1)
		before = l.measure(f.Uploader+" | ", k)
	}
	if f := files[0]; len(files) == 1 && wos == 0 && isEmailFile(f) && f.Email.Title != nil && !expanded {
		l.addSpans(f.Email.Title, &fs) // a collapsed email's title, its emoji as images
	} else {
		l.addText(label, &fs, k, fs.col, 0, -1, -1)
	}
	n0, most := len(l.d.frags), max(w-l.dp(24), l.dp(40))
	_, tw := l.flow(x, y, most, &fs)
	if before+l.measure(label, k) > float32(most) { // cut: the whole of it in its tooltip
		l.d.tips = append(l.d.tips, label)
		for i := n0; i < len(l.d.frags); i++ {
			l.d.frags[i].tip = int16(len(l.d.tips))
		}
	}
	endX := x + tw
	if n := len(l.d.lines); n > 0 {
		if ln := l.d.lines[n-1]; ln.f1 > ln.f0 {
			f := l.d.frags[ln.f1-1]
			endX = int(f.x + f.w + 0.999)
		}
	}
	l.plainAdd("\n")
	// the button: an 8x7 caret 11.5px after the text, on the x-height;
	// toggleExpanded sets the opposite of what shows
	var tg int16
	if k := l.filesKey(files); k != "" {
		tg = l.d.addTarget(target{kind: tExpandable, id: k, on: !expanded})
	} else {
		tg = l.d.addTarget(target{kind: tCollapse, key: filesLocalKey(files)}) // the View's toggle
	}
	l.d.targets[tg].says = toggleSaid(len(files) + wos)
	cx := endX + l.dp(11.5) + l.dp(4)
	cy := y + lineH/2 + l.dp(1)
	kind, cr := bCaret, image.Rect(cx-l.dp(4), cy-l.dp(3), cx+l.dp(4), cy+l.dp(4))
	if !expanded {
		kind, cr = bCaretRight, image.Rect(cx-l.dp(3), cy-l.dp(4), cx+l.dp(4), cy+l.dp(4))
	}
	l.d.boxes = append(l.d.boxes, box{kind: kind, r: cr, fill: p.Text, target: -1})
	l.d.hits = append(l.d.hits, hit{r: image.Rect(cx-l.dp(8), y, cx+l.dp(8), y+lineH), t: tg})
	l.downloadAll(files, &fs, cx+l.dp(6.5), y, x+w, lineH)
	return lineH + l.dp(4), expanded
}

// downloadAll is maybeRenderDownloadAllButton from x on, where two of the files or more can
// be: .c-message_kit__file__meta__download_all, 8px after the collapse button, a 1px otl-ter
// line less 8px than the line's height, and 8px on the unstyled button: the 1em download
// icon, 4px and the words in the line's color, 4px at the sides, surf-pry under the pointer.
func (l *lay) downloadAll(files []*richtext.File, fs *flowStyle, x, y, end, lineH int) {
	var all []*richtext.File
	for _, f := range files {
		if downloadable(f) {
			all = append(all, f)
		}
	}
	if len(all) < 2 {
		return
	}
	says, ic, pad := i18n.T("files", "Download all"), l.dp(13), l.dp(4)
	x += l.dp(8)
	at := x + l.dp(8)
	words := at + pad + ic + l.dp(4)
	r := image.Rect(at, y, words+int(l.measure(says, l.faceFor(fs.face, fs.size, 0))+.999)+pad, y+lineH)
	if r.Max.X > end {
		return
	}
	l.d.boxes = append(l.d.boxes, box{kind: bFill, r: image.Rect(x, y+l.dp(4), x+max(1, l.dp(1)), y+lineH-l.dp(4)), fill: l.tok("otl-ter"), target: -1})
	tg := l.d.addTarget(target{kind: tDownloadAll, files: all})
	l.d.boxes = append(l.d.boxes, box{kind: bFill, r: r, radius: l.dp(4), target: tg, hover: l.tok("surf-pry")})
	l.d.hits = append(l.d.hits, hit{r: r, t: tg})
	top := y + (lineH-ic)/2
	l.d.imgs = append(l.d.imgs, imgPrim{r: image.Rect(at+pad, top, at+pad+ic, top+ic), url: iconURL + "download", target: -1, px: ic, tint: fs.col})
	plain := *fs
	plain.noSelect = true
	n := len(l.d.frags)
	l.plainFlow(says, words, y, r.Max.X-words+l.dp(2), &plain, tg)
	l.d.tips = append(l.d.tips, i18n.T("files", "{fileCount, plural, =1 {Attachment} other {# attachments}} available to download", "fileCount", len(all)))
	for i := n; i < len(l.d.frags); i++ {
		l.d.frags[i].tip = int16(len(l.d.tips))
	}
}
