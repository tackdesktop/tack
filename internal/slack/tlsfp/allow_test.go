package tlsfp

import (
	"net/url"
	"testing"
)

func TestAllow(t *testing.T) {
	was := loopbackOnly.Load()
	loopbackOnly.Store(true)
	defer func() { loopbackOnly.Store(was); allowed.Store(nil) }()
	check := func(raw string) bool {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return CheckURL(u) == nil
	}
	if check("https://acme.slack.com/") || CheckAddr("acme.slack.com:443") == nil {
		t.Error("open before Allow")
	}
	Allow(func(h string) bool { return h == "acme.slack.com" })
	for raw, want := range map[string]bool{"https://acme.slack.com/x": true, "wss://ACME.slack.com./": true, "http://acme.slack.com/": false,
		"https://acme.slack.com:8443/": false, "https://other.example/": false, "http://127.0.0.1:9/": true} {
		if check(raw) != want {
			t.Errorf("%s: want %v", raw, want)
		}
	}
	if CheckAddr("acme.slack.com:443") != nil || CheckAddr("acme.slack.com:80") == nil || CheckAddr("other.example:443") == nil {
		t.Error("addresses")
	}
}
