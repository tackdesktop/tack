package popups

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/gpu/headless"

	"github.com/some-du6e/clack/internal/fakeslack"
	"github.com/some-du6e/clack/internal/i18n"
)

// A file's name is the emoji's until somebody writes another
// (convertFileNameToEmojiName).
func TestEmojiAddFileName(t *testing.T) {
	for in, want := range map[string]string{
		"Party Parrot.gif":           "party-parrot",
		"Captura de Tela (2).png":    "captura-de-tela-2",
		"Coração.PNG":                "coracao",
		"logo_v1.2.png":              "logo_v12",
		".png":                       "png",
		"日本.png":                     "",
		strings.Repeat("a", 130):     strings.Repeat("a", 100),
		"sem-extensao":               "sem-extensao",
		"Ponto. No meio do nome.jpg": "ponto-no-meio-do-nome",
	} {
		if got := emojiAddFileName(in); got != want {
			t.Errorf("%q: %q, not %q", in, got, want)
		}
	}
}

func emojiFile(t *testing.T, name string) string {
	m := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			if (x-32)*(x-32)+(y-32)*(y-32) < 900 {
				m.Set(x, y, color.NRGBA{0xe0, 0x1e, 0x5a, 0xff})
			}
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(at, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return at
}

// The dialog stays, and says why, when the emoji wasn't added; it closes when it was.
func TestEmojiAddSays(t *testing.T) {
	i18n.SetLocale("pt-BR", nil)
	t.Cleanup(func() { i18n.SetLocale("en-US", nil) })
	e := newEPK(t, nil)
	e.h.a.NotSlack, e.h.a.TakesEmoji = true, true
	answer, sent := "error_name_taken", url.Values{}
	e.fs.SetHook(func(m string, f url.Values) (any, bool) {
		if m != "emoji.add" {
			return nil, false
		}
		e.calls.add(m, f)
		sent = f
		if answer != "" {
			return map[string]any{"ok": false, "error": answer}, true
		}
		return map[string]any{"ok": true, "emoji": map[string]any{"name": f.Get("name"), "url": "https://emoji.example/n.png"}}, true
	})
	e.open(0)
	s := e.d.s
	shot := func(name string) {
		dir := os.Getenv("TACK_INLINE_SHOTS_DIR")
		if dir == "" {
			return
		}
		w, err := headless.NewWindow(e.win.X, e.win.Y)
		if err != nil {
			t.Skip(err)
		}
		defer w.Release()
		e.frame()
		if err := w.Frame(&e.ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: e.win})
		if err := w.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		epSaveShot(t, dir, name, img)
	}
	e.until("the dialog", func() bool { return e.drew("Adicionar emoji") })
	all := strings.Join(e.texts, " ")
	for _, w := range []string{"Slack", "Pacotes de emojis", "workspace"} {
		if strings.Contains(all, w) {
			t.Errorf("it says %q: %s", w, all)
		}
	}
	if s.canSave() {
		t.Error("it can be saved with nothing in it")
	}
	shot("emoji-add-empty")

	use := func(name string) {
		f, err := emojiAddLoad(emojiFile(t, name), true)
		s.applyFile(f, err)
		e.frame()
	}
	use("Navio Pronto.png")
	if s.name != "navio-pronto" || s.ed.Text() != "navio-pronto" || !s.canSave() {
		t.Fatalf("the name is %q, can save %v", s.name, s.canSave())
	}
	use("Outro.png")
	if s.name != "outro" {
		t.Errorf("another file, the name nobody changed: %q", s.name)
	}
	s.ed.SetText("Meu Navio")
	s.onNameChange()
	use("Mais um.png")
	if s.name != "meu-navio" {
		t.Errorf("the name that was written became %q", s.name)
	}

	save := e.m.o.Buttons[1]
	e.click(save.Rect())
	e.until("why not", func() bool { return s.failed != "" })
	e.frame()
	if e.m.done || !strings.Contains(strings.Join(e.texts, " "), "meu-navio") || !strings.Contains(s.failed, "já está em uso") {
		t.Errorf("refused: gone %v, %q", e.m.done, s.failed)
	}
	shot("emoji-add-refused")
	for code, want := range map[string]string{
		"restricted_action": "Você não pode adicionar", "emoji_limit_reached": "Não cabe mais", "error_bad_format": "GIF, JPEG", "service_error": "Algo deu errado",
	} {
		answer = code
		e.frame() // what it says now may have moved the button
		e.click(save.Rect())
		e.until(code, func() bool { return !s.saving && strings.Contains(s.failed, want) })
	}
	answer = ""
	e.frame()
	e.click(save.Rect())
	e.until("it is gone", func() bool { return e.m.done })
	if sent.Get("name") != "meu-navio" || len(sent.Get(fakeslack.PhotoDataKey)) < 50 {
		t.Errorf("what was sent: %q, %d bytes", sent.Get("name"), len(sent.Get(fakeslack.PhotoDataKey)))
	}
	e.h.mu.Lock()
	defer e.h.mu.Unlock()
	if !slices.Contains(e.h.toasts, ":meu-navio: foi adicionado e já pode ser usado.") {
		t.Errorf("toasts: %q", e.h.toasts)
	}
	if e.h.a.CustomEmoji()["meu-navio"] == "" {
		t.Error("it isn't among the emoji")
	}
}

// What was refused after the dialog was closed is said all the same.
func TestEmojiAddClosedMeanwhile(t *testing.T) {
	e := newEPK(t, nil)
	e.h.a.NotSlack, e.h.a.TakesEmoji = true, true
	hold := make(chan struct{})
	e.fs.SetHook(func(m string, _ url.Values) (any, bool) {
		if m != "emoji.add" {
			return nil, false
		}
		<-hold
		return map[string]any{"ok": false, "error": "restricted_action"}, true
	})
	e.open(0)
	s := e.d.s
	s.applyFile(emojiAddLoad(emojiFile(t, "navio.png"), true))
	e.frame()
	e.click(e.m.o.Buttons[1].Rect())
	e.until("it is being saved", func() bool { return s.saving })
	e.m.Dismiss()
	e.frame()
	close(hold)
	e.until("the answer", func() bool { return !s.saving })
	e.h.mu.Lock()
	defer e.h.mu.Unlock()
	if s.failed == "" || !slices.Contains(e.h.toasts, s.failed) {
		t.Errorf("it says %q, and the toasts are %q", s.failed, e.h.toasts)
	}
}

// A photo off a phone goes where it is made smaller; a GIF goes as it is, and may not be big.
func TestEmojiAddBig(t *testing.T) {
	pic := image.NewRGBA(image.Rect(0, 0, 900, 700))
	for i := range pic.Pix {
		pic.Pix[i] = byte(i * i >> 7 * 31) // what PNG can't make small
	}
	var b bytes.Buffer
	if err := png.Encode(&b, pic); err != nil {
		t.Fatal(err)
	}
	for b.Len() <= emojiAddMaxBytes {
		b.Write(make([]byte, 1<<18)) // after the picture's end
	}
	p := filepath.Join(t.TempDir(), "foto.png")
	if err := os.WriteFile(p, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, err := emojiAddLoad(p, true); err != nil || len(f.data) != b.Len() {
		t.Errorf("where it is made smaller: %d bytes, %v", len(f.data), err)
	}
	if _, err := emojiAddLoad(p, false); err == nil {
		t.Error("where it isn't, it goes")
	}
	g := append([]byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;"), make([]byte, emojiAddMaxBytes)...)
	p = filepath.Join(t.TempDir(), "a.gif")
	if err := os.WriteFile(p, g, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := emojiAddLoad(p, true); err == nil || !strings.Contains(err.Error(), "1 MB") {
		t.Errorf("a big GIF: %v", err)
	}
}
