package teams

import (
	"bytes"
	"image"
	"image/color"
	gifs "image/gif"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/some-du6e/clack/internal/demo"
)

// The GIFs of the made-up company: shapes that move, drawn here and found by their names.

const madeUpGIF = "https://media.giphy.com/media/tack-"

func madeUpGIFs(words string) []demo.GIF {
	var out []demo.GIF
	for i, name := range []string{say("Party", "Festa"), say("Well done", "Mandou bem"), say("Applause", "Aplausos"), say("Good morning", "Bom dia"), say("Coffee", "Café"),
		say("Thank you", "Obrigado"), say("Let’s go", "Vamos lá"), say("Friday", "Sexta-feira"), say("It works", "Funcionou"), say("Hello", "Olá"), say("Thinking", "Pensando"), say("On it", "Deixa comigo")} {
		if strings.Contains(strings.ToLower(name), strings.ToLower(words)) {
			out = append(out, demo.GIF{URL: madeUpGIF + strconv.Itoa(i) + "/giphy.gif", Title: name, W: 240, H: 180 + 20*(i%4)})
		}
	}
	return out
}

var gifsDrawn sync.Map // address -> []byte

// drawnGIF is the GIF at an address of madeUpGIFs, nil for another.
func drawnGIF(at string) []byte {
	rest, ok := strings.CutPrefix(at, madeUpGIF)
	n, err := strconv.Atoi(strings.TrimSuffix(rest, "/giphy.gif"))
	if !ok || err != nil || n < 0 {
		return nil
	}
	if b, ok := gifsDrawn.Load(at); ok {
		return b.([]byte)
	}
	const frames = 16
	w, h := 240, 180+20*(n%4)
	hues := []color.Color{color.RGBA{0xe0, 0x1e, 0x5a, 255}, color.RGBA{0x2e, 0xb6, 0x7d, 255}, color.RGBA{0x36, 0xc5, 0xf0, 255}, color.RGBA{0xec, 0xb2, 0x2e, 255}, color.RGBA{0x61, 0x1f, 0x69, 255}}
	pal := append(color.Palette{hues[n%len(hues)], color.White}, hues...)
	g := gifs.GIF{}
	for f := range frames {
		turn := 2 * math.Pi * float64(f) / frames
		m := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		for y := range h {
			for x := range w {
				dx, dy := float64(x-w/2), float64(y-h/2)
				far, angle := math.Hypot(dx, dy), math.Atan2(dy, dx)
				on := false
				switch n % 4 {
				case 0: // a ball that jumps
					on = math.Hypot(dx, dy-45+70*math.Abs(math.Sin(turn/2))) < 30
				case 1: // a star that turns
					on = far < 50+22*math.Cos(5*(angle+turn/5))
				case 2: // rings that open
					on = math.Mod(far+60-30*turn/math.Pi, 60) < 18
				case 3: // rays
					on = math.Cos(8*angle+turn) > .35 && far > 34 || far < 24
				}
				if on {
					m.Pix[y*m.Stride+x] = 1
				}
			}
		}
		g.Image, g.Delay = append(g.Image, m), append(g.Delay, 7)
	}
	var b bytes.Buffer
	_ = gifs.EncodeAll(&b, &g)
	gifsDrawn.Store(at, b.Bytes())
	return b.Bytes()
}
