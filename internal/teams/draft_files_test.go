package teams

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	vclip "github.com/some-du6e/clack/internal/clip"
)

// toDraft uploads data as the composer does, and has ch's draft carry it.
func toDraft(t *testing.T, b *Bridge, call func(string, ...string) map[string]any, ch, name, mime, subtype, text string, data []byte) {
	t.Helper()
	r := call("files.getUploadURL", "filename", name, "length", strconv.Itoa(len(data)), "subtype", subtype)
	id, _ := r["file"].(string)
	var form bytes.Buffer
	m := multipart.NewWriter(&form)
	part, _ := m.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="` + name + `"`}, "Content-Type": {mime}})
	_, _ = part.Write(data)
	m.Close()
	res, err := http.Post(r["upload_url"].(string), m.FormDataContentType(), &form)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("%v: %v", res, err)
	}
	res.Body.Close()
	call("files.completeUpload", "files", `[{"id":"`+id+`","title":"`+name+`","subtype":"`+subtype+`"}]`)
	blocks := `[]`
	if text != "" {
		blocks = `[{"type":"rich_text","elements":[{"type":"rich_text_section","elements":[{"type":"text","text":"` + text + `"}]}]}]`
	}
	if r := call("drafts.create", "client_msg_id", "m-"+id, "blocks", blocks, "file_ids", `["`+id+`"]`, "destinations", `[{"channel_id":"`+ch+`"}]`); r["ok"] != true {
		t.Fatal(r)
	}
}

// What was attached and not sent is there again at the next start, on the disk only
// sealed, and goes from it once no draft has it.
func TestDraftFiles(t *testing.T) {
	dir := t.TempDir()
	state, files, key := filepath.Join(dir, "state.json"), filepath.Join(dir, "drafts"), bytes.Repeat([]byte{7}, 32)
	on := func() []string {
		es, _ := os.ReadDir(files)
		var out []string
		for _, e := range es {
			out = append(out, e.Name())
		}
		return out
	}
	var call func(string, ...string) map[string]any
	run := func(key []byte) *Bridge {
		t.Helper()
		b, _, c := serve(t)
		call = c
		b.Keep(state)
		if err := b.KeepDraftFiles(files, key); err != nil {
			t.Fatal(err)
		}
		return b
	}
	clip := bytes.Repeat([]byte("the clip "), 4000)
	var cover bytes.Buffer
	if err := png.Encode(&cover, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	vclip.KeepPosterJPEG(clip, cover.Bytes())
	b := run(key)
	ch, _ := b.idOf(chatID)
	toDraft(t, b, call, ch, "clip.mp4", "video/mp4", "slack_video", "", clip)
	toDraft(t, b, call, ch, "notes.txt", "text/plain", "", "see this", []byte("the notes"))
	b.save()
	if n := on(); len(n) != 3 { // and the clip's picture
		t.Fatalf("on the disk: %v", n)
	}
	for i := range 20 { // other clips since: that one's isn't at hand anymore
		vclip.KeepPosterJPEG([]byte{byte(i)}, []byte("x"))
	}
	for _, n := range on() {
		if raw, _ := os.ReadFile(filepath.Join(files, n)); bytes.Contains(raw, []byte("the clip")) || bytes.Contains(raw, []byte("the notes")) {
			t.Errorf("%s is in the clear", n)
		}
	}
	was := on()
	b.save()
	if n := on(); strings.Join(n, " ") != strings.Join(was, " ") {
		t.Errorf("saved again: %v, then %v", was, n)
	}

	b = run(key)
	fs := b.Session().FS
	ds := fs.KeptDrafts()
	if len(ds) != 2 || len(ds[0].FileIDs) != 1 || len(ds[1].FileIDs) != 1 {
		t.Fatalf("the next start: %+v", ds)
	}
	f, _ := fs.File(ds[0].FileIDs[0])
	if f.Title != "clip.mp4" || f.Subtype != "slack_video" || f.Size != int64(len(clip)) || !bytes.Equal(f.Data(), clip) {
		t.Errorf("the clip is %q, %q, %d bytes", f.Title, f.Subtype, f.Size)
	}
	if got := vclip.Poster(clip); !bytes.Equal(got, cover.Bytes()) {
		t.Errorf("it is sent with a picture of %d bytes", len(got))
	}
	if got, err := b.Session().Fetch(t.Context(), fs.URL+"img/cover/"+f.ID+".jpg"); err != nil || !bytes.Equal(got, cover.Bytes()) {
		t.Errorf("its tile has %d bytes, %v", len(got), err)
	}
	at := fs.URL + "files-pri/" + f.ID + "/clip.mp4"
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	res, info, err := c.DownloadRange(t.Context(), at, 5, -1)
	if err != nil {
		t.Fatal(err)
	}
	played, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !info.Seekable || info.Total != int64(len(clip)) || !bytes.Equal(played, clip[5:]) {
		t.Errorf("its tile plays %d bytes: %+v", len(played), info)
	}
	if res, err = http.Get(at); err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("anybody can have it: %v, %v", res, err)
	}

	// one draft goes, and its file with it
	call("drafts.delete", "draft_id", ds[1].ID, "skip_file_deletion", "true")
	b.save()
	if n := on(); len(n) != 2 {
		t.Errorf("after one was deleted: %v", n)
	}

	// not kept anymore: this run has it still, the next doesn't
	if err := b.KeepDraftFiles(files, nil); err != nil {
		t.Fatal(err)
	}
	b.save()
	if f, _ = fs.File(ds[0].FileIDs[0]); !bytes.Equal(f.Data(), clip) || len(on()) != 0 {
		t.Errorf("turned off: %d bytes here, %v on the disk", len(f.Data()), on())
	}
	if err := b.KeepDraftFiles(files, key); err != nil {
		t.Fatal(err)
	}
	b.save()
	if n := on(); len(n) != 2 {
		t.Errorf("turned on again: %v", n)
	}

	// a start that can't read them has no empty file to send
	b = run(nil)
	if ds = b.Session().FS.KeptDrafts(); len(ds) != 0 {
		t.Errorf("without the key: %+v", ds)
	}
}

// A file that is no longer where it was kept isn't sent empty.
func TestDraftFileGone(t *testing.T) {
	dir := t.TempDir()
	state, files, key := filepath.Join(dir, "state.json"), filepath.Join(dir, "drafts"), bytes.Repeat([]byte{7}, 32)
	b, _, call := serveRemoteAs(t, true)
	b.Keep(state)
	_ = b.KeepDraftFiles(files, key)
	ch, _ := b.idOf(chatID)
	toDraft(t, b, call, ch, "notes.txt", "text/plain", "", "", []byte("the notes"))
	b.save()

	b, p, call := serveRemoteAs(t, true)
	b.Keep(state)
	_ = b.KeepDraftFiles(files, key)
	ds := b.Session().FS.KeptDrafts()
	if len(ds) != 1 || len(ds[0].FileIDs) != 1 {
		t.Fatalf("the next start: %+v", ds)
	}
	if err := os.RemoveAll(files); err != nil {
		t.Fatal(err)
	}
	dm, _ := b.idOf(chatID)
	if r := call("files.share", "files", ds[0].FileIDs[0], "channel", dm, "client_msg_id", "aaaa"); r["ok"] == true || p.count("/messages") != 0 {
		t.Errorf("sent: %v", r)
	}
}

// A picture of a draft shows at the next start, and only inside the app.
func TestDraftPicture(t *testing.T) {
	dir := t.TempDir()
	state, files, key := filepath.Join(dir, "state.json"), filepath.Join(dir, "drafts"), bytes.Repeat([]byte{7}, 32)
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	b, _, call := serve(t)
	b.Keep(state)
	_ = b.KeepDraftFiles(files, key)
	ch, _ := b.idOf(chatID)
	toDraft(t, b, call, ch, "a.png", "image/png", "", "", pic.Bytes())
	b.save()

	b, _, call = serve(t)
	b.Keep(state)
	_ = b.KeepDraftFiles(files, key)
	r := call("drafts.list", "is_active", "true")
	d, _ := r["drafts"].([]any)[0].(map[string]any)
	f, _ := d["files"].([]any)[0].(map[string]any)
	at, _ := f["thumb_360"].(string)
	if got, err := b.Session().Fetch(t.Context(), at); err != nil || !bytes.Equal(got, pic.Bytes()) || f["original_w"] != 40. {
		t.Errorf("%s: %d bytes, %v; %v", at, len(got), err, f["original_w"])
	}
	if res, err := http.Get(at); err != nil || res.StatusCode != http.StatusNotFound {
		t.Errorf("anybody can have it: %v, %v", res, err)
	}
	c, err := b.Session().NewClient()
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Download(t.Context(), at) // the message field's way
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if !bytes.Equal(got, pic.Bytes()) {
		t.Errorf("the message field has %d bytes of it", len(got))
	}
}
