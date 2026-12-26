package desktop

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"net/http"
	"testing"
)

func TestSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	sums := []byte("abc  Tack-1.0.0-macos-arm64.zip\n")
	sig := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sums)) + "\n")
	if err := checkSignature(pub, sums, sig); err != nil {
		t.Error(err)
	}
	for name, c := range map[string][2][]byte{
		"changed sums": {[]byte("abd  Tack-1.0.0-macos-arm64.zip\n"), sig},
		"no signature": {sums, nil},
		"not base64":   {sums, []byte("oi")},
	} {
		if err := checkSignature(pub, c[0], c[1]); !errors.Is(err, ErrSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUpdateTransportHosts(t *testing.T) {
	c := &http.Client{Transport: UpdateTransport()}
	for _, u := range []string{"https://example.com/", "http://github.com/", "https://github.com:8443/", "https://teams.microsoft.com/"} {
		if _, err := c.Get(u); !errors.Is(err, ErrHost) {
			t.Errorf("%s: %v", u, err)
		}
	}
}
