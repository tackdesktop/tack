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
	"time"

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

// inDrafts are the files there are in dir, by name.
func inDrafts(dir string) (out []string) {
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if e.Name() != draftMark {
			out = append(out, e.Name())
		}
	}
	return out
}

// What was attached and not sent is there again at the next start, on the disk only
// sealed, and goes from it once no draft has it.
func TestDraftFiles(t *testing.T) {
	dir := t.TempDir()
	state, files, key := filepath.Join(dir, "state.json"), filepath.Join(dir, "drafts"), bytes.Repeat([]byte{7}, 32)
	on := func() []string { return inDrafts(files) }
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

	// it plays bit by bit, and isn't opened for each
	was = on()
	for _, n := range was {
		_ = os.Rename(filepath.Join(files, n), filepath.Join(dir, n))
	}
	if got, _ := c.Download(t.Context(), at); got == nil || got.StatusCode != http.StatusOK {
		t.Errorf("read again: %v", got)
	} else {
		got.Body.Close()
	}
	for _, n := range was {
		_ = os.Rename(filepath.Join(dir, n), filepath.Join(files, n))
	}

	// one draft goes, and at the next start its file has gone too
	call("drafts.delete", "draft_id", ds[1].ID, "skip_file_deletion", "true")
	b.save()
	b = run(key)
	fs, ds = b.Session().FS, b.Session().FS.KeptDrafts()
	if n := on(); len(n) != 2 || len(ds) != 1 {
		t.Fatalf("after one was deleted: %v, %+v", n, ds)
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

	// a start of who wants none kept has no empty file to send
	b = run(nil)
	if ds = b.Session().FS.KeptDrafts(); len(ds) != 0 {
		t.Errorf("not wanted: %+v", ds)
	}
}

// What a draft had is there for as long as it may be needed: while it is sent, which
// takes the draft away and gives it back when it fails, and while it is scheduled.
func TestDraftFileOnItsWay(t *testing.T) {
	dir := t.TempDir()
	state, files, key := filepath.Join(dir, "state.json"), filepath.Join(dir, "drafts"), bytes.Repeat([]byte{7}, 32)
	start := func() (*Bridge, *fakePage, func(string, ...string) map[string]any) {
		t.Helper()
		b, p, call := serveRemoteAs(t, true)
		b.Keep(state)
		if err := b.KeepDraftFiles(files, key); err != nil {
			t.Fatal(err)
		}
		return b, p, call
	}
	data := bytes.Repeat([]byte("the notes "), 400)
	b, _, call := start()
	dm, _ := b.idOf(chatID)
	toDraft(t, b, call, dm, "notes.txt", "text/plain", "", "see", data)
	b.save()

	b, p, call := start()
	d := b.Session().FS.KeptDrafts()[0]
	id, well, client := d.FileIDs[0], false, ""
	p.mu.Lock()
	p.hook = func(method, u, body string, _ bool) (int, string) {
		switch {
		case strings.HasSuffix(u, "/createUploadSession"):
			if !well {
				b.save() // the one of every few minutes
				return 500, ""
			}
			return 200, `{"uploadUrl":"https://contoso-my.sharepoint.com/up"}`
		case strings.HasSuffix(u, "/invite"):
			return 200, `{}`
		case strings.Contains(u, "/v1/users/ME/drafts") && method == "GET":
			return 200, `{"drafts":[{"id":"d1","clientmessageid":"` + client + `","draftType":"ScheduledDraft","content":"<p>see</p>","draftDetails":{"sendAt":1985753000123}}]}`
		case strings.Contains(u, "/v1/users/ME/drafts"):
			if _, rest, ok := strings.Cut(body, `"clientmessageid":"`); ok {
				client, _, _ = strings.Cut(rest, `"`)
			}
			return 200, `null`
		case method == "POST" && strings.HasSuffix(u, "/messages"):
			return 201, `{"OriginalArrivalTime":1785753000123}`
		}
		return 0, ""
	}
	p.mu.Unlock()
	works := func(on bool) { p.mu.Lock(); well = on; p.mu.Unlock() }
	again := func() string {
		t.Helper()
		r := call("drafts.create", "client_msg_id", "x", "blocks", string(d.Blocks), "file_ids", `["`+id+`"]`, "destinations", `[{"channel_id":"`+dm+`"}]`)
		n, _ := r["draft"].(map[string]any)["id"].(string)
		return n
	}
	call("drafts.delete", "draft_id", d.ID, "skip_file_deletion", "true")
	if r := call("files.share", "files", id, "channel", dm, "client_msg_id", "a1"); r["ok"] == true {
		t.Fatalf("it was sent: %v", r)
	}
	draft := again()
	b.save()

	works(true)
	at := time.Now().Add(time.Hour).Unix()
	set := func(at int64) map[string]any {
		return call("drafts.update", "draft_id", draft, "blocks", string(d.Blocks), "destinations", string(d.Destinations), "file_ids", `["`+id+`"]`, "date_scheduled", strconv.FormatInt(at, 10))
	}
	for _, at := range []int64{at, at + 600, 0} {
		if r := set(at); r["ok"] != true {
			t.Fatalf("for %d: %v", at, r)
		}
		b.save()
		if n := inDrafts(files); len(n) != 1 {
			t.Errorf("for %d: %v on the disk", at, n)
		}
	}

	call("drafts.delete", "draft_id", draft, "skip_file_deletion", "true")
	if r := call("files.share", "files", id, "channel", dm, "client_msg_id", "a2"); r["ok"] != true {
		t.Errorf("sent again: %v", r)
	}
	b.save()
	if n := inDrafts(files); len(n) != 0 {
		t.Errorf("sent, and still there: %v", n)
	}
}

// The draft of a message that failed has its file at the next start, too.
func TestDraftFileBack(t *testing.T) {
	dir := t.TempDir()
	state, files, key := filepath.Join(dir, "state.json"), filepath.Join(dir, "drafts"), bytes.Repeat([]byte{7}, 32)
	var call func(string, ...string) map[string]any
	start := func(key []byte) *Bridge {
		t.Helper()
		b, _, c := serve(t)
		call = c
		b.Keep(state)
		if key != nil {
			if err := b.KeepDraftFiles(files, key); err != nil {
				t.Fatal(err)
			}
		}
		return b
	}
	clip := bytes.Repeat([]byte("the draft "), 4000)
	b := start(key)
	ch, _ := b.idOf(chatID)
	toDraft(t, b, call, ch, "clip.bin", "application/octet-stream", "", "", clip)
	b.save()
	d := b.Session().FS.KeptDrafts()[0]
	call("drafts.delete", "draft_id", d.ID, "skip_file_deletion", "true")
	b.save()
	call("drafts.create", "client_msg_id", "again", "blocks", "[]", "file_ids", `["`+d.FileIDs[0]+`"]`, "destinations", `[{"channel_id":"`+ch+`"}]`)
	b.save()
	has := func(b *Bridge) []byte {
		t.Helper()
		ds := b.Session().FS.KeptDrafts()
		if len(ds) != 1 || len(ds[0].FileIDs) != 1 {
			t.Fatalf("the drafts: %+v", ds)
		}
		f, _ := b.Session().FS.File(ds[0].FileIDs[0])
		return f.Data()
	}
	if b = start(key); !bytes.Equal(has(b), clip) {
		t.Error("the next start hasn't the file")
	}

	// a start the keychain didn't answer: it says what it has, sends nothing empty, and
	// loses nothing
	b = start(nil)
	if n := has(b); len(n) != 0 {
		t.Errorf("read without the key: %d bytes", len(n))
	}
	if r := call("files.share", "files", b.Session().FS.KeptDrafts()[0].FileIDs[0], "channel", ch, "client_msg_id", "a"); r["ok"] == true {
		t.Errorf("sent empty: %v", r)
	}
	toDraft(t, b, call, ch, "later.txt", "text/plain", "", "", []byte("later"))
	b.save()
	if err := b.KeepDraftFiles(files, key); err != nil { // it answered
		t.Fatal(err)
	}
	b.save()
	if n := inDrafts(files); len(n) != 2 {
		t.Errorf("on the disk: %v", n)
	}
	call("drafts.delete", "draft_id", b.Session().FS.KeptDrafts()[1].ID)
	if !bytes.Equal(has(b), clip) {
		t.Error("with the key again it hasn't the file")
	}
	b.save()

	// another key: nobody reads those again
	b = start(bytes.Repeat([]byte{9}, 32))
	if ds := b.Session().FS.KeptDrafts(); len(ds) != 0 || len(inDrafts(files)) != 0 {
		t.Errorf("with another key: %+v, %v", ds, inDrafts(files))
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

// A folder whose mark is lost is still of the key that opens what is in it. One that can't
// be read now isn't touched.
func TestDraftMark(t *testing.T) {
	dir, key := filepath.Join(t.TempDir(), "drafts"), bytes.Repeat([]byte{7}, 32)
	open := func(key []byte) (*draftStore, error) {
		t.Helper()
		a, err := openArchive(dir, key, 0)
		if err != nil {
			t.Fatal(err)
		}
		s := &draftStore{a: a}
		return s, s.own()
	}
	s, err := open(key)
	if err != nil {
		t.Fatal(err)
	}
	at, err := s.Put([]byte("the notes"))
	if err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(dir, draftMark)
	for what, lose := range map[string]func() error{
		"gone":    func() error { return os.Remove(mark) },
		"empty":   func() error { return os.WriteFile(mark, nil, 0o600) },
		"damaged": func() error { return os.WriteFile(filepath.Join(dir, strings.Repeat("0", 32)), nil, 0o600) },
	} {
		if what == "damaged" {
			_ = os.Remove(mark)
		}
		if err := lose(); err != nil {
			t.Fatal(err)
		}
		if s, err = open(key); err != nil || string(s.Get(at)) != "the notes" {
			t.Errorf("%s: %v, %q", what, err, s.Get(at))
		}
		if ok, _ := s.opens(draftMark); !ok {
			t.Errorf("%s: no mark again", what)
		}
	}

	if os.Getuid() != 0 {
		for _, name := range []string{draftMark, at} {
			_ = os.Chmod(filepath.Join(dir, name), 0)
			if name == at {
				_ = os.Remove(mark)
				_ = os.Remove(filepath.Join(dir, strings.Repeat("0", 32)))
			}
			if _, err = open(key); err == nil || len(inDrafts(dir)) == 0 {
				t.Errorf("%s can't be read: %v, and there is %v", name, err, inDrafts(dir))
			}
			_ = os.Chmod(filepath.Join(dir, name), 0o600)
		}
	}

	if _, err = open(bytes.Repeat([]byte{8}, 32)); err != nil || len(inDrafts(dir)) != 0 {
		t.Errorf("with another key: %v, %v", err, inDrafts(dir))
	}
}
