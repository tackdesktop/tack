package core

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/some-du6e/clack/internal/slack"
)

// InStorage reports the address of a file the workspace keeps in its company's
// storage, which only Stored reads. Never one of Slack's.
func (a *App) InStorage(link string) bool {
	if a == nil || !a.NotSlack || a.Stored == nil {
		return false
	}
	u, err := url.Parse(link)
	return err == nil && u.Scheme == "https" && u.User == nil && u.Port() == "" && strings.HasSuffix(strings.ToLower(u.Hostname()), ".sharepoint.com")
}

// openRange is what the file at rawURL answers from its byte off on.
func (a *App) openRange(ctx context.Context, rawURL string, off int64) (*http.Response, slack.RangeInfo, error) {
	if !a.InStorage(rawURL) {
		return a.C.DownloadRange(ctx, rawURL, off, -1)
	}
	body, info, err := a.Stored(ctx, rawURL, off)
	if err != nil {
		return nil, info, err
	}
	return &http.Response{StatusCode: info.Status, Header: http.Header{}, Body: body}, info, nil
}
