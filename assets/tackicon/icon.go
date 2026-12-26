// Package tackicon embeds Tack's icon (build.py draws it).
package tackicon

import _ "embed"

//go:embed tack-32.png
var PNG32 []byte

//go:embed tack-64.png
var PNG64 []byte

//go:embed tack-128.png
var PNG128 []byte

//go:embed tack-512.png
var PNG512 []byte
