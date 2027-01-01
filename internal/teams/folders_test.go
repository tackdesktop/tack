package teams

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

// folderServer keeps folders as Teams does.
type folderServer struct {
	mu       sync.Mutex
	version  int
	folders  []rawFolder
	conflict bool // the next write finds somebody else's change
	deaf     bool // writes are taken and forgotten
	order    []string
}

func (s *folderServer) answer(method, url, body string, _ bool) (int, string) {
	_, path, ok := strings.Cut(url, "/conversationFolders")
	if !ok {
		return 0, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if method == "GET" {
		raw, _ := json.Marshal(map[string]any{"folderHierarchyVersion": fmt.Sprint(s.version), "conversationFolders": s.folders, "conversationFolderOrder": s.order})
		return 200, string(raw)
	}
	var w struct {
		Version int    `json:"folderHierarchyVersion"`
		Name    string `json:"folderName"`
		Actions []struct {
			Action string   `json:"action"`
			Folder string   `json:"folderId"`
			Item   string   `json:"itemId"`
			Order  []string `json:"newFoldersOrder"`
		} `json:"actions"`
	}
	_ = json.Unmarshal([]byte(body), &w)
	if s.conflict {
		s.conflict = false
		s.version++
	}
	if w.Version != s.version {
		return 412, "null"
	}
	if s.version++; s.deaf {
		return 200, "null"
	}
	id, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "?")
	at := slices.IndexFunc(s.folders, func(f rawFolder) bool { return f.ID == id })
	switch {
	case method == "DELETE" && at >= 0:
		s.folders = slices.Delete(slices.Clone(s.folders), at, at+1)
		s.order = slices.DeleteFunc(s.order, func(x string) bool { return x == id })
	case method == "PUT" && at >= 0:
		s.folders[at].Name = w.Name
	}
	for _, a := range w.Actions {
		if a.Action == "AddFolder" {
			id := "new" + fmt.Sprint(s.version)
			s.folders = append(s.folders, rawFolder{ID: id, Name: w.Name, Type: "UserCreated"})
			if s.order != nil {
				s.order = append(s.order, id)
			}
			continue
		}
		if a.Action == "ReorderFolders" {
			s.order = a.Order
			continue
		}
		i := slices.IndexFunc(s.folders, func(f rawFolder) bool { return f.ID == a.Folder })
		if a.Action == "AddItem" {
			s.put(i, a.Item)
		} else {
			s.take(i, a.Item)
		}
	}
	return 200, "null"
}

func (s *folderServer) put(i int, conv string) {
	s.folders[i].Items = append(s.folders[i].Items, struct {
		Conversation string `json:"conversationId"`
	}{conv})
}

func (s *folderServer) take(i int, conv string) {
	s.folders[i].Items = slices.DeleteFunc(slices.Clone(s.folders[i].Items), func(it struct {
		Conversation string `json:"conversationId"`
	}) bool {
		return it.Conversation == conv
	})
}

func sectionsOf(call func(string, ...string) map[string]any) map[string][]string {
	out := map[string][]string{}
	list, _ := call("users.channelSections.list")["channel_sections"].([]any)
	for _, x := range list {
		m := x.(map[string]any)
		page, _ := m["channel_ids_page"].(map[string]any)
		ids := []string{}
		list, _ := page["channel_ids"].([]any)
		for _, id := range list {
			ids = append(ids, id.(string))
		}
		name := m["name"].(string)
		if m["type"] == "stars" {
			name = "*"
		}
		out[name] = ids
	}
	return out
}

func sectionID(call func(string, ...string) map[string]any, name string) string {
	list, _ := call("users.channelSections.list")["channel_sections"].([]any)
	for _, x := range list {
		if m := x.(map[string]any); m["name"] == name {
			return m["channel_section_id"].(string)
		}
	}
	return ""
}

// What is filed here is filed in Teams, where the next start reads it.
func TestSectionsAreKeptInTeams(t *testing.T) {
	b, p, call := serveRemoteAs(t, true)
	s := &folderServer{version: 7, folders: []rawFolder{{ID: "f1", Name: "Minha seção", Type: "UserCreated"}, {ID: "fav", Type: "Favorites"}, {ID: "f2", Type: "RecentChats"}}}
	p.mu.Lock()
	p.hook = s.answer
	p.mu.Unlock()
	dm, _ := b.idOf(chatID)
	general, _ := b.idOf(generalConv)
	has := func(folder, conv string) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, f := range s.folders {
			if f.ID == folder {
				return f.has(conv)
			}
		}
		return false
	}
	ok := func(what string, r map[string]any) {
		t.Helper()
		if r["ok"] != true {
			t.Fatalf("%s: %v", what, r)
		}
	}

	ok("star", call("stars.add", "channel", dm))
	if got := sectionsOf(call)["*"]; !has("fav", chatID) || !slices.Equal(got, []string{dm}) {
		t.Errorf("starred: Teams %v, sidebar %v", has("fav", chatID), got)
	}
	s.mu.Lock()
	s.conflict = true
	s.mu.Unlock()
	mine := sectionID(call, "Minha seção")
	ok("move", call("users.channelSections.channels.bulkUpdate", "insert", `[{"channel_section_id":"`+mine+`","channel_ids":["`+dm+`","`+general+`"]}]`, "remove", `[{"channel_section_id":"`+starsID+`","channel_ids":["`+dm+`"]}]`))
	if got := sectionsOf(call)["Minha seção"]; !has("f1", chatID) || !has("f1", generalConv) || has("fav", chatID) || len(got) != 2 {
		t.Errorf("moved: folders %+v, sidebar %v", s.folders, got)
	}
	ok("out of it", call("users.channelSections.channels.bulkUpdate", "remove", `[{"channel_section_id":"`+mine+`","channel_ids":["`+general+`"]}]`))
	if got := sectionsOf(call)["Time"]; has("f1", generalConv) || !slices.Contains(got, general) {
		t.Errorf("back: %+v, sidebar %v", s.folders, got)
	}
	ok("create", call("users.channelSections.create", "name", "Projetos", "emoji", "rocket"))
	made := sectionID(call, "🚀 Projetos")
	if made == "" {
		t.Fatalf("created: %v", sectionsOf(call))
	}
	ok("rename", call("users.channelSections.set", "channel_section_id", made, "name", "Clientes", "emoji", ""))
	if _, there := sectionsOf(call)["Clientes"]; !there {
		t.Errorf("renamed: %v", sectionsOf(call))
	}
	ok("delete", call("users.channelSections.delete", "channel_section_id", made))
	if _, there := sectionsOf(call)["Clientes"]; there || len(s.folders) != 3 {
		t.Errorf("deleted: %+v", s.folders)
	}

	s.mu.Lock()
	s.deaf = true
	s.mu.Unlock()
	if r := call("stars.add", "channel", general); r["ok"] == true || len(sectionsOf(call)["*"]) != 0 {
		t.Errorf("a star Teams didn't keep: %v, sidebar %v", r, sectionsOf(call)["*"])
	}
}
