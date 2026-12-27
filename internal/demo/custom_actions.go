package demo

import (
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/some-du6e/clack/internal/slack"
)

// Shortcut is something the service adds to a message's menu.
type Shortcut struct {
	ID, Name, Text string
	OnMessage      bool // else a shortcut of the whole workspace
}

// Command is one of the service's slash commands.
type Command struct{ Name, Text, Usage string }

const actionsApp = "A0TACKACTS"

// actionCall answers what the client asks of apps' shortcuts and commands.
func (w *World) actionCall(method string, f url.Values) (any, bool) {
	c := w.custom
	switch method {
	case "apps.actions.v2.list":
		acts := []any{}
		if c.Shortcuts != nil {
			for _, s := range c.Shortcuts() {
				kind := "global_action"
				if s.OnMessage {
					kind = "message_action"
				}
				acts = append(acts, map[string]any{"action_id": s.ID, "app_id": actionsApp, "name": s.Name, "desc": s.Text, "type": kind, "callback_id": s.ID})
			}
		}
		apps := []any{}
		if len(acts) > 0 {
			apps = append(apps, map[string]any{"app_id": actionsApp, "app_name": w.teamName(), "team_id": TeamID, "icons": map[string]any{}, "actions": acts})
		}
		return okMap("app_actions", apps), true
	case "apps.actions.v2.execute":
		var at struct {
			Channel string `json:"channel_id"`
			TS      string `json:"message_ts"`
		}
		if c.OnShortcut == nil || f.Get("app_id") != actionsApp || json.Unmarshal([]byte(f.Get("context")), &at) != nil {
			return failMap("restricted_action"), true
		}
		if err := c.OnShortcut(f.Get("action_id"), at.Channel, at.TS); err != nil {
			return failMap("internal_error"), true
		}
		return okMap(), true
	case "client.appCommands", "commands.list":
		list, named := []any{}, map[string]any{}
		if c.Commands != nil {
			for _, x := range c.Commands() {
				m := map[string]any{"name": x.Name, "desc": x.Text, "usage": x.Usage, "type": "app", "app": actionsApp, "app_name": w.teamName(), "icons": map[string]any{}}
				list, named[x.Name] = append(list, m), m
			}
		}
		if method == "commands.list" {
			return okMap("commands", named), true
		}
		return okMap("cache_ts", "1", "app_actions", []any{}, "commands", list), true
	case "chat.command":
		if c.OnCommand == nil || c.ReadOnly {
			return failMap("unknown_command"), true
		}
		known := false
		if c.Commands != nil {
			for _, x := range c.Commands() {
				known = known || x.Name == f.Get("command")
			}
		}
		if !known {
			return failMap("unknown_command"), true
		}
		m := slack.Message{Type: "message", User: SelfID, Text: f.Get("text"), ThreadTS: f.Get("thread_ts"), ClientMsgID: fmt.Sprintf("cmd-%d", time.Now().UnixNano())}
		if raw := f.Get("blocks"); raw != "" {
			m.Blocks = json.RawMessage(raw)
		}
		if err := c.OnCommand(f.Get("command"), f.Get("channel"), m); err != nil {
			return failMap("dispatch_failed"), true
		}
		return okMap(), true
	}
	return nil, false
}
