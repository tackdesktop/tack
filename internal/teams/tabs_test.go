package teams

import (
	"encoding/json"
	"testing"
)

func TestChannelTabs(t *testing.T) {
	var raw []rawTab
	if err := json.Unmarshal([]byte(`[
		{"id":"t3","name":"Notas","definitionId":"x","order":30,"settings":{"url":"https://notas.example/{tid}/a","websiteUrl":"https://notas.example/web"}},
		{"id":"t0","name":"Wiki","definitionId":"com.microsoft.teamspace.tab.wiki","order":5},
		{"id":"t1","name":"Quadro%20de%20tarefas","definitionId":"y","order":"20","settings":{"url":"https://tarefas.example/{locale}"}},
		{"id":"t2","name":"100% pronto","definitionId":"z","order":10,"settings":{"url":"javascript:alert(1)","websiteUrl":7}},
		{"id":"t4","name":"Fim","definitionId":"z"}]`), &raw); err != nil {
		t.Fatal(err)
	}
	got := tabsOf(raw)
	want := []Tab{{"t2", "100% pronto", ""}, {"t1", "Quadro de tarefas", ""}, {"t3", "Notas", "https://notas.example/web"}, {"t4", "Fim", ""}}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	b, _, call := serveRemote(t)
	ch, _ := b.idOf(generalConv)
	b.setChannel(ch, func(c *channelInfo) { c.Tabs = got[1:3] })
	r, _ := call("bookmarks.list", "channel", ch)["bookmarks"].([]any)
	if len(r) != 2 {
		t.Fatalf("%v", r)
	}
	if l := r[0].(map[string]any)["link"].(string); l[:len("https://teams.microsoft.com/l/channel/19:t@thread.tacv2/tab::t1?groupId=")] != "https://teams.microsoft.com/l/channel/19:t@thread.tacv2/tab::t1?groupId=" {
		t.Error(l)
	}
	if m := r[1].(map[string]any); m["link"] != "https://notas.example/web" || m["title"] != "Notas" {
		t.Error(m)
	}
}
