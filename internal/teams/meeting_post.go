package teams

import (
	"cmp"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/some-du6e/clack/internal/slack"
)

// A meeting of a channel is a post there, with what it is in a property: what
// was done with it, its name, when it is and the way in.
type channelMeeting struct {
	Type     string `json:"@type"`
	Title    string `json:"meetingtitle"`
	Join     string `json:"meetingJoinUrl"`
	Location string `json:"location"`
	When     *struct {
		Start     string `json:"startTime"`
		End       string `json:"endTime"`
		Cancelled bool   `json:"isCancelled"`
		Location  string `json:"location"`
		Pattern   struct {
			Type string `json:"patternType"`
		} `json:"eventRecurrencePattern"`
	} `json:"scheduledmeetinginfo"`
}

// clockOf is a time of a meeting: Teams writes them in UTC, now and then without
// saying so.
func clockOf(s string) (time.Time, bool) {
	for _, l := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(l, s); err == nil && t.Year() > 1970 {
			return t, true
		}
	}
	return time.Time{}, false
}

// again is how often a meeting comes back.
var again = map[string][2]string{"daily": {"Every day", "Todo dia"}, "weekly": {"Every week", "Toda semana"}, "monthly": {"Every month", "Todo mês"},
	"relativemonthly": {"Every month", "Todo mês"}, "yearly": {"Every year", "Todo ano"}, "relativeyearly": {"Every year", "Todo ano"}}

// meeting is m's meeting as the card that Slack's calendar apps post: what
// happened, its name, when, where, and a button to join. rest is content, which
// the card takes the place of when it only repeats the name. ok is false when m
// has none that says when it is.
func (m rawMessage) meeting(content string) (card slack.Attachment, rest string, ok bool) {
	var v channelMeeting
	inner(m.Properties["meeting"], &v)
	if v.When == nil {
		return card, content, false
	}
	start, ok := clockOf(v.When.Start)
	if !ok {
		return card, content, false
	}
	name := strings.TrimSpace(v.Title)
	if words := squeezed(html.UnescapeString(tag.ReplaceAllString(content, " "))); words == "" || words == squeezed(name) {
		content = ""
	}
	gone := v.When.Cancelled || strings.HasSuffix(v.Type, "Cancelled")
	what := say("Meeting scheduled", "Reunião marcada")
	switch {
	case gone:
		what = say("Meeting cancelled", "Reunião cancelada")
	case strings.HasSuffix(v.Type, "Updated"):
		what = say("Meeting changed", "Reunião alterada")
	}
	stamp := func(t time.Time, form, plainly string) string {
		return "<!date^" + strconv.FormatInt(t.Unix(), 10) + "^" + form + "|" + t.Local().Format(plainly) + ">"
	}
	when := stamp(start, "{date_long_pretty}", "02/01/2006") + ", " + stamp(start, "{time}", "15:04")
	if end, ok := clockOf(v.When.End); ok && end.After(start) {
		form, plainly := "{time}", "15:04"
		if y, d := start.Local().Year(), start.Local().YearDay(); y != end.Local().Year() || d != end.Local().YearDay() {
			form, plainly = "{date_short_pretty}, {time}", "02/01/2006 15:04"
		}
		when += " – " + stamp(end, form, plainly)
	}
	name = clip(cmp.Or(name, tr("(Sem título)")), 200)
	title := "*" + escape(name) + "*"
	if gone {
		title = "~" + title + "~"
	}
	lines := []string{title, when}
	if r, ok := again[strings.ToLower(v.When.Pattern.Type)]; ok {
		lines = append(lines, say(r[0], r[1]))
	}
	if at := cmp.Or(strings.TrimSpace(v.Location), strings.TrimSpace(v.When.Location)); at != "" && !strings.Contains(at, "Microsoft Teams") {
		lines = append(lines, "📍 "+escape(clip(at, 200)))
	}
	blocks := []any{obj{"type": "context", "elements": []any{mrkdwnObj("📅 " + what)}}, section(strings.Join(lines, "\n"))}
	if joinLink(v.Join) && !gone {
		blocks = append(blocks, obj{"type": "actions", "block_id": "m" + m.ID, "elements": []any{
			obj{"type": "button", "action_id": "meeting_join", "style": "primary", "url": v.Join, "text": obj{"type": "plain_text", "text": say("Join", "Entrar")}}}})
	}
	card.Blocks, _ = json.Marshal(blocks)
	card.Fallback = what + ": " + name
	return card, content, true
}
