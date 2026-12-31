package core

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/some-du6e/clack/internal/i18n"
	"github.com/some-du6e/clack/internal/slack"
)

// Slack's server lists and runs the commands that are its own: /away, /me,
// /status. Another service has no such server (NotSlack), so the app lists
// them and runs them itself.
var hereCommands = []slack.Command{
	{Name: "/active", Desc: "Set yourself as active", RunnableFromThread: true},
	{Name: "/away", Desc: "Toggle your away status"},
	{Name: "/collapse", Desc: "Collapse all inline images and video in this channel"},
	{Name: "/dnd", Desc: "Starts or ends a Do Not Disturb session", Usage: "[some description of time]", RunnableFromThread: true},
	{Name: "/expand", Desc: "Expand all inline images and video in this channel"},
	{Name: "/huddle", Desc: "Start or join a huddle in this conversation"},
	{Name: "/invite", Desc: "Invite another member to a channel", Usage: "@someone [#channel]"},
	{Name: "/leave", Aliases: []string{"/close", "/part"}, Desc: "Leave a channel"},
	{Name: "/me", Desc: "Displays action text", Usage: "[your message]"},
	{Name: "/msg", Aliases: []string{"/dm"}, Desc: "Message another member or a channel", Usage: "@someone [your message]"},
	{Name: "/mute", Desc: "Mutes [#channel] or the current channel", Usage: "[#channel]"},
	{Name: "/open", Aliases: []string{"/join"}, Desc: "Opens or joins a channel", Usage: "#channel"},
	{Name: "/remind", Desc: "Set a reminder"},
	{Name: "/rename", Desc: "Rename a channel", Usage: "[new name]"},
	{Name: "/search", Aliases: []string{"/s"}, Desc: "Search messages and files", Usage: "[your text]"},
	{Name: "/shortcuts", Aliases: []string{"/keys"}, Desc: "Open the keyboard shortcuts dialog"},
	{Name: "/shrug", Desc: `Appends ¯\_(ツ)_/¯ to your message`, Usage: "[your message]"},
	{Name: "/status", Desc: "Set or clear your custom status", Usage: "[clear] or [:your_new_status_emoji:] [your new status message]", RunnableFromThread: true},
	{Name: "/topic", Desc: "Set the channel’s description", Usage: "[new description]"},
	{Name: "/who", Desc: "List users in the current channel"},
}

const shrug = `¯\_(ツ)_/¯`

// withHereCommands is cmds and the app's own, where there is no Slack to
// have them.
func (a *App) withHereCommands(cmds []slack.Command) []slack.Command {
	if !a.NotSlack {
		return cmds
	}
	out := slices.Clone(cmds)
	for _, c := range hereCommands {
		if !slices.ContainsFunc(cmds, func(x slack.Command) bool { return x.Name == c.Name }) {
			c.Type = "core"
			out = append(out, c)
		}
	}
	return out
}

// hereCommand runs cmd when it is one of them; ran false: it isn't, and is
// the service's.
func (a *App) hereCommand(ctx context.Context, o CommandOpts, cmd string) (res CommandResult, ran bool, err error) {
	say := func(src string, args ...any) (CommandResult, bool, error) {
		text := i18n.T("", src, args...)
		return CommandResult{Response: text, ResponseDoc: a.Mrkdwn(text)}, true, nil
	}
	no := func(src string) (CommandResult, bool, error) {
		return CommandResult{}, true, customErr(cmd, i18n.L(src))
	}
	done := func(err error) (CommandResult, bool, error) {
		if err != nil {
			err = classifyCommandError(cmd, err)
		}
		return CommandResult{}, true, err
	}
	text := strings.TrimSpace(o.Text)
	switch a.LocalCommand(cmd) {
	case "/active", "/away":
		away := false
		if cmd != "/active" {
			now, err := a.ManuallyAway(ctx)
			if err != nil {
				return done(err)
			}
			away = !now
		}
		if err := a.SetPresence(ctx, map[bool]string{true: "away", false: "auto"}[away]); err != nil {
			return done(err)
		}
		if away {
			return say("You’re set as away. Type /away again to come back.")
		}
		return say("You’re set as active.")
	case "/dnd":
		now := time.Now()
		until, ok := quietUntil(text, now)
		switch {
		case text == "" && a.snoozing(ctx), slices.Contains([]string{"off", "end", "stop", "fim"}, strings.ToLower(text)):
			if err := a.SetDND(ctx, 0); err != nil {
				return done(err)
			}
			return say("Notifications are on again.")
		case text == "":
			until = now.Add(time.Hour)
		case !ok:
			return no("I didn’t get for how long. Try /dnd 30 minutes, /dnd 2 hours or /dnd tomorrow.")
		}
		if err := a.SetDND(ctx, int(max(1, until.Sub(now).Round(time.Minute)/time.Minute))); err != nil {
			return done(err)
		}
		return say("Notifications are paused until {time}. Type /dnd off to end it.", "time", untilText(until, now, a.Prefs().Time24))
	case "/status":
		emoji, words := statusOf(text)
		if text == "" { // nothing is lost by asking what it is
			u, _ := a.User(a.Self().ID)
			now := strings.TrimSpace(u.StatusEmoji + " " + u.StatusText)
			if now == "" {
				return say("You have no status. Type /status and what to say to set one.")
			}
			return say("Your status is {status}. Type /status clear to clear it.", "status", now)
		}
		if slices.Contains([]string{"clear", "limpar"}, strings.ToLower(text)) {
			emoji, words = "", ""
		}
		if err := a.SetStatus(ctx, words, emoji, 0); err != nil {
			return done(err)
		}
		if emoji+words == "" {
			return say("Your status is clear.")
		}
		return say("Your status is now {status}", "status", strings.TrimSpace(emoji+" "+words))
	case "/me", "/shrug":
		blocks, plain := o.Blocks, text
		if a.LocalCommand(cmd) == "/me" {
			if text == "" {
				return no("Type what to say after /me.")
			}
			blocks, plain = italics(blocks), "_"+text+"_"
		} else {
			blocks, plain = appended(blocks, shrug), strings.TrimSpace(text+" "+shrug)
		}
		_, err := a.Send(ctx, SendOpts{Channel: o.Channel, ThreadTS: o.ThreadTS, Text: plain, Blocks: blocks})
		return done(err)
	case "/mute":
		ch := o.Channel
		if p := mentioned(o.Params, "C", "G"); len(p) > 0 {
			ch = p[0]
		} else if text != "" || len(o.Params) > 0 { // some other conversation, never this one
			return no("I couldn’t find that channel.")
		}
		if _, ok := a.Conv(ch); !ok {
			return no("I couldn’t find that channel.")
		}
		a.S.RLock()
		on := !a.S.Muted[ch]
		a.S.RUnlock()
		if err := a.Mute(ctx, ch, on); err != nil {
			return done(err)
		}
		name := i18n.L("This conversation")
		if k := a.kindOf(ch); k == "channel" || k == "private" {
			name = "<#" + ch + ">"
		}
		if on {
			return say("{name} is muted. Type /mute again to hear from it.", "name", name)
		}
		return say("{name} is no longer muted.", "name", name)
	case "/who":
		us, next, err := a.Members(ctx, o.Channel, "", false)
		if err != nil {
			return done(err)
		}
		names := make([]string, len(us))
		for i, u := range us {
			names[i] = "<@" + u.ID + ">"
		}
		if next != "" {
			return say("The first {count} people here: {names}", "count", len(names), "names", strings.Join(names, ", "))
		}
		return say("{count, plural, =1 {One person here} other {# people here}}: {names}", "count", len(names), "names", strings.Join(names, ", "))
	case "/invite": // a channel's runs before this (inviteCommand)
		users := mentioned(o.Params, "U", "W")
		if a.kindOf(o.Channel) != "mpim" {
			return no("People are added to channels and group conversations. To talk to more people than this, start a new conversation.")
		}
		if len(users) == 0 {
			return no("Say who to add: /invite @someone")
		}
		return done(a.Invite(ctx, o.Channel, users...))
	case "/remind":
		return no("Type just /remind, and pick the message’s day and hour there.")
	}
	return CommandResult{}, false, nil
}

// mentioned are the ids among params that start with one of kinds.
func mentioned(params []CommandParam, kinds ...string) []string {
	var out []string
	for _, p := range params {
		if p.Type == "mention" && slices.ContainsFunc(kinds, func(k string) bool { return strings.HasPrefix(p.Value, k) }) && !slices.Contains(out, p.Value) {
			out = append(out, p.Value)
		}
	}
	return out
}

var (
	spanText   = regexp.MustCompile(`^(?:for |por )?(\d+(?:[.,]\d+)?)\s*([a-z]*)\.?$`)
	statusText = regexp.MustCompile(`^(:[a-z0-9_+'-]+(?:::skin-tone-[2-6])?:)\s*(.*)$`)
)

// quietUntil is when a /dnd's words end: "30 minutes", "2h", "1 hora",
// "amanhã".
func quietUntil(s string, now time.Time) (time.Time, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch strings.TrimPrefix(strings.TrimPrefix(s, "until "), "até ") {
	case "tomorrow", "amanhã", "amanha":
		y, m, d := now.Date()
		return time.Date(y, m, d+1, 9, 0, 0, 0, now.Location()), true
	}
	m := spanText.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
	unit := map[string]time.Duration{"": time.Minute, "m": time.Minute, "min": time.Minute, "mins": time.Minute, "minute": time.Minute, "minutes": time.Minute,
		"minuto": time.Minute, "minutos": time.Minute, "h": time.Hour, "hr": time.Hour, "hrs": time.Hour, "hour": time.Hour, "hours": time.Hour,
		"hora": time.Hour, "horas": time.Hour, "d": 24 * time.Hour, "day": 24 * time.Hour, "days": 24 * time.Hour, "dia": 24 * time.Hour, "dias": 24 * time.Hour}[m[2]]
	if span := time.Duration(n * float64(unit)); err == nil && span >= time.Minute && span <= 30*24*time.Hour {
		return now.Add(span), true
	}
	return time.Time{}, false
}

// untilText is that moment in words: the hour today, else the day too.
func untilText(t, now time.Time, h24 bool) string {
	l := i18n.Locale()
	clock := i18n.Time(l, t, h24, false)
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return clock
	}
	return i18n.DateAt(i18n.ShortDatePretty(l, t, now, true), clock)
}

// statusOf splits a /status: the emoji it starts with and the words.
func statusOf(s string) (emoji, words string) {
	if m := statusText.FindStringSubmatch(s); m != nil {
		return m[1], m[2]
	}
	return "", s
}

type richBlock = map[string]any

// italics puts every text of blocks in italics.
func italics(blocks json.RawMessage) json.RawMessage {
	return eachText(blocks, func(el map[string]any) {
		st, _ := el["style"].(map[string]any)
		if st == nil {
			st = map[string]any{}
		}
		st["italic"] = true
		el["style"] = st
	})
}

func eachText(blocks json.RawMessage, do func(el map[string]any)) json.RawMessage {
	var bs []richBlock
	if json.Unmarshal(blocks, &bs) != nil {
		return blocks
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				walk(x)
			}
		case map[string]any:
			switch v["type"] {
			case "text", "link", "user", "usergroup", "channel", "broadcast", "emoji":
				do(v)
			}
			walk(v["elements"])
		}
	}
	for _, b := range bs {
		walk(b)
	}
	out, err := json.Marshal(bs)
	if err != nil {
		return blocks
	}
	return out
}

// appended is blocks with text after their last words.
func appended(blocks json.RawMessage, text string) json.RawMessage {
	el := map[string]any{"type": "text", "text": text}
	var bs []richBlock
	if json.Unmarshal(blocks, &bs) == nil && len(bs) > 0 {
		last := bs[len(bs)-1]
		if els, _ := last["elements"].([]any); len(els) > 0 {
			sec, _ := els[len(els)-1].(map[string]any)
			if in, ok := sec["elements"].([]any); ok && sec["type"] == "rich_text_section" {
				el["text"] = " " + text
				sec["elements"] = append(in, el)
			} else {
				last["elements"] = append(els, richBlock{"type": "rich_text_section", "elements": []any{el}})
			}
			if out, err := json.Marshal(bs); err == nil {
				return out
			}
		}
	}
	out, _ := json.Marshal([]any{richBlock{"type": "rich_text", "elements": []any{richBlock{"type": "rich_text_section", "elements": []any{el}}}}})
	return out
}
