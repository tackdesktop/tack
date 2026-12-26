// Package report tells the project about crashes, failures and start times,
// if the person said it may. It speaks Sentry's protocol, which GlitchTip and
// others take too, without their library.
//
// What goes out is a closed list, built here field by field: the version, the
// system, where in Tack's own code something broke, and how long opening
// took. No text the app shows or receives ever goes: not even a panic's
// message, which could quote one.
package report

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Consent is the person's answer.
type Consent int

const (
	Unasked Consent = iota
	Yes
	No
)

// most is how much one run sends: a failure that repeats says it once.
const most = 20

// Reporter sends to one project. A nil Reporter does nothing.
type Reporter struct {
	to      string // the envelope address
	key     string
	host    string
	release string
	file    string
	client  *http.Client

	mu      sync.Mutex
	consent Consent
	id      string // this installation's: random, tied to nothing
	waiting []event
	sent    int
	seen    map[string]bool
	busy    sync.WaitGroup
}

type event struct {
	kind string // "event", "transaction"
	body map[string]any
}

type saved struct {
	Send bool   `json:"send"`
	ID   string `json:"id,omitempty"`
}

// New reads the answer kept in dir. dsn is the project's address; without
// one, as in a build of your own, nothing is ever sent or asked.
func New(dsn, release, dir string) *Reporter {
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "https" || u.User.Username() == "" || u.Host == "" || strings.Trim(u.Path, "/") == "" {
		return nil
	}
	r := &Reporter{to: "https://" + u.Host + "/api/" + strings.Trim(u.Path, "/") + "/envelope/", key: u.User.Username(), host: u.Hostname(),
		release: release, file: filepath.Join(dir, "report.json"), seen: map[string]bool{},
		client: &http.Client{Timeout: 15 * time.Second, Transport: only(u.Host), CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirected") }}}
	if raw, err := os.ReadFile(r.file); err == nil {
		var s saved
		if json.Unmarshal(raw, &s) == nil {
			r.id, r.consent = s.ID, No
			if s.Send {
				r.consent = Yes
			}
		}
	}
	return r
}

// only reaches the project's host and nothing else. Tack shuts the process's
// other connections (tlsfp.LoopbackOnly), so reports bring their own.
func only(host string) http.RoundTripper {
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(strings.Trim(host, "[]"), "443")
	}
	d := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Transport{TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 10 * time.Second, MaxIdleConns: 1, ForceAttemptHTTP2: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != host {
				return nil, errHost
			}
			return d.DialContext(ctx, network, addr)
		}}
}

var errHost = errors.New("report: not the project's host")

// Host is where reports go.
func (r *Reporter) Host() string {
	if r == nil {
		return ""
	}
	return r.host
}

// Answer is what the person said.
func (r *Reporter) Answer() Consent {
	if r == nil {
		return No
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.consent
}

// Allow keeps the answer. A yes sends what this run has gathered; a no drops
// it, and the installation's id.
func (r *Reporter) Allow(yes bool) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	r.consent = No
	if yes {
		r.consent = Yes
		if r.id == "" {
			r.id = random(16)
		}
	} else {
		r.id = ""
	}
	raw, _ := json.Marshal(saved{yes, r.id})
	waiting := r.waiting
	r.waiting = nil
	r.mu.Unlock()
	if yes {
		for _, e := range waiting {
			r.add(e)
		}
	}
	return os.WriteFile(r.file, raw, 0o600)
}

// Failure is an error that may be told: Report says it without anything of
// the person's.
type Failure interface {
	error
	Report() string
}

// Error tells that where, a fixed name in the code, failed with err. An
// error that isn't a Failure goes by its type alone.
func (r *Reporter) Error(where string, err error) {
	if r == nil || err == nil || errors.Is(err, context.Canceled) {
		return
	}
	what := "error"
	var f Failure
	if errors.As(err, &f) {
		what = f.Report()
	} else if errors.Is(err, context.DeadlineExceeded) {
		what = "timeout"
	}
	r.once(where+" "+what, event{"event", map[string]any{"level": "error", "exception": map[string]any{"values": []any{map[string]any{"type": where, "value": what}}},
		"fingerprint": []string{where, what}}})
}

// Took tells how long name, a fixed name in the code, took since start.
func (r *Reporter) Took(name string, start time.Time, d time.Duration) {
	if r == nil || d <= 0 || d > time.Hour {
		return
	}
	r.once("took "+name, event{"transaction", map[string]any{"type": "transaction", "transaction": name, "start_timestamp": stamp(start), "timestamp": stamp(start.Add(d)),
		"spans": []any{}, "contexts": map[string]any{"trace": map[string]any{"trace_id": random(16), "span_id": random(8), "op": "tack", "status": "ok"}}}})
}

// Crash tells of the last run's crash, from what the runtime wrote (what is
// in file, or nothing).
func (r *Reporter) Crash(file string) {
	if r == nil || r.Answer() == No {
		return
	}
	f, err := os.Open(file)
	if err != nil {
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil {
		return
	}
	if c, ok := parseCrash(string(raw)); ok {
		r.once("crash", event{"event", c})
	}
}

// Wait gives reports under way d to finish.
func (r *Reporter) Wait(d time.Duration) {
	if r == nil {
		return
	}
	done := make(chan struct{})
	go func() { r.busy.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
	}
}

func (r *Reporter) once(key string, e event) {
	r.mu.Lock()
	again := r.seen[key]
	r.seen[key] = true
	r.mu.Unlock()
	if !again {
		r.add(e)
	}
}

func (r *Reporter) add(e event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.consent == No || r.sent+len(r.waiting) >= most:
		return
	case r.consent == Unasked:
		r.waiting = append(r.waiting, e)
		return
	}
	r.sent++
	id := random(16)
	body := map[string]any{"event_id": id, "timestamp": stamp(time.Now()), "platform": "go", "release": r.release, "environment": "production",
		"user": map[string]any{"id": r.id}, "tags": map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH}}
	for k, v := range e.body {
		body[k] = v
	}
	ctx, _ := body["contexts"].(map[string]any)
	all := map[string]any{"os": map[string]any{"name": map[string]string{"darwin": "macOS", "windows": "Windows", "linux": "Linux"}[runtime.GOOS], "version": osVersion()},
		"device": map[string]any{"arch": runtime.GOARCH}, "runtime": map[string]any{"name": "go", "version": runtime.Version()}}
	for k, v := range ctx {
		all[k] = v
	}
	body["contexts"] = all
	r.busy.Add(1)
	go func() {
		defer r.busy.Done()
		if err := r.send(id, e.kind, body); err != nil {
			log.Printf("report: not sent: %v", errors.Unwrap(err))
			return
		}
		log.Printf("report: sent %s %s", e.kind, id) // so the person can see what went
	}()
}

func (r *Reporter) send(id, kind string, body map[string]any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	_ = enc.Encode(map[string]any{"event_id": id, "sent_at": time.Now().UTC().Format(time.RFC3339)})
	_ = enc.Encode(map[string]any{"type": kind, "length": len(raw)})
	b.Write(raw)
	b.WriteByte('\n')
	req, err := http.NewRequest("POST", r.to, &b)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-sentry-envelope")
	req.Header.Set("User-Agent", "tack")
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_client=tack/1, sentry_key="+r.key)
	res, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode > 299 {
		return &url.Error{Op: "report", URL: r.host, Err: errors.New(res.Status)}
	}
	return nil
}

func stamp(t time.Time) float64 { return float64(t.UnixMilli()) / 1000 }

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
