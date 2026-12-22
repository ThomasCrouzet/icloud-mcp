package mcptools

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
)

// TestEveryToolHasTitle reads tools/list of the full preset, which registers
// all 70 tools, and checks that each tool declares a unique title. The full
// preset lists neither the Maps tools nor the Music tools: the four Maps tools
// and the seven Music tools join no preset, so 81 tools exist with both on.
// A host shows the title instead of the raw name when it asks the user to
// approve a call.
func TestEveryToolHasTitle(t *testing.T) {
	s := presetToolListServer(t, "full")
	response, err := json.Marshal(s.HandleMessage(context.Background(),
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)))
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Result struct {
			Tools []struct {
				Name  string `json:"name"`
				Title string `json:"title"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Result.Tools) != 70 {
		t.Fatalf("full preset lists %d tools, want 70", len(decoded.Result.Tools))
	}
	var noTitle []string
	titles := map[string]string{}
	for _, tool := range decoded.Result.Tools {
		if tool.Title == "" {
			noTitle = append(noTitle, tool.Name)
		} else if other, ok := titles[tool.Title]; ok {
			t.Errorf("tools %s and %s share the title %q", other, tool.Name, tool.Title)
		}
		titles[tool.Title] = tool.Name
	}
	sort.Strings(noTitle)
	if len(noTitle) > 0 {
		t.Errorf("%d tools have no title: %v", len(noTitle), noTitle)
	}
	// The full preset leaves the Maps tools out: they send text to Apple and
	// need their own gate. Their titles must still exist and stay unique.
	for _, name := range mapsReadToolNames() {
		title, ok := toolTitles[name]
		if !ok || title == "" {
			t.Errorf("Maps tool %s has no title", name)
		} else if other, dup := titles[title]; dup {
			t.Errorf("tools %s and %s share the title %q", other, name, title)
		}
	}
	// The Music tools join no preset yet, so the full preset lists none of
	// them while toolTitles names all seven. Their titles must also exist and
	// stay unique.
	for _, name := range append(musicReadToolNames(), musicWriteToolNames()...) {
		title, ok := toolTitles[name]
		if !ok || title == "" {
			t.Errorf("Music tool %s has no title", name)
		} else if other, dup := titles[title]; dup {
			t.Errorf("tools %s and %s share the title %q", other, name, title)
		}
	}
	musicTitles := len(musicReadToolNames()) + len(musicWriteToolNames())
	if want := len(decoded.Result.Tools) + len(mapsReadToolNames()) + musicTitles; len(toolTitles) != want {
		t.Errorf("toolTitles has %d entries for %d tools", len(toolTitles), want)
	}
}
