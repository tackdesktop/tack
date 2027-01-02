package popups

import (
	"context"
	"image"
	"slices"
	"strings"
	"unicode"

	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/widget"
	"golang.org/x/text/unicode/norm"

	"github.com/some-du6e/clack/internal/core"
	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/ui/theme"
)

// Translations of messages, which show in the message's place (messages' translation_bar.go):
// the message menu's rows, and the dialog that asks for the language
// (AiMessageTranslationsSettingsModal).

var nsTranslations = i18n.NS("ai-translations")

const (
	trSaved = "Translation settings saved. You can change them later in <link>Preferences</link>."
	trNote  = "Note: Translations are visible only to you \u2014 others will only see the original."
)

// TranslateMessage is "Translate message" (maybeOpenTranslationsSettingsModal): what was
// translated shows again, and the first time the dialog asks into what.
func TranslateMessage(h Host, m core.Message) {
	c := h.Core()
	switch t := m.Translation; {
	case c == nil:
	case t != nil && t.State == core.TranslationDone:
		c.ShowTranslation(m.Channel, m.TS, true)
	case c.PrefString(core.TranslationPref) == "":
		NewTranslationModal(h, m)
	default:
		c.Translate(context.Background(), m.Channel, m.TS, "")
	}
}

// TranslationItems are the message menu's rows about m's translation.
func TranslationItems(h Host, m core.Message) []MenuItem {
	c := h.Core()
	if c == nil || !c.Translatable(&m) {
		return nil
	}
	t := m.Translation
	if t != nil && t.State == core.TranslationDone && t.Shown {
		return []MenuItem{
			MenuItem{Action: "change_translation_language", Label: "Change translation language", Icon: "translate", Do: func() { NewTranslationModal(h, m) }}.In(nsMessage),
			MenuItem{Action: "see_original", Label: "See original", Icon: "translate", Do: func() { c.ShowTranslation(m.Channel, m.TS, false) }}.In(nsMessage),
		}
	}
	return []MenuItem{MenuItem{Action: "translate_message", Label: "Translate message", Icon: "translate",
		Disabled: t != nil && t.State == core.TranslationPending, Do: func() { TranslateMessage(h, m) }}.In(nsMessage)}
}

// NewTranslationMenu is the bar's "More actions" (AiTranslationsBarMenu).
func NewTranslationMenu(h Host, anchor image.Rectangle, m core.Message) *Menu {
	from := nsTranslations.T("Translated")
	if t := m.Translation; t != nil {
		if l, ok := core.LanguageOf(t.From); ok {
			from = nsTranslations.T("Translated from {sourceLanguage}", "sourceLanguage", i18n.L(l.Name))
		}
	}
	items := []MenuItem{{Key: "translated_from", Label: from, Disabled: true}}
	if m.Translation != nil {
		items = append(items, MenuItem{Key: "change_translation_language", Label: nsTranslations.T("Change translation language"), Do: func() { NewTranslationModal(h, m) }})
	}
	items = append(items, MenuItem{Key: "translation_settings", Label: nsTranslations.T("Translation settings"), Do: openTranslationSettings})
	return NewMenuOpts(h, items, MenuOpts{Anchor: anchor, Side: Below})
}

func openTranslationSettings() {
	if OpenPreferencesSection != nil {
		OpenPreferencesSection("language_region")
	}
}

// TranslationModal asks for the language of a message's translation.
type TranslationModal struct {
	h     Host
	m     core.Message
	modal *Modal

	langs  []core.Language
	names  []string
	at     int
	saves  bool // "Set as default translation language"
	selBtn widget.Clickable
	selR   image.Rectangle
	check  widget.Clickable
}

// TranslationLanguages are core's, in the order of their names here.
func TranslationLanguages() (langs []core.Language, names []string) {
	langs = slices.Clone(core.Languages)
	slices.SortFunc(langs, func(a, b core.Language) int {
		return strings.Compare(unaccented(i18n.L(a.Name)), unaccented(i18n.L(b.Name)))
	})
	for _, l := range langs {
		names = append(names, i18n.L(l.Name))
	}
	return langs, names
}

// unaccented is s as it is put in order.
func unaccented(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) {
			return -1
		}
		return r
	}, norm.NFD.String(strings.ToLower(s)))
}

// NewTranslationModal shows the dialog for m.
func NewTranslationModal(h Host, m core.Message) *TranslationModal {
	c := h.Core()
	if c == nil {
		return nil
	}
	d := &TranslationModal{h: h, m: m}
	d.langs, d.names = TranslationLanguages()
	now := c.TranslationLanguage()
	if t := m.Translation; t != nil {
		now = t.To
	}
	l, _ := core.LanguageOf(now)
	d.at = max(slices.Index(d.langs, l), 0)
	d.modal = NewModal(h, ModalOpts{Title: nsTranslations.T("Translation language"), Body: d.layout, FooterLeft: d.footer,
		FocusStops: func() []event.Tag { return []event.Tag{&d.selBtn, &d.check} },
		Buttons: []*ModalButton{{Label: nsTranslations.T("Cancel"), Kind: BtnOutline},
			{Label: nsTranslations.T("Translate"), Kind: BtnPrimary, Do: func() bool { d.Submit(); return true }}}})
	h.ShowOverlay(d)
	return d
}

func (d *TranslationModal) Layout(gtx layout.Context) layout.Dimensions { return d.modal.Layout(gtx) }
func (d *TranslationModal) Dismissed() bool                             { return d.modal.Dismissed() }
func (d *TranslationModal) Dismiss()                                    { d.modal.Dismiss() }

// Pick chooses the language by its code, and whether it is the one from now on (tests).
func (d *TranslationModal) Pick(code string, saves bool) {
	l, ok := core.LanguageOf(code)
	if i := slices.Index(d.langs, l); ok && i >= 0 {
		d.at = i
	}
	d.saves = saves
}

// Submit is "Translate".
func (d *TranslationModal) Submit() {
	c, h, lang := d.h.Core(), d.h, d.langs[d.at].Code
	if c == nil {
		return
	}
	if d.saves {
		run(h, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, c.SetPref(ctx, core.TranslationPref, lang)
		}, func(_ struct{}, err error) {
			parts := nsTranslations.RT(trSaved)
			if t, ok := h.(interface {
				ToastRetry(parts []i18n.Part, icon string, retry func())
			}); ok && err == nil {
				t.ToastRetry(parts, "sparkles", openTranslationSettings)
			} else if err == nil {
				h.Toast(i18n.Plain(parts))
			}
		})
	}
	c.Translate(context.Background(), d.m.Channel, d.m.TS, lang)
}

func (d *TranslationModal) layout(gtx layout.Context) layout.Dimensions {
	th := d.h.Theme()
	cl := colorsOf(th)
	if d.selBtn.Clicked(gtx) {
		d.h.ShowOverlay(NewSelectList(d.h, d.selR, d.names, d.at, SelectListOpts{}, func(i int) {
			if i >= 0 {
				d.at = i
			}
		}))
	}
	w := gtx.Constraints.Max.X
	y := at(gtx, image.Point{}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
		return para(gtx, th, 15, 22, theme.Bold, cl.Fg, nsTranslations.T("Translate to"), 0)
	}).Size.Y + dp(gtx, 8)
	box := image.Rect(0, y, w, y+dp(gtx, 44)) // size large
	at(gtx, box.Min, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(box.Size())
		return d.selBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			srInputBox(gtx, cl, image.Rectangle{Max: box.Size()}, gtx.Focused(&d.selBtn))
			at(gtx, image.Pt(dp(gtx, 12), 0), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Constraints{Max: image.Pt(maxInt(1, w-dp(gtx, 44)), box.Dy())}
				return vcenter(gtx, box.Dy(), func(gtx layout.Context) layout.Dimensions {
					return text(gtx, th, 18, theme.Regular, cl.Fg, d.names[d.at])
				})
			})
			at(gtx, image.Pt(w-dp(gtx, 32), (box.Dy()-dp(gtx, 20))/2), func(gtx layout.Context) layout.Dimensions {
				return icon(gtx, "chevron-down", 20, cl.Fg2)
			})
			pointerCursor(gtx, box.Size())
			return layout.Dimensions{Size: box.Size()}
		})
	})
	d.selR = box.Add(dtModalOrigin(gtx, d.modal))
	y = box.Max.Y + dp(gtx, 8)
	y += at(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
		return para(gtx, th, 13, 18, theme.Regular, cl.Fg2, nsTranslations.T(trNote), 0)
	}).Size.Y
	return layout.Dimensions{Size: image.Pt(w, y+dp(gtx, 8))}
}

func (d *TranslationModal) footer(gtx layout.Context) layout.Dimensions {
	th := d.h.Theme()
	cl := colorsOf(th)
	if d.check.Clicked(gtx) {
		d.saves = !d.saves
	}
	return clickBox(gtx, &d.check, nil, func(gtx layout.Context) layout.Dimensions {
		lh, left := dp(gtx, 22), dp(gtx, 28)
		w := max(gtx.Constraints.Max.X-left, 1)
		t := at(gtx, image.Pt(left, 0), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(w, 1<<20)}
			return para(gtx, th, 15, 22, theme.Regular, cl.Fg, nsTranslations.T("Set as default translation language"), 0)
		})
		at(gtx, image.Pt(0, (lh-dp(gtx, 16))/2), func(gtx layout.Context) layout.Dimensions { return Checkbox(gtx, th, d.saves, false, false) })
		return layout.Dimensions{Size: image.Pt(left+t.Size.X, max(t.Size.Y, lh))}
	})
}
