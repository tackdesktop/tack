package teams

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/some-du6e/clack/internal/desktop"
	"github.com/some-du6e/clack/internal/slack"
)

// A document attached to a message, as text, for the viewer's agent: Teams
// keeps it in SharePoint, and it is read with the access the viewer has.
// Nothing is written on the disk.

const (
	readMost     = 15 << 20 // bytes of the file
	hearMost     = 40 << 20 // of one that is played or shown whole
	readUnzipped = 40 << 20 // of what is inside a Word, Excel or PowerPoint one
	readText     = 60_000   // letters
)

var (
	errKind     = errors.New("não sei ler este tipo de arquivo: leio texto, Word, Excel, PowerPoint e PDF")
	errBig      = errors.New("o arquivo é grande demais para ler aqui")
	errNoFile   = errors.New("esta mensagem não tem esse arquivo")
	errFile     = errors.New("não consegui ler o arquivo agora")
	errFileGone = errors.New("a pessoa não tem acesso a este arquivo, ou ele não existe mais")
)

var plainKinds = []string{"txt", "md", "csv", "tsv", "json", "xml", "yml", "yaml", "log", "sql", "html", "htm", "ini", "toml", "go", "js", "ts", "py", "cs", "java", "rs", "sh", "ps1", "css"}

// readFile is the text of name, attached to the message ts of ch; without a
// name, of the only file there.
func (b *Bridge) readFile(ch, ts, name string) (string, error) {
	m, ok := b.sess.World.Message(ch, ts)
	if !ok {
		return "", errors.New("mensagem desconhecida: use o ts de read_conversation ou read_thread")
	}
	files := slices.DeleteFunc(slices.Clone(m.Files), func(f slack.File) bool { return f.ExternalType != "onedrive" })
	if name != "" {
		files = slices.DeleteFunc(files, func(f slack.File) bool { return !strings.EqualFold(f.Name, name) })
	}
	switch {
	case len(files) == 0:
		return "", errNoFile
	case len(files) > 1:
		var names []string
		for _, f := range files {
			names = append(names, f.Name)
		}
		return "", errors.New("diga qual em name: " + strings.Join(names, ", "))
	}
	f := files[0]
	kind := strings.ToLower(strings.TrimPrefix(path.Ext(f.Name), "."))
	if !readable(kind) {
		return "", errKind
	}
	if b.remote == nil {
		return "", errFile
	}
	ctx, cancel := context.WithTimeout(b.ctx, 45*time.Second)
	defer cancel()
	data, err := b.remote.attached(ctx, f.URLPrivate, readMost)
	if err != nil {
		if errors.Is(err, errBig) || errors.Is(err, errFileGone) {
			return "", err
		}
		log.Printf("teams: ler arquivo: %v", err)
		return "", errFile
	}
	text, err := fileText(kind, data)
	if err != nil {
		return "", err
	}
	if text = strings.TrimSpace(text); text == "" {
		return "", errors.New("o arquivo não tem texto: pode ser só imagem")
	}
	if len(text) > readText {
		text = strings.ToValidUTF8(text[:readText], "") + "\n[o resto não coube]"
	}
	return f.Name + "\n\n" + text, nil
}

func readable(kind string) bool {
	return slices.Contains(plainKinds, kind) || slices.Contains([]string{"docx", "xlsx", "pptx", "pdf"}, kind)
}

var downloadPath = regexp.MustCompile(`^(/[^/]+)*/_layouts/15/download\.aspx$`)

// allowedDownload is the rule for the address SharePoint gives to a file's
// content: of the same organization, and nothing but a download.
func allowedDownload(raw, host string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Host == host && strings.HasSuffix(host, ".sharepoint.com") && downloadPath.MatchString(u.EscapedPath())
}

// Document is the content of a file kept in SharePoint or OneDrive.
func (b *Bridge) Document(ctx context.Context, link string) ([]byte, error) {
	if b.remote == nil {
		return nil, errFile
	}
	return b.remote.attached(ctx, link, hearMost)
}

// attached is the content of the document link leads to.
func (r *Remote) attached(ctx context.Context, link string, most int64) ([]byte, error) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Port() != "" || !strings.HasSuffix(u.Hostname(), ".sharepoint.com") {
		return nil, errFileGone
	}
	site := "https://" + u.Hostname()
	var item struct {
		Size  int64  `json:"size"`
		At    string `json:"@content.downloadUrl"`
		Graph string `json:"@microsoft.graph.downloadUrl"`
	}
	err = r.do(ctx, "arquivo", http.MethodGet, site, site+"/_api/v2.1/shares/u!"+base64.RawURLEncoding.EncodeToString([]byte(link))+"/driveItem", nil, &item)
	switch {
	case isStatus(err, 401), isStatus(err, 403), isStatus(err, 404):
		return nil, errFileGone
	case err != nil:
		return nil, err
	case item.Size > most:
		return nil, errBig
	}
	at := orDefault(item.At, item.Graph)
	if !allowedDownload(at, u.Host) {
		return nil, errors.New("teams: endereço de arquivo inesperado")
	}
	return r.download(ctx, at, most)
}

// download reads an address that needs no sign-in, inside the page.
func (r *Remote) download(ctx context.Context, at string, most int64) ([]byte, error) {
	raw, _ := json.Marshal(at)
	expr := fmt.Sprintf(`(async () => {
		const response = await fetch(%s, {credentials: 'omit'});
		if (!response.ok) return {results: [{status: response.status, body: null}]};
		const bytes = new Uint8Array(await response.arrayBuffer());
		if (bytes.length > %d) return {results: [{status: 413, body: null}]};
		let text = '';
		for (let i = 0; i < bytes.length; i += 0x8000) text += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
		return {results: [{status: 200, body: {base64: btoa(text), contentType: ''}}]};
	})()`, raw, most)
	var b blob
	err := r.run(ctx, "arquivo", expr, &b)
	if isStatus(err, 413) {
		return nil, errBig
	}
	if err != nil {
		return nil, err
	}
	data, _, err := b.bytes()
	return data, err
}

func fileText(kind string, data []byte) (string, error) {
	switch kind {
	case "docx", "xlsx", "pptx":
		return officeText(kind, data)
	case "pdf":
		if s, ok := desktop.PDFText(data, readText+1); ok {
			return s, nil
		}
		return "", errors.New("não consegui abrir este PDF: ele pode ter senha")
	}
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	if !utf8.Valid(data) { // an old Windows file
		out := make([]rune, len(data))
		for i, c := range data {
			out[i] = rune(c)
		}
		return strings.ReplaceAll(string(out), "\x00", ""), nil
	}
	return string(data), nil
}

var (
	officeParts = map[string]*regexp.Regexp{
		"docx": regexp.MustCompile(`^word/(document|footnotes|endnotes|comments)\.xml$`),
		"pptx": regexp.MustCompile(`^ppt/(slides/slide|notesSlides/notesSlide)\d+\.xml$`),
		"xlsx": regexp.MustCompile(`^xl/worksheets/sheet\d+\.xml$`),
	}
	partNumber = regexp.MustCompile(`\d+`)
)

func officeText(kind string, data []byte) (string, error) {
	bad := errors.New("o arquivo está danificado ou tem senha")
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", bad
	}
	left := int64(readUnzipped)
	open := func(f *zip.File) ([]byte, error) { // what the zip says of its size may be a lie
		r, err := f.Open()
		if err != nil {
			return nil, bad
		}
		defer r.Close()
		raw, err := io.ReadAll(io.LimitReader(r, left+1))
		if left -= int64(len(raw)); left < 0 {
			return nil, errBig
		}
		if err != nil {
			return nil, bad
		}
		return raw, nil
	}
	var parts []*zip.File
	var shared []string
	for _, f := range z.File {
		if officeParts[kind].MatchString(f.Name) {
			parts = append(parts, f)
		}
		if kind == "xlsx" && f.Name == "xl/sharedStrings.xml" {
			raw, err := open(f)
			if err != nil {
				return "", err
			}
			shared = sharedStrings(raw)
		}
	}
	number := func(f *zip.File) string { return fmt.Sprintf("%06s", partNumber.FindString(path.Base(f.Name))) }
	slices.SortStableFunc(parts, func(x, y *zip.File) int {
		if kind == "docx" {
			return strings.Compare(x.Name, y.Name)
		}
		return strings.Compare(number(x)+x.Name, number(y)+y.Name)
	})
	var out strings.Builder
	for i, f := range parts {
		if out.Len() > readText {
			break
		}
		raw, err := open(f)
		if err != nil {
			return "", err
		}
		switch kind {
		case "xlsx":
			fmt.Fprintf(&out, "## Planilha %d\n", i+1)
			sheetText(&out, raw, shared)
		case "pptx":
			if strings.HasPrefix(f.Name, "ppt/slides/") {
				fmt.Fprintf(&out, "## Slide %s\n", partNumber.FindString(path.Base(f.Name)))
			} else {
				out.WriteString("Anotações: ")
			}
			paragraphs(&out, raw)
		default:
			paragraphs(&out, raw)
		}
		out.WriteByte('\n')
	}
	return out.String(), nil
}

// paragraphs is the text of a Word or PowerPoint part: both write it in <t>,
// inside a <p> each.
func paragraphs(out *strings.Builder, raw []byte) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	in := false
	for {
		t, err := d.Token()
		if err != nil {
			return
		}
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t":
				in = true
			case "tab":
				out.WriteByte('\t')
			case "br":
				out.WriteByte('\n')
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				in = false
			case "p":
				out.WriteByte('\n')
			case "tc":
				out.WriteString(" | ")
			}
		case xml.CharData:
			if in {
				out.Write(t)
			}
		}
	}
}

func sharedStrings(raw []byte) (out []string) {
	var s struct {
		Items []struct {
			Text string `xml:"t"`
			Runs []struct {
				Text string `xml:"t"`
			} `xml:"r"`
		} `xml:"si"`
	}
	_ = xml.Unmarshal(raw, &s)
	for _, i := range s.Items {
		t := i.Text
		for _, r := range i.Runs {
			t += r.Text
		}
		out = append(out, t)
	}
	return out
}

// sheetText is a sheet, a line for each row that has something.
func sheetText(out *strings.Builder, raw []byte, shared []string) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	for out.Len() <= readText {
		t, err := d.Token()
		if err != nil {
			return
		}
		e, ok := t.(xml.StartElement)
		if !ok || e.Name.Local != "row" {
			continue
		}
		var row struct {
			Cells []struct {
				Ref    string `xml:"r,attr"`
				Type   string `xml:"t,attr"`
				Value  string `xml:"v"`
				Inline string `xml:"is>t"`
			} `xml:"c"`
		}
		if d.DecodeElement(&row, &e) != nil {
			return
		}
		var cells []string
		for _, c := range row.Cells {
			v := orDefault(c.Value, c.Inline)
			if c.Type == "s" {
				var n int
				if _, err := fmt.Sscan(c.Value, &n); err == nil && n >= 0 && n < len(shared) {
					v = shared[n]
				}
			}
			if v != "" {
				cells = append(cells, c.Ref+": "+v)
			}
		}
		if len(cells) > 0 {
			out.WriteString(strings.Join(cells, " | ") + "\n")
		}
	}
}
