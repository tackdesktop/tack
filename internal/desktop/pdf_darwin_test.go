package desktop

import (
	"fmt"
	"strings"
	"testing"
)

// onePage is the smallest PDF that says text.
func onePage(text string) []byte {
	stream := "BT /F1 24 Tf 72 700 Td (" + text + ") Tj ET"
	objs := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>",
		fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(stream), stream),
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	var at []int
	for i, o := range objs {
		at = append(at, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, n := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return []byte(b.String())
}

func TestPDFText(t *testing.T) {
	if s, ok := PDFText(onePage("Proposta de frete"), 1000); !ok || !strings.Contains(s, "Proposta de frete") {
		t.Errorf("%q %v", s, ok)
	}
	for _, bad := range [][]byte{nil, []byte("not a pdf"), []byte("%PDF-1.4\n")} {
		if s, ok := PDFText(bad, 1000); ok && strings.TrimSpace(s) != "" {
			t.Errorf("%q from %q", s, bad)
		}
	}
}
