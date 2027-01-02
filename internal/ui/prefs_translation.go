package ui

import (
	"context"
	"image"
	"slices"
	"time"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/popups"
)

// translationPref is the language that messages are translated into.
func (p *prefsModal) translationPref(f *prefsForm, c *core.App) {
	f.subheading("Translations")
	f.muted("Translate messages and get results in your preferred language.", false)
	langs, names := popups.TranslationLanguages()
	now, _ := core.LanguageOf(c.TranslationLanguage())
	p.selectList(f, "translation_language", i18n.L(now.Name), true, func(anchor image.Rectangle) {
		p.a.ShowOverlay(popups.NewOptionList(p.a, anchor, names, slices.Index(langs, now), func(i int) {
			if i < 0 || langs[i] == now {
				return
			}
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				if err := c.SetPref(ctx, core.TranslationPref, langs[i].Code); err != nil {
					p.a.Toast(i18n.L("Couldn’t save the setting"))
				}
				p.a.Invalidate()
			}()
		}))
	})
}
