package teams

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"regexp"

	"github.com/some-du6e/clack/internal/demo"
	"github.com/some-du6e/clack/internal/imgcache"
)

// A new emoji of the organisation's. Its picture goes to the media service, for
// everybody in the organisation to read, and its name to Teams. Who may add one is the
// organisation's choice: by default everybody, and only administrators take one away.

const (
	emojiSide  = 128     // what one is scaled to, twice and more what is drawn
	emojiBytes = 2999232 // the most Teams takes of a picture
)

var (
	emojiPath = regexp.MustCompile(`^/api/csa/[a-z0-9-]+/api/v1/customemoji/metadata$`)
	emojiFull = regexp.MustCompile(`(?i)max number of emojis`)
)

// emojiTooMany is the reason of a refusal when the organisation has all it can have.
const emojiTooMany = "TooManyEmojis"

// allowedEmoji is the rule for this write, on a host already checked.
func allowedEmoji(method string, u *url.URL) bool {
	return method == http.MethodPost && u.RawQuery == "" && emojiPath.MatchString(u.EscapedPath())
}

// NewEmoji adds one and returns the name it has here and where its picture is served.
func (b *Bridge) NewEmoji(name string, picture []byte) (called, at string, err error) {
	if b.remote == nil || b.remote.me.Tenant == "" {
		return "", "", errNotHere
	}
	if _, std := b.hexByEmoji[name]; std {
		return "", "", &demo.Refusal{Code: "error_name_taken_i18n", Err: errors.New("teams: o nome é de um emoji padrão")}
	}
	picture, err = emojiPicture(picture)
	if err != nil {
		return "", "", err
	}
	ctx, cancel := b.writing()
	defer cancel()
	id, _, err := b.remote.store(ctx, "*:tid:"+b.remote.me.Tenant, "Unknown", name, picture)
	if err != nil {
		return "", "", emojiRefused(err)
	}
	var made struct {
		ID string `json:"id"`
	}
	err = b.remote.ask(ctx, request{what: "emoji novo", method: http.MethodPost, aud: audCSA, url: b.remote.csa + "/api/v1/customemoji/metadata",
		headers: orgEmojiHeaders, body: obj{"shortcuts": []string{name}, "documentId": id}}, &made)
	if err != nil {
		return "", "", emojiRefused(err)
	}
	if !orgEmojiRe.MatchString(made.ID) { // it is there all the same: this is how one is called
		made.ID = name + ";" + id
	}
	called, at, ok := b.orgEmojiNamed(made.ID)
	if !ok {
		return "", "", errNotHere
	}
	return called, at, nil
}

// emojiRefused is err with the code Slack has for it.
func emojiRefused(err error) error {
	code := codeOf(err)
	switch {
	case isStatus(err, http.StatusConflict):
		code = "error_name_taken"
	case refusalCode(err) == emojiTooMany:
		code = "emoji_limit_reached"
	case isStatus(err, http.StatusRequestEntityTooLarge):
		code = "error_too_big"
	}
	return &demo.Refusal{Code: code, Err: err}
}

// emojiPicture is a picture as Teams takes one for an emoji: a PNG, a JPEG or a GIF.
// Teams draws it in a square, so one that isn't gets empty room around it.
func emojiPicture(data []byte) ([]byte, error) {
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, &demo.Refusal{Code: "error_bad_format", Err: err}
	}
	if kind == "gif" { // it may move
		if len(data) > emojiBytes {
			return nil, &demo.Refusal{Code: "error_too_big", Err: errBig}
		}
		return data, nil
	}
	if kind == "png" && cfg.Width == cfg.Height && cfg.Width <= emojiSide && len(data) <= emojiBytes {
		return data, nil
	}
	var out bytes.Buffer
	err = imgcache.WithBudget(context.Background(), func(b *imgcache.Budget) error {
		img, err := imgcache.DecodeBudget(data, imgcache.MaxPixels, imgcache.MaxSide, b)
		if err != nil {
			return err
		}
		if img, err = squared(img, b); err != nil {
			return err
		}
		return png.Encode(&out, img)
	})
	if err != nil {
		return nil, &demo.Refusal{Code: "error_bad_format", Err: err}
	}
	return out.Bytes(), nil
}
