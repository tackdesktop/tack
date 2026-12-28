package teams

import (
	"encoding/json"
	"strings"
	"testing"
)

func jsonOf(v any) string { raw, _ := json.Marshal(v); return string(raw) }

func TestRatingShown(t *testing.T) {
	for in, want := range map[string]string{
		`{"value":4.2,"count":120}`:  "★★★★☆ 4,2 (120)",
		`{"value":3,"max":3}`:        "★★★ 3",
		`{"value":2.5}`:              "★★★☆☆ 2,5",
		`{"value":99,"max":1000000}`: "★★★★★★★★★★ 99",
		`{"value":-1}`:               "☆☆☆☆☆ -1",
		`{"max":5}`:                  "",
		`{"value":"NaN"}`:            "",
	} {
		var o map[string]any
		d := json.NewDecoder(strings.NewReader(in))
		d.UseNumber()
		if err := d.Decode(&o); err != nil {
			t.Fatal(err)
		}
		if got := rating(o); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// A card that asks for a rating opens a form with the stars to choose from.
func TestRatingAsked(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	ch, ts, bs := cardIn(t, b, p, map[string]any{"type": "AdaptiveCard", "body": []any{
		map[string]any{"type": "Rating", "value": 4, "count": 7},
		map[string]any{"type": "Input.Rating", "id": "nota", "label": "Nota", "isRequired": true, "allowHalfSteps": true, "value": 3, "max": 4}},
		"actions": []any{map[string]any{"type": "Action.Submit", "title": "Avaliar"}}})
	if m, _ := b.sess.World.Message(ch, ts); !strings.Contains(jsonOf(m), "★★★★☆ 4 (7)") {
		t.Errorf("the rating isn't in the message: %+v", m.Attachments)
	}
	b.press(ch, ts, bs["Avaliar"]["value"].(string), "web-1")
	var id string
	var form []map[string]any
	eventually(t, "no form", func() bool {
		b.media1.Lock()
		defer b.media1.Unlock()
		for k, f := range b.forms {
			id, form = k, f.act.Form
		}
		return id != ""
	})
	el := inputBlock(0, form[0])["element"].(obj)
	all, first := el["options"].([]any), el["initial_option"].(obj)
	if len(all) != 8 || first["value"] != "2" || all[1].(obj)["text"].(obj)["text"] != "★★★☆ 3,5" {
		t.Fatalf("asked with %v, first %v", all, first)
	}
	if r := call("views.submit", "view_id", id, "state", `{"values":{}}`); r["error"] != "validation_failed" {
		t.Errorf("no rating was taken: %v", r)
	}
	if r := call("views.submit", "view_id", id, "state", `{"values":{"in0":{"v":{"selected_option":{"value":"1"}}}}}`); r["ok"] != true {
		t.Fatal(r)
	}
	eventually(t, "the rating went nowhere", func() bool { u, _ := invoked(p); return len(u) == 1 })
	if _, bodies := invoked(p); bodies[0]["value"].(map[string]any)["nota"] != "3.5" {
		t.Errorf("sent %v", bodies[0]["value"])
	}
}
