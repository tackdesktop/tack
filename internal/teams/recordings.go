package teams

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/some-du6e/clack/internal/slack"
)

// The transcript Teams itself makes of a recorded meeting is kept beside the
// recording, in the organization's SharePoint. A click on the recording's
// message brings it here, with the transcripts made on this computer.

const recordingRead = "tack_recording"

var recordingPath = regexp.MustCompile(`^/_api/v2\.1/(shares/u![A-Za-z0-9_-]+/driveItem|drives/[A-Za-z0-9!_-]+/items/[A-Za-z0-9_-]+/media/transcripts(/[A-Za-z0-9_%-]+/streamContent)?)$`)

var driveID = regexp.MustCompile(`^[A-Za-z0-9!_-]+$`)

// allowedRecording is the rule for these reads.
func allowedRecording(method string, u *url.URL) bool {
	return method == http.MethodGet && u.Scheme == "https" && u.User == nil && u.Port() == "" && strings.HasSuffix(u.Hostname(), ".sharepoint.com") && recordingPath.MatchString(u.EscapedPath())
}

// recordingOf is the address of the finished recording m announces.
func recordingOf(m rawMessage) (string, bool) {
	link := recordingLink.FindStringSubmatch(m.Content)
	if m.MessageType != "RichText/Media_CallRecording" || !strings.Contains(m.Content, `status="Success"`) || link == nil {
		return "", false
	}
	return html.UnescapeString(link[1]), true
}

func recordingButton(id string) slack.Attachment {
	raw, _ := json.Marshal([]any{obj{"type": "actions", "block_id": "r" + id, "elements": []any{
		obj{"type": "button", "action_id": recordingRead, "value": id, "text": obj{"type": "plain_text", "text": say("Get the transcript", "Trazer a transcrição")}}}}})
	return slack.Attachment{Blocks: raw, Fallback: say("Get the transcript", "Trazer a transcrição")}
}

var (
	errNoTranscript = errors.New("teams: gravação sem transcrição")
	errNoAccess     = errors.New("teams: sem acesso à gravação")
)

// turn is a part of a transcript, its time in seconds from the start.
type turn struct {
	who, text  string
	start, end float64
}

func (r *Remote) recordingText(ctx context.Context, link string) ([]turn, error) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), ".sharepoint.com") {
		return nil, errNoAccess
	}
	site := "https://" + u.Hostname()
	read := func(what, path string, out any) error {
		err := r.do(ctx, what, http.MethodGet, site, site+"/_api/v2.1/"+path, nil, out)
		switch {
		case isStatus(err, 401), isStatus(err, 403):
			return errNoAccess
		case isStatus(err, 404):
			return errNoTranscript
		}
		return err
	}
	var item struct {
		ID     string `json:"id"`
		Parent struct {
			Drive string `json:"driveId"`
		} `json:"parentReference"`
	}
	if err := read("gravação", "shares/u!"+base64.RawURLEncoding.EncodeToString([]byte(link))+"/driveItem?$select=id,parentReference", &item); err != nil {
		return nil, err
	}
	if !driveID.MatchString(item.ID) || !driveID.MatchString(item.Parent.Drive) {
		return nil, errNoAccess
	}
	base := "drives/" + item.Parent.Drive + "/items/" + item.ID + "/media/transcripts" // as they are: SharePoint's have a !
	var list struct {
		Value []struct {
			ID      string `json:"id"`
			Created string `json:"createdDateTime"`
			Visible *bool  `json:"isVisible"`
		} `json:"value"`
	}
	if err := read("transcrições da gravação", base, &list); err != nil {
		return nil, err
	}
	id, at := "", ""
	for _, t := range list.Value {
		if t.ID != "" && (t.Visible == nil || *t.Visible) && t.Created >= at {
			id, at = t.ID, t.Created
		}
	}
	if id == "" {
		return nil, errNoTranscript
	}
	var text struct {
		Entries []struct {
			Text  string `json:"text"`
			Who   string `json:"speakerDisplayName"`
			Start string `json:"startOffset"`
			End   string `json:"endOffset"`
		} `json:"entries"`
	}
	if err := read("transcrição", base+"/"+url.PathEscape(id)+"/streamContent?format=json", &text); err != nil {
		return nil, err
	}
	var out []turn
	for _, e := range text.Entries {
		if t := strings.TrimSpace(e.Text); t != "" {
			out = append(out, turn{orDefault(strings.TrimSpace(e.Who), "?"), t, offset(e.Start), offset(e.End)})
		}
	}
	if len(out) == 0 {
		return nil, errNoTranscript
	}
	return out, nil
}

// offset reads "00:01:02.5" as seconds.
func offset(s string) float64 {
	t := 0.0
	for _, p := range strings.Split(s, ":") {
		n, _ := strconv.ParseFloat(p, 64)
		t = t*60 + n
	}
	return t
}

// bringRecording puts a recording's transcript in the Calls conversation. The
// address comes from the message in Teams, never from the button.
func (b *Bridge) bringRecording(ch, ts string) {
	text, err := b.recording(ch, ts)
	switch {
	case errors.Is(err, errNoTranscript):
		text = say("Teams made no transcript of this recording.", "O Teams não fez a transcrição desta gravação.")
	case errors.Is(err, errNoAccess):
		text = say("You don’t have access to this recording’s transcript.", "Você não tem acesso à transcrição desta gravação.")
	case err != nil:
		log.Printf("teams: transcrição da reunião: %v", err)
		text = say("Couldn’t get the transcript. Try again.", "Não deu para trazer a transcrição. Tente de novo.")
	}
	b.whisper(ch, ts, text)
}

func (b *Bridge) recording(ch, ts string) (string, error) {
	conv, ok := b.convOf(ch)
	if !ok {
		return "", errNotHere
	}
	done := say("The transcript is in the Huddles conversation.", "A transcrição está na conversa Huddles.")
	id := teamsID(ts)
	if b.callOf(id) != nil {
		return done, nil
	}
	ctx, cancel := b.writing()
	defer cancel()
	m, err := b.remote.one(ctx, conv, id)
	if err != nil {
		return "", err
	}
	link, ok := recordingOf(m)
	if !ok {
		return "", errNoTranscript
	}
	turns, err := b.remote.recordingText(ctx, link)
	if err != nil {
		return "", err
	}
	// the message comes when the recording is ready: its start isn't told
	n, _ := strconv.ParseInt(id, 10, 64)
	start := n - int64(turns[len(turns)-1].end*1000)
	c := &call{ID: id, Conv: ch, Title: b.title(ch), Teams: true, End: n}
	for _, t := range turns {
		c.Lines = append(c.Lines, spoken{At: start + int64(t.start*1000), Who: t.who, Text: t.text})
	}
	k := &b.records
	k.mu.Lock()
	if slices.ContainsFunc(k.all, func(o *call) bool { return o.ID == id }) { // two clicks
		k.mu.Unlock()
		return done, nil
	}
	k.all = append(k.all, c)
	b.keepCalls()
	k.mu.Unlock()
	b.callStore.Flush()
	b.postCall(c)
	return done, nil
}
