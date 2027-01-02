package views

import (
	"image"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/ui/messages"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// inWords is m as this page shows it: in its own words, unless the page says what is translated.
func (b *base) inWords(m *core.Message) *core.Message {
	if m == nil || m.Translation == nil || b.translates {
		return m
	}
	w := m.AsWritten()
	return &w
}

// translationLine is the one under a message that is, or is being, translated.
func (b *base) translationLine(gtx C, m *core.Message) D {
	h, ok := b.h.(popups.Host)
	if !ok || m.Translation == nil {
		return D{}
	}
	key := m.Channel + "/" + m.TS
	l := b.trLines[key]
	if l == nil {
		if b.trLines == nil {
			b.trLines = map[string]*messages.TranslationLine{}
		}
		l = new(messages.TranslationLine)
		b.trLines[key] = l
	}
	return l.Layout(gtx, h, m, func() image.Rectangle {
		var at image.Point
		if p, ok := h.(interface{ PointerPos() image.Point }); ok {
			at = p.PointerPos()
		}
		return image.Rectangle{Min: at, Max: at.Add(image.Pt(1, 1))}
	})
}
