//go:build !darwin

package desktop

// PDFText is the text of a PDF: only macOS reads one for us.
func PDFText([]byte, int) (text string, ok bool) { return "", false }
