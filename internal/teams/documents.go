package teams

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/demo"
)

// Documents. As in Teams, a file for a chat goes to the viewer's OneDrive and
// is shared with the chat's people; one for a channel goes to the team's
// site, whose members already have access.

const (
	graph        = "https://graph.microsoft.com/v1.0"
	maxDocument  = 250 << 20
	documentPart = 15 * 320 << 10 // Graph wants multiples of 320 KiB
)

type document struct {
	Name, URL, UID string // UID is SharePoint's id for the item
	drive, item    string
}

var (
	graphUpload = regexp.MustCompile(`^/v1\.0/(me/drive/root:/Microsoft%20Teams%20Chat%20Files|drives/[^/]+/items/[^/]+:)/[^/]+:/createUploadSession$`)
	graphInvite = regexp.MustCompile(`^/v1\.0/drives/[^/]+/items/[^/]+/invite$`)
	graphRead   = regexp.MustCompile(`^/v1\.0/(users|teams/[^/]+/channels/[^/]+/filesFolder|drives/[^/]+/items/[^/]+/children)$`)
	uidRe       = regexp.MustCompile(`(?i)\{?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\}?`)
)

// allowedGraph is what the bridge asks of Microsoft Graph: people by name, a
// channel's folder and documents; and, to write, an upload and who may open it.
func allowedGraph(method, raw string, write bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "graph.microsoft.com" || u.User != nil || strings.Contains(u.Path, "..") {
		return false
	}
	p := u.EscapedPath()
	switch method {
	case "GET":
		return graphRead.MatchString(p) || graphPerson.MatchString(p) || graphSearch.MatchString(p)
	case "POST":
		if p == graphFind && u.RawQuery == "" { // it only reads
			return true
		}
		return write && u.RawQuery == "" && (graphUpload.MatchString(p) || graphInvite.MatchString(p) || allowedCalendar(method, p))
	case "PATCH":
		return write && u.RawQuery == "" && allowedCalendar(method, p)
	}
	return false
}

// uploadHost is where an upload session's address may point.
func uploadHost(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Port() == "" && strings.HasSuffix(u.Hostname(), ".sharepoint.com")
}

// document uploads a file to folder, a Graph item address ending in "/name:".
func (r *Remote) document(ctx context.Context, folder, name string, data []byte) (document, error) {
	d := document{Name: name}
	if !r.write || len(data) == 0 || len(data) > maxDocument {
		return d, errNotHere
	}
	var ses struct {
		URL string `json:"uploadUrl"`
	}
	if err := r.do(ctx, "envio de arquivo", "POST", audGraph, folder+"/"+url.PathEscape(name)+":/createUploadSession",
		obj{"item": obj{"@microsoft.graph.conflictBehavior": "rename"}}, &ses); err != nil {
		return d, err
	}
	if !uploadHost(ses.URL) {
		return d, errors.New("teams: endereço de envio inesperado")
	}
	var item struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Web    string `json:"webUrl"`
		Dav    string `json:"webDavUrl"`
		ETag   string `json:"eTag"`
		Parent struct {
			Drive string `json:"driveId"`
		} `json:"parentReference"`
	}
	for at := 0; at < len(data); at += documentPart {
		end := min(at+documentPart, len(data))
		args, _ := json.Marshal(obj{"url": ses.URL, "from": at, "total": len(data)})
		// the address carries its own permission: no token goes along
		expr := `(async () => {
			const args = ` + string(args) + `;
			const bytes = Uint8Array.from(atob('` + b64(data[at:end]) + `'), (c) => c.charCodeAt(0));
			let res;
			for (let i = 0; i < 4; i++) {
				if (i) await new Promise((done) => setTimeout(done, 1000 * 2 ** i));
				try {
					res = await fetch(args.url, {method: 'PUT', body: bytes, headers: {'Content-Range': 'bytes ' + args.from + '-' + (args.from + bytes.length - 1) + '/' + args.total}});
				} catch (error) { continue; }
				if (res.status < 500 && res.status !== 429) break;
			}
			if (!res) return {results: [{status: 599, body: null}]};
			let body = null;
			try { body = await res.json(); } catch (error) {}
			return {results: [{status: res.status, body: res.ok ? body : null}]};
		})()`
		if err := r.runFor(ctx, sending(end-at), "envio de arquivo", expr, &item); err != nil {
			return d, err
		}
	}
	if item.ID == "" || item.Parent.Drive == "" {
		return d, errors.New("teams: o envio do arquivo não terminou")
	}
	d.drive, d.item = item.Parent.Drive, item.ID
	if item.Name != "" {
		d.Name = item.Name
	}
	if d.URL = item.Dav; d.URL == "" {
		d.URL, _, _ = strings.Cut(item.Web, "?")
	}
	if m := uidRe.FindStringSubmatch(item.ETag); m != nil {
		d.UID = strings.ToLower(m[1])
	} else {
		d.UID = uuid()
	}
	return d, nil
}

// share lets people open d, without an e-mail.
func (r *Remote) share(ctx context.Context, d document, people []string) error {
	var to []obj
	for _, mri := range people {
		if oid, ok := strings.CutPrefix(mri, "8:orgid:"); ok && mri != "8:orgid:"+r.me.OID {
			to = append(to, obj{"objectId": oid})
		}
	}
	for len(to) > 0 {
		n := min(len(to), 50)
		if err := r.do(ctx, "permissão do arquivo", "POST", audGraph, graph+"/drives/"+url.PathEscape(d.drive)+"/items/"+url.PathEscape(d.item)+"/invite",
			obj{"recipients": to[:n], "requireSignIn": true, "sendInvitation": false, "roles": []string{"write"}}, nil); err != nil {
			return err
		}
		to = to[n:]
	}
	return nil
}

// folderFor is where a conversation's files go.
func (b *Bridge) folderFor(ctx context.Context, conv string) (string, error) {
	group := ""
	for _, t := range b.tenant.Teams {
		for _, c := range t.Channels {
			if c.ID == conv {
				group = t.Group
			}
		}
	}
	if group == "" {
		return graph + "/me/drive/root:/Microsoft%20Teams%20Chat%20Files", nil
	}
	at, _, err := b.remote.channelFolder(ctx, group, conv)
	return at + ":", err
}

// channelFolder is the address of a channel's folder, and its page.
func (r *Remote) channelFolder(ctx context.Context, group, conv string) (at, web string, err error) {
	var f struct {
		ID     string `json:"id"`
		Web    string `json:"webUrl"`
		Parent struct {
			Drive string `json:"driveId"`
		} `json:"parentReference"`
	}
	if err := r.do(ctx, "pasta do canal", "GET", audGraph, graph+"/teams/"+url.PathEscape(group)+"/channels/"+url.PathEscape(conv)+"/filesFolder", nil, &f); err != nil {
		return "", "", err
	}
	if f.ID == "" || f.Parent.Drive == "" {
		return "", "", errNotHere
	}
	return graph + "/drives/" + url.PathEscape(f.Parent.Drive) + "/items/" + url.PathEscape(f.ID), f.Web, nil
}

// sendDocuments uploads files and returns what the message says of them.
func (b *Bridge) sendDocuments(ctx context.Context, ch, conv string, files []demo.Upload) (string, error) {
	folder, err := b.folderFor(ctx, conv)
	if err != nil {
		return "", err
	}
	var props []obj
	for _, f := range files {
		d, err := b.remote.document(ctx, folder, safeFileName(f.Name), f.Data)
		if err != nil {
			return "", err
		}
		if !strings.HasPrefix(ch, "C") {
			b.umu.RLock()
			var people []string
			for _, id := range b.members[ch] {
				people = append(people, b.users[id].MRI)
			}
			b.umu.RUnlock()
			if err := b.remote.share(ctx, d, people); err != nil {
				return "", err // nobody could open it: better not to send it
			}
		}
		props = append(props, d.property())
	}
	raw, err := json.Marshal(props)
	return string(raw), err
}

// property is d as Teams writes it in a message's files.
func (d document) property() obj {
	kind := strings.ToLower(strings.TrimPrefix(path.Ext(d.Name), "."))
	site := ""
	for _, s := range []string{"/personal/", "/sites/", "/teams/"} {
		if i := strings.Index(d.URL, s); i > 0 {
			if j := strings.Index(d.URL[i+len(s):], "/"); j > 0 {
				site = d.URL[:i+len(s)+j+1]
				break
			}
		}
	}
	return obj{"@type": "http://schema.skype.com/File", "version": 2, "id": d.UID, "itemid": d.UID, "baseUrl": site, "type": kind, "fileType": kind,
		"title": d.Name, "fileName": d.Name, "state": "active", "objectUrl": d.URL,
		"fileInfo":         obj{"itemId": nil, "fileUrl": d.URL, "siteUrl": site, "serverRelativeUrl": "", "shareUrl": nil, "shareId": nil},
		"fileChicletState": obj{"serviceName": "p2p", "state": "active"}, "permissionScope": "users"}
}

// safeFileName drops what OneDrive refuses in a name.
func safeFileName(s string) string {
	s = strings.Map(func(c rune) rune {
		if c < ' ' || strings.ContainsRune(`"*:<>?/\|#%`, c) {
			return '_'
		}
		return c
	}, strings.TrimSpace(s))
	if s = strings.Trim(s, ". "); s == "" {
		s = "arquivo " + time.Now().Format("2006-01-02 15h04")
	}
	return s
}
