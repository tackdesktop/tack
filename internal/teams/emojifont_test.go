package teams

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A font that fails to open, or stops answering, doesn't break every emoji
// for good.
func TestEmojiFontComesBack(t *testing.T) {
	if _, err := os.Stat(appleEmoji); err != nil {
		t.Skip("not a Mac")
	}
	joy := []rune{0x1f602}
	s := emojiSource{path: filepath.Join(t.TempDir(), "none")}
	if _, ok := s.png(joy); ok {
		t.Fatal("a picture from nowhere")
	}
	s.path = appleEmoji
	if _, ok := s.png(joy); ok {
		t.Error("tried again at once")
	}
	s.again = time.Time{}
	if b, ok := s.png(joy); !ok || len(b) == 0 {
		t.Fatal("no picture after the font came back")
	}
	s.font.f.Close() // somebody closed it under us
	if b, ok := s.png(joy); !ok || len(b) == 0 {
		t.Error("no picture after the file was closed")
	}
}
