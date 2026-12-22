package mcptools

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
)

// TestEveryToolHasTitle reads tools/list of the full preset and checks that each
// tool declares a unique title. The full preset lists 67 tools. It is not every
// tool: the seven Music tools join no preset, so 74 tools exist with them on.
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
	if len(decoded.Result.Tools) != 67 {
		t.Fatalf("full preset lists %d tools, want 67", len(decoded.Result.Tools))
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
	// The Music tools join no preset yet, so the full preset lists none of
	// them while toolTitles names all seven.
	musicTitles := len(musicReadToolNames()) + len(musicWriteToolNames())
	if len(toolTitles) != len(decoded.Result.Tools)+musicTitles {
		t.Errorf("toolTitles has %d entries for %d tools and %d Music tools", len(toolTitles), len(decoded.Result.Tools), musicTitles)
	}
}
