# goh264 in Tack

This is [thesyncim/goh264](https://github.com/thesyncim/goh264) at `14b36a2bfcc4` (2026-07-14), a pure-Go H.264 decoder shaped after FFmpeg's, from the Go module proxy. Tack decodes the others' cameras and shared screens with it (`internal/huddle/video.go`).

Licence: LGPL-2.1 (`LICENSE`), and see `PATENTS.md`. The copy here, with the change below, is its complete source.

What changed, in `internal/h264`:

- `simple_dpb.go`, `simple_decode.go`: a picture lets go of the pictures it was predicted from once it is no reference itself (`dropLeft`, between one packet and the next), and a recycled one clears its lists. Upstream keeps them, and each of those keeps its own, so every picture since the last keyframe stayed in memory: 189 MB after half a minute of a 640x360 camera. `TestDecoderLetsGo` in `internal/huddle` measures it.
- Left out: the tests, their data, and the `cmd`, `tools`, `scripts` and `docs` directories.

Drop the copy and the `replace` in Tack's `go.mod` once upstream lets go of them.
