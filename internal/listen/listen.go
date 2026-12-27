// Package listen turns a call's sound into text on this computer. The work is
// tack-listen's (native/listen), a process of its own that uses the system's
// on-device transcription: no sound leaves the computer, and it is gone when
// the call ends.
package listen

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Line is something said. The same ID comes again as it becomes clearer, until
// Final.
type Line struct {
	ID    string
	Mine  bool // the viewer's own voice
	Text  string
	Final bool
}

// Why it doesn't work, for the interface to say in words.
var (
	ErrSystem   = errors.New("listen: this system has no transcription")
	ErrLanguage = errors.New("listen: no transcription in this language")
	ErrFailed   = errors.New("listen: the transcription stopped")
)

// Events are what a Listener tells, from a goroutine of its own.
type Events struct {
	Line func(Line)
	// Ready is once it hears; until then it may be getting the language.
	Ready func()
	// Failed is once, when it stops by itself.
	Failed func(error)
}

const (
	mine   = 0
	theirs = 1

	rate  = 16000
	quiet = 200 * time.Millisecond // without sound for this long, it is told silence
	tick  = 100 * time.Millisecond
)

type chunk struct {
	channel byte
	pcm     []byte
}

// Listener is a transcription going on.
type Listener struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	queue  chan chunk
	closed chan struct{}
	done   chan struct{}
	once   sync.Once
}

// Path is where the transcriber is: beside the app's own program.
func Path() string {
	if p := os.Getenv("TACK_LISTEN"); p != "" {
		return p
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return ""
	}
	p := filepath.Join(filepath.Dir(exe), "tack-listen")
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return ""
	}
	return p
}

// Start begins a transcription in language ("pt-BR").
func Start(path, language string, ev Events) (*Listener, error) {
	if path == "" {
		return nil, ErrSystem
	}
	cmd := exec.Command(path, language)
	cmd.WaitDelay = 3 * time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	l := &Listener{cmd: cmd, in: in, queue: make(chan chunk, 256), closed: make(chan struct{}), done: make(chan struct{})}
	go l.feed()
	go l.follow(out, ev)
	return l, nil
}

// Mine takes the viewer's sound: 48 kHz, one channel. It never waits: sound
// nobody has time for is dropped.
func (l *Listener) Mine(pcm []int16) { l.put(mine, down(pcm, 1)) }

// Theirs takes the others' sound: 48 kHz, two channels.
func (l *Listener) Theirs(pcm []int16) { l.put(theirs, down(pcm, 2)) }

func (l *Listener) put(ch byte, pcm []byte) {
	select {
	case l.queue <- chunk{ch, pcm}:
	default:
	}
}

// Close ends it. What was being said still arrives, for a moment.
func (l *Listener) Close() {
	l.once.Do(func() { close(l.closed) })
	select {
	case <-l.done:
	case <-time.After(3 * time.Second):
		_ = l.cmd.Process.Kill()
		<-l.done
	}
}

// down makes 48 kHz sound of n channels 16 kHz of one: each sample is the mean
// of the three it stands for, which is all the filter speech needs.
func down(pcm []int16, n int) []byte {
	step := 3 * n
	out := make([]byte, 0, len(pcm)/step*2)
	for i := 0; i+step <= len(pcm); i += step {
		sum := 0
		for _, v := range pcm[i : i+step] {
			sum += int(v)
		}
		out = binary.LittleEndian.AppendUint16(out, uint16(int16(sum/step)))
	}
	return out
}

// feed writes the sound, and silence where none comes: a pause is what ends a
// sentence, and a quiet connection sends nothing.
func (l *Listener) feed() {
	defer l.in.Close()
	var last [2]time.Time
	silence := make([]byte, rate*2/int(time.Second/tick))
	t := time.NewTicker(tick)
	defer t.Stop()
	write := func(c chunk) bool {
		head := binary.LittleEndian.AppendUint32([]byte{c.channel}, uint32(len(c.pcm)))
		_, err := l.in.Write(append(head, c.pcm...))
		return err == nil
	}
	for {
		select {
		case <-l.closed:
			return
		case <-l.done:
			return
		case c := <-l.queue:
			last[c.channel] = time.Now()
			if !write(c) {
				return
			}
		case now := <-t.C:
			for ch := range last {
				if now.Sub(last[ch]) >= quiet && !write(chunk{byte(ch), silence}) {
					return
				}
			}
		}
	}
}

// words reports whether s says something: a pause may come as a lone ".".
func words(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
}

func (l *Listener) follow(out io.Reader, ev Events) {
	var n [2]int
	why := ErrFailed
	r := bufio.NewScanner(out)
	r.Buffer(nil, 1<<20)
	for r.Scan() {
		var m struct {
			Ch    int
			Text  string
			Final bool
			State string
			Error string
		}
		if json.Unmarshal(r.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Error == "system" || m.Error == "unsupported":
			why = ErrSystem
		case m.Error == "language":
			why = ErrLanguage
		case m.State == "ready" && ev.Ready != nil:
			ev.Ready()
		case words(m.Text) && (m.Ch == mine || m.Ch == theirs) && ev.Line != nil:
			ev.Line(Line{ID: strconv.Itoa(m.Ch) + "-" + strconv.Itoa(n[m.Ch]), Mine: m.Ch == mine, Text: m.Text, Final: m.Final})
			if m.Final {
				n[m.Ch]++
			}
		}
	}
	_ = l.cmd.Wait()
	close(l.done)
	select {
	case <-l.closed:
	default:
		if ev.Failed != nil {
			ev.Failed(why)
		}
	}
}
