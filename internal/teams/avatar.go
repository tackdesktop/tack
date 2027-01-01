package teams

import (
	"bytes"
	"hash/fnv"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// image draws the avatars (initials on a colour) and the team's icon.
func (b *Bridge) image(path string) ([]byte, string, bool) {
	name, id := "", ""
	if key, is := strings.CutPrefix(path, "teams/media/"); is {
		return b.media(key)
	}
	rest, ok := strings.CutPrefix(path, "teams/avatar/") // <user id>/<hash>-<px>.png
	letters := ok
	if !ok {
		rest, ok = strings.CutPrefix(path, "teams/face/") // imgcache.Unlettered's
	}
	if ok {
		id, rest, ok = strings.Cut(rest, "/")
		_, rest, _ = strings.Cut(rest, "-")
		name = b.nameOf(id)
		if id == appID {
			name = "Microsoft Teams"
		}
	} else if rest, ok = strings.CutPrefix(path, "demo/team/"); ok {
		name, letters = b.tenant.Name, true
	}
	px, err := strconv.Atoi(strings.TrimSuffix(rest, ".png"))
	if !ok || err != nil || px <= 0 || px > 1024 {
		return nil, "", false
	}
	if photo := b.photo(id); photo != nil {
		if out, err := scaled(photo, px); err == nil {
			return out, "image/png", true
		}
	}
	out, err := drawInitials(name, px, letters)
	return out, "image/png", err == nil
}

func initials(name string) string {
	f := strings.Fields(name)
	if len(f) == 0 {
		return "?"
	}
	out := []rune{unicode.ToUpper([]rune(f[0])[0])}
	if len(f) > 1 {
		out = append(out, unicode.ToUpper([]rune(f[len(f)-1])[0]))
	}
	return string(out)
}

var palette = []color.RGBA{{0x4a, 0x15, 0x4b, 255}, {0x12, 0x64, 0xa3, 255}, {0x00, 0x7a, 0x5a, 255}, {0xb3, 0x5c, 0x00, 255},
	{0xa3, 0x2d, 0x4e, 255}, {0x3b, 0x4c, 0xa8, 255}, {0x2b, 0x6c, 0x73, 255}, {0x7a, 0x4a, 0x2b, 255}}

func drawInitials(name string, px int, letters bool) ([]byte, error) {
	h := fnv.New32a()
	h.Write([]byte(name))
	img := image.NewRGBA(image.Rect(0, 0, px, px))
	draw.Draw(img, img.Bounds(), image.NewUniform(palette[h.Sum32()%uint32(len(palette))]), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if !letters {
		err := png.Encode(&buf, img)
		return buf.Bytes(), err
	}
	f, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(px) * 0.42, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	defer face.Close()
	text := initials(name)
	d := font.Drawer{Dst: img, Src: image.White, Face: face}
	bounds, _ := d.BoundString(text)
	d.Dot = fixed.Point26_6{X: (fixed.I(px) - bounds.Max.X - bounds.Min.X) / 2, Y: (fixed.I(px) - bounds.Max.Y - bounds.Min.Y) / 2}
	d.DrawString(text)
	err = png.Encode(&buf, img)
	return buf.Bytes(), err
}
