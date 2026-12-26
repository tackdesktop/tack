package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/some-du6e/clack/internal/slack/tlsfp"
)

type told struct{}

func (told) Error() string  { return "Ana wrote: the secret plan" }
func (told) Report() string { return "history answered 500" }

// inbox is a reporter whose project is here.
func inbox(t *testing.T, dir string) (*Reporter, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	s := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		mu.Lock()
		got = append(got, q.URL.Path+"\n"+string(b))
		mu.Unlock()
	}))
	t.Cleanup(s.Close)
	r := New("https://key@"+strings.TrimPrefix(s.URL, "https://")+"/33", "tack@1", dir)
	r.client = s.Client()
	return r, func() []string {
		r.Wait(5 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

const crash = `clack crash output: tack v1
panic: Ana Modelo said "meet at 5" to ana@contoso.example
[signal SIGSEGV: segmentation violation code=0x2 addr=0x0 pc=0x1]

goroutine 7 gp=0x1 m=3 mp=0x2 [running]:
main.deep(0xc000123, {0x1, 0x2})
	github.com/some-du6e/clack/internal/teams/bridge.go:42 +0x1c
main.(*T).run.func1()
	/Users/somebody/work/clack/cmd/clack/tack.go:7 +0x2
created by main.main in goroutine 1
	/opt/homebrew/Cellar/go/1.27.1/libexec/src/runtime/proc.go:9 +0x2

goroutine 8 [select]:
other.one()
	x.go:1
`

// Nothing leaves before a yes; a yes sends what waited; a no drops it.
func TestConsent(t *testing.T) {
	dir := t.TempDir()
	r, got := inbox(t, dir)
	r.Took("open", time.Now(), time.Second)
	r.Error("connect", told{})
	if n := len(got()); n != 0 || r.Answer() != Unasked {
		t.Fatalf("%d sent before anybody was asked", n)
	}
	if err := r.Allow(true); err != nil {
		t.Fatal(err)
	}
	if n := len(got()); n != 2 {
		t.Fatalf("%d sent after a yes", n)
	}
	again, _ := inbox(t, dir)
	if again.Answer() != Yes || again.id != r.id || r.id == "" {
		t.Error("the answer or the id wasn't kept")
	}
	if err := r.Allow(false); err != nil {
		t.Fatal(err)
	}
	r.Error("other", told{})
	if n := len(got()); n != 2 {
		t.Error("sent after a no")
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "report.json")); strings.Contains(string(raw), again.id) {
		t.Error("the id stayed after a no")
	}
}

// Reports hold where it broke and nothing anybody wrote.
func TestNothingOfThePersons(t *testing.T) {
	r, got := inbox(t, t.TempDir())
	_ = r.Allow(true)
	file := filepath.Join(t.TempDir(), "crash.log")
	if err := os.WriteFile(file, []byte(crash), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Crash(file)
	r.Error("send", fmt.Errorf("sending: %w", told{}))
	r.Error("read", errors.New(`Get "https://teams.example/19:secret": Ana`))
	all := strings.Join(got(), "\n")
	host, _ := os.Hostname()
	for _, no := range []string{"Ana", "contoso", "meet at", "secret", "somebody", "teams.example", "0xc000123", host} {
		if no != "" && strings.Contains(all, no) {
			t.Errorf("%q went out:\n%s", no, all)
		}
	}
	for _, want := range []string{"/api/33/envelope/", `"filename":"github.com/some-du6e/clack/internal/teams/bridge.go"`, `"filename":"clack/cmd/clack/tack.go"`, `"filename":"runtime/proc.go"`, `"function":"main.(*T).run.func1"`, "SIGSEGV", "history answered 500", `"release":"tack@1"`} {
		if !strings.Contains(all, want) {
			t.Errorf("no %s in\n%s", want, all)
		}
	}
	if strings.Contains(all, "other.one") {
		t.Error("another goroutine's functions went too")
	}
}

func TestCrashKinds(t *testing.T) {
	const tail = "\n\ngoroutine 1 [running]:\nmain.main()\n\tx.go:1 +0x1\n"
	for in, want := range map[string]string{
		"panic: runtime error: index out of range [5] with length 3": "runtime error: index out of range",
		"fatal error: all goroutines are asleep - deadlock!":         "fatal error: all goroutines are asleep - deadlock",
		"panic: x": "panic: (its message stays on the computer)",
	} {
		c, ok := parseCrash(in + tail)
		raw, _ := json.Marshal(c)
		var e struct {
			Exception struct {
				Values []struct{ Type, Value string }
			}
		}
		_ = json.Unmarshal(raw, &e)
		if !ok || e.Exception.Values[0].Type+": "+e.Exception.Values[0].Value != want {
			t.Errorf("%s: %s", in, raw)
		}
	}
	if _, ok := parseCrash("clack crash output: tack\nsome library's note\n"); ok {
		t.Error("a note taken for a crash")
	}
}

func TestNoProject(t *testing.T) {
	for _, dsn := range []string{"", "http://k@h/1", "https://h/1", "https://k@h/"} {
		if New(dsn, "", t.TempDir()) != nil {
			t.Errorf("%q", dsn)
		}
	}
	var r *Reporter
	r.Error("x", told{})
	r.Took("x", time.Now(), time.Second)
	r.Crash("x")
	r.Wait(0)
	if r.Answer() != No || r.Allow(true) != nil {
		t.Error("a nil reporter does something")
	}
}

// Tack's process reaches loopback only: reports get through to their own
// host all the same, and to no other.
func TestThroughTheLock(t *testing.T) {
	tlsfp.LoopbackOnly()
	r := New("https://key@reports.invalid/1", "", t.TempDir())
	_, err := r.client.Get("https://reports.invalid/")
	var dns *net.DNSError
	if !errors.As(err, &dns) {
		t.Errorf("stopped before looking for the host: %v", err)
	}
	if _, err := r.client.Get("https://elsewhere.invalid/"); !errors.Is(err, errHost) {
		t.Errorf("another host: %v", err)
	}
}

func TestLimits(t *testing.T) {
	r, got := inbox(t, t.TempDir())
	_ = r.Allow(true)
	for i := range 60 {
		r.Error(fmt.Sprint("place ", i%30), told{})
	}
	if n := len(got()); n != most {
		t.Errorf("%d sent", n)
	}
}
