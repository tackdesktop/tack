package teams

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func zipOf(t *testing.T, parts ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(parts); i += 2 {
		w, err := z.Create(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(parts[i+1]))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestFileText(t *testing.T) {
	word := zipOf(t, "word/document.xml", `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>Proposta de </w:t></w:r><w:r><w:t>frete</w:t></w:r></w:p><w:tbl><w:tr><w:tc><w:p><w:r><w:t>SP</w:t></w:r></w:p></w:tc></w:tr></w:tbl><w:p><w:r><w:delText>velho</w:delText></w:r></w:p></w:body></w:document>`, "word/styles.xml", `<x><t>estilo</t></x>`)
	sheet := zipOf(t, "xl/worksheets/sheet2.xml", `<worksheet><sheetData><row><c r="A1"><v>7</v></c></row></sheetData></worksheet>`,
		"xl/worksheets/sheet1.xml", `<worksheet><sheetData><row><c r="A1" t="s"><v>1</v></c><c r="B1"><v>12.5</v></c><c r="C1" t="s"><v>99</v></c></row><row><c r="A2"/></row><row><c r="A3" t="inlineStr"><is><t>solto</t></is></c></row></sheetData></worksheet>`,
		"xl/sharedStrings.xml", `<sst><si><t>x</t></si><si><r><t>Pra</t></r><r><t>zo</t></r></si></sst>`)
	slides := zipOf(t, "ppt/slides/slide10.xml", `<p:sld xmlns:p="p" xmlns:a="a"><a:p><a:r><a:t>Fim</a:t></a:r></a:p></p:sld>`, "ppt/slides/slide2.xml", `<p:sld xmlns:p="p" xmlns:a="a"><a:p><a:r><a:t>Meio</a:t></a:r></a:p></p:sld>`)
	for _, c := range []struct {
		kind string
		data []byte
		has  []string
		not  string
	}{
		{"docx", word, []string{"Proposta de frete\n", "SP"}, "velho"},
		{"xlsx", sheet, []string{"## Planilha 1\nA1: Prazo | B1: 12.5 | C1: 99\nA3: solto\n", "## Planilha 2\nA1: 7"}, "A2"},
		{"pptx", slides, []string{"## Slide 2\nMeio\n\n## Slide 10\nFim"}, "Anotações"},
		{"txt", []byte("\xEF\xBB\xBFolá"), []string{"olá"}, "\uFEFF"},
		{"csv", []byte("a;\xe7\xe3o"), []string{"a;ção"}, "\x00"},
	} {
		s, err := fileText(c.kind, c.data)
		if err != nil {
			t.Errorf("%s: %v", c.kind, err)
		}
		for _, want := range c.has {
			if !strings.Contains(s, want) {
				t.Errorf("%s: no %q in %q", c.kind, want, s)
			}
		}
		if strings.Contains(s, c.not) {
			t.Errorf("%s: %q in %q", c.kind, c.not, s)
		}
	}
	for _, kind := range []string{"docx", "xlsx", "pptx"} {
		if _, err := fileText(kind, []byte("PK nada")); err == nil {
			t.Errorf("%s: read a broken one", kind)
		}
	}
	// a small file that opens into a huge one
	if _, err := fileText("docx", zipOf(t, "word/document.xml", strings.Repeat(" ", readUnzipped+1))); !errors.Is(err, errBig) {
		t.Errorf("a bomb: %v", err)
	}
}

func TestAllowedDownload(t *testing.T) {
	const host = "contoso.sharepoint.com"
	for raw, want := range map[string]bool{
		"https://contoso.sharepoint.com/sites/time/_layouts/15/download.aspx?UniqueId=1&tempauth=x": true,
		"https://contoso.sharepoint.com/_layouts/15/download.aspx?UniqueId=1":                       true,
		"https://other.sharepoint.com/_layouts/15/download.aspx?UniqueId=1":                         false,
		"http://contoso.sharepoint.com/_layouts/15/download.aspx":                                   false,
		"https://contoso.sharepoint.com/_api/web":                                                   false,
		"https://a@contoso.sharepoint.com/_layouts/15/download.aspx":                                false,
		"": false,
	} {
		if got := allowedDownload(raw, host); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
	if allowedDownload("https://evil.example/_layouts/15/download.aspx", "evil.example") {
		t.Error("another site")
	}
}

func TestAgentReadsADocument(t *testing.T) {
	b, p, _ := serveRemote(t)
	const link = "https://contoso.sharepoint.com/sites/time/Docs/proposta.docx"
	files, _ := json.Marshal(`[{"id":"d1","fileName":"proposta.docx","fileType":"docx","fileInfo":{"fileUrl":"` + link + `"}},{"id":"d2","fileName":"foto.psd","fileType":"psd","fileInfo":{"fileUrl":"https://contoso.sharepoint.com/foto.psd"}}]`)
	p.set("conversations/"+chatID+"/messages", `{"messages":[{"id":"1700000009000","messagetype":"RichText/Html","content":"<p>segue</p>","from":"8:orgid:ana","properties":{"files":`+string(files)+`}}]}`)
	const at = "https://contoso.sharepoint.com/sites/time/_layouts/15/download.aspx?UniqueId=1"
	p.set("/driveItem", `{"size":100,"@content.downloadUrl":"`+at+`"}`)
	p.mu.Lock()
	p.files = map[string][]byte{at: zipOf(t, "word/document.xml", `<d xmlns:w="w"><w:p><w:t>Prazo: sexta</w:t></w:p></d>`)}
	p.mu.Unlock()
	dm, _ := b.idOf(chatID)
	if _, err := b.load(dm, true); err != nil {
		t.Fatal(err)
	}
	var ts string
	for _, m := range b.sess.World.Latest(dm, 10) {
		if len(m.Files) == 2 {
			ts = m.TS
		}
	}
	if ts == "" {
		t.Fatal("no message with the files")
	}
	ask := func(name string) (string, error) {
		raw, _ := json.Marshal(obj{"conversation": dm, "ts": ts, "name": name})
		return b.tool("read_file", raw)
	}
	if s, err := ask("Proposta.docx"); err != nil || !strings.Contains(s, "Prazo: sexta") {
		t.Errorf("%q %v", s, err)
	}
	if _, err := ask(""); err == nil || !strings.Contains(err.Error(), "proposta.docx, foto.psd") {
		t.Errorf("two files: %v", err)
	}
	if _, err := ask("foto.psd"); !errors.Is(err, errKind) {
		t.Errorf("a kind it can't read: %v", err)
	}
	if _, err := ask("outro.txt"); !errors.Is(err, errNoFile) {
		t.Errorf("a file that isn't there: %v", err)
	}
	p.set("/driveItem", `{"size":999999999,"@content.downloadUrl":"`+at+`"}`)
	if _, err := ask("proposta.docx"); !errors.Is(err, errBig) {
		t.Errorf("a big one: %v", err)
	}
	p.set("/driveItem", `{"size":1,"@content.downloadUrl":"https://evil.example/_layouts/15/download.aspx"}`)
	if _, err := ask("proposta.docx"); !errors.Is(err, errFile) {
		t.Errorf("an address of somebody else's: %v", err)
	}
}
