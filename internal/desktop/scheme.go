package desktop

import (
	"log"
	"strings"
	"sync"
	"time"
)

// SchemeLoan takes a URL scheme from the app that has it for as long as a
// sign-in needs, and gives it back: Tack needs one slack:// link, not the
// links the person's Slack app opens the rest of the time. Only macOS.
type SchemeLoan struct {
	Scheme string
	// Home is where the scheme goes when nobody is known to have had it
	// before: the path of the app it belongs to, if that is installed.
	Home string

	mu    sync.Mutex
	from  string
	timer *time.Timer

	owner func(string) string // tests
	own   func() string
	set   func(app, scheme string) error
}

func (l *SchemeLoan) init() {
	if l.owner == nil {
		l.owner, l.own, l.set = schemeOwner, ownBundle, setSchemeOwner
	}
}

// Take makes this app open the scheme's links until Return, or for d.
func (l *SchemeLoan) Take(d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	me := l.own()
	if !strings.HasSuffix(me, ".app") {
		return
	}
	if at := l.owner(l.Scheme); at != me {
		l.from = at
		if err := l.set(me, l.Scheme); err != nil {
			log.Print(err)
		}
	}
	if l.timer != nil {
		l.timer.Stop()
	}
	l.timer = time.AfterFunc(d, l.Return)
}

// Return gives the scheme back. At the start of the app it undoes a loan
// that a crash left open, or macOS picking this app by itself.
func (l *SchemeLoan) Return() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	to := l.from
	l.from = ""
	if to == "" {
		to = l.Home
	}
	if me := l.own(); to == "" || to == me || !strings.HasSuffix(me, ".app") || l.owner(l.Scheme) != me {
		return
	}
	if err := l.set(to, l.Scheme); err != nil {
		log.Print(err)
	}
}
