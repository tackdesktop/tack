package media

import (
	"image"
	"time"
)

// Stills are the pictures of the video data, whose type is mime, at those moments: nil for
// one that there isn't. most is their longer side's limit, 0 for their own size. Without
// exact they may be from somewhat before or after, which is quicker. It takes a while, and
// is nil where the system can't.
var Stills func(data []byte, mime string, at []time.Duration, most int, exact bool) ([]*image.RGBA, error)
