package messages

import "github.com/some-du6e/clack/internal/ui/richview"

func init() { richview.OSClipboard = func() bool { return false } }
