package desktop

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/some-du6e/clack/internal/slack/tlsfp"
)

// Product is the app whose releases this process follows. The zero Repo is
// Clack itself; the Teams app sets its own before anything else runs
// (SetProduct).
type Product struct {
	Name string // files are Name-<ver>-<os>-<arch>…, the app Name.app
	Exe  string // the program inside the app
	Repo string // owner/name on GitHub that publishes the releases
	// One of Keys signs every release: SHA256SUMS.sig is its signature of
	// SHA256SUMS. A release without a good one is refused, so taking over
	// the repository isn't enough to ship code. There are two while the
	// publisher changes keys.
	Keys []ed25519.PublicKey
}

var product = Product{Name: "Clack", Exe: "clack"}

// updateHTTP asks for the release's metadata.
var updateHTTP = tlsfp.Client

// SetProduct makes the updater follow p's releases, over connections of
// its own that reach GitHub's release hosts and nothing else, whatever the
// rest of the process is allowed (tlsfp.LoopbackOnly).
func SetProduct(p Product) {
	product = p
	ReleasesURL = "https://api.github.com/repos/" + p.Repo + "/releases/latest"
	ReleaseListURL = "https://api.github.com/repos/" + p.Repo + "/releases?per_page=20"
	updateHTTP = &http.Client{Transport: UpdateTransport(), CheckRedirect: sameHost}
}

// sameHost follows a redirect only within the host that was asked: GitHub
// answers with one once a repository is renamed or changes owners. The
// release's signature is checked all the same.
func sameHost(r *http.Request, via []*http.Request) error {
	if len(via) > 3 || r.URL.Scheme != via[0].URL.Scheme || r.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// UpdateTransport reaches the hosts releases come from, and loopback.
func UpdateTransport() http.RoundTripper {
	d := &net.Dialer{Timeout: 15 * time.Second}
	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if !tlsfp.LoopbackHost(host) && (port != "443" || host != "api.github.com" && !slices.Contains(GitHubHosts, host)) {
				return nil, ErrHost
			}
			return d.DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 30 * time.Second,
		MaxIdleConns: 2, ForceAttemptHTTP2: true,
	}
}

// ErrSignature: the release's checksums aren't signed with a key of the product's.
var ErrSignature = errors.New("update: the release isn't signed by its publisher")

const sigName = "SHA256SUMS.sig"

// checkSignature verifies sums against the base64 signature sig.
func checkSignature(keys []ed25519.PublicKey, sums, sig []byte) error {
	raw, err := base64.StdEncoding.DecodeString(string(trimSpace(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return ErrSignature
	}
	for _, k := range keys {
		if len(k) == ed25519.PublicKeySize && ed25519.Verify(k, sums, raw) {
			return nil
		}
	}
	return ErrSignature
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}
